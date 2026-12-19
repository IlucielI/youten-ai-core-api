package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
)

func TestService_LegalDocuments(t *testing.T) {
	ctx := context.Background()

	t.Run("GetPublicLegalDocument resolves alias and returns published document", func(t *testing.T) {
		svc, mock, cleanup := setupAdminServiceMock(t)
		defer cleanup()

		docID := uuid.New()
		now := time.Now()

		mock.ExpectQuery(`SELECT \* FROM "legal_documents"`).
			WithArgs(constants.LegalDocTypePrivacyPolicy, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "doc_type", "title", "content_markdown", "version", "is_published", "updated_at"}).
				AddRow(docID, constants.LegalDocTypePrivacyPolicy, "Privacy Policy", "# Privacy", "1.0", true, now))

		resp, err := svc.GetPublicLegalDocument(ctx, "privacy")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.DocType != constants.LegalDocTypePrivacyPolicy || resp.Title != "Privacy Policy" {
			t.Errorf("unexpected response: %+v", resp)
		}
	})

	t.Run("GetPublicLegalDocument rejects invalid type", func(t *testing.T) {
		svc, _, cleanup := setupAdminServiceMock(t)
		defer cleanup()

		_, err := svc.GetPublicLegalDocument(ctx, "cookie_policy")
		if !errors.Is(err, constants.ErrInvalidLegalDocType) {
			t.Fatalf("expected ErrInvalidLegalDocType, got %v", err)
		}
	})

	t.Run("GetPublicLegalDocument returns not found when missing or unpublished", func(t *testing.T) {
		svc, mock, cleanup := setupAdminServiceMock(t)
		defer cleanup()

		mock.ExpectQuery(`SELECT \* FROM "legal_documents"`).
			WithArgs(constants.LegalDocTypeTermsOfService, 1).
			WillReturnError(gorm.ErrRecordNotFound)

		_, err := svc.GetPublicLegalDocument(ctx, "terms")
		if !errors.Is(err, constants.ErrLegalDocumentNotFound) {
			t.Fatalf("expected ErrLegalDocumentNotFound, got %v", err)
		}
	})

	t.Run("AdminListLegalDocuments returns all documents", func(t *testing.T) {
		svc, mock, cleanup := setupAdminServiceMock(t)
		defer cleanup()

		now := time.Now()
		mock.ExpectQuery(`SELECT \* FROM "legal_documents"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "doc_type", "title", "content_markdown", "version", "is_published", "updated_at"}).
				AddRow(uuid.New(), constants.LegalDocTypePrivacyPolicy, "Privacy Policy", "# Privacy", "1.0", true, now).
				AddRow(uuid.New(), constants.LegalDocTypeTermsOfService, "Terms of Service", "# Terms", "1.0", false, now))

		items, err := svc.AdminListLegalDocuments(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(items) != 2 {
			t.Fatalf("expected 2 items, got %d", len(items))
		}
	})

	t.Run("AdminUpdateLegalDocument updates document and emits audit log", func(t *testing.T) {
		svc, mock, cleanup := setupAdminServiceMock(t)
		defer cleanup()

		adminID := uuid.New()
		docID := uuid.New()
		now := time.Now()
		published := true

		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "legal_documents"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(docID, now, now))
		mock.ExpectCommit()

		mock.ExpectQuery(`SELECT \* FROM "legal_documents"`).
			WithArgs(constants.LegalDocTypeTermsOfService, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "doc_type", "title", "content_markdown", "version", "is_published", "updated_by", "updated_at"}).
				AddRow(docID, constants.LegalDocTypeTermsOfService, "Terms of Service", "# Updated Terms", "1.1", true, adminID, now))

		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "admin_audit_logs"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), now))
		mock.ExpectCommit()

		meta := dtos.AdminActionMeta{
			AdminID:   adminID,
			IPAddress: "127.0.0.1",
			UserAgent: "test-agent",
		}
		req := dtos.UpdateLegalDocumentRequest{
			Title:           "Terms of Service",
			ContentMarkdown: "# Updated Terms",
			Version:         "1.1",
			IsPublished:     &published,
		}

		resp, err := svc.AdminUpdateLegalDocument(ctx, meta, "terms", req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.DocType != constants.LegalDocTypeTermsOfService || resp.Version != "1.1" {
			t.Errorf("unexpected response: %+v", resp)
		}
	})

	t.Run("AdminUpdateLegalDocument rejects invalid type", func(t *testing.T) {
		svc, _, cleanup := setupAdminServiceMock(t)
		defer cleanup()

		published := true
		_, err := svc.AdminUpdateLegalDocument(ctx, dtos.AdminActionMeta{}, "unknown", dtos.UpdateLegalDocumentRequest{
			Title:           "Title",
			ContentMarkdown: "Body",
			Version:         "1.0",
			IsPublished:     &published,
		})
		if !errors.Is(err, constants.ErrInvalidLegalDocType) {
			t.Fatalf("expected ErrInvalidLegalDocType, got %v", err)
		}
	})

	t.Run("AdminUpdateLegalDocument rejects invalid payload", func(t *testing.T) {
		svc, _, cleanup := setupAdminServiceMock(t)
		defer cleanup()

		_, err := svc.AdminUpdateLegalDocument(ctx, dtos.AdminActionMeta{}, "privacy", dtos.UpdateLegalDocumentRequest{})
		if err == nil {
			t.Fatalf("expected validation error, got nil")
		}
	})
}
