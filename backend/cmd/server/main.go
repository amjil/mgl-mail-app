package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/amjil/mgl-mail/backend/internal/account"
	"github.com/amjil/mgl-mail/backend/internal/auth"
	"github.com/amjil/mgl-mail/backend/internal/config"
	"github.com/amjil/mgl-mail/backend/internal/crypto"
	"github.com/amjil/mgl-mail/backend/internal/database"
	"github.com/amjil/mgl-mail/backend/internal/httpserver"
	"github.com/amjil/mgl-mail/backend/internal/imap"
	"github.com/amjil/mgl-mail/backend/internal/security"
	"github.com/amjil/mgl-mail/backend/internal/smtp"
	"github.com/amjil/mgl-mail/backend/internal/ws"
	"github.com/amjil/mgl-mail/backend/migrations"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config failed", "err", err)
		os.Exit(1)
	}

	keyring, err := crypto.ParseKeyRing(cfg.CredKeysRaw, cfg.CredActiveKeyVersion)
	if err != nil {
		slog.Error("parse credential keyring failed", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("open database failed", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := database.Migrate(ctx, pool, migrations.FS); err != nil {
		slog.Error("migrate database failed", "err", err)
		os.Exit(1)
	}

	authStore := auth.NewStore(pool)
	authSvc := auth.NewService(cfg.OIDC, cfg.SessionTTL, cfg.CORSOrigins, authStore)
	authHandler := auth.NewHandler(authSvc)

	// Phase 4: WebSocket Hub
	wsHub := ws.NewHub(cfg.CORSOrigins, authSvc)
	wsHub.StartCleaner(ctx)
	defer wsHub.CloseAll()

	safeDialer := security.NewSafeDialer(cfg.AllowPrivateMailHosts, 15*time.Second)
	prober := account.NewProber(safeDialer)
	oauthMgr := account.NewOAuthManager(cfg.MailOAuth, cfg.CORSOrigins)
	accStore := account.NewStore(pool)
	accSvc := account.NewService(accStore, keyring, safeDialer, prober, oauthMgr)

	// Phase 3: IMAP connection pool and sync service
	imapPool := imap.NewPool(safeDialer)
	imapPool.StartReaper(ctx)
	defer imapPool.CloseAll()
	accSvc.SetEvictFunc(imapPool.Evict)

	accHandler := account.NewHandler(accSvc)
	syncStore := imap.NewSyncStore(pool)
	imapSvc := imap.NewService(accSvc, imapPool, syncStore, wsHub)
	imapHandler := imap.NewHandler(imapSvc)

	// Phase 4: SMTP send service (reuses imapSvc.AppendSent when the provider does not auto-save Sent)
	smtpSvc := smtp.NewService(accSvc, safeDialer, imapSvc)
	smtpHandler := smtp.NewHandler(smtpSvc)

	go func() {
		ticker := time.NewTicker(30 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				if err := authStore.CleanupExpired(cleanCtx); err != nil {
					slog.Warn("cleanup expired auth rows failed", "err", err)
				}
				if err := accStore.CleanupExpiredOAuthStates(cleanCtx); err != nil {
					slog.Warn("cleanup expired mail oauth states failed", "err", err)
				}
				cancel()
			}
		}
	}()

	srv := &http.Server{
		Addr: cfg.ListenAddr,
		Handler: httpserver.NewRouter(httpserver.Dependencies{
			Pool:           pool,
			AuthHandler:    authHandler,
			AccountHandler: accHandler,
			IMAPHandler:    imapHandler,
			SMTPHandler:    smtpHandler,
			WSHub:          wsHub,
			CORSOrigins:    cfg.CORSOrigins,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,  // Accommodate up to 35MB outbound attachments
		WriteTimeout:      150 * time.Second, // Accommodate the 120s streaming download; WS upgrade takes over
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		slog.Info("mgl-mail server listening", "addr", cfg.ListenAddr, "env", cfg.AppEnv)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down mgl-mail server")
	wsHub.CloseAll()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed", "err", err)
	}
}
