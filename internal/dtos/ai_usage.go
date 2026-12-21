package dtos

import (
	"errors"
	"strings"
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/google/uuid"
)

// AIUsageRecordInput represents the input payload when logging AI model execution.
type AIUsageRecordInput struct {
	UserID           *uuid.UUID             `json:"user_id,omitempty"`
	WorkspaceID      *uuid.UUID             `json:"workspace_id,omitempty"`
	RecordingID      *uuid.UUID             `json:"recording_id,omitempty"`
	ServiceType      string                 `json:"service_type"`
	Provider         string                 `json:"provider"`
	ModelName        string                 `json:"model_name"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	TotalTokens      int                    `json:"total_tokens"`
	AudioSeconds     float64                `json:"audio_seconds"`
	LatencyMs        int                    `json:"latency_ms"`
	Metadata         map[string]interface{} `json:"metadata,omitempty"`
}

// AdminAIUsageFilter encapsulates query parameters for searching and filtering AI usage logs.
type AdminAIUsageFilter struct {
	UserID      *string `form:"user_id"`
	WorkspaceID *string `form:"workspace_id"`
	RecordingID *string `form:"recording_id"`
	ServiceType string  `form:"service_type"`
	Provider    string  `form:"provider"`
	ModelName   string  `form:"model_name"`
	StartDate   string  `form:"start_date"`
	EndDate     string  `form:"end_date"`
	Page        int     `form:"page"`
	Limit       int     `form:"limit"`
}

// SetDefaults assigns baseline pagination values.
func (f *AdminAIUsageFilter) SetDefaults() {
	if f.Page <= 0 {
		f.Page = 1
	}
	if f.Limit <= 0 {
		f.Limit = 20
	} else if f.Limit > 100 {
		f.Limit = 100
	}
}

// Validate validates the filter inputs.
func (f AdminAIUsageFilter) Validate() error {
	return validation.ValidateStruct(&f,
		validation.Field(&f.UserID, validation.When(f.UserID != nil && *f.UserID != "", is.UUID)),
		validation.Field(&f.WorkspaceID, validation.When(f.WorkspaceID != nil && *f.WorkspaceID != "", is.UUID)),
		validation.Field(&f.RecordingID, validation.When(f.RecordingID != nil && *f.RecordingID != "", is.UUID)),
	)
}

// AdminAIUsageItemDTO represents a single log entry in the admin audit response.
type AdminAIUsageItemDTO struct {
	ID               uuid.UUID              `json:"id"`
	UserID           *uuid.UUID             `json:"user_id,omitempty"`
	UserEmail        *string                `json:"user_email,omitempty"`
	WorkspaceID      *uuid.UUID             `json:"workspace_id,omitempty"`
	RecordingID      *uuid.UUID             `json:"recording_id,omitempty"`
	RecordingTitle   *string                `json:"recording_title,omitempty"`
	ServiceType      string                 `json:"service_type"`
	Provider         string                 `json:"provider"`
	ModelName        string                 `json:"model_name"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	TotalTokens      int                    `json:"total_tokens"`
	AudioSeconds     float64                `json:"audio_seconds"`
	LatencyMs        int                    `json:"latency_ms"`
	Metadata         map[string]interface{} `json:"metadata,omitempty"`
	CreatedAt        time.Time              `json:"created_at"`
}

// AIUsageSummaryDTO contains aggregated statistics across matching records.
type AIUsageSummaryDTO struct {
	TotalPromptTokens     int64   `json:"total_prompt_tokens"`
	TotalCompletionTokens int64   `json:"total_completion_tokens"`
	TotalTokens           int64   `json:"total_tokens"`
	TotalAudioSeconds     float64 `json:"total_audio_seconds"`
}

// AdminAIUsageResponse wraps the paginated audit logs with an overall summary.
type AdminAIUsageResponse struct {
	Items      []AdminAIUsageItemDTO `json:"items"`
	Summary    AIUsageSummaryDTO     `json:"summary"`
	Pagination PaginationMeta        `json:"pagination"`
}

// UserAIUsageFilter encapsulates query parameters for user or workspace AI usage statistics.
type UserAIUsageFilter struct {
	StartDate   string  `form:"start_date"`
	EndDate     string  `form:"end_date"`
	ServiceType string  `form:"service_type"`
	WorkspaceID *string `form:"workspace_id"`
	Page        int     `form:"page"`
	Limit       int     `form:"limit"`
}

// SetDefaults assigns baseline pagination values for user AI usage queries.
func (f *UserAIUsageFilter) SetDefaults() {
	if f.Page <= 0 {
		f.Page = 1
	}
	if f.Limit <= 0 {
		f.Limit = 20
	} else if f.Limit > 100 {
		f.Limit = 100
	}
}

