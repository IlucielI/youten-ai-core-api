package services_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/pkg/ctxmeta"
)

func TestService_UploadDocument_Success(t *testing.T) {
	svc, mock, _, pub := setupRecordingTestService(t)
	userID := uuid.New()
	wsID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})
	ctx = ctxmeta.WithWorkspaceID(ctx, wsID)

	mock.ExpectQuery(`SELECT \* FROM "workspace_members" WHERE \(workspace_id = \$1 AND user_id = \$2\) AND "workspace_members"\."deleted_at" IS NULL.*LIMIT \$3`).
		WithArgs(wsID, userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "user_id", "role"}).
			AddRow(uuid.New(), wsID, userID, string(constants.WorkspaceRoleMember)))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings" WHERE \(workspace_id = \$1 AND item_type = \$2\) AND "recordings"\."deleted_at" IS NULL`).
		WithArgs(wsID, constants.RecordingItemTypeDocument).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "recordings"`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).
			AddRow(uuid.New(), time.Now().UTC(), time.Now().UTC()))
	mock.ExpectCommit()

	resp, err := svc.UploadDocument(
		ctx,
		bytes.NewReader([]byte("%PDF-1.4 content")),
		"proposal.pdf",
		16,
		"application/pdf",
		dtos.UploadDocumentRequest{Title: "Q4 Proposal"},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.ItemType != constants.RecordingItemTypeDocument {
		t.Errorf("expected item_type DOCUMENT, got %s", resp.ItemType)
	}
	if resp.MimeType == nil || *resp.MimeType != "application/pdf" {
		t.Errorf("expected mime_type application/pdf, got %v", resp.MimeType)
	}
	if len(pub.publishedTopics) != 1 || pub.publishedTopics[0] != constants.TopicDocumentExtract {
		t.Errorf("expected TopicDocumentExtract published, got %v", pub.publishedTopics)
	}
}

func TestService_UploadDocument_ValidationAndQuota(t *testing.T) {
	t.Run("viewer forbidden", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		userID := uuid.New()
		wsID := uuid.New()
		ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})
		ctx = ctxmeta.WithWorkspaceID(ctx, wsID)

		mock.ExpectQuery(`SELECT \* FROM "workspace_members"`).
			WithArgs(wsID, userID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "user_id", "role"}).
				AddRow(uuid.New(), wsID, userID, string(constants.WorkspaceRoleViewer)))

		_, err := svc.UploadDocument(ctx, strings.NewReader("hi"), "notes.txt", 2, "text/plain", dtos.UploadDocumentRequest{})
		if !errors.Is(err, constants.ErrForbidden) {
			t.Fatalf("expected ErrForbidden, got %v", err)
		}
	})

	t.Run("unsupported extension", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		userID := uuid.New()
		wsID := uuid.New()
		ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})
		ctx = ctxmeta.WithWorkspaceID(ctx, wsID)

		mock.ExpectQuery(`SELECT \* FROM "workspace_members"`).
			WithArgs(wsID, userID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "user_id", "role"}).
				AddRow(uuid.New(), wsID, userID, string(constants.WorkspaceRoleOwner)))

		_, err := svc.UploadDocument(ctx, strings.NewReader("exe"), "malware.exe", 3, "application/octet-stream", dtos.UploadDocumentRequest{})
		if !errors.Is(err, constants.ErrUnsupportedDocumentType) {
			t.Fatalf("expected ErrUnsupportedDocumentType, got %v", err)
		}
	})

	t.Run("workspace doc quota exceeded", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		userID := uuid.New()
		wsID := uuid.New()
		ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})
		ctx = ctxmeta.WithWorkspaceID(ctx, wsID)

		mock.ExpectQuery(`SELECT \* FROM "workspace_members"`).
			WithArgs(wsID, userID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "user_id", "role"}).
				AddRow(uuid.New(), wsID, userID, string(constants.WorkspaceRoleOwner)))

		mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings" WHERE \(workspace_id = \$1 AND item_type = \$2\)`).
			WithArgs(wsID, constants.RecordingItemTypeDocument).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(100))

		_, err := svc.UploadDocument(ctx, strings.NewReader("hi"), "notes.md", 2, "text/markdown", dtos.UploadDocumentRequest{})
		if !errors.Is(err, constants.ErrDocumentQuotaExceeded) {
			t.Fatalf("expected ErrDocumentQuotaExceeded, got %v", err)
		}
	})
}

