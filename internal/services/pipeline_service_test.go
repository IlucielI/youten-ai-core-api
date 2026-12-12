package services_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	gormPostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"

	"code-base-golang/internal/adapters/audio"
	"code-base-golang/internal/adapters/embedding"
	"code-base-golang/internal/adapters/llm"
	"code-base-golang/internal/adapters/stt"
	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/queue"
	"code-base-golang/internal/repositories"
	"code-base-golang/internal/services"
)

type mockPublisher struct {
	publishedTopics []string
}

func (m *mockPublisher) Ping(ctx context.Context) error { return nil }
func (m *mockPublisher) Publish(ctx context.Context, topic string, payload any) error {
	m.publishedTopics = append(m.publishedTopics, topic)
	return nil
}
func (m *mockPublisher) MustPublish(ctx context.Context, topic string, payload any) {
	_ = m.Publish(ctx, topic, payload)
}

type mockPipelineStorage struct{}

func (m *mockPipelineStorage) Ping(ctx context.Context) error { return nil }
func (m *mockPipelineStorage) Upload(ctx context.Context, bucketName, objectName string, reader io.Reader, size int64, contentType string) error {
	return nil
}
func (m *mockPipelineStorage) Download(ctx context.Context, bucketName, objectName string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("dummy audio bytes")), nil
}
func (m *mockPipelineStorage) Delete(ctx context.Context, bucketName, objectName string) error {
	return nil
}
func (m *mockPipelineStorage) PresignGetObject(ctx context.Context, bucketName, objectName string, expiry time.Duration) (string, error) {
	return "https://mock.storage/get", nil
}
func (m *mockPipelineStorage) PresignPutObject(ctx context.Context, bucketName, objectName string, expiry time.Duration) (string, error) {
	return "https://mock.storage/put", nil
}
func (m *mockPipelineStorage) StatObject(ctx context.Context, bucketName, objectName string) (int64, error) {
	return 1024, nil
}

func setupTestPipelineService(t *testing.T) (*services.Service, sqlmock.Sqlmock, *mockPublisher, func()) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to init gorm: %v", err)
	}

	repo := repositories.New(gormDB)
	storage := &mockPipelineStorage{}
	pub := &mockPublisher{}

	cfg := config.Config{
		AppName:               "youten-test",
		S3BucketName:          "youten-test-bucket",
		RAGChunkTokens:        300,
		RAGChunkOverlapTokens: 50,
	}

	svc := services.New(cfg, repo, storage, pub).
		WithAudioExtractor(audio.NewMock()).
		WithSTT(stt.NewMock()).
		WithLLM(llm.NewMock()).
		WithEmbedding(embedding.NewMock())

	cleanup := func() {
		sqlDB.Close()
	}

	return svc, mock, pub, cleanup
}

func TestPipelineService_ProcessExtraction_Success(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	audioPath := "recordings/" + recID.String() + "/original.mp4"

	// 1. FindRecordingByID
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "original_filename", "audio_url", "status"}).
			AddRow(recID, "Team Standup", "standup.mp4", audioPath, models.RecordingStatusQueued))

	// 2. UpdateRecordingStatus -> EXTRACTING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. UpdateRecordingAudioURL
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs("recordings/"+recID.String()+"/audio.mp3", 120.0, 17, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  audioPath,
	}

	err := svc.ProcessExtraction(context.Background(), p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(pub.publishedTopics) == 0 || pub.publishedTopics[len(pub.publishedTopics)-1] != constants.TopicRecordingTranscribe {
		t.Errorf("expected TopicRecordingTranscribe published, got %v", pub.publishedTopics)
	}
}

func TestPipelineService_ProcessTranscription_NoSpeech(t *testing.T) {
	svc, mock, _, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	audioPath := "recordings/" + recID.String() + "/audio.mp3"

	// Mock STT to return empty transcript
	emptySTT := &stt.MockSTT{
		TranscribeFunc: func(ctx context.Context, reader io.Reader, filename string, opts dtos.STTOptions) (*dtos.TranscriptionResult, error) {
			return &dtos.TranscriptionResult{
				Text:     "",
				Segments: nil,
			}, nil
		},
	}
	svc.WithSTT(emptySTT)

	// 1. FindRecordingByID
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "audio_url", "status", "output_language"}).
			AddRow(recID, "Silent Video", audioPath, models.RecordingStatusExtracting, "id"))

	// 2. UpdateRecordingStatus -> TRANSCRIBING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusTranscribing, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. FailRecording -> FAILED with ERR_NO_SPEECH_DETECTED
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.ErrCodeNoSpeechDetected, "No speech detected in audio recording", models.RecordingStatusFailed, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		AudioPath:   audioPath,
	}

	err := svc.ProcessTranscription(context.Background(), p)
	if err == nil || !strings.Contains(err.Error(), "No speech detected") {
		t.Errorf("expected No speech detected error, got %v", err)
	}
}

