package services_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/adapters/llm"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/services"
)

func TestService_UpdateTranscriptSpeakers_NotFound(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	_, err := svc.UpdateTranscriptSpeakers(ctx, recID, "token", dtos.UpdateSpeakersRequest{
		Speakers: map[string]string{"SPEAKER_00": "Bayu"},
	})
	if !errors.Is(err, constants.ErrRecordingNotFound) {
		t.Fatalf("expected ErrRecordingNotFound, got %v", err)
	}
}

func TestService_UpdateTranscriptSpeakers_Forbidden_Unauthorized(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ownerID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "ownership_token"}).
			AddRow(recID, &ownerID, "secret-token"))

	_, err := svc.UpdateTranscriptSpeakers(ctx, recID, "wrong-token", dtos.UpdateSpeakersRequest{
		Speakers: map[string]string{"SPEAKER_00": "Bayu"},
	})
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestService_UpdateTranscriptSpeakers_Forbidden_WrongUser(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ownerID := uuid.New()
	otherUserID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: otherUserID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "ownership_token"}).
			AddRow(recID, &ownerID, "secret-token"))

	_, err := svc.UpdateTranscriptSpeakers(ctx, recID, "", dtos.UpdateSpeakersRequest{
		Speakers: map[string]string{"SPEAKER_00": "Bayu"},
	})
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestService_UpdateTranscriptSpeakers_Success_Guest(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-ownership-token"
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token"}).
			AddRow(recID, guestToken))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "transcript_segments" SET "speaker_name"=\$1,"updated_at"=\$2 WHERE recording_id = \$3 AND speaker_label = \$4`).
		WithArgs("Bayu", sqlmock.AnyArg(), recID, "SPEAKER_00").
		WillReturnResult(sqlmock.NewResult(0, 4))
	mock.ExpectCommit()

	resp, err := svc.UpdateTranscriptSpeakers(ctx, recID, guestToken, dtos.UpdateSpeakersRequest{
		Speakers: map[string]string{"SPEAKER_00": "Bayu"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.UpdatedCount != 4 {
		t.Errorf("expected UpdatedCount 4, got %d", resp.UpdatedCount)
	}
	if resp.Speakers["SPEAKER_00"] != "Bayu" {
		t.Errorf("expected speaker name 'Bayu', got %s", resp.Speakers["SPEAKER_00"])
	}
}

func TestService_UpdateTranscriptSpeakers_Success_AuthenticatedOwner(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).
			AddRow(recID, &userID))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "transcript_segments" SET "speaker_name"=\$1,"updated_at"=\$2 WHERE recording_id = \$3 AND speaker_label = \$4`).
		WithArgs("Alice", sqlmock.AnyArg(), recID, "SPEAKER_01").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	resp, err := svc.UpdateTranscriptSpeakers(ctx, recID, "", dtos.UpdateSpeakersRequest{
		Speakers: map[string]string{"SPEAKER_01": "Alice"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.UpdatedCount != 2 {
		t.Errorf("expected UpdatedCount 2, got %d", resp.UpdatedCount)
	}
	if resp.Speakers["SPEAKER_01"] != "Alice" {
		t.Errorf("expected speaker name 'Alice', got %s", resp.Speakers["SPEAKER_01"])
	}
}

func TestService_UpdateTranscriptSegment_Success(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	segID := uuid.New()
	guestToken := "guest-token-123"
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token"}).
			AddRow(recID, guestToken))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE id = \$1 AND recording_id = \$2.*LIMIT \$3`).
		WithArgs(segID, recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_label", "speaker_name", "start_time", "end_time", "text", "sequence_order"}).
			AddRow(segID, recID, "Speaker 0", "Speaker 0", 12.0, 15.0, "Bekerja di botol kanan", 1))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "transcript_segments" SET "text"=\$1,"updated_at"=\$2 WHERE id = \$3 AND recording_id = \$4`).
		WithArgs("Bekerja di bawah tekanan", sqlmock.AnyArg(), segID, recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	resp, err := svc.UpdateTranscriptSegment(ctx, recID, segID, guestToken, dtos.UpdateTranscriptSegmentRequest{
		Text: "Bekerja di bawah tekanan",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Text != "Bekerja di bawah tekanan" {
		t.Errorf("expected updated text 'Bekerja di bawah tekanan', got %s", resp.Text)
	}
}

func TestService_UpdateTranscriptSegment_WithSpeakerOverride(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	segID := uuid.New()
	guestToken := "guest-token-123"
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token"}).
			AddRow(recID, guestToken))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE id = \$1 AND recording_id = \$2.*LIMIT \$3`).
		WithArgs(segID, recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_label", "speaker_name", "start_time", "end_time", "text", "sequence_order"}).
			AddRow(segID, recID, "Speaker 0", "Speaker 0", 12.0, 15.0, "Old text", 1))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "transcript_segments" SET "text"=\$1,"updated_at"=\$2 WHERE id = \$3 AND recording_id = \$4`).
		WithArgs("New text", sqlmock.AnyArg(), segID, recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "transcript_segments" SET "speaker_label"=\$1,"speaker_name"=\$2,"updated_at"=\$3 WHERE id = \$4 AND recording_id = \$5`).
		WithArgs("Speaker 1", "Pewawancara", sqlmock.AnyArg(), segID, recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	newLabel := "Speaker 1"
	newName := "Pewawancara"
	resp, err := svc.UpdateTranscriptSegment(ctx, recID, segID, guestToken, dtos.UpdateTranscriptSegmentRequest{
		Text:         "New text",
		SpeakerLabel: &newLabel,
		SpeakerName:  &newName,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Text != "New text" || resp.SpeakerLabel != "Speaker 1" || resp.SpeakerName != "Pewawancara" {
		t.Errorf("unexpected updated segment: %+v", resp)
	}
}

func TestService_UpdateTranscriptSegment_NotFound(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	segID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	_, err := svc.UpdateTranscriptSegment(ctx, recID, segID, "", dtos.UpdateTranscriptSegmentRequest{
		Text: "Valid text",
	})
	if !errors.Is(err, constants.ErrRecordingNotFound) {
		t.Fatalf("expected ErrRecordingNotFound, got %v", err)
	}
}

func TestService_RegenerateSummary_NotFound(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	_, err := svc.RegenerateSummary(ctx, recID, "some-token", dtos.RegenerateSummaryRequest{})
	if !errors.Is(err, constants.ErrRecordingNotFound) {
		t.Fatalf("expected ErrRecordingNotFound, got %v", err)
	}
}

func TestService_RegenerateSummary_Forbidden_Unauthorized(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token"}).
			AddRow(recID, "valid-token"))

	_, err := svc.RegenerateSummary(ctx, recID, "wrong-token", dtos.RegenerateSummaryRequest{})
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestService_RegenerateSummary_Forbidden_WrongUser(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ownerID := uuid.New()
	otherUserID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: otherUserID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "ownership_token"}).
			AddRow(recID, &ownerID, "valid-token"))

	_, err := svc.RegenerateSummary(ctx, recID, "", dtos.RegenerateSummaryRequest{})
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestService_RegenerateSummary_ConflictProcessing(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status"}).
			AddRow(recID, guestToken, models.RecordingStatusExtracting))

	_, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{})
	if !errors.Is(err, constants.ErrConflictProcessing) {
		t.Fatalf("expected ErrConflictProcessing, got %v", err)
	}
}

func TestService_RegenerateSummary_VersionLimitReached(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status"}).
			AddRow(recID, guestToken, models.RecordingStatusCompleted))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(5))

	_, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{})
	if !errors.Is(err, constants.ErrSummaryVersionLimit) {
		t.Fatalf("expected ErrSummaryVersionLimit, got %v", err)
	}
}

func TestService_RegenerateSummary_EmptyTranscript(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status"}).
			AddRow(recID, guestToken, models.RecordingStatusCompleted))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	_, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{})
	if err == nil {
		t.Fatal("expected error on empty transcript, got nil")
	}
	if !strings.Contains(err.Error(), "cannot regenerate summary without transcript") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestService_RegenerateSummary_LLMFailure(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	ctx := context.Background()

	mockLLM := llm.NewMock()
	mockLLM.GenerateStructuredFunc = func(ctx context.Context, systemPrompt, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
		return nil, errors.New("llm provider timeout")
	}
	svc.SetLLM(mockLLM)

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status", "detected_language", "output_language", "selected_template"}).
			AddRow(recID, guestToken, models.RecordingStatusCompleted, "en", "en", "GENERAL"))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"}).
			AddRow(uuid.New(), recID, "Speaker 1", "Hello world", 0.0, 5.0))

	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1 AND is_active = TRUE.*LIMIT \$2`).
		WithArgs("GENERAL", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "prompt", "output_schema"}).
			AddRow(uuid.New(), "GENERAL", "Default summary prompt", "{}"))

	_, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{})
	if err == nil {
		t.Fatal("expected error on LLM failure, got nil")
	}
	if !strings.Contains(err.Error(), "llm generation failed") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestService_RegenerateSummary_MalformedLLMJSON(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	ctx := context.Background()

	mockLLM := llm.NewMock()
	mockLLM.GenerateStructuredFunc = func(ctx context.Context, systemPrompt, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
		return &dtos.StructuredResponse{
			RawJSON: `{malformed json`,
		}, nil
	}
	svc.SetLLM(mockLLM)

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status", "detected_language", "output_language", "selected_template"}).
			AddRow(recID, guestToken, models.RecordingStatusCompleted, "en", "en", "GENERAL"))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"}).
			AddRow(uuid.New(), recID, "Speaker 1", "Hello world", 0.0, 5.0))

	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1 AND is_active = TRUE.*LIMIT \$2`).
		WithArgs("GENERAL", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "prompt", "output_schema"}).
			AddRow(uuid.New(), "GENERAL", "Default summary prompt", "{}"))

	_, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{})
	if err == nil {
		t.Fatal("expected error on malformed LLM JSON, got nil")
	}
	if !strings.Contains(err.Error(), "invalid structured response JSON") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestService_RegenerateSummary_NilStructuredResponse(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	ctx := context.Background()

	mockLLM := llm.NewMock()
	mockLLM.GenerateStructuredFunc = func(ctx context.Context, systemPrompt, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
		return nil, nil // Nil response and nil error
	}
	svc.SetLLM(mockLLM)

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status", "detected_language", "output_language", "selected_template"}).
			AddRow(recID, guestToken, models.RecordingStatusCompleted, "en", "en", "GENERAL"))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"}).
			AddRow(uuid.New(), recID, "Speaker 1", "Hello world", 0.0, 5.0))

	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1 AND is_active = TRUE.*LIMIT \$2`).
		WithArgs("GENERAL", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "prompt", "output_schema"}).
			AddRow(uuid.New(), "GENERAL", "Default summary prompt", "{}"))

	_, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{})
	if err == nil {
		t.Fatal("expected error when LLM returns nil response, got nil")
	}
	if !strings.Contains(err.Error(), "llm generation failed") {
		t.Errorf("expected 'llm generation failed' error message, got: %v", err)
	}
}

