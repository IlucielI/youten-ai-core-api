package services

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	gormPostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"

	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/dtos"
	"code-base-golang/internal/repositories"
)

func setupTestAIUsageService(t *testing.T) (*Service, sqlmock.Sqlmock, func()) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		sqlDB.Close()
		t.Fatalf("failed to open gorm db: %v", err)
	}

	repo := repositories.New(gormDB)
	cfg := config.Config{
		LLMProvider: "omniroute",
		LLMModel:    "gpt-4o-mini",
	}

	svc := New(cfg, repo, nil)

	cleanup := func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("there were unfulfilled expectations: %s", err)
		}
		sqlDB.Close()
	}

	return svc, mock, cleanup
}

func TestService_RecordAIUsageSync(t *testing.T) {
	svc, mock, cleanup := setupTestAIUsageService(t)
	defer cleanup()

	ctx := context.Background()
	recID := uuid.New()
	userID := uuid.New()

	input := dtos.AIUsageRecordInput{
		UserID:           &userID,
		RecordingID:      &recID,
		ServiceType:      constants.AIServiceTypeLLMSummary.String(),
		PromptTokens:     120,
		CompletionTokens: 80,
		TotalTokens:      0, // should be auto-summed to 200
		AudioSeconds:     0,
		LatencyMs:        600,
	}

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "ai_usage_logs"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), time.Now()))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET "total_tokens_used"=total_tokens_used \+ \$1`).
		WithArgs(200, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.RecordAIUsageSync(ctx, input)
	assert.NoError(t, err)
}

func TestService_RecordAIUsageSync_EnrichesFromRecording(t *testing.T) {
	svc, mock, cleanup := setupTestAIUsageService(t)
	defer cleanup()

	ctx := context.Background()
	recID := uuid.New()
	userID := uuid.New()
	wsID := uuid.New()

	input := dtos.AIUsageRecordInput{
		RecordingID:      &recID,
		ServiceType:      constants.AIServiceTypeLLMSummary.String(),
		PromptTokens:     100,
		CompletionTokens: 50,
		TotalTokens:      150,
	}

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recordings" WHERE id = $1 AND "recordings"."deleted_at" IS NULL ORDER BY "recordings"."id" LIMIT $2`)).
		WithArgs(recID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "workspace_id"}).AddRow(recID, userID, wsID))

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "ai_usage_logs" ("user_id","workspace_id","recording_id","service_type","provider","model_name","prompt_tokens","completion_tokens","total_tokens","audio_seconds","latency_ms","metadata","created_at")`)).
		WithArgs(
			userID,
			wsID,
			recID,
			constants.AIServiceTypeLLMSummary.String(),
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
			100,
			50,
			150,
			0.0,
			0,
			sqlmock.AnyArg(),
			sqlmock.AnyArg(),
		).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), time.Now()))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "recordings" SET "total_tokens_used"=total_tokens_used \+ \$1`).
		WithArgs(150, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := svc.RecordAIUsageSync(ctx, input)
	assert.NoError(t, err)
}

