package services

import (
	"context"
	"net/http"
	"sync"
	"time"

	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/repositories"
	"code-base-golang/internal/sse"
)

// MediaFetcher defines a function signature to safely stream external media.
type MediaFetcher func(ctx context.Context, targetURL string, timeout time.Duration) (*http.Response, error)

// Service is the unified application service container.
type Service struct {
	cfg            config.Config
	storage        FileStorage
	repo           *repositories.Repositories
	publisher      EventPublisher
	mailer         EmailSender
	stt            STTProvider
	llm            LLMProvider
	embedding      EmbeddingProvider
	audioExtractor     AudioExtractor
	visualExtractor    VisualExtractor
	visionAnalyzer     VisionAnalyzer
	localOCR           LocalOCRExtractor
	mediaLinkExtractor MediaLinkExtractor
	mediaFetcher       MediaFetcher
	sseHub                sse.Hub
	botProviders          map[string]MeetingBotProvider
	googleCalendar        GoogleCalendarClient
	googleOAuthHTTPClient *http.Client
	resendMu              sync.Mutex
	resendCooldowns   map[string]time.Time
	resendDailyCounts map[string]int
}

// New creates a new unified service container.
func New(cfg config.Config, repo *repositories.Repositories, storage FileStorage, publisher ...EventPublisher) *Service {
	var pub EventPublisher
	if len(publisher) > 0 {
		pub = publisher[0]
	}
	return &Service{
		cfg:               cfg,
		storage:           storage,
		repo:              repo,
		publisher:         pub,
		sseHub:            sse.NewHub(),
		botProviders:      make(map[string]MeetingBotProvider),
		resendCooldowns:   make(map[string]time.Time),
		resendDailyCounts: make(map[string]int),
	}
}

// SetStorage allows injecting or overriding storage adapter (e.g. for testing or switching provider).
func (s *Service) SetStorage(storage FileStorage) {
	s.storage = storage
}

// Storage returns the underlying file storage provider.
func (s *Service) Storage() FileStorage {
	return s.storage
}

// SetRepositories allows injecting or overriding repositories (e.g. for testing).
func (s *Service) SetRepositories(repo *repositories.Repositories) {
	s.repo = repo
}

// Repositories returns the underlying repositories container.
func (s *Service) Repositories() *repositories.Repositories {
	return s.repo
}

// SetPublisher allows injecting or overriding event publisher adapter (e.g. for testing or switching broker).
func (s *Service) SetPublisher(pub EventPublisher) {
	s.publisher = pub
}

// Publisher returns the underlying event publisher adapter.
func (s *Service) Publisher() EventPublisher {
	return s.publisher
}

// SetMailer allows injecting or overriding email sender adapter (e.g. for testing or switching mail provider).
func (s *Service) SetMailer(mailer EmailSender) {
	s.mailer = mailer
}

// WithMailer fluently sets the email sender adapter.
func (s *Service) WithMailer(mailer EmailSender) *Service {
	s.mailer = mailer
	return s
}

// SetGoogleOAuthHTTPClient sets the HTTP client used for Google OAuth sign-in exchanges.
func (s *Service) SetGoogleOAuthHTTPClient(client *http.Client) {
	s.googleOAuthHTTPClient = client
}

// Mailer returns the underlying email sender adapter.
func (s *Service) Mailer() EmailSender {
	return s.mailer
}

// SetSTT allows injecting or overriding STT provider adapter.
func (s *Service) SetSTT(stt STTProvider) {
	s.stt = stt
}

// WithSTT fluently sets the STT provider adapter.
func (s *Service) WithSTT(stt STTProvider) *Service {
	s.stt = stt
	return s
}

// STT returns the underlying STT provider adapter.
func (s *Service) STT() STTProvider {
	return s.stt
}

// SetLLM allows injecting or overriding LLM provider adapter.
func (s *Service) SetLLM(llm LLMProvider) {
	s.llm = llm
}

// WithLLM fluently sets the LLM provider adapter.
func (s *Service) WithLLM(llm LLMProvider) *Service {
	s.llm = llm
	return s
}

// LLM returns the underlying LLM provider adapter.
func (s *Service) LLM() LLMProvider {
	return s.llm
}

// SetEmbedding allows injecting or overriding Embedding provider adapter.
func (s *Service) SetEmbedding(emb EmbeddingProvider) {
	s.embedding = emb
}

// WithEmbedding fluently sets the Embedding provider adapter.
func (s *Service) WithEmbedding(emb EmbeddingProvider) *Service {
	s.embedding = emb
	return s
}

// Embedding returns the underlying Embedding provider adapter.
func (s *Service) Embedding() EmbeddingProvider {
	return s.embedding
}

// SetAudioExtractor allows injecting or overriding AudioExtractor adapter.
func (s *Service) SetAudioExtractor(ext AudioExtractor) {
	s.audioExtractor = ext
}

// WithAudioExtractor fluently sets the AudioExtractor adapter.
func (s *Service) WithAudioExtractor(ext AudioExtractor) *Service {
	s.audioExtractor = ext
	return s
}

