package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/amjil/mgl-mail/backend/internal/crypto"
	"github.com/amjil/mgl-mail/backend/internal/security"
)

var ErrValidation = errors.New("validation error")

type CreateInput struct {
	AccountName   string `json:"account_name"`
	EmailAddress  string `json:"email_address"`
	Provider      string `json:"provider"`
	IMAPHost      string `json:"imap_host"`
	IMAPPort      int    `json:"imap_port"`
	IMAPTLSMode   string `json:"imap_tls_mode"`
	SMTPHost      string `json:"smtp_host"`
	SMTPPort      int    `json:"smtp_port"`
	SMTPTLSMode   string `json:"smtp_tls_mode"`
	Username      string `json:"username"`
	Password      string `json:"password"`
	AutoSavesSent *bool  `json:"auto_saves_sent,omitempty"`
	RequireIMAPID *bool  `json:"require_imap_id,omitempty"`
	SkipProbe     bool   `json:"skip_probe,omitempty"`
}

type UpdateInput struct {
	AccountName   string `json:"account_name"`
	EmailAddress  string `json:"email_address"`
	Provider      string `json:"provider"`
	IMAPHost      string `json:"imap_host"`
	IMAPPort      int    `json:"imap_port"`
	IMAPTLSMode   string `json:"imap_tls_mode"`
	SMTPHost      string `json:"smtp_host"`
	SMTPPort      int    `json:"smtp_port"`
	SMTPTLSMode   string `json:"smtp_tls_mode"`
	Username      string `json:"username"`
	Password      string `json:"password,omitempty"` // Leave empty to keep existing credentials
	AutoSavesSent *bool  `json:"auto_saves_sent,omitempty"`
	RequireIMAPID *bool  `json:"require_imap_id,omitempty"`
	Status        string `json:"status,omitempty"` // active | disabled
}

type Service struct {
	store   *Store
	keyring *crypto.KeyRing
	dialer  *security.SafeDialer
	prober  *Prober
	oauth   *OAuthManager
	onEvict func(uuid.UUID)
}

func (s *Service) SetEvictFunc(fn func(uuid.UUID)) {
	s.onEvict = fn
}

func (s *Service) EvictConnection(accountID uuid.UUID) {
	if s.onEvict != nil {
		s.onEvict(accountID)
	}
}

func NewService(store *Store, keyring *crypto.KeyRing, dialer *security.SafeDialer, prober *Prober, oauth *OAuthManager) *Service {
	return &Service{
		store:   store,
		keyring: keyring,
		dialer:  dialer,
		prober:  prober,
		oauth:   oauth,
	}
}

func (s *Service) List(ctx context.Context, userID uuid.UUID) ([]*Account, error) {
	return s.store.ListByUser(ctx, userID)
}

func (s *Service) Get(ctx context.Context, userID, accountID uuid.UUID) (*Account, error) {
	return s.store.GetByID(ctx, userID, accountID)
}

func (s *Service) CreatePasswordAccount(ctx context.Context, userID uuid.UUID, in CreateInput) (*Account, *ProbeResult, error) {
	acc, err := s.normalizeCreate(userID, in)
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(in.Password) == "" {
		return nil, nil, fmt.Errorf("%w: password is required", ErrValidation)
	}

	creds := crypto.Credentials{Password: in.Password}
	var probe *ProbeResult
	if !in.SkipProbe {
		r := s.prober.TestAccount(ctx, acc, creds)
		probe = &r
		if !r.IMAPOK || !r.SMTPOK {
			return nil, probe, fmt.Errorf("%w: connection test failed (imap=%v, smtp=%v)", ErrValidation, r.IMAPOK, r.SMTPOK)
		}
	}

	ct, keyVer, err := s.keyring.Encrypt(userID, acc.ID, creds)
	if err != nil {
		return nil, probe, err
	}
	acc.CredentialKeyVersion = keyVer
	acc.EncryptedCredentials = ct
	acc.Status = "active"

	saved, err := s.store.Create(ctx, acc)
	if err != nil {
		return nil, probe, err
	}
	return saved, probe, nil
}

