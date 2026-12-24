package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/queue"
	"code-base-golang/internal/sse"
)

const defaultDocumentDownloadExpiry = 15 * time.Minute

type documentCreateParams struct {
	File             io.Reader
	Filename         string
	Size             int64
	ContentType      string
	MaxSizeMB        int
	Title            string
	SelectedTemplate string
	OutputLanguage   string
	BeforeUpload     func() error
	ConfigureRecord  func(doc *models.Recording)
	PersistErrorMsg  string
}

func (s *Service) prepareAndPersistDocument(ctx context.Context, params documentCreateParams) (*models.Recording, string, string, error) {
	safeFilename, resolvedMIME, err := validateDocumentFile(params.Filename, params.ContentType, params.Size, params.MaxSizeMB)
	if err != nil {
		return nil, "", "", err
	}

	if params.BeforeUpload != nil {
		if err := params.BeforeUpload(); err != nil {
			return nil, "", "", err
		}
	}

	docID := uuid.New()
	objectKey := fmt.Sprintf("documents/%s/%s", docID.String(), safeFilename)
	if err := s.uploadDocumentToStorage(ctx, objectKey, params.File, params.Size, resolvedMIME); err != nil {
		return nil, "", "", err
	}

	title := strings.TrimSpace(params.Title)
	if title == "" {
		title = strings.TrimSuffix(safeFilename, filepath.Ext(safeFilename))
	}
	template := strings.ToUpper(strings.TrimSpace(params.SelectedTemplate))
	if template == "" {
		template = constants.TemplateKeyGeneral
	}
	language := strings.TrimSpace(params.OutputLanguage)
	if language == "" {
		language = constants.LanguageAuto
	}

	now := time.Now().UTC()
	doc := models.Recording{
		BaseModel: models.BaseModel{
			ID:        docID,
			CreatedAt: now,
			UpdatedAt: now,
		},
		Title:            title,
		OriginalFilename: safeFilename,
		ItemType:         constants.RecordingItemTypeDocument,
		MimeType:         &resolvedMIME,
		FileSizeBytes:    params.Size,
		SourceMediaURL:   &objectKey,
		SourceType:       constants.RecordingSourceTypeDocument,
		Status:           models.RecordingStatusQueued,
		SelectedTemplate: template,
		OutputLanguage:   language,
		ConsentGiven:     true,
		ConsentVersion:   "1.0",
		ConsentAt:        &now,
	}

	if params.ConfigureRecord != nil {
		params.ConfigureRecord(&doc)
	}

	if err := s.repo.CreateRecording(ctx, &doc); err != nil {
		s.deleteStorageKeyBestEffort(ctx, doc.ID, objectKey, map[string]struct{}{})
		return nil, "", "", fmt.Errorf("%s: %w", params.PersistErrorMsg, err)
	}

	return &doc, objectKey, resolvedMIME, nil
}

// UploadDocument validates format, size, workspace RBAC, and workspace document quota,
// uploads the file to S3, creates a DOCUMENT recording item, and publishes TopicDocumentExtract.
func (s *Service) UploadDocument(
	ctx context.Context,
	file io.Reader,
	filename string,
	size int64,
	contentType string,
	req dtos.UploadDocumentRequest,
) (*dtos.DocumentUploadResponse, error) {
	isAuth := ctxmeta.IsAuthenticated(ctx)
	userID, hasUserID := ctxmeta.GetAuthUserID(ctx)
	if !isAuth || !hasUserID {
		return nil, constants.ErrUnauthorized
	}

	req.SetDefaults()

	wsID, err := s.resolveActiveWorkspaceID(ctx, userID)
	if err != nil {
		return nil, err
	}

	if err := s.requireWorkspaceEditRole(ctx, wsID, userID); err != nil {
		return nil, err
	}

	var folderID *uuid.UUID
	doc, objectKey, resolvedMIME, err := s.prepareAndPersistDocument(ctx, documentCreateParams{
		File:             file,
		Filename:         filename,
		Size:             size,
		ContentType:      contentType,
		MaxSizeMB:        s.effectiveMaxDocumentSizeMB(),
		Title:            req.Title,
		SelectedTemplate: req.SelectedTemplate,
		OutputLanguage:   req.OutputLanguage,
		PersistErrorMsg:  "failed to persist document",
		BeforeUpload: func() error {
			if err := s.checkWorkspaceDocumentQuota(ctx, wsID); err != nil {
				return err
			}
			resolvedFolderID, err := s.resolveValidatedFolderID(ctx, wsID, req.FolderID)
			if err != nil {
				return err
			}
			folderID = resolvedFolderID
			return nil
		},
		ConfigureRecord: func(d *models.Recording) {
			d.WorkspaceID = &wsID
			d.FolderID = folderID
			d.UserID = &userID
		},
	})
	if err != nil {
		return nil, err
	}

	if err := s.publishDocumentExtractEvent(ctx, doc, objectKey, resolvedMIME); err != nil {
		return nil, err
	}

	return toDocumentUploadResponse(doc), nil
}

