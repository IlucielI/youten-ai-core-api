package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"code-base-golang/internal/dtos"
	"code-base-golang/internal/pkg/ctxmeta"
)

func TestControllers_GetUserAIUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	userID := uuid.New()

	t.Run("success returns 200 with user AI usage stats", func(t *testing.T) {
		ctrls, mock, cleanup := setupTestControllers(t)
		defer cleanup()

		recID := uuid.New()
		logID := uuid.New()
		now := time.Now()

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "ai_usage_logs" WHERE user_id = $1`)).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		mock.ExpectQuery(`SELECT COALESCE\(SUM\(prompt_tokens\), 0\) AS total_prompt_tokens.*FROM "ai_usage_logs"`).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{"total_prompt_tokens", "total_completion_tokens", "total_tokens", "total_audio_seconds", "total_requests"}).
				AddRow(100, 50, 150, 0.0, 1))

		mock.ExpectQuery(`SELECT TO_CHAR\(DATE\(created_at\), 'YYYY-MM-DD'\) AS date.*FROM "ai_usage_logs"`).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{"date", "prompt_tokens", "completion_tokens", "total_tokens", "audio_seconds", "requests"}).
				AddRow("2026-12-16", 100, 50, 150, 0.0, 1))

		mock.ExpectQuery(`SELECT "service_type","model_name".*FROM "ai_usage_logs"`).
			WithArgs(userID).
			WillReturnRows(sqlmock.NewRows([]string{"service_type", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "audio_seconds", "requests"}).
				AddRow("llm_summary", "gpt-4o-mini", 100, 50, 150, 0.0, 1))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "ai_usage_logs" WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2`)).
			WithArgs(userID, 10).
			WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "recording_id", "service_type", "provider", "model_name", "prompt_tokens", "completion_tokens", "total_tokens", "created_at"}).
				AddRow(logID, userID, recID, "llm_summary", "openai", "gpt-4o-mini", 100, 50, 150, now))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recordings" WHERE "recordings"."id" = $1 AND "recordings"."deleted_at" IS NULL`)).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "title"}).AddRow(recID, "Architecture Sync"))

		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(ctxmeta.WithAuthUser(c.Request.Context(), ctxmeta.AuthUser{UserID: userID}))
			c.Next()
		})
		r.GET("/v1/usage/ai", ctrls.GetUserAIUsage)

		req := httptest.NewRequest(http.MethodGet, "/v1/usage/ai?page=1&limit=10", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d. Body: %s", w.Code, w.Body.String())
		}

		var envelope struct {
			Status string                   `json:"status"`
			Code   string                   `json:"code"`
			Data   dtos.UserAIUsageResponse `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}

		if envelope.Data.Summary.TotalTokens != 150 {
			t.Fatalf("expected total_tokens 150, got %d", envelope.Data.Summary.TotalTokens)
		}
		if len(envelope.Data.DailyTrend) != 1 {
			t.Fatalf("expected 1 daily trend entry, got %d", len(envelope.Data.DailyTrend))
		}
		if len(envelope.Data.Breakdown) != 1 {
			t.Fatalf("expected 1 breakdown entry, got %d", len(envelope.Data.Breakdown))
		}
		if len(envelope.Data.Items) != 1 || envelope.Data.Items[0].RecordingTitle == nil || *envelope.Data.Items[0].RecordingTitle != "Architecture Sync" {
			t.Fatalf("expected 1 item with recording title Architecture Sync, got %+v", envelope.Data.Items)
		}
	})

	t.Run("unauthorized without user context returns 401", func(t *testing.T) {
		ctrls, _, cleanup := setupTestControllers(t)
		defer cleanup()

		r := gin.New()
		r.GET("/v1/usage/ai", ctrls.GetUserAIUsage)

		req := httptest.NewRequest(http.MethodGet, "/v1/usage/ai", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected status 401, got %d", w.Code)
		}
	})

	t.Run("invalid query params returns 400", func(t *testing.T) {
		ctrls, _, cleanup := setupTestControllers(t)
		defer cleanup()

		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(ctxmeta.WithAuthUser(c.Request.Context(), ctxmeta.AuthUser{UserID: userID}))
			c.Next()
		})
		r.GET("/v1/usage/ai", ctrls.GetUserAIUsage)

		req := httptest.NewRequest(http.MethodGet, "/v1/usage/ai?workspace_id=invalid-uuid", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected status 400, got %d", w.Code)
		}
	})

	t.Run("non-member workspace returns 403", func(t *testing.T) {
		ctrls, mock, cleanup := setupTestControllers(t)
		defer cleanup()

		wsID := uuid.New()
		mock.ExpectQuery(`SELECT \* FROM "workspace_members" WHERE \(workspace_id = \$1 AND user_id = \$2\) AND "workspace_members"\."deleted_at" IS NULL`).
			WithArgs(wsID, userID, 1).
			WillReturnError(gorm.ErrRecordNotFound)

		r := gin.New()
		r.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(ctxmeta.WithAuthUser(c.Request.Context(), ctxmeta.AuthUser{UserID: userID}))
			c.Next()
		})
		r.GET("/v1/usage/ai", ctrls.GetUserAIUsage)

		req := httptest.NewRequest(http.MethodGet, "/v1/usage/ai?workspace_id="+wsID.String(), nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if w.Code != http.StatusForbidden {
			t.Fatalf("expected status 403, got %d. Body: %s", w.Code, w.Body.String())
		}
	})
}
