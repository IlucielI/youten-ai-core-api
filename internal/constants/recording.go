package constants

// Template category keys for structured summarization output.
const (
	TemplateKeyMOM              = "MOM"
	TemplateKeyMOMSimple        = "MOM_SIMPLE"
	TemplateKeyOneOnOne         = "1_ON_1"
	TemplateKeyInterview        = "INTERVIEW"
	TemplateKeyTechReview       = "TECH_REVIEW"
	TemplateKeySalesDiscovery   = "SALES_DISCOVERY"
	TemplateKeyDailyStandup     = "DAILY_STANDUP"
	TemplateKeyGeneral          = "GENERAL"
	TemplateKeyPodcast          = "PODCAST"
	TemplateKeyLecture          = "LECTURE"
	TemplateKeyMusicLyrics      = "MUSIC_LYRICS"
	TemplateKeyResearchDeepdive = "RESEARCH_DEEPDIVE"
)

// ValidTemplates contains all registered template category keys.
var ValidTemplates = []string{
	TemplateKeyMOM,
	TemplateKeyMOMSimple,
	TemplateKeyOneOnOne,
	TemplateKeyInterview,
	TemplateKeyTechReview,
	TemplateKeySalesDiscovery,
	TemplateKeyDailyStandup,
	TemplateKeyGeneral,
	TemplateKeyPodcast,
	TemplateKeyLecture,
	TemplateKeyMusicLyrics,
	TemplateKeyResearchDeepdive,
}

// IsValidTemplate checks whether the given template key is recognized.
func IsValidTemplate(key string) bool {
	for _, t := range ValidTemplates {
		if t == key {
			return true
		}
	}
	return false
}

// DefaultTemplateKey is the fallback template applied when none is specified.
const DefaultTemplateKey = TemplateKeyGeneral

// Language routing constants for STT source detection and summary output generation.
const (
	LanguageAuto          = "auto"
	DefaultOutputLanguage = "id"
)

// Target audience presets for stakeholder communication translation.
const (
	TargetAudienceAuto           = "auto"
	TargetAudienceDevToPM        = "dev_to_pm"
	TargetAudiencePMToExecutive  = "pm_to_executive"
	TargetAudienceTechToBusiness = "technical_to_business"
)

// ValidTargetAudiencePresets enumerates the built-in target audience preset keys.
var ValidTargetAudiencePresets = []string{
	TargetAudienceAuto,
	TargetAudienceDevToPM,
	TargetAudiencePMToExecutive,
	TargetAudienceTechToBusiness,
}

// DefaultSpeakerLabel is the placeholder label assigned to a speaker before diarization renaming.
const DefaultSpeakerLabel = "Speaker 0"

// Visual cue types for video keyframes and presentation slides.
const (
	VisualCueTypeSlide         = "SLIDE"
	VisualCueTypeScreenShare   = "SCREEN_SHARE"
	VisualCueTypeActiveSpeaker = "ACTIVE_SPEAKER"
	VisualCueTypeDemoAction    = "DEMO_ACTION"
)

// Vision analysis content context hints for adaptive keyframe prompting.
const (
	VisionContextMeetingUI  = "MEETING_UI"
	VisionContextTechReview = TemplateKeyTechReview
	VisionContextLecture    = TemplateKeyLecture
	VisionContextTutorial   = "TUTORIAL"
	VisionContextGeneral    = TemplateKeyGeneral
)

// Meeting platform layout detection constants.
const (
	MeetingPlatformNone       = "none"
	MeetingPlatformGoogleMeet = "google_meet"
	MeetingPlatformZoom       = "zoom"
	MeetingPlatformMSTeams    = "ms_teams"
	MeetingPlatformOther      = "other_meeting"
)

// Chat message sender roles.
const (
	ChatRoleUser      = "user"
	ChatRoleAssistant = "assistant"
)

// Single-recording adaptive RAG chat retrieval strategies and budgets.
const (
	ChatRetrievalStrategyVectorTopK     = "vector_top_k"
	ChatRetrievalStrategyFullTranscript = "full_transcript"
	ChatRetrievalStrategyLexicalSearch  = "lexical_search"

	DefaultRecordingChatTopK                = 5
	FullTranscriptChunkTokens               = 500
	FullTranscriptMaxBudgetTokens           = 20000
	FullTranscriptSampledChronologicalCap   = 24
	LexicalSearchMaxMatchingSegmentsPerTerm = 120
)

// Meeting voice bot waitlist default attributes and status.
const (
	DefaultBotPlatform    = "google_meet"
	DefaultBotCompanySize = "1-10"

	WaitlistStatusPending  = "PENDING"
	WaitlistStatusApproved = "APPROVED"
	WaitlistStatusRejected = "REJECTED"
)