func TestPipelineService_RetryRecording_SmartStateRecovery(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()

	// Scenario A: Recording is not FAILED -> ErrInvalidRetryState
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).
			AddRow(recID, models.RecordingStatusCompleted))

	_, err := svc.RetryRecording(context.Background(), recID)
	if !errors.Is(err, constants.ErrInvalidRetryState) {
		t.Errorf("expected ErrInvalidRetryState, got %v", err)
	}

	// Scenario B: Recording is FAILED and has no audioURL -> Dispatches TopicRecordingUploaded
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "audio_url", "status", "selected_template", "output_language"}).
			AddRow(recID, nil, models.RecordingStatusFailed, "GENERAL", "id"))

	// Segments check
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	// Summary check
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	// Chunks check
	mock.ExpectQuery(`SELECT .* FROM "transcript_chunks" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	// Reset status to QUEUED
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusQueued, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	pub.publishedTopics = nil
	p, err := svc.RetryRecording(context.Background(), recID)
	if err != nil {
		t.Fatalf("unexpected error on retry: %v", err)
	}
	if p.Stage != models.RecordingStatusExtracting {
		t.Errorf("expected stage EXTRACTING, got %s", p.Stage)
	}
	if len(pub.publishedTopics) == 0 || pub.publishedTopics[0] != constants.TopicRecordingUploaded {
		t.Errorf("expected TopicRecordingUploaded, got %v", pub.publishedTopics)
	}
}

func TestPipelineService_CheckAndCompleteRecording(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	userID := uuid.New()

	// 1. FindActiveSummaryByRecordingID
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "is_active"}).
			AddRow(uuid.New(), recID, true))

	// 2. ListTranscriptChunksByRecordingID
	mock.ExpectQuery(`SELECT .* FROM "transcript_chunks" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "chunk_index"}).
			AddRow(uuid.New(), recID, 1))

	// 3. FindRecordingByID
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "status", "user_id"}).
			AddRow(recID, "All Hands", models.RecordingStatusIndexing, userID))

	// 4. UpdateRecordingStatus -> COMPLETED
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusCompleted, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 5. CreateNotification
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "notifications".*`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).
			AddRow(uuid.New(), time.Now()))
	mock.ExpectCommit()

	completed, err := svc.CheckAndCompleteRecording(context.Background(), recID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !completed {
		t.Errorf("expected completed to be true")
	}

	if len(pub.publishedTopics) == 0 || pub.publishedTopics[len(pub.publishedTopics)-1] != constants.TopicRecordingCompleted {
		t.Errorf("expected TopicRecordingCompleted, got %v", pub.publishedTopics)
	}
}

type mockPipelineLinkExtractor struct {
	supportsFunc      func(rawURL string) bool
	extractIDFunc     func(rawURL string) (string, error)
	normalizeURLFunc  func(rawURL string) (string, error)
	fetchMetadataFunc func(ctx context.Context, rawURL string) (*dtos.MediaMetadata, error)
	extractAudioFunc  func(ctx context.Context, rawURL string) (*dtos.ExtractedAudio, error)
}

func (m *mockPipelineLinkExtractor) Supports(rawURL string) bool {
	if m.supportsFunc != nil {
		return m.supportsFunc(rawURL)
	}
	return true
}

func (m *mockPipelineLinkExtractor) ExtractID(rawURL string) (string, error) {
	if m.extractIDFunc != nil {
		return m.extractIDFunc(rawURL)
	}
	return "dQw4w9WgXcQ", nil
}

func (m *mockPipelineLinkExtractor) NormalizeURL(rawURL string) (string, error) {
	if m.normalizeURLFunc != nil {
		return m.normalizeURLFunc(rawURL)
	}
	return rawURL, nil
}

func (m *mockPipelineLinkExtractor) FetchMetadata(ctx context.Context, rawURL string) (*dtos.MediaMetadata, error) {
	if m.fetchMetadataFunc != nil {
		return m.fetchMetadataFunc(ctx, rawURL)
	}
	return &dtos.MediaMetadata{ID: "dQw4w9WgXcQ", Title: "Extracted Video Title"}, nil
}

func (m *mockPipelineLinkExtractor) ExtractAudio(ctx context.Context, rawURL string) (*dtos.ExtractedAudio, error) {
	if m.extractAudioFunc != nil {
		return m.extractAudioFunc(ctx, rawURL)
	}
	return &dtos.ExtractedAudio{
		Title:           "Extracted Video Title",
		DurationSeconds: 180.0,
		SizeBytes:       512,
		Stream:          io.NopCloser(strings.NewReader("dummy audio stream")),
		ContentType:     "audio/mpeg",
	}, nil
}

func TestPipelineService_ProcessImport_Success(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	mockExt := &mockPipelineLinkExtractor{}
	svc.WithMediaLinkExtractor(mockExt)

	recID := uuid.New()
	targetURL := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

	// 1. FindRecordingByID
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "original_filename", "audio_url", "status"}).
			AddRow(recID, "YouTube (dQw4w9WgXcQ)", "youtube_dQw4w9WgXcQ.m4a", "", models.RecordingStatusQueued))

	// 2. UpdateRecordingStatus -> EXTRACTING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. UpdateRecordingAudioURL
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs("recordings/"+recID.String()+"/audio.mp3", 180.0, 512, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 4. UpdateRecording (title updated)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE .*`).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		URL:         targetURL,
		Template:    "GENERAL",
		Language:    "en",
	}

	err := svc.ProcessImport(context.Background(), p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(pub.publishedTopics) == 0 || pub.publishedTopics[len(pub.publishedTopics)-1] != constants.TopicRecordingTranscribe {
		t.Errorf("expected TopicRecordingTranscribe published, got %v", pub.publishedTopics)
	}
}

