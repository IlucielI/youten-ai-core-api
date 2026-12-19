CREATE TABLE IF NOT EXISTS calendar_event_recordings (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    calendar_event_id UUID NOT NULL REFERENCES scheduled_calendar_events(id) ON DELETE CASCADE,
    recording_id UUID NOT NULL REFERENCES recordings(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uidx_calendar_event_recording ON calendar_event_recordings(calendar_event_id, recording_id);
CREATE INDEX IF NOT EXISTS idx_cal_evt_rec_recording_id ON calendar_event_recordings(recording_id);

INSERT INTO calendar_event_recordings (calendar_event_id, recording_id)
SELECT id, recording_id
FROM scheduled_calendar_events
WHERE recording_id IS NOT NULL AND deleted_at IS NULL
ON CONFLICT (calendar_event_id, recording_id) DO NOTHING;
