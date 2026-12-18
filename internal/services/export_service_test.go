package services_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/services"
)

func TestService_ExportRecordingMOM_RecordingNotFound(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	res, err := svc.ExportRecordingMOM(ctx, recID, "token", "markdown", "")
	if !errors.Is(err, constants.ErrRecordingNotFound) {
		t.Fatalf("expected ErrRecordingNotFound, got %v", err)
	}
	if res != nil {
		t.Fatalf("expected nil result, got %+v", res)
	}
}

func TestService_ExportRecordingMOM_Forbidden(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ownerID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id", "is_share_enabled"}).
			AddRow(recID, "valid-token", &ownerID, false))

	res, err := svc.ExportRecordingMOM(ctx, recID, "wrong-token", "markdown", "")
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	if res != nil {
		t.Fatalf("expected nil result, got %+v", res)
	}
}

func TestService_ExportRecordingMOM_InvalidFormat(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ownerID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: ownerID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id", "is_share_enabled"}).
			AddRow(recID, "token", &ownerID, false))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "unsupported_xyz", "")
	if !errors.Is(err, constants.ErrBadRequest) {
		t.Fatalf("expected ErrBadRequest for unsupported format, got %v", err)
	}
	if res != nil {
		t.Fatalf("expected nil result, got %+v", res)
	}
}

func TestService_ExportRecordingMOM_Success_Markdown_Owner(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ownerID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: ownerID})

	now := time.Now()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Quarterly Business Review", 3600.0, "COMPLETED", now, &ownerID, "token", false))

	// Active summary
	structDataJSON := `{"executive_summary":"Q3 results exceeded targets.","action_items":["Finalize budget by Friday","Review deck"]}`
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active", "markdown_content", "structured_data"}).
			AddRow(uuid.New(), recID, 1, true, "Executive summary markdown", structDataJSON))

	// Segments
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "speaker_label", "start_time", "end_time", "text"}).
			AddRow(uuid.New(), recID, "Alice CEO", "Speaker 0", 0.0, 15.0, "Good morning team, let's begin."))

	// Chapters
	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "title", "start_time", "end_time", "summary", "sequence_order"}).
			AddRow(uuid.New(), recID, "Introduction", 0.0, 120.0, "Opening remarks", 1))

	// Highlights
	hTitle := "Key metric"
	hNote := "Revenue grew 40%"
	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "title", "note", "start_time", "end_time"}).
			AddRow(uuid.New(), recID, &hTitle, &hNote, 10.0, 20.0))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "markdown", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res == nil {
		t.Fatal("expected non-nil result")
	}

	if !strings.HasSuffix(res.Filename, "_mom.md") {
		t.Errorf("expected filename ending in _mom.md, got %s", res.Filename)
	}
	if res.ContentType != "text/markdown; charset=utf-8" {
		t.Errorf("expected markdown content type, got %s", res.ContentType)
	}

	content := string(res.Data)
	if !strings.Contains(content, "# Quarterly Business Review") {
		t.Errorf("expected title in markdown, got: %s", content)
	}
	if !strings.Contains(content, "Q3 results exceeded targets.") {
		t.Errorf("expected executive summary in markdown, got: %s", content)
	}
	if !strings.Contains(content, "Finalize budget by Friday") {
		t.Errorf("expected action item in markdown, got: %s", content)
	}
	if !strings.Contains(content, "Introduction") {
		t.Errorf("expected chapter title in markdown, got: %s", content)
	}
	if !strings.Contains(content, "Alice CEO") {
		t.Errorf("expected speaker name in markdown, got: %s", content)
	}
}

func TestService_ExportRecordingMOM_Success_Txt_GuestToken(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	guestToken := "guest-export-token"
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Sprint Retrospective", 1800.0, "COMPLETED", time.Now(), nil, guestToken, false))

	// No summary exists (ErrRecordNotFound)
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	// Segments
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "speaker_label", "start_time", "end_time", "text"}).
			AddRow(uuid.New(), recID, "Bob", "Speaker 0", 0.0, 5.0, "Let's review the sprint board."))

	// Chapters (empty)
	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	// Highlights (empty)
	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, guestToken, "txt", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res == nil {
		t.Fatal("expected non-nil result")
	}

	if !strings.HasSuffix(res.Filename, "_mom.txt") {
		t.Errorf("expected filename ending in _mom.txt, got %s", res.Filename)
	}
	if res.ContentType != "text/plain; charset=utf-8" {
		t.Errorf("expected text content type, got %s", res.ContentType)
	}

	content := string(res.Data)
	if !strings.Contains(content, "MINUTES OF MEETING: SPRINT RETROSPECTIVE") {
		t.Errorf("expected plain text header, got: %s", content)
	}
	if !strings.Contains(content, "Bob: Let's review the sprint board.") {
		t.Errorf("expected transcript line in txt, got: %s", content)
	}
}