func TestService_AttachNewDocumentToRecording_GuestLimits(t *testing.T) {
	t.Run("guest max 1 attachment enforced", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		recID := uuid.New()
		token := "guest-tok"

		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "is_guest", "ownership_token"}).
				AddRow(recID, true, token))

		mock.ExpectQuery(`SELECT count\(\*\) FROM "recording_attachments"`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		_, err := svc.AttachNewDocumentToRecording(
			context.Background(),
			recID,
			strings.NewReader("hello"),
			"deck.pdf",
			5,
			"application/pdf",
			dtos.AttachNewDocumentRequest{OwnershipToken: token},
		)
		if !errors.Is(err, constants.ErrDocumentQuotaExceeded) {
			t.Fatalf("expected ErrDocumentQuotaExceeded, got %v", err)
		}
	})

	t.Run("guest >5MB payload too large", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		recID := uuid.New()
		token := "guest-tok"

		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "is_guest", "ownership_token"}).
				AddRow(recID, true, token))

		mock.ExpectQuery(`SELECT count\(\*\) FROM "recording_attachments"`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

		_, err := svc.AttachNewDocumentToRecording(
			context.Background(),
			recID,
			strings.NewReader("big"),
			"deck.pdf",
			6*1024*1024,
			"application/pdf",
			dtos.AttachNewDocumentRequest{OwnershipToken: token},
		)
		if !errors.Is(err, constants.ErrPayloadTooLarge) {
			t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
		}
	})
}

func TestService_LinkExistingDocumentToRecording_CrossWorkspaceForbidden(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	userID := uuid.New()
	wsA := uuid.New()
	wsB := uuid.New()
	recID := uuid.New()
	docID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "item_type"}).
			AddRow(recID, wsA, constants.RecordingItemTypeRecording))

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
		WithArgs(docID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "item_type"}).
			AddRow(docID, wsB, constants.RecordingItemTypeDocument))

	_, err := svc.LinkExistingDocumentToRecording(ctx, recID, docID)
	if !errors.Is(err, constants.ErrForbidden) {
		t.Fatalf("expected ErrForbidden on cross-workspace link, got %v", err)
	}
}

