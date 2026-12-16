package repositories

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/go-redis/redismock/v9"
	"github.com/google/uuid"
	gormPostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"

	"code-base-golang/internal/adapters/redis"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/models"
)

func TestRepositories_Accessors(t *testing.T) {
	sqlDB, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)

	if repo.DB() == nil {
		t.Error("expected non-nil DB")
	}

	var nilRepo *Repositories
	if nilRepo.DB() != nil {
		t.Error("expected nil DB for nil repo")
	}
	if nilRepo.Redis() != nil {
		t.Error("expected nil Redis for nil repo")
	}
}

func TestRepositories_PingDB(t *testing.T) {
	// 1. Nil repo
	var nilRepo *Repositories
	if err := nilRepo.PingDB(context.Background()); err == nil {
		t.Fatal("expected error on nil repo, got nil")
	}

	// 2. Nil db
	emptyRepo := New(nil)
	if err := emptyRepo.PingDB(context.Background()); err == nil {
		t.Fatal("expected error on nil db, got nil")
	}

	// 3. Valid sqlmock db
	sqlDB, mock, err := sqlmock.New(sqlmock.MonitorPingsOption(true))
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	mock.ExpectPing() // for gorm.Open

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)

	mock.ExpectPing() // for repo.PingDB
	if err := repo.PingDB(context.Background()); err != nil {
		t.Fatalf("unexpected error pinging db: %v", err)
	}

	mock.ExpectPing().WillReturnError(errors.New("db unreachable"))
	if err := repo.PingDB(context.Background()); err == nil {
		t.Fatal("expected error pinging broken db, got nil")
	}
}

func TestRepositories_PingRedis(t *testing.T) {
	// 1. Nil repo
	var nilRepo *Repositories
	if err := nilRepo.PingRedis(context.Background()); err == nil {
		t.Fatal("expected error on nil repo, got nil")
	}

	// 2. Nil redis
	emptyRepo := New(nil)
	if err := emptyRepo.PingRedis(context.Background()); err == nil {
		t.Fatal("expected error on nil redis, got nil")
	}

	// 3. Valid redismock
	rClient, rMock := redismock.NewClientMock()
	rdb := redis.NewWithClient(rClient)
	repo := New(nil, rdb)

	rMock.ExpectPing().SetVal("PONG")
	if err := repo.PingRedis(context.Background()); err != nil {
		t.Fatalf("unexpected error pinging redis: %v", err)
	}

	rMock.ExpectPing().SetErr(errors.New("redis timeout"))
	if err := repo.PingRedis(context.Background()); err == nil {
		t.Fatal("expected error on redis timeout, got nil")
	}
}