func TestService_ExportRecordingMOM_Success_JSON_PublicShare(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Public Demo", 600.0, "COMPLETED", time.Now(), nil, "token", true))

	// Summary
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active", "markdown_content", "structured_data"}).
			AddRow(uuid.New(), recID, 1, true, "Public demo summary", `{"executive_summary":"Demo summary"}`))

	// Segments
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "speaker_label", "start_time", "end_time", "text"}).
			AddRow(uuid.New(), recID, "Presenter", "Speaker 0", 0.0, 10.0, "Welcome viewers!"))

	// Chapters
	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	// Highlights
	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "json", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res == nil {
		t.Fatal("expected non-nil result")
	}

	if !strings.HasSuffix(res.Filename, "_mom.json") {
		t.Errorf("expected filename ending in _mom.json, got %s", res.Filename)
	}
	if res.ContentType != "application/json; charset=utf-8" {
		t.Errorf("expected json content type, got %s", res.ContentType)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(res.Data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal exported json: %v", err)
	}

	if parsed["title"] != "Public Demo" {
		t.Errorf("expected title 'Public Demo', got %v", parsed["title"])
	}
	if parsed["executive_summary"] != "Demo summary" {
		t.Errorf("expected executive_summary, got %v", parsed["executive_summary"])
	}
}

func TestService_ExportRecordingMOM_Success_PDF(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Architecture Review", 1200.0, "COMPLETED", time.Now(), nil, "token", true))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active", "markdown_content", "structured_data"}).
			AddRow(uuid.New(), recID, 1, true, "Architecture overview", `{"executive_summary":"Arch review"}`))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "speaker_label", "start_time", "end_time", "text"}).
			AddRow(uuid.New(), recID, "Lead Architect", "Speaker 0", 0.0, 8.0, "Let's review the microservices topology."))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "pdf", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res == nil {
		t.Fatal("expected non-nil result")
	}

	if !strings.HasSuffix(res.Filename, "_mom.pdf") {
		t.Errorf("expected filename ending in _mom.pdf, got %s", res.Filename)
	}
	if res.ContentType != "application/pdf" {
		t.Errorf("expected pdf content type, got %s", res.ContentType)
	}

	// Verify valid PDF standard header and trailer
	if !bytes.HasPrefix(res.Data, []byte("%PDF-1.4")) {
		t.Errorf("expected PDF header %%PDF-1.4, got: %s", string(res.Data[:10]))
	}
	if !bytes.Contains(res.Data, []byte("%%EOF")) {
		t.Errorf("expected PDF trailer %%%%EOF")
	}
}

func TestService_ExportRecordingMOM_Docx(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	ownerID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: ownerID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token", "user_id", "title", "duration_seconds", "status", "created_at"}).
			AddRow(recID, "token", &ownerID, "Docx Architecture Review", 3600.0, "COMPLETED", time.Now()))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active", "markdown_content", "structured_data"}).
			AddRow(uuid.New(), recID, 1, true, "Docx Architecture overview", `{"executive_summary":"Google docs export validation"}`))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "speaker_label", "start_time", "end_time", "text"}).
			AddRow(uuid.New(), recID, "Lead Architect", "Speaker 0", 0.0, 8.0, "Let's review the google docs export."))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "docx", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res == nil {
		t.Fatal("expected non-nil result")
	}

	if !strings.HasSuffix(res.Filename, "_mom.docx") {
		t.Errorf("expected filename ending in _mom.docx, got %s", res.Filename)
	}
	if res.ContentType != "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		t.Errorf("expected docx content type, got %s", res.ContentType)
	}

	// Verify valid zip magic bytes PK\x03\x04
	if len(res.Data) < 4 || !bytes.HasPrefix(res.Data, []byte("PK\x03\x04")) {
		t.Errorf("expected zip magic header PK\\x03\\x04 for docx")
	}
}

func TestService_ExportRecordingMOM_UnicodeFilename(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)

	recID := uuid.New()
	userID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	// Unicode title > 60 runes
	longUnicodeTitle := "会議記録_プロトコル_テスト_プロジェクト_アーキテクチャ_詳細_レビュー_検証_セッション_長いタイトル_追加テスト"
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "title", "status", "created_at"}).
			AddRow(recID, userID, longUnicodeTitle, "completed", time.Now()))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active", "markdown_content", "structured_data"}).
			AddRow(uuid.New(), recID, 1, true, "Unicode summary", `{"executive_summary":"詳細内容"}`))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "speaker_label", "start_time", "end_time", "text"}).
			AddRow(uuid.New(), recID, "テスト話者", "Speaker 0", 0.0, 10.0, "こんにちは"))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "txt", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !utf8.ValidString(res.Filename) {
		t.Errorf("expected valid UTF-8 filename, got invalid bytes: %s", res.Filename)
	}
	if !strings.HasSuffix(res.Filename, "_mom.txt") {
		t.Errorf("expected filename ending in _mom.txt, got %s", res.Filename)
	}
}

