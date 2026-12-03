package services_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/queue"
	"code-base-golang/internal/repositories"
	"code-base-golang/internal/services"
)

// mockStorage implements services.FileStorage for visual tests.
type mockVisualStorage struct {
	mu           sync.Mutex
	downloadData []byte
	downloadErr  error
	uploadCalls  int
	uploadErr    error
	deletedKeys  []string
}

func (m *mockVisualStorage) Ping(ctx context.Context) error {
	return nil
}

func (m *mockVisualStorage) Download(ctx context.Context, bucket, objectKey string) (io.ReadCloser, error) {
	if m.downloadErr != nil {
		return nil, m.downloadErr
	}
	return io.NopCloser(bytes.NewReader(m.downloadData)), nil
}

func (m *mockVisualStorage) Upload(ctx context.Context, bucket, objectKey string, body io.Reader, size int64, contentType string) error {
	m.uploadCalls++
	return m.uploadErr
}

func (m *mockVisualStorage) Delete(ctx context.Context, bucket, objectKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletedKeys = append(m.deletedKeys, objectKey)
	return nil
}

func (m *mockVisualStorage) PresignGetObject(ctx context.Context, bucket, objectKey string, expires time.Duration) (string, error) {
	return "https://s3.example.com/" + objectKey, nil
}

func (m *mockVisualStorage) PresignPutObject(ctx context.Context, bucket, objectKey string, expires time.Duration) (string, error) {
	return "https://s3.example.com/" + objectKey, nil
}

func (m *mockVisualStorage) StatObject(ctx context.Context, bucket, objectKey string) (int64, error) {
	return int64(len(m.downloadData)), nil
}

// mockVisualExtractor implements services.VisualExtractor.
type mockVisualExtractor struct {
	extractFn func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error)
}

func (m *mockVisualExtractor) ExtractKeyframes(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
	if m.extractFn != nil {
		return m.extractFn(ctx, input, filename, opts)
	}
	return nil, nil
}

// mockVisionAnalyzer implements services.VisionAnalyzer.
type mockVisionAnalyzer struct {
	analyzeFn func(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error)
}

func (m *mockVisionAnalyzer) AnalyzeKeyframe(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error) {
	if m.analyzeFn != nil {
		return m.analyzeFn(ctx, imgBytes, mimeType, prompt)
	}
	return &dtos.KeyframeAnalysisResult{
		CueType:       constants.VisualCueTypeSlide,
		Title:         "Sample Slide Title",
		ExtractedText: "Sample extracted text",
		VisualSummary: "Sample visual summary",
		Confidence:    0.90,
	}, nil
}

func (m *mockVisionAnalyzer) AnalyzeKeyframesBatch(ctx context.Context, frames []dtos.KeyframeBatchInput) ([]dtos.KeyframeAnalysisResult, error) {
	var results []dtos.KeyframeAnalysisResult
	for _, f := range frames {
		res, err := m.AnalyzeKeyframe(ctx, f.ImageBytes, f.MimeType, "")
		if err != nil {
			return nil, err
		}
		res.SequenceOrder = f.SequenceOrder
		res.TimestampSeconds = f.TimestampSeconds
		results = append(results, *res)
	}
	return results, nil
}

// mockLocalOCR implements services.LocalOCRExtractor.
type mockLocalOCR struct {
	available  bool
	extractFn  func(ctx context.Context, imgBytes []byte) (string, float64, bool, error)
}

func (m *mockLocalOCR) IsAvailable() bool {
	return m.available
}

func (m *mockLocalOCR) ExtractText(ctx context.Context, imgBytes []byte) (string, float64, bool, error) {
	if m.extractFn != nil {
		return m.extractFn(ctx, imgBytes)
	}
	return "", 0.0, false, nil
}

func setupVisualTestService(t *testing.T) (*services.Service, sqlmock.Sqlmock, *mockVisualStorage) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}

	dialector := postgres.New(postgres.Config{
		Conn:       db,
		DriverName: "postgres",
	})
	gormDB, err := gorm.Open(dialector, &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open gorm db: %v", err)
	}

	repo := repositories.New(gormDB, nil)
	storage := &mockVisualStorage{downloadData: []byte("fake-video-content")}
	cfg := config.Config{S3BucketName: "test-bucket"}

	svc := services.New(cfg, repo, storage)
	return svc, mock, storage
}

