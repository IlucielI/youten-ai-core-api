package services

import (
	"context"
	"errors"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/models"
	"code-base-golang/internal/repositories"
)

// RecordAIUsageAsync dispatches AI execution audit logging in a non-blocking background goroutine.
// Panics within the goroutine are safely recovered to prevent application interruption.
func (s *Service) RecordAIUsageAsync(input dtos.AIUsageRecordInput) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[AI USAGE PANIC RECOVERED] failed to record AI usage: %v", r)
			}
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := s.RecordAIUsageSync(ctx, input); err != nil {
			log.Printf("[AI USAGE WARN] failed to record AI usage log: %v", err)
		}
	}()
}

// recordQueryEmbeddingUsage logs token and latency usage for a single RAG/search query embedding call.
func (s *Service) recordQueryEmbeddingUsage(userID, workspaceID, recordingID *uuid.UUID, query string, latencyMs int) {
	tokens := EstimateTokens(query)
	if tokens <= 0 {
		return
	}
	s.RecordAIUsageAsync(dtos.AIUsageRecordInput{
		UserID:       userID,
		WorkspaceID:  workspaceID,
		RecordingID:  recordingID,
		ServiceType:  constants.AIServiceTypeEmbedding.String(),
		ModelName:    s.cfg.EmbeddingModel,
		PromptTokens: tokens,
		TotalTokens:  tokens,
		LatencyMs:    latencyMs,
	})
}

// RecordAIUsageSync persists an AI operation ledger record and updates recording total token caches.
func (s *Service) RecordAIUsageSync(ctx context.Context, input dtos.AIUsageRecordInput) error {
	if s.repo == nil {
		return nil
	}

	totalTokens := input.TotalTokens
	if totalTokens == 0 && (input.PromptTokens > 0 || input.CompletionTokens > 0) {
		totalTokens = input.PromptTokens + input.CompletionTokens
	}

	modelName := input.ModelName
	if modelName == "" {
		modelName = s.cfg.LLMModel
		if modelName == "" {
			modelName = "unknown"
		}
	}

	provider := input.Provider
	if provider == "" {
		provider = ResolveAIProvider(modelName, s.cfg.LLMProvider)
	}

	serviceType := input.ServiceType
	if serviceType == "" {
		serviceType = constants.AIServiceTypeLLMSummary.String()
	}

	var metadata models.JSONMap
	if input.Metadata != nil {
		metadata = models.JSONMap(input.Metadata)
	}

	s.enrichAIUsageInputFromRecording(ctx, &input)

	usageLog := &models.AIUsageLog{
		UserID:           input.UserID,
		WorkspaceID:      input.WorkspaceID,
		RecordingID:      input.RecordingID,
		ServiceType:      serviceType,
		Provider:         provider,
		ModelName:        modelName,
		PromptTokens:     input.PromptTokens,
		CompletionTokens: input.CompletionTokens,
		TotalTokens:      totalTokens,
		AudioSeconds:     input.AudioSeconds,
		LatencyMs:        input.LatencyMs,
		Metadata:         metadata,
		CreatedAt:        time.Now(),
	}

	if err := s.repo.CreateAIUsageLog(ctx, usageLog); err != nil {
		return err
	}

	if input.RecordingID != nil && *input.RecordingID != uuid.Nil && totalTokens > 0 {
		return s.repo.IncrementRecordingTokenUsage(ctx, *input.RecordingID, totalTokens)
	}

	return nil
}

// enrichAIUsageInputFromRecording populates missing UserID and WorkspaceID from the parent recording when neither is set.
func (s *Service) enrichAIUsageInputFromRecording(ctx context.Context, input *dtos.AIUsageRecordInput) {
	if input == nil || input.RecordingID == nil || *input.RecordingID == uuid.Nil {
		return
	}
	if input.UserID != nil || input.WorkspaceID != nil {
		return
	}
	rec, err := s.repo.FindRecordingByID(ctx, *input.RecordingID)
	if err != nil || rec == nil {
		return
	}
	input.UserID = rec.UserID
	input.WorkspaceID = rec.WorkspaceID
}

