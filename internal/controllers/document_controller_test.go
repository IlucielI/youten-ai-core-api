package controllers

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/pkg/ctxmeta"
)

func TestDocumentController_UploadDocument(t *testing.T) {
	t.Run("201 created", func(t *testing.T) {
		ctrl, mock, _, cleanup := setupRecordingTestControllers(t)
		defer cleanup()
		userID := uuid.New()
		wsID := uuid.New()

		mock.ExpectQuery(`SELECT \* FROM "workspace_members"`).
			WithArgs(wsID, userID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "user_id", "role"}).
				AddRow(uuid.New(), wsID, userID, string(constants.WorkspaceRoleOwner)))
		mock.ExpectQuery(`SELECT count\(\*\) FROM "recordings"`).
			WithArgs(wsID, constants.RecordingItemTypeDocument).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "recordings"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).
				AddRow(uuid.New(), time.Now().UTC(), time.Now().UTC()))
		mock.ExpectCommit()

		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, _ := writer.CreateFormFile("file", "notes.md")
		_, _ = part.Write([]byte("# Meeting Notes"))
		_ = writer.Close()

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest(http.MethodPost, "/v1/documents/upload", &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		reqCtx := ctxmeta.WithAuthUser(req.Context(), ctxmeta.AuthUser{UserID: userID})
		reqCtx = ctxmeta.WithWorkspaceID(reqCtx, wsID)
		c.Request = req.WithContext(reqCtx)

		ctrl.UploadDocument(c)

		if w.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("400 missing file", func(t *testing.T) {
		ctrl, _, _, cleanup := setupRecordingTestControllers(t)
		defer cleanup()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/documents/upload", nil)

		ctrl.UploadDocument(c)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})
}

func TestDocumentController_AttachmentsAndDownload(t *testing.T) {
	t.Run("list attachments 200", func(t *testing.T) {
		ctrl, mock, _, cleanup := setupRecordingTestControllers(t)
		defer cleanup()
		userID := uuid.New()
		recID := uuid.New()
		docID := uuid.New()

		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).AddRow(recID, userID))
		mock.ExpectQuery(`SELECT .* FROM "recording_attachments" JOIN recordings`).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "document_id", "created_at"}).
				AddRow(uuid.New(), recID, docID, time.Now().UTC()))
		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE "recordings"\."id" = \$1`).
			WithArgs(docID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "title", "item_type"}).
				AddRow(docID, "Slides.pdf", constants.RecordingItemTypeDocument))

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: recID.String()}}
		req := httptest.NewRequest(http.MethodGet, "/v1/recordings/"+recID.String()+"/attachments", nil)
		c.Request = req.WithContext(ctxmeta.WithAuthUser(req.Context(), ctxmeta.AuthUser{UserID: userID}))

		ctrl.ListRecordingAttachments(c)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("link existing document 201", func(t *testing.T) {
		ctrl, mock, _, cleanup := setupRecordingTestControllers(t)
		defer cleanup()
		userID := uuid.New()
		wsID := uuid.New()
		recID := uuid.New()
		docID := uuid.New()

		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "item_type"}).
				AddRow(recID, wsID, constants.RecordingItemTypeRecording))
		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
			WithArgs(docID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "item_type", "title"}).
				AddRow(docID, wsID, constants.RecordingItemTypeDocument, "Doc.pdf"))
		mock.ExpectQuery(`SELECT \* FROM "workspace_members"`).
			WithArgs(wsID, userID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "user_id", "role"}).
				AddRow(uuid.New(), wsID, userID, string(constants.WorkspaceRoleOwner)))
		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "recording_attachments" .* ON CONFLICT`).
			WillReturnRows(sqlmock.NewRows([]string{"id"}))
		mock.ExpectCommit()

		payload, _ := json.Marshal(map[string]string{"document_id": docID.String()})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: recID.String()}}
		req := httptest.NewRequest(http.MethodPost, "/v1/recordings/"+recID.String()+"/attachments/link", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		c.Request = req.WithContext(ctxmeta.WithAuthUser(req.Context(), ctxmeta.AuthUser{UserID: userID}))

		ctrl.LinkExistingDocumentToRecording(c)
		if w.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("detach document 200", func(t *testing.T) {
		ctrl, mock, _, cleanup := setupRecordingTestControllers(t)
		defer cleanup()
		userID := uuid.New()
		recID := uuid.New()
		docID := uuid.New()

		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
			WithArgs(recID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).AddRow(recID, userID))
		mock.ExpectBegin()
		mock.ExpectExec(`DELETE FROM "recording_attachments" WHERE recording_id = \$1 AND document_id = \$2`).
			WithArgs(recID, docID).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: recID.String()}, {Key: "docId", Value: docID.String()}}
		req := httptest.NewRequest(http.MethodDelete, "/v1/recordings/"+recID.String()+"/attachments/"+docID.String(), nil)
		c.Request = req.WithContext(ctxmeta.WithAuthUser(req.Context(), ctxmeta.AuthUser{UserID: userID}))

		ctrl.DetachDocumentFromRecording(c)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("get document download url 200", func(t *testing.T) {
		ctrl, mock, _, cleanup := setupRecordingTestControllers(t)
		defer cleanup()
		userID := uuid.New()
		docID := uuid.New()
		key := "documents/" + docID.String() + "/spec.pdf"

		mock.ExpectQuery(`SELECT \* FROM "recordings" WHERE id = \$1`).
			WithArgs(docID, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "item_type", "original_filename", "source_media_url"}).
				AddRow(docID, userID, constants.RecordingItemTypeDocument, "spec.pdf", &key))

		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: docID.String()}}
		req := httptest.NewRequest(http.MethodGet, "/v1/documents/"+docID.String()+"/download", nil)
		c.Request = req.WithContext(ctxmeta.WithAuthUser(req.Context(), ctxmeta.AuthUser{UserID: userID}))

		ctrl.GetDocumentDownloadURL(c)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
	})
}
