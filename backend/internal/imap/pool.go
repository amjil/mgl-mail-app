package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"

	"github.com/amjil/mgl-mail/backend/internal/account"
	"github.com/amjil/mgl-mail/backend/internal/crypto"
	"github.com/amjil/mgl-mail/backend/internal/security"
)

const (
	DefaultMaxConnsPerAccount = 2
	DefaultIdleTimeout        = 60 * time.Second
	DefaultReadTimeout        = 30 * time.Second
	DefaultMaxRetries         = 3
)

type AuthError struct {
	Err error
}

func (e *AuthError) Error() string { return e.Err.Error() }
func (e *AuthError) Unwrap() error { return e.Err }

type pooledConn struct {
	client   *imapclient.Client
	rawConn  net.Conn
	lastUsed time.Time
}

type accountPool struct {
	sem  chan struct{}
	mu   sync.Mutex
	idle []*pooledConn
}

type Pool struct {
	dialer      *security.SafeDialer
	maxConns    int
	idleTimeout time.Duration
	readTimeout time.Duration

	mu       sync.Mutex
	accounts map[uuid.UUID]*accountPool
}

func NewPool(dialer *security.SafeDialer) *Pool {
	return &Pool{
		dialer:      dialer,
		maxConns:    DefaultMaxConnsPerAccount,
		idleTimeout: DefaultIdleTimeout,
		readTimeout: DefaultReadTimeout,
		accounts:    make(map[uuid.UUID]*accountPool),
	}
}

func (p *Pool) StartReaper(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				p.CloseAll()
				return
			case <-ticker.C:
				p.reapIdle()
			}
		}
	}()
}

func (p *Pool) getAccountPool(accountID uuid.UUID) *accountPool {
	p.mu.Lock()
	defer p.mu.Unlock()
	ap, ok := p.accounts[accountID]
	if !ok {
		ap = &accountPool{
			sem: make(chan struct{}, p.maxConns),
		}
		p.accounts[accountID] = ap
	}
	return ap
}

// Evict immediately closes and removes all idle connections for the given account.
func (p *Pool) Evict(accountID uuid.UUID) {
	p.mu.Lock()
	ap, ok := p.accounts[accountID]
	p.mu.Unlock()
	if !ok {
		return
	}
	ap.mu.Lock()
	conns := ap.idle
	ap.idle = nil
	ap.mu.Unlock()
	for _, pc := range conns {
		closePooledConn(pc)
	}
}

func (p *Pool) CloseAll() {
	p.mu.Lock()
	all := make([]*accountPool, 0, len(p.accounts))
	for _, ap := range p.accounts {
		all = append(all, ap)
	}
	p.accounts = make(map[uuid.UUID]*accountPool)
	p.mu.Unlock()

	for _, ap := range all {
		ap.mu.Lock()
		conns := ap.idle
		ap.idle = nil
		ap.mu.Unlock()
		for _, pc := range conns {
			closePooledConn(pc)
		}
	}
}

func (p *Pool) reapIdle() {
	p.mu.Lock()
	pools := make([]*accountPool, 0, len(p.accounts))
	for _, ap := range p.accounts {
		pools = append(pools, ap)
	}
	p.mu.Unlock()

	cutoff := time.Now().Add(-p.idleTimeout)
	for _, ap := range pools {
		var expired []*pooledConn
		ap.mu.Lock()
		kept := ap.idle[:0]
		for _, pc := range ap.idle {
			if pc.lastUsed.Before(cutoff) {
				expired = append(expired, pc)
			} else {
				kept = append(kept, pc)
			}
		}
		ap.idle = kept
		ap.mu.Unlock()
		for _, pc := range expired {
			closePooledConn(pc)
		}
	}
}

// WithClient borrows an authenticated IMAP connection, runs fn, and discards the connection on error or cancellation.
func (p *Pool) WithClient(
	ctx context.Context,
	acc *account.Account,
	creds crypto.Credentials,
	opTimeout time.Duration,
	fn func(c *imapclient.Client) error,
) error {
	if opTimeout <= 0 {
		opTimeout = p.readTimeout
	}
	ap := p.getAccountPool(acc.ID)

	// Per-account concurrency cap.
	select {
	case ap.sem <- struct{}{}:
		defer func() { <-ap.sem }()
	case <-ctx.Done():
		return ctx.Err()
	}

	pc, err := p.acquire(ctx, ap, acc, creds)
	if err != nil {
		return err
	}

	stopWatch := watchDeadline(ctx, pc.rawConn, opTimeout)
	err = fn(pc.client)
	stopWatch()

	// Do not return the connection to the pool after an error or cancellation.
	if err != nil || ctx.Err() != nil {
		closePooledConn(pc)
		return err
	}

	_ = pc.rawConn.SetDeadline(time.Time{})
	pc.lastUsed = time.Now()

	ap.mu.Lock()
	if len(ap.idle) < p.maxConns {
		ap.idle = append(ap.idle, pc)
		ap.mu.Unlock()
		return nil
	}
	ap.mu.Unlock()
	closePooledConn(pc)
	return nil
}

