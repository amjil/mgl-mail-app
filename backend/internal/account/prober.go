package account

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/amjil/mgl-mail/backend/internal/crypto"
	"github.com/amjil/mgl-mail/backend/internal/security"
)

type ProbeResult struct {
	IMAPOK     bool   `json:"imap_ok"`
	SMTPOK     bool   `json:"smtp_ok"`
	IMAPError  string `json:"imap_error,omitempty"`
	SMTPError  string `json:"smtp_error,omitempty"`
	DurationMs int64  `json:"duration_ms"`
}

type Prober struct {
	dialer *security.SafeDialer
}

func NewProber(dialer *security.SafeDialer) *Prober {
	return &Prober{dialer: dialer}
}

func (p *Prober) TestAccount(ctx context.Context, acc *Account, creds crypto.Credentials) ProbeResult {
	start := time.Now()
	probeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	var res ProbeResult
	if err := p.TestIMAP(probeCtx, acc, creds); err != nil {
		res.IMAPError = err.Error()
	} else {
		res.IMAPOK = true
	}

	if err := p.TestSMTP(probeCtx, acc, creds); err != nil {
		res.SMTPError = err.Error()
	} else {
		res.SMTPOK = true
	}

	res.DurationMs = time.Since(start).Milliseconds()
	return res
}

func (p *Prober) TestIMAP(ctx context.Context, acc *Account, creds crypto.Credentials) error {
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
			return fmt.Errorf("imap dial tls: %w", err)
		}
		stopWatch := bindConnDeadline(ctx, conn, 20*time.Second)
		defer stopWatch()
		c = imapclient.New(conn, nil)
	case "starttls":
		conn, err = p.dialer.DialContext(ctx, acc.IMAPHost, acc.IMAPPort, "imap")
		if err != nil {
			return fmt.Errorf("imap dial: %w", err)
		}
		stopWatch := bindConnDeadline(ctx, conn, 20*time.Second)
		defer stopWatch()
		c, err = imapclient.NewStartTLS(conn, &imapclient.Options{TLSConfig: tlsCfg})
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("imap starttls: %w", err)
		}
	default:
		return fmt.Errorf("unsupported imap tls mode %q", acc.IMAPTLSMode)
	}
	defer c.Close()

	switch acc.AuthType {
	case "oauth2":
		if creds.AccessToken == "" {
			return errors.New("missing oauth2 access token")
		}
		if err := c.Authenticate(newXOAuth2Client(acc.Username, creds.AccessToken)); err != nil {
			return fmt.Errorf("imap xoauth2 failed: %w", err)
		}
	case "password":
		if creds.Password == "" {
			return errors.New("missing password")
		}
		if err := c.Login(acc.Username, creds.Password).Wait(); err != nil {
			return fmt.Errorf("imap login failed: %w", err)
		}
	default:
		return fmt.Errorf("unsupported auth type %q", acc.AuthType)
	}

	// NetEase 163 / 126 / yeah.net require an RFC 2971 ID after login, otherwise SELECT/LIST is rejected
	if acc.RequireIMAPID || RequiresIMAPID(acc.Provider, acc.IMAPHost) {
		_, _ = c.ID(&imap.IDData{
			Name:    "mgl-mail",
			Version: "1.0",
			Vendor:  "Amjil",
		}).Wait()
	}

	if err := c.Noop().Wait(); err != nil {
		return fmt.Errorf("imap noop failed: %w", err)
	}
	_ = c.Logout().Wait()
	return nil
}

func (p *Prober) TestSMTP(ctx context.Context, acc *Account, creds crypto.Credentials) error {
	var (
		conn net.Conn
		err  error
	)

	tlsCfg := &tls.Config{
		ServerName: acc.SMTPHost,
		MinVersion: tls.VersionTLS12,
	}

	switch acc.SMTPTLSMode {
	case "ssl":
		conn, err = p.dialer.DialTLSContext(ctx, acc.SMTPHost, acc.SMTPPort, "smtp")
		if err != nil {
			return fmt.Errorf("smtp dial tls: %w", err)
		}
	case "starttls":
		conn, err = p.dialer.DialContext(ctx, acc.SMTPHost, acc.SMTPPort, "smtp")
		if err != nil {
			return fmt.Errorf("smtp dial: %w", err)
		}
	default:
		return fmt.Errorf("unsupported smtp tls mode %q", acc.SMTPTLSMode)
	}
	stopWatch := bindConnDeadline(ctx, conn, 20*time.Second)
	defer stopWatch()

	client, err := smtp.NewClient(conn, acc.SMTPHost)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp handshake: %w", err)
	}
	defer client.Close()

	if acc.SMTPTLSMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("smtp server does not support STARTTLS")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}

	switch acc.AuthType {
	case "oauth2":
		if creds.AccessToken == "" {
			return errors.New("missing oauth2 access token")
		}
		if err := client.Auth(&xoauth2SMTPAuth{username: acc.Username, token: creds.AccessToken}); err != nil {
			return fmt.Errorf("smtp xoauth2 failed: %w", err)
		}
	case "password":
		if creds.Password == "" {
			return errors.New("missing password")
		}
		_, mechParam := client.Extension("AUTH")
		mechs := strings.ToUpper(mechParam)
		var authImpl smtp.Auth
		if strings.Contains(mechs, "PLAIN") || mechs == "" {
			authImpl = smtp.PlainAuth("", acc.Username, creds.Password, acc.SMTPHost)
		} else if strings.Contains(mechs, "LOGIN") {
			authImpl = &loginSMTPAuth{username: acc.Username, password: creds.Password}
		} else {
			authImpl = smtp.PlainAuth("", acc.Username, creds.Password, acc.SMTPHost)
		}
		if err := client.Auth(authImpl); err != nil {
			return fmt.Errorf("smtp auth failed: %w", err)
		}
	default:
		return fmt.Errorf("unsupported auth type %q", acc.AuthType)
	}

	if err := client.Noop(); err != nil {
		return fmt.Errorf("smtp noop failed: %w", err)
	}
	_ = client.Quit()
	return nil
}

func bindConnDeadline(ctx context.Context, conn net.Conn, fallback time.Duration) func() {
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(fallback)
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