func TestRepositories_SummaryVersionOperations(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)
	recID := uuid.New()

	// 1. CountSummaryVersions
	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

	count, err := repo.CountSummaryVersions(context.Background(), recID)
	if err != nil {
		t.Fatalf("unexpected error counting summaries: %v", err)
	}
	if count != 2 {
		t.Errorf("expected count 2, got %d", count)
	}

	// 2. GetLatestSummaryVersion
	mock.ExpectQuery(`SELECT COALESCE\(MAX\(version\), 0\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(2))

	maxVer, err := repo.GetLatestSummaryVersion(context.Background(), recID)
	if err != nil {
		t.Fatalf("unexpected error getting max version: %v", err)
	}
	if maxVer != 2 {
		t.Errorf("expected maxVer 2, got %d", maxVer)
	}

	// 3. SaveNewSummaryVersion - Success (incrementing to version 3)
	summary := models.Summary{
		ID:               uuid.New(),
		RecordingID:      recID,
		TemplateCategory: "GENERAL",
		StructuredData:   models.JSONMap{"summary": "test"},
		MarkdownContent:  "# Summary",
	}

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`SELECT COALESCE\(MAX\(version\), 0\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(2))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 2))
	mock.ExpectQuery(`INSERT INTO "summaries"`).
		WithArgs(recID, "GENERAL", nil, 3, true, sqlmock.AnyArg(), "# Summary", summary.ID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(summary.ID, time.Now(), time.Now()))
	mock.ExpectCommit()

	if err := repo.SaveNewSummaryVersion(context.Background(), &summary); err != nil {
		t.Fatalf("unexpected error saving new summary version: %v", err)
	}
	if summary.Version != 3 {
		t.Errorf("expected version 3, got %d", summary.Version)
	}
	if !summary.IsActive {
		t.Errorf("expected is_active true, got %v", summary.IsActive)
	}

	// 4. SaveNewSummaryVersion - Version Cap Reached (count >= 5)
	summaryOverLimit := models.Summary{
		ID:               uuid.New(),
		RecordingID:      recID,
		TemplateCategory: "GENERAL",
	}

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM "summaries" WHERE recording_id = \$1`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(5))
	mock.ExpectRollback()

	err = repo.SaveNewSummaryVersion(context.Background(), &summaryOverLimit)
	if err == nil {
		t.Fatal("expected error when limit reached, got nil")
	}

	// 5. ListSummaryVersions - ordered by version ASC
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 ORDER BY version ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active"}).
			AddRow(uuid.New(), recID, 1, false).
			AddRow(uuid.New(), recID, 2, true))

	versions, err := repo.ListSummaryVersions(context.Background(), recID)
	if err != nil {
		t.Fatalf("unexpected error listing summary versions: %v", err)
	}
	if len(versions) != 2 {
		t.Fatalf("expected 2 versions, got %d", len(versions))
	}
	if versions[0].Version != 1 || versions[1].Version != 2 {
		t.Errorf("expected versions in ASC order (1, 2), got (%d, %d)", versions[0].Version, versions[1].Version)
	}

	// 6. ActivateSummaryVersion - Success by UUID
	targetSumID := uuid.New()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND id = \$2.*LIMIT \$3`).
		WithArgs(recID, targetSumID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active"}).
			AddRow(targetSumID, recID, 1, false))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE recording_id = \$3`).
		WithArgs(false, sqlmock.AnyArg(), recID).
		WillReturnResult(sqlmock.NewResult(1, 2))
	mock.ExpectExec(`UPDATE "summaries" SET "is_active"=\$1,"updated_at"=\$2 WHERE id = \$3`).
		WithArgs(true, sqlmock.AnyArg(), targetSumID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	actSum, err := repo.ActivateSummaryVersion(context.Background(), recID, targetSumID.String())
	if err != nil {
		t.Fatalf("unexpected error activating summary version: %v", err)
	}
	if !actSum.IsActive {
		t.Errorf("expected activated summary is_active = true, got %v", actSum.IsActive)
	}

	// 7. ActivateSummaryVersion - Target Version Not Found
	missingSumID := uuid.New()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND id = \$2.*LIMIT \$3`).
		WithArgs(recID, missingSumID, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectRollback()

	_, err = repo.ActivateSummaryVersion(context.Background(), recID, missingSumID.String())
	if !errors.Is(err, constants.ErrSummaryNotFound) {
		t.Fatalf("expected ErrSummaryNotFound, got %v", err)
	}

	// 8. UpdateSummaryVersion - Success by UUID
	updatedData := models.JSONMap{"summary": "edited summary"}
	updatedMD := "## Edited Summary"
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND id = \$2.*LIMIT \$3`).
		WithArgs(recID, targetSumID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active"}).
			AddRow(targetSumID, recID, 1, true))
	mock.ExpectExec(`UPDATE "summaries" SET "markdown_content"=\$1,"structured_data"=\$2,"updated_at"=\$3 WHERE id = \$4`).
		WithArgs(updatedMD, sqlmock.AnyArg(), sqlmock.AnyArg(), targetSumID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	updSum, err := repo.UpdateSummaryVersion(context.Background(), recID, targetSumID.String(), updatedData, updatedMD)
	if err != nil {
		t.Fatalf("unexpected error updating summary version: %v", err)
	}
	if updSum.MarkdownContent != updatedMD || updSum.StructuredData["summary"] != "edited summary" {
		t.Errorf("unexpected updated summary: %+v", updSum)
	}

	// 9. UpdateSummaryVersion - Success by Version Number
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND version = \$2.*LIMIT \$3`).
		WithArgs(recID, 2, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "version", "is_active"}).
			AddRow(targetSumID, recID, 2, false))
	mock.ExpectExec(`UPDATE "summaries" SET "markdown_content"=\$1,"structured_data"=\$2,"updated_at"=\$3 WHERE id = \$4`).
		WithArgs(updatedMD, sqlmock.AnyArg(), sqlmock.AnyArg(), targetSumID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	updSumByVer, err := repo.UpdateSummaryVersion(context.Background(), recID, "2", updatedData, updatedMD)
	if err != nil {
		t.Fatalf("unexpected error updating summary version by number: %v", err)
	}
	if updSumByVer.Version != 2 {
		t.Errorf("expected version 2, got %d", updSumByVer.Version)
	}

	// 10. UpdateSummaryVersion - Not Found
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT \* FROM "summaries" WHERE recording_id = \$1 AND id = \$2.*LIMIT \$3`).
		WithArgs(recID, missingSumID, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectRollback()

	_, err = repo.UpdateSummaryVersion(context.Background(), recID, missingSumID.String(), updatedData, updatedMD)
	if !errors.Is(err, constants.ErrSummaryNotFound) {
		t.Fatalf("expected ErrSummaryNotFound, got %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_InlineCommentOperations(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open gorm db: %v", err)
	}

	repo := New(gormDB, nil)
	recID := uuid.New()
	commID := uuid.New()

	comment := models.InlineComment{
		ID:           commID,
		RecordingID:  recID,
		TimestampSec: 10.5,
		AuthorName:   "Bayu",
		CommentText:  "Action item here",
	}

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "inline_comments"`).
		WithArgs(recID, nil, nil, 10.5, nil, "Bayu", "Action item here", nil, commID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(commID, time.Now(), time.Now()))
	mock.ExpectCommit()

	if err := repo.CreateInlineComment(context.Background(), &comment); err != nil {
		t.Fatalf("unexpected error creating inline comment: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_ListInlineCommentsByRecordingID(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open gorm db: %v", err)
	}

	repo := New(gormDB, nil)
	recID := uuid.New()
	commID := uuid.New()
	replyID := uuid.New()

	mock.ExpectQuery(`SELECT \* FROM "inline_comments" WHERE recording_id = \$1 AND parent_id IS NULL ORDER BY timestamp_sec ASC, created_at ASC`).
		WithArgs(recID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "timestamp_sec", "comment_text", "parent_id"}).
			AddRow(commID, recID, 12.0, "Top level comment", nil))

	mock.ExpectQuery(`SELECT \* FROM "comment_mentions" WHERE "comment_mentions"\."comment_id" = \$1`).
		WithArgs(commID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "comment_id"}))

	mock.ExpectQuery(`SELECT \* FROM "inline_comments" WHERE "inline_comments"\."parent_id" = \$1`).
		WithArgs(commID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "timestamp_sec", "comment_text", "parent_id"}).
			AddRow(replyID, recID, 12.0, "Child reply", commID))

	mock.ExpectQuery(`SELECT \* FROM "comment_mentions" WHERE "comment_mentions"\."comment_id" = \$1`).
		WithArgs(replyID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "comment_id"}))

	comments, err := repo.ListInlineCommentsByRecordingID(context.Background(), recID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(comments) != 1 {
		t.Fatalf("expected 1 top-level comment, got %d", len(comments))
	}
	if len(comments[0].Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(comments[0].Replies))
	}
	if comments[0].Replies[0].ID != replyID {
		t.Errorf("expected reply ID %v, got %v", replyID, comments[0].Replies[0].ID)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_DeleteInlineComment(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open gorm db: %v", err)
	}

	repo := New(gormDB, nil)
	commID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM "inline_comments" WHERE id = \$1`).
		WithArgs(commID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := repo.DeleteInlineComment(context.Background(), commID); err != nil {
		t.Fatalf("unexpected error deleting comment: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_AggregateWorkspaceSpeakers(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)
	userID := uuid.New()
	now := time.Now().Truncate(time.Second)

	expectedSQL := regexp.QuoteMeta(`SELECT ts.speaker_name AS name, COUNT(DISTINCT ts.recording_id) AS total_meetings, COALESCE(SUM(GREATEST(0, ts.end_time - ts.start_time)), 0) AS total_talk_time, MAX(r.created_at) AS last_active FROM transcript_segments ts JOIN recordings r ON ts.recording_id = r.id WHERE r.user_id = $1 AND r.deleted_at IS NULL AND TRIM(ts.speaker_name) != '' GROUP BY "ts"."speaker_name" ORDER BY total_meetings DESC, total_talk_time DESC, name ASC`)

	t.Run("success with multiple speakers", func(t *testing.T) {
		rows := sqlmock.NewRows([]string{"name", "total_meetings", "total_talk_time", "last_active"}).
			AddRow("Alice", 3, 450.5, now).
			AddRow("Bob", 1, 120.0, now.Add(-time.Hour))

		mock.ExpectQuery(expectedSQL).
			WithArgs(userID).
			WillReturnRows(rows)

		stats, err := repo.AggregateWorkspaceSpeakers(context.Background(), userID)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(stats) != 2 {
			t.Fatalf("expected 2 stats, got %d", len(stats))
		}
		if stats[0].Name != "Alice" || stats[0].TotalMeetings != 3 || stats[0].TotalTalkTime != 450.5 {
			t.Errorf("unexpected stat 0: %+v", stats[0])
		}
		if stats[1].Name != "Bob" || stats[1].TotalMeetings != 1 || stats[1].TotalTalkTime != 120.0 {
			t.Errorf("unexpected stat 1: %+v", stats[1])
		}
	})

	t.Run("database error", func(t *testing.T) {
		mock.ExpectQuery(expectedSQL).
			WithArgs(userID).
			WillReturnError(errors.New("db query error"))

		stats, err := repo.AggregateWorkspaceSpeakers(context.Background(), userID)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if stats != nil {
			t.Fatalf("expected nil stats on error, got: %+v", stats)
		}
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_Waitlist(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)

	t.Run("upsert waitlist success", func(t *testing.T) {
		entry := &models.BotWaitlist{
			ID:          uuid.New(),
			Email:       "test@example.com",
			Platform:    "zoom",
			CompanySize: "11-50",
			Status:      "PENDING",
			CreatedAt:   time.Now(),
			UpdatedAt:   time.Now(),
		}

		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "bot_waitlists"`).
			WithArgs(entry.Email, entry.Platform, entry.CompanySize, entry.Status, entry.ID, sqlmock.AnyArg(), sqlmock.AnyArg()).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(entry.ID, entry.CreatedAt, entry.UpdatedAt))
		mock.ExpectCommit()

		saved, err := repo.UpsertBotWaitlist(context.Background(), entry)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if saved == nil || saved.Email != "test@example.com" {
			t.Fatalf("unexpected saved entry: %+v", saved)
		}
	})

	t.Run("upsert waitlist error", func(t *testing.T) {
		entry := &models.BotWaitlist{
			ID:    uuid.New(),
			Email: "err@example.com",
		}

		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "bot_waitlists"`).
			WillReturnError(errors.New("db insert error"))
		mock.ExpectRollback()

		saved, err := repo.UpsertBotWaitlist(context.Background(), entry)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if saved != nil {
			t.Fatalf("expected nil on error, got: %+v", saved)
		}
	})

	t.Run("find by email success", func(t *testing.T) {
		rows := sqlmock.NewRows([]string{"id", "email", "platform", "company_size", "status"}).
			AddRow(uuid.New(), "found@example.com", "google_meet", "1-10", "PENDING")

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "bot_waitlists" WHERE LOWER(email) = LOWER($1) ORDER BY "bot_waitlists"."id" LIMIT $2`)).
			WithArgs("found@example.com", 1).
			WillReturnRows(rows)

		found, err := repo.FindBotWaitlistByEmail(context.Background(), "found@example.com")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if found == nil || found.Email != "found@example.com" {
			t.Fatalf("unexpected found entry: %+v", found)
		}
	})

	t.Run("find by email not found", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "bot_waitlists" WHERE LOWER(email) = LOWER($1) ORDER BY "bot_waitlists"."id" LIMIT $2`)).
			WithArgs("missing@example.com", 1).
			WillReturnRows(sqlmock.NewRows([]string{"id", "email"}))

		found, err := repo.FindBotWaitlistByEmail(context.Background(), "missing@example.com")
		if err != nil {
			t.Fatalf("unexpected error on not found: %v", err)
		}
		if found != nil {
			t.Fatalf("expected nil when not found, got: %+v", found)
		}
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_ClientApp(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)
	appID := uuid.New()
	clientID := "client-app"

	t.Run("CreateClientApp success", func(t *testing.T) {
		mock.ExpectBegin()
		retRows := sqlmock.NewRows([]string{"id", "allowed_scopes", "created_at", "updated_at"}).
			AddRow(appID, []byte(`["recordings:create"]`), time.Now(), time.Now())
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "client_apps"`)).
			WillReturnRows(retRows)
		mock.ExpectCommit()

		app := &models.ClientApp{
			ID:               appID,
			ClientID:         clientID,
			ClientSecretHash: "hashed",
			Name:             "Official Client",
			AllowedScopes:    []byte(`["recordings:create"]`),
			IsActive:         true,
		}
		if err := repo.CreateClientApp(context.Background(), app); err != nil {
			t.Fatalf("unexpected error creating client app: %v", err)
		}
	})

	t.Run("FindClientAppByID success", func(t *testing.T) {
		rows := sqlmock.NewRows([]string{"id", "client_id", "name", "is_active"}).
			AddRow(appID, clientID, "Official Client", true)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "client_apps" WHERE id = $1 ORDER BY "client_apps"."id" LIMIT $2`)).
			WithArgs(appID, 1).
			WillReturnRows(rows)

		found, err := repo.FindClientAppByID(context.Background(), appID)
		if err != nil {
			t.Fatalf("unexpected error finding client app by ID: %v", err)
		}
		if found == nil || found.ClientID != clientID {
			t.Fatalf("unexpected client app: %+v", found)
		}
	})

	t.Run("FindClientAppByClientID success", func(t *testing.T) {
		rows := sqlmock.NewRows([]string{"id", "client_id", "name", "is_active"}).
			AddRow(appID, clientID, "Official Client", true)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "client_apps" WHERE client_id = $1 ORDER BY "client_apps"."id" LIMIT $2`)).
			WithArgs(clientID, 1).
			WillReturnRows(rows)

		found, err := repo.FindClientAppByClientID(context.Background(), clientID)
		if err != nil {
			t.Fatalf("unexpected error finding client app by client ID: %v", err)
		}
		if found == nil || found.ID != appID {
			t.Fatalf("unexpected client app: %+v", found)
		}
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_UserRole(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)
	roleID := uuid.New()
	userID := uuid.New()

	t.Run("CreateUserRole success", func(t *testing.T) {
		mock.ExpectBegin()
		retRows := sqlmock.NewRows([]string{"id", "permissions", "created_at", "updated_at"}).
			AddRow(roleID, []byte(`["recordings:create"]`), time.Now(), time.Now())
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "user_roles"`)).
			WillReturnRows(retRows)
		mock.ExpectCommit()

		role := &models.UserRole{
			ID:          roleID,
			Name:        "Free Member",
			Code:        "FREE",
			Permissions: []byte(`["recordings:create"]`),
			DailyQuota:  5,
			IsDefault:   true,
		}
		if err := repo.CreateUserRole(context.Background(), role); err != nil {
			t.Fatalf("unexpected error creating user role: %v", err)
		}
	})

	t.Run("FindUserRoleByID success", func(t *testing.T) {
		rows := sqlmock.NewRows([]string{"id", "name", "code", "daily_quota", "is_default"}).
			AddRow(roleID, "Free Member", "FREE", 5, true)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "user_roles" WHERE id = $1 ORDER BY "user_roles"."id" LIMIT $2`)).
			WithArgs(roleID, 1).
			WillReturnRows(rows)

		found, err := repo.FindUserRoleByID(context.Background(), roleID)
		if err != nil {
			t.Fatalf("unexpected error finding user role by ID: %v", err)
		}
		if found == nil || found.Code != "FREE" {
			t.Fatalf("unexpected user role: %+v", found)
		}
	})

	t.Run("FindUserRoleByCode success", func(t *testing.T) {
		rows := sqlmock.NewRows([]string{"id", "name", "code", "daily_quota", "is_default"}).
			AddRow(roleID, "Free Member", "FREE", 5, true)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "user_roles" WHERE UPPER(code) = UPPER($1) ORDER BY "user_roles"."id" LIMIT $2`)).
			WithArgs("free", 1).
			WillReturnRows(rows)

		found, err := repo.FindUserRoleByCode(context.Background(), "free")
		if err != nil {
			t.Fatalf("unexpected error finding user role by code: %v", err)
		}
		if found == nil || found.ID != roleID {
			t.Fatalf("unexpected user role: %+v", found)
		}
	})

	t.Run("FindDefaultUserRole success", func(t *testing.T) {
		rows := sqlmock.NewRows([]string{"id", "name", "code", "daily_quota", "is_default"}).
			AddRow(roleID, "Free Member", "FREE", 5, true)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "user_roles" WHERE is_default = TRUE ORDER BY "user_roles"."id" LIMIT $1`)).
			WithArgs(1).
			WillReturnRows(rows)

		found, err := repo.FindDefaultUserRole(context.Background())
		if err != nil {
			t.Fatalf("unexpected error finding default user role: %v", err)
		}
		if found == nil || !found.IsDefault {
			t.Fatalf("unexpected default user role: %+v", found)
		}
	})

	t.Run("ListUserRoles success", func(t *testing.T) {
		rows := sqlmock.NewRows([]string{"id", "name", "code", "daily_quota", "is_default"}).
			AddRow(roleID, "Free Member", "FREE", 5, true).
			AddRow(uuid.New(), "Pro Member", "PRO", 25, false)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "user_roles" ORDER BY is_default DESC, daily_quota ASC, created_at ASC`)).
			WillReturnRows(rows)

		roles, err := repo.ListUserRoles(context.Background())
		if err != nil {
			t.Fatalf("unexpected error listing user roles: %v", err)
		}
		if len(roles) != 2 {
			t.Fatalf("expected 2 roles, got %d", len(roles))
		}
	})

	t.Run("ListUserRolesPaginated success", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "user_roles" WHERE name ILIKE $1 OR code ILIKE $2 OR description ILIKE $3`)).
			WithArgs("%pro%", "%pro%", "%pro%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "user_roles" WHERE name ILIKE $1 OR code ILIKE $2 OR description ILIKE $3 ORDER BY is_default DESC, daily_quota ASC, created_at ASC LIMIT $4`)).
			WithArgs("%pro%", "%pro%", "%pro%", 10).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "code", "daily_quota", "is_default"}).
				AddRow(uuid.New(), "Pro Member", "PRO", 25, false))

		roles, total, err := repo.ListUserRolesPaginated(context.Background(), ListUserRolesQuery{
			Search: "pro",
			Offset: 0,
			Limit:  10,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 1 || len(roles) != 1 {
			t.Fatalf("expected 1 role and total 1, got len=%d total=%d", len(roles), total)
		}
	})

	t.Run("UpdateUserRole success", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`UPDATE "user_roles" SET`)).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		role := &models.UserRole{
			ID:          roleID,
			Name:        "Free Member Updated",
			Code:        "FREE",
			Permissions: []byte(`["recordings:create"]`),
			DailyQuota:  10,
			IsDefault:   true,
		}
		if err := repo.UpdateUserRole(context.Background(), role); err != nil {
			t.Fatalf("unexpected error updating user role: %v", err)
		}
	})

	t.Run("UpdateUserRoleID success", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "users" SET "role_id"=\$1,"updated_at"=\$2 WHERE`).
			WithArgs(roleID, sqlmock.AnyArg(), userID).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		if err := repo.UpdateUserRoleID(context.Background(), userID, roleID); err != nil {
			t.Fatalf("unexpected error updating user role ID: %v", err)
		}
	})

	t.Run("UpdateUserMaxFileSizeMB success", func(t *testing.T) {
		maxSize := 1024
		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "users" SET "max_file_size_mb"=\$1,"updated_at"=\$2 WHERE id = \$3 AND "users"\."deleted_at" IS NULL`).
			WithArgs(maxSize, sqlmock.AnyArg(), userID).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		if err := repo.UpdateUserMaxFileSizeMB(context.Background(), userID, &maxSize); err != nil {
			t.Fatalf("unexpected error updating user max file size: %v", err)
		}
	})

	t.Run("FindUserRoleByName success", func(t *testing.T) {
		rows := sqlmock.NewRows([]string{"id", "name", "code", "daily_quota", "is_default"}).
			AddRow(roleID, "Free Member", "FREE", 5, true)

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "user_roles" WHERE LOWER(name) = LOWER($1) ORDER BY "user_roles"."id" LIMIT $2`)).
			WithArgs("Free Member", 1).
			WillReturnRows(rows)

		found, err := repo.FindUserRoleByName(context.Background(), "Free Member")
		if err != nil {
			t.Fatalf("unexpected error finding user role by name: %v", err)
		}
		if found == nil || found.ID != roleID {
			t.Fatalf("unexpected user role: %+v", found)
		}
	})

	t.Run("ClearDefaultUserRoles success", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec(`UPDATE "user_roles" SET "is_default"=\$1,"updated_at"=\$2 WHERE is_default = TRUE AND id != \$3`).
			WithArgs(false, sqlmock.AnyArg(), roleID).
			WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()

		if err := repo.ClearDefaultUserRoles(context.Background(), roleID); err != nil {
			t.Fatalf("unexpected error clearing default user roles: %v", err)
		}
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_AdminRole_ListRolesPaginated(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)
	roleID := uuid.New()
	now := time.Now()

	t.Run("ListRolesPaginated success with search and ordering", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "admin_roles" WHERE name ILIKE $1 OR description ILIKE $2`)).
			WithArgs("%admin%", "%admin%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "admin_roles" WHERE name ILIKE $1 OR description ILIKE $2 ORDER BY is_system DESC, name ASC LIMIT $3`)).
			WithArgs("%admin%", "%admin%", 10).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "permissions", "is_system", "created_at", "updated_at"}).
				AddRow(roleID, "Super Admin", "Root administrator", []byte(`["*"]`), true, now, now))

		roles, total, err := repo.ListRolesPaginated(context.Background(), ListRolesQuery{
			Search: "admin",
			Offset: 0,
			Limit:  10,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 1 {
			t.Fatalf("expected total 1, got %d", total)
		}
		if len(roles) != 1 {
			t.Fatalf("expected 1 role, got %d", len(roles))
		}
		if roles[0].Name != "Super Admin" {
			t.Errorf("expected role name Super Admin, got %s", roles[0].Name)
		}
	})

	t.Run("ListRoles success ordering system roles first", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "admin_roles" ORDER BY is_system DESC, name ASC`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "permissions", "is_system", "created_at", "updated_at"}).
				AddRow(roleID, "Super Admin", "Root administrator", []byte(`["*"]`), true, now, now))

		roles, err := repo.ListRoles(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(roles) != 1 {
			t.Fatalf("expected 1 role, got %d", len(roles))
		}
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_TemplatesPaginated(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)

	t.Run("ListTemplatesPaginated with search", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "templates" WHERE name ILIKE $1 OR category_key ILIKE $2 OR description ILIKE $3`)).
			WithArgs("%meeting%", "%meeting%", "%meeting%").
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "templates" WHERE name ILIKE $1 OR category_key ILIKE $2 OR description ILIKE $3 ORDER BY category_key ASC LIMIT $4`)).
			WithArgs("%meeting%", "%meeting%", "%meeting%", 10).
			WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "name", "description", "prompt", "version", "is_active"}).
				AddRow(uuid.New(), "MEETING", "Meeting Summary", "Notes template", "Prompt here", 1, true))

		templates, total, err := repo.ListTemplatesPaginated(context.Background(), ListTemplatesQuery{
			Search: "meeting",
			Offset: 0,
			Limit:  10,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 1 || len(templates) != 1 {
			t.Fatalf("expected 1 template and total 1, got len=%d total=%d", len(templates), total)
		}
		if templates[0].CategoryKey != "MEETING" {
			t.Errorf("unexpected category key: %s", templates[0].CategoryKey)
		}
	})

	t.Run("ListTemplatesPaginated without search", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "templates"`)).
			WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "templates" ORDER BY category_key ASC LIMIT $1 OFFSET $2`)).
			WithArgs(5, 5).
			WillReturnRows(sqlmock.NewRows([]string{"id", "category_key", "name"}).
				AddRow(uuid.New(), "MEETING", "Meeting").
				AddRow(uuid.New(), "PODCAST", "Podcast"))

		templates, total, err := repo.ListTemplatesPaginated(context.Background(), ListTemplatesQuery{
			Search: "",
			Offset: 5,
			Limit:  5,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 2 || len(templates) != 2 {
			t.Fatalf("expected 2 templates and total 2, got len=%d total=%d", len(templates), total)
		}
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_ReplaceTranscriptSegments(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to initialize gorm: %v", err)
	}

	repo := New(gormDB)
	recID := uuid.New()

	t.Run("success atomic replacement in transaction", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "transcript_segments" WHERE recording_id = $1`)).
			WithArgs(recID).
			WillReturnResult(sqlmock.NewResult(0, 5))
		mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "transcript_segments"`)).
			WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).
				AddRow(uuid.New(), time.Now(), time.Now()))
		mock.ExpectCommit()

		segments := []models.TranscriptSegment{
			{RecordingID: recID, SpeakerLabel: "Speaker 0", SpeakerName: "Budi", StartTime: 0, EndTime: 5, Text: "Test segment", SequenceOrder: 1},
		}

		err := repo.ReplaceTranscriptSegments(context.Background(), recID, segments)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("rollback on delete error", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "transcript_segments" WHERE recording_id = $1`)).
			WithArgs(recID).
			WillReturnError(errors.New("db delete failed"))
		mock.ExpectRollback()

		segments := []models.TranscriptSegment{
			{RecordingID: recID, SpeakerLabel: "Speaker 0", SpeakerName: "Budi", StartTime: 0, EndTime: 5, Text: "Test segment", SequenceOrder: 1},
		}

		err := repo.ReplaceTranscriptSegments(context.Background(), recID, segments)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("unfulfilled expectations: %v", err)
	}
}

