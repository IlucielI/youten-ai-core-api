// recording_ingest_service.go — media ingestion, cleanup, and pipeline (re)processing use-cases.
package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	"code-base-golang/internal/pkg/apperror"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/pkg/ssrf"
	"code-base-golang/internal/pkg/strutil"
	"code-base-golang/internal/queue"
)

// GeneratePresignUpload generates a pre-signed S3 PUT URL for direct client-to-storage upload
// with quota validation and media extension checks.
func (s *Service) GeneratePresignUpload(ctx context.Context, req dtos.PresignUploadRequest) (*dtos.PresignUploadResponse, error) {
	safeFilename := filepath.Base(req.Filename)
	if safeFilename == "." || safeFilename == "/" || safeFilename == "" {
		return nil, constants.ErrBadRequest
	}

	// Pre-flight media extension check
	if !dtos.IsValidMediaMIME(req.ContentType, req.Filename) {
		return nil, constants.ErrUnsupportedMediaType
	}

	// Quota validation
	if err := s.checkDailyQuota(ctx); err != nil {
		return nil, err
	}

	// Generate unique object key: recordings/<uuid>/<original_filename>
	recID := uuid.New()
	objectKey := fmt.Sprintf("recordings/%s/%s", recID.String(), safeFilename)

	uploadURL, err := s.storage.PresignPutObject(ctx, s.cfg.S3BucketName, objectKey, 15*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("failed to generate presigned upload url: %w", err)
	}

	return &dtos.PresignUploadResponse{
		UploadURL: uploadURL,
		ObjectKey: objectKey,
		Filename:  safeFilename,
	}, nil
}

// UploadRecording confirms media file ingestion after direct upload to S3, persists the recording record,
// and triggers the background pipeline extraction event.
func (s *Service) UploadRecording(
	ctx context.Context,
	req dtos.UploadRecordingRequest,
) (*dtos.RecordingUploadResponse, error) {
	safeFilename := filepath.Base(req.Filename)
	if safeFilename == "." || safeFilename == "/" || safeFilename == "" {
		return nil, constants.ErrBadRequest
	}

	// Validate daily quota
	if err := s.checkDailyQuota(ctx); err != nil {
		return nil, err
	}

	objectKey := strings.TrimSpace(req.ObjectKey)
	if objectKey == "" {
		objectKey = fmt.Sprintf("recordings/%s/%s", uuid.New().String(), safeFilename)
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSuffix(safeFilename, filepath.Ext(safeFilename))
	}
	template := strings.ToUpper(strings.TrimSpace(req.Template))
	if template == "" {
		template = constants.TemplateKeyGeneral
	}
	sourceLanguage, language, targetAudience := resolveIngestRoutingOptions(req.SourceLanguage, req.OutputLanguage, req.Language, req.TargetAudience)

	ownershipToken, err := resolveOwnershipToken(ctx)
	if err != nil {
		return nil, err
	}
	recordingID := uuid.New()
	now := time.Now().UTC()

	fileSizeBytes := req.FileSizeBytes
	if fileSizeBytes <= 0 && s.storage != nil {
		if probedSize, err := s.storage.StatObject(ctx, s.cfg.S3BucketName, objectKey); err == nil && probedSize > 0 {
			fileSizeBytes = probedSize
		}
	}

	maxBytes, err := s.resolveEffectiveMaxFileSizeBytes(ctx)
	if err == nil && maxBytes > 0 && fileSizeBytes > maxBytes {
		return nil, constants.ErrPayloadTooLarge
	}

	rec := models.Recording{
		BaseModel: models.BaseModel{
			ID:        recordingID,
			CreatedAt: now,
			UpdatedAt: now,
		},
		Title:            title,
		OriginalFilename: safeFilename,
		ItemType:         constants.RecordingItemTypeRecording,
		FileSizeBytes:    fileSizeBytes,
		AudioURL:         &objectKey,
		SourceMediaURL:   &objectKey,
		SourceType:       constants.RecordingSourceTypeUpload,
		Status:           models.RecordingStatusPending,
		SelectedTemplate: template,
		OutputLanguage:   language,
		OwnershipToken:   ownershipToken,
		ConsentGiven:     true,
		ConsentVersion:   "1.0",
		ConsentAt:        &now,
	}

	applyRecordingOwnership(ctx, &rec, now)

	if err := s.repo.CreateRecording(ctx, &rec); err != nil {
		return nil, fmt.Errorf("failed to persist recording: %w", err)
	}

	// Publish background extraction event
	if s.publisher != nil {
		eventPayload := queue.RecordingPipelinePayload{
			RecordingID:    rec.ID,
			SourcePath:     objectKey,
			Template:       rec.SelectedTemplate,
			Language:       rec.OutputLanguage,
			SourceLanguage: sourceLanguage,
			TargetAudience: targetAudience,
			Stage:          models.RecordingStatusExtracting,
		}
		if err := s.publisher.Publish(ctx, constants.TopicRecordingUploaded, eventPayload); err != nil {
			return nil, fmt.Errorf("failed to publish recording event: %w", err)
		}
	}

	resp := &dtos.RecordingUploadResponse{
		ID:               rec.ID.String(),
		Title:            rec.Title,
		OriginalFilename: rec.OriginalFilename,
		ItemType:         rec.ItemType,
		MimeType:         rec.MimeType,
		FileSizeBytes:    rec.FileSizeBytes,
		Status:           rec.Status,
		SelectedTemplate: rec.SelectedTemplate,
		OutputLanguage:   rec.OutputLanguage,
		IsGuest:          rec.IsGuest,
		CreatedAt:        rec.CreatedAt,
	}
	if rec.IsGuest {
		resp.OwnershipToken = &rec.OwnershipToken
	}

	return resp, nil
}