func TestService_GetAdminAIUsageLogs(t *testing.T) {
	svc, mock, cleanup := setupTestAIUsageService(t)
	defer cleanup()

	ctx := context.Background()
	userID := uuid.New()
	recID := uuid.New()
	now := time.Now()
	filter := dtos.AdminAIUsageFilter{
		Page:        1,
		Limit:       10,
		ServiceType: "llm_summary",
	}

	// 1. Count
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "ai_usage_logs"`)).
		WithArgs("llm_summary").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	// 2. Aggregate
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(prompt_tokens\), 0\) AS total_prompt_tokens.*FROM "ai_usage_logs"`).
		WithArgs("llm_summary").
		WillReturnRows(sqlmock.NewRows([]string{"total_prompt_tokens", "total_completion_tokens", "total_tokens", "total_audio_seconds"}).
			AddRow(120, 80, 200, 0.0))

	// 3. Find logs
	logID := uuid.New()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ai_usage_logs" WHERE service_type = $1 ORDER BY created_at DESC LIMIT $2`)).
		WithArgs("llm_summary", 10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "recording_id", "service_type", "provider", "model_name", "total_tokens", "created_at"}).
			AddRow(logID, userID, recID, "llm_summary", "omniroute", "gpt-4o-mini", 200, now))

	// 4. Preload Recording
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recordings" WHERE "recordings"."id" = $1 AND "recordings"."deleted_at" IS NULL`)).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title"}).AddRow(recID, "Team Standup"))

	// 5. Preload User
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "users" WHERE "users"."id" = $1 AND "users"."deleted_at" IS NULL`)).
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email"}).AddRow(userID, "user@example.com"))

	resp, err := svc.GetAdminAIUsageLogs(ctx, filter)
	assert.NoError(t, err)
	assert.NotNil(t, resp)
	assert.Equal(t, int64(1), resp.Pagination.TotalItems)
	assert.Equal(t, int64(200), resp.Summary.TotalTokens)
	assert.Len(t, resp.Items, 1)
	assert.Equal(t, "user@example.com", *resp.Items[0].UserEmail)
	assert.Equal(t, "Team Standup", *resp.Items[0].RecordingTitle)
}

func TestService_GetUserAIUsageStats_UserScoped(t *testing.T) {
	svc, mock, cleanup := setupTestAIUsageService(t)
	defer cleanup()

	ctx := context.Background()
	userID := uuid.New()
	recID := uuid.New()
	logID := uuid.New()
	now := time.Now()

	filter := dtos.UserAIUsageFilter{
		StartDate:   "2026-12-01",
		EndDate:     "2026-12-16",
		ServiceType: "llm_summary",
		Page:        1,
		Limit:       10,
	}

	// 1. Count
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "ai_usage_logs" WHERE user_id = $1 AND service_type = $2 AND created_at >= $3 AND created_at <= $4`)).
		WithArgs(userID, "llm_summary", sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	// 2. Summary
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(prompt_tokens\), 0\) AS total_prompt_tokens.*FROM "ai_usage_logs"`).
		WithArgs(userID, "llm_summary", sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"total_prompt_tokens", "total_completion_tokens", "total_tokens", "total_audio_seconds", "total_requests"}).
			AddRow(120, 80, 200, 0.0, 1))

	// 3. Daily trend (per-model)
	mock.ExpectQuery(`SELECT TO_CHAR\(DATE\(created_at\), 'YYYY-MM-DD'\) AS date.*FROM "ai_usage_logs".*GROUP BY DATE\(created_at\), service_type, model_name`).
		WithArgs(userID, "llm_summary", sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"date", "service_type", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "audio_seconds", "requests"}).
			AddRow("2026-12-16", "llm_summary", "gpt-4o-mini", 120, 80, 200, 0.0, 1))

	// 4. Breakdown
	mock.ExpectQuery(`SELECT "service_type","model_name".*FROM "ai_usage_logs"`).
		WithArgs(userID, "llm_summary", sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"service_type", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "audio_seconds", "requests"}).
			AddRow("llm_summary", "gpt-4o-mini", 120, 80, 200, 0.0, 1))

	// 5. Find logs
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ai_usage_logs" WHERE user_id = $1 AND service_type = $2 AND created_at >= $3 AND created_at <= $4 ORDER BY created_at DESC LIMIT $5`)).
		WithArgs(userID, "llm_summary", sqlmock.AnyArg(), sqlmock.AnyArg(), 10).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "recording_id", "service_type", "provider", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "created_at"}).
			AddRow(logID, userID, recID, "llm_summary", "omniroute", "gpt-4o-mini", 120, 80, 200, now))

	// 6. Preload Recording
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recordings" WHERE "recordings"."id" = $1 AND "recordings"."deleted_at" IS NULL`)).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title"}).AddRow(recID, "Team Standup"))

	resp, err := svc.GetUserAIUsageStats(ctx, userID, filter)
	assert.NoError(t, err)
	assert.NotNil(t, resp)
	assert.Equal(t, int64(1), resp.Pagination.TotalItems)
	assert.Equal(t, int64(200), resp.Summary.TotalTokens)
	assert.Equal(t, int64(1), resp.Summary.TotalRequests)
	assert.Len(t, resp.DailyTrend, 1)
	assert.Len(t, resp.Breakdown, 1)
	assert.Len(t, resp.Items, 1)
	assert.NotNil(t, resp.Items[0].RecordingTitle)
	assert.Equal(t, "Team Standup", *resp.Items[0].RecordingTitle)
}