func TestPipelineService_ProcessImport_ExtractorFailure(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	mockExt := &mockPipelineLinkExtractor{
		extractAudioFunc: func(ctx context.Context, rawURL string) (*dtos.ExtractedAudio, error) {
			return nil, errors.New("yt-dlp binary crash")
		},
	}
	svc.WithMediaLinkExtractor(mockExt)

	recID := uuid.New()
	targetURL := "https://www.youtube.com/watch?v=bad"

	// 1. FindRecordingByID
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "original_filename", "audio_url", "status"}).
			AddRow(recID, "YouTube Video", "youtube_bad.m4a", "", models.RecordingStatusQueued))

	// 2. UpdateRecordingStatus -> EXTRACTING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. FailRecording -> FAILED
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.ErrCodeImportFetchFailed, sqlmock.AnyArg(), models.RecordingStatusFailed, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		URL:         targetURL,
	}

	err := svc.ProcessImport(context.Background(), p)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	foundFailed := false
	for _, topic := range pub.publishedTopics {
		if topic == constants.TopicRecordingFailed {
			foundFailed = true
		}
	}
	if !foundFailed {
		t.Errorf("expected TopicRecordingFailed published, got %v", pub.publishedTopics)
	}
}

func TestPipelineService_ProcessImport_GoogleDrive_Success(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	mockExt := &mockPipelineLinkExtractor{
		extractAudioFunc: func(ctx context.Context, rawURL string) (*dtos.ExtractedAudio, error) {
			return &dtos.ExtractedAudio{
				Stream:          io.NopCloser(bytes.NewReader([]byte("gdrive-audio-data"))),
				SizeBytes:       17,
				DurationSeconds: 120.0,
				ContentType:     "audio/mpeg",
				Filename:        "quarterly_sync.mp3",
				Title:           "Quarterly Sync Meeting",
			}, nil
		},
	}
	svc.WithMediaLinkExtractor(mockExt)

	recID := uuid.New()
	targetURL := "https://drive.google.com/file/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/view"

	// 1. FindRecordingByID
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "original_filename", "audio_url", "status"}).
			AddRow(recID, "Google Drive (1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms)", "import_1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms.m4a", "", models.RecordingStatusQueued))

	// 2. UpdateRecordingStatus -> EXTRACTING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. UpdateRecordingAudioURL
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs("recordings/"+recID.String()+"/audio.mp3", 120.0, 17, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 4. UpdateRecording (title updated to "Quarterly Sync Meeting")
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE .*`).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		URL:         targetURL,
		Template:    "GENERAL",
		Language:    "en",
	}

	err := svc.ProcessImport(context.Background(), p)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(pub.publishedTopics) == 0 || pub.publishedTopics[len(pub.publishedTopics)-1] != constants.TopicRecordingTranscribe {
		t.Errorf("expected TopicRecordingTranscribe published, got %v", pub.publishedTopics)
	}
}

func TestPipelineService_ProcessImport_GoogleDrive_PermissionDenied(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	mockExt := &mockPipelineLinkExtractor{
		extractAudioFunc: func(ctx context.Context, rawURL string) (*dtos.ExtractedAudio, error) {
			return nil, errors.New("access denied: file is private or restricted")
		},
	}
	svc.WithMediaLinkExtractor(mockExt)

	recID := uuid.New()
	targetURL := "https://drive.google.com/file/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/view"

	// 1. FindRecordingByID
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "original_filename", "audio_url", "status"}).
			AddRow(recID, "Media Import", "import_gdrive.m4a", "", models.RecordingStatusQueued))

	// 2. UpdateRecordingStatus -> EXTRACTING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. FailRecording -> FAILED with ErrCodeGdriveAccessDenied
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.ErrCodeGDriveAccessDenied, sqlmock.AnyArg(), models.RecordingStatusFailed, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		URL:         targetURL,
	}

	err := svc.ProcessImport(context.Background(), p)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	foundFailed := false
	for _, topic := range pub.publishedTopics {
		if topic == constants.TopicRecordingFailed {
			foundFailed = true
		}
	}
	if !foundFailed {
		t.Errorf("expected TopicRecordingFailed published, got %v", pub.publishedTopics)
	}
}

func TestPipelineService_ProcessImport_UnsupportedMediaType(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	mockExt := &mockPipelineLinkExtractor{
		extractAudioFunc: func(ctx context.Context, rawURL string) (*dtos.ExtractedAudio, error) {
			return nil, errors.New("unsupported media format")
		},
	}
	svc.WithMediaLinkExtractor(mockExt)

	recID := uuid.New()
	targetURL := "https://drive.google.com/file/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/view"

	// 1. FindRecordingByID
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "original_filename", "audio_url", "status"}).
			AddRow(recID, "Media Import", "import_gdrive.m4a", "", models.RecordingStatusQueued))

	// 2. UpdateRecordingStatus -> EXTRACTING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 3. FailRecording -> FAILED with ErrCodeUnsupportedMediaType
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.ErrCodeUnsupportedMediaType, sqlmock.AnyArg(), models.RecordingStatusFailed, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		URL:         targetURL,
	}

	err := svc.ProcessImport(context.Background(), p)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	foundFailed := false
	for _, topic := range pub.publishedTopics {
		if topic == constants.TopicRecordingFailed {
			foundFailed = true
		}
	}
	if !foundFailed {
		t.Errorf("expected TopicRecordingFailed published, got %v", pub.publishedTopics)
	}
}

func TestPipelineService_HasNativeSpeakerLabels(t *testing.T) {
	// Case 1: Empty segments -> false
	if services.HasNativeSpeakerLabels(nil) {
		t.Error("expected false for nil segments")
	}

	// Case 2: Segments with default "Speaker 0" -> false
	defaultSegs := []dtos.SegmentResult{
		{Text: "Halo", SpeakerLabel: "Speaker 0"},
		{Text: "Dunia", SpeakerLabel: "Speaker 0"},
	}
	if services.HasNativeSpeakerLabels(defaultSegs) {
		t.Error("expected false for default Speaker 0 segments")
	}

	// Case 3: Segments with distinct native acoustic labels -> true
	nativeSegs := []dtos.SegmentResult{
		{Text: "Halo", SpeakerLabel: "SPEAKER_00"},
		{Text: "Dunia", SpeakerLabel: "SPEAKER_01"},
	}
	if !services.HasNativeSpeakerLabels(nativeSegs) {
		t.Error("expected true for native acoustic segments")
	}

	// Case 4: Segments with AcousticSpeaker field populated -> true
	acousticSegs := []dtos.SegmentResult{
		{Text: "Halo", AcousticSpeaker: "Speaker A"},
		{Text: "Dunia", AcousticSpeaker: "Speaker B"},
	}
	if !services.HasNativeSpeakerLabels(acousticSegs) {
		t.Error("expected true for AcousticSpeaker segments")
	}

	// Case 5: Exactly 50% labeled (2 out of 4) -> false (strict majority required)
	halfLabeled := []dtos.SegmentResult{
		{Text: "S1", SpeakerLabel: "SPEAKER_00"},
		{Text: "S2", SpeakerLabel: "SPEAKER_01"},
		{Text: "S3", SpeakerLabel: constants.DefaultSpeakerLabel},
		{Text: "S4", SpeakerLabel: ""},
	}
	if services.HasNativeSpeakerLabels(halfLabeled) {
		t.Error("expected false for exactly 50% labeled segments (requires strict majority)")
	}

	// Case 6: Strict majority labeled (3 out of 4) -> true
	majorityLabeled := append(halfLabeled[:2], dtos.SegmentResult{Text: "S3", SpeakerLabel: "SPEAKER_02"}, halfLabeled[3])
	if !services.HasNativeSpeakerLabels(majorityLabeled) {
		t.Error("expected true for >50% labeled segments")
	}
}

func TestPipelineService_TranscribeAudioAdaptive(t *testing.T) {
	svc, _, _, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	opts := dtos.STTOptions{Language: "id"}

	// 1. Short duration (< 600s) -> delegates directly to Transcribe
	mockSTT := stt.NewMock()
	mockSTT.TranscribeFunc = func(ctx context.Context, reader io.Reader, filename string, opts dtos.STTOptions) (*dtos.TranscriptionResult, error) {
		return &dtos.TranscriptionResult{Text: "single pass short"}, nil
	}
	svc.WithSTT(mockSTT)

	res, err := svc.TranscribeAudioAdaptive(context.Background(), strings.NewReader("audio"), 300.0, opts, recID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Text != "single pass short" {
		t.Errorf("expected single pass short, got %s", res.Text)
	}

	// 2. Long duration (>= 600s) with AudioSlicer returning multiple chunks
	mockExtractor := audio.NewMock()
	mockExtractor.SliceFn = func(ctx context.Context, input io.Reader, filename string, totalDurationSec float64) ([]dtos.AudioChunk, error) {
		return []dtos.AudioChunk{
			{Index: 0, StartOffsetSec: 0, DurationSeconds: 360, Data: []byte("c1"), Format: "mp3"},
			{Index: 1, StartOffsetSec: 360, DurationSeconds: 360, Data: []byte("c2"), Format: "mp3"},
		}, nil
	}
	svc.WithAudioExtractor(mockExtractor)

	parallelCalled := false
	mockSTT.TranscribeChunksFunc = func(ctx context.Context, chunks []dtos.AudioChunk, opts dtos.STTOptions) (*dtos.TranscriptionResult, error) {
		parallelCalled = true
		return &dtos.TranscriptionResult{Text: "parallel chunks transcribed"}, nil
	}

	resLong, err := svc.TranscribeAudioAdaptive(context.Background(), strings.NewReader("long audio"), 720.0, opts, recID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !parallelCalled {
		t.Error("expected parallel chunk transcription to be called")
	}
	if resLong.Text != "parallel chunks transcribed" {
		t.Errorf("expected parallel chunks transcribed, got %s", resLong.Text)
	}

	// 3. Nil reader -> error
	_, err = svc.TranscribeAudioAdaptive(context.Background(), nil, 300.0, opts, recID)
	if err == nil {
		t.Error("expected error for nil reader")
	}

	// 4. Slicing error falls back cleanly to single-pass STT without empty audio
	mockExtractor.SliceFn = func(ctx context.Context, input io.Reader, filename string, totalDurationSec float64) ([]dtos.AudioChunk, error) {
		return nil, errors.New("slice failed")
	}
	var receivedAudio []byte
	mockSTT.TranscribeFunc = func(ctx context.Context, reader io.Reader, filename string, opts dtos.STTOptions) (*dtos.TranscriptionResult, error) {
		receivedAudio, _ = io.ReadAll(reader)
		return &dtos.TranscriptionResult{Text: "fallback success"}, nil
	}

	resFallback, err := svc.TranscribeAudioAdaptive(context.Background(), strings.NewReader("buffered audio stream"), 720.0, opts, recID)
	if err != nil {
		t.Fatalf("unexpected fallback error: %v", err)
	}
	if resFallback.Text != "fallback success" {
		t.Errorf("expected fallback success, got %s", resFallback.Text)
	}
	if string(receivedAudio) != "buffered audio stream" {
		t.Errorf("expected 'buffered audio stream', got '%s'", string(receivedAudio))
	}
}

func TestProcessTranscription_SilentVideo_DispatchesVisualStage(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	sourceVideo := "recordings/" + recID.String() + "/silent_demo.mp4"
	audioKey := "recordings/" + recID.String() + "/audio.mp3"

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "original_filename", "source_media_url", "audio_url", "output_language"}).
			AddRow(recID, "silent_demo.mp4", &sourceVideo, &audioKey, "en"))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusTranscribing, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	svc.SetSTT(&stt.MockSTT{
		TranscribeFunc: func(ctx context.Context, reader io.Reader, filename string, opts dtos.STTOptions) (*dtos.TranscriptionResult, error) {
			return &dtos.TranscriptionResult{Text: "", Segments: nil}, nil
		},
	})

	pub.publishedTopics = nil
	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		AudioPath:   audioKey,
	}
	if err := svc.ProcessTranscription(context.Background(), p); err != nil {
		t.Fatalf("expected silent video to dispatch visual stage without error, got: %v", err)
	}
	if len(pub.publishedTopics) != 1 || pub.publishedTopics[0] != constants.TopicRecordingVisual {
		t.Errorf("expected TopicRecordingVisual published, got %v", pub.publishedTopics)
	}
}

func TestProcessSummarization_SilentVideoFallback_UsesKeyframes(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "selected_template", "output_language", "status"}).
			AddRow(recID, constants.TemplateKeyGeneral, "en", models.RecordingStatusTranscribing))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusSummarizing, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1.*`).
		WithArgs(constants.TemplateKeyGeneral, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1.*`).
		WithArgs(constants.TemplateKeyGeneral, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	// Empty transcript segments
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	// Visual keyframes exist for silent video
	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "timestamp_seconds", "cue_type", "title", "extracted_text", "visual_summary"}).
			AddRow(uuid.New(), recID, 5.0, constants.VisualCueTypeSlide, "Product Demo", "Signup Flow", "Shows user onboarding steps"))

	svc.SetLLM(&llm.MockLLM{
		GenerateStructuredFunc: func(ctx context.Context, systemPrompt, userContent string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
			if !strings.Contains(userContent, "Product Demo") {
				return nil, errors.New("summarization prompt missing keyframe title: " + userContent)
			}
			if !strings.Contains(userContent, "Signup Flow") {
				return nil, errors.New("summarization prompt missing keyframe extracted text: " + userContent)
			}
			if !strings.Contains(userContent, "Shows user onboarding steps") {
				return nil, errors.New("summarization prompt missing keyframe visual summary: " + userContent)
			}
			return &dtos.StructuredResponse{
				RawJSON: `{"executive_summary":"Silent product demo walkthrough"}`,
			}, nil
		},
	})

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "summaries" SET .*`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "summaries"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()

	// CheckAndCompleteRecording -> FindActiveSummaryByRecordingID, ListTranscriptChunksByRecordingID
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}).AddRow(uuid.New(), recID))
	mock.ExpectQuery(`SELECT .* FROM "transcript_chunks" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	pub.publishedTopics = nil
	if err := svc.ProcessSummarization(context.Background(), queue.RecordingPipelinePayload{RecordingID: recID}); err != nil {
		t.Fatalf("expected silent video summarization to succeed, got: %v", err)
	}
}

func TestProcessIndexing_SilentVideoFallback_UsesKeyframes(t *testing.T) {
	svc, mock, _, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).
			AddRow(recID, models.RecordingStatusTranscribing))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusIndexing, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// Empty transcript segments
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	// Visual keyframes exist
	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "timestamp_seconds", "cue_type", "title", "extracted_text", "visual_summary"}).
			AddRow(uuid.New(), recID, 10.0, constants.VisualCueTypeScreenShare, "Dashboard", "MRR $50k", "Revenue chart"))

	var capturedTexts []string
	svc.SetEmbedding(&embedding.MockEmbedding{
		CreateEmbeddingsFunc: func(ctx context.Context, texts []string) ([][]float32, error) {
			capturedTexts = append(capturedTexts, texts...)
			res := make([][]float32, len(texts))
			for i := range texts {
				res[i] = make([]float32, 1536)
			}
			return res, nil
		},
	})

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "transcript_chunks" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "transcript_chunks"`).
		WithArgs(recID, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), time.Now()))
	mock.ExpectCommit()

	// CheckAndCompleteRecording
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectQuery(`SELECT .* FROM "transcript_chunks" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))

	if err := svc.ProcessIndexing(context.Background(), queue.RecordingPipelinePayload{RecordingID: recID}); err != nil {
		t.Fatalf("expected silent video indexing to succeed, got: %v", err)
	}
	joined := strings.Join(capturedTexts, "\n")
	if !strings.Contains(joined, "MRR $50k") || !strings.Contains(joined, "Revenue chart") {
		t.Errorf("expected keyframe content in indexed chunks, got: %v", capturedTexts)
	}
}

func TestProcessChapterization_SilentVideoFallback_UsesKeyframes(t *testing.T) {
	svc, mock, _, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).
			AddRow(recID, models.RecordingStatusTranscribing))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "timestamp_seconds", "cue_type", "title", "extracted_text", "visual_summary"}).
			AddRow(uuid.New(), recID, 0.0, constants.VisualCueTypeSlide, "Intro Slide", "Welcome", "Opening slide"))

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "chapters" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "chapters"`).
		WithArgs(recID, "Chapter 1: Intro Slide", sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "highlights" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "highlights"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectQuery(`SELECT .* FROM "transcript_chunks" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	if err := svc.ProcessChapterization(context.Background(), queue.RecordingPipelinePayload{RecordingID: recID}); err != nil {
		t.Fatalf("expected silent video chapterization to succeed, got: %v", err)
	}
}

func TestResumeRecordingPipeline_SilentVideo_WithKeyframes_SkipsTranscribe(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	audioURL := "recordings/" + recID.String() + "/audio.mp3"
	sourceURL := "recordings/" + recID.String() + "/video.mp4"
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		Status:           models.RecordingStatusFailed,
		AudioURL:         &audioURL,
		SourceMediaURL:   &sourceURL,
		SelectedTemplate: constants.TemplateKeyGeneral,
		OutputLanguage:   "en",
		AnalyticsData:    models.JSONMap{"visual_status": models.RecordingStatusCompleted},
	}

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectQuery(`SELECT .* FROM "transcript_chunks" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}).AddRow(uuid.New(), recID))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusTranscribing, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	pub.publishedTopics = nil
	payload, err := svc.ResumeRecordingPipeline(context.Background(), rec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if payload.SourcePath != sourceURL {
		t.Errorf("expected SourcePath %q populated, got %q", sourceURL, payload.SourcePath)
	}
	for _, topic := range pub.publishedTopics {
		if topic == constants.TopicRecordingTranscribe {
			t.Fatalf("did not expect TopicRecordingTranscribe when keyframes exist")
		}
	}
	if len(pub.publishedTopics) != 2 {
		t.Errorf("expected Summarize and Index fan-out (2 topics), got %v", pub.publishedTopics)
	}
}