// CleanupExpiredRecordings finds guest recordings that exceeded their retention TTL,
// deletes their media objects from storage, and hard-deletes the database rows (with cascade).
func (s *Service) CleanupExpiredRecordings(ctx context.Context, batchSize int) (int, error) {
	if batchSize <= 0 {
		if s != nil && s.cfg.CleanupBatchSize > 0 {
			batchSize = s.cfg.CleanupBatchSize
		} else {
			batchSize = constants.DefaultExpiredRecordingsCleanupBatchSize
		}
	}
	expiredList, err := s.repo.FindExpiredRecordings(ctx, batchSize)
	if err != nil {
		return 0, fmt.Errorf("failed to query expired recordings: %w", err)
	}
	deletedCount := 0
	for _, rec := range expiredList {
		// 1. Delete media and keyframe objects from S3 storage
		s.cleanupRecordingStorageObjects(ctx, &rec)

		// 2. Permanently delete recording row (cascades to transcripts, summaries, etc.)
		if err := s.repo.HardDeleteRecording(ctx, rec.ID); err != nil {
			fmt.Printf("[ERROR] failed to hard delete expired recording %s: %v\n", rec.ID, err)
			continue
		}
		deletedCount++
	}

	return deletedCount, nil
}

// CleanupStaleRecordings identifies pipeline recordings that have been stuck or abandoned
// beyond the configured duration threshold and marks them as FAILED.
func (s *Service) CleanupStaleRecordings(ctx context.Context, threshold time.Duration) (int64, error) {
	if threshold <= 0 {
		threshold = 2 * time.Hour
	}
	return s.repo.FailStaleRecordings(ctx, threshold)
}