func TestRepositories_CommentMentions(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open gorm: %v", err)
	}

	repo := New(gormDB)
	ctx := context.Background()
	commentID := uuid.New()
	userID := uuid.New()

	t.Run("CreateCommentMentions empty", func(t *testing.T) {
		err := repo.CreateCommentMentions(ctx, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("CreateCommentMentions success", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO "comment_mentions"`).
			WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
		mock.ExpectCommit()

		mentions := []models.CommentMention{
			{ID: uuid.New(), CommentID: commentID, MentionedUserID: userID},
		}
		err := repo.CreateCommentMentions(ctx, mentions)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("ListCommentMentionsByUserID success", func(t *testing.T) {
		mentionID := uuid.New()
		recID := uuid.New()
		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "comment_mentions" WHERE mentioned_user_id = $1 ORDER BY created_at DESC LIMIT $2`)).
			WithArgs(userID, 20).
			WillReturnRows(sqlmock.NewRows([]string{"id", "comment_id", "mentioned_user_id"}).
				AddRow(mentionID, commentID, userID))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "inline_comments" WHERE "inline_comments"."id" = $1`)).
			WithArgs(commentID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "comment_text"}).
				AddRow(commentID, recID, "Hello mention"))

		mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recordings" WHERE "recordings"."id" = $1 AND "recordings"."deleted_at" IS NULL`)).
			WithArgs(recID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "title"}).
				AddRow(recID, "Team Sync"))

		results, err := repo.ListCommentMentionsByUserID(ctx, userID, 0)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(results) != 1 {
			t.Fatalf("expected 1 mention, got %d", len(results))
		}
	})
}

