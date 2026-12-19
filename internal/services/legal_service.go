package services

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/queue"
)

func toLegalDocumentResponse(doc *models.LegalDocument) *dtos.LegalDocumentResponse {
	if doc == nil {
		return nil
	}
	return &dtos.LegalDocumentResponse{
		ID:              doc.ID,
		DocType:         doc.DocType,
		Title:           doc.Title,
		ContentMarkdown: doc.ContentMarkdown,
		Version:         doc.Version,
		IsPublished:     doc.IsPublished,
		UpdatedAt:       doc.UpdatedAt,
	}
}

// GetPublicLegalDocument retrieves a published legal document by type or alias.
func (s *Service) GetPublicLegalDocument(ctx context.Context, rawType string) (*dtos.LegalDocumentResponse, error) {
	docType, ok := constants.NormalizeLegalDocType(rawType)
	if !ok {
		return nil, constants.ErrInvalidLegalDocType
	}

	doc, err := s.repo.FindPublishedLegalDocumentByType(ctx, docType)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrLegalDocumentNotFound
		}
		return nil, s.wrapError(ctx, err)
	}

	return toLegalDocumentResponse(doc), nil
}

// AdminListLegalDocuments lists all managed legal documents regardless of publication status.
func (s *Service) AdminListLegalDocuments(ctx context.Context) ([]dtos.LegalDocumentResponse, error) {
	docs, err := s.repo.ListLegalDocuments(ctx)
	if err != nil {
		return nil, s.wrapError(ctx, err)
	}

	items := make([]dtos.LegalDocumentResponse, 0, len(docs))
	for i := range docs {
		items = append(items, *toLegalDocumentResponse(&docs[i]))
	}
	return items, nil
}

// AdminUpdateLegalDocument creates or updates a legal document and records an admin audit entry.
func (s *Service) AdminUpdateLegalDocument(ctx context.Context, meta dtos.AdminActionMeta, rawType string, req dtos.UpdateLegalDocumentRequest) (*dtos.LegalDocumentResponse, error) {
	docType, ok := constants.NormalizeLegalDocType(rawType)
	if !ok {
		return nil, constants.ErrInvalidLegalDocType
	}

	if err := req.Validate(); err != nil {
		return nil, constants.ErrBadRequest.WithMessage(err.Error())
	}

	doc := &models.LegalDocument{
		DocType:         docType,
		Title:           req.Title,
		ContentMarkdown: req.ContentMarkdown,
		Version:         req.Version,
		IsPublished:     *req.IsPublished,
		UpdatedBy:       meta.AdminIDPtr(),
	}

	if err := s.repo.UpsertLegalDocument(ctx, doc); err != nil {
		return nil, s.wrapError(ctx, err)
	}

	persisted, err := s.repo.FindLegalDocumentByType(ctx, docType)
	if err == nil && persisted != nil {
		doc = persisted
	}

	entityID := doc.ID.String()
	s.emitAdminAuditLog(ctx, queue.AdminAuditPayload{
		AdminID:  meta.AdminIDPtr(),
		Action:   constants.AuditActionLegalDocumentUpdate,
		Entity:   constants.AuditEntityLegalDocument,
		EntityID: &entityID,
		Payload: map[string]any{
			"doc_type":     doc.DocType,
			"title":        doc.Title,
			"version":      doc.Version,
			"is_published": doc.IsPublished,
		},
		IPAddress: meta.IPPtr(),
		UserAgent: meta.UAPtr(),
	})

	return toLegalDocumentResponse(doc), nil
}