func TestService_ExportRecordingMOM_StandupSchema_StructuredFormatting(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	now := time.Now()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Simulasi Interview Kerja", 370.0, "COMPLETED", now, &userID, "token", false))

	// Standup structured data matching user screenshot
	standupJSON := `{"$schema":"http://json-schema.org/draft-07/schema#","sprint_health":{"status":"ON TRACK","summary":"Interview berjalan lancar, tidak ada blocker teridentifikasi."},"member_updates":[{"member_name":"Putri Deski Patok Fatimah","yesterday":["Mengikuti proses interview."],"today":["Menjelaskan kemampuan Excel dan MYOB."],"blockers":["Menunggu informasi hasil seleksi."]}],"critical_blockers":["Menunggu konfirmasi HR"],"parking_lot_discussions":[{"topic":"Informasi job desk lanjutan","participants":["Putri Deski","Interviewer"]}]}`
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active", "markdown_content", "structured_data"}).
			AddRow(uuid.New(), recID, 1, true, standupJSON, standupJSON))

	// Segments
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "speaker_label", "start_time", "end_time", "text"}).
			AddRow(uuid.New(), recID, "Interviewer", "Speaker 0", 12.0, 312.0, "Selamat siang, mari kita mulai interview hari ini.").
			AddRow(uuid.New(), recID, "Putri Deski", "Speaker 1", 313.0, 370.0, "Selamat siang Pak, terima kasih atas kesempatannya."))

	// Chapters
	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "title", "start_time", "end_time", "summary", "sequence_order"}).
			AddRow(uuid.New(), recID, "Perkenalan & Pengalaman", 12.0, 312.0, "Perkenalan diri dan riwayat pengalaman.", 1))

	// Highlights
	hTitle := "Kualifikasi Utama"
	hNote := "Menguasai MYOB dan Excel akuntansi"
	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "title", "note", "start_time", "end_time"}).
			AddRow(uuid.New(), recID, &hTitle, &hNote, 50.0, 70.0))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "txt", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	content := string(res.Data)

	// Verify NEVER dumps raw JSON
	if strings.Contains(content, `{"$schema"`) {
		t.Errorf("export output must NOT contain raw JSON schema dump, got: %s", content)
	}

	// Verify structured contents are present
	if !strings.Contains(content, "Status Sprint: ON TRACK") {
		t.Errorf("expected sprint status, got: %s", content)
	}
	if !strings.Contains(content, "Putri Deski Patok Fatimah") {
		t.Errorf("expected member name, got: %s", content)
	}
	if !strings.Contains(content, "Kendala Kritis: Menunggu konfirmasi HR") {
		t.Errorf("expected critical blocker in action items, got: %s", content)
	}

	// Verify strict section order: 1. RINGKASAN -> 2. TRANSKRIP -> 3. SOROTAN -> 4. ANALITIK
	idxRingkasan := strings.Index(content, "1. RINGKASAN PERTEMUAN")
	idxTranskrip := strings.Index(content, "2. TRANSKRIP PERCAKAPAN")
	idxSorotan := strings.Index(content, "3. SOROTAN & PEMBAHASAN BAB")
	idxAnalitik := strings.Index(content, "4. ANALITIK PERCAKAPAN")

	if idxRingkasan == -1 || idxTranskrip == -1 || idxSorotan == -1 || idxAnalitik == -1 {
		t.Fatalf("missing one of the 4 required sections in export: %s", content)
	}

	if !(idxRingkasan < idxTranskrip && idxTranskrip < idxSorotan && idxSorotan < idxAnalitik) {
		t.Errorf("sections are not in the required order (Ringkasan -> Transkrip -> Sorotan -> Analitik). Indices: Ringkasan=%d, Transkrip=%d, Sorotan=%d, Analitik=%d",
			idxRingkasan, idxTranskrip, idxSorotan, idxAnalitik)
	}

	// Verify Analytics content
	if !strings.Contains(content, "PARTISIPASI PEMBICARA:") {
		t.Errorf("expected speaker participation section, got: %s", content)
	}
	if !strings.Contains(content, "Interviewer") || !strings.Contains(content, "Putri Deski") {
		t.Errorf("expected both speakers in analytics, got: %s", content)
	}
}

func TestWrapTextLine(t *testing.T) {
	line := "Selamat siang Pak, ini surat lamaran CV saya. Baik, gimana tadi perjalanannya? Alhamdulillah lancar Pak, saya datang ke sini tepat dulu kalau boleh tahu rumahnya di mana?"
	wrapped := services.WrapTextLine(line, 50)

	for _, l := range wrapped {
		if len(l) > 50 {
			t.Errorf("line length %d exceeds max length 50: %q", len(l), l)
		}
		// Verify no words are split mid-word (no isolated letters from cut words like "k" or "lam")
		words := strings.Fields(l)
		for _, w := range words {
			if w == "lam" || w == "aran" {
				t.Errorf("word 'lamaran' was incorrectly split into: %s", w)
			}
		}
	}
}