func TestProcessVisualExtraction_NonVideo(t *testing.T) {
	svc, _, _ := setupVisualTestService(t)

	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: uuid.New()},
		OriginalFilename: "audio_only.mp3",
	}
	p := queue.RecordingPipelinePayload{
		RecordingID: rec.ID,
		SourcePath:  "recordings/test/audio.mp3",
	}

	err := svc.ProcessVisualExtraction(context.Background(), rec, p, nil)
	if err != nil {
		t.Fatalf("expected nil error for non-video, got: %v", err)
	}
}

func TestProcessVisualExtraction_ExtractorNotConfigured_Degrades(t *testing.T) {
	svc, mock, _ := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "presentation.mp4",
	}
	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  "recordings/test/presentation.mp4",
	}

	// Expect analytics update recording degradation
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.ProcessVisualExtraction(context.Background(), rec, p, nil)
	if err != nil {
		t.Fatalf("expected nil error on degradation, got: %v", err)
	}
	if rec.AnalyticsData["visual_status"] != models.RecordingStatusCompletedAudioOnly {
		t.Errorf("expected visual_status %s, got %v", models.RecordingStatusCompletedAudioOnly, rec.AnalyticsData["visual_status"])
	}
}

func TestProcessVisualExtraction_ClearsStaleWarningOnSuccess(t *testing.T) {
	svc, mock, _ := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "lecture_demo.mp4",
		AnalyticsData: models.JSONMap{
			"visual_warning": "previous failure",
			"visual_status":  "FAILED",
		},
	}
	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  "recordings/test/lecture_demo.mp4",
	}

	extractor := &mockVisualExtractor{
		extractFn: func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
			return []dtos.ExtractedKeyframe{
				{
					TimestampSeconds: 5.0,
					SequenceOrder:    0,
					ImageBytes:       []byte("fake-jpeg-data"),
					MimeType:         "image/jpeg",
				},
			}, nil
		},
	}
	svc.SetVisualExtractor(extractor)

	// Expect DeleteVideoKeyframesByRecordingID
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "video_keyframes" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	// GORM query expectation for batch insert
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "video_keyframes"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "metadata", "created_at", "updated_at"}).
			AddRow(uuid.New(), []byte(`{}`), time.Now(), time.Now()))
	mock.ExpectCommit()

	// Update recording analytics expectation
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.ProcessVisualExtraction(context.Background(), rec, p, nil)
	if err != nil {
		t.Fatalf("expected nil error on success, got: %v", err)
	}

	if _, exists := rec.AnalyticsData["visual_warning"]; exists {
		t.Errorf("expected visual_warning to be deleted from analytics_data, but it still exists: %v", rec.AnalyticsData["visual_warning"])
	}
	if rec.AnalyticsData["visual_status"] != models.RecordingStatusCompleted {
		t.Errorf("expected visual_status COMPLETED, got %v", rec.AnalyticsData["visual_status"])
	}
}


