package services_test

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code-base-golang/internal/dtos"
)

func TestService_SaveAssistantWorkspaceChatMessage_WithUsageMetrics(t *testing.T) {
	svc, mock, _, _ := setupChatTestService(t)

	userID := uuid.New()
	wsID := uuid.New()
	sessionID := uuid.New()

	mock.ExpectQuery(`SELECT \* FROM "workspace_chat_sessions"`).
		WithArgs(sessionID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "workspace_id", "user_id", "title"}).
			AddRow(sessionID, wsID, userID, "Test Session"))

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "workspace_chat_messages"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "workspace_chat_sessions"`)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	// Expect async AI usage log insert
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "ai_usage_logs"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
	mock.ExpectCommit().WillReturnError(nil)

	msg, err := svc.SaveAssistantWorkspaceChatMessage(
		context.Background(),
		wsID,
		sessionID,
		"Ringkasan rapat selesai.",
		nil,
		nil,
		dtos.ChatUsageMetrics{PromptTokens: 1234, LatencyMs: 850},
	)
	require.NoError(t, err)
	require.NotNil(t, msg)

	// Wait briefly for the async RecordAIUsageAsync goroutine to flush
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if err := mock.ExpectationsWereMet(); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	assert.NoError(t, mock.ExpectationsWereMet())
}
