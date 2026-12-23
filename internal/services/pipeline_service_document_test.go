package services_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/adapters/llm"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/queue"
)

type mockDocumentStorage struct {
	mockPipelineStorage
	content []byte
}

func (m *mockDocumentStorage) Download(ctx context.Context, bucketName, objectName string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(string(m.content))), nil
}

func TestProcessDocumentExtraction_TextSuccess(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	svc.SetStorage(&mockDocumentStorage{content: []byte("First section.\n\nSecond section.")})

	recID := uuid.New()
	sourcePath := "documents/" + recID.String() + "/notes.txt"

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "original_filename", "item_type", "source_media_url", "status", "is_guest"}).
			AddRow(recID, "Notes", "notes.txt", constants.RecordingItemTypeDocument, sourcePath, models.RecordingStatusQueued, false))

	// Update status -> EXTRACTING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// DeleteTranscriptSegmentsByRecordingID
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "transcript_segments" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	// SaveTranscriptSegments
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "transcript_segments"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).
			AddRow(uuid.New(), time.Now(), time.Now()).
			AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()

	// Update status -> SUMMARIZING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusSummarizing, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	pub.publishedTopics = nil
	err := svc.ProcessDocumentExtraction(context.Background(), queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  sourcePath,
		ItemType:    constants.RecordingItemTypeDocument,
	})
	if err != nil {
		t.Fatalf("expected ProcessDocumentExtraction success, got: %v", err)
	}

	if len(pub.publishedTopics) != 2 ||
		pub.publishedTopics[0] != constants.TopicRecordingSummarize ||
		pub.publishedTopics[1] != constants.TopicRecordingIndex {
		t.Errorf("expected [recording.summarize, recording.index], got %v", pub.publishedTopics)
	}
}

func TestProcessDocumentExtraction_GuestScannedPDF_FailsWithCode(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	svc.SetStorage(&mockDocumentStorage{content: buildMinimalPDF([]string{""})})

	recID := uuid.New()
	sourcePath := "documents/" + recID.String() + "/scan.pdf"

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "original_filename", "item_type", "source_media_url", "status", "is_guest"}).
			AddRow(recID, "Scan", "scan.pdf", constants.RecordingItemTypeDocument, sourcePath, models.RecordingStatusQueued, true))

	// Update status -> EXTRACTING
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusExtracting, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// FailRecording -> FAILED with ErrCodePDFScannedNotSupported
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(constants.ErrCodePDFScannedNotSupported, sqlmock.AnyArg(), models.RecordingStatusFailed, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	pub.publishedTopics = nil
	err := svc.ProcessDocumentExtraction(context.Background(), queue.RecordingPipelinePayload{
		RecordingID: recID,
		SourcePath:  sourcePath,
		ItemType:    constants.RecordingItemTypeDocument,
		IsGuest:     true,
	})
	if !errors.Is(err, constants.ErrPDFScannedNotSupported) {
		t.Fatalf("expected ErrPDFScannedNotSupported, got: %v", err)
	}

	if len(pub.publishedTopics) != 1 || pub.publishedTopics[0] != constants.TopicRecordingFailed {
		t.Errorf("expected TopicRecordingFailed published, got %v", pub.publishedTopics)
	}
}

func TestProcessSummarization_RecordingWithAttachedDocuments(t *testing.T) {
	svc, mock, _, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	docID := uuid.New()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "item_type", "selected_template", "output_language", "status"}).
			AddRow(recID, constants.RecordingItemTypeRecording, constants.TemplateKeyGeneral, "en", models.RecordingStatusTranscribing))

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
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "start_time", "end_time", "text"}).
			AddRow(uuid.New(), recID, "Alice", 0.0, 5.0, "Let us review the Q3 budget."))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	// ListAttachedDocumentTexts query
	mock.ExpectQuery(`SELECT ra\.document_id, doc\.title, ts\.text FROM recording_attachments AS ra.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"document_id", "title", "text"}).
			AddRow(docID, "Q3 Budget Sheet", "Total Q3 budget is 500k USD."))

	svc.SetLLM(&llm.MockLLM{
		GenerateStructuredFunc: func(ctx context.Context, systemPrompt, userContent string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
			if !strings.Contains(userContent, "Supplementary Reference Documents:") {
				return nil, errors.New("missing supplementary reference documents header")
			}
			if !strings.Contains(userContent, "[Document: Q3 Budget Sheet]") {
				return nil, errors.New("missing attached document title")
			}
			if !strings.Contains(userContent, "Total Q3 budget is 500k USD.") {
				return nil, errors.New("missing attached document text")
			}
			return &dtos.StructuredResponse{RawJSON: `{"executive_summary":"Reviewed Q3 budget"}`}, nil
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

	if err := svc.ProcessSummarization(context.Background(), queue.RecordingPipelinePayload{RecordingID: recID}); err != nil {
		t.Fatalf("expected summarization with attached docs to succeed, got: %v", err)
	}
}

func TestResumeRecordingPipeline_DocumentRoutesToDocumentExtract(t *testing.T) {
	svc, mock, pub, cleanup := setupTestPipelineService(t)
	defer cleanup()

	recID := uuid.New()
	sourcePath := "documents/" + recID.String() + "/spec.pdf"
	mimeType := "application/pdf"
	rec := &models.Recording{
		Title:            "Spec",
		OriginalFilename: "spec.pdf",
		ItemType:         constants.RecordingItemTypeDocument,
		MimeType:         &mimeType,
		SourceMediaURL:   &sourcePath,
		Status:           models.RecordingStatusFailed,
		SelectedTemplate: constants.TemplateKeyGeneral,
		OutputLanguage:   "en",
		IsGuest:          false,
	}
	rec.ID = recID

	// No segments, no summary, no chunks
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectQuery(`SELECT .* FROM "transcript_chunks" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET .* WHERE id = .*`).
		WithArgs(models.RecordingStatusQueued, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	pub.publishedTopics = nil
	payload, err := svc.ResumeRecordingPipeline(context.Background(), rec)
	if err != nil {
		t.Fatalf("expected resume document pipeline success, got: %v", err)
	}
	if payload.Stage != models.RecordingStatusExtracting || payload.ItemType != constants.RecordingItemTypeDocument {
		t.Errorf("unexpected resumed payload: %+v", payload)
	}
	if len(pub.publishedTopics) != 1 || pub.publishedTopics[0] != constants.TopicDocumentExtract {
		t.Errorf("expected TopicDocumentExtract published, got %v", pub.publishedTopics)
	}
}
