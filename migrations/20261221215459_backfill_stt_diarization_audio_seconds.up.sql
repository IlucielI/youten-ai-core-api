UPDATE ai_usage_logs AS l
SET audio_seconds = r.duration_seconds
FROM recordings AS r
WHERE l.recording_id = r.id
  AND l.service_type IN ('stt', 'diarization')
  AND COALESCE(l.audio_seconds, 0) <= 0
  AND r.duration_seconds > 0;
