package models

import (
	"time"

	"github.com/google/uuid"
)

// RecordingAttachment links a supporting document item to a parent recording for AI context.
type RecordingAttachment struct {
	ID          uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	RecordingID uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:uidx_recording_attachments_rec_doc;index:idx_recording_attachments_recording_id" json:"recording_id"`
	Recording   *Recording `gorm:"foreignKey:RecordingID;constraint:OnDelete:CASCADE" json:"recording,omitempty"`
	DocumentID  uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:uidx_recording_attachments_rec_doc;index:idx_recording_attachments_document_id" json:"document_id"`
	Document    *Recording `gorm:"foreignKey:DocumentID;constraint:OnDelete:CASCADE" json:"document,omitempty"`
	CreatedAt   time.Time  `gorm:"not null;default:now()" json:"created_at"`
}

// TableName returns the table name for GORM.
func (RecordingAttachment) TableName() string {
	return "recording_attachments"
}