type mockVideoMediaExtractor struct {
	extractMediaFn func(ctx context.Context, rawURL string, opts dtos.KeyframeExtractionOptions) (*dtos.ExtractedMedia, error)
}

func (m *mockVideoMediaExtractor) Supports(rawURL string) bool { return true }
func (m *mockVideoMediaExtractor) ExtractID(rawURL string) (string, error) {
	return "vid123", nil
}
func (m *mockVideoMediaExtractor) NormalizeURL(rawURL string) (string, error) {
	return rawURL, nil
}
func (m *mockVideoMediaExtractor) FetchMetadata(ctx context.Context, rawURL string) (*dtos.MediaMetadata, error) {
	return &dtos.MediaMetadata{Title: "YT Video"}, nil
}
func (m *mockVideoMediaExtractor) ExtractAudio(ctx context.Context, rawURL string) (*dtos.ExtractedAudio, error) {
	return nil, errors.New("should call ExtractMedia instead of ExtractAudio")
}
func (m *mockVideoMediaExtractor) ExtractMedia(ctx context.Context, rawURL string, opts dtos.KeyframeExtractionOptions) (*dtos.ExtractedMedia, error) {
	return m.extractMediaFn(ctx, rawURL, opts)
}

type mockCapturingPublisher struct {
	topics   []string
	payloads []queue.RecordingPipelinePayload
}