// AttachNewDocumentToRecording uploads a new document and links it to a parent recording.
// Authenticated callers inherit the parent recording's workspace and folder; guests are limited to 1 attachment and MaxGuestDocumentSizeMB.
func (s *Service) AttachNewDocumentToRecording(
	ctx context.Context,
	recordingID uuid.UUID,
	file io.Reader,
	filename string,
	size int64,
	contentType string,
	req dtos.AttachNewDocumentRequest,
) (*dtos.RecordingAttachmentItem, error) {
	req.SetDefaults()

	parent, err := s.repo.FindRecordingByID(ctx, recordingID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup parent recording: %w", err)
	}

	maxSizeMB, authUserID, err := s.validateAttachmentUploadPolicy(ctx, parent, req.OwnershipToken)
	if err != nil {
		return nil, err
	}

	doc, objectKey, resolvedMIME, err := s.prepareAndPersistDocument(ctx, documentCreateParams{
		File:            file,
		Filename:        filename,
		Size:            size,
		ContentType:     contentType,
		MaxSizeMB:       maxSizeMB,
		Title:           req.Title,
		OutputLanguage:  req.OutputLanguage,
		PersistErrorMsg: "failed to persist attached document",
		ConfigureRecord: func(d *models.Recording) {
			if parent.IsGuest {
				d.IsGuest = true
				d.OwnershipToken = parent.OwnershipToken
				d.ExpiresAt = parent.ExpiresAt
				d.GuestIP = parent.GuestIP
				return
			}
			d.WorkspaceID = parent.WorkspaceID
			d.FolderID = parent.FolderID
			d.UserID = authUserID
			d.IsGuest = false
		},
	})
	if err != nil {
		return nil, err
	}

	if err := s.repo.CreateRecordingAttachment(ctx, parent.ID, doc.ID); err != nil {
		return nil, fmt.Errorf("failed to link document attachment: %w", err)
	}

	if err := s.publishDocumentExtractEvent(ctx, doc, objectKey, resolvedMIME); err != nil {
		return nil, err
	}

	return &dtos.RecordingAttachmentItem{
		ID:               doc.ID.String(),
		RecordingID:      parent.ID.String(),
		DocumentID:       doc.ID.String(),
		Title:            doc.Title,
		OriginalFilename: doc.OriginalFilename,
		MimeType:         doc.MimeType,
		FileSizeBytes:    doc.FileSizeBytes,
		Status:           doc.Status,
		CreatedAt:        doc.CreatedAt,
	}, nil
}

// LinkExistingDocumentToRecording links an existing workspace document to a parent recording in the same workspace.
func (s *Service) LinkExistingDocumentToRecording(
	ctx context.Context,
	recordingID uuid.UUID,
	documentID uuid.UUID,
) (*dtos.RecordingAttachmentItem, error) {
	isAuth := ctxmeta.IsAuthenticated(ctx)
	userID, hasUserID := ctxmeta.GetAuthUserID(ctx)
	if !isAuth || !hasUserID {
		return nil, constants.ErrUnauthorized
	}

	parent, err := s.repo.FindRecordingByID(ctx, recordingID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}

	doc, err := s.repo.FindRecordingByID(ctx, documentID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrNotFound.WithMessage("document not found")
		}
		return nil, fmt.Errorf("failed to lookup document: %w", err)
	}

	if doc.ItemType != constants.RecordingItemTypeDocument {
		return nil, constants.ErrBadRequest.WithMessage("target item is not a document")
	}

	if parent.ID == doc.ID {
		return nil, constants.ErrBadRequest.WithMessage("cannot link a document to itself")
	}

	if parent.WorkspaceID == nil || doc.WorkspaceID == nil || *parent.WorkspaceID != *doc.WorkspaceID {
		return nil, constants.ErrForbidden
	}

	if err := s.requireWorkspaceEditRole(ctx, *parent.WorkspaceID, userID); err != nil {
		return nil, err
	}

	if err := s.repo.CreateRecordingAttachment(ctx, parent.ID, doc.ID); err != nil {
		return nil, fmt.Errorf("failed to link document attachment: %w", err)
	}

	return &dtos.RecordingAttachmentItem{
		ID:               doc.ID.String(),
		RecordingID:      parent.ID.String(),
		DocumentID:       doc.ID.String(),
		Title:            doc.Title,
		OriginalFilename: doc.OriginalFilename,
		MimeType:         doc.MimeType,
		FileSizeBytes:    doc.FileSizeBytes,
		Status:           doc.Status,
		CreatedAt:        doc.CreatedAt,
	}, nil
}