func TestRepositories_SearchWorkspaceTranscriptChunksByWorkspace(t *testing.T) {
	sqlDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("failed to open sqlmock: %v", err)
	}
	defer sqlDB.Close()

	gormDB, err := gorm.Open(gormPostgres.New(gormPostgres.Config{
		Conn: sqlDB,
	}), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open gorm: %v", err)
	}

	repo := New(gormDB)
	ctx := context.Background()
	wsID := uuid.New()
	chunkID := uuid.New()
	recID := uuid.New()
	embedding := []float32{0.1, 0.2, 0.3}

	mock.ExpectQuery(`WITH ranked_chunks AS`).
		WithArgs(models.Vector(embedding), models.Vector(embedding), wsID, models.Vector(embedding), 0.45, 5).
		WillReturnRows(sqlmock.NewRows([]string{"id", "recording_id", "recording_title", "folder_id", "folder_name", "chunk_index", "content", "start_time", "end_time", "distance"}).
			AddRow(chunkID, recID, "Workspace Meeting", nil, nil, 0, "Discussion on Q4 roadmap", 0.0, 10.0, 0.25))

	results, err := repo.SearchWorkspaceTranscriptChunksByWorkspace(ctx, wsID, embedding, 5, 0.45)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].RecordingTitle != "Workspace Meeting" {
		t.Errorf("expected recording title 'Workspace Meeting', got %s", results[0].RecordingTitle)
	}
}