func (m *mockCapturingPublisher) Ping(ctx context.Context) error { return nil }
func (m *mockCapturingPublisher) Publish(ctx context.Context, topic string, payload any) error {
	m.topics = append(m.topics, topic)
	if p, ok := payload.(queue.RecordingPipelinePayload); ok {
		m.payloads = append(m.payloads, p)
	}
	return nil
}
func (m *mockCapturingPublisher) MustPublish(ctx context.Context, topic string, payload any) {
	_ = m.Publish(ctx, topic, payload)
}

func TestProcessImport_VideoMediaLinkExtractor_UploadsKeyframes(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to init gorm: %v", err)
	}

	repo := repositories.New(gormDB)
	storage := &mockVisualStorage{}
	pub := &mockCapturingPublisher{}
	svc := services.New(config.Config{S3BucketName: "test-bucket", DefaultMaxLinkImportSizeMB: 100}, repo, storage)
	svc.SetPublisher(pub)
	svc.SetMediaLinkExtractor(&mockVideoMediaExtractor{
		extractMediaFn: func(ctx context.Context, rawURL string, opts dtos.KeyframeExtractionOptions) (*dtos.ExtractedMedia, error) {
			return &dtos.ExtractedMedia{
				Audio: &dtos.ExtractedAudio{
					Stream:          io.NopCloser(strings.NewReader("mp3-bytes")),
					SizeBytes:       9,
					DurationSeconds: 60,
					Title:           "Imported Video",
				},
				Keyframes: []dtos.ExtractedKeyframe{
					{SequenceOrder: 1, TimestampSeconds: 3.5, ImageBytes: []byte("jpg1"), MimeType: "image/jpeg"},
					{SequenceOrder: 2, TimestampSeconds: 18.0, ImageBytes: []byte("jpg2"), MimeType: "image/jpeg"},
				},
			}, nil
		},
	})

	recID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "source_type", "analytics_data"}).
			AddRow(recID, "YouTube Video", constants.RecordingSourceTypeLink, []byte(`{"source_url":"https://www.youtube.com/watch?v=dQw4w9WgXcQ"}`)))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// UpdateRecordingAudioURL
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .*`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// UpdateRecording (title update)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .*`).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		URL:         "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
	}
	if err := svc.ProcessImport(context.Background(), p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 1 audio + 2 keyframes = 3 uploads
	if storage.uploadCalls != 3 {
		t.Errorf("expected 3 uploads (1 audio + 2 keyframes), got %d", storage.uploadCalls)
	}
	if len(pub.topics) != 1 || pub.topics[0] != constants.TopicRecordingTranscribe {
		t.Fatalf("expected TopicRecordingTranscribe published, got %v", pub.topics)
	}
	if len(pub.payloads) != 1 || len(pub.payloads[0].KeyframePaths) != 2 {
		t.Errorf("expected 2 KeyframePaths on next payload, got %+v", pub.payloads)
	}
}

