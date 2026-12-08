ALTER TABLE oidc_auth_transactions ADD COLUMN purpose TEXT NOT NULL DEFAULT 'login';
ALTER TABLE oidc_auth_transactions ADD CONSTRAINT oidc_auth_transactions_purpose_check CHECK (purpose IN ('login', 'link', 'link_confirm'));
