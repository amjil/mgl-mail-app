-- 1. Internal user mapping (Phase 1 talks directly to mgl-id; the internal UUID is stable)
CREATE TABLE IF NOT EXISTS users (
    id           UUID PRIMARY KEY,
    mgl_id_sub   VARCHAR(255) UNIQUE NOT NULL,
    username     VARCHAR(100) NOT NULL,
    display_name VARCHAR(255),
    email        VARCHAR(255),
    avatar_url   TEXT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 2. Sessions (store only the SHA-256 hash of the Bearer token; supports immediate logout revocation)
CREATE TABLE IF NOT EXISTS user_sessions (
    id           UUID PRIMARY KEY,
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash   BYTEA UNIQUE NOT NULL,
    user_agent   TEXT,
    ip_address   INET,
    expires_at   TIMESTAMPTZ NOT NULL,
    revoked_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_used_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_user_sessions_user_id ON user_sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_user_sessions_expires_at ON user_sessions(expires_at);

-- 3. OIDC PKCE login state (single-use, short TTL)
CREATE TABLE IF NOT EXISTS oidc_auth_states (
    state            VARCHAR(128) PRIMARY KEY,
    fe_challenge     VARCHAR(128) NOT NULL,
    fe_redirect_uri  TEXT NOT NULL,
    oidc_verifier    VARCHAR(128) NOT NULL,
    oidc_nonce       VARCHAR(128) NOT NULL,
    status           VARCHAR(32) NOT NULL DEFAULT 'pending', -- pending | ok | error
    error_code       VARCHAR(64),
    user_id          UUID REFERENCES users(id) ON DELETE CASCADE,
    expires_at       TIMESTAMPTZ NOT NULL,
    consumed_at      TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_oidc_auth_states_expires_at ON oidc_auth_states(expires_at);

-- 4. Mail account config and encrypted credentials (written in Phase 2; no mail content is stored)
CREATE TABLE IF NOT EXISTS mail_accounts (
    id                     UUID PRIMARY KEY,
    user_id                UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_name           VARCHAR(255) NOT NULL,
    email_address          VARCHAR(255) NOT NULL,
    provider               VARCHAR(50) NOT NULL DEFAULT 'custom',

    imap_host              VARCHAR(255) NOT NULL,
    imap_port              INTEGER NOT NULL,
    imap_tls_mode          VARCHAR(30) NOT NULL, -- ssl | starttls
    smtp_host              VARCHAR(255) NOT NULL,
    smtp_port              INTEGER NOT NULL,
    smtp_tls_mode          VARCHAR(30) NOT NULL, -- ssl | starttls

    username               VARCHAR(255) NOT NULL,
    auth_type              VARCHAR(30) NOT NULL, -- oauth2 | password
    credential_key_version SMALLINT NOT NULL DEFAULT 1,
    encrypted_credentials  BYTEA NOT NULL,
    oauth_expires_at       TIMESTAMPTZ,

    auto_saves_sent        BOOLEAN NOT NULL DEFAULT FALSE,
    require_imap_id        BOOLEAN NOT NULL DEFAULT FALSE,
    status                 VARCHAR(30) NOT NULL DEFAULT 'active', -- active | auth_error | disabled
    last_error             TEXT,

    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_mail_accounts_user_id ON mail_accounts(user_id);

-- 5. IMAP folder sync cursors (cursors only; no headers or bodies)
CREATE TABLE IF NOT EXISTS mail_sync_states (
    id             UUID PRIMARY KEY,
    account_id     UUID NOT NULL REFERENCES mail_accounts(id) ON DELETE CASCADE,
    folder_name    TEXT NOT NULL,
    uid_validity   BIGINT,
    last_uid       BIGINT,
    highest_modseq NUMERIC(30, 0),
    last_synced_at TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (account_id, folder_name)
);