func TestPipelineService_ProcessImport_FlatLinkImportLimitForAuthenticatedUser(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{Conn: sqlDB}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := repositories.New(gormDB)
	storage := &mockVisualStorage{}
	pub := &mockCapturingPublisher{}
	svc := services.New(config.Config{S3BucketName: "test-bucket"}, repo, storage)
	svc.SetPublisher(pub)

	var capturedMaxBytes int64
	svc.SetMediaLinkExtractor(&mockVideoMediaExtractor{
		extractMediaFn: func(ctx context.Context, rawURL string, opts dtos.KeyframeExtractionOptions) (*dtos.ExtractedMedia, error) {
			capturedMaxBytes = services.GetMaxAudioSizeBytes(ctx, 0)
			return &dtos.ExtractedMedia{
				Audio: &dtos.ExtractedAudio{
					Stream:          io.NopCloser(strings.NewReader("mp3-bytes")),
					SizeBytes:       9,
					DurationSeconds: 10,
					Title:           "Flat Limit Video",
				},
			}, nil
		},
	})

	recID := uuid.New()
	userID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "title", "source_type", "analytics_data"}).
			AddRow(recID, userID, "YouTube Video", constants.RecordingSourceTypeLink, []byte(`{"source_url":"https://www.youtube.com/watch?v=dQw4w9WgXcQ"}`)))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .*`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .*`).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := svc.ProcessImport(context.Background(), queue.RecordingPipelinePayload{
		RecordingID: recID,
		URL:         "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expectedMaxBytes := int64(constants.DefaultMaxLinkImportSizeMB) * 1024 * 1024
	if capturedMaxBytes != expectedMaxBytes {
		t.Errorf("expected flat link import limit %d bytes (2GB), got %d", expectedMaxBytes, capturedMaxBytes)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled expectations: %s", err)
	}
}

func TestPipelineService_ProcessTranscription_AutoLanguageDecoupledFromOutputLanguage(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()
	mock.MatchExpectationsInOrder(false)

	recID := uuid.New()
	audioPath := "recordings/" + recID.String() + "/audio.mp3"

	var capturedSTTLang string
	svc.WithSTT(&stt.MockSTT{
		TranscribeFunc: func(ctx context.Context, reader io.Reader, filename string, opts dtos.STTOptions) (*dtos.TranscriptionResult, error) {
			capturedSTTLang = opts.Language
			return &dtos.TranscriptionResult{
				Text:     "Konnichiwa minasan",
				Language: "ja",
				Duration: 12.0,
				Segments: []dtos.SegmentResult{
					{Start: 0.0, End: 5.0, Text: "Konnichiwa minasan"},
				},
			}, nil
		},
	})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "audio_url", "status", "output_language"}).
			AddRow(recID, "Global Sync", audioPath, models.RecordingStatusExtracting, "en"))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusTranscribing, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// DeleteTranscriptSegmentsByRecordingID + CreateTranscriptSegments
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "transcript_segments" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "transcript_segments"`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
	mock.ExpectCommit()

	// UpdateRecordingDurationAndLanguage with detected "ja"
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .*`).
		WithArgs("ja", 12.0, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID:    recID,
		AudioPath:      audioPath,
		Language:       "en",
		SourceLanguage: constants.LanguageAuto,
		TargetAudience: constants.TargetAudienceDevToPM,
	}
	if err := svc.ProcessTranscription(context.Background(), p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedSTTLang != "" {
		t.Errorf("expected STT language to be empty for auto-detect (not overridden by output_language 'en'), got %q", capturedSTTLang)
	}
	if len(pub.publishedTopics) != 1 || pub.publishedTopics[0] != constants.TopicRecordingVisual {
		t.Errorf("expected visual stage topic published, got %v", pub.publishedTopics)
	}
}