// GetAdminAIUsageLogs returns paginated AI model usage logs with aggregate totals for CMS admin staff.
func (s *Service) GetAdminAIUsageLogs(ctx context.Context, f dtos.AdminAIUsageFilter) (*dtos.AdminAIUsageResponse, error) {
	f.SetDefaults()
	if err := f.Validate(); err != nil {
		return nil, err
	}

	repoFilter := repositories.AIUsageFilter{
		ServiceType: f.ServiceType,
		Provider:    f.Provider,
		ModelName:   f.ModelName,
		Limit:       f.Limit,
		Offset:      (f.Page - 1) * f.Limit,
	}

	if f.UserID != nil && *f.UserID != "" {
		if uid, err := uuid.Parse(*f.UserID); err == nil {
			repoFilter.UserID = &uid
		}
	}
	if f.WorkspaceID != nil && *f.WorkspaceID != "" {
		if wid, err := uuid.Parse(*f.WorkspaceID); err == nil {
			repoFilter.WorkspaceID = &wid
		}
	}
	if f.RecordingID != nil && *f.RecordingID != "" {
		if rid, err := uuid.Parse(*f.RecordingID); err == nil {
			repoFilter.RecordingID = &rid
		}
	}
	if f.StartDate != "" {
		if st, err := time.Parse(time.RFC3339, f.StartDate); err == nil {
			repoFilter.StartDate = &st
		}
	}
	if f.EndDate != "" {
		if et, err := time.Parse(time.RFC3339, f.EndDate); err == nil {
			repoFilter.EndDate = &et
		}
	}

	logs, total, summary, err := s.repo.ListAIUsageLogsFiltered(ctx, repoFilter)
	if err != nil {
		return nil, err
	}

	items := make([]dtos.AdminAIUsageItemDTO, len(logs))
	for i, l := range logs {
		var userEmail *string
		if l.User != nil && l.User.Email != "" {
			userEmail = &l.User.Email
		}
		var recTitle *string
		if l.Recording != nil && l.Recording.Title != "" {
			recTitle = &l.Recording.Title
		}

		var metaMap map[string]interface{}
		if l.Metadata != nil {
			metaMap = map[string]interface{}(l.Metadata)
		}

		items[i] = dtos.AdminAIUsageItemDTO{
			ID:               l.ID,
			UserID:           l.UserID,
			UserEmail:        userEmail,
			WorkspaceID:      l.WorkspaceID,
			RecordingID:      l.RecordingID,
			RecordingTitle:   recTitle,
			ServiceType:      l.ServiceType,
			Provider:         l.Provider,
			ModelName:        l.ModelName,
			PromptTokens:     l.PromptTokens,
			CompletionTokens: l.CompletionTokens,
			TotalTokens:      l.TotalTokens,
			AudioSeconds:     l.AudioSeconds,
			LatencyMs:        l.LatencyMs,
			Metadata:         metaMap,
			CreatedAt:        l.CreatedAt,
		}
	}

	return &dtos.AdminAIUsageResponse{
		Items:      items,
		Summary:    summary,
		Pagination: dtos.NewPaginationMeta(f.Page, f.Limit, total),
	}, nil
}

// GetUserAIUsageStats returns aggregated AI usage KPIs, daily trends, service/model breakdown,
// and paginated usage logs scoped to the authenticated user or an authorized workspace.
func (s *Service) GetUserAIUsageStats(ctx context.Context, userID uuid.UUID, filter dtos.UserAIUsageFilter) (*dtos.UserAIUsageResponse, error) {
	if userID == uuid.Nil {
		return nil, constants.ErrUnauthorized
	}

	filter.SetDefaults()
	if err := filter.Validate(); err != nil {
		return nil, constants.ErrBadRequest.WithMessage(err.Error())
	}

	repoFilter := repositories.UserAIUsageFilter{
		ServiceType: strings.TrimSpace(filter.ServiceType),
		Limit:       filter.Limit,
		Offset:      (filter.Page - 1) * filter.Limit,
	}

	if filter.WorkspaceID != nil && strings.TrimSpace(*filter.WorkspaceID) != "" {
		wsID, err := uuid.Parse(strings.TrimSpace(*filter.WorkspaceID))
		if err != nil {
			return nil, constants.ErrBadRequest.WithMessage("invalid workspace_id")
		}
		if _, err := s.repo.FindWorkspaceMember(ctx, wsID, userID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, constants.ErrForbidden
			}
			return nil, err
		}
		repoFilter.WorkspaceID = &wsID
	}

	if strings.TrimSpace(filter.StartDate) != "" {
		st, err := parseFlexibleDate(filter.StartDate, false)
		if err != nil {
			return nil, constants.ErrBadRequest.WithMessage(err.Error())
		}
		repoFilter.StartDate = st
	}

	if strings.TrimSpace(filter.EndDate) != "" {
		et, err := parseFlexibleDate(filter.EndDate, true)
		if err != nil {
			return nil, constants.ErrBadRequest.WithMessage(err.Error())
		}
		repoFilter.EndDate = et
	}

	summary, dailyRows, breakdown, logs, total, err := s.repo.GetUserAIUsageStats(ctx, userID, repoFilter)
	if err != nil {
		return nil, err
	}

	usdToIDR := s.resolveAIUSDToIDRRate()

	var totalCostUSD, totalCostIDR float64
	for i := range breakdown {
		usd, idr := EstimateAIUsageCost(
			breakdown[i].ServiceType,
			breakdown[i].ModelName,
			breakdown[i].PromptTokens,
			breakdown[i].CompletionTokens,
			breakdown[i].TotalTokens,
			breakdown[i].AudioSeconds,
			usdToIDR,
		)
		breakdown[i].EstimatedCostUSD = usd
		breakdown[i].EstimatedCostIDR = idr
		totalCostUSD += usd
		totalCostIDR += idr
	}
	summary.EstimatedCostUSD = math.Round(totalCostUSD*1e6) / 1e6
	summary.EstimatedCostIDR = math.Round(totalCostIDR)
	summary.CurrencyRateUSDToIDR = usdToIDR

	daily := rollupDailyAIUsage(dailyRows, usdToIDR)

	items := make([]dtos.UserAIUsageItemDTO, len(logs))
	for i, l := range logs {
		var recTitle *string
		if l.Recording != nil && l.Recording.Title != "" {
			recTitle = &l.Recording.Title
		}
		itemUSD, itemIDR := EstimateAIUsageCost(
			l.ServiceType,
			l.ModelName,
			int64(l.PromptTokens),
			int64(l.CompletionTokens),
			int64(l.TotalTokens),
			l.AudioSeconds,
			usdToIDR,
		)
		items[i] = dtos.UserAIUsageItemDTO{
			ID:               l.ID,
			WorkspaceID:      l.WorkspaceID,
			RecordingID:      l.RecordingID,
			RecordingTitle:   recTitle,
			ServiceType:      l.ServiceType,
			Provider:         l.Provider,
			ModelName:        l.ModelName,
			PromptTokens:     l.PromptTokens,
			CompletionTokens: l.CompletionTokens,
			TotalTokens:      l.TotalTokens,
			AudioSeconds:     l.AudioSeconds,
			LatencyMs:        l.LatencyMs,
			EstimatedCostUSD: itemUSD,
			EstimatedCostIDR: itemIDR,
			CreatedAt:        l.CreatedAt,
		}
	}

	return &dtos.UserAIUsageResponse{
		Summary:    summary,
		DailyTrend: daily,
		Breakdown:  breakdown,
		Items:      items,
		Pagination: dtos.NewPaginationMeta(filter.Page, filter.Limit, total),
	}, nil
}

