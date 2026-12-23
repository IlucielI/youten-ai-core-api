DROP INDEX IF EXISTS uidx_users_google_sub;
ALTER TABLE users DROP COLUMN IF EXISTS google_sub;