// ImportRecordingFromURL validates target link against SSRF defense policies, streams media into S3,
// records the new recording entry, and emits the background pipeline extraction event.
func (s *Service) ImportRecordingFromURL(
	ctx context.Context,
	req dtos.ImportURLRequest,
) (*dtos.RecordingUploadResponse, error) {
	// 1. Anti-SSRF Validation
	parsedURL, err := ssrf.ValidateURL(ctx, req.URL)
	if err != nil {
		if errors.Is(err, ssrf.ErrBlockedAddress) {
			return nil, constants.ErrSSRFBlocked
		}
		if errors.Is(err, ssrf.ErrInvalidScheme) {
			return nil, constants.ErrInvalidImportURL
		}
		return nil, constants.ErrBadRequest.WithMessage(err.Error())
	}

	// 2. Validate daily quota (identical policy to direct upload)
	if err := s.checkDailyQuota(ctx); err != nil {
		return nil, err
	}

	// 3. Asynchronous Fast ACK path for supported media links (e.g. YouTube)
	if s.mediaLinkExtractor != nil && s.mediaLinkExtractor.Supports(req.URL) {
		canonicalURL := req.URL
		if norm, err := s.mediaLinkExtractor.NormalizeURL(req.URL); err == nil && norm != "" {
			canonicalURL = norm
		}

		// Re-verify normalized/canonical URL against anti-SSRF protections
		if _, err := ssrf.ValidateURL(ctx, canonicalURL); err != nil {
			return nil, constants.ErrBadRequest.WithMessage("canonical import URL failed security validation: " + err.Error())
		}

		recID := uuid.New()
		now := time.Now().UTC()

		mediaID, err := s.mediaLinkExtractor.ExtractID(canonicalURL)
		var safeMediaID string
		if err == nil && mediaID != "" {
			safeMediaID = sanitizeMediaID(mediaID)
		}

		title := strings.TrimSpace(req.Title)
		if title == "" {
			if safeMediaID != "" {
				title = fmt.Sprintf("Media Import (%s)", safeMediaID)
			} else {
				title = "Media Import"
			}
		}

		template := strings.ToUpper(strings.TrimSpace(req.Template))
		if template == "" {
			template = constants.TemplateKeyGeneral
		}
		sourceLanguage, language, targetAudience := resolveIngestRoutingOptions(req.SourceLanguage, req.OutputLanguage, req.Language, req.TargetAudience)

		ownershipToken, err := resolveOwnershipToken(ctx)
		if err != nil {
			return nil, err
		}

		safeFilename := fmt.Sprintf("import_%s.m4a", recID.String()[:8])
		if safeMediaID != "" {
			safeFilename = fmt.Sprintf("import_%s.m4a", safeMediaID)
		}

		analyticsData := models.JSONMap{
			"source_url": canonicalURL,
		}
		if safeMediaID != "" {
			analyticsData["media_id"] = safeMediaID
		}

		rec := models.Recording{
			BaseModel: models.BaseModel{
				ID:        recID,
				CreatedAt: now,
				UpdatedAt: now,
			},
			Title:            title,
			OriginalFilename: safeFilename,
			SourceType:       constants.RecordingSourceTypeLink,
			Status:           models.RecordingStatusQueued,
			SelectedTemplate: template,
			OutputLanguage:   language,
			OwnershipToken:   ownershipToken,
			AnalyticsData:    analyticsData,
			ConsentGiven:     true,
			ConsentVersion:   "1.0",
			ConsentAt:        &now,
		}

		applyRecordingOwnership(ctx, &rec, now)

		if err := s.repo.CreateRecording(ctx, &rec); err != nil {
			return nil, fmt.Errorf("failed to persist recording: %w", err)
		}

		if s.publisher != nil {
			importPayload := queue.RecordingPipelinePayload{
				RecordingID:    rec.ID,
				URL:            canonicalURL,
				Template:       rec.SelectedTemplate,
				Language:       rec.OutputLanguage,
				SourceLanguage: sourceLanguage,
				TargetAudience: targetAudience,
				Stage:          models.RecordingStatusQueued,
				Status:         models.RecordingStatusQueued,
			}
			if err := s.publisher.Publish(ctx, constants.TopicRecordingImport, importPayload); err != nil {
				// Compensating transaction: purge un-queued recording if publish fails
				_ = s.repo.DeleteRecording(ctx, rec.ID)
				return nil, fmt.Errorf("failed to publish recording import event: %w", err)
			}
		}

		respDTO := &dtos.RecordingUploadResponse{
			ID:               rec.ID.String(),
			Title:            rec.Title,
			OriginalFilename: rec.OriginalFilename,
			FileSizeBytes:    0,
			Status:           rec.Status,
			SelectedTemplate: rec.SelectedTemplate,
			OutputLanguage:   rec.OutputLanguage,
			IsGuest:          rec.IsGuest,
			CreatedAt:        rec.CreatedAt,
		}
		if rec.IsGuest {
			respDTO.OwnershipToken = &rec.OwnershipToken
		}

		return respDTO, nil
	}

	// 4. Securely fetch direct media stream via SSRF-safe HTTP client
	fetchCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	fetcher := s.mediaFetcher
	if fetcher == nil {
		fetcher = ssrf.FetchMediaStream
	}

	resp, err := fetcher(fetchCtx, req.URL, 60*time.Second)
	if err != nil {
		if errors.Is(err, ssrf.ErrBlockedAddress) {
			return nil, constants.ErrSSRFBlocked
		}
		return nil, constants.ErrImportFetchFailed.WithMessage(err.Error())
	}
	defer resp.Body.Close()

	// 4. Resolve filename and content type
	contentType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	urlFilename := filepath.Base(parsedURL.Path)
	ext := strings.ToLower(filepath.Ext(urlFilename))

	var safeFilename string
	if ext != "" && dtos.SupportedExtensions[ext] {
		safeFilename = urlFilename
	} else {
		inferredExt := strutil.InferMediaExtension(contentType)
		if inferredExt == "" {
			return nil, constants.ErrUnsupportedMediaType
		}
		safeFilename = fmt.Sprintf("import_%s%s", uuid.New().String()[:8], inferredExt)
	}

	if !dtos.IsValidMediaMIME(contentType, safeFilename) {
		return nil, constants.ErrUnsupportedMediaType
	}

	maxLinkBytes := int64(s.cfg.DefaultMaxLinkImportSizeMB) * 1024 * 1024
	if maxLinkBytes <= 0 {
		maxLinkBytes = int64(constants.DefaultMaxLinkImportSizeMB) * 1024 * 1024
	}
	if resp.ContentLength > maxLinkBytes {
		return nil, constants.ErrPayloadTooLarge.WithMessage(errMsgLinkSizeExceeded)
	}

	// 5. Stream media directly into S3 storage with safety ceiling
	recID := uuid.New()
	objectKey := fmt.Sprintf("recordings/%s/%s", recID.String(), safeFilename)

	limitReader := &maxBytesReader{r: resp.Body, limit: maxLinkBytes}
	if err := s.storage.Upload(fetchCtx, s.cfg.S3BucketName, objectKey, limitReader, resp.ContentLength, contentType); err != nil {
		if limitReader.read > maxLinkBytes || errors.Is(err, constants.ErrPayloadTooLarge) {
			_ = s.storage.Delete(fetchCtx, s.cfg.S3BucketName, objectKey)
			return nil, constants.ErrPayloadTooLarge.WithMessage(errMsgLinkSizeExceeded)
		}
		var appErr *apperror.AppError
		if errors.As(err, &appErr) && appErr.Code == constants.ResponseCodePayloadTooLarge {
			_ = s.storage.Delete(fetchCtx, s.cfg.S3BucketName, objectKey)
			return nil, appErr
		}
		return nil, fmt.Errorf("failed to stream media to storage: %w", err)
	}
	if limitReader.read > maxLinkBytes {
		_ = s.storage.Delete(fetchCtx, s.cfg.S3BucketName, objectKey)
		return nil, constants.ErrPayloadTooLarge.WithMessage(errMsgLinkSizeExceeded)
	}

	// 6. Build and persist Recording record
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = strings.TrimSuffix(safeFilename, filepath.Ext(safeFilename))
	}
	template := strings.ToUpper(strings.TrimSpace(req.Template))
	if template == "" {
		template = constants.TemplateKeyGeneral
	}
	sourceLanguage, language, targetAudience := resolveIngestRoutingOptions(req.SourceLanguage, req.OutputLanguage, req.Language, req.TargetAudience)

	ownershipToken, err := resolveOwnershipToken(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()

	var fileSizeBytes int64
	if resp.ContentLength > 0 {
		fileSizeBytes = resp.ContentLength
	}

	rec := models.Recording{
		BaseModel: models.BaseModel{
			ID:        recID,
			CreatedAt: now,
			UpdatedAt: now,
		},
		Title:            title,
		OriginalFilename: safeFilename,
		ItemType:         constants.RecordingItemTypeRecording,
		FileSizeBytes:    fileSizeBytes,
		AudioURL:         &objectKey,
		SourceMediaURL:   &objectKey,
		SourceType:       constants.RecordingSourceTypeLink,
		Status:           models.RecordingStatusPending,
		SelectedTemplate: template,
		OutputLanguage:   language,
		OwnershipToken:   ownershipToken,
		ConsentGiven:     true,
		ConsentVersion:   "1.0",
		ConsentAt:        &now,
	}

	applyRecordingOwnership(ctx, &rec, now)

	if err := s.repo.CreateRecording(ctx, &rec); err != nil {
		return nil, fmt.Errorf("failed to persist recording: %w", err)
	}

	// 7. Publish background extraction event
	if s.publisher != nil {
		eventPayload := queue.RecordingPipelinePayload{
			RecordingID:    rec.ID,
			SourcePath:     objectKey,
			Template:       rec.SelectedTemplate,
			Language:       rec.OutputLanguage,
			SourceLanguage: sourceLanguage,
			TargetAudience: targetAudience,
			Stage:          models.RecordingStatusExtracting,
		}
		if err := s.publisher.Publish(ctx, constants.TopicRecordingUploaded, eventPayload); err != nil {
			return nil, fmt.Errorf("failed to publish recording event: %w", err)
		}
	}

	respDTO := &dtos.RecordingUploadResponse{
		ID:               rec.ID.String(),
		Title:            rec.Title,
		OriginalFilename: rec.OriginalFilename,
		FileSizeBytes:    rec.FileSizeBytes,
		Status:           rec.Status,
		SelectedTemplate: rec.SelectedTemplate,
		OutputLanguage:   rec.OutputLanguage,
		IsGuest:          rec.IsGuest,
		CreatedAt:        rec.CreatedAt,
	}
	if rec.IsGuest {
		respDTO.OwnershipToken = &rec.OwnershipToken
	}

	return respDTO, nil
}