func (p *Pool) acquire(ctx context.Context, ap *accountPool, acc *account.Account, creds crypto.Credentials) (*pooledConn, error) {
	// Prefer a healthy idle connection.
	for {
		ap.mu.Lock()
		n := len(ap.idle)
		if n == 0 {
			ap.mu.Unlock()
			break
		}
		pc := ap.idle[n-1]
		ap.idle = ap.idle[:n-1]
		ap.mu.Unlock()

		if time.Since(pc.lastUsed) > p.idleTimeout {
			closePooledConn(pc)
			continue
		}
		stop := watchDeadline(ctx, pc.rawConn, 5*time.Second)
		err := pc.client.Noop().Wait()
		stop()
		if err == nil {
			_ = pc.rawConn.SetDeadline(time.Time{})
			return pc, nil
		}
		closePooledConn(pc)
	}

	// Open a new connection with exponential backoff; abort immediately on auth errors.
	var lastErr error
	backoff := 300 * time.Millisecond
	for attempt := 0; attempt < DefaultMaxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
				backoff *= 2
			}
		}

		pc, err := p.dialAndAuth(ctx, acc, creds)
		if err == nil {
			return pc, nil
		}
		lastErr = err
		var authErr *AuthError
		if errors.As(err, &authErr) || errors.Is(err, security.ErrBlockedHost) || errors.Is(err, security.ErrBlockedPort) || ctx.Err() != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func (p *Pool) dialAndAuth(ctx context.Context, acc *account.Account, creds crypto.Credentials) (*pooledConn, error) {
	var (
		conn net.Conn
		c    *imapclient.Client
		err  error
	)

	tlsCfg := &tls.Config{
		ServerName: acc.IMAPHost,
		MinVersion: tls.VersionTLS12,
	}

	switch acc.IMAPTLSMode {
	case "ssl":
		conn, err = p.dialer.DialTLSContext(ctx, acc.IMAPHost, acc.IMAPPort, "imap")
		if err != nil {
			return nil, fmt.Errorf("imap dial tls: %w", err)
		}
		stop := watchDeadline(ctx, conn, 15*time.Second)
		c = imapclient.New(conn, nil)
		stop()
	case "starttls":
		conn, err = p.dialer.DialContext(ctx, acc.IMAPHost, acc.IMAPPort, "imap")
		if err != nil {
			return nil, fmt.Errorf("imap dial: %w", err)
		}
		stop := watchDeadline(ctx, conn, 15*time.Second)
		c, err = imapclient.NewStartTLS(conn, &imapclient.Options{TLSConfig: tlsCfg})
		stop()
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("imap starttls: %w", err)
		}
	default:
		return nil, fmt.Errorf("unsupported imap tls mode %q", acc.IMAPTLSMode)
	}

	stopAuth := watchDeadline(ctx, conn, 15*time.Second)
	switch acc.AuthType {
	case "oauth2":
		if creds.AccessToken == "" {
			stopAuth()
			_ = c.Close()
			return nil, &AuthError{Err: errors.New("missing oauth2 access token")}
		}
		if err := c.Authenticate(account.NewXOAuth2Client(acc.Username, creds.AccessToken)); err != nil {
			stopAuth()
			_ = c.Close()
			return nil, &AuthError{Err: fmt.Errorf("imap xoauth2 failed: %w", err)}
		}
	case "password":
		if creds.Password == "" {
			stopAuth()
			_ = c.Close()
			return nil, &AuthError{Err: errors.New("missing password")}
		}
		if err := c.Login(acc.Username, creds.Password).Wait(); err != nil {
			stopAuth()
			_ = c.Close()
			return nil, classifyAuthError(err)
		}
	default:
		stopAuth()
		_ = c.Close()
		return nil, &AuthError{Err: fmt.Errorf("unsupported auth type %q", acc.AuthType)}
	}
	stopAuth()

	// 163 / 126 / yeah.net require an RFC 2971 ID immediately after login.
	if acc.RequireIMAPID || account.RequiresIMAPID(acc.Provider, acc.IMAPHost) {
		stopID := watchDeadline(ctx, conn, 5*time.Second)
		_, _ = c.ID(&goimap.IDData{
			Name:    "mgl-mail",
			Version: "1.0",
			Vendor:  "Amjil",
		}).Wait()
		stopID()
	}

	_ = conn.SetDeadline(time.Time{})
	return &pooledConn{
		client:   c,
		rawConn:  conn,
		lastUsed: time.Now(),
	}, nil
}

func classifyAuthError(err error) error {
	var imapErr *goimap.Error
	if errors.As(err, &imapErr) {
		// Treat an explicit NO/BAD login rejection as an auth error and do not retry.
		return &AuthError{Err: fmt.Errorf("imap login failed: %w", err)}
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "auth") || strings.Contains(msg, "login") || strings.Contains(msg, "password") {
		return &AuthError{Err: err}
	}
	return err
}

func closePooledConn(pc *pooledConn) {
	if pc == nil {
		return
	}
	if pc.rawConn != nil {
		_ = pc.rawConn.SetDeadline(time.Now().Add(2 * time.Second))
	}
	if pc.client != nil {
		_ = pc.client.Close()
	}
}

func watchDeadline(ctx context.Context, conn net.Conn, opTimeout time.Duration) func() {
	deadline := time.Now().Add(opTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-done:
		}
	}()
	return func() { close(done) }
}
