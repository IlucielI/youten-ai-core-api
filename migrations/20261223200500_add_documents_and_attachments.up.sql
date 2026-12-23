ALTER TABLE recordings ADD COLUMN IF NOT EXISTS item_type VARCHAR(20) NOT NULL DEFAULT 'RECORDING';
ALTER TABLE recordings ADD COLUMN IF NOT EXISTS mime_type VARCHAR(150);

CREATE INDEX IF NOT EXISTS idx_recordings_item_type ON recordings (item_type);

CREATE TABLE IF NOT EXISTS recording_attachments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    recording_id UUID NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
    document_id UUID NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(recording_id, document_id)
);

CREATE INDEX IF NOT EXISTS idx_recording_attachments_recording_id ON recording_attachments (recording_id);
CREATE INDEX IF NOT EXISTS idx_recording_attachments_document_id ON recording_attachments (document_id);
