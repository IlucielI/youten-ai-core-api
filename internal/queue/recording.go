package queue

import "github.com/google/uuid"

// RecordingPipelinePayload represents the standard message body dispatched across pipeline worker stages.
type RecordingPipelinePayload struct {
	RequestID      string    `json:"request_id,omitempty"` // Correlation / trace identifier
	RecordingID    uuid.UUID `json:"recording_id"`
	SourcePath     string    `json:"source_path,omitempty"`     // Uploaded media file path (S3 object key)
	AudioPath      string    `json:"audio_path,omitempty"`      // Extracted mono audio path (S3 object key)
	KeyframePaths  []string  `json:"keyframe_paths,omitempty"`  // Pre-extracted S3 keyframe object keys (e.g. YouTube/GDrive)
	URL            string    `json:"url,omitempty"`             // Target external media URL for link import pipeline
	Template       string    `json:"template,omitempty"`        // Selected template key (e.g. MOM, GENERAL)
	Language       string    `json:"language,omitempty"`        // Output language code
	SourceLanguage string    `json:"source_language,omitempty"` // STT spoken language hint (empty/"auto" = auto-detect)
	TargetAudience string    `json:"target_audience,omitempty"` // Optional audience preset or custom string
	Stage          string    `json:"stage,omitempty"`           // Pipeline stage
	Status         string    `json:"status,omitempty"`          // Target recording status
	Attempt        int       `json:"attempt,omitempty"`         // Retry attempt number
}
