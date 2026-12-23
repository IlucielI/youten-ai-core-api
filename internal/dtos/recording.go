package dtos

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/google/uuid"

	"code-base-golang/internal/constants"
)

// SupportedMIMETypes enumerates the allowed audio and video MIME formats.
var SupportedMIMETypes = map[string]bool{
	"audio/mpeg":      true,
	"audio/mp3":       true,
	"audio/wav":       true,
	"audio/x-wav":     true,
	"audio/wave":      true,
	"audio/mp4":       true,
	"video/mp4":       true,
	"audio/m4a":       true,
	"audio/x-m4a":     true,
	"audio/webm":      true,
	"video/webm":      true,
	"audio/ogg":       true,
	"video/quicktime": true,
}

// SupportedExtensions enumerates supported file extensions for media type checking.
var SupportedExtensions = map[string]bool{
	".mp3":  true,
	".wav":  true,
	".mp4":  true,
	".m4a":  true,
	".webm": true,
	".ogg":  true,
	".mov":  true,
}

// IsValidMediaMIME checks whether a Content-Type and file extension belong to supported media formats.
func IsValidMediaMIME(contentType, filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	if !SupportedExtensions[ext] {
		return false
	}

	cleanMIME := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if cleanMIME == "" || cleanMIME == "application/octet-stream" {
		return true
	}

	return SupportedMIMETypes[cleanMIME]
}

// PresignUploadRequest carries the target media filename for generating a presigned direct upload URL.
type PresignUploadRequest struct {
	Filename    string `form:"filename" json:"filename"`
	ContentType string `form:"content_type" json:"content_type"`
}

// PresignUploadResponse carries the temporary pre-signed direct upload coordinates.
type PresignUploadResponse struct {
	UploadURL string `json:"upload_url"`
	ObjectKey string `json:"object_key"`
	Filename  string `json:"filename"`
}

// UploadRecordingRequest carries metadata sent by the client after uploading directly to S3.
type UploadRecordingRequest struct {
	Filename       string `form:"filename" json:"filename"`
	ObjectKey      string `form:"object_key" json:"object_key"`
	Title          string `form:"title" json:"title"`
	Template       string `form:"template" json:"template"`
	Language       string `form:"language" json:"language"`
	SourceLanguage string `form:"source_language" json:"source_language"`
	OutputLanguage string `form:"output_language" json:"output_language"`
	TargetAudience string `form:"target_audience" json:"target_audience"`
	FileSizeBytes  int64  `form:"file_size_bytes" json:"file_size_bytes"`
}

// SetDefaults populates default language routing values when omitted.
func (r *UploadRecordingRequest) SetDefaults() {
	if strings.TrimSpace(r.SourceLanguage) == "" {
		r.SourceLanguage = constants.LanguageAuto
	}
	if strings.TrimSpace(r.OutputLanguage) == "" {
		if strings.TrimSpace(r.Language) != "" {
			r.OutputLanguage = strings.TrimSpace(r.Language)
		} else {
			r.OutputLanguage = constants.LanguageAuto
		}
	}
}

// Validate validates upload confirmation metadata and language/audience options.
func (r UploadRecordingRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.Filename, validation.Required, validation.Length(1, 255)),
		validation.Field(&r.Title, validation.Length(0, 255)),
		validation.Field(&r.Template, validation.Length(0, 100)),
		validation.Field(&r.Language, validation.Length(0, 50)),
		validation.Field(&r.SourceLanguage, validation.Length(0, 50)),
		validation.Field(&r.OutputLanguage, validation.Length(0, 50)),
		validation.Field(&r.TargetAudience, validation.Length(0, 200)),
	)
}