func (s *Service) Update(ctx context.Context, userID, accountID uuid.UUID, in UpdateInput) (*Account, error) {
	existing, err := s.store.GetByID(ctx, userID, accountID)
	if err != nil {
		return nil, err
	}

	if v := strings.TrimSpace(in.AccountName); v != "" {
		existing.AccountName = v
	}
	if v := strings.TrimSpace(in.EmailAddress); v != "" {
		if _, err := mail.ParseAddress(v); err != nil {
			return nil, fmt.Errorf("%w: invalid email_address", ErrValidation)
		}
		existing.EmailAddress = v
	}
	if v := strings.ToLower(strings.TrimSpace(in.Provider)); v != "" {
		existing.Provider = v
	}
	if v := strings.TrimSpace(in.IMAPHost); v != "" {
		existing.IMAPHost = v
	}
	if in.IMAPPort > 0 {
		existing.IMAPPort = in.IMAPPort
	}
	if v := strings.ToLower(strings.TrimSpace(in.IMAPTLSMode)); v != "" {
		existing.IMAPTLSMode = v
	}
	if v := strings.TrimSpace(in.SMTPHost); v != "" {
		existing.SMTPHost = v
	}
	if in.SMTPPort > 0 {
		existing.SMTPPort = in.SMTPPort
	}
	if v := strings.ToLower(strings.TrimSpace(in.SMTPTLSMode)); v != "" {
		existing.SMTPTLSMode = v
	}
	if v := strings.TrimSpace(in.Username); v != "" {
		existing.Username = v
	}
	if in.AutoSavesSent != nil {
		existing.AutoSavesSent = *in.AutoSavesSent
	}
	if in.RequireIMAPID != nil {
		existing.RequireIMAPID = *in.RequireIMAPID
	}
	if in.Status == "active" || in.Status == "disabled" {
		existing.Status = in.Status
	}

	if err := s.validateHostConfig(existing); err != nil {
		return nil, err
	}

	// Re-encrypt only when a new password is submitted or the key version is stale.
	if existing.AuthType == "password" && in.Password != "" {
		ct, ver, err := s.keyring.Encrypt(userID, accountID, crypto.Credentials{Password: in.Password})
		if err != nil {
			return nil, err
		}
		existing.CredentialKeyVersion = ver
		existing.EncryptedCredentials = ct
		existing.LastError = ""
		if existing.Status == "auth_error" {
			existing.Status = "active"
		}
	} else if s.keyring.NeedsRotation(existing.CredentialKeyVersion) {
		creds, err := s.keyring.Decrypt(userID, accountID, existing.CredentialKeyVersion, existing.EncryptedCredentials)
		if err == nil {
			if ct, ver, encErr := s.keyring.Encrypt(userID, accountID, creds); encErr == nil {
				existing.CredentialKeyVersion = ver
				existing.EncryptedCredentials = ct
			}
		}
	}

	updated, err := s.store.Update(ctx, existing)
	if err != nil {
		return nil, err
	}
	s.EvictConnection(accountID)
	return updated, nil
}

func (s *Service) Delete(ctx context.Context, userID, accountID uuid.UUID) error {
	if err := s.store.Delete(ctx, userID, accountID); err != nil {
		return err
	}
	s.EvictConnection(accountID)
	return nil
}

// ResolveFreshCredentials decrypts credentials and refreshes OAuth2 tokens that are near expiry,
// then writes the new ciphertext back. Used by Phase 2 probing and Phase 3 IMAP/SMTP.
func (s *Service) ResolveFreshCredentials(ctx context.Context, acc *Account) (crypto.Credentials, error) {
	creds, err := s.keyring.Decrypt(acc.UserID, acc.ID, acc.CredentialKeyVersion, acc.EncryptedCredentials)
	if err != nil {
		return crypto.Credentials{}, err
	}

	updated := false
	if acc.AuthType == "oauth2" && (creds.AccessToken == "" || (!creds.Expiry.IsZero() && time.Until(creds.Expiry) < 2*time.Minute)) {
		refreshed, err := s.oauth.RefreshAccessToken(ctx, acc.Provider, creds.RefreshToken)
		if err != nil {
			_ = s.store.UpdateStatus(ctx, acc.UserID, acc.ID, "auth_error", "oauth refresh failed: "+err.Error())
			return crypto.Credentials{}, err
		}
		creds = refreshed
		updated = true
	}

	if updated || s.keyring.NeedsRotation(acc.CredentialKeyVersion) {
		ct, ver, encErr := s.keyring.Encrypt(acc.UserID, acc.ID, creds)
		if encErr == nil {
			var exp *time.Time
			if !creds.Expiry.IsZero() {
				e := creds.Expiry
				exp = &e
			}
			_ = s.store.UpdateCredentials(ctx, acc.UserID, acc.ID, ver, ct, exp)
			acc.CredentialKeyVersion = ver
			acc.EncryptedCredentials = ct
			acc.OAuthExpiresAt = exp
		}
	}

	return creds, nil
}