// RetryRecordingPipeline verifies ownership, validates that the recording is in a retryable state (FAILED),
// prevents concurrency conflicts (409 CONFLICT_PROCESSING if active, 409 ERR_ALREADY_COMPLETED if completed),
// and performs Smart State Recovery by resuming from the failing worker stage without re-extracting completed assets.
func (s *Service) RetryRecordingPipeline(ctx context.Context, id uuid.UUID, ownershipToken string) (*dtos.RetryRecordingResponse, error) {
	rec, err := s.repo.FindRecordingByID(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, constants.ErrRecordingNotFound
		}
		return nil, fmt.Errorf("failed to lookup recording: %w", err)
	}
	return s.retryRecordingPipelineWithRecord(ctx, rec, ownershipToken)
}

func (s *Service) retryRecordingPipelineWithRecord(ctx context.Context, rec *models.Recording, ownershipToken string) (*dtos.RetryRecordingResponse, error) {

	// 1. Ownership verification: owner, ownership token, or active share token.
	if !s.authorizeRecordingAccess(ctx, rec, ownershipToken, dtos.RecordingAccessPolicy{AllowShareToken: true}) {
		return nil, constants.ErrForbidden
	}

	// 2. Concurrency Conflict Protection
	switch strings.ToUpper(strings.TrimSpace(rec.Status)) {
	case models.RecordingStatusPending,
		models.RecordingStatusQueued,
		models.RecordingStatusValidating,
		models.RecordingStatusExtracting,
		models.RecordingStatusTranscribing,
		models.RecordingStatusSummarizing,
		models.RecordingStatusIndexing:
		return nil, constants.ErrConflictProcessing
	case models.RecordingStatusCompleted:
		return nil, constants.ErrRecordingAlreadyCompleted
	case models.RecordingStatusFailed:
		// Allowed for smart retry
	default:
		return nil, constants.ErrConflictProcessing
	}

	// 3. Smart State Recovery: delegate to pipeline resume directly using existing recording model
	p, err := s.ResumeRecordingPipeline(ctx, rec)
	if err != nil {
		return nil, fmt.Errorf("failed to execute pipeline retry: %w", err)
	}

	status := p.Status
	if status == "" {
		status = models.RecordingStatusQueued
	}

	return &dtos.RetryRecordingResponse{
		ID:        rec.ID.String(),
		Status:    status,
		Stage:     p.Stage,
		Message:   "pipeline retry initiated successfully",
		UpdatedAt: time.Now().UTC(),
	}, nil
}