func TestService_DeleteRecording_DeletesDocumentS3Source(t *testing.T) {
	svc, mock, storage, _ := setupRecordingTestService(t)
	userID := uuid.New()
	docID := uuid.New()
	sourceKey := "documents/" + docID.String() + "/spec.pdf"
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
		WithArgs(docID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "item_type", "source_media_url"}).
			AddRow(docID, userID, constants.RecordingItemTypeDocument, &sourceKey))

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET "deleted_at"=\$1 WHERE id = \$2`).
		WithArgs(sqlmock.AnyArg(), docID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := svc.DeleteRecording(ctx, docID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(storage.deletedKeys) != 1 || storage.deletedKeys[0] != sourceKey {
		t.Fatalf("expected S3 source_media_url %q deleted, got %v", sourceKey, storage.deletedKeys)
	}
}

func TestService_GetDocumentDownloadURL_Success(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	userID := uuid.New()
	docID := uuid.New()
	sourceKey := "documents/" + docID.String() + "/spec.pdf"
	mimeType := "application/pdf"
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
		WithArgs(docID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "item_type", "original_filename", "mime_type", "source_media_url"}).
			AddRow(docID, userID, constants.RecordingItemTypeDocument, "spec.pdf", &mimeType, &sourceKey))

	resp, err := svc.GetDocumentDownloadURL(ctx, docID, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.DownloadURL == "" || resp.OriginalFilename != "spec.pdf" {
		t.Fatalf("unexpected download response: %+v", resp)
	}
}

func TestService_ChatStream_IncludesAttachedDocumentChunks(t *testing.T) {
	svc, mock, mockLLM, _ := setupChatTestService(t)
	recID := uuid.New()
	docID := uuid.New()
	ownershipToken := "secret-token"
	ctx := context.Background()

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1 AND "recordings"\."deleted_at" IS NULL.*LIMIT \$2`).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "ownership_token"}).
			AddRow(recID, ownershipToken))

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "chat_messages"`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
	mock.ExpectCommit()

	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND is_active = TRUE.*`).
		WithArgs(recID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	// Attachment lookup returns 1 linked document
	mock.ExpectQuery(`SELECT .* FROM "recording_attachments" JOIN recordings`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "document_id", "created_at"}).
			AddRow(uuid.New(), recID, docID, time.Now().UTC()))
	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE "recordings"\."id" = \$1`).
		WithArgs(docID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "item_type"}).
			AddRow(docID, "Architecture Spec", constants.RecordingItemTypeDocument))

	// Vector search across recording + attached document returns a chunk from the attached document
	chunkID := uuid.New()
	mock.ExpectQuery(`SELECT .* FROM "transcript_chunks" WHERE recording_id IN \(\$1,\$2\).*`).
		WithArgs(recID, docID, sqlmock.AnyArg(), 5).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "chunk_index", "content", "start_time", "end_time"}).
			AddRow(chunkID, docID, 0, "PostgreSQL 16 with pgvector is required.", 0.0, 0.0))

	var capturedUserPrompt string
	mockLLM.StreamChatResponseFunc = func(ctx context.Context, systemPrompt string, messages []dtos.ChatMessageInput, opts dtos.ChatOptions) (<-chan dtos.StreamChunk, error) {
		if len(messages) > 0 {
			capturedUserPrompt = messages[len(messages)-1].Content
		}
		out := make(chan dtos.StreamChunk, 1)
		out <- dtos.StreamChunk{Content: "PostgreSQL 16 is required."}
		close(out)
		return out, nil
	}

	_, err := svc.InitiateRecordingChatStream(ctx, recID, ownershipToken, dtos.RecordingChatRequest{
		Message: "What database version is required?",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(capturedUserPrompt, "[Attachment: Architecture Spec]") || !strings.Contains(capturedUserPrompt, "PostgreSQL 16 with pgvector is required.") {
		t.Fatalf("expected attached document chunk in prompt, got: %s", capturedUserPrompt)
	}
}

func TestService_ListDocuments_ForcesItemTypeDocument(t *testing.T) {
	svc, mock, _, _ := setupRecordingTestService(t)
	userID := uuid.New()
	wsID := uuid.New()
	docID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})
	ctx = ctxmeta.WithWorkspaceID(ctx, wsID)

	mock.ExpectQuery(`SELECT \* FROM "workspace_members" WHERE \(workspace_id = \$1 AND user_id = \$2\) AND "workspace_members"\."deleted_at" IS NULL.*LIMIT \$3`).
		WithArgs(wsID, userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "user_id", "role"}).
			AddRow(uuid.New(), wsID, userID, string(constants.WorkspaceRoleMember)))

	mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings" WHERE user_id = \$1 AND item_type = \$2 AND \(\(workspace_id = \$3 OR workspace_id IS NULL\)\) AND "recordings"\."deleted_at" IS NULL`).
		WithArgs(userID, constants.RecordingItemTypeDocument, wsID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE user_id = \$1 AND item_type = \$2 AND \(\(workspace_id = \$3 OR workspace_id IS NULL\)\) AND "recordings"\."deleted_at" IS NULL ORDER BY created_at DESC LIMIT \$4`).
		WithArgs(userID, constants.RecordingItemTypeDocument, wsID, 20).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title", "item_type"}).
			AddRow(docID, "Product Spec.pdf", constants.RecordingItemTypeDocument))

	// Even if caller passes ItemType = RECORDING, ListDocuments must force DOCUMENT.
	resp, err := svc.ListDocuments(ctx, dtos.RecordingFilterQuery{
		ItemType: constants.RecordingItemTypeRecording,
		Limit:    20,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Pagination.TotalItems != 1 || len(resp.Items) != 1 || resp.Items[0].ID != docID.String() {
		t.Fatalf("unexpected ListDocuments response: %+v", resp)
	}
}

func TestService_DedicatedDocumentEndpoints_RejectRecordingID(t *testing.T) {
	userID := uuid.New()
	recID := uuid.New()
	ctx := ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID})

	expectRecordingRow := func(mock sqlmock.Sqlmock) {
		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "item_type"}).
				AddRow(recID, userID, constants.RecordingItemTypeRecording))
	}

	t.Run("GetDocumentDetail returns ErrNotFound for RECORDING", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		expectRecordingRow(mock)
		_, err := svc.GetDocumentDetail(ctx, recID, "")
		if !errors.Is(err, constants.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("DeleteDocument returns ErrNotFound for RECORDING", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		expectRecordingRow(mock)
		err := svc.DeleteDocument(ctx, recID)
		if !errors.Is(err, constants.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("GetDocumentProgress returns ErrNotFound for RECORDING", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		expectRecordingRow(mock)
		_, _, _, err := svc.GetDocumentProgress(ctx, recID, "")
		if !errors.Is(err, constants.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("RetryDocument returns ErrNotFound for RECORDING", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		expectRecordingRow(mock)
		_, err := svc.RetryDocument(ctx, recID, "")
		if !errors.Is(err, constants.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("MoveDocumentFolder returns ErrNotFound for RECORDING", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		expectRecordingRow(mock)
		err := svc.MoveDocumentFolder(ctx, recID, dtos.MoveRecordingRequest{})
		if !errors.Is(err, constants.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("InitiateDocumentChatStream returns ErrNotFound for RECORDING", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		expectRecordingRow(mock)
		_, err := svc.InitiateDocumentChatStream(ctx, recID, "", dtos.RecordingChatRequest{Message: "hello"})
		if !errors.Is(err, constants.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("CreateDocumentShareLink returns ErrNotFound for RECORDING", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		expectRecordingRow(mock)
		enabled := true
		_, err := svc.CreateDocumentShareLink(ctx, recID, dtos.ShareToggleRequest{IsShareEnabled: &enabled})
		if !errors.Is(err, constants.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("RegenerateDocumentSummary returns ErrNotFound for RECORDING", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		expectRecordingRow(mock)
		_, err := svc.RegenerateDocumentSummary(ctx, recID, "", dtos.RegenerateSummaryRequest{})
		if !errors.Is(err, constants.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("RetryDocument rejects read-only share token with ErrForbidden", func(t *testing.T) {
		svc, mock, _, _ := setupRecordingTestService(t)
		docID := uuid.New()
		shareToken := "public-share-token"
		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
			WithArgs(docID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "item_type", "is_share_enabled", "share_token"}).
				AddRow(docID, userID, constants.RecordingItemTypeDocument, true, shareToken))

		_, err := svc.RetryDocument(context.Background(), docID, shareToken)
		if !errors.Is(err, constants.ErrForbidden) {
			t.Fatalf("expected ErrForbidden for share token on RetryDocument, got %v", err)
		}
	})
}
