-- Existing sessions receive the conservative default absolute lifetime.
ALTER TABLE sessions ADD COLUMN absolute_expires_at TIMESTAMPTZ;
UPDATE sessions SET absolute_expires_at=created_at + INTERVAL '168 hours';
ALTER TABLE sessions ALTER COLUMN absolute_expires_at SET NOT NULL;
ALTER TABLE sessions ALTER COLUMN absolute_expires_at SET DEFAULT (NOW() + INTERVAL '168 hours');
UPDATE sessions SET expires_at=LEAST(expires_at, absolute_expires_at);

-- Assurance is explicitly established for one operation scope and consumed.
ALTER TABLE sessions ADD COLUMN reauthenticated_at TIMESTAMPTZ;
ALTER TABLE sessions ADD COLUMN reauthentication_scope TEXT;
ALTER TABLE sessions ADD COLUMN reauthentication_method TEXT;
ALTER TABLE sessions ADD COLUMN reauthentication_identity_id UUID REFERENCES user_identities(id) ON DELETE SET NULL;
ALTER TABLE sessions ADD CONSTRAINT sessions_reauthentication_scope_check
    CHECK (reauthentication_scope IS NULL OR reauthentication_scope IN ('identity.link', 'identity.unlink', 'identity.admin'));
ALTER TABLE sessions ADD CONSTRAINT sessions_reauthentication_method_check
    CHECK (reauthentication_method IS NULL OR reauthentication_method IN ('local', 'oidc'));
ALTER TABLE oidc_auth_transactions DROP CONSTRAINT oidc_auth_transactions_purpose_check;
ALTER TABLE oidc_auth_transactions ADD CONSTRAINT oidc_auth_transactions_purpose_check
    CHECK (purpose IN ('login', 'link', 'link_confirm', 'reauth'));
