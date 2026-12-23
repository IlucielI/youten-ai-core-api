ALTER TABLE users ALTER COLUMN password_hash SET DEFAULT '';
UPDATE users SET password_hash = '' WHERE password_hash IS NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS google_sub VARCHAR(255);
CREATE UNIQUE INDEX IF NOT EXISTS uidx_users_google_sub ON users (google_sub) WHERE google_sub IS NOT NULL AND deleted_at IS NULL;
