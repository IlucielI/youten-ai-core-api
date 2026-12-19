package models

import (
	"github.com/google/uuid"
)

// LegalDocument represents a managed platform legal document such as Privacy Policy or Terms of Service.
type LegalDocument struct {
	BaseModel
	DocType         string     `gorm:"type:varchar(50);not null;uniqueIndex" json:"doc_type"`
	Title           string     `gorm:"type:varchar(255);not null" json:"title"`
	ContentMarkdown string     `gorm:"type:text;not null" json:"content_markdown"`
	Version         string     `gorm:"type:varchar(32);not null;default:'1.0'" json:"version"`
	IsPublished     bool       `gorm:"not null;default:true" json:"is_published"`
	UpdatedBy       *uuid.UUID `gorm:"type:uuid" json:"updated_by,omitempty"`
}

// TableName returns the database table name for LegalDocument.
func (LegalDocument) TableName() string {
	return "legal_documents"
}