// checkDailyQuota verifies that the authenticated user or guest has not exceeded their daily ingestion quota.
func (s *Service) checkDailyQuota(ctx context.Context) error {
	isAuth := ctxmeta.IsAuthenticated(ctx)
	userID, hasUserID := ctxmeta.GetAuthUserID(ctx)
	clientIP := ctxmeta.GetClientIP(ctx)

	if isAuth && hasUserID {
		user, err := s.repo.FindUserByID(ctx, userID)
		if err != nil {
			return fmt.Errorf("failed to lookup user for quota check: %w", err)
		}
		if user.Status != constants.UserStatusActive {
			return constants.ErrUserInactive
		}

		dailyQuota := constants.DefaultUserDailyQuota
		if s.cfg.UserDailyQuota > 0 {
			dailyQuota = s.cfg.UserDailyQuota
		}
		if user.DailyQuotaOverride != nil {
			dailyQuota = *user.DailyQuotaOverride
		}

		if s.cfg.UserDailyQuota < 0 && user.DailyQuotaOverride == nil {
			return nil
		}

		countToday, err := s.repo.CountUserRecordingsToday(ctx, userID)
		if err != nil {
			return fmt.Errorf("failed to count user daily recordings: %w", err)
		}
		if countToday >= int64(dailyQuota) {
			return constants.ErrDailyQuotaExceeded
		}
	} else {
		if s.cfg.GuestDailyQuota < 0 {
			return nil
		}

		guestQuota := constants.DefaultGuestDailyQuota
		if s.cfg.GuestDailyQuota > 0 {
			guestQuota = s.cfg.GuestDailyQuota
		}

		countToday, err := s.repo.CountGuestRecordingsToday(ctx, clientIP)
		if err != nil {
			return fmt.Errorf("failed to count guest daily recordings: %w", err)
		}
		if countToday >= int64(guestQuota) {
			return constants.ErrGuestDailyQuotaExceeded
		}
	}

	return nil
}

