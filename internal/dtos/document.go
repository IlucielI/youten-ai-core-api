package dtos

import (
	"path/filepath"
	"strings"
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"

	"code-base-golang/internal/constants"
)

// SupportedDocumentExtensions enumerates allowed document file extensions.
var SupportedDocumentExtensions = map[string]string{
	".pdf":  "application/pdf",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".txt":  "text/plain",
	".md":   "text/markdown",
}

// SupportedDocumentMIMETypes enumerates allowed document Content-Type headers.
var SupportedDocumentMIMETypes = map[string]bool{
	"application/pdf": true,
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": true,
	"text/plain":               true,
	"text/markdown":            true,
	"text/x-markdown":          true,
	"application/octet-stream": true,
}

// IsValidDocumentMIME checks whether a Content-Type and filename match supported document formats.
func IsValidDocumentMIME(contentType, filename string) bool {
	ext := strings.ToLower(filepath.Ext(filename))
	if _, ok := SupportedDocumentExtensions[ext]; !ok {
		return false
	}

	cleanMIME := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if cleanMIME == "" {
		return true
	}

	return SupportedDocumentMIMETypes[cleanMIME]
}

// ResolveDocumentMIMEType returns the canonical MIME type for a validated document file.
func ResolveDocumentMIMEType(contentType, filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	if canonical, ok := SupportedDocumentExtensions[ext]; ok {
		cleanMIME := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
		if cleanMIME != "" && cleanMIME != "application/octet-stream" && SupportedDocumentMIMETypes[cleanMIME] {
			return cleanMIME
		}
		return canonical
	}
	return "application/octet-stream"
}

// UploadDocumentRequest carries optional metadata for uploading a standalone document.
type UploadDocumentRequest struct {
	FolderID         *string `form:"folder_id" json:"folder_id"`
	Title            string  `form:"title" json:"title"`
	SelectedTemplate string  `form:"selected_template" json:"selected_template"`
	OutputLanguage   string  `form:"output_language" json:"output_language"`
}

// SetDefaults populates default template and output language values when omitted.
func (r *UploadDocumentRequest) SetDefaults() {
	if strings.TrimSpace(r.SelectedTemplate) == "" {
		r.SelectedTemplate = constants.TemplateKeyGeneral
	}
	if strings.TrimSpace(r.OutputLanguage) == "" {
		r.OutputLanguage = constants.LanguageAuto
	}
}

// Validate validates document upload metadata.
func (r UploadDocumentRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.FolderID, validation.NilOrNotEmpty, is.UUIDv4),
		validation.Field(&r.Title, validation.Length(0, 255)),
		validation.Field(&r.SelectedTemplate, validation.Length(0, 100)),
		validation.Field(&r.OutputLanguage, validation.Length(0, 50)),
	)
}

// DocumentUploadResponse represents the response returned after uploading a standalone document.
type DocumentUploadResponse struct {
	ID               string    `json:"id"`
	WorkspaceID      *string   `json:"workspace_id,omitempty"`
	FolderID         *string   `json:"folder_id,omitempty"`
	Title            string    `json:"title"`
	OriginalFilename string    `json:"original_filename"`
	ItemType         string    `json:"item_type"`
	MimeType         *string   `json:"mime_type,omitempty"`
	FileSizeBytes    int64     `json:"file_size_bytes"`
	Status           string    `json:"status"`
	SelectedTemplate string    `json:"selected_template"`
	OutputLanguage   string    `json:"output_language"`
	IsGuest          bool      `json:"is_guest"`
	OwnershipToken   *string   `json:"ownership_token,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

// AttachNewDocumentRequest carries optional metadata when attaching a new document to a recording.
type AttachNewDocumentRequest struct {
	Title          string `form:"title" json:"title"`
	OutputLanguage string `form:"output_language" json:"output_language"`
	OwnershipToken string `form:"ownership_token" json:"ownership_token"`
}

// SetDefaults populates default output language when omitted.
func (r *AttachNewDocumentRequest) SetDefaults() {
	if strings.TrimSpace(r.OutputLanguage) == "" {
		r.OutputLanguage = constants.LanguageAuto
	}
}

// Validate validates attachment upload metadata.
func (r AttachNewDocumentRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.Title, validation.Length(0, 255)),
		validation.Field(&r.OutputLanguage, validation.Length(0, 50)),
	)
}

// LinkExistingDocumentRequest carries the target document ID to attach to a recording.
type LinkExistingDocumentRequest struct {
	DocumentID string `json:"document_id"`
}

// Validate validates the document_id UUID.
func (r LinkExistingDocumentRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.DocumentID, validation.Required, is.UUIDv4),
	)
}

// RecordingAttachmentItem represents a linked document attachment on a recording.
type RecordingAttachmentItem struct {
	ID               string    `json:"id"`
	RecordingID      string    `json:"recording_id"`
	DocumentID       string    `json:"document_id"`
	Title            string    `json:"title"`
	OriginalFilename string    `json:"original_filename"`
	MimeType         *string   `json:"mime_type,omitempty"`
	FileSizeBytes    int64     `json:"file_size_bytes"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"created_at"`
}

// RecordingAttachmentListResponse wraps the list of attachments for a recording.
type RecordingAttachmentListResponse struct {
	Items []RecordingAttachmentItem `json:"items"`
}

// DocumentDownloadResponse returns a presigned download URL for a document.
type DocumentDownloadResponse struct {
	DocumentID       string  `json:"document_id"`
	DownloadURL      string  `json:"download_url"`
	OriginalFilename string  `json:"original_filename"`
	MimeType         *string `json:"mime_type,omitempty"`
}