// RecordingUploadResponse represents the response payload returned after successful ingestion.
type RecordingUploadResponse struct {
	ID               string    `json:"id"`
	Title            string    `json:"title"`
	OriginalFilename string    `json:"original_filename"`
	ItemType         string    `json:"item_type"`
	MimeType         *string   `json:"mime_type,omitempty"`
	FileSizeBytes    int64     `json:"file_size_bytes"`
	Status           string    `json:"status"`
	SelectedTemplate string    `json:"selected_template"`
	OutputLanguage   string    `json:"output_language"`
	IsGuest          bool      `json:"is_guest"`
	OwnershipToken   *string   `json:"ownership_token,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

// ImportURLRequest carries target URL and parameters for link import media ingestion.
type ImportURLRequest struct {
	URL            string `form:"url" json:"url"`
	Title          string `form:"title" json:"title"`
	Template       string `form:"template" json:"template"`
	Language       string `form:"language" json:"language"`
	SourceLanguage string `form:"source_language" json:"source_language"`
	OutputLanguage string `form:"output_language" json:"output_language"`
	TargetAudience string `form:"target_audience" json:"target_audience"`
}

// SetDefaults populates default language routing values when omitted.
func (r *ImportURLRequest) SetDefaults() {
	if strings.TrimSpace(r.SourceLanguage) == "" {
		r.SourceLanguage = constants.LanguageAuto
	}
	if strings.TrimSpace(r.OutputLanguage) == "" {
		if strings.TrimSpace(r.Language) != "" {
			r.OutputLanguage = strings.TrimSpace(r.Language)
		} else {
			r.OutputLanguage = constants.LanguageAuto
		}
	}
}

// Validate validates link-import URL and metadata options.
func (r ImportURLRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.URL, validation.Required, is.URL),
		validation.Field(&r.Title, validation.Length(0, 255)),
		validation.Field(&r.Template, validation.Length(0, 100)),
		validation.Field(&r.Language, validation.Length(0, 50)),
		validation.Field(&r.SourceLanguage, validation.Length(0, 50)),
		validation.Field(&r.OutputLanguage, validation.Length(0, 50)),
		validation.Field(&r.TargetAudience, validation.Length(0, 200)),
	)
}

// GetRecordingDetailQuery captures optional client query parameters when requesting recording detail.
type GetRecordingDetailQuery struct {
	Token string `form:"token" json:"token"`
}

// TranscriptSegmentDTO represents a diarized speech segment in the recording detail.
type TranscriptSegmentDTO struct {
	ID            string          `json:"id"`
	SpeakerLabel  string          `json:"speaker_label"`
	SpeakerName   string          `json:"speaker_name"`
	StartTime     float64         `json:"start_time"`
	EndTime       float64         `json:"end_time"`
	Text          string          `json:"text"`
	WordsData     json.RawMessage `json:"words_data,omitempty"`
	SequenceOrder int             `json:"sequence_order"`
}

// SummaryDTO represents structured analytical meeting intelligence in the recording detail.
type SummaryDTO struct {
	ID               string                 `json:"id"`
	TemplateCategory string                 `json:"template_category"`
	CustomAngle      *string                `json:"custom_angle,omitempty"`
	Version          int                    `json:"version"`
	IsActive         bool                   `json:"is_active"`
	StructuredData   map[string]interface{} `json:"structured_data"`
	MarkdownContent  string                 `json:"markdown_content"`
	CreatedAt        time.Time              `json:"created_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

// SpeakerAnalytics represents participation metrics for an individual speaker.
type SpeakerAnalytics struct {
	Name         string  `json:"name"`
	TotalSeconds float64 `json:"total_seconds"`
	WordCount    int     `json:"word_count"`
	SharePercent float64 `json:"share_percent"`
}

// RecordingAnalytics represents aggregated metrics for a processed recording.
type RecordingAnalytics struct {
	TotalDurationSeconds float64            `json:"total_duration_seconds"`
	TotalWords           int                `json:"total_words"`
	Speakers             []SpeakerAnalytics `json:"speakers"`
}

// ChapterDTO represents a chronological topic boundary in the recording detail.
type ChapterDTO struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	StartTime     float64   `json:"start_time"`
	EndTime       float64   `json:"end_time"`
	Summary       string    `json:"summary"`
	SequenceOrder int       `json:"sequence_order"`
	CreatedAt     time.Time `json:"created_at"`
}