// Recording item types.
const (
	RecordingItemTypeRecording = "RECORDING"
	RecordingItemTypeDocument  = "DOCUMENT"
)

// Recording media source types.
const (
	RecordingSourceTypeUpload     = "UPLOAD"
	RecordingSourceTypeLink       = "LINK"
	RecordingSourceTypeMeetingBot = "MEETING_BOT"
	RecordingSourceTypeDocument   = "DOCUMENT"
)

// Meeting bot providers.
const (
	BotProviderDiscord    = "discord"
	BotProviderGoogleMeet = "google_meet"
	BotProviderMSTeams    = "ms_teams"
	BotProviderZoom       = "zoom"
)

// Bot session statuses.
const (
	BotSessionStatusDispatched   = "DISPATCHED"
	BotSessionStatusWaitingAdmit = "WAITING_ADMIT"
	BotSessionStatusJoined       = "JOINED"
	BotSessionStatusRecording    = "RECORDING"
	BotSessionStatusCompleted    = "COMPLETED"
	BotSessionStatusFailed       = "FAILED"
	BotSessionStatusCancelled    = "CANCELLED"
)

// Highlight origin sources.
const (
	HighlightSourceManual = "manual"
	HighlightSourceAI     = "ai"
)

// Notification types for in-app milestone alerts and system notifications.
const (
	NotificationTypeRecordingCompleted = "RECORDING_COMPLETED"
	NotificationTypeRecordingFailed    = "RECORDING_FAILED"
)

// ExportFormat enumerates the supported MOM/transcript export formats.
type ExportFormat string

const (
	ExportFormatMarkdown ExportFormat = "markdown"
	ExportFormatTxt      ExportFormat = "txt"
	ExportFormatJSON     ExportFormat = "json"
	ExportFormatPDF      ExportFormat = "pdf"
	ExportFormatDocx     ExportFormat = "docx"
)

// Meeting bot capability availability statuses.
const (
	CapabilityStatusAvailable  = "available"
	CapabilityStatusComingSoon = "coming_soon"
)

// Bot webhook event types.
const (
	BotWebhookEventWaitingAdmit     = "waiting_admit"
	BotWebhookEventJoined           = "joined"
	BotWebhookEventCallConnected    = "call_connected"
	BotWebhookEventRecording        = "recording"
	BotWebhookEventRecordingStarted = "recording_started"
	BotWebhookEventCompleted        = "completed"
	BotWebhookEventFailed           = "failed"
)

// Bot error codes.
const (
	ErrCodeInvalidProvider      = "INVALID_PROVIDER"
	ErrCodeFeatureComingSoon    = "FEATURE_COMING_SOON"
	ErrCodeInvalidWebhookSecret = "INVALID_WEBHOOK_SECRET"
	ErrCodeSessionNotFound      = "SESSION_NOT_FOUND"
	ErrCodeInvalidEvent         = "INVALID_EVENT"
	ErrCodeBotSessionFailed     = "BOT_SESSION_FAILED"
)

// DefaultExpiredRecordingsCleanupBatchSize defines the fallback batch size when purging expired guest recordings.
const DefaultExpiredRecordingsCleanupBatchSize = 100

// Pipeline error codes.
const (
	ErrCodePipelineTimeout = "ERR_PIPELINE_TIMEOUT"
)

// Document pipeline and validation error codes.
const (
	ErrCodeUnsupportedDocumentType = "ERR_UNSUPPORTED_DOCUMENT_TYPE"
	ErrCodeDocumentExtractionFail  = "ERR_DOCUMENT_EXTRACTION_FAILED"
	ErrCodePDFScannedNotSupported  = "ERR_PDF_SCANNED_NOT_SUPPORTED"
	ErrCodeDocumentQuotaExceeded   = "ERR_DOCUMENT_QUOTA_EXCEEDED"
)

// DefaultMaxLinkImportSizeMB defines the ceiling on imported media from links (2GB = 2048MB).
const DefaultMaxLinkImportSizeMB = 2048

// Adaptive silence-aware audio chunking constants.
const (
	// MinAudioDurationForChunkingSeconds is the threshold duration (10 minutes) before silence chunking activates.
	MinAudioDurationForChunkingSeconds = 600.0
	// DefaultAudioChunkTargetSeconds is the target duration (6 minutes) for each parallel STT audio slice.
	DefaultAudioChunkTargetSeconds = 360.0
	// DefaultAudioChunkMinSeconds is the minimum duration (4 minutes) before accepting a silence boundary.
	DefaultAudioChunkMinSeconds = 240.0
	// DefaultAudioChunkMaxSeconds is the maximum duration (8 minutes) before forcing a slice boundary.
	DefaultAudioChunkMaxSeconds = 480.0
	// DefaultAudioChunkConcurrency is the maximum parallel worker threads for STT chunk transcription.
	DefaultAudioChunkConcurrency = 4
)