func TestProcessVisualExtraction_Success_WithCascade(t *testing.T) {
	svc, mock, storage := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "lecture_demo.mp4",
	}
	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  "recordings/test/lecture_demo.mp4",
	}

	segments := []models.TranscriptSegment{
		{StartTime: 0.0, EndTime: 10.0, SpeakerLabel: "Speaker 1"},
		{StartTime: 12.5, EndTime: 30.0, SpeakerLabel: "Speaker 2"},
	}

	// Mock Visual Extractor returning 2 frames
	extractor := &mockVisualExtractor{
		extractFn: func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
			return []dtos.ExtractedKeyframe{
				{TimestampSeconds: 5.0, ImageBytes: []byte("frame1-bytes"), MimeType: "image/jpeg", SequenceOrder: 1},
				{TimestampSeconds: 15.0, ImageBytes: []byte("frame2-bytes"), MimeType: "image/jpeg", SequenceOrder: 2},
			}, nil
		},
	}
	svc.SetVisualExtractor(extractor)

	// Mock Local OCR: First frame has good OCR
	localOCR := &mockLocalOCR{
		available: true,
		extractFn: func(ctx context.Context, imgBytes []byte) (string, float64, bool, error) {
			if string(imgBytes) == "frame1-bytes" {
				return "Microservices Architecture\n1. API Gateway\n2. Database", 0.90, true, nil
			}
			return "", 0.20, false, nil // second frame fails OCR -> escalates to Vision LLM
		},
	}
	svc.SetLocalOCR(localOCR)

	// Mock Vision Analyzer: Second frame escalated here
	visionAnalyzer := &mockVisionAnalyzer{
		analyzeFn: func(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error) {
			return &dtos.KeyframeAnalysisResult{
				CueType:       constants.VisualCueTypeScreenShare,
				Title:         "Terminal Screencast",
				ExtractedText: "docker compose up -d",
				VisualSummary: "User is deploying services via CLI",
				Confidence:    0.95,
			}, nil
		},
	}
	svc.SetVisionAnalyzer(visionAnalyzer)

	// DB Expectations:
	// 1. DeleteVideoKeyframesByRecordingID
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "video_keyframes" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	// 2. SaveVideoKeyframes (batch insert 2 rows with RETURNING)
	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "metadata", "created_at", "updated_at"}).
		AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now()).
		AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now())
	mock.ExpectQuery(`INSERT INTO "video_keyframes"`).WillReturnRows(rows)
	mock.ExpectCommit()

	// 3. UpdateRecordingAnalytics
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.ProcessVisualExtraction(context.Background(), rec, p, segments)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if storage.uploadCalls != 2 {
		t.Errorf("expected 2 thumbnail uploads to storage, got %d", storage.uploadCalls)
	}

	if rec.AnalyticsData["visual_status"] != models.RecordingStatusCompleted {
		t.Errorf("expected visual_status COMPLETED, got %v", rec.AnalyticsData["visual_status"])
	}
	if rec.AnalyticsData["keyframes_count"] != 2 {
		t.Errorf("expected keyframes_count 2, got %v", rec.AnalyticsData["keyframes_count"])
	}
}

func TestProcessVisualExtraction_KeyframeExtractionFails_Degrades(t *testing.T) {
	svc, mock, _ := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "corrupt.mp4",
	}
	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  "recordings/test/corrupt.mp4",
	}

	extractor := &mockVisualExtractor{
		extractFn: func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
			return nil, errors.New("ffmpeg exit status 1")
		},
	}
	svc.SetVisualExtractor(extractor)

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.ProcessVisualExtraction(context.Background(), rec, p, nil)
	if err != nil {
		t.Fatalf("expected nil error on degradation, got: %v", err)
	}
	if rec.AnalyticsData["visual_status"] != models.RecordingStatusCompletedAudioOnly {
		t.Errorf("expected visual_status %s, got %v", models.RecordingStatusCompletedAudioOnly, rec.AnalyticsData["visual_status"])
	}
}