// ListRecordingAttachments lists all documents attached to a recording after verifying read access.
func (s *Service) ListRecordingAttachments(
	ctx context.Context,
	recordingID uuid.UUID,
	ownershipToken string,
) (*dtos.RecordingAttachmentListResponse, error) {
	rec, err := s.repo.FindRecordingByID(ctx, recordingID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}

	if !s.authorizeRecordingOrWorkspaceRead(ctx, rec, ownershipToken) {
		return nil, constants.ErrForbidden
	}

	attachments, err := s.repo.ListRecordingAttachments(ctx, recordingID)
	if err != nil {
		return nil, fmt.Errorf("failed to list recording attachments: %w", err)
	}

	items := make([]dtos.RecordingAttachmentItem, 0, len(attachments))
	for _, att := range attachments {
		if att.Document == nil {
			continue
		}
		items = append(items, dtos.RecordingAttachmentItem{
			ID:               att.ID.String(),
			RecordingID:      att.RecordingID.String(),
			DocumentID:       att.DocumentID.String(),
			Title:            att.Document.Title,
			OriginalFilename: att.Document.OriginalFilename,
			MimeType:         att.Document.MimeType,
			FileSizeBytes:    att.Document.FileSizeBytes,
			Status:           att.Document.Status,
			CreatedAt:        att.CreatedAt,
		})
	}

	return &dtos.RecordingAttachmentListResponse{Items: items}, nil
}

// DetachDocumentFromRecording removes the attachment link between a recording and a document without deleting the document itself.
func (s *Service) DetachDocumentFromRecording(
	ctx context.Context,
	recordingID uuid.UUID,
	documentID uuid.UUID,
	ownershipToken string,
) error {
	rec, err := s.repo.FindRecordingByID(ctx, recordingID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return constants.ErrRecordingNotFound
		}
		return fmt.Errorf("failed to lookup recording: %w", err)
	}

	if err := s.authorizeRecordingOrWorkspaceEdit(ctx, rec, ownershipToken); err != nil {
		return err
	}

	if err := s.repo.DeleteRecordingAttachment(ctx, recordingID, documentID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return constants.ErrNotFound
		}
		return fmt.Errorf("failed to detach document: %w", err)
	}

	return nil
}

// GetDocumentDownloadURL generates a temporary presigned S3 GET URL for downloading a document.
func (s *Service) GetDocumentDownloadURL(
	ctx context.Context,
	documentID uuid.UUID,
	ownershipToken string,
) (*dtos.DocumentDownloadResponse, error) {
	doc, err := s.repo.FindRecordingByID(ctx, documentID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrNotFound
		}
		return nil, fmt.Errorf("failed to lookup document: %w", err)
	}

	if doc.ItemType != constants.RecordingItemTypeDocument {
		return nil, constants.ErrBadRequest.WithMessage("target item is not a document")
	}

	if !s.authorizeRecordingOrWorkspaceRead(ctx, doc, ownershipToken) {
		return nil, constants.ErrForbidden
	}

	if doc.SourceMediaURL == nil || strings.TrimSpace(*doc.SourceMediaURL) == "" {
		return nil, constants.ErrNotFound.WithMessage("document source file not found")
	}
	if s.storage == nil {
		return nil, fmt.Errorf("storage adapter not configured")
	}

	downloadURL, err := s.storage.PresignGetObject(ctx, s.cfg.S3BucketName, *doc.SourceMediaURL, defaultDocumentDownloadExpiry)
	if err != nil {
		return nil, fmt.Errorf("failed to generate download url: %w", err)
	}

	return &dtos.DocumentDownloadResponse{
		DocumentID:       doc.ID.String(),
		DownloadURL:      downloadURL,
		OriginalFilename: doc.OriginalFilename,
		MimeType:         doc.MimeType,
	}, nil
}