func TestService_ExportRecordingMOM_SpecificVersion(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	now := time.Now()
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Interview Evaluation", 300.0, "COMPLETED", now, &userID, "token", false))

	// Mock specific version query for version 2
	version2JSON := `{"candidate_name":"John Doe","target_role":"Lead Backend Engineer","recommendation":"STRONG_HIRE","justification":"Exceptional Go and systems design expertise."}`
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND version = \$2.*LIMIT \$3`).
		WithArgs(recID, 2, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "is_active", "markdown_content", "structured_data"}).
			AddRow(uuid.New(), recID, 2, "INTERVIEW", false, version2JSON, version2JSON))

	// Segments
	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	// Chapters
	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	// Highlights
	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "txt", "2")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(res.Filename, "_v2") {
		t.Errorf("expected filename containing _v2, got: %s", res.Filename)
	}

	content := string(res.Data)
	if !strings.Contains(content, "Versi 2 (INTERVIEW)") {
		t.Errorf("expected version 2 label in export content, got: %s", content)
	}
	if !strings.Contains(content, "John Doe") || !strings.Contains(content, "Lead Backend Engineer") {
		t.Errorf("expected version 2 candidate data in export, got: %s", content)
	}
}

func TestService_ExportRecordingMOM_ExtendedTemplates(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)

	userID := uuid.New()
	recID := uuid.New()
	sumID := uuid.New()
	now := time.Now().UTC()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	podcastJSON := `{
		"episode_title": "AI in Production",
		"show_notes": "Deep dive into production LLM orchestration and deployment.",
		"topic_chapters": [
			{"timestamp": "05:00", "topic": "Model Quantization", "summary": "Benefits of FP8 and INT4."}
		],
		"golden_quotes": [
			{"quote": "Shipping is a feature.", "speaker": "Jane Doe"}
		]
	}`

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Podcast Episode 42", 3600.0, "COMPLETED", now, &userID, "token", false))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active", "markdown_content", "structured_data"}).
			AddRow(sumID, recID, 1, true, "Podcast Markdown", podcastJSON))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "markdown", "")
	if err != nil {
		t.Fatalf("unexpected export error: %v", err)
	}

	content := string(res.Data)
	if !strings.Contains(content, "Deep dive into production LLM orchestration") {
		t.Errorf("expected show notes in markdown export, got: %s", content)
	}
	if !strings.Contains(content, "Model Quantization") {
		t.Errorf("expected chapters in markdown export, got: %s", content)
	}
	if !strings.Contains(content, "Shipping is a feature.") {
		t.Errorf("expected golden quotes in markdown export, got: %s", content)
	}
}

func TestService_ExportRecordingMOM_EnrichedDiscussionTopicsAndOpenPoints(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	sumID := uuid.New()
	now := time.Now()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	enrichedJSON := `{
		"executive_overview": "Overview of strategic discussion.",
		"discussion_topics": [
			{
				"topic": "Microservice Architecture",
				"key_points": ["Decouple auth service", "Event-driven sync via RabbitMQ"]
			}
		],
		"open_points": [
			"SLA guarantee for third-party webhook ingestion"
		],
		"action_items": [
			{
				"task": "Benchmark RabbitMQ throughput",
				"pic": "Charlie",
				"due_date": "2026-12-01"
			}
		]
	}`

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Architecture Sync", 1800.0, "COMPLETED", now, &userID, "token", false))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active", "markdown_content", "structured_data"}).
			AddRow(sumID, recID, 1, true, "Enriched Markdown", enrichedJSON))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "markdown", "")
	if err != nil {
		t.Fatalf("unexpected export error: %v", err)
	}

	content := string(res.Data)
	if !strings.Contains(content, "Sub Pembahasan & Poin Kunci") {
		t.Errorf("expected Sub Pembahasan & Poin Kunci in export, got: %s", content)
	}
	if !strings.Contains(content, "Microservice Architecture") || !strings.Contains(content, "Decouple auth service") {
		t.Errorf("expected discussion topics and points in export, got: %s", content)
	}
	if !strings.Contains(content, "Isu Terbuka (Open Points)") || !strings.Contains(content, "SLA guarantee") {
		t.Errorf("expected open points in export, got: %s", content)
	}
	if !strings.Contains(content, "Benchmark RabbitMQ throughput (PIC: Charlie, Target: 2026-12-01)") {
		t.Errorf("expected formatted action items with PIC and target, got: %s", content)
	}
}




func TestService_ExportRecordingMOM_MOMRichTemplateCoverage(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	sumID := uuid.New()
	now := time.Now().UTC()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	customAngle := "Fokus Efisiensi Operasional"
	momJSON := `{
		"meeting_title": "Monthly Strategic MOM",
		"meeting_goal": "Align on Q1 targets and resource allocation",
		"executive_summary": "Team agreed to prioritize platform reliability over new features.",
		"meeting_dynamics": {
			"consensus_score": "92%",
			"sentiment_trajectory": "Constructive alignment",
			"speaker_talk_time": [
				{"speaker": "Alice", "percentage": 60.0, "duration_minutes": 36.0},
				{"speaker": "Bob", "percentage": 40.0, "duration_minutes": 24.0}
			]
		},
		"stakeholder_perspectives": {
			"executive_brief": "Budget approved for cloud scaling.",
			"engineering_focus": "Automate deployment pipeline.",
			"product_delivery": "Target GA launch on March 15."
		},
		"key_decisions": [
			{
				"decision": "Migrate to multi-region Redis",
				"approved_by": "VP of Eng",
				"root_cause_trigger": "Latency spikes in APAC region",
				"contested_points": "Cost of cross-region egress",
				"quantitative_impact": "-45% P99 latency"
			}
		],
		"action_items": [
			{
				"task": "Benchmark Redis multi-region",
				"pic": "Bob",
				"due_date": "2026-12-10",
				"priority": "P0",
				"definition_of_done": "Latency under 5ms verified",
				"cost_of_inaction": "APAC service disruption"
			}
		],
		"open_points": ["Review security audit scope"],
		"next_meeting": "2026-12-15 10:00 AM UTC"
	}`

	// 1. Test Markdown Export
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Monthly Strategic MOM", 3600.0, "COMPLETED", now, &userID, "token", false))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "custom_angle", "is_active", "markdown_content", "structured_data"}).
			AddRow(sumID, recID, 1, "MOM", &customAngle, true, "MOM Markdown", momJSON))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "speaker_label", "start_time", "end_time", "text"}).
			AddRow(uuid.New(), recID, "Alice", "Speaker 0", 0.0, 10.0, "Welcome everyone to our monthly review."))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	resMD, err := svc.ExportRecordingMOM(ctx, recID, "", "markdown", "")
	if err != nil {
		t.Fatalf("unexpected markdown export error: %v", err)
	}
	contentMD := string(resMD.Data)
	if !strings.Contains(contentMD, "**Sudut Pandang Khusus:** Fokus Efisiensi Operasional") {
		t.Errorf("expected custom angle in markdown export, got: %s", contentMD)
	}
	if !strings.Contains(contentMD, "Dinamika Pertemuan (Meeting Dynamics)") || !strings.Contains(contentMD, "Skor Konsensus: 92%") {
		t.Errorf("expected meeting dynamics in markdown export, got: %s", contentMD)
	}
	if !strings.Contains(contentMD, "Perspektif Pemangku Kepentingan (Stakeholder Perspectives)") || !strings.Contains(contentMD, "Budget approved for cloud scaling") {
		t.Errorf("expected stakeholder perspectives in markdown export, got: %s", contentMD)
	}
	if !strings.Contains(contentMD, "Migrate to multi-region Redis") || !strings.Contains(contentMD, "Pemicu Masalah: Latency spikes in APAC") {
		t.Errorf("expected rich key decision details in markdown export, got: %s", contentMD)
	}
	if !strings.Contains(contentMD, "[P0] Benchmark Redis multi-region") || !strings.Contains(contentMD, "DoD: Latency under 5ms verified") {
		t.Errorf("expected rich action items with DoD in markdown export, got: %s", contentMD)
	}
	if !strings.Contains(contentMD, "Agenda Pertemuan Berikutnya (Next Meeting)") || !strings.Contains(contentMD, "2026-12-15 10:00 AM UTC") {
		t.Errorf("expected next meeting in markdown export, got: %s", contentMD)
	}

	// 2. Test JSON Export
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Monthly Strategic MOM", 3600.0, "COMPLETED", now, &userID, "token", false))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "custom_angle", "is_active", "markdown_content", "structured_data"}).
			AddRow(sumID, recID, 1, "MOM", &customAngle, true, "MOM Markdown", momJSON))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	resJSON, err := svc.ExportRecordingMOM(ctx, recID, "", "json", "")
	if err != nil {
		t.Fatalf("unexpected json export error: %v", err)
	}

	var jsonPayload dtos.JSONExportPayload
	if err := json.Unmarshal(resJSON.Data, &jsonPayload); err != nil {
		t.Fatalf("failed to unmarshal exported json: %v", err)
	}

	if jsonPayload.CustomAngle != "Fokus Efisiensi Operasional" {
		t.Errorf("expected custom angle in json payload, got: %s", jsonPayload.CustomAngle)
	}
	if len(jsonPayload.Sections) == 0 {
		t.Errorf("expected sections in json payload, got empty")
	}
	if len(jsonPayload.ActionItems) == 0 {
		t.Errorf("expected action items in json payload, got empty")
	}
	if jsonPayload.StructuredData == nil || jsonPayload.StructuredData["meeting_dynamics"] == nil {
		t.Errorf("expected raw StructuredData in json payload, got nil")
	}

	// 3. Test TXT Export
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Monthly Strategic MOM", 3600.0, "COMPLETED", now, &userID, "token", false))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "custom_angle", "is_active", "markdown_content", "structured_data"}).
			AddRow(sumID, recID, 1, "MOM", &customAngle, true, "MOM Markdown", momJSON))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	resTXT, err := svc.ExportRecordingMOM(ctx, recID, "", "txt", "")
	if err != nil {
		t.Fatalf("unexpected txt export error: %v", err)
	}
	contentTXT := string(resTXT.Data)
	if !strings.Contains(contentTXT, "Sudut Pandang Khusus: Fokus Efisiensi Operasional") {
		t.Errorf("expected custom angle in txt export, got: %s", contentTXT)
	}
	if !strings.Contains(contentTXT, "DINAMIKA PERTEMUAN (MEETING DYNAMICS):") {
		t.Errorf("expected dynamics header in txt export, got: %s", contentTXT)
	}
}

func TestService_ExportRecordingMOM_LectureAndTechReviewTemplates(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	sumID := uuid.New()
	now := time.Now().UTC()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	lectureJSON := `{
		"lecture_title": "Distributed Systems 101",
		"course_summary": "Comprehensive introduction to consensus protocols and replication.",
		"learning_objectives": [
			"Understand Raft consensus algorithm",
			"Analyze split-brain failure scenarios"
		],
		"core_concepts": [
			{
				"concept": "Leader Election",
				"explanation": "Nodes use randomized election timers to avoid split votes.",
				"examples": "Etcd and Consul cluster formation"
			}
		],
		"technical_glossary": [
			{
				"term": "Log Compaction",
				"definition": "Snapshotting state machine to prune log entries."
			}
		],
		"topic_notes": [
			{
				"topic": "Quorum Math",
				"key_points": ["Majority requirement is (N/2)+1 nodes", "Tolerates (N-1)/2 node failures"]
			}
		],
		"exam_review_questions": [
			{
				"question": "What happens if two Raft candidates solicit votes simultaneously?",
				"hint_or_key_answer": "Randomized election timeouts break the split-vote tie."
			}
		]
	}`

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Distributed Systems Lecture", 5400.0, "COMPLETED", now, &userID, "token", false))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "is_active", "markdown_content", "structured_data"}).
			AddRow(sumID, recID, 1, "LECTURE", true, "Lecture Markdown", lectureJSON))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "markdown", "")
	if err != nil {
		t.Fatalf("unexpected export error: %v", err)
	}

	content := string(res.Data)
	if !strings.Contains(content, "Tujuan Pembelajaran (Learning Objectives)") || !strings.Contains(content, "Understand Raft consensus algorithm") {
		t.Errorf("expected learning objectives in export, got: %s", content)
	}
	if !strings.Contains(content, "Leader Election: Nodes use randomized election timers") || !strings.Contains(content, "Contoh: Etcd and Consul cluster formation") {
		t.Errorf("expected core concepts with examples in export, got: %s", content)
	}
	if !strings.Contains(content, "Glosarium Istilah Teknis") || !strings.Contains(content, "Log Compaction: Snapshotting state machine") {
		t.Errorf("expected glossary in export, got: %s", content)
	}
	if !strings.Contains(content, "Catatan Topik Kuliah (Topic Notes)") || !strings.Contains(content, "Quorum Math") {
		t.Errorf("expected topic notes in export, got: %s", content)
	}
	if !strings.Contains(content, "Pertanyaan Ujian & Diskusi") || !strings.Contains(content, "Randomized election timeouts break the split-vote tie") {
		t.Errorf("expected exam review questions with hint in export, got: %s", content)
	}
}

func TestService_ExportRecordingMOM_MusicLyricsAndGeneralTemplates(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	recID := uuid.New()
	userID := uuid.New()
	sumID := uuid.New()
	now := time.Now().UTC()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	musicJSON := `{
		"song_title": "Echoes of Eternity",
		"artist_or_performers": "The Soundscapes",
		"musical_style": "Ambient Post-Rock",
		"core_message": "A contemplative journey through memory and hope.",
		"structured_lyrics": [
			{"section": "Verse 1", "lyrics": "Shadows fade beneath the morning sun\\nA journey started, a road begun"}
		],
		"emotional_tone": {
			"primary_mood": "Nostalgic",
			"energy_level": "Mellow",
			"sentiment_analysis": "Uplifting melancholia"
		}
	}`

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id", "ownership_token", "is_share_enabled"}).
			AddRow(recID, "Echoes of Eternity", 240.0, "COMPLETED", now, &userID, "token", false))

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "is_active", "markdown_content", "structured_data"}).
			AddRow(sumID, recID, 1, "MUSIC_LYRICS", true, "Music Markdown", musicJSON))

	mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
		WithArgs(recID, 100).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

	res, err := svc.ExportRecordingMOM(ctx, recID, "", "markdown", "")
	if err != nil {
		t.Fatalf("unexpected export error: %v", err)
	}

	content := string(res.Data)
	if !strings.Contains(content, "Artis/Penyanyi: The Soundscapes") || !strings.Contains(content, "Aliran Musik: Ambient Post-Rock") {
		t.Errorf("expected artist and musical style in export overview, got: %s", content)
	}
	if !strings.Contains(content, "Struktur Lirik Lagu") || !strings.Contains(content, "[Verse 1]") {
		t.Errorf("expected structured lyrics in export, got: %s", content)
	}
	if !strings.Contains(content, "Analisis Suasana & Emosi") || !strings.Contains(content, "Suasana Hati: Nostalgic") || !strings.Contains(content, "Analisis Sentimen: Uplifting melancholia") {
		t.Errorf("expected emotional tone with sentiment analysis in export, got: %s", content)
	}
}

func TestService_ExportRecordingMOM_IncludesVisualKeyframes_AllFormats(t *testing.T) {
	recID := uuid.New()
	userID := uuid.New()
	now := time.Now()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	formats := []string{"markdown", "txt", "json", "pdf", "docx"}
	for _, format := range formats {
		t.Run(format, func(t *testing.T) {
			svc, mock, _, _ := setupRecordingTestService(t)

			mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
				WithArgs(recID, 1).
				WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id"}).
					AddRow(recID, "Architecture Deck", 120.0, "COMPLETED", now, &userID))

			mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
				WithArgs(recID, 1).
				WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active", "markdown_content"}).
					AddRow(uuid.New(), recID, 1, true, "Overview of system architecture."))

			mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
				WithArgs(recID).
				WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

			mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
				WithArgs(recID, 100).
				WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

			mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
				WithArgs(recID).
				WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id"}))

			mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
				WithArgs(recID).
				WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "timestamp_seconds", "cue_type", "title", "extracted_text", "visual_summary"}).
					AddRow(uuid.New(), recID, 15.0, constants.VisualCueTypeSlide, "System Topology", "API Gateway -> Core Service", "Shows microservices diagram"))

			res, err := svc.ExportRecordingMOM(ctx, recID, "", format, "")
			if err != nil {
				t.Fatalf("unexpected error for format %s: %v", format, err)
			}
			if len(res.Data) == 0 {
				t.Fatalf("expected non-empty export data for format %s", format)
			}

			if format == "markdown" || format == "txt" {
				content := string(res.Data)
				if !strings.Contains(strings.ToUpper(content), "VISUAL NOTES / SLIDES") || !strings.Contains(content, "System Topology") {
					t.Errorf("expected Visual Notes / Slides section in %s export, got:\n%s", format, content)
				}
			}
			if format == "json" {
				var payload dtos.JSONExportPayload
				if err := json.Unmarshal(res.Data, &payload); err != nil {
					t.Fatalf("failed to unmarshal JSON export: %v", err)
				}
				if len(payload.VisualKeyframes) != 1 || payload.VisualKeyframes[0].Title != "System Topology" {
					t.Errorf("expected 1 visual keyframe in JSON export, got %+v", payload.VisualKeyframes)
				}
			}
			if format == "pdf" && !bytes.HasPrefix(res.Data, []byte("%PDF-")) {
				t.Errorf("expected valid PDF header")
			}
			if format == "docx" && !bytes.HasPrefix(res.Data, []byte("PK")) {
				t.Errorf("expected valid DOCX zip header")
			}
		})
	}
}

func TestService_ExportRecordingMOM_MOMSimple_AllFormats(t *testing.T) {
	recID := uuid.New()
	userID := uuid.New()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	momSimpleJSON := `{
		"meeting_title": "Weekly Product Sync",
		"meeting_date": "16 Desember 2026",
		"agenda": "Review sprint progress & Q1 roadmap",
		"topics": [
			{
				"topic_title": "API Performance",
				"notes": ["Latency P95 turun ke 120ms", "Cache hit rate 92%"],
				"next_actions": [
					{"pic": "Budi", "action": "Deploy Redis cluster", "target": "20 Des 2026"},
					{"pic": "Siti", "action": "Update monitoring dashboard", "target": ""},
					{"pic": "", "action": "Review load test report", "target": ""}
				]
			},
			{
				"topic_title": "Mobile Release",
				"notes": ["Beta build sudah di TestFlight"],
				"next_actions": []
			}
		]
	}`

	setupMocks := func(mock sqlmock.Sqlmock, templateCategory string) {
		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "title", "duration_seconds", "status", "created_at", "user_id"}).
				AddRow(recID, "Weekly Product Sync", 1800.0, "COMPLETED", now, &userID))

		mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE ORDER BY version DESC.*LIMIT \$2`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "template_category", "is_active", "markdown_content", "structured_data"}).
				AddRow(uuid.New(), recID, 1, templateCategory, true, "raw md", momSimpleJSON))

		mock.ExpectQuery(`SELECT \* FROM "transcript_segments" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "speaker_name", "speaker_label", "start_time", "end_time", "text"}).
				AddRow(uuid.New(), recID, "Budi", "Speaker 0", 0.0, 10.0, "Halo semuanya."))

		mock.ExpectQuery(`SELECT \* FROM "chapters" WHERE recording_id = \$1 ORDER BY sequence_order ASC, start_time ASC.*`).
			WithArgs(recID, 100).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "title", "start_time", "end_time", "summary", "sequence_order"}).
				AddRow(uuid.New(), recID, "Intro", 0.0, 60.0, "Opening", 1))

		hTitle := "Highlight 1"
		hNote := "Important"
		mock.ExpectQuery(`SELECT \* FROM "highlights" WHERE recording_id = \$1 ORDER BY start_time ASC`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "title", "note", "start_time", "end_time"}).
				AddRow(uuid.New(), recID, &hTitle, &hNote, 5.0, 15.0))

		mock.ExpectQuery(`SELECT \* FROM "video_keyframes" WHERE recording_id = \$1.*`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "timestamp_seconds", "cue_type", "title", "extracted_text", "visual_summary"}).
				AddRow(uuid.New(), recID, 10.0, constants.VisualCueTypeSlide, "Slide 1", "Text", "Summary"))
	}

	assertCleanMOMSimpleContent := func(t *testing.T, content string, checkEnDash bool) {
		t.Helper()
		required := []string{
			"Minutes of Meeting",
			"Weekly Product Sync",
			"Tanggal",
			"16 Desember 2026",
			"Agenda",
			"Review sprint progress",
			"1. API Performance",
			"2. Mobile Release",
			"Catatan",
			"Latency P95 turun ke 120ms",
			"Next Actions",
			"Target: 20 Des 2026",
			"Update monitoring dashboard",
			"Review load test report",
		}
		if checkEnDash {
			required = append(required,
				"Budi – Deploy Redis cluster. Target: 20 Des 2026",
				"Siti – Update monitoring dashboard",
			)
		}
		for _, want := range required {
			if !strings.Contains(content, want) {
				t.Errorf("expected %q in output, got:\n%s", want, content)
			}
		}

		forbidden := []string{
			"Transkrip Percakapan",
			"Sorotan",
			"Analitik",
			"Ringkasan Pertemuan",
			"Informasi Rapat",
			"Visual Notes",
			"Halo semuanya.",
		}
		for _, bad := range forbidden {
			if strings.Contains(content, bad) {
				t.Errorf("did not expect %q in MOM_SIMPLE export, got:\n%s", bad, content)
			}
		}
	}

	for _, format := range []string{"markdown", "txt"} {
		t.Run(format, func(t *testing.T) {
			svc, mock, _, _ := setupRecordingTestService(t)
			setupMocks(mock, constants.TemplateKeyMOMSimple)

			res, err := svc.ExportRecordingMOM(ctx, recID, "", format, "")
			if err != nil {
				t.Fatalf("unexpected error for %s: %v", format, err)
			}
			assertCleanMOMSimpleContent(t, string(res.Data), true)
		})
	}

	t.Run("pdf", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		setupMocks(mock, constants.TemplateKeyMOMSimple)

		res, err := svc.ExportRecordingMOM(ctx, recID, "", "pdf", "")
		if err != nil {
			t.Fatalf("unexpected error for pdf: %v", err)
		}
		if !bytes.HasPrefix(res.Data, []byte("%PDF-")) {
			t.Fatalf("expected valid PDF header")
		}
		// PDF stream contains ASCII-sanitized text lines directly (uncompressed)
		assertCleanMOMSimpleContent(t, string(res.Data), false)
	})

	t.Run("docx", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		setupMocks(mock, constants.TemplateKeyMOMSimple)

		res, err := svc.ExportRecordingMOM(ctx, recID, "", "docx", "")
		if err != nil {
			t.Fatalf("unexpected error for docx: %v", err)
		}
		if !bytes.HasPrefix(res.Data, []byte("PK\x03\x04")) {
			t.Fatalf("expected valid DOCX zip header")
		}

		zr, err := zip.NewReader(bytes.NewReader(res.Data), int64(len(res.Data)))
		if err != nil {
			t.Fatalf("failed to open docx zip: %v", err)
		}
		var docXML string
		for _, f := range zr.File {
			if f.Name != "word/document.xml" {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("failed to open word/document.xml: %v", err)
			}
			b, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatalf("failed to read word/document.xml: %v", err)
			}
			docXML = string(b)
			break
		}
		if docXML == "" {
			t.Fatalf("word/document.xml not found in docx archive")
		}
		// XML escapes '&' to '&amp;'
		docXMLUnescaped := strings.ReplaceAll(docXML, "&amp;", "&")
		assertCleanMOMSimpleContent(t, docXMLUnescaped, true)
	})

	t.Run("fallback_topics_without_template_category", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		setupMocks(mock, "")

		res, err := svc.ExportRecordingMOM(ctx, recID, "", "markdown", "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertCleanMOMSimpleContent(t, string(res.Data), true)
	})

	t.Run("json_unchanged", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		setupMocks(mock, constants.TemplateKeyMOMSimple)

		res, err := svc.ExportRecordingMOM(ctx, recID, "", "json", "")
		if err != nil {
			t.Fatalf("unexpected error for json: %v", err)
		}
		var payload dtos.JSONExportPayload
		if err := json.Unmarshal(res.Data, &payload); err != nil {
			t.Fatalf("failed to unmarshal JSON export: %v", err)
		}
		if payload.TemplateCategory != constants.TemplateKeyMOMSimple {
			t.Errorf("expected template category %s, got %s", constants.TemplateKeyMOMSimple, payload.TemplateCategory)
		}
		if len(payload.Transcript) != 1 {
			t.Errorf("expected json export to preserve transcript, got %d segments", len(payload.Transcript))
		}
	})
}