func TestProcessVisualExtraction_ActiveSpeakerNametagBinding(t *testing.T) {
	svc, mock, _ := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "zoom_meeting.mp4",
	}
	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  "recordings/test/zoom_meeting.mp4",
	}

	segments := []models.TranscriptSegment{
		{StartTime: 0.0, EndTime: 10.0, SpeakerLabel: "Speaker 1"},
		{StartTime: 12.0, EndTime: 25.0, SpeakerLabel: "Speaker 2"},
	}

	extractor := &mockVisualExtractor{
		extractFn: func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
			return []dtos.ExtractedKeyframe{
				{TimestampSeconds: 5.0, ImageBytes: []byte("active-frame-1"), MimeType: "image/jpeg", SequenceOrder: 1},
				{TimestampSeconds: 15.0, ImageBytes: []byte("active-frame-2"), MimeType: "image/jpeg", SequenceOrder: 2},
			}, nil
		},
	}
	svc.SetVisualExtractor(extractor)

	visionAnalyzer := &mockVisionAnalyzer{
		analyzeFn: func(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error) {
			if string(imgBytes) == "active-frame-1" {
				return &dtos.KeyframeAnalysisResult{
					CueType:         constants.VisualCueTypeActiveSpeaker,
					ActiveSpeaker:   "Bayu Anugerah",
					VisibleSpeakers: []string{"Bayu Anugerah", "Budi Santoso"},
					Confidence:      0.95,
				}, nil
			}
			return &dtos.KeyframeAnalysisResult{
				CueType:         constants.VisualCueTypeActiveSpeaker,
				ActiveSpeaker:   "Budi Santoso",
				VisibleSpeakers: []string{"Bayu Anugerah", "Budi Santoso"},
				Confidence:      0.90,
			}, nil
		},
	}
	svc.SetVisionAnalyzer(visionAnalyzer)

	// DB Expectations:
	// 1. DeleteVideoKeyframesByRecordingID
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "video_keyframes" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	// 2. SaveVideoKeyframes (batch insert 2 rows)
	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "metadata", "created_at", "updated_at"}).
		AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now()).
		AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now())
	mock.ExpectQuery(`INSERT INTO "video_keyframes"`).WillReturnRows(rows)
	mock.ExpectCommit()

	// 3. UpdateTranscriptSpeakerNames transaction
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "transcript_segments"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`UPDATE "transcript_segments"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 4. UpdateRecordingAnalytics
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.ProcessVisualExtraction(context.Background(), rec, p, segments)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	visualSpeakers, ok := rec.AnalyticsData["visual_speakers"].(map[string]string)
	if !ok {
		t.Fatalf("expected visual_speakers map in analytics, got: %v", rec.AnalyticsData["visual_speakers"])
	}
	if visualSpeakers["Speaker 1"] != "Bayu Anugerah" {
		t.Errorf("expected Speaker 1 to be 'Bayu Anugerah', got %q", visualSpeakers["Speaker 1"])
	}
	if visualSpeakers["Speaker 2"] != "Budi Santoso" {
		t.Errorf("expected Speaker 2 to be 'Budi Santoso', got %q", visualSpeakers["Speaker 2"])
	}
}

func TestProcessVisualExtraction_GoogleMeet_EarlyStopOptimization(t *testing.T) {
	svc, mock, storage := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "google-meet-standup.mp4",
		AnalyticsData:    make(models.JSONMap),
	}

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  "recordings/google-meet-standup.mp4",
	}

	segments := []models.TranscriptSegment{
		{StartTime: 0.0, EndTime: 10.0, SpeakerLabel: "Speaker 1"},
		{StartTime: 12.0, EndTime: 20.0, SpeakerLabel: "Speaker 2"},
	}

	// Mock Extractor: 3 frames (2 for Speaker 1, 1 for Speaker 2)
	extractor := &mockVisualExtractor{
		extractFn: func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
			return []dtos.ExtractedKeyframe{
				{SequenceOrder: 1, TimestampSeconds: 2.0, ImageBytes: []byte("frame-1"), MimeType: "image/jpeg"},
				{SequenceOrder: 2, TimestampSeconds: 6.0, ImageBytes: []byte("frame-2"), MimeType: "image/jpeg"},
				{SequenceOrder: 3, TimestampSeconds: 15.0, ImageBytes: []byte("frame-3"), MimeType: "image/jpeg"},
			}, nil
		},
	}
	svc.SetVisualExtractor(extractor)

	vlmCalls := 0
	visionAnalyzer := &mockVisionAnalyzer{
		analyzeFn: func(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error) {
			vlmCalls++
			switch string(imgBytes) {
			case "frame-1":
				return &dtos.KeyframeAnalysisResult{
					CueType:         constants.VisualCueTypeActiveSpeaker,
					MeetingPlatform: constants.MeetingPlatformGoogleMeet,
					ActiveSpeaker:   "Bayu Anugerah",
					VisibleSpeakers: []string{"Bayu Anugerah", "Budi Santoso"},
					Confidence:      0.95,
				}, nil
			case "frame-3":
				return &dtos.KeyframeAnalysisResult{
					CueType:         constants.VisualCueTypeActiveSpeaker,
					MeetingPlatform: constants.MeetingPlatformGoogleMeet,
					ActiveSpeaker:   "Budi Santoso",
					VisibleSpeakers: []string{"Bayu Anugerah", "Budi Santoso"},
					Confidence:      0.90,
				}, nil
			default:
				return &dtos.KeyframeAnalysisResult{
					CueType:    constants.VisualCueTypeActiveSpeaker,
					Confidence: 0.50,
				}, nil
			}
		},
	}
	svc.SetVisionAnalyzer(visionAnalyzer)

	// DB Expectations:
	// 1. Delete stale keyframes
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "video_keyframes" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	// 2. SaveVideoKeyframes (batch insert 3 rows)
	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "metadata", "created_at", "updated_at"}).
		AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now()).
		AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now()).
		AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now())
	mock.ExpectQuery(`INSERT INTO "video_keyframes"`).WillReturnRows(rows)
	mock.ExpectCommit()

	// 3. UpdateTranscriptSpeakerNames transaction
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "transcript_segments"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(`UPDATE "transcript_segments"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 4. UpdateRecordingAnalytics
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.ProcessVisualExtraction(context.Background(), rec, p, segments)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify Early-Stop Optimization:
	// Frame 2 was skipped because Speaker 1 was already identified with confidence 0.95 >= 0.8
	// Thus vlmCalls must be exactly 2 (not 3!)
	if vlmCalls != 2 {
		t.Fatalf("expected exactly 2 VLM calls due to early-stop, got %d", vlmCalls)
	}

	if storage.uploadCalls != 3 {
		t.Errorf("expected 3 thumbnail uploads to storage, got %d", storage.uploadCalls)
	}

	if rec.AnalyticsData["meeting_platform"] != constants.MeetingPlatformGoogleMeet {
		t.Errorf("expected meeting_platform google_meet, got %v", rec.AnalyticsData["meeting_platform"])
	}

	visualSpeakers, ok := rec.AnalyticsData["visual_speakers"].(map[string]string)
	if !ok {
		t.Fatalf("expected visual_speakers map in analytics, got: %v", rec.AnalyticsData["visual_speakers"])
	}
	if visualSpeakers["Speaker 1"] != "Bayu Anugerah" {
		t.Errorf("expected Speaker 1 to be 'Bayu Anugerah', got %q", visualSpeakers["Speaker 1"])
	}
	if visualSpeakers["Speaker 2"] != "Budi Santoso" {
		t.Errorf("expected Speaker 2 to be 'Budi Santoso', got %q", visualSpeakers["Speaker 2"])
	}

	parts, ok := rec.AnalyticsData["meeting_participants"].([]dtos.MeetingParticipant)
	if !ok || len(parts) != 2 {
		t.Fatalf("expected 2 meeting_participants in analytics, got: %v", rec.AnalyticsData["meeting_participants"])
	}
}

