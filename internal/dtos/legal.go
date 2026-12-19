package dtos

import (
	"strings"
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/google/uuid"
)

// LegalDocumentResponse represents a legal document returned by public and admin endpoints.
type LegalDocumentResponse struct {
	ID              uuid.UUID `json:"id"`
	DocType         string    `json:"doc_type"`
	Title           string    `json:"title"`
	ContentMarkdown string    `json:"content_markdown"`
	Version         string    `json:"version"`
	IsPublished     bool      `json:"is_published"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// UpdateLegalDocumentRequest defines the payload for creating or updating a legal document.
type UpdateLegalDocumentRequest struct {
	Title           string `json:"title"`
	ContentMarkdown string `json:"content_markdown"`
	Version         string `json:"version"`
	IsPublished     *bool  `json:"is_published"`
}

// Validate normalizes and validates UpdateLegalDocumentRequest fields.
func (r *UpdateLegalDocumentRequest) Validate() error {
	r.Title = strings.TrimSpace(r.Title)
	r.ContentMarkdown = strings.TrimSpace(r.ContentMarkdown)
	r.Version = strings.TrimSpace(r.Version)

	return validation.ValidateStruct(r,
		validation.Field(&r.Title, validation.Required, validation.Length(1, 255)),
		validation.Field(&r.ContentMarkdown, validation.Required),
		validation.Field(&r.Version, validation.Required, validation.Length(1, 32)),
		validation.Field(&r.IsPublished, validation.NotNil),
	)
}
