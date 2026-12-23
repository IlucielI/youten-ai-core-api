DROP TABLE IF EXISTS recording_attachments;
DROP INDEX IF EXISTS idx_recordings_item_type;
ALTER TABLE recordings DROP COLUMN IF EXISTS mime_type;
ALTER TABLE recordings DROP COLUMN IF EXISTS item_type;