func TestProcessVisualExtraction_ScreenShare_StrictVisualFallback(t *testing.T) {
	svc, mock, _ := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "meet-screenshare.mp4",
		AnalyticsData:    make(models.JSONMap),
	}

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  "recordings/meet-screenshare.mp4",
	}

	segments := []models.TranscriptSegment{
		{StartTime: 0.0, EndTime: 10.0, SpeakerLabel: "Speaker 1"},
	}

	// 1 keyframe during screenshare where video tiles are small/blurry and no active speaker is confirmed
	extractor := &mockVisualExtractor{
		extractFn: func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
			return []dtos.ExtractedKeyframe{
				{SequenceOrder: 1, TimestampSeconds: 5.0, ImageBytes: []byte("screenshare-frame"), MimeType: "image/jpeg"},
			}, nil
		},
	}
	svc.SetVisualExtractor(extractor)

	visionAnalyzer := &mockVisionAnalyzer{
		analyzeFn: func(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error) {
			return &dtos.KeyframeAnalysisResult{
				CueType:         constants.VisualCueTypeScreenShare,
				MeetingPlatform: constants.MeetingPlatformGoogleMeet,
				Title:           "Quarterly Roadmap",
				ExtractedText:   "Q1 Milestones",
				VisualSummary:   "Presentation slides showing roadmap",
				ActiveSpeaker:   "", // Strict visual confirmation: empty because tile is too small
				Confidence:      0.80,
			}, nil
		},
	}
	svc.SetVisionAnalyzer(visionAnalyzer)

	// DB Expectations:
	// 1. Delete stale keyframes
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "video_keyframes" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	// 2. SaveVideoKeyframes (1 row)
	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "metadata", "created_at", "updated_at"}).
		AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now())
	mock.ExpectQuery(`INSERT INTO "video_keyframes"`).WillReturnRows(rows)
	mock.ExpectCommit()

	// 3. UpdateRecordingAnalytics
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.ProcessVisualExtraction(context.Background(), rec, p, segments)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify strict visual fallback: Zero guessing! No visual_speakers mapped
	if _, exists := rec.AnalyticsData["visual_speakers"]; exists {
		t.Errorf("expected visual_speakers to NOT exist when active speaker is blurry/empty, got: %v", rec.AnalyticsData["visual_speakers"])
	}

	// Platform was still accurately identified
	if rec.AnalyticsData["meeting_platform"] != constants.MeetingPlatformGoogleMeet {
		t.Errorf("expected meeting_platform google_meet, got %v", rec.AnalyticsData["meeting_platform"])
	}
}

