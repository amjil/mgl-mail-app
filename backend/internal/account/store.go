package account

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("account not found")

type Account struct {
	ID                   uuid.UUID  `json:"id"`
	UserID               uuid.UUID  `json:"user_id"`
	AccountName          string     `json:"account_name"`
	EmailAddress         string     `json:"email_address"`
	Provider             string     `json:"provider"`
	IMAPHost             string     `json:"imap_host"`
	IMAPPort             int        `json:"imap_port"`
	IMAPTLSMode          string     `json:"imap_tls_mode"`
	SMTPHost             string     `json:"smtp_host"`
	SMTPPort             int        `json:"smtp_port"`
	SMTPTLSMode          string     `json:"smtp_tls_mode"`
	Username             string     `json:"username"`
	AuthType             string     `json:"auth_type"`
	CredentialKeyVersion int16      `json:"-"`
	EncryptedCredentials []byte     `json:"-"`
	OAuthExpiresAt       *time.Time `json:"oauth_expires_at,omitempty"`
	AutoSavesSent        bool       `json:"auto_saves_sent"`
	RequireIMAPID        bool       `json:"require_imap_id"`
	Status               string     `json:"status"`
	LastError            string     `json:"last_error,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

type OAuthBindState struct {
	State         string
	UserID        uuid.UUID
	AccountID     *uuid.UUID
	Provider      string
	AccountName   string
	PKCEVerifier  string
	FERedirectURI string
	ExpiresAt     time.Time
}

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

const accountSelectCols = `
	id, user_id, account_name, email_address, provider,
	imap_host, imap_port, imap_tls_mode,
	smtp_host, smtp_port, smtp_tls_mode,
	username, auth_type, credential_key_version, encrypted_credentials,
	oauth_expires_at, auto_saves_sent, require_imap_id,
	status, COALESCE(last_error, ''), created_at, updated_at
`

func scanAccount(row pgx.Row) (*Account, error) {
	var a Account
	err := row.Scan(
		&a.ID, &a.UserID, &a.AccountName, &a.EmailAddress, &a.Provider,
		&a.IMAPHost, &a.IMAPPort, &a.IMAPTLSMode,
		&a.SMTPHost, &a.SMTPPort, &a.SMTPTLSMode,
		&a.Username, &a.AuthType, &a.CredentialKeyVersion, &a.EncryptedCredentials,
		&a.OAuthExpiresAt, &a.AutoSavesSent, &a.RequireIMAPID,
		&a.Status, &a.LastError, &a.CreatedAt, &a.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) ListByUser(ctx context.Context, userID uuid.UUID) ([]*Account, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+accountSelectCols+` FROM mail_accounts WHERE user_id = $1 ORDER BY created_at ASC`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]*Account, 0)
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

func (s *Store) GetByID(ctx context.Context, userID, accountID uuid.UUID) (*Account, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT `+accountSelectCols+` FROM mail_accounts WHERE id = $1 AND user_id = $2`,
		accountID, userID,
	)
	return scanAccount(row)
}

func (s *Store) Create(ctx context.Context, a *Account) (*Account, error) {
	const q = `
		INSERT INTO mail_accounts (
			id, user_id, account_name, email_address, provider,
			imap_host, imap_port, imap_tls_mode,
			smtp_host, smtp_port, smtp_tls_mode,
			username, auth_type, credential_key_version, encrypted_credentials,
			oauth_expires_at, auto_saves_sent, require_imap_id, status, last_error
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8,
			$9, $10, $11,
			$12, $13, $14, $15,
			$16, $17, $18, $19, NULLIF($20, '')
		)
		RETURNING ` + accountSelectCols
	row := s.pool.QueryRow(ctx, q,
		a.ID, a.UserID, a.AccountName, a.EmailAddress, a.Provider,
		a.IMAPHost, a.IMAPPort, a.IMAPTLSMode,
		a.SMTPHost, a.SMTPPort, a.SMTPTLSMode,
		a.Username, a.AuthType, a.CredentialKeyVersion, a.EncryptedCredentials,
		a.OAuthExpiresAt, a.AutoSavesSent, a.RequireIMAPID, a.Status, a.LastError,
	)
	return scanAccount(row)
}

