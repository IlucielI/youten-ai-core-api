package repositories

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/models"
	"code-base-golang/internal/pkg/ctxmeta"
	"code-base-golang/internal/pkg/strutil"
)

// CreateRecording inserts a new recording session into the database.
func (r *Repositories) CreateRecording(ctx context.Context, recording *models.Recording) error {
	return r.db.WithContext(ctx).Create(recording).Error
}

// FindRecordingByID retrieves a recording session by its UUID.
func (r *Repositories) FindRecordingByID(ctx context.Context, id uuid.UUID) (*models.Recording, error) {
	var rec models.Recording
	if err := r.db.WithContext(ctx).First(&rec, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

// FindRecordingByOwnershipToken retrieves a recording matching both ID and secret ownership token.
func (r *Repositories) FindRecordingByOwnershipToken(ctx context.Context, id uuid.UUID, token string) (*models.Recording, error) {
	var rec models.Recording
	if err := r.db.WithContext(ctx).Where("id = ? AND ownership_token = ?", id, token).First(&rec).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

// FindRecordingByShareToken retrieves a recording by public share token if sharing is enabled.
func (r *Repositories) FindRecordingByShareToken(ctx context.Context, token string) (*models.Recording, error) {
	var rec models.Recording
	if err := r.db.WithContext(ctx).Where("share_token = ? AND is_share_enabled = TRUE", token).First(&rec).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

// UpdateRecordingShareSettings updates public sharing status and share token of a recording.
func (r *Repositories) UpdateRecordingShareSettings(ctx context.Context, id uuid.UUID, isShareEnabled bool, shareToken *string) error {
	updates := map[string]interface{}{
		"is_share_enabled": isShareEnabled,
	}
	if shareToken != nil {
		updates["share_token"] = *shareToken
	}
	res := r.db.WithContext(ctx).Model(&models.Recording{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateRecording saves full changes to an existing recording.
func (r *Repositories) UpdateRecording(ctx context.Context, recording *models.Recording) error {
	return r.db.WithContext(ctx).Save(recording).Error
}

// UpdateRecordingStatus updates processing state, status, error code, and message.
func (r *Repositories) UpdateRecordingStatus(ctx context.Context, id uuid.UUID, status string, errCode, errMsg *string) error {
	updates := map[string]any{"status": status}
	setIfNotNull(updates, "error_code", errCode)
	setIfNotNull(updates, "error_message", errMsg)

	res := r.db.WithContext(ctx).Model(&models.Recording{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ClaimRecordingToUser binds a guest recording session to a registered user account after verifying ownership token.
func (r *Repositories) ClaimRecordingToUser(ctx context.Context, id uuid.UUID, ownershipToken string, userID uuid.UUID) error {
	updates := map[string]interface{}{
		"user_id":    userID,
		"is_guest":   false,
		"expires_at": nil,
	}
	if wsID, ok := ctxmeta.GetWorkspaceID(ctx); ok && wsID != uuid.Nil {
		updates["workspace_id"] = wsID
	}
	res := r.db.WithContext(ctx).Model(&models.Recording{}).
		Where("id = ? AND ownership_token = ? AND is_guest = TRUE", id, ownershipToken).
		Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ClaimRecordingsByTokens binds multiple unclaimed guest recording sessions and their attached guest documents
// to a registered user account, bypassing workspace document quotas and clearing guest expiration.
func (r *Repositories) ClaimRecordingsByTokens(ctx context.Context, tokens []string, userID uuid.UUID) ([]uuid.UUID, error) {
	if len(tokens) == 0 {
		return []uuid.UUID{}, nil
	}
	var claimedIDs []uuid.UUID
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var recs []models.Recording
		if err := tx.Where("ownership_token IN (?) AND is_guest = TRUE", tokens).
			Find(&recs).Error; err != nil {
			return err
		}
		if len(recs) == 0 {
			return nil
		}

		seen := make(map[uuid.UUID]bool, len(recs))
		for _, rec := range recs {
			if !seen[rec.ID] {
				seen[rec.ID] = true
				claimedIDs = append(claimedIDs, rec.ID)
			}
		}

		// Also claim any attached guest documents linked via recording_attachments.
		var attachedDocIDs []uuid.UUID
		if err := tx.Model(&models.RecordingAttachment{}).
			Where("recording_id IN (?)", claimedIDs).
			Pluck("document_id", &attachedDocIDs).Error; err != nil {
			return err
		}
		for _, docID := range attachedDocIDs {
			if !seen[docID] {
				seen[docID] = true
				claimedIDs = append(claimedIDs, docID)
			}
		}

		updates := map[string]interface{}{
			"user_id":    userID,
			"is_guest":   false,
			"expires_at": nil,
		}
		if wsID, ok := ctxmeta.GetWorkspaceID(ctx); ok && wsID != uuid.Nil {
			updates["workspace_id"] = wsID
		} else {
			var personalWS models.Workspace
			if wsErr := tx.Where("owner_user_id = ? AND type = ?", userID, constants.WorkspaceTypePersonal).First(&personalWS).Error; wsErr == nil && personalWS.ID != uuid.Nil {
				updates["workspace_id"] = personalWS.ID
			}
		}

		return tx.Model(&models.Recording{}).
			Where("id IN (?) AND is_guest = TRUE", claimedIDs).
			Updates(updates).Error
	})
	if err != nil {
		return nil, err
	}
	if claimedIDs == nil {
		claimedIDs = []uuid.UUID{}
	}
	return claimedIDs, nil
}

// DeleteRecording performs a soft-delete on a recording.
func (r *Repositories) DeleteRecording(ctx context.Context, id uuid.UUID) error {
	res := r.db.WithContext(ctx).Delete(&models.Recording{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// RecordingFilter specifies filtering and pagination criteria for user recordings.
type RecordingFilter struct {
	Search           string
	Status           string
	Template         string
	ItemType         string
	WorkspaceID      *uuid.UUID
	FolderID         *uuid.UUID
	UnassignedFolder bool
	SortBy           string
	SortOrder        string
	Limit            int
	Offset           int
}

func (f RecordingFilter) scope(db *gorm.DB) *gorm.DB {
	if pattern := strutil.LikePattern(strings.ToLower(f.Search)); pattern != "" {
		db = db.Where("LOWER(title) LIKE ? OR LOWER(original_filename) LIKE ?", pattern, pattern)
	}
	if f.Status != "" {
		db = db.Where("status = ?", f.Status)
	}
	if f.Template != "" {
		db = db.Where("selected_template = ?", f.Template)
	}
	if f.ItemType != "" {
		db = db.Where("item_type = ?", f.ItemType)
	}
	if f.WorkspaceID != nil && *f.WorkspaceID != uuid.Nil {
		db = db.Where("(workspace_id = ? OR workspace_id IS NULL)", *f.WorkspaceID)
	}
	if f.FolderID != nil && *f.FolderID != uuid.Nil {
		db = db.Where("folder_id = ?", *f.FolderID)
	} else if f.UnassignedFolder {
		db = db.Where("folder_id IS NULL")
	}
	return db
}

func (f RecordingFilter) orderClause() string {
	orderCol := "created_at"
	switch f.SortBy {
	case "title", "duration_seconds", "file_size_bytes", "created_at":
		orderCol = f.SortBy
	}

	orderDir := "DESC"
	if strings.ToUpper(f.SortOrder) == "ASC" {
		orderDir = "ASC"
	}

	return orderCol + " " + orderDir
}

// ListRecordingsWithFilter retrieves paginated recordings owned by a user matching criteria.
func (r *Repositories) ListRecordingsWithFilter(ctx context.Context, userID uuid.UUID, filter RecordingFilter) ([]models.Recording, int64, error) {
	var list []models.Recording
	var total int64

	query := r.db.WithContext(ctx).Model(&models.Recording{}).
		Where("user_id = ?", userID).
		Scopes(filter.scope)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := query.Order(filter.orderClause()).Limit(filter.Limit).Offset(filter.Offset).Find(&list).Error
	return list, total, err
}

// ListWorkspaceRecordings retrieves paginated recordings within a workspace matching criteria.
func (r *Repositories) ListWorkspaceRecordings(ctx context.Context, workspaceID uuid.UUID, filter RecordingFilter) ([]models.Recording, int64, error) {
	var list []models.Recording
	var total int64

	query := r.db.WithContext(ctx).Model(&models.Recording{}).
		Where("workspace_id = ?", workspaceID).
		Scopes(filter.scope)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := query.Order(filter.orderClause()).Limit(filter.Limit).Offset(filter.Offset).Find(&list).Error
	return list, total, err
}

// ListRecordingsByUserID retrieves paginated recordings owned by a user with default ordering.
func (r *Repositories) ListRecordingsByUserID(ctx context.Context, userID uuid.UUID, limit int, offset int) ([]models.Recording, int64, error) {
	return r.ListRecordingsWithFilter(ctx, userID, RecordingFilter{
		Limit:  limit,
		Offset: offset,
	})
}

// MoveRecording updates the folder assignment of a recording.
func (r *Repositories) MoveRecording(ctx context.Context, recordingID uuid.UUID, folderID *uuid.UUID) error {
	updates := map[string]interface{}{
		"folder_id": folderID,
	}
	res := r.db.WithContext(ctx).Model(&models.Recording{}).Where("id = ?", recordingID).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// MoveRecordingToWorkspace transfers a recording to a target workspace, reassigns its folder, and resets public sharing.
func (r *Repositories) MoveRecordingToWorkspace(ctx context.Context, recordingID uuid.UUID, workspaceID uuid.UUID, folderID *uuid.UUID) error {
	updates := map[string]interface{}{
		"workspace_id":     workspaceID,
		"folder_id":        folderID,
		"is_share_enabled": false,
	}
	res := r.db.WithContext(ctx).Model(&models.Recording{}).Where("id = ?", recordingID).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateRecordingAudioURL sets the audio_url, duration_seconds, and optional file_size_bytes of a recording.
func (r *Repositories) UpdateRecordingAudioURL(ctx context.Context, id uuid.UUID, audioURL string, durationSeconds float64, fileSizeBytes ...int64) error {
	updates := map[string]interface{}{
		"audio_url": audioURL,
	}
	if durationSeconds > 0 {
		updates["duration_seconds"] = durationSeconds
	}
	for _, size := range fileSizeBytes {
		if size > 0 {
			updates["file_size_bytes"] = size
			break
		}
	}
	res := r.db.WithContext(ctx).Model(&models.Recording{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateRecordingSourceMediaURL sets the source_media_url of a recording.
func (r *Repositories) UpdateRecordingSourceMediaURL(ctx context.Context, id uuid.UUID, sourceMediaURL string) error {
	res := r.db.WithContext(ctx).Model(&models.Recording{}).Where("id = ?", id).Update("source_media_url", sourceMediaURL)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateRecordingAnalytics stores the computed speaker and participation analytics data.
func (r *Repositories) UpdateRecordingAnalytics(ctx context.Context, id uuid.UUID, analytics models.JSONMap) error {
	res := r.db.WithContext(ctx).Model(&models.Recording{}).Where("id = ?", id).Update("analytics_data", analytics)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UpdateRecordingDurationAndLanguage updates the detected language and duration from STT.
func (r *Repositories) UpdateRecordingDurationAndLanguage(ctx context.Context, id uuid.UUID, durationSeconds float64, detectedLanguage string) error {
	updates := map[string]interface{}{}
	if durationSeconds > 0 {
		updates["duration_seconds"] = durationSeconds
	}
	if detectedLanguage != "" {
		updates["detected_language"] = detectedLanguage
	}
	if len(updates) == 0 {
		return nil
	}
	res := r.db.WithContext(ctx).Model(&models.Recording{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// CountUserRecordingsToday counts how many recordings the user has created since the beginning of the current UTC day.
func (r *Repositories) CountUserRecordingsToday(ctx context.Context, userID uuid.UUID) (int64, error) {
	now := time.Now().UTC()
	startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var count int64
	err := r.db.WithContext(ctx).Model(&models.Recording{}).
		Where("user_id = ? AND created_at >= ?", userID, startOfDay).
		Count(&count).Error
	return count, err
}

// CountUsersRecordingsToday counts how many recordings each user has created since the beginning of the current UTC day.
func (r *Repositories) CountUsersRecordingsToday(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	counts := make(map[uuid.UUID]int64, len(userIDs))
	if len(userIDs) == 0 {
		return counts, nil
	}
	now := time.Now().UTC()
	startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	type userCountRow struct {
		UserID uuid.UUID `gorm:"column:user_id"`
		Total  int64     `gorm:"column:total"`
	}
	var rows []userCountRow
	err := r.db.WithContext(ctx).Model(&models.Recording{}).
		Select("user_id, COUNT(*) AS total").
		Where("user_id IN ? AND created_at >= ?", userIDs, startOfDay).
		Group("user_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		counts[row.UserID] = row.Total
	}
	return counts, nil
}

// CountGuestRecordingsToday counts how many recordings a guest IP has created since the beginning of the current UTC day.
func (r *Repositories) CountGuestRecordingsToday(ctx context.Context, guestIP string) (int64, error) {
	now := time.Now().UTC()
	startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var count int64
	err := r.db.WithContext(ctx).Model(&models.Recording{}).
		Where("is_guest = TRUE AND guest_ip = ? AND created_at >= ?", guestIP, startOfDay).
		Count(&count).Error
	return count, err
}

// FindLatestPendingRecording retrieves the most recent pending recording matching filename for a user or guest.
func (r *Repositories) FindLatestPendingRecording(ctx context.Context, filename string, userID *uuid.UUID, guestIP *string) (*models.Recording, error) {
	var rec models.Recording
	query := r.db.WithContext(ctx).Where("original_filename = ? AND status = ?", filename, models.RecordingStatusPending)
	if userID != nil {
		query = query.Where("user_id = ?", *userID)
	} else if guestIP != nil && *guestIP != "" {
		query = query.Where("is_guest = TRUE AND guest_ip = ?", *guestIP)
	}
	if err := query.Order("created_at DESC").First(&rec).Error; err != nil {
		return nil, err
	}
	return &rec, nil
}

// FindExpiredRecordings retrieves recordings whose expires_at is not null and has passed.
func (r *Repositories) FindExpiredRecordings(ctx context.Context, limit int) ([]models.Recording, error) {
	var list []models.Recording
	err := r.db.WithContext(ctx).
		Where("expires_at IS NOT NULL AND expires_at <= ?", time.Now().UTC()).
		Order("expires_at ASC").
		Limit(limit).
		Find(&list).Error
	return list, err
}

// HardDeleteRecording permanently deletes a recording row, triggering database CASCADE rules.
func (r *Repositories) HardDeleteRecording(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Unscoped().Delete(&models.Recording{}, "id = ?", id).Error
}

// FailStaleRecordings transitions recordings stuck in active pipeline stages into FAILED state.
func (r *Repositories) FailStaleRecordings(ctx context.Context, threshold time.Duration) (int64, error) {
	cutoff := time.Now().UTC().Add(-threshold)
	res := r.db.WithContext(ctx).
		Model(&models.Recording{}).
		Where("status IN ('PENDING', 'QUEUED', 'VALIDATING', 'EXTRACTING', 'TRANSCRIBING', 'SUMMARIZING', 'INDEXING') AND updated_at < ?", cutoff).
		Updates(map[string]interface{}{
			"status":        models.RecordingStatusFailed,
			"error_code":    constants.ErrCodePipelineTimeout,
			"error_message": "Pipeline processing timed out or was abandoned",
			"updated_at":    time.Now().UTC(),
		})
	return res.RowsAffected, res.Error
}

// ListDLQRecordings queries failed and stuck pipeline recordings with preloaded users.
func (r *Repositories) ListDLQRecordings(ctx context.Context, stuckThreshold time.Duration, limit, offset int) ([]models.Recording, int64, int64, int64, error) {
	thresholdTime := time.Now().UTC().Add(-stuckThreshold)

	stuckCondition := "status IN ('QUEUED', 'VALIDATING', 'EXTRACTING', 'TRANSCRIBING', 'SUMMARIZING', 'INDEXING') AND updated_at < ?"
	failedCondition := "status = 'FAILED'"

	var failedCount, stuckCount int64

	// Count failed
	if err := r.db.WithContext(ctx).Model(&models.Recording{}).Where(failedCondition).Count(&failedCount).Error; err != nil {
		return nil, 0, 0, 0, err
	}

	// Count stuck
	if err := r.db.WithContext(ctx).Model(&models.Recording{}).Where(stuckCondition, thresholdTime).Count(&stuckCount).Error; err != nil {
		return nil, 0, 0, 0, err
	}

	total := failedCount + stuckCount

	var recordings []models.Recording
	err := r.db.WithContext(ctx).
		Preload("User").
		Where("(status = 'FAILED') OR (status IN ('QUEUED', 'VALIDATING', 'EXTRACTING', 'TRANSCRIBING', 'SUMMARIZING', 'INDEXING') AND updated_at < ?)", thresholdTime).
		Order("updated_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&recordings).Error
	if err != nil {
		return nil, 0, 0, 0, err
	}

	return recordings, total, failedCount, stuckCount, nil
}

// CountWorkspaceDocuments counts non-deleted document items belonging to a workspace.
func (r *Repositories) CountWorkspaceDocuments(ctx context.Context, workspaceID uuid.UUID) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&models.Recording{}).
		Where("workspace_id = ? AND item_type = ?", workspaceID, constants.RecordingItemTypeDocument).
		Count(&count).Error
	return count, err
}

// CreateRecordingAttachment links a document item to a parent recording (idempotent on duplicate link).
func (r *Repositories) CreateRecordingAttachment(ctx context.Context, recordingID, documentID uuid.UUID) error {
	att := &models.RecordingAttachment{
		ID:          uuid.New(),
		RecordingID: recordingID,
		DocumentID:  documentID,
		CreatedAt:   time.Now().UTC(),
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "recording_id"}, {Name: "document_id"}},
			DoNothing: true,
		}).
		Create(att).Error
}

// DeleteRecordingAttachment removes the attachment link between a recording and a document.
func (r *Repositories) DeleteRecordingAttachment(ctx context.Context, recordingID, documentID uuid.UUID) error {
	res := r.db.WithContext(ctx).
		Where("recording_id = ? AND document_id = ?", recordingID, documentID).
		Delete(&models.RecordingAttachment{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ListRecordingAttachments retrieves all active document attachments for a recording, preloading the Document record.
func (r *Repositories) ListRecordingAttachments(ctx context.Context, recordingID uuid.UUID) ([]models.RecordingAttachment, error) {
	var attachments []models.RecordingAttachment
	err := r.db.WithContext(ctx).
		Joins("JOIN recordings ON recordings.id = recording_attachments.document_id AND recordings.deleted_at IS NULL").
		Preload("Document").
		Where("recording_attachments.recording_id = ?", recordingID).
		Order("recording_attachments.created_at ASC").
		Find(&attachments).Error
	return attachments, err
}

// CountRecordingAttachments counts active document attachments linked to a recording.
func (r *Repositories) CountRecordingAttachments(ctx context.Context, recordingID uuid.UUID) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&models.RecordingAttachment{}).
		Joins("JOIN recordings ON recordings.id = recording_attachments.document_id AND recordings.deleted_at IS NULL").
		Where("recording_attachments.recording_id = ?", recordingID).
		Count(&count).Error
	return count, err
}