func TestPipelineService_ProcessSummarization_AutoOutputFollowsDetectedLanguageAndTargetAudience(t *testing.T) {
	svc, mock, _, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "selected_template", "output_language", "detected_language", "status"}).
			AddRow(recID, constants.TemplateKeyGeneral, constants.LanguageAuto, "ja", models.RecordingStatusTranscribing))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusSummarizing, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1.*`).
		WithArgs(constants.TemplateKeyGeneral, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1.*`).
		WithArgs(constants.TemplateKeyGeneral, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"}).
			AddRow(uuid.New(), recID, "Speaker 0", "Konnichiwa", 0.0, 4.0))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	var capturedUserPrompt string
	svc.SetLLM(&llm.MockLLM{
		GenerateStructuredFunc: func(ctx context.Context, systemPrompt, userContent string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
			capturedUserPrompt = userContent
			return &dtos.StructuredResponse{
				RawJSON: `{"executive_summary":"Summary in Japanese"}`,
			}, nil
		},
	})

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "summaries" SET .*`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "summaries"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}).AddRow(uuid.New(), recID))
	mock.ExpectQuery(`SELECT .* FROM "transcript_chunks" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	err := svc.ProcessSummarization(context.Background(), queue.RecordingPipelinePayload{
		RecordingID:    recID,
		Language:       constants.LanguageAuto,
		TargetAudience: constants.TargetAudienceDevToPM,
	})
	if err != nil {
		t.Fatalf("expected summarization to succeed, got: %v", err)
	}
	if !strings.Contains(capturedUserPrompt, "in ja:") {
		t.Errorf("expected prompt to use detected language 'ja', got: %s", capturedUserPrompt)
	}
	if !strings.Contains(capturedUserPrompt, "Target Audience: dev_to_pm") {
		t.Errorf("expected prompt to include Target Audience dev_to_pm, got: %s", capturedUserPrompt)
	}
}
