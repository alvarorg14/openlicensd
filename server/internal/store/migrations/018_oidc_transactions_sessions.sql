CREATE TABLE oidc_auth_transactions (
    state_hash TEXT PRIMARY KEY,
    binding_hash TEXT NOT NULL,
    provider_id TEXT NOT NULL,
    issuer TEXT NOT NULL,
    client_id TEXT NOT NULL,
    redirect_url TEXT NOT NULL,
    payload BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_oidc_auth_transactions_expiry ON oidc_auth_transactions(expires_at);
ALTER TABLE sessions ADD COLUMN oidc_provider_id TEXT;
ALTER TABLE sessions ADD COLUMN user_identity_id UUID REFERENCES user_identities(id) ON DELETE SET NULL;