// resolveEffectiveMaxFileSizeBytes returns the maximum allowed file size in bytes for the caller in context.
func (s *Service) resolveEffectiveMaxFileSizeBytes(ctx context.Context) (int64, error) {
	fallbackMB := s.cfg.DefaultMaxFileSizeMB
	if fallbackMB <= 0 {
		fallbackMB = constants.DefaultMaxFileSizeMB
	}

	guestFallbackMB := s.cfg.DefaultGuestMaxFileSizeMB
	if guestFallbackMB <= 0 {
		guestFallbackMB = fallbackMB
	}

	isAuth := ctxmeta.IsAuthenticated(ctx)
	userID, hasUserID := ctxmeta.GetAuthUserID(ctx)

	if isAuth && hasUserID {
		user, err := s.repo.FindUserByIDWithRole(ctx, userID)
		if err != nil {
			user, err = s.repo.FindUserByID(ctx, userID)
			if err != nil {
				return int64(fallbackMB) * 1024 * 1024, nil
			}
		}
		effMB := resolveMaxFileSizeMB(user, fallbackMB)
		return int64(effMB) * 1024 * 1024, nil
	}

	return int64(guestFallbackMB) * 1024 * 1024, nil
}

// resolveOwnershipToken extracts anonymous session ID as ownership anchor if present,
// otherwise generates a cryptographically random 32-byte hex token.
func resolveOwnershipToken(ctx context.Context) (string, error) {
	if authUser, ok := ctxmeta.GetAuthUser(ctx); ok && authUser.IsGuest && authUser.SessionID != "" {
		return authUser.SessionID, nil
	}
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("failed to generate ownership token: %w", err)
	}
	return hex.EncodeToString(tokenBytes), nil
}