func TestService_GetUserAIUsageStats_WorkspaceAuthorized(t *testing.T) {
	svc, mock, cleanup := setupTestAIUsageService(t)
	defer cleanup()

	ctx := context.Background()
	userID := uuid.New()
	wsID := uuid.New()
	wsIDStr := wsID.String()

	// Membership check passes
	mock.ExpectQuery(`SELECT \* FROM "workspace_members" WHERE \(workspace_id = \$1 AND user_id = \$2\) AND "workspace_members"\."deleted_at" IS NULL`).
		WithArgs(wsID, userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "user_id", "role"}).
			AddRow(uuid.New(), wsID, userID, "member"))

	// 1. Count
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "ai_usage_logs" WHERE workspace_id = $1`)).
		WithArgs(wsID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))

	// 2. Summary
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(prompt_tokens\), 0\) AS total_prompt_tokens.*FROM "ai_usage_logs" WHERE workspace_id = \$1`).
		WithArgs(wsID).
		WillReturnRows(sqlmock.NewRows([]string{"total_prompt_tokens", "total_completion_tokens", "total_tokens", "total_audio_seconds", "total_requests"}).
			AddRow(0, 0, 0, 0.0, 0))

	// 3. Daily trend (per-model)
	mock.ExpectQuery(`SELECT TO_CHAR\(DATE\(created_at\), 'YYYY-MM-DD'\) AS date.*FROM "ai_usage_logs" WHERE workspace_id = \$1.*GROUP BY DATE\(created_at\), service_type, model_name`).
		WithArgs(wsID).
		WillReturnRows(sqlmock.NewRows([]string{"date", "service_type", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "audio_seconds", "requests"}))

	// 4. Breakdown
	mock.ExpectQuery(`SELECT "service_type","model_name".*FROM "ai_usage_logs" WHERE workspace_id = \$1`).
		WithArgs(wsID).
		WillReturnRows(sqlmock.NewRows([]string{"service_type", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "audio_seconds", "requests"}))

	// 5. Find logs
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ai_usage_logs" WHERE workspace_id = $1 ORDER BY created_at DESC LIMIT $2`)).
		WithArgs(wsID, 20).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	resp, err := svc.GetUserAIUsageStats(ctx, userID, dtos.UserAIUsageFilter{WorkspaceID: &wsIDStr})
	assert.NoError(t, err)
	assert.NotNil(t, resp)
	assert.Equal(t, int64(0), resp.Summary.TotalRequests)
}

