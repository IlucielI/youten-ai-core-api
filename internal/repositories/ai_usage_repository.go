package repositories

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
)

// AIUsageFilter specifies filtering and pagination parameters for AI usage audit logs.
type AIUsageFilter struct {
	UserID      *uuid.UUID
	WorkspaceID *uuid.UUID
	RecordingID *uuid.UUID
	ServiceType string
	Provider    string
	ModelName   string
	StartDate   *time.Time
	EndDate     *time.Time
	Limit       int
	Offset      int
}

// scope applies active filter conditions to the GORM query.
func (f AIUsageFilter) scope(db *gorm.DB) *gorm.DB {
	if f.UserID != nil && *f.UserID != uuid.Nil {
		db = db.Where("user_id = ?", *f.UserID)
	}
	if f.WorkspaceID != nil && *f.WorkspaceID != uuid.Nil {
		db = db.Where("workspace_id = ?", *f.WorkspaceID)
	}
	if f.RecordingID != nil && *f.RecordingID != uuid.Nil {
		db = db.Where("recording_id = ?", *f.RecordingID)
	}
	if f.ServiceType != "" {
		db = db.Where("service_type = ?", f.ServiceType)
	}
	if f.Provider != "" {
		db = db.Where("provider = ?", f.Provider)
	}
	if f.ModelName != "" {
		db = db.Where("model_name = ?", f.ModelName)
	}
	if f.StartDate != nil {
		db = db.Where("created_at >= ?", *f.StartDate)
	}
	if f.EndDate != nil {
		db = db.Where("created_at <= ?", *f.EndDate)
	}
	return db
}

// CreateAIUsageLog records an immutable audit log entry for an AI operation.
func (r *Repositories) CreateAIUsageLog(ctx context.Context, log *models.AIUsageLog) error {
	if log == nil {
		return nil
	}
	return r.db.WithContext(ctx).Create(log).Error
}

// IncrementRecordingTokenUsage increments total_tokens_used in recordings atomically.
func (r *Repositories) IncrementRecordingTokenUsage(ctx context.Context, recordingID uuid.UUID, tokens int) error {
	if recordingID == uuid.Nil || tokens <= 0 {
		return nil
	}
	return r.db.WithContext(ctx).
		Model(&models.Recording{}).
		Where("id = ?", recordingID).
		Update("total_tokens_used", gorm.Expr("total_tokens_used + ?", tokens)).
		Error
}

type aiUsageAggregate struct {
	TotalPromptTokens     int64   `gorm:"column:total_prompt_tokens"`
	TotalCompletionTokens int64   `gorm:"column:total_completion_tokens"`
	TotalTokens           int64   `gorm:"column:total_tokens"`
	TotalAudioSeconds     float64 `gorm:"column:total_audio_seconds"`
}

// ListAIUsageLogsFiltered fetches paginated AI usage logs and aggregates summary totals across the filtered dataset.
func (r *Repositories) ListAIUsageLogsFiltered(ctx context.Context, f AIUsageFilter) ([]models.AIUsageLog, int64, dtos.AIUsageSummaryDTO, error) {
	var logs []models.AIUsageLog
	var total int64
	var summary dtos.AIUsageSummaryDTO

	baseQuery := r.db.WithContext(ctx).Model(&models.AIUsageLog{}).Scopes(f.scope)

	if err := baseQuery.Count(&total).Error; err != nil {
		return nil, 0, summary, err
	}

	var agg aiUsageAggregate
	err := r.db.WithContext(ctx).
		Model(&models.AIUsageLog{}).
		Scopes(f.scope).
		Select(
			"COALESCE(SUM(prompt_tokens), 0) AS total_prompt_tokens",
			"COALESCE(SUM(completion_tokens), 0) AS total_completion_tokens",
			"COALESCE(SUM(total_tokens), 0) AS total_tokens",
			"COALESCE(SUM(audio_seconds), 0) AS total_audio_seconds",
		).
		Scan(&agg).Error
	if err != nil {
		return nil, 0, summary, err
	}

	summary = dtos.AIUsageSummaryDTO{
		TotalPromptTokens:     agg.TotalPromptTokens,
		TotalCompletionTokens: agg.TotalCompletionTokens,
		TotalTokens:           agg.TotalTokens,
		TotalAudioSeconds:     agg.TotalAudioSeconds,
	}

	if f.Limit <= 0 {
		f.Limit = 20
	}

	err = r.db.WithContext(ctx).
		Model(&models.AIUsageLog{}).
		Scopes(f.scope).
		Preload("User").
		Preload("Recording").
		Preload("Workspace").
		Order("created_at DESC").
		Limit(f.Limit).
		Offset(f.Offset).
		Find(&logs).Error
	if err != nil {
		return nil, 0, summary, err
	}

	return logs, total, summary, nil
}

// UserAIUsageFilter specifies filtering and pagination parameters for user or workspace AI usage statistics.
type UserAIUsageFilter struct {
	WorkspaceID *uuid.UUID
	ServiceType string
	StartDate   *time.Time
	EndDate     *time.Time
	Limit       int
	Offset      int
}

// toAIUsageFilter converts a user/workspace filter into a scoped AIUsageFilter.
func (f UserAIUsageFilter) toAIUsageFilter(userID uuid.UUID) AIUsageFilter {
	filter := AIUsageFilter{
		ServiceType: f.ServiceType,
		StartDate:   f.StartDate,
		EndDate:     f.EndDate,
		Limit:       f.Limit,
		Offset:      f.Offset,
	}
	if f.WorkspaceID != nil && *f.WorkspaceID != uuid.Nil {
		filter.WorkspaceID = f.WorkspaceID
		return filter
	}
	filter.UserID = &userID
	return filter
}

