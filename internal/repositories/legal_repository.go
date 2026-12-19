package repositories

import (
	"context"

	"gorm.io/gorm/clause"

	"code-base-golang/internal/models"
)

// FindPublishedLegalDocumentByType retrieves a published legal document by its canonical doc_type.
func (r *Repositories) FindPublishedLegalDocumentByType(ctx context.Context, docType string) (*models.LegalDocument, error) {
	var doc models.LegalDocument
	if err := r.db.WithContext(ctx).
		Where("doc_type = ? AND is_published = TRUE", docType).
		First(&doc).Error; err != nil {
		return nil, err
	}
	return &doc, nil
}

// FindLegalDocumentByType retrieves a legal document by its canonical doc_type regardless of publication state.
func (r *Repositories) FindLegalDocumentByType(ctx context.Context, docType string) (*models.LegalDocument, error) {
	var doc models.LegalDocument
	if err := r.db.WithContext(ctx).
		Where("doc_type = ?", docType).
		First(&doc).Error; err != nil {
		return nil, err
	}
	return &doc, nil
}

// ListLegalDocuments retrieves all legal documents ordered by doc_type ascending.
func (r *Repositories) ListLegalDocuments(ctx context.Context) ([]models.LegalDocument, error) {
	var docs []models.LegalDocument
	if err := r.db.WithContext(ctx).
		Order("doc_type ASC").
		Find(&docs).Error; err != nil {
		return nil, err
	}
	return docs, nil
}

// UpsertLegalDocument creates or updates a legal document keyed by doc_type.
func (r *Repositories) UpsertLegalDocument(ctx context.Context, doc *models.LegalDocument) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "doc_type"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"title",
			"content_markdown",
			"version",
			"is_published",
			"updated_by",
			"updated_at",
			"deleted_at",
		}),
	}).Create(doc).Error
}