func TestService_GetUserAIUsageStats_WorkspaceForbidden(t *testing.T) {
	svc, mock, cleanup := setupTestAIUsageService(t)
	defer cleanup()

	ctx := context.Background()
	userID := uuid.New()
	wsID := uuid.New()
	wsIDStr := wsID.String()

	mock.ExpectQuery(`SELECT \* FROM "workspace_members" WHERE \(workspace_id = \$1 AND user_id = \$2\) AND "workspace_members"\."deleted_at" IS NULL`).
		WithArgs(wsID, userID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	resp, err := svc.GetUserAIUsageStats(ctx, userID, dtos.UserAIUsageFilter{WorkspaceID: &wsIDStr})
	assert.Nil(t, resp)
	assert.ErrorIs(t, err, constants.ErrForbidden)
}

func TestService_GetUserAIUsageStats_Unauthorized(t *testing.T) {
	svc, _, cleanup := setupTestAIUsageService(t)
	defer cleanup()

	resp, err := svc.GetUserAIUsageStats(context.Background(), uuid.Nil, dtos.UserAIUsageFilter{})
	assert.Nil(t, resp)
	assert.ErrorIs(t, err, constants.ErrUnauthorized)
}

func TestService_GetUserAIUsageStats_CostAggregation(t *testing.T) {
	svc, mock, cleanup := setupTestAIUsageService(t)
	defer cleanup()

	svc.cfg.AIUSDToIDRRate = 16000
	ctx := context.Background()
	userID := uuid.New()
	now := time.Now()

	// 1. Count
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "ai_usage_logs" WHERE user_id = $1`)).
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

	// 2. Summary
	mock.ExpectQuery(`SELECT COALESCE\(SUM\(prompt_tokens\), 0\) AS total_prompt_tokens.*FROM "ai_usage_logs" WHERE user_id = \$1`).
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"total_prompt_tokens", "total_completion_tokens", "total_tokens", "total_audio_seconds", "total_requests"}).
			AddRow(1_000_000, 500_000, 1_500_000, 120.0, 2))

	// 3. Daily trend (per-model across two dates; same date has two models)
	mock.ExpectQuery(`SELECT TO_CHAR\(DATE\(created_at\), 'YYYY-MM-DD'\) AS date.*FROM "ai_usage_logs" WHERE user_id = \$1.*GROUP BY DATE\(created_at\), service_type, model_name`).
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"date", "service_type", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "audio_seconds", "requests"}).
			AddRow("2026-12-16", "llm_summary", "gpt-4o-mini", 1_000_000, 500_000, 1_500_000, 0.0, 1).
			AddRow("2026-12-16", "stt", "deepgram/nova-3", 0, 0, 0, 120.0, 1))

	// 4. Breakdown
	mock.ExpectQuery(`SELECT "service_type","model_name".*FROM "ai_usage_logs" WHERE user_id = \$1`).
		WithArgs(userID).
		WillReturnRows(sqlmock.NewRows([]string{"service_type", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "audio_seconds", "requests"}).
			AddRow("llm_summary", "gpt-4o-mini", 1_000_000, 500_000, 1_500_000, 0.0, 1).
			AddRow("stt", "deepgram/nova-3", 0, 0, 0, 120.0, 1))

	// 5. Paginated items
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ai_usage_logs" WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2`)).
		WithArgs(userID, 20).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "service_type", "provider", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "audio_seconds", "created_at"}).
			AddRow(uuid.New(), userID, "llm_summary", "openai", "gpt-4o-mini", 1_000_000, 500_000, 1_500_000, 0.0, now).
			AddRow(uuid.New(), userID, "stt", "deepgram", "deepgram/nova-3", 0, 0, 0, 120.0, now))

	resp, err := svc.GetUserAIUsageStats(ctx, userID, dtos.UserAIUsageFilter{})
	assert.NoError(t, err)
	assert.NotNil(t, resp)

	// gpt-4o-mini: (1M/1M)*0.15 + (0.5M/1M)*0.60 = 0.45 USD -> 7200 IDR
	// deepgram/nova-3: (120/60)*0.0043 = 0.0086 USD -> 138 IDR
	// Total: 0.4586 USD -> 7338 IDR
	assert.Equal(t, 16000.0, resp.Summary.CurrencyRateUSDToIDR)
	assert.Equal(t, 0.4586, resp.Summary.EstimatedCostUSD)
	assert.Equal(t, 7338.0, resp.Summary.EstimatedCostIDR)

	assert.Len(t, resp.Breakdown, 2)
	assert.Equal(t, 0.45, resp.Breakdown[0].EstimatedCostUSD)
	assert.Equal(t, 7200.0, resp.Breakdown[0].EstimatedCostIDR)
	assert.Equal(t, 0.0086, resp.Breakdown[1].EstimatedCostUSD)
	assert.Equal(t, 138.0, resp.Breakdown[1].EstimatedCostIDR)

	assert.Len(t, resp.DailyTrend, 1)
	assert.Equal(t, "2026-12-16", resp.DailyTrend[0].Date)
	assert.Equal(t, int64(2), resp.DailyTrend[0].Requests)
	assert.Equal(t, 0.4586, resp.DailyTrend[0].EstimatedCostUSD)
	assert.Equal(t, 7338.0, resp.DailyTrend[0].EstimatedCostIDR)

	assert.Len(t, resp.Items, 2)
	assert.Equal(t, 0.45, resp.Items[0].EstimatedCostUSD)
	assert.Equal(t, 7200.0, resp.Items[0].EstimatedCostIDR)
	assert.Equal(t, 0.0086, resp.Items[1].EstimatedCostUSD)
	assert.Equal(t, 138.0, resp.Items[1].EstimatedCostIDR)
}