func TestProcessVisualExtraction_GoogleMeet_FirstFrameNil_TriageSucceedsOnSecondFrame(t *testing.T) {
	svc, mock, storage := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "meet-initial-frame-nil.mp4",
		AnalyticsData:    make(models.JSONMap),
	}

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  "recordings/meet-initial-frame-nil.mp4",
	}

	segments := []models.TranscriptSegment{
		{StartTime: 0.0, EndTime: 10.0, SpeakerLabel: "Speaker 1"},
	}

	// 2 keyframes: Frame 1 will fail VLM analysis; Frame 2 will succeed
	extractor := &mockVisualExtractor{
		extractFn: func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
			return []dtos.ExtractedKeyframe{
				{SequenceOrder: 1, TimestampSeconds: 1.0, ImageBytes: []byte("frame-1-corrupt"), MimeType: "image/jpeg"},
				{SequenceOrder: 2, TimestampSeconds: 5.0, ImageBytes: []byte("frame-2-ok"), MimeType: "image/jpeg"},
			}, nil
		},
	}
	svc.SetVisualExtractor(extractor)

	visionAnalyzer := &mockVisionAnalyzer{
		analyzeFn: func(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error) {
			if string(imgBytes) == "frame-1-corrupt" {
				return nil, errors.New("temporary analysis failure")
			}
			return &dtos.KeyframeAnalysisResult{
				CueType:         constants.VisualCueTypeActiveSpeaker,
				MeetingPlatform: constants.MeetingPlatformGoogleMeet,
				Title:           "Team Standup",
				ExtractedText:   "Weekly Sync",
				VisualSummary:   "Participant tiles with active speaker highlighted",
				ActiveSpeaker:   "Bayu Anugerah",
				VisibleSpeakers: []string{"Bayu Anugerah"},
				Confidence:      0.95,
			}, nil
		},
	}
	svc.SetVisionAnalyzer(visionAnalyzer)

	// DB Expectations:
	// 1. Delete stale keyframes
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "video_keyframes" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	// 2. SaveVideoKeyframes (1 row for frame 2)
	mock.ExpectBegin()
	rows := sqlmock.NewRows([]string{"id", "metadata", "created_at", "updated_at"}).
		AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now())
	mock.ExpectQuery(`INSERT INTO "video_keyframes"`).WillReturnRows(rows)
	mock.ExpectCommit()

	// 3. UpdateTranscriptSpeakerNames
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "transcript_segments"`).
		WithArgs("Bayu Anugerah", sqlmock.AnyArg(), recID, "Speaker 1").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// 4. UpdateRecordingAnalytics
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.ProcessVisualExtraction(context.Background(), rec, p, segments)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Frame 1 uploaded to storage, but analysis failed; Frame 2 succeeded
	if storage.uploadCalls != 2 {
		t.Errorf("expected 2 thumbnail uploads, got %d", storage.uploadCalls)
	}

	// Meeting layout triage must have succeeded on frame 2
	if rec.AnalyticsData["meeting_platform"] != constants.MeetingPlatformGoogleMeet {
		t.Errorf("expected meeting_platform google_meet on second frame triage, got %v", rec.AnalyticsData["meeting_platform"])
	}

	visualSpeakers, ok := rec.AnalyticsData["visual_speakers"].(map[string]string)
	if !ok || visualSpeakers["Speaker 1"] != "Bayu Anugerah" {
		t.Errorf("expected Speaker 1 to be bound to Bayu Anugerah, got %v", rec.AnalyticsData["visual_speakers"])
	}
}

func TestProcessVisualStage_DirectUpload_CleansUpRawSourceAndFansOut(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to create sqlmock: %v", err)
	}
	dialector := postgres.New(postgres.Config{Conn: db, DriverName: "postgres"})
	gormDB, err := gorm.Open(dialector, &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open gorm db: %v", err)
	}

	repo := repositories.New(gormDB, nil)
	storage := &mockVisualStorage{downloadData: []byte("fake-video-content")}
	pub := &mockPublisher{}
	cfg := config.Config{S3BucketName: "test-bucket", LLMVisionModel: "gpt-4o-vision"}
	svc := services.New(cfg, repo, storage)
	svc.SetPublisher(pub)

	svc.SetVisualExtractor(&mockVisualExtractor{
		extractFn: func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
			return []dtos.ExtractedKeyframe{
				{TimestampSeconds: 2.0, ImageBytes: []byte("frame-1"), MimeType: "image/jpeg", SequenceOrder: 1},
			}, nil
		},
	})
	svc.SetVisionAnalyzer(&mockVisionAnalyzer{})

	recID := uuid.New()
	rawVideo := "recordings/" + recID.String() + "/source.mp4"
	audioKey := "recordings/" + recID.String() + "/audio.mp3"

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "original_filename", "source_media_url", "audio_url", "selected_template"}).
			AddRow(recID, "demo.mp4", &rawVideo, &audioKey, constants.TemplateKeyTechReview))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "video_keyframes" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "video_keyframes"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "metadata", "created_at", "updated_at"}).
			AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now()))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  rawVideo,
		AudioPath:   audioKey,
	}
	if err := svc.ProcessVisualStage(context.Background(), p); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify raw source video was deleted from S3
	storage.mu.Lock()
	deleted := append([]string(nil), storage.deletedKeys...)
	storage.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != rawVideo {
		t.Errorf("expected raw source video %q deleted, got %v", rawVideo, deleted)
	}

	// Verify fan-out topics
	expectedFanout := map[string]bool{
		constants.TopicRecordingSummarize:  false,
		constants.TopicRecordingIndex:      false,
		constants.TopicRecordingAnalytics:  false,
		constants.TopicRecordingChapterize: false,
	}
	for _, topic := range pub.publishedTopics {
		if _, ok := expectedFanout[topic]; ok {
			expectedFanout[topic] = true
		}
	}
	for topic, seen := range expectedFanout {
		if !seen {
			t.Errorf("expected fan-out topic %s to be published, got %v", topic, pub.publishedTopics)
		}
	}
}

func TestProcessVisualExtraction_PreExtractedKeyframes_And_BoundedParallel(t *testing.T) {
	svc, mock, storage := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "yt_video.m4a",
		SelectedTemplate: constants.TemplateKeyLecture,
	}
	kfKeys := []string{
		"recordings/" + recID.String() + "/keyframes/0001_5.00.jpg",
		"recordings/" + recID.String() + "/keyframes/0002_15.50.jpg",
		"recordings/" + recID.String() + "/keyframes/0003_30.00.jpg",
		"recordings/" + recID.String() + "/keyframes/0004_45.00.jpg",
	}
	p := queue.RecordingPipelinePayload{
		RecordingID:   recID,
		KeyframePaths: kfKeys,
	}

	var visionCalls int
	var activeCalls int
	var maxActiveCalls int
	var visionMu sync.Mutex
	svc.SetVisionAnalyzer(&mockVisionAnalyzer{
		analyzeFn: func(ctx context.Context, imgBytes []byte, mimeType string, prompt string) (*dtos.KeyframeAnalysisResult, error) {
			visionMu.Lock()
			visionCalls++
			activeCalls++
			if activeCalls > maxActiveCalls {
				maxActiveCalls = activeCalls
			}
			visionMu.Unlock()

			time.Sleep(15 * time.Millisecond)

			visionMu.Lock()
			activeCalls--
			visionMu.Unlock()
			return &dtos.KeyframeAnalysisResult{
				CueType:       constants.VisualCueTypeSlide,
				Title:         "Lecture Slide",
				ExtractedText: "Slide content",
				VisualSummary: "Diagram",
				Confidence:    0.92,
			}, nil
		},
	})

	// Expect ListVideoKeyframesByRecordingID (stale cleanup check) -> empty
	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "video_keyframes" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	rows := sqlmock.NewRows([]string{"id", "metadata", "created_at", "updated_at"})
	for range kfKeys {
		rows.AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now())
	}
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "video_keyframes"`).WillReturnRows(rows)
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := svc.ProcessVisualExtraction(context.Background(), rec, p, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Pre-extracted keyframes should NOT be re-uploaded
	if storage.uploadCalls != 0 {
		t.Errorf("expected 0 upload calls for pre-extracted keyframes, got %d", storage.uploadCalls)
	}
	if visionCalls != len(kfKeys) {
		t.Errorf("expected %d vision calls, got %d", len(kfKeys), visionCalls)
	}
	const expectedMaxConcurrency = 5
	if maxActiveCalls < 2 || maxActiveCalls > expectedMaxConcurrency {
		t.Errorf("expected bounded concurrent vision calls in [2, %d], got %d", expectedMaxConcurrency, maxActiveCalls)
	}
	if rec.AnalyticsData["keyframes_count"] != len(kfKeys) {
		t.Errorf("expected keyframes_count %d, got %v", len(kfKeys), rec.AnalyticsData["keyframes_count"])
	}
}