func TestService_RegenerateSummary_Success_Guest(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	ctx := context.Background()

	customAngle := "Focus on technical decisions and blockers"
	mockLLM := llm.NewMock()
	mockLLM.GenerateStructuredFunc = func(ctx context.Context, systemPrompt, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
		if !strings.Contains(userPrompt, "Focus Angle: Focus on technical decisions and blockers") {
			t.Errorf("expected user prompt to contain custom angle, got: %s", userPrompt)
		}
		return &dtos.StructuredResponse{
			RawJSON: `{"title": "Technical Debrief", "markdown_content": "# Technical Debrief\nKey decisions made.", "action_items": []}`,
		}, nil
	}
	svc.SetLLM(mockLLM)

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status", "detected_language", "output_language", "selected_template"}).
			AddRow(recID, guestToken, models.RecordingStatusCompleted, "en", "en", "MOM"))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"}).
			AddRow(uuid.New(), recID, "Bayu", "We need to optimize queries.", 0.0, 10.0))

	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1 AND is_active = TRUE.*LIMIT \$2`).
		WithArgs("MOM", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "prompt", "output_schema"}).
			AddRow(uuid.New(), "MOM", "MOM prompt", "{}"))

	// SaveNewSummaryVersion expectations
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`SELECT COALESCE\(MAX\(version\), 0\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(2))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 2))
	mock.ExpectQuery(`INSERT INTO "summaries"`).
		WithArgs(recID, "MOM", &customAngle, 3, true, sqlmock.AnyArg(), "# Technical Debrief\nKey decisions made.", sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()

	resp, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{
		TemplateCategory: "MOM",
		CustomAngle:      &customAngle,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Version != 3 {
		t.Errorf("expected version 3, got %d", resp.Version)
	}
	if resp.TemplateCategory != "MOM" {
		t.Errorf("expected template MOM, got %s", resp.TemplateCategory)
	}
	if resp.CustomAngle == nil || *resp.CustomAngle != customAngle {
		t.Errorf("expected CustomAngle %s, got %v", customAngle, resp.CustomAngle)
	}
	if resp.MarkdownContent != "# Technical Debrief\nKey decisions made." {
		t.Errorf("unexpected MarkdownContent: %s", resp.MarkdownContent)
	}
	if !resp.IsActive {
		t.Errorf("expected is_active true, got %v", resp.IsActive)
	}
}

func TestService_RegenerateSummary_Success_AuthenticatedOwner(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	mockLLM := llm.NewMock()
	mockLLM.GenerateStructuredFunc = func(ctx context.Context, systemPrompt, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
		return &dtos.StructuredResponse{
			RawJSON: `{"executive_summary": "High level recap", "action_items": []}`,
		}, nil
	}
	svc.SetLLM(mockLLM)

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "status", "detected_language", "output_language", "selected_template"}).
			AddRow(recID, &userID, models.RecordingStatusCompleted, "id", "id", ""))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"}).
			AddRow(uuid.New(), recID, "Alice", "Pembahasan sistem baru.", 0.0, 15.0))

	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1 AND is_active = TRUE.*LIMIT \$2`).
		WithArgs("GENERAL", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "prompt", "output_schema"}).
			AddRow(uuid.New(), "GENERAL", "General system prompt", "{}"))

	// SaveNewSummaryVersion expectations
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`SELECT COALESCE\(MAX\(version\), 0\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(1))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(`INSERT INTO "summaries"`).
		WithArgs(recID, "GENERAL", nil, 2, true, sqlmock.AnyArg(), "High level recap", sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()

	resp, err := svc.RegenerateSummary(ctx, recID, "", dtos.RegenerateSummaryRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Version != 2 {
		t.Errorf("expected version 2, got %d", resp.Version)
	}
	if resp.TemplateCategory != "GENERAL" {
		t.Errorf("expected template GENERAL, got %s", resp.TemplateCategory)
	}
	if resp.MarkdownContent != "High level recap" {
		t.Errorf("unexpected MarkdownContent: %s", resp.MarkdownContent)
	}
	if !resp.IsActive {
		t.Errorf("expected is_active true, got %v", resp.IsActive)
	}
}

func TestService_ListSummaryVersions_NotFound(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	_, err := svc.ListSummaryVersions(ctx, recID, "some-token")
	if !errors.Is(err, constants.ErrRecordingNotFound) {
		t.Fatalf("expected ErrRecordingNotFound, got %v", err)
	}
}

func TestService_ListSummaryVersions_Forbidden_Unauthorized(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, "valid-token-123", nil))

	_, err := svc.ListSummaryVersions(ctx, recID, "wrong-token")
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestService_ListSummaryVersions_Forbidden_WrongUser(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ownerID := uuid.New()
	differentUserID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: differentUserID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, "valid-token", &ownerID))

	_, err := svc.ListSummaryVersions(ctx, recID, "")
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestService_ListSummaryVersions_Success_Guest(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "valid-guest-secret-token"
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, guestToken, nil))

	sum1ID := uuid.New()
	sum2ID := uuid.New()
	now := time.Now()
	angle := "Focus on action items"

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 ORDER BY version ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "custom_angle", "structured_data", "markdown_content", "is_active", "created_at"}).
			AddRow(sum1ID, recID, 1, "GENERAL", nil, models.JSONMap{"summary": "v1"}, "# Summary v1", false, now.Add(-10*time.Minute)).
			AddRow(sum2ID, recID, 2, "EXECUTIVE", &angle, models.JSONMap{"summary": "v2"}, "# Summary v2", true, now))

	resps, err := svc.ListSummaryVersions(ctx, recID, guestToken)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(resps) != 2 {
		t.Fatalf("expected 2 versions, got %d", len(resps))
	}

	// Verify ordering and field values
	if resps[0].Version != 1 || resps[0].IsActive || resps[0].TemplateCategory != "GENERAL" || resps[0].CustomAngle != nil {
		t.Errorf("version 1 response mismatch: %+v", resps[0])
	}
	if resps[1].Version != 2 || !resps[1].IsActive || resps[1].TemplateCategory != "EXECUTIVE" || resps[1].CustomAngle == nil || *resps[1].CustomAngle != angle {
		t.Errorf("version 2 response mismatch: %+v", resps[1])
	}
}

