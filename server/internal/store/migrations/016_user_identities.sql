CREATE TABLE user_identities (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_id TEXT NOT NULL,
    issuer TEXT NOT NULL CHECK (length(issuer) > 0),
    subject TEXT NOT NULL CHECK (length(subject) > 0),
    email TEXT,
    email_verified BOOLEAN,
    preferred_username TEXT,
    tenant_id TEXT,
    object_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_login_at TIMESTAMPTZ,
    UNIQUE (issuer, subject)
);
CREATE INDEX idx_user_identities_user_id ON user_identities (user_id);

-- Snapshot legacy rows only once, before the new schema becomes authoritative.
CREATE TABLE legacy_oidc_identities_pending (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    subject TEXT
);
INSERT INTO legacy_oidc_identities_pending (user_id, subject)
SELECT id, external_id FROM users WHERE auth_provider = 'oidc';
CREATE TABLE legacy_oidc_migration (id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id), completed BOOLEAN NOT NULL DEFAULT FALSE);
INSERT INTO legacy_oidc_migration (id) VALUES (TRUE);
