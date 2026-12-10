-- Informational administrator lookup; email is not an identity key.
CREATE INDEX idx_user_identities_active_email_lower ON user_identities (lower(email)) WHERE state = 'active' AND email IS NOT NULL;
CREATE INDEX idx_users_email_lower ON users (lower(email)) WHERE email IS NOT NULL;
