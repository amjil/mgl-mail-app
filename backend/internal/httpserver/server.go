package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/amjil/mgl-mail/backend/internal/account"
	"github.com/amjil/mgl-mail/backend/internal/auth"
	"github.com/amjil/mgl-mail/backend/internal/imap"
	"github.com/amjil/mgl-mail/backend/internal/smtp"
	"github.com/amjil/mgl-mail/backend/internal/ws"
)

type Dependencies struct {
	Pool           *pgxpool.Pool
	AuthHandler    *auth.Handler
	AccountHandler *account.Handler
	IMAPHandler    *imap.Handler
	SMTPHandler    *smtp.Handler
	WSHub          *ws.Hub
	CORSOrigins    []string
}

func NewRouter(deps Dependencies) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RealIP)
	r.Use(middleware.RequestID)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(securityHeadersMiddleware)
	r.Use(corsMiddleware(deps.CORSOrigins))

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeStatus(w, http.StatusOK, map[string]any{"ok": true, "status": "up"})
	})

	r.Get("/ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := deps.Pool.Ping(ctx); err != nil {
			writeStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "status": "db_unavailable"})
			return
		}
		writeStatus(w, http.StatusOK, map[string]any{"ok": true, "status": "ready"})
	})

	// Phase 4: WebSocket entrypoint without the HTTP timeout middleware
	r.Get("/ws", deps.WSHub.HandleServeWS)

	r.Route("/api", func(api chi.Router) {
		// Public OIDC and mailbox OAuth callback endpoints
		api.Group(func(pub chi.Router) {
			pub.Use(middleware.Timeout(35 * time.Second))
			pub.Get("/auth/oidc/config", deps.AuthHandler.Config)
			pub.Post("/auth/oidc/start", deps.AuthHandler.Start)
			pub.Get("/auth/oidc/callback", deps.AuthHandler.Callback)
			pub.Post("/auth/oidc/exchange", deps.AuthHandler.Exchange)
			pub.Get("/accounts/oauth/callback", deps.AccountHandler.OAuthCallback)
		})

		// Authenticated regular APIs (35s timeout)
		api.Group(func(authed chi.Router) {
			authed.Use(middleware.Timeout(35 * time.Second))
			authed.Use(deps.AuthHandler.Middleware)
			authed.Post("/auth/logout", deps.AuthHandler.Logout)
			authed.Get("/users/me", deps.AuthHandler.Me)
			authed.Post("/ws/ticket", deps.WSHub.HandleIssueTicket)

			// Phase 2: mailbox provider presets and multi-account management
			authed.Get("/providers", deps.AccountHandler.Providers)
			authed.Get("/accounts", deps.AccountHandler.List)
			authed.Post("/accounts", deps.AccountHandler.Create)
			authed.Post("/accounts/oauth/start", deps.AccountHandler.OAuthStart)
			authed.Get("/accounts/{id}", deps.AccountHandler.Get)
			authed.Put("/accounts/{id}", deps.AccountHandler.Update)
			authed.Delete("/accounts/{id}", deps.AccountHandler.Delete)
			authed.Post("/accounts/{id}/test", deps.AccountHandler.Test)
			authed.Post("/accounts/{id}/reconnect", deps.AccountHandler.Reconnect)

			// Phase 3: folders, incremental sync, list, body, attachment metadata, batch actions
			authed.Get("/accounts/{id}/folders", deps.IMAPHandler.ListFolders)
			authed.Post("/accounts/{id}/sync", deps.IMAPHandler.Sync)
			authed.Get("/accounts/{id}/sync/status", deps.IMAPHandler.SyncStatus)
			authed.Get("/accounts/{id}/messages", deps.IMAPHandler.ListMessages)
			authed.Get("/accounts/{id}/messages/search", deps.IMAPHandler.SearchMessages)
			authed.Get("/accounts/{id}/messages/{uid}/body", deps.IMAPHandler.GetMessageBody)
			authed.Get("/accounts/{id}/messages/{uid}/attachments", deps.IMAPHandler.ListAttachments)
			authed.Post("/accounts/{id}/messages/actions", deps.IMAPHandler.BatchAction)
		})

		// Phase 4: send endpoint with attachment upload and conditional IMAP APPEND (90s)
		api.Group(func(send chi.Router) {
			send.Use(middleware.Timeout(90 * time.Second))
			send.Use(deps.AuthHandler.Middleware)
			send.Post("/accounts/{id}/send", deps.SMTPHandler.Send)
		})

		// Phase 3: streaming large attachment download (120s timeout)
		api.Group(func(stream chi.Router) {
			stream.Use(middleware.Timeout(imap.AttachmentStreamTimeout))
			stream.Use(deps.AuthHandler.Middleware)
			stream.Get("/accounts/{id}/messages/{uid}/attachments/{partId}", deps.IMAPHandler.DownloadAttachment)
		})
	})

	return r
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

func corsMiddleware(allowed []string) func(http.Handler) http.Handler {
	set := make(map[string]struct{}, len(allowed))
	for _, o := range allowed {
		set[strings.ToLower(strings.TrimRight(o, "/"))] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := strings.TrimRight(r.Header.Get("Origin"), "/")
			if origin != "" {
				if _, ok := set[strings.ToLower(origin)]; ok {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					w.Header().Set("Vary", "Origin")
					w.Header().Set("Access-Control-Allow-Credentials", "true")
					w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept")
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
					w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition, X-Mgl-Attachment-Dangerous")
				}
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func writeStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