// HighlightDTO represents a key moment bookmark in the recording detail.
type HighlightDTO struct {
	ID        string    `json:"id"`
	StartTime float64   `json:"start_time"`
	EndTime   float64   `json:"end_time"`
	Title     *string   `json:"title,omitempty"`
	Note      *string   `json:"note,omitempty"`
	Source    string    `json:"source"`
	ClipURL   *string   `json:"clip_url,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// RecordingDetailResponse represents the comprehensive recording details payload.
type RecordingDetailResponse struct {
	ID               string                 `json:"id"`
	WorkspaceID      *string                `json:"workspace_id,omitempty"`
	FolderID         *string                `json:"folder_id,omitempty"`
	UserID           *string                `json:"user_id,omitempty"`
	Title            string                 `json:"title"`
	OriginalFilename string                 `json:"original_filename"`
	ItemType         string                 `json:"item_type"`
	MimeType         *string                `json:"mime_type,omitempty"`
	FileSizeBytes    int64                  `json:"file_size_bytes"`
	DurationSeconds  float64                `json:"duration_seconds"`
	TotalTokensUsed  int                    `json:"total_tokens_used"`
	AudioURL         *string                `json:"audio_url,omitempty"`
	PlaybackURL      *string                `json:"playback_url,omitempty"`
	SourceType       string                 `json:"source_type"`
	Status           string                 `json:"status"`
	ErrorMessage     *string                `json:"error_message,omitempty"`
	ErrorCode        *string                `json:"error_code,omitempty"`
	SelectedTemplate string                 `json:"selected_template"`
	DetectedLanguage *string                `json:"detected_language,omitempty"`
	OutputLanguage   string                 `json:"output_language"`
	IsGuest          bool                   `json:"is_guest"`
	ConsentGiven     bool                   `json:"consent_given"`
	ConsentVersion   string                 `json:"consent_version"`
	ExpiresAt        *time.Time             `json:"expires_at,omitempty"`
	AnalyticsData    map[string]interface{} `json:"analytics_data,omitempty"`
	Segments         []TranscriptSegmentDTO `json:"segments"`
	ActiveSummary    *SummaryDTO            `json:"active_summary,omitempty"`
	Chapters         []ChapterDTO           `json:"chapters"`
	Highlights       []HighlightDTO         `json:"highlights"`
	CreatedAt        time.Time              `json:"created_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

// RecordingListItem represents a concise summary of a recording in the library list.
type RecordingListItem struct {
	ID               string    `json:"id"`
	WorkspaceID      *string   `json:"workspace_id,omitempty"`
	FolderID         *string   `json:"folder_id,omitempty"`
	Title            string    `json:"title"`
	OriginalFilename string    `json:"original_filename"`
	ItemType         string    `json:"item_type"`
	MimeType         *string   `json:"mime_type,omitempty"`
	FileSizeBytes    int64     `json:"file_size_bytes"`
	DurationSeconds  float64   `json:"duration_seconds"`
	TotalTokensUsed  int       `json:"total_tokens_used"`
	SourceType       string    `json:"source_type"`
	Status           string    `json:"status"`
	SelectedTemplate string    `json:"selected_template"`
	DetectedLanguage *string   `json:"detected_language,omitempty"`
	OutputLanguage   string    `json:"output_language"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// RecordingListResponse contains list of items and pagination metadata.
type RecordingListResponse struct {
	Items      []RecordingListItem `json:"items"`
	Pagination PaginationMeta      `json:"pagination"`
}

// RecordingFilterQuery contains query parameters for filtering and paginating recordings.
type RecordingFilterQuery struct {
	Search      string  `form:"search" json:"search"`
	Status      string  `form:"status" json:"status"`
	Template    string  `form:"template" json:"template"`
	ItemType    string  `form:"item_type" json:"item_type"`
	WorkspaceID *string `form:"workspace_id" json:"workspace_id"`
	FolderID    *string `form:"folder_id" json:"folder_id"`
	Page        int     `form:"page" json:"page"`
	Limit       int     `form:"limit" json:"limit"`
	SortBy      string  `form:"sort_by" json:"sort_by"`
	SortOrder   string  `form:"sort_order" json:"sort_order"`
}

// SetDefaults sanitizes and defaults pagination and sorting values.
func (q *RecordingFilterQuery) SetDefaults() {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.Limit < 1 {
		q.Limit = 10
	} else if q.Limit > 100 {
		q.Limit = 100
	}
	q.ItemType = strings.ToUpper(strings.TrimSpace(q.ItemType))
	if q.ItemType != constants.RecordingItemTypeRecording && q.ItemType != constants.RecordingItemTypeDocument {
		q.ItemType = ""
	}
	q.SortBy = strings.ToLower(strings.TrimSpace(q.SortBy))
	switch q.SortBy {
	case "title", "duration_seconds", "file_size_bytes", "created_at":
		// valid
	default:
		q.SortBy = "created_at"
	}
	q.SortOrder = strings.ToLower(strings.TrimSpace(q.SortOrder))
	if q.SortOrder != "asc" {
		q.SortOrder = "desc"
	}
}

// ClaimRecordingRequest encapsulates the payload required to bind a guest recording to an authenticated user account.
type ClaimRecordingRequest struct {
	OwnershipToken string `json:"ownership_token"`
}

// BulkClaimRequest encapsulates the list of guest ownership tokens to be claimed to the authenticated user account.
type BulkClaimRequest struct {
	Tokens []string `json:"tokens"`
}

// BulkClaimResponse encapsulates the summary result of a bulk claim operation.
type BulkClaimResponse struct {
	ClaimedCount int      `json:"claimed_count"`
	RecordingIDs []string `json:"recording_ids"`
}

// ShareToggleRequest encapsulates payload to enable or disable public sharing of a recording.
type ShareToggleRequest struct {
	IsShareEnabled *bool `json:"is_share_enabled"`
}

// ShareToggleResponse encapsulates the resulting public sharing state and link.
type ShareToggleResponse struct {
	IsShareEnabled bool    `json:"is_share_enabled"`
	ShareToken     *string `json:"share_token,omitempty"`
	ShareURL       *string `json:"share_url,omitempty"`
}

// SharedRecordingResponse encapsulates the public, read-only payload for a shared recording session.
type SharedRecordingResponse struct {
	ID               string                 `json:"id"`
	Title            string                 `json:"title"`
	DurationSeconds  float64                `json:"duration_seconds"`
	TotalTokensUsed  int                    `json:"total_tokens_used"`
	AudioURL         *string                `json:"audio_url,omitempty"`
	PlaybackURL      *string                `json:"playback_url,omitempty"`
	SelectedTemplate string                 `json:"selected_template"`
	DetectedLanguage *string                `json:"detected_language,omitempty"`
	OutputLanguage   string                 `json:"output_language"`
	Segments         []TranscriptSegmentDTO `json:"segments"`
	ActiveSummary    *SummaryDTO            `json:"active_summary,omitempty"`
	Chapters         []ChapterDTO           `json:"chapters"`
	Highlights       []HighlightDTO         `json:"highlights"`
	AnalyticsData    map[string]interface{} `json:"analytics_data,omitempty"`
	CreatedAt        time.Time              `json:"created_at"`
}

// RetryRecordingRequest defines optional parameters for pipeline retry.
type RetryRecordingRequest struct {
	OwnershipToken string `json:"ownership_token,omitempty"`
}

// RetryRecordingResponse represents the response when a recording pipeline retry is accepted.
type RetryRecordingResponse struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Stage     string    `json:"stage"`
	Message   string    `json:"message"`
	UpdatedAt time.Time `json:"updated_at"`
}

// UpdateSpeakersRequest holds the mapping of speaker labels to new speaker names.
type UpdateSpeakersRequest struct {
	Speakers       map[string]string `json:"speakers"`
	OwnershipToken string            `json:"ownership_token,omitempty"`
}

// UpdateSpeakersResponse returns the result of the speaker label rename operation.
type UpdateSpeakersResponse struct {
	UpdatedCount int               `json:"updated_count"`
	Speakers     map[string]string `json:"speakers"`
}

// UpdateTranscriptSegmentRequest holds payload to update the text or speaker of a single transcript segment.
type UpdateTranscriptSegmentRequest struct {
	Text           string  `json:"text"`
	SpeakerLabel   *string `json:"speaker_label,omitempty"`
	SpeakerName    *string `json:"speaker_name,omitempty"`
	OwnershipToken string  `json:"ownership_token,omitempty"`
}

// RegenerateSummaryRequest defines payload for regenerating a recording's summary with optional template, language, audience, and custom angle.
type RegenerateSummaryRequest struct {
	TemplateCategory string  `json:"template_category,omitempty"`
	CustomAngle      *string `json:"custom_angle,omitempty"`
	OutputLanguage   string  `json:"output_language,omitempty"`
	Language         string  `json:"language,omitempty"`
	TargetAudience   string  `json:"target_audience,omitempty"`
	OwnershipToken   string  `json:"ownership_token,omitempty"`
}

// Validate validates summary regeneration options.
func (r RegenerateSummaryRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.TemplateCategory, validation.Length(0, 100)),
		validation.Field(&r.CustomAngle, validation.NilOrNotEmpty, validation.Length(0, 2000)),
		validation.Field(&r.OutputLanguage, validation.Length(0, 50)),
		validation.Field(&r.Language, validation.Length(0, 50)),
		validation.Field(&r.TargetAudience, validation.Length(0, 200)),
	)
}

// UpdateSummaryRequest defines payload for editing an existing summary version in-place.
type UpdateSummaryRequest struct {
	StructuredData  map[string]interface{} `json:"structured_data"`
	MarkdownContent *string                `json:"markdown_content,omitempty"`
	OwnershipToken  string                 `json:"ownership_token,omitempty"`
}

// Validate validates in-place summary update options.
func (r UpdateSummaryRequest) Validate() error {
	if len(r.StructuredData) == 0 {
		return validation.Errors{
			"structured_data": validation.NewError("validation_required", "structured_data is required and must be a non-empty JSON object"),
		}
	}
	return nil
}

// SummaryVersionResponse represents a summary version returned after generation or listing.
type SummaryVersionResponse struct {
	ID               string                 `json:"id"`
	Version          int                    `json:"version"`
	TemplateCategory string                 `json:"template_category"`
	CustomAngle      *string                `json:"custom_angle,omitempty"`
	StructuredData   map[string]interface{} `json:"structured_data"`
	MarkdownContent  string                 `json:"markdown_content"`
	IsActive         bool                   `json:"is_active"`
	CreatedAt        time.Time              `json:"created_at"`
}

// CreateCommentRequest represents the payload to create a timestamped inline comment or reply.
type CreateCommentRequest struct {
	TimestampSec     float64     `json:"timestamp_sec"`
	SegmentID        *uuid.UUID  `json:"segment_id,omitempty"`
	SelectedText     *string     `json:"selected_text,omitempty"`
	CommentText      string      `json:"comment_text"`
	AuthorName       string      `json:"author_name"`
	ParentID         *uuid.UUID  `json:"parent_id,omitempty"`
	MentionedUserIDs []uuid.UUID `json:"mentioned_user_ids,omitempty"`
	OwnershipToken   string      `json:"ownership_token,omitempty"`
}

// CommentMentionResponse represents a user mentioned in a comment.
type CommentMentionResponse struct {
	UserID   uuid.UUID `json:"user_id"`
	FullName string    `json:"full_name,omitempty"`
	Email    string    `json:"email,omitempty"`
}

// CommentResponse represents the comment returned after creation or listing.
type CommentResponse struct {
	ID           string                   `json:"id"`
	RecordingID  string                   `json:"recording_id,omitempty"`
	UserID       *string                  `json:"user_id,omitempty"`
	SegmentID    *string                  `json:"segment_id,omitempty"`
	TimestampSec float64                  `json:"timestamp_sec"`
	SelectedText *string                  `json:"selected_text,omitempty"`
	AuthorName   string                   `json:"author_name"`
	CommentText  string                   `json:"comment_text"`
	ParentID     *string                  `json:"parent_id,omitempty"`
	Replies      []CommentResponse        `json:"replies,omitempty"`
	Mentions     []CommentMentionResponse `json:"mentions,omitempty"`
	CreatedAt    time.Time                `json:"created_at"`
	UpdatedAt    time.Time                `json:"updated_at,omitempty"`
}

// RecordingChatStreamResult carries the stream channel, session ID, and retrieved context chunk IDs.
type RecordingChatStreamResult struct {
	SessionID         uuid.UUID          `json:"session_id"`
	StreamChannel     <-chan StreamChunk `json:"-"`
	RetrievedChunkIDs []string           `json:"retrieved_chunk_ids,omitempty"`
	PromptTokens      int                `json:"prompt_tokens,omitempty"`
}

// SpeakerRosterItem holds an identified speaker in the recording session.
type SpeakerRosterItem struct {
	Label       string `json:"label"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Speaker     string `json:"speaker,omitempty"`      // alias for label
	SpeakerName string `json:"speaker_name,omitempty"` // alias for name
}

// Normalize standardizes field mappings for SpeakerRosterItem.
func (s *SpeakerRosterItem) Normalize() {
	if s.Label == "" && s.Speaker != "" {
		s.Label = s.Speaker
	}
	if s.Name == "" && s.SpeakerName != "" {
		s.Name = s.SpeakerName
	}
	if s.Label != "" {
		parts := strings.Fields(s.Label)
		if len(parts) >= 2 && strings.EqualFold(parts[0], "speaker") {
			s.Label = "Speaker " + parts[1]
		}
	}
	if s.Name == "" {
		s.Name = s.Label
	}
	if s.Role == "" {
		s.Role = "Speaker"
	}
}

// RecordingAccessPolicy configures which non-owner principals may access a recording.
type RecordingAccessPolicy struct {
	// AllowShareToken grants access when the supplied token matches the recording's active
	// share token. Used by read/progress/retry flows that honor share links.
	AllowShareToken bool
	// AllowShareOpen grants access to anyone while sharing is enabled, regardless of token.
	// Used by collaborative comment flows on publicly shared recordings.
	AllowShareOpen bool
}

// MoveRecordingRequest represents the payload to move a recording into a folder (or root if nil)
// and optionally transfer it to another workspace.
type MoveRecordingRequest struct {
	FolderID    *uuid.UUID `json:"folder_id"`
	WorkspaceID *uuid.UUID `json:"workspace_id,omitempty"`
}