func TestService_ListSummaryVersions_Success_AuthenticatedOwner(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, "token", &userID))

	sumID := uuid.New()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 ORDER BY version ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "structured_data", "markdown_content", "is_active", "created_at"}).
			AddRow(sumID, recID, 1, "GENERAL", models.JSONMap{"summary": "v1"}, "# Summary v1", true, time.Now()))

	resps, err := svc.ListSummaryVersions(ctx, recID, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(resps) != 1 {
		t.Fatalf("expected 1 version, got %d", len(resps))
	}
	if resps[0].ID != sumID.String() || resps[0].Version != 1 || !resps[0].IsActive {
		t.Errorf("unexpected version response: %+v", resps[0])
	}
}

func TestService_ListSummaryVersions_EmptyList(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, "token", &userID))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 ORDER BY version ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "structured_data", "markdown_content", "is_active", "created_at"}))

	resps, err := svc.ListSummaryVersions(ctx, recID, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if resps == nil {
		t.Fatal("expected non-nil empty slice, got nil")
	}
	if len(resps) != 0 {
		t.Fatalf("expected 0 versions, got %d", len(resps))
	}
}

func TestService_ActivateSummaryVersion_NotFound_Recording(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	_, err := svc.ActivateSummaryVersion(ctx, recID, uuid.New().String(), "token")
	if !errors.Is(err, constants.ErrRecordingNotFound) {
		t.Fatalf("expected ErrRecordingNotFound, got %v", err)
	}
}

