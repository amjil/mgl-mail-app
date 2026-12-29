package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	stdsmtp "net/smtp"
	"net/textproto"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/amjil/mgl-mail/backend/internal/account"
	"github.com/amjil/mgl-mail/backend/internal/crypto"
	"github.com/amjil/mgl-mail/backend/internal/security"
)

const (
	StatusSubmitted = "submitted"
	StatusFailed    = "failed"
	StatusUnknown   = "unknown"
)

var ErrValidation = errors.New("validation error")

type SentAppender interface {
	AppendSent(ctx context.Context, userID, accountID uuid.UUID, rawMIME []byte) (string, error)
}

type SendResult struct {
	Status      string `json:"status"` // submitted | failed | unknown
	MessageID   string `json:"message_id,omitempty"`
	SavedToSent bool   `json:"saved_to_sent"`
	SentFolder  string `json:"sent_folder,omitempty"`
	AppendError string `json:"append_error,omitempty"`
	Error       string `json:"error,omitempty"`
}

type Service struct {
	accounts *account.Service
	dialer   *security.SafeDialer
	appender SentAppender
}

func NewService(accounts *account.Service, dialer *security.SafeDialer, appender SentAppender) *Service {
	return &Service{
		accounts: accounts,
		dialer:   dialer,
		appender: appender,
	}
}

func (s *Service) Send(ctx context.Context, userID, accountID uuid.UUID, msg OutgoingMessage) (*SendResult, error) {
	acc, err := s.accounts.Get(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}
	if acc.Status == "disabled" {
		return nil, fmt.Errorf("%w: mail account is disabled", ErrValidation)
	}

	msg.FromAddress = acc.EmailAddress
	if strings.TrimSpace(msg.FromName) == "" {
		msg.FromName = acc.AccountName
	}

	built, err := BuildMessage(msg)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}

	creds, err := s.accounts.ResolveFreshCredentials(ctx, acc)
	if err != nil {
		return &SendResult{
			Status:    StatusFailed,
			MessageID: built.MessageID,
			Error:     "resolve credentials failed: " + err.Error(),
		}, nil
	}

	sendCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	status, sendErr := s.deliverSMTP(sendCtx, acc, creds, built.EnvelopeTo, built.Raw)
	res := &SendResult{
		Status:    status,
		MessageID: built.MessageID,
	}
	if sendErr != nil {
		res.Error = sendErr.Error()
		return res, nil
	}

	// After a successful submit, write a Sent copy only when the provider does not auto-save it.
	if acc.AutoSavesSent {
		res.SavedToSent = true
		return res, nil
	}
	if s.appender != nil {
		appendCtx, appendCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer appendCancel()
		folder, appErr := s.appender.AppendSent(appendCtx, userID, accountID, built.Raw)
		if appErr != nil {
			res.SavedToSent = false
			res.AppendError = appErr.Error()
		} else {
			res.SavedToSent = true
			res.SentFolder = folder
		}
	}
	return res, nil
}

func (s *Service) deliverSMTP(
	ctx context.Context,
	acc *account.Account,
	creds crypto.Credentials,
	recipients []string,
	rawMIME []byte,
) (string, error) {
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
		conn, err = s.dialer.DialTLSContext(ctx, acc.SMTPHost, acc.SMTPPort, "smtp")
		if err != nil {
			return StatusFailed, fmt.Errorf("smtp dial tls: %w", err)
		}
	case "starttls":
		conn, err = s.dialer.DialContext(ctx, acc.SMTPHost, acc.SMTPPort, "smtp")
		if err != nil {
			return StatusFailed, fmt.Errorf("smtp dial: %w", err)
		}
	default:
		return StatusFailed, fmt.Errorf("unsupported smtp tls mode %q", acc.SMTPTLSMode)
	}
	stopWatch := watchConnDeadline(ctx, conn, 55*time.Second)
	defer stopWatch()

	client, err := stdsmtp.NewClient(conn, acc.SMTPHost)
	if err != nil {
		_ = conn.Close()
		return StatusFailed, fmt.Errorf("smtp handshake: %w", err)
	}
	defer client.Close()

	if acc.SMTPTLSMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return StatusFailed, errors.New("smtp server does not support STARTTLS")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			return StatusFailed, fmt.Errorf("smtp starttls: %w", err)
		}
	}

	switch acc.AuthType {
	case "oauth2":
		if creds.AccessToken == "" {
			return StatusFailed, errors.New("missing oauth2 access token")
		}
		if err := client.Auth(account.NewXOAuth2SMTPAuth(acc.Username, creds.AccessToken)); err != nil {
			return StatusFailed, fmt.Errorf("smtp xoauth2 failed: %w", err)
		}
	case "password":
		if creds.Password == "" {
			return StatusFailed, errors.New("missing password")
		}
		_, mechParam := client.Extension("AUTH")
		mechs := strings.ToUpper(mechParam)
		var authImpl stdsmtp.Auth
		if strings.Contains(mechs, "PLAIN") || mechs == "" {
			authImpl = stdsmtp.PlainAuth("", acc.Username, creds.Password, acc.SMTPHost)
		} else if strings.Contains(mechs, "LOGIN") {
			authImpl = account.NewLoginSMTPAuth(acc.Username, creds.Password)
		} else {
			authImpl = stdsmtp.PlainAuth("", acc.Username, creds.Password, acc.SMTPHost)
		}
		if err := client.Auth(authImpl); err != nil {
			return StatusFailed, fmt.Errorf("smtp auth failed: %w", err)
		}
	default:
		return StatusFailed, fmt.Errorf("unsupported auth type %q", acc.AuthType)
	}

	if err := client.Mail(acc.EmailAddress); err != nil {
		return StatusFailed, fmt.Errorf("smtp MAIL FROM: %w", err)
	}
	for _, rcpt := range recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return StatusFailed, fmt.Errorf("smtp RCPT TO %s: %w", rcpt, err)
		}
	}

	wc, err := client.Data()
	if err != nil {
		return StatusFailed, fmt.Errorf("smtp DATA start: %w", err)
	}

	// During DATA transfer/commit, a network interrupt or timeout is unknown rather than a definite reject.
	if _, err := wc.Write(rawMIME); err != nil {
		_ = wc.Close()
		return classifyDataStageError(err), fmt.Errorf("smtp DATA write: %w", err)
	}
	if err := wc.Close(); err != nil {
		return classifyDataStageError(err), fmt.Errorf("smtp DATA commit: %w", err)
	}

	_ = client.Quit()
	return StatusSubmitted, nil
}

// classifyDataStageError distinguishes an explicit server reject (failed) from an uncertain transport error (unknown).
func classifyDataStageError(err error) string {
	var tpErr *textproto.Error
	if errors.As(err, &tpErr) {
		return StatusFailed
	}
	return StatusUnknown
}

func watchConnDeadline(ctx context.Context, conn net.Conn, fallback time.Duration) func() {
	deadline := time.Now().Add(fallback)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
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