func (s *Service) resolveAIUSDToIDRRate() float64 {
	if s.cfg.AIUSDToIDRRate > 0 {
		return s.cfg.AIUSDToIDRRate
	}
	return constants.DefaultAIUSDToIDRRate
}

func rollupDailyAIUsage(rows []repositories.UserAIUsageDailyModelRow, usdToIDR float64) []dtos.UserAIUsageDailyDTO {
	if len(rows) == 0 {
		return []dtos.UserAIUsageDailyDTO{}
	}

	byDate := make(map[string]*dtos.UserAIUsageDailyDTO)
	for _, row := range rows {
		usd, idr := EstimateAIUsageCost(
			row.ServiceType,
			row.ModelName,
			row.PromptTokens,
			row.CompletionTokens,
			row.TotalTokens,
			row.AudioSeconds,
			usdToIDR,
		)

		agg, exists := byDate[row.Date]
		if !exists {
			agg = &dtos.UserAIUsageDailyDTO{Date: row.Date}
			byDate[row.Date] = agg
		}
		agg.PromptTokens += row.PromptTokens
		agg.CompletionTokens += row.CompletionTokens
		agg.TotalTokens += row.TotalTokens
		agg.AudioSeconds += row.AudioSeconds
		agg.Requests += row.Requests
		agg.EstimatedCostUSD += usd
		agg.EstimatedCostIDR += idr
	}

	dates := make([]string, 0, len(byDate))
	for d := range byDate {
		dates = append(dates, d)
	}
	sort.Strings(dates)

	daily := make([]dtos.UserAIUsageDailyDTO, 0, len(dates))
	for _, d := range dates {
		agg := byDate[d]
		agg.EstimatedCostUSD = math.Round(agg.EstimatedCostUSD*1e6) / 1e6
		agg.EstimatedCostIDR = math.Round(agg.EstimatedCostIDR)
		daily = append(daily, *agg)
	}
	return daily
}

func parseFlexibleDate(raw string, endOfDay bool) (*time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return &t, nil
	}
	t, err := time.Parse("2006-01-02", trimmed)
	if err != nil {
		return nil, err
	}
	if endOfDay {
		t = time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, int(time.Second-time.Nanosecond), t.Location())
	}
	return &t, nil
}

// ResolveAIProvider extracts or infers provider identity from model names or fallback configs.
func ResolveAIProvider(modelName string, fallbackProvider string) string {
	lower := strings.ToLower(modelName)
	if strings.Contains(lower, "deepgram") {
		return "deepgram"
	}
	if strings.Contains(lower, "whisper") {
		return "whisper"
	}
	if strings.Contains(lower, "pyannote") {
		return "pyannote"
	}
	if strings.Contains(lower, "cf/") || strings.Contains(lower, "bge") {
		return "cloudflare"
	}
	if strings.Contains(lower, "gpt") || strings.Contains(lower, "openai") {
		return "openai"
	}
	if strings.Contains(lower, "gemini") {
		return "gemini"
	}
	if strings.Contains(lower, "claude") || strings.Contains(lower, "anthropic") {
		return "anthropic"
	}
	if fallbackProvider != "" {
		return fallbackProvider
	}
	return "omniroute"
}

// EstimateChatPromptTokens calculates estimated tokens across system prompt and conversation messages.
func EstimateChatPromptTokens(systemPrompt string, messages []dtos.ChatMessageInput) int {
	total := EstimateTokens(systemPrompt)
	for _, m := range messages {
		total += EstimateTokens(m.Content) + 4
	}
	return total
}