// Validate validates the user AI usage filter inputs.
func (f UserAIUsageFilter) Validate() error {
	return validation.ValidateStruct(&f,
		validation.Field(&f.WorkspaceID, validation.When(f.WorkspaceID != nil && *f.WorkspaceID != "", is.UUID)),
		validation.Field(&f.StartDate, validation.When(strings.TrimSpace(f.StartDate) != "", validation.By(validateFlexibleDate))),
		validation.Field(&f.EndDate, validation.When(strings.TrimSpace(f.EndDate) != "", validation.By(validateFlexibleDate))),
		validation.Field(&f.Page, validation.Min(1)),
		validation.Field(&f.Limit, validation.Min(1), validation.Max(100)),
	)
}

func validateFlexibleDate(value interface{}) error {
	raw, ok := value.(string)
	if !ok {
		return errors.New("must be a valid date string")
	}
	trimmed := strings.TrimSpace(raw)
	if _, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return nil
	}
	if _, err := time.Parse("2006-01-02", trimmed); err == nil {
		return nil
	}
	return errors.New("must be a valid RFC3339 or YYYY-MM-DD date")
}

// UserAIUsageSummaryDTO contains aggregated AI usage KPIs for a user or workspace.
type UserAIUsageSummaryDTO struct {
	TotalPromptTokens     int64   `json:"total_prompt_tokens"`
	TotalCompletionTokens int64   `json:"total_completion_tokens"`
	TotalTokens           int64   `json:"total_tokens"`
	TotalAudioSeconds     float64 `json:"total_audio_seconds"`
	TotalRequests         int64   `json:"total_requests"`
	EstimatedCostUSD      float64 `json:"estimated_cost_usd"`
	EstimatedCostIDR      float64 `json:"estimated_cost_idr"`
	CurrencyRateUSDToIDR  float64 `json:"currency_rate_usd_to_idr"`
}

// UserAIUsageDailyDTO represents daily aggregated AI usage metrics.
type UserAIUsageDailyDTO struct {
	Date             string  `json:"date"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	AudioSeconds     float64 `json:"audio_seconds"`
	Requests         int64   `json:"requests"`
	EstimatedCostUSD float64 `json:"estimated_cost_usd"`
	EstimatedCostIDR float64 `json:"estimated_cost_idr"`
}

// UserAIUsageBreakdownDTO represents AI usage grouped by service type and model name.
type UserAIUsageBreakdownDTO struct {
	ServiceType      string  `json:"service_type"`
	ModelName        string  `json:"model_name"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	AudioSeconds     float64 `json:"audio_seconds"`
	Requests         int64   `json:"requests"`
	EstimatedCostUSD float64 `json:"estimated_cost_usd"`
	EstimatedCostIDR float64 `json:"estimated_cost_idr"`
}

// UserAIUsageItemDTO represents a single AI usage log entry for user-facing responses.
type UserAIUsageItemDTO struct {
	ID               uuid.UUID  `json:"id"`
	WorkspaceID      *uuid.UUID `json:"workspace_id,omitempty"`
	RecordingID      *uuid.UUID `json:"recording_id,omitempty"`
	RecordingTitle   *string    `json:"recording_title,omitempty"`
	ServiceType      string     `json:"service_type"`
	Provider         string     `json:"provider"`
	ModelName        string     `json:"model_name"`
	PromptTokens     int        `json:"prompt_tokens"`
	CompletionTokens int        `json:"completion_tokens"`
	TotalTokens      int        `json:"total_tokens"`
	AudioSeconds     float64    `json:"audio_seconds"`
	LatencyMs        int        `json:"latency_ms"`
	EstimatedCostUSD float64    `json:"estimated_cost_usd"`
	EstimatedCostIDR float64    `json:"estimated_cost_idr"`
	CreatedAt        time.Time  `json:"created_at"`
}

// ChatUsageMetrics carries optional token and latency measurements for streaming chat persistence.
type ChatUsageMetrics struct {
	PromptTokens int
	LatencyMs    int
}

// UserAIUsageResponse wraps user/workspace AI usage summary, trends, breakdown, and paginated items.
type UserAIUsageResponse struct {
	Summary    UserAIUsageSummaryDTO     `json:"summary"`
	DailyTrend []UserAIUsageDailyDTO     `json:"daily_trend"`
	Breakdown  []UserAIUsageBreakdownDTO `json:"breakdown"`
	Items      []UserAIUsageItemDTO      `json:"items"`
	Pagination PaginationMeta            `json:"pagination"`
}