type userAIUsageAggregate struct {
	TotalPromptTokens     int64   `gorm:"column:total_prompt_tokens"`
	TotalCompletionTokens int64   `gorm:"column:total_completion_tokens"`
	TotalTokens           int64   `gorm:"column:total_tokens"`
	TotalAudioSeconds     float64 `gorm:"column:total_audio_seconds"`
	TotalRequests         int64   `gorm:"column:total_requests"`
}

// UserAIUsageDailyModelRow represents daily AI usage metrics grouped by date, service type, and model name.
type UserAIUsageDailyModelRow struct {
	Date             string  `gorm:"column:date"`
	ServiceType      string  `gorm:"column:service_type"`
	ModelName        string  `gorm:"column:model_name"`
	PromptTokens     int64   `gorm:"column:prompt_tokens"`
	CompletionTokens int64   `gorm:"column:completion_tokens"`
	TotalTokens      int64   `gorm:"column:total_tokens"`
	AudioSeconds     float64 `gorm:"column:audio_seconds"`
	Requests         int64   `gorm:"column:requests"`
}

// GetUserAIUsageStats retrieves aggregated summary, daily per-model rows, service/model breakdown,
// paginated usage logs, and total count scoped to a user or workspace.
func (r *Repositories) GetUserAIUsageStats(
	ctx context.Context,
	userID uuid.UUID,
	f UserAIUsageFilter,
) (
	dtos.UserAIUsageSummaryDTO,
	[]UserAIUsageDailyModelRow,
	[]dtos.UserAIUsageBreakdownDTO,
	[]models.AIUsageLog,
	int64,
	error,
) {
	var summary dtos.UserAIUsageSummaryDTO
	var total int64

	scopeFilter := f.toAIUsageFilter(userID)

	if err := r.db.WithContext(ctx).
		Model(&models.AIUsageLog{}).
		Scopes(scopeFilter.scope).
		Count(&total).Error; err != nil {
		return summary, nil, nil, nil, 0, err
	}

	var agg userAIUsageAggregate
	if err := r.db.WithContext(ctx).
		Model(&models.AIUsageLog{}).
		Scopes(scopeFilter.scope).
		Select(
			"COALESCE(SUM(prompt_tokens), 0) AS total_prompt_tokens",
			"COALESCE(SUM(completion_tokens), 0) AS total_completion_tokens",
			"COALESCE(SUM(total_tokens), 0) AS total_tokens",
			"COALESCE(SUM(audio_seconds), 0) AS total_audio_seconds",
			"COUNT(*) AS total_requests",
		).
		Scan(&agg).Error; err != nil {
		return summary, nil, nil, nil, 0, err
	}

	summary = dtos.UserAIUsageSummaryDTO{
		TotalPromptTokens:     agg.TotalPromptTokens,
		TotalCompletionTokens: agg.TotalCompletionTokens,
		TotalTokens:           agg.TotalTokens,
		TotalAudioSeconds:     agg.TotalAudioSeconds,
		TotalRequests:         agg.TotalRequests,
	}

	var dailyRows []UserAIUsageDailyModelRow
	if err := r.db.WithContext(ctx).
		Model(&models.AIUsageLog{}).
		Scopes(scopeFilter.scope).
		Select(
			"TO_CHAR(DATE(created_at), 'YYYY-MM-DD') AS date",
			"service_type",
			"model_name",
			"COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens",
			"COALESCE(SUM(completion_tokens), 0) AS completion_tokens",
			"COALESCE(SUM(total_tokens), 0) AS total_tokens",
			"COALESCE(SUM(audio_seconds), 0) AS audio_seconds",
			"COUNT(*) AS requests",
		).
		Group("DATE(created_at), service_type, model_name").
		Order("DATE(created_at) ASC, service_type ASC, model_name ASC").
		Scan(&dailyRows).Error; err != nil {
		return summary, nil, nil, nil, 0, err
	}
	if dailyRows == nil {
		dailyRows = []UserAIUsageDailyModelRow{}
	}

	var breakdown []dtos.UserAIUsageBreakdownDTO
	if err := r.db.WithContext(ctx).
		Model(&models.AIUsageLog{}).
		Scopes(scopeFilter.scope).
		Select(
			"service_type",
			"model_name",
			"COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens",
			"COALESCE(SUM(completion_tokens), 0) AS completion_tokens",
			"COALESCE(SUM(total_tokens), 0) AS total_tokens",
			"COALESCE(SUM(audio_seconds), 0) AS audio_seconds",
			"COUNT(*) AS requests",
		).
		Group("service_type, model_name").
		Order("total_tokens DESC, requests DESC").
		Scan(&breakdown).Error; err != nil {
		return summary, nil, nil, nil, 0, err
	}
	if breakdown == nil {
		breakdown = []dtos.UserAIUsageBreakdownDTO{}
	}

	limit := scopeFilter.Limit
	if limit <= 0 {
		limit = 20
	}

	var logs []models.AIUsageLog
	if err := r.db.WithContext(ctx).
		Model(&models.AIUsageLog{}).
		Scopes(scopeFilter.scope).
		Preload("Recording").
		Order("created_at DESC").
		Limit(limit).
		Offset(scopeFilter.Offset).
		Find(&logs).Error; err != nil {
		return summary, nil, nil, nil, 0, err
	}

	return summary, dailyRows, breakdown, logs, total, nil
}