func (s *Store) Update(ctx context.Context, a *Account) (*Account, error) {
	const q = `
		UPDATE mail_accounts SET
			account_name           = $3,
			email_address          = $4,
			provider               = $5,
			imap_host              = $6,
			imap_port              = $7,
			imap_tls_mode          = $8,
			smtp_host              = $9,
			smtp_port              = $10,
			smtp_tls_mode          = $11,
			username               = $12,
			auth_type              = $13,
			credential_key_version = $14,
			encrypted_credentials  = $15,
			oauth_expires_at       = $16,
			auto_saves_sent        = $17,
			require_imap_id        = $18,
			status                 = $19,
			last_error             = NULLIF($20, ''),
			updated_at             = NOW()
		WHERE id = $1 AND user_id = $2
		RETURNING ` + accountSelectCols
	row := s.pool.QueryRow(ctx, q,
		a.ID, a.UserID, a.AccountName, a.EmailAddress, a.Provider,
		a.IMAPHost, a.IMAPPort, a.IMAPTLSMode,
		a.SMTPHost, a.SMTPPort, a.SMTPTLSMode,
		a.Username, a.AuthType, a.CredentialKeyVersion, a.EncryptedCredentials,
		a.OAuthExpiresAt, a.AutoSavesSent, a.RequireIMAPID, a.Status, a.LastError,
	)
	return scanAccount(row)
}

func (s *Store) UpdateCredentials(ctx context.Context, userID, accountID uuid.UUID, keyVersion int16, ciphertext []byte, oauthExpiresAt *time.Time) error {
	const q = `
		UPDATE mail_accounts
		SET credential_key_version = $3,
		    encrypted_credentials  = $4,
		    oauth_expires_at       = $5,
		    updated_at             = NOW()
		WHERE id = $1 AND user_id = $2
	`
	tag, err := s.pool.Exec(ctx, q, accountID, userID, keyVersion, ciphertext, oauthExpiresAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateStatus(ctx context.Context, userID, accountID uuid.UUID, status, lastError string) error {
	const q = `
		UPDATE mail_accounts
		SET status     = $3,
		    last_error = NULLIF($4, ''),
		    updated_at = NOW()
		WHERE id = $1 AND user_id = $2
	`
	_, err := s.pool.Exec(ctx, q, accountID, userID, status, lastError)
	return err
}

func (s *Store) Delete(ctx context.Context, userID, accountID uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM mail_accounts WHERE id = $1 AND user_id = $2`, accountID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CreateOAuthState(ctx context.Context, st OAuthBindState) error {
	const q = `
		INSERT INTO mail_oauth_states (state, user_id, account_id, provider, account_name, pkce_verifier, fe_redirect_uri, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`
	_, err := s.pool.Exec(ctx, q, st.State, st.UserID, st.AccountID, st.Provider, st.AccountName, st.PKCEVerifier, st.FERedirectURI, st.ExpiresAt)
	return err
}

func (s *Store) ConsumeOAuthState(ctx context.Context, state string) (*OAuthBindState, error) {
	const q = `
		UPDATE mail_oauth_states
		SET consumed_at = NOW()
		WHERE state = $1 AND consumed_at IS NULL AND expires_at > NOW()
		RETURNING state, user_id, account_id, provider, account_name, pkce_verifier, fe_redirect_uri, expires_at
	`
	var st OAuthBindState
	err := s.pool.QueryRow(ctx, q, state).Scan(
		&st.State, &st.UserID, &st.AccountID, &st.Provider, &st.AccountName, &st.PKCEVerifier, &st.FERedirectURI, &st.ExpiresAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidOAuthState
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *Store) CleanupExpiredOAuthStates(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM mail_oauth_states WHERE expires_at < NOW() - INTERVAL '1 hour'`)
	return err
}