// requireDocument loads a recording by ID and returns constants.ErrNotFound if it does not exist or is not a DOCUMENT.
func (s *Service) requireDocument(ctx context.Context, id uuid.UUID) (*models.Recording, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrNotFound
		}
		return nil, fmt.Errorf("failed to lookup document: %w", err)
	}
	if rec.ItemType != constants.RecordingItemTypeDocument {
		return nil, constants.ErrNotFound
	}
	return rec, nil
}

// ListDocuments retrieves paginated and filtered documents owned by the authenticated user.
func (s *Service) ListDocuments(ctx context.Context, query dtos.RecordingFilterQuery) (*dtos.RecordingListResponse, error) {
	query.ItemType = constants.RecordingItemTypeDocument
	return s.ListRecordings(ctx, query)
}

// GetDocumentDetail retrieves detail metadata, extracted segments, and active summary for a document.
func (s *Service) GetDocumentDetail(ctx context.Context, id uuid.UUID, ownershipToken string) (*dtos.RecordingDetailResponse, error) {
	doc, err := s.requireDocument(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.getRecordingDetailWithRecord(ctx, doc, ownershipToken)
}

// DeleteDocument soft-deletes a document and cleans up its S3 artifacts.
func (s *Service) DeleteDocument(ctx context.Context, id uuid.UUID, ownershipToken ...string) error {
	if !ctxmeta.IsAuthenticated(ctx) {
		return constants.ErrUnauthorized
	}
	doc, err := s.requireDocument(ctx, id)
	if err != nil {
		return err
	}
	return s.deleteRecordingWithRecord(ctx, doc, ownershipToken...)
}

// GetDocumentProgress subscribes to real-time SSE pipeline progress for a document.
func (s *Service) GetDocumentProgress(ctx context.Context, id uuid.UUID, ownershipToken string) (*sse.ProgressEvent, <-chan sse.ProgressEvent, func(), error) {
	doc, err := s.requireDocument(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	return s.getRecordingProgressWithRecord(ctx, doc, ownershipToken)
}

// RetryDocument initiates a smart retry of a failed document processing pipeline.
// Disallows read-only share tokens to prevent unauthenticated state mutation.
func (s *Service) RetryDocument(ctx context.Context, id uuid.UUID, ownershipToken string) (*dtos.RetryRecordingResponse, error) {
	doc, err := s.requireDocument(ctx, id)
	if err != nil {
		return nil, err
	}
	if !s.authorizeRecordingAccess(ctx, doc, ownershipToken, dtos.RecordingAccessPolicy{AllowShareToken: false}) {
		return nil, constants.ErrForbidden
	}
	return s.retryRecordingPipelineWithRecord(ctx, doc, ownershipToken)
}

// MoveDocumentFolder reassigns a document to a different folder within its workspace or unassigns it.
func (s *Service) MoveDocumentFolder(ctx context.Context, id uuid.UUID, req dtos.MoveRecordingRequest) error {
	if !ctxmeta.IsAuthenticated(ctx) {
		return constants.ErrUnauthorized
	}
	doc, err := s.requireDocument(ctx, id)
	if err != nil {
		return err
	}
	return s.moveRecordingWithRecord(ctx, doc, req)
}

// InitiateDocumentChatStream starts an interactive grounded RAG chat stream for a document.
func (s *Service) InitiateDocumentChatStream(
	ctx context.Context,
	id uuid.UUID,
	ownershipToken string,
	req dtos.RecordingChatRequest,
) (*dtos.RecordingChatStreamResult, error) {
	doc, err := s.requireDocument(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.initiateRecordingChatStreamWithRecord(ctx, doc, ownershipToken, req)
}

// CreateDocumentShareLink updates the public sharing state of a document owned by the authenticated user.
func (s *Service) CreateDocumentShareLink(ctx context.Context, id uuid.UUID, req dtos.ShareToggleRequest) (*dtos.ShareToggleResponse, error) {
	if !ctxmeta.IsAuthenticated(ctx) {
		return nil, constants.ErrUnauthorized
	}
	if req.IsShareEnabled == nil {
		return nil, constants.ErrBadRequest
	}
	doc, err := s.requireDocument(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.toggleRecordingShareWithRecord(ctx, doc, req)
}

// RegenerateDocumentSummary generates a new summary version for a document.
func (s *Service) RegenerateDocumentSummary(
	ctx context.Context,
	id uuid.UUID,
	ownershipToken string,
	req dtos.RegenerateSummaryRequest,
) (*dtos.SummaryVersionResponse, error) {
	doc, err := s.requireDocument(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.regenerateSummaryWithRecord(ctx, doc, ownershipToken, req)
}

func (s *Service) resolveActiveWorkspaceID(ctx context.Context, userID uuid.UUID) (uuid.UUID, error) {
	if wsID, ok := ctxmeta.GetWorkspaceID(ctx); ok && wsID != uuid.Nil {
		return wsID, nil
	}
	ws, err := s.repo.FindPersonalWorkspaceByUserID(ctx, userID)
	if err != nil {
		return uuid.Nil, constants.ErrWorkspaceAccessDenied
	}
	return ws.ID, nil
}

func (s *Service) requireWorkspaceEditRole(ctx context.Context, workspaceID, userID uuid.UUID) error {
	member, err := s.repo.FindWorkspaceMember(ctx, workspaceID, userID)
	if err != nil {
		return constants.ErrWorkspaceAccessDenied
	}
	if !member.Role.CanEditContent() {
		return constants.ErrForbidden
	}
	return nil
}

func (s *Service) effectiveMaxDocumentSizeMB() int {
	if s.cfg.MaxDocumentSizeMB > 0 {
		return s.cfg.MaxDocumentSizeMB
	}
	return 20
}

func (s *Service) effectiveMaxGuestDocumentSizeMB() int {
	if s.cfg.MaxGuestDocumentSizeMB > 0 {
		return s.cfg.MaxGuestDocumentSizeMB
	}
	return 5
}

func (s *Service) effectiveMaxWorkspaceDocuments() int {
	if s.cfg.MaxWorkspaceDocuments > 0 {
		return s.cfg.MaxWorkspaceDocuments
	}
	return 100
}

func (s *Service) checkWorkspaceDocumentQuota(ctx context.Context, workspaceID uuid.UUID) error {
	maxDocs := s.effectiveMaxWorkspaceDocuments()
	count, err := s.repo.CountWorkspaceDocuments(ctx, workspaceID)
	if err != nil {
		return fmt.Errorf("failed to check workspace document quota: %w", err)
	}
	if count >= int64(maxDocs) {
		return constants.ErrDocumentQuotaExceeded
	}
	return nil
}

func (s *Service) resolveValidatedFolderID(ctx context.Context, workspaceID uuid.UUID, rawFolderID *string) (*uuid.UUID, error) {
	if rawFolderID == nil || strings.TrimSpace(*rawFolderID) == "" {
		return nil, nil
	}
	parsed, err := uuid.Parse(strings.TrimSpace(*rawFolderID))
	if err != nil || parsed == uuid.Nil {
		return nil, constants.ErrBadRequest.WithMessage("invalid folder_id")
	}
	folder, err := s.repo.FindFolderByID(ctx, parsed)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrFolderNotFound
		}
		return nil, fmt.Errorf("failed to lookup folder: %w", err)
	}
	if folder.WorkspaceID != workspaceID {
		return nil, constants.ErrFolderNotFound
	}
	return &parsed, nil
}

func (s *Service) validateAttachmentUploadPolicy(
	ctx context.Context,
	parent *models.Recording,
	ownershipToken string,
) (int, *uuid.UUID, error) {
	if parent.IsGuest {
		if !s.authorizeRecordingAccess(ctx, parent, ownershipToken, dtos.RecordingAccessPolicy{}) {
			return 0, nil, constants.ErrForbidden
		}
		count, err := s.repo.CountRecordingAttachments(ctx, parent.ID)
		if err != nil {
			return 0, nil, fmt.Errorf("failed to check attachment count: %w", err)
		}
		if count >= 1 {
			return 0, nil, constants.ErrDocumentQuotaExceeded
		}
		return s.effectiveMaxGuestDocumentSizeMB(), nil, nil
	}

	isAuth := ctxmeta.IsAuthenticated(ctx)
	userID, hasUserID := ctxmeta.GetAuthUserID(ctx)
	if !isAuth || !hasUserID {
		return 0, nil, constants.ErrUnauthorized
	}

	if parent.WorkspaceID != nil {
		if err := s.requireWorkspaceEditRole(ctx, *parent.WorkspaceID, userID); err != nil {
			return 0, nil, err
		}
		if err := s.checkWorkspaceDocumentQuota(ctx, *parent.WorkspaceID); err != nil {
			return 0, nil, err
		}
	} else if !s.authorizeRecordingAccess(ctx, parent, ownershipToken, dtos.RecordingAccessPolicy{}) {
		return 0, nil, constants.ErrForbidden
	}

	return s.effectiveMaxDocumentSizeMB(), &userID, nil
}

func (s *Service) authorizeRecordingOrWorkspaceRead(ctx context.Context, rec *models.Recording, ownershipToken string) bool {
	if s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{AllowShareToken: true}) {
		return true
	}
	if rec.IsGuest || rec.WorkspaceID == nil || !ctxmeta.IsAuthenticated(ctx) {
		return false
	}
	userID, ok := ctxmeta.GetAuthUserID(ctx)
	if !ok {
		return false
	}
	_, err := s.repo.FindWorkspaceMember(ctx, *rec.WorkspaceID, userID)
	return err == nil
}

func (s *Service) authorizeRecordingOrWorkspaceEdit(ctx context.Context, rec *models.Recording, ownershipToken string) error {
	if !rec.IsGuest && rec.WorkspaceID != nil {
		isAuth := ctxmeta.IsAuthenticated(ctx)
		userID, hasUserID := ctxmeta.GetAuthUserID(ctx)
		if !isAuth || !hasUserID {
			return constants.ErrUnauthorized
		}
		return s.requireWorkspaceEditRole(ctx, *rec.WorkspaceID, userID)
	}
	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{}) {
		return constants.ErrForbidden
	}
	return nil
}

func validateDocumentFile(filename, contentType string, size int64, maxMB int) (string, string, error) {
	safeFilename := filepath.Base(strings.TrimSpace(filename))
	if safeFilename == "." || safeFilename == "/" || safeFilename == "" {
		return "", "", constants.ErrBadRequest
	}
	if !dtos.IsValidDocumentMIME(contentType, safeFilename) {
		return "", "", constants.ErrUnsupportedDocumentType
	}
	if size <= 0 {
		return "", "", constants.ErrBadRequest.WithMessage("document file cannot be empty")
	}
	if maxMB > 0 && size > int64(maxMB)*1024*1024 {
		return "", "", constants.ErrPayloadTooLarge
	}
	return safeFilename, dtos.ResolveDocumentMIMEType(contentType, safeFilename), nil
}

func (s *Service) uploadDocumentToStorage(ctx context.Context, objectKey string, file io.Reader, size int64, contentType string) error {
	if s.storage == nil {
		return fmt.Errorf("storage adapter not configured")
	}
	if err := s.storage.Upload(ctx, s.cfg.S3BucketName, objectKey, file, size, contentType); err != nil {
		return fmt.Errorf("failed to upload document to storage: %w", err)
	}
	return nil
}

func (s *Service) publishDocumentExtractEvent(ctx context.Context, doc *models.Recording, objectKey, mimeType string) error {
	if s.publisher == nil {
		return nil
	}
	payload := queue.DocumentExtractionPayload{
		RecordingID: doc.ID,
		SourcePath:  objectKey,
		Template:    doc.SelectedTemplate,
		Language:    doc.OutputLanguage,
		Stage:       models.RecordingStatusExtracting,
		Status:      models.RecordingStatusQueued,
		ItemType:    constants.RecordingItemTypeDocument,
		MimeType:    mimeType,
		IsGuest:     doc.IsGuest,
	}
	if err := s.publisher.Publish(ctx, constants.TopicDocumentExtract, payload); err != nil {
		return fmt.Errorf("failed to publish document extract event: %w", err)
	}
	return nil
}

func toDocumentUploadResponse(doc *models.Recording) *dtos.DocumentUploadResponse {
	var wsIDStr, folderIDStr *string
	if doc.WorkspaceID != nil {
		str := doc.WorkspaceID.String()
		wsIDStr = &str
	}
	if doc.FolderID != nil {
		str := doc.FolderID.String()
		folderIDStr = &str
	}
	return &dtos.DocumentUploadResponse{
		ID:               doc.ID.String(),
		WorkspaceID:      wsIDStr,
		FolderID:         folderIDStr,
		Title:            doc.Title,
		OriginalFilename: doc.OriginalFilename,
		ItemType:         doc.ItemType,
		MimeType:         doc.MimeType,
		FileSizeBytes:    doc.FileSizeBytes,
		Status:           doc.Status,
		SelectedTemplate: doc.SelectedTemplate,
		OutputLanguage:   doc.OutputLanguage,
		IsGuest:          doc.IsGuest,
		CreatedAt:        doc.CreatedAt,
	}
}