// AudioExtractor returns the underlying AudioExtractor adapter.
func (s *Service) AudioExtractor() AudioExtractor {
	return s.audioExtractor
}

// SetVisualExtractor allows injecting or overriding VisualExtractor adapter.
func (s *Service) SetVisualExtractor(ext VisualExtractor) {
	s.visualExtractor = ext
}

// WithVisualExtractor fluently sets the VisualExtractor adapter.
func (s *Service) WithVisualExtractor(ext VisualExtractor) *Service {
	s.visualExtractor = ext
	return s
}

// VisualExtractor returns the underlying VisualExtractor adapter.
func (s *Service) VisualExtractor() VisualExtractor {
	return s.visualExtractor
}

// SetVisionAnalyzer allows injecting or overriding VisionAnalyzer adapter.
func (s *Service) SetVisionAnalyzer(va VisionAnalyzer) {
	s.visionAnalyzer = va
}

// WithVisionAnalyzer fluently sets the VisionAnalyzer adapter.
func (s *Service) WithVisionAnalyzer(va VisionAnalyzer) *Service {
	s.visionAnalyzer = va
	return s
}

// VisionAnalyzer returns the underlying VisionAnalyzer adapter.
func (s *Service) VisionAnalyzer() VisionAnalyzer {
	return s.visionAnalyzer
}

// SetLocalOCR allows injecting or overriding local fast-path OCR adapter.
func (s *Service) SetLocalOCR(ocr LocalOCRExtractor) {
	s.localOCR = ocr
}

// WithLocalOCR fluently sets the local fast-path OCR adapter.
func (s *Service) WithLocalOCR(ocr LocalOCRExtractor) *Service {
	s.localOCR = ocr
	return s
}

// LocalOCR returns the underlying local fast-path OCR adapter.
func (s *Service) LocalOCR() LocalOCRExtractor {
	return s.localOCR
}

// SetMediaLinkExtractor allows injecting or overriding external media link extractor.
func (s *Service) SetMediaLinkExtractor(ext MediaLinkExtractor) {
	s.mediaLinkExtractor = ext
}

// WithMediaLinkExtractor fluently sets the external media link extractor.
func (s *Service) WithMediaLinkExtractor(ext MediaLinkExtractor) *Service {
	s.mediaLinkExtractor = ext
	return s
}

// MediaLinkExtractor returns the underlying external media link extractor.
func (s *Service) MediaLinkExtractor() MediaLinkExtractor {
	return s.mediaLinkExtractor
}


// SetMediaFetcher allows injecting or overriding external media streaming fetcher (used in testing).
func (s *Service) SetMediaFetcher(fetcher MediaFetcher) {
	s.mediaFetcher = fetcher
}

// WithMediaFetcher fluently sets the external media streaming fetcher.
func (s *Service) WithMediaFetcher(fetcher MediaFetcher) *Service {
	s.mediaFetcher = fetcher
	return s
}

// SetSSEHub allows injecting or overriding SSE hub (e.g. for testing).
func (s *Service) SetSSEHub(hub sse.Hub) {
	s.sseHub = hub
}

// WithSSEHub fluently sets the SSE hub.
func (s *Service) WithSSEHub(hub sse.Hub) *Service {
	s.sseHub = hub
	return s
}

// SSEHub returns the underlying SSE hub.
func (s *Service) SSEHub() sse.Hub {
	return s.sseHub
}

// RegisterBotProvider registers or updates a meeting voice bot provider.
func (s *Service) RegisterBotProvider(provider MeetingBotProvider) {
	if provider == nil {
		return
	}
	if s.botProviders == nil {
		s.botProviders = make(map[string]MeetingBotProvider)
	}
	s.botProviders[provider.ProviderName()] = provider
}

// WithBotProvider fluently registers a meeting voice bot provider.
func (s *Service) WithBotProvider(provider MeetingBotProvider) *Service {
	s.RegisterBotProvider(provider)
	return s
}

// BotProvider returns a registered voice bot provider by name.
func (s *Service) BotProvider(name string) (MeetingBotProvider, bool) {
	if s.botProviders == nil {
		return nil, false
	}
	p, exists := s.botProviders[name]
	return p, exists
}

// SetGoogleCalendarClient injects the Google Calendar client.
func (s *Service) SetGoogleCalendarClient(client GoogleCalendarClient) {
	s.googleCalendar = client
}

// WithGoogleCalendarClient fluently sets the Google Calendar client.
func (s *Service) WithGoogleCalendarClient(client GoogleCalendarClient) *Service {
	s.googleCalendar = client
	return s
}

// GoogleCalendar returns the underlying Google Calendar client.
func (s *Service) GoogleCalendar() GoogleCalendarClient {
	return s.googleCalendar
}

// wrapError wraps unknown or system errors into structured AppError.
func (s *Service) wrapError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	return constants.ErrInternalServerError.Wrap(err)
}
