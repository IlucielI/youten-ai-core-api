package dtos

import (
	"time"
)

// ExportResult contains the generated file data and metadata for HTTP response streaming.
type ExportResult struct {
	Filename    string
	ContentType string
	Data        []byte
}

// JSONExportPayload defines the structured JSON export document schema for meeting recordings.
type JSONExportPayload struct {
	RecordingID      string                    `json:"recording_id"`
	Title            string                    `json:"title"`
	DurationSeconds  float64                   `json:"duration_seconds"`
	Status           string                    `json:"status"`
	CreatedAt        time.Time                 `json:"created_at"`
	ExecutiveSummary string                    `json:"executive_summary,omitempty"`
	CustomAngle      string                    `json:"custom_angle,omitempty"`
	SummaryVersion   int                       `json:"summary_version,omitempty"`
	TemplateCategory string                    `json:"template_category,omitempty"`
	Sections         []FormattedSection        `json:"sections,omitempty"`
	ActionItems      []string                  `json:"action_items,omitempty"`
	StructuredData   map[string]interface{}    `json:"structured_data,omitempty"`
	Chapters         []JSONExportChapter       `json:"chapters,omitempty"`
	Highlights       []JSONExportHighlight     `json:"highlights,omitempty"`
	Transcript       []JSONExportTranscriptSeg `json:"transcript,omitempty"`
	VisualKeyframes  []JSONExportVisualKeyframe `json:"visual_keyframes,omitempty"`
	Analytics        *JSONExportAnalytics      `json:"analytics,omitempty"`
}

// JSONExportAnalytics contains computed conversation metrics.
type JSONExportAnalytics struct {
	TotalSpeechDuration float64                 `json:"total_speech_duration"`
	TotalWords          int                     `json:"total_words"`
	TotalTurns          int                     `json:"total_turns"`
	SpeakerStats        []JSONExportSpeakerStat `json:"speaker_stats,omitempty"`
}

// JSONExportSpeakerStat contains metrics for a single speaker.
type JSONExportSpeakerStat struct {
	Speaker       string  `json:"speaker"`
	Duration      float64 `json:"duration"`
	TalkTimeRatio float64 `json:"talk_time_ratio"`
	TurnCount     int     `json:"turn_count"`
	WordCount     int     `json:"word_count"`
}

// JSONExportChapter represents a single discussion chapter within an exported JSON document.
type JSONExportChapter struct {
	Title     string  `json:"title"`
	StartTime float64 `json:"start_time"`
	EndTime   float64 `json:"end_time"`
	Summary   string  `json:"summary"`
}

// JSONExportHighlight represents a key highlight within an exported JSON document.
type JSONExportHighlight struct {
	Title     string  `json:"title,omitempty"`
	StartTime float64 `json:"start_time"`
	EndTime   float64 `json:"end_time"`
	Note      string  `json:"note,omitempty"`
}

// JSONExportTranscriptSeg represents a timestamped transcript segment within an exported JSON document.
type JSONExportTranscriptSeg struct {
	Speaker   string  `json:"speaker"`
	StartTime float64 `json:"start_time"`
	EndTime   float64 `json:"end_time"`
	Text      string  `json:"text"`
}

// JSONExportVisualKeyframe represents an extracted visual keyframe or slide note within an exported JSON document.
type JSONExportVisualKeyframe struct {
	TimestampSeconds float64 `json:"timestamp_seconds"`
	CueType          string  `json:"cue_type"`
	Title            string  `json:"title,omitempty"`
	ExtractedText    string  `json:"extracted_text,omitempty"`
	VisualSummary    string  `json:"visual_summary,omitempty"`
}

// FormattedSection represents a structured summary section with heading and item list for export rendering.
type FormattedSection struct {
	Heading string   `json:"heading"`
	Items   []string `json:"items"`
}

// FormattedSummary represents an aggregate structured summary document for document export.
type FormattedSummary struct {
	Overview    string             `json:"overview"`
	Sections    []FormattedSection `json:"sections"`
	ActionItems []string           `json:"action_items"`
}

