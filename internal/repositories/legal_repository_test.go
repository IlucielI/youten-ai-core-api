package repositories

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/models"
)

func TestRepositories_LegalDocuments(t *testing.T) {
	ctx := context.Background()

	t.Run("FindPublishedLegalDocumentByType success", func(t *testing.T) {
		repo, mock, cleanup := setupTestAdminRepo(t)
		defer cleanup()

		docID := uuid.New()
		now := time.Now()

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "legal_documents" WHERE (doc_type = $1 AND is_published = TRUE) AND "legal_documents"."deleted_at" IS NULL ORDER BY "legal_documents"."id" LIMIT $2`)).
			WithArgs(constants.LegalDocTypePrivacyPolicy, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "doc_type", "title", "content_markdown", "version", "is_published", "created_at", "updated_at"}).
				AddRow(docID, constants.LegalDocTypePrivacyPolicy, "Privacy Policy", "# Privacy", "1.0", true, now, now))

		doc, err := repo.FindPublishedLegalDocumentByType(ctx, constants.LegalDocTypePrivacyPolicy)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if doc.ID != docID || doc.DocType != constants.LegalDocTypePrivacyPolicy {
			t.Errorf("unexpected document returned: %+v", doc)
		}
	})

	t.Run("FindPublishedLegalDocumentByType not found", func(t *testing.T) {
		repo, mock, cleanup := setupTestAdminRepo(t)
		defer cleanup()

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "legal_documents" WHERE (doc_type = $1 AND is_published = TRUE) AND "legal_documents"."deleted_at" IS NULL ORDER BY "legal_documents"."id" LIMIT $2`)).
			WithArgs(constants.LegalDocTypeTermsOfService, 1).
			WillReturnError(gorm.ErrRecordNotFound)

		_, err := repo.FindPublishedLegalDocumentByType(ctx, constants.LegalDocTypeTermsOfService)
		if err != gorm.ErrRecordNotFound {
			t.Fatalf("expected gorm.ErrRecordNotFound, got %v", err)
		}
	})

	t.Run("FindLegalDocumentByType success", func(t *testing.T) {
		repo, mock, cleanup := setupTestAdminRepo(t)
		defer cleanup()

		docID := uuid.New()
		now := time.Now()

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "legal_documents" WHERE doc_type = $1 AND "legal_documents"."deleted_at" IS NULL ORDER BY "legal_documents"."id" LIMIT $2`)).
			WithArgs(constants.LegalDocTypeTermsOfService, 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "doc_type", "title", "content_markdown", "version", "is_published", "created_at", "updated_at"}).
				AddRow(docID, constants.LegalDocTypeTermsOfService, "Terms of Service", "# Terms", "1.0", false, now, now))

		doc, err := repo.FindLegalDocumentByType(ctx, constants.LegalDocTypeTermsOfService)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if doc.IsPublished {
			t.Errorf("expected IsPublished to be false")
		}
	})

	t.Run("ListLegalDocuments success", func(t *testing.T) {
		repo, mock, cleanup := setupTestAdminRepo(t)
		defer cleanup()

		now := time.Now()
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "legal_documents" WHERE "legal_documents"."deleted_at" IS NULL ORDER BY doc_type ASC`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "doc_type", "title", "content_markdown", "version", "is_published", "created_at", "updated_at"}).
				AddRow(uuid.New(), constants.LegalDocTypePrivacyPolicy, "Privacy Policy", "# Privacy", "1.0", true, now, now).
				AddRow(uuid.New(), constants.LegalDocTypeTermsOfService, "Terms of Service", "# Terms", "1.0", true, now, now))

		docs, err := repo.ListLegalDocuments(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(docs) != 2 {
			t.Fatalf("expected 2 documents, got %d", len(docs))
		}
	})

	t.Run("UpsertLegalDocument success", func(t *testing.T) {
		repo, mock, cleanup := setupTestAdminRepo(t)
		defer cleanup()

		adminID := uuid.New()
		doc := &models.LegalDocument{
			DocType:         constants.LegalDocTypePrivacyPolicy,
			Title:           "Privacy Policy",
			ContentMarkdown: "# Updated Privacy Policy",
			Version:         "1.1",
			IsPublished:     true,
			UpdatedBy:       &adminID,
		}

		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "legal_documents"`).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uuid.New(), time.Now(), time.Now()))
		mock.ExpectCommit()

		if err := repo.UpsertLegalDocument(ctx, doc); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