func TestProcessVisualExtraction_DeletesStaleS3KeyframesOnReExtract(t *testing.T) {
	svc, mock, storage := setupVisualTestService(t)

	recID := uuid.New()
	rec := &models.Recording{
		BaseModel:        models.BaseModel{ID: recID},
		OriginalFilename: "slides.mp4",
	}
	p := queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  "recordings/" + recID.String() + "/slides.mp4",
	}

	svc.SetVisualExtractor(&mockVisualExtractor{
		extractFn: func(ctx context.Context, input io.Reader, filename string, opts dtos.KeyframeExtractionOptions) ([]dtos.ExtractedKeyframe, error) {
			return []dtos.ExtractedKeyframe{
				{TimestampSeconds: 1.0, ImageBytes: []byte("new-frame"), MimeType: "image/jpeg", SequenceOrder: 1},
			}, nil
		},
	})
	svc.SetVisionAnalyzer(&mockVisionAnalyzer{})

	staleKey := "recordings/" + recID.String() + "/keyframes/old_0001.jpg"
	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "s3_image_url"}).
			AddRow(uuid.New(), recID, staleKey))

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "video_keyframes" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "video_keyframes"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "metadata", "created_at", "updated_at"}).
			AddRow(uuid.New(), []byte("{}"), time.Now(), time.Now()))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings"`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := svc.ProcessVisualExtraction(context.Background(), rec, p, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	storage.mu.Lock()
	deleted := append([]string(nil), storage.deletedKeys...)
	storage.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != staleKey {
		t.Errorf("expected stale S3 keyframe %q deleted, got %v", staleKey, deleted)
	}
}