func (s *Service) TestAndUpdateStatus(ctx context.Context, userID, accountID uuid.UUID) (*Account, ProbeResult, error) {
	acc, err := s.store.GetByID(ctx, userID, accountID)
	if err != nil {
		return nil, ProbeResult{}, err
	}
	creds, err := s.ResolveFreshCredentials(ctx, acc)
	if err != nil {
		return acc, ProbeResult{IMAPError: err.Error(), SMTPError: err.Error()}, nil
	}

	res := s.prober.TestAccount(ctx, acc, creds)
	if res.IMAPOK && res.SMTPOK {
		_ = s.store.UpdateStatus(ctx, userID, accountID, "active", "")
		acc.Status = "active"
		acc.LastError = ""
	} else {
		msg := strings.TrimSpace(strings.Join([]string{res.IMAPError, res.SMTPError}, "; "))
		msg = strings.Trim(msg, "; ")
		_ = s.store.UpdateStatus(ctx, userID, accountID, "auth_error", msg)
		acc.Status = "auth_error"
		acc.LastError = msg
	}
	return acc, res, nil
}

// StartOAuthBind starts a Gmail / Outlook OAuth 2.0 account bind or reauthorization.
func (s *Service) StartOAuthBind(ctx context.Context, userID uuid.UUID, provider, accountName, redirectURI string, accountID *uuid.UUID) (string, error) {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p != "gmail" && p != "outlook" {
		return "", fmt.Errorf("%w: oauth only supports gmail or outlook", ErrValidation)
	}
	if err := s.oauth.ValidateRedirectURI(redirectURI); err != nil {
		return "", fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if accountID != nil {
		if _, err := s.store.GetByID(ctx, userID, *accountID); err != nil {
			return "", err
		}
	}

	state, err := newRandomToken(32)
	if err != nil {
		return "", err
	}
	verifier, err := newRandomToken(32)
	if err != nil {
		return "", err
	}

	authURL, err := s.oauth.BuildAuthorizeURL(p, state, verifier)
	if err != nil {
		return "", err
	}

	if err := s.store.CreateOAuthState(ctx, OAuthBindState{
		State:         state,
		UserID:        userID,
		AccountID:     accountID,
		Provider:      p,
		AccountName:   strings.TrimSpace(accountName),
		PKCEVerifier:  verifier,
		FERedirectURI: redirectURI,
		ExpiresAt:     time.Now().Add(10 * time.Minute),
	}); err != nil {
		return "", err
	}
	return authURL, nil
}

func (s *Service) HandleOAuthCallback(ctx context.Context, state, code, providerErr string) (string, error) {
	if state == "" {
		return "", ErrInvalidOAuthState
	}
	st, err := s.store.ConsumeOAuthState(ctx, state)
	if err != nil {
		return "", ErrInvalidOAuthState
	}
	if providerErr != "" {
		return appendAccountOAuthResult(st.FERedirectURI, st.AccountID, "error", providerErr), nil
	}
	if code == "" {
		return appendAccountOAuthResult(st.FERedirectURI, st.AccountID, "error", "missing_code"), nil
	}

	creds, email, err := s.oauth.ExchangeCode(ctx, st.Provider, code, st.PKCEVerifier)
	if err != nil {
		slog.Warn("mail oauth code exchange failed", "provider", st.Provider, "err", err)
		return appendAccountOAuthResult(st.FERedirectURI, st.AccountID, "error", "exchange_failed"), nil
	}

	preset, ok := FindPreset(st.Provider)
	if !ok {
		return appendAccountOAuthResult(st.FERedirectURI, st.AccountID, "error", "unsupported_provider"), nil
	}

	var exp *time.Time
	if !creds.Expiry.IsZero() {
		e := creds.Expiry
		exp = &e
	}

	if st.AccountID != nil {
		// Reauthorize an existing account
		ct, ver, err := s.keyring.Encrypt(st.UserID, *st.AccountID, creds)
		if err != nil {
			return appendAccountOAuthResult(st.FERedirectURI, st.AccountID, "error", "encrypt_failed"), nil
		}
		if err := s.store.UpdateCredentials(ctx, st.UserID, *st.AccountID, ver, ct, exp); err != nil {
			return appendAccountOAuthResult(st.FERedirectURI, st.AccountID, "error", "save_failed"), nil
		}
		_ = s.store.UpdateStatus(ctx, st.UserID, *st.AccountID, "active", "")
		return appendAccountOAuthResult(st.FERedirectURI, st.AccountID, "ok", ""), nil
	}

	// Create a new OAuth mailbox account
	accID := uuid.New()
	name := st.AccountName
	if name == "" {
		name = email
	}
	ct, ver, err := s.keyring.Encrypt(st.UserID, accID, creds)
	if err != nil {
		return appendAccountOAuthResult(st.FERedirectURI, nil, "error", "encrypt_failed"), nil
	}

	acc := &Account{
		ID:                   accID,
		UserID:               st.UserID,
		AccountName:          name,
		EmailAddress:         email,
		Provider:             preset.ID,
		IMAPHost:             preset.IMAPHost,
		IMAPPort:             preset.IMAPPort,
		IMAPTLSMode:          preset.IMAPTLSMode,
		SMTPHost:             preset.SMTPHost,
		SMTPPort:             preset.SMTPPort,
		SMTPTLSMode:          preset.SMTPTLSMode,
		Username:             email,
		AuthType:             "oauth2",
		CredentialKeyVersion: ver,
		EncryptedCredentials: ct,
		OAuthExpiresAt:       exp,
		AutoSavesSent:        preset.AutoSavesSent,
		RequireIMAPID:        preset.RequireIMAPID,
		Status:               "active",
	}
	if _, err := s.store.Create(ctx, acc); err != nil {
		return appendAccountOAuthResult(st.FERedirectURI, nil, "error", "save_failed"), nil
	}
	return appendAccountOAuthResult(st.FERedirectURI, &accID, "ok", ""), nil
}

func (s *Service) normalizeCreate(userID uuid.UUID, in CreateInput) (*Account, error) {
	email := strings.TrimSpace(in.EmailAddress)
	if _, err := mail.ParseAddress(email); err != nil {
		return nil, fmt.Errorf("%w: valid email_address is required", ErrValidation)
	}

	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider == "" {
		provider = "custom"
	}
	preset, hasPreset := FindPreset(provider)

	acc := &Account{
		ID:           uuid.New(),
		UserID:       userID,
		AccountName:  strings.TrimSpace(in.AccountName),
		EmailAddress: email,
		Provider:     provider,
		IMAPHost:     strings.TrimSpace(in.IMAPHost),
		IMAPPort:     in.IMAPPort,
		IMAPTLSMode:  strings.ToLower(strings.TrimSpace(in.IMAPTLSMode)),
		SMTPHost:     strings.TrimSpace(in.SMTPHost),
		SMTPPort:     in.SMTPPort,
		SMTPTLSMode:  strings.ToLower(strings.TrimSpace(in.SMTPTLSMode)),
		Username:     strings.TrimSpace(in.Username),
		AuthType:     "password",
	}

	if hasPreset {
		if acc.IMAPHost == "" {
			acc.IMAPHost = preset.IMAPHost
		}
		if acc.IMAPPort == 0 {
			acc.IMAPPort = preset.IMAPPort
		}
		if acc.IMAPTLSMode == "" {
			acc.IMAPTLSMode = preset.IMAPTLSMode
		}
		if acc.SMTPHost == "" {
			acc.SMTPHost = preset.SMTPHost
		}
		if acc.SMTPPort == 0 {
			acc.SMTPPort = preset.SMTPPort
		}
		if acc.SMTPTLSMode == "" {
			acc.SMTPTLSMode = preset.SMTPTLSMode
		}
		acc.AutoSavesSent = preset.AutoSavesSent
		acc.RequireIMAPID = preset.RequireIMAPID
	}

	if acc.AccountName == "" {
		acc.AccountName = email
	}
	if acc.Username == "" {
		acc.Username = email
	}
	if in.AutoSavesSent != nil {
		acc.AutoSavesSent = *in.AutoSavesSent
	}
	if in.RequireIMAPID != nil {
		acc.RequireIMAPID = *in.RequireIMAPID
	} else if RequiresIMAPID(acc.Provider, acc.IMAPHost) {
		acc.RequireIMAPID = true
	}

	if err := s.validateHostConfig(acc); err != nil {
		return nil, err
	}
	return acc, nil
}

func (s *Service) validateHostConfig(acc *Account) error {
	if acc.IMAPTLSMode != "ssl" && acc.IMAPTLSMode != "starttls" {
		return fmt.Errorf("%w: imap_tls_mode must be ssl or starttls", ErrValidation)
	}
	if acc.SMTPTLSMode != "ssl" && acc.SMTPTLSMode != "starttls" {
		return fmt.Errorf("%w: smtp_tls_mode must be ssl or starttls", ErrValidation)
	}
	if err := s.dialer.ValidateMailTarget(acc.IMAPHost, acc.IMAPPort, "imap"); err != nil {
		return fmt.Errorf("%w: invalid imap target: %v", ErrValidation, err)
	}
	if err := s.dialer.ValidateMailTarget(acc.SMTPHost, acc.SMTPPort, "smtp"); err != nil {
		return fmt.Errorf("%w: invalid smtp target: %v", ErrValidation, err)
	}
	return nil
}
