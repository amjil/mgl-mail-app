package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound = errors.New("not found")
)

type User struct {
	ID          uuid.UUID `json:"id"`
	MglIDSub    string    `json:"mgl_id_sub"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name,omitempty"`
	Email       string    `json:"email,omitempty"`
	AvatarURL   string    `json:"avatar_url,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type OIDCState struct {
	State         string
	FEChallenge   string
	FERedirectURI string
	OIDCVerifier  string
	OIDCNonce     string
	Status        string
	ErrorCode     string
	UserID        *uuid.UUID
	ExpiresAt     time.Time
	ConsumedAt    *time.Time
}

type Store struct {
	pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) UpsertUserBySub(ctx context.Context, sub, username, displayName, email, avatarURL string) (*User, error) {
	const q = `
		INSERT INTO users (id, mgl_id_sub, username, display_name, email, avatar_url)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''), NULLIF($6, ''))
		ON CONFLICT (mgl_id_sub) DO UPDATE SET
			username     = EXCLUDED.username,
			display_name = COALESCE(EXCLUDED.display_name, users.display_name),
			email        = COALESCE(EXCLUDED.email, users.email),
			avatar_url   = COALESCE(EXCLUDED.avatar_url, users.avatar_url),
			updated_at   = NOW()
		RETURNING id, mgl_id_sub, username, COALESCE(display_name, ''), COALESCE(email, ''), COALESCE(avatar_url, ''), created_at, updated_at
	`
	var u User
	err := s.pool.QueryRow(ctx, q, uuid.New(), sub, username, displayName, email, avatarURL).Scan(
		&u.ID, &u.MglIDSub, &u.Username, &u.DisplayName, &u.Email, &u.AvatarURL, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id uuid.UUID) (*User, error) {
	const q = `
		SELECT id, mgl_id_sub, username, COALESCE(display_name, ''), COALESCE(email, ''), COALESCE(avatar_url, ''), created_at, updated_at
		FROM users
		WHERE id = $1
	`
	var u User
	err := s.pool.QueryRow(ctx, q, id).Scan(
		&u.ID, &u.MglIDSub, &u.Username, &u.DisplayName, &u.Email, &u.AvatarURL, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) CreateOIDCState(ctx context.Context, st OIDCState) error {
	const q = `
		INSERT INTO oidc_auth_states (state, fe_challenge, fe_redirect_uri, oidc_verifier, oidc_nonce, status, expires_at)
		VALUES ($1, $2, $3, $4, $5, 'pending', $6)
	`
	_, err := s.pool.Exec(ctx, q, st.State, st.FEChallenge, st.FERedirectURI, st.OIDCVerifier, st.OIDCNonce, st.ExpiresAt)
	return err
}

func (s *Store) GetOIDCState(ctx context.Context, state string) (*OIDCState, error) {
	const q = `
		SELECT state, fe_challenge, fe_redirect_uri, oidc_verifier, oidc_nonce, status,
		       COALESCE(error_code, ''), user_id, expires_at, consumed_at
		FROM oidc_auth_states
		WHERE state = $1
	`
	var st OIDCState
	err := s.pool.QueryRow(ctx, q, state).Scan(
		&st.State, &st.FEChallenge, &st.FERedirectURI, &st.OIDCVerifier, &st.OIDCNonce,
		&st.Status, &st.ErrorCode, &st.UserID, &st.ExpiresAt, &st.ConsumedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *Store) CompleteOIDCStateOK(ctx context.Context, state string, userID uuid.UUID) error {
	const q = `
		UPDATE oidc_auth_states
		SET status = 'ok', user_id = $2, error_code = NULL
		WHERE state = $1 AND status = 'pending' AND consumed_at IS NULL AND expires_at > NOW()
	`
	tag, err := s.pool.Exec(ctx, q, state, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CompleteOIDCStateError(ctx context.Context, state, errCode string) error {
	const q = `
		UPDATE oidc_auth_states
		SET status = 'error', error_code = $2
		WHERE state = $1 AND status = 'pending' AND consumed_at IS NULL
	`
	_, err := s.pool.Exec(ctx, q, state, errCode)
	return err
}

// ConsumeOIDCState atomically consumes a completed one-time login state to prevent concurrent replay.
func (s *Store) ConsumeOIDCState(ctx context.Context, state string) (*OIDCState, error) {
	const q = `
		UPDATE oidc_auth_states
		SET consumed_at = NOW()
		WHERE state = $1
		  AND status <> 'pending'
		  AND consumed_at IS NULL
		  AND expires_at > NOW()
		RETURNING state, fe_challenge, fe_redirect_uri, oidc_verifier, oidc_nonce, status,
		          COALESCE(error_code, ''), user_id, expires_at, consumed_at
	`
	var st OIDCState
	err := s.pool.QueryRow(ctx, q, state).Scan(
		&st.State, &st.FEChallenge, &st.FERedirectURI, &st.OIDCVerifier, &st.OIDCNonce,
		&st.Status, &st.ErrorCode, &st.UserID, &st.ExpiresAt, &st.ConsumedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *Store) CreateSession(ctx context.Context, userID uuid.UUID, tokenHash []byte, userAgent, ip string, expiresAt time.Time) error {
	const q = `
		INSERT INTO user_sessions (id, user_id, token_hash, user_agent, ip_address, expires_at)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, '')::inet, $6)
	`
	_, err := s.pool.Exec(ctx, q, uuid.New(), userID, tokenHash, userAgent, ip, expiresAt)
	return err
}

func (s *Store) FindSessionUser(ctx context.Context, tokenHash []byte) (*User, error) {
	const q = `
		SELECT u.id, u.mgl_id_sub, u.username, COALESCE(u.display_name, ''), COALESCE(u.email, ''), COALESCE(u.avatar_url, ''), u.created_at, u.updated_at
		FROM user_sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1
		  AND s.revoked_at IS NULL
		  AND s.expires_at > NOW()
	`
	var u User
	err := s.pool.QueryRow(ctx, q, tokenHash).Scan(
		&u.ID, &u.MglIDSub, &u.Username, &u.DisplayName, &u.Email, &u.AvatarURL, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) RevokeSession(ctx context.Context, tokenHash []byte) error {
	const q = `UPDATE user_sessions SET revoked_at = NOW() WHERE token_hash = $1 AND revoked_at IS NULL`
	_, err := s.pool.Exec(ctx, q, tokenHash)
	return err
}

func (s *Store) CleanupExpired(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM oidc_auth_states WHERE expires_at < NOW() - INTERVAL '1 hour'`); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM user_sessions WHERE expires_at < NOW() - INTERVAL '24 hours' OR revoked_at < NOW() - INTERVAL '24 hours'`); err != nil {
		return err
	}
	return nil
}
