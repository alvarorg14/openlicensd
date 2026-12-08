-- Keep a single issuer/subject reservation for active, detached and revoked
-- identities, including after the owning account is deleted.
ALTER TABLE user_identities ADD COLUMN state TEXT NOT NULL DEFAULT 'active';
ALTER TABLE user_identities ADD CONSTRAINT user_identities_state_check
    CHECK (state IN ('active', 'detached', 'revoked'));
ALTER TABLE user_identities ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE user_identities DROP CONSTRAINT user_identities_user_id_fkey;
ALTER TABLE user_identities ADD CONSTRAINT user_identities_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE user_identities ADD CONSTRAINT user_identities_active_owner_check
    CHECK (state <> 'active' OR user_id IS NOT NULL);
CREATE INDEX idx_user_identities_active_user ON user_identities (user_id) WHERE state = 'active';

-- Historical OIDC sessions without an identity cannot be safely attributed.
UPDATE sessions SET revoked_at=NOW()
WHERE auth_provider='oidc' AND user_identity_id IS NULL AND revoked_at IS NULL;
