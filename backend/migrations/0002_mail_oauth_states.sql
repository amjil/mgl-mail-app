-- One-time OAuth 2.0 bind state for mailbox accounts (new binds and reauthorization of existing accounts)
CREATE TABLE IF NOT EXISTS mail_oauth_states (
    state           VARCHAR(128) PRIMARY KEY,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    account_id      UUID REFERENCES mail_accounts(id) ON DELETE CASCADE,
    provider        VARCHAR(50) NOT NULL, -- gmail | outlook
    account_name    VARCHAR(255) NOT NULL DEFAULT '',
    pkce_verifier   VARCHAR(128) NOT NULL,
    fe_redirect_uri TEXT NOT NULL,
    expires_at      TIMESTAMPTZ NOT NULL,
    consumed_at     TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_mail_oauth_states_expires_at ON mail_oauth_states(expires_at);