func TestService_ActivateSummaryVersion_Forbidden_Unauthorized(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, "valid-token", nil))

	_, err := svc.ActivateSummaryVersion(ctx, recID, uuid.New().String(), "wrong-token")
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestService_ActivateSummaryVersion_Forbidden_WrongUser(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ownerID := uuid.New()
	otherUserID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: otherUserID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, "token", &ownerID))

	_, err := svc.ActivateSummaryVersion(ctx, recID, uuid.New().String(), "")
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestService_ActivateSummaryVersion_NotFound_Summary(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	missingSumID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, guestToken, nil))

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND id = \$2.*LIMIT \$3`).
		WithArgs(recID, missingSumID, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectRollback()

	_, err := svc.ActivateSummaryVersion(ctx, recID, missingSumID.String(), guestToken)
	if !errors.Is(err, constants.ErrSummaryNotFound) {
		t.Fatalf("expected ErrSummaryNotFound, got %v", err)
	}
}

func TestService_ActivateSummaryVersion_Success_GuestWithUUID(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	targetSumID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, guestToken, nil))

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND id = \$2.*LIMIT \$3`).
		WithArgs(recID, targetSumID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "structured_data", "markdown_content", "is_active", "created_at"}).
			AddRow(targetSumID, recID, 2, "GENERAL", models.JSONMap{"summary": "test"}, "# Test", false, time.Now()))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 2))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE id = \$3`).
		WithArgs(true, sqlmock.AnyArg(), targetSumID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	resp, err := svc.ActivateSummaryVersion(ctx, recID, targetSumID.String(), guestToken)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if resp.ID != targetSumID.String() {
		t.Errorf("expected summary ID %s, got %s", targetSumID.String(), resp.ID)
	}
	if !resp.IsActive {
		t.Errorf("expected is_active true, got %v", resp.IsActive)
	}
	if resp.Version != 2 {
		t.Errorf("expected version 2, got %d", resp.Version)
	}
}

func TestService_ActivateSummaryVersion_Success_AuthenticatedOwnerWithVersionInt(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	targetSumID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, "token", &userID))

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND version = \$2.*LIMIT \$3`).
		WithArgs(recID, 3, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "structured_data", "markdown_content", "is_active", "created_at"}).
			AddRow(targetSumID, recID, 3, "EXECUTIVE", models.JSONMap{"summary": "v3"}, "# V3", false, time.Now()))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 3))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE id = \$3`).
		WithArgs(true, sqlmock.AnyArg(), targetSumID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	resp, err := svc.ActivateSummaryVersion(ctx, recID, "3", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if resp.ID != targetSumID.String() || resp.Version != 3 || !resp.IsActive {
		t.Errorf("unexpected activated response: %+v", resp)
	}
}

func TestService_UpdateSummary_NotFound_Recording(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	_, err := svc.UpdateSummary(context.Background(), recID, "1", "token", dtos.UpdateSummaryRequest{
		StructuredData: map[string]interface{}{"summary": "edited"},
	})
	if !errors.Is(err, constants.ErrRecordingNotFound) {
		t.Fatalf("expected ErrRecordingNotFound, got %v", err)
	}
}

func TestService_UpdateSummary_Forbidden(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id"}).
			AddRow(recID, "real-token", nil))

	_, err := svc.UpdateSummary(context.Background(), recID, "1", "wrong-token", dtos.UpdateSummaryRequest{
		StructuredData: map[string]interface{}{"summary": "edited"},
	})
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestService_UpdateSummary_ConflictProcessing(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id", "status"}).
			AddRow(recID, guestToken, nil, models.RecordingStatusSummarizing))

	_, err := svc.UpdateSummary(context.Background(), recID, "1", guestToken, dtos.UpdateSummaryRequest{
		StructuredData: map[string]interface{}{"summary": "edited"},
	})
	if !errors.Is(err, constants.ErrConflictProcessing) {
		t.Fatalf("expected ErrConflictProcessing, got %v", err)
	}
}

func TestService_UpdateSummary_Success_AutoRenderMarkdown(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	targetSumID := uuid.New()
	guestToken := "guest-token"
	blankMD := "   "

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id", "status"}).
			AddRow(recID, guestToken, nil, models.RecordingStatusCompleted))

	structuredData := map[string]interface{}{
		"summary": "Edited executive summary",
	}
	expectedMD := services.AssembleStructuredMarkdown(structuredData, "")

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND id = \$2.*LIMIT \$3`).
		WithArgs(recID, targetSumID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "structured_data", "markdown_content", "is_active", "created_at"}).
			AddRow(targetSumID, recID, 1, "GENERAL", models.JSONMap{"summary": "old"}, "# Old", true, time.Now()))
	mock.ExpectExec(`UPDATE "summaries" SET "markdown_content"=\$1,"structured_data"=\$2,"updated_at"=\$3 WHERE id = \$4`).
		WithArgs(expectedMD, sqlmock.AnyArg(), sqlmock.AnyArg(), targetSumID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	resp, err := svc.UpdateSummary(context.Background(), recID, targetSumID.String(), guestToken, dtos.UpdateSummaryRequest{
		StructuredData:  structuredData,
		MarkdownContent: &blankMD,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.MarkdownContent != expectedMD {
		t.Errorf("expected auto-rendered markdown %q, got %q", expectedMD, resp.MarkdownContent)
	}
	if resp.StructuredData["summary"] != "Edited executive summary" {
		t.Errorf("expected updated structured_data, got %+v", resp.StructuredData)
	}
}

func TestService_UpdateSummary_Success_ExplicitMarkdownAndVersionInt(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	targetSumID := uuid.New()
	userID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})
	explicitMD := "## Custom Markdown\n\nEdited details."

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id", "status"}).
			AddRow(recID, "token", &userID, models.RecordingStatusCompleted))

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND version = \$2.*LIMIT \$3`).
		WithArgs(recID, 2, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "structured_data", "markdown_content", "is_active", "created_at"}).
			AddRow(targetSumID, recID, 2, "MOM", models.JSONMap{"summary": "old"}, "# Old", false, time.Now()))
	mock.ExpectExec(`UPDATE "summaries" SET "markdown_content"=\$1,"structured_data"=\$2,"updated_at"=\$3 WHERE id = \$4`).
		WithArgs(explicitMD, sqlmock.AnyArg(), sqlmock.AnyArg(), targetSumID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	resp, err := svc.UpdateSummary(ctx, recID, "2", "", dtos.UpdateSummaryRequest{
		StructuredData:  map[string]interface{}{"summary": "Updated"},
		MarkdownContent: &explicitMD,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.MarkdownContent != explicitMD || resp.Version != 2 {
		t.Errorf("unexpected response: %+v", resp)
	}
}

func TestService_RegenerateSummary_LongTranscriptMapReduce(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	ctx := context.Background()

	var chatCalls int32
	var currentConcurrent int32
	var maxConcurrent int32
	var structuredPromptLen int
	mockLLM := llm.NewMock()
	mockLLM.GenerateChatResponseFunc = func(ctx context.Context, systemPrompt string, messages []dtos.ChatMessageInput, opts dtos.ChatOptions) (*dtos.ChatResponse, error) {
		atomic.AddInt32(&chatCalls, 1)
		cur := atomic.AddInt32(&currentConcurrent, 1)
		for {
			oldMax := atomic.LoadInt32(&maxConcurrent)
			if cur <= oldMax || atomic.CompareAndSwapInt32(&maxConcurrent, oldMax, cur) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		atomic.AddInt32(&currentConcurrent, -1)
		return &dtos.ChatResponse{
			Content: "[00:00 - 05:00] Speaker 1: Condensed digest of segment topics, decisions, and action items.",
		}, nil
	}
	mockLLM.GenerateStructuredFunc = func(ctx context.Context, systemPrompt, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
		structuredPromptLen = len(userPrompt)
		return &dtos.StructuredResponse{
			RawJSON: `{"executive_summary": "Long meeting map-reduce summary", "action_items": []}`,
		}, nil
	}
	svc.SetLLM(mockLLM)

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status", "detected_language", "output_language", "selected_template"}).
			AddRow(recID, guestToken, models.RecordingStatusCompleted, "id", "id", "MOM"))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	// Generate 250 segments totaling > 35,000 characters
	segRows := sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"})
	for i := 0; i < 250; i++ {
		segRows.AddRow(
			uuid.New(),
			recID,
			fmt.Sprintf("Speaker %d", (i%4)+1),
			"Pembahasan mendalam terkait arsitektur sistem Pegadaian Prime, otorisasi pencairan, test case QA, serta integrasi microservices dan milestone minggu depan.",
			float64(i*30),
			float64((i+1)*30),
		)
	}
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
		WithArgs(recID).
		WillReturnRows(segRows)

	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1 AND is_active = TRUE.*LIMIT \$2`).
		WithArgs("MOM", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "prompt", "output_schema"}).
			AddRow(uuid.New(), "MOM", "MOM prompt", "{}"))

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`SELECT COALESCE\(MAX\(version\), 0\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(1))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(`INSERT INTO "summaries"`).
		WithArgs(recID, "MOM", nil, 2, true, sqlmock.AnyArg(), "Long meeting map-reduce summary", sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()

	resp, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{})
	if err != nil {
		t.Fatalf("unexpected error on long transcript map-reduce summary: %v", err)
	}
	if chatCalls < 2 {
		t.Errorf("expected map-reduce chunk condensation calls >= 2, got %d", chatCalls)
	}
	if maxConcurrent < 2 {
		t.Errorf("expected concurrent condensation calls >= 2, got %d", maxConcurrent)
	}
	if structuredPromptLen > 20000 {
		t.Errorf("expected condensed structured userPrompt <= 20000 chars, got %d", structuredPromptLen)
	}
	if resp.MarkdownContent != "Long meeting map-reduce summary" {
		t.Errorf("unexpected markdown content: %s", resp.MarkdownContent)
	}
}

func TestService_RegenerateSummary_AutoShrinkOnTooLongError(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-token"
	ctx := context.Background()

	var attempt int
	var firstLen, secondLen int
	mockLLM := llm.NewMock()
	mockLLM.GenerateStructuredFunc = func(ctx context.Context, systemPrompt, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
		attempt++
		if attempt == 1 {
			firstLen = len(userPrompt)
			return nil, errors.New("llm api returned status 502: The message you submitted was too long, please edit it and resubmit.")
		}
		secondLen = len(userPrompt)
		return &dtos.StructuredResponse{
			RawJSON: `{"executive_summary": "Recovered after shrinking prompt", "action_items": []}`,
		}, nil
	}
	svc.SetLLM(mockLLM)

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status", "detected_language", "output_language", "selected_template"}).
			AddRow(recID, guestToken, models.RecordingStatusCompleted, "id", "id", "GENERAL"))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	segRows := sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"})
	for i := 0; i < 60; i++ {
		segRows.AddRow(
			uuid.New(),
			recID,
			"Speaker 1",
			"Diskusi teknis mengenai layanan autentikasi, optimasi database query, dan deployment container multi-arch.",
			float64(i*10),
			float64((i+1)*10),
		)
	}
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
		WithArgs(recID).
		WillReturnRows(segRows)

	mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1 AND is_active = TRUE.*LIMIT \$2`).
		WithArgs("GENERAL", 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "prompt", "output_schema"}).
			AddRow(uuid.New(), "GENERAL", "General prompt", "{}"))

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`SELECT COALESCE\(MAX\(version\), 0\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(1))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(`INSERT INTO "summaries"`).
		WithArgs(recID, "GENERAL", nil, 2, true, sqlmock.AnyArg(), "Recovered after shrinking prompt", sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
	mock.ExpectCommit()

	resp, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if attempt != 2 {
		t.Errorf("expected 2 attempts, got %d", attempt)
	}
	if secondLen >= firstLen {
		t.Errorf("expected second attempt prompt (%d) to be shrunk smaller than first attempt (%d)", secondLen, firstLen)
	}
	if resp.MarkdownContent != "Recovered after shrinking prompt" {
		t.Errorf("unexpected markdown content: %s", resp.MarkdownContent)
	}
}

func TestService_RegenerateSummary_OutputLanguageAndTargetAudience(t *testing.T) {
	t.Run("auto output_language follows detected_language and passes target_audience", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		mock.MatchExpectationsInOrder(false)

		ctx := context.Background()
		recID := uuid.New()
		guestToken := "guest-token-lang-audience-1"

		var capturedPrompt string
		mockLLM := &llm.MockLLM{
			GenerateStructuredFunc: func(ctx context.Context, systemPrompt, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
				capturedPrompt = userPrompt
				return &dtos.StructuredResponse{
					RawJSON: `{"executive_summary": "Regenerated summary", "action_items": []}`,
				}, nil
			},
		}
		svc.SetLLM(mockLLM)

		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status", "detected_language", "output_language", "selected_template"}).
				AddRow(recID, guestToken, models.RecordingStatusCompleted, "ja", "id", "GENERAL"))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"}).
				AddRow(uuid.New(), recID, "Speaker 1", "Konnichiwa", 0.0, 5.0))
		mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1 AND is_active = TRUE.*LIMIT \$2`).
			WithArgs("GENERAL", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "prompt", "output_schema"}).
				AddRow(uuid.New(), "GENERAL", "General prompt", "{}"))
		mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
		mock.ExpectQuery(`SELECT COALESCE\(MAX\(version\), 0\) FROM "summaries" WHERE recording_id = \$1`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(1))
		mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
			WithArgs(false, sqlmock.AnyArg(), recID).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectQuery(`INSERT INTO "summaries"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
		mock.ExpectCommit()

		_, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{
			OutputLanguage: constants.LanguageAuto,
			TargetAudience: constants.TargetAudiencePMToExecutive,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(capturedPrompt, "in ja:") || !strings.Contains(capturedPrompt, "Target Audience: pm_to_executive") {
			t.Errorf("prompt mismatch: %s", capturedPrompt)
		}
	})

	t.Run("explicit output_language overrides detected_language and passes custom target_audience", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		mock.MatchExpectationsInOrder(false)

		ctx := context.Background()
		recID := uuid.New()
		guestToken := "guest-token-lang-audience-2"

		var capturedPrompt string
		mockLLM := &llm.MockLLM{
			GenerateStructuredFunc: func(ctx context.Context, systemPrompt, userPrompt string, schema map[string]interface{}) (*dtos.StructuredResponse, error) {
				capturedPrompt = userPrompt
				return &dtos.StructuredResponse{
					RawJSON: `{"executive_summary": "Regenerated summary", "action_items": []}`,
				}, nil
			},
		}
		svc.SetLLM(mockLLM)

		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "status", "detected_language", "output_language", "selected_template"}).
				AddRow(recID, guestToken, models.RecordingStatusCompleted, "ja", "id", "GENERAL"))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
		mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "text", "start_time", "end_time"}).
				AddRow(uuid.New(), recID, "Speaker 1", "Konnichiwa", 0.0, 5.0))
		mock.ExpectQuery(`SELECT \* FROM "templates" WHERE category_key = \$1 AND is_active = TRUE.*LIMIT \$2`).
			WithArgs("GENERAL", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "prompt", "output_schema"}).
				AddRow(uuid.New(), "GENERAL", "General prompt", "{}"))
		mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))
		mock.ExpectBegin()
		mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
		mock.ExpectQuery(`SELECT COALESCE\(MAX\(version\), 0\) FROM "summaries" WHERE recording_id = \$1`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(2))
		mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
			WithArgs(false, sqlmock.AnyArg(), recID).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectQuery(`INSERT INTO "summaries"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
		mock.ExpectCommit()

		_, err := svc.RegenerateSummary(ctx, recID, guestToken, dtos.RegenerateSummaryRequest{
			OutputLanguage: "en",
			TargetAudience: "Board of Directors",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(capturedPrompt, "in en:") || !strings.Contains(capturedPrompt, "Target Audience: Board of Directors") {
			t.Errorf("prompt mismatch: %s", capturedPrompt)
		}
	})
}