// applyRecordingOwnership sets user or guest ownership, workspace assignment, and expiration on a recording.
func applyRecordingOwnership(ctx context.Context, rec *models.Recording, now time.Time) {
	isAuth := ctxmeta.IsAuthenticated(ctx)
	userID, hasUserID := ctxmeta.GetAuthUserID(ctx)
	clientIP := ctxmeta.GetClientIP(ctx)

	if isAuth && hasUserID {
		rec.UserID = &userID
		rec.IsGuest = false
		if wsID, ok := ctxmeta.GetWorkspaceID(ctx); ok && wsID != uuid.Nil {
			rec.WorkspaceID = &wsID
		}
	} else {
		rec.IsGuest = true
		if clientIP != "" {
			rec.GuestIP = &clientIP
		}
		expiresAt := now.Add(24 * time.Hour)
		rec.ExpiresAt = &expiresAt
	}
}

// sanitizeMediaID strips any characters not belonging to [a-zA-Z0-9_-] to ensure safe filenames.
func resolveIngestRoutingOptions(rawSourceLang, rawOutputLang, rawLegacyLang, rawTargetAudience string) (sourceLang, outputLang, targetAudience string) {
	sourceLang = strings.TrimSpace(rawSourceLang)
	if sourceLang == "" {
		sourceLang = constants.LanguageAuto
	}

	outputLang = strings.TrimSpace(rawOutputLang)
	if outputLang == "" {
		outputLang = strings.TrimSpace(rawLegacyLang)
	}
	if outputLang == "" {
		outputLang = constants.LanguageAuto
	}

	targetAudience = strings.TrimSpace(rawTargetAudience)
	return sourceLang, outputLang, targetAudience
}

func sanitizeMediaID(raw string) string {
	var sb strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

const errMsgLinkSizeExceeded = "media size from link exceeds maximum limit of 2GB"

// maxBytesReader wraps an io.Reader and returns constants.ErrPayloadTooLarge if bytes read exceed limit.
type maxBytesReader struct {
	r     io.Reader
	limit int64
	read  int64
}

func (m *maxBytesReader) Read(p []byte) (int, error) {
	if m.read > m.limit {
		return 0, constants.ErrPayloadTooLarge.WithMessage(errMsgLinkSizeExceeded)
	}

	remaining := (m.limit + 1) - m.read
	toRead := p
	if int64(len(p)) > remaining {
		toRead = p[:remaining]
	}

	n, err := m.r.Read(toRead)
	m.read += int64(n)
	if m.read > m.limit {
		return n, constants.ErrPayloadTooLarge.WithMessage(errMsgLinkSizeExceeded)
	}
	return n, err
}
