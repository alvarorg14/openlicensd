ALTER TABLE users ALTER COLUMN email DROP NOT NULL;
ALTER TABLE users ADD CONSTRAINT users_password_requires_email CHECK (password_hash IS NULL OR (email IS NOT NULL AND btrim(email) <> ''));
