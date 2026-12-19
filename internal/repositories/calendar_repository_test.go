package repositories

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	gormPostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/models"
)

func setupMockCalendarDB(t *testing.T) (*Repositories, sqlmock.Sqlmock, func()) {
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

	repo := New(gormDB)
	cleanup := func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("there were unfulfilled expectations: %s", err)
		}
		sqlDB.Close()
	}
	return repo, mock, cleanup
}

func TestRepositories_CreateGoogleCalendarConnection(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	userID := uuid.New()
	connID := uuid.New()
	now := time.Now().UTC()

	conn := &models.UserGoogleCalendarConnection{
		BaseModel: models.BaseModel{
			ID:        connID,
			CreatedAt: now,
			UpdatedAt: now,
		},
		UserID:                 userID,
		GoogleUserID:           "goog-123",
		GoogleEmail:            "test@example.com",
		EncryptedRefreshToken:  "enc-refresh",
		TokenExpiresAt:         now.Add(1 * time.Hour),
		IsAutoRecordEnabled:    true,
		LeadTimeMinutes:        2,
		Status:                 constants.CalendarConnectionStatusActive,
	}

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "user_google_calendar_connections"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(connID, now, now))
	mock.ExpectCommit()

	err := repo.CreateGoogleCalendarConnection(context.Background(), conn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRepositories_GetGoogleCalendarConnectionByUserID(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	userID := uuid.New()
	connID := uuid.New()
	now := time.Now().UTC()

	rows := sqlmock.NewRows([]string{
		"id", "user_id", "google_user_id", "google_email", "encrypted_access_token", "encrypted_refresh_token",
		"token_expires_at", "sync_token", "is_auto_record_enabled", "lead_time_minutes", "status", "created_at", "updated_at",
	}).AddRow(
		connID, userID, "goog-123", "test@example.com", "enc-access", "enc-refresh",
		now.Add(1*time.Hour), "sync-123", true, 2, constants.CalendarConnectionStatusActive, now, now,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "user_google_calendar_connections" WHERE user_id = $1`)).
		WithArgs(userID, 1).
		WillReturnRows(rows)

	res, err := repo.GetGoogleCalendarConnectionByUserID(context.Background(), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.GoogleEmail != "test@example.com" {
		t.Errorf("expected email test@example.com, got %s", res.GoogleEmail)
	}
}

func TestRepositories_DeleteGoogleCalendarConnection(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	userID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "user_google_calendar_connections" SET "deleted_at"=$1 WHERE user_id = $2 AND "user_google_calendar_connections"."deleted_at" IS NULL`)).
		WithArgs(sqlmock.AnyArg(), userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := repo.DeleteGoogleCalendarConnection(context.Background(), userID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRepositories_ToggleEventAutoRecord(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "auto_record_enabled"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(false, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := repo.ToggleEventAutoRecord(context.Background(), eventID, userID, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRepositories_ClaimEventForDispatch(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	eventID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "dispatch_status"=$1,"updated_at"=$2 WHERE (id = $3 AND dispatch_status = $4 AND auto_record_enabled = $5) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(constants.CalendarDispatchStatusDispatching, sqlmock.AnyArg(), eventID, constants.CalendarDispatchStatusPending, true).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	claimed, err := repo.ClaimEventForDispatch(context.Background(), eventID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !claimed {
		t.Error("expected event to be claimed successfully")
	}
}

func TestRepositories_MarkEventDispatched(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	eventID := uuid.New()
	botSessionID := uuid.New()
	recordingID := uuid.New()

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET`)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	err := repo.MarkEventDispatched(context.Background(), eventID, botSessionID, recordingID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRepositories_UpsertScheduledCalendarEvents(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	userID := uuid.New()
	events := []models.ScheduledCalendarEvent{
		{
			UserID:              userID,
			GoogleEventID:       "evt-123",
			Title:               "Sprint Planning",
			StartTime:           time.Now().Add(time.Hour),
			EndTime:             time.Now().Add(2 * time.Hour),
			ScheduledDispatchAt: time.Now().Add(58 * time.Minute),
			MeetingURL:          "https://meet.google.com/abc-defg-hij",
			MeetingPlatform:     "google_meet",
			UserResponseStatus:  "accepted",
			AutoRecordEnabled:   true,
			DispatchStatus:      "PENDING",
		},
	}

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "scheduled_calendar_events"`) + `.*` + regexp.QuoteMeta(`ON CONFLICT ("user_id","google_event_id") WHERE deleted_at IS NULL DO UPDATE`)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(uuid.New()))
	mock.ExpectCommit()

	err := repo.UpsertScheduledCalendarEvents(context.Background(), events)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRepositories_LinkCalendarEventRecording(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()
	recordingID := uuid.New()

	// Link recording
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(&recordingID, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "calendar_event_recordings"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), time.Now().UTC()))
	mock.ExpectCommit()

	if err := repo.LinkCalendarEventRecording(context.Background(), eventID, userID, &recordingID); err != nil {
		t.Fatalf("unexpected error linking recording: %v", err)
	}

	// Unlink recording (nil)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(nil, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "calendar_event_recordings" WHERE calendar_event_id = $1`)).
		WithArgs(eventID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := repo.LinkCalendarEventRecording(context.Background(), eventID, userID, nil); err != nil {
		t.Fatalf("unexpected error unlinking recording: %v", err)
	}

	// Not found (0 rows affected)
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(&recordingID, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	if err := repo.LinkCalendarEventRecording(context.Background(), eventID, userID, &recordingID); err != gorm.ErrRecordNotFound {
		t.Fatalf("expected gorm.ErrRecordNotFound, got %v", err)
	}
}

func TestRepositories_AddCalendarEventRecording(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()
	recordingID1 := uuid.New()
	recordingID2 := uuid.New()
	now := time.Now().UTC()

	// 1. Event has nil recording_id -> inserts link AND sets recording_id
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE (id = $1 AND user_id = $2) AND "scheduled_calendar_events"."deleted_at" IS NULL ORDER BY "scheduled_calendar_events"."id" LIMIT $3`)).
		WithArgs(eventID, userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "recording_id"}).AddRow(eventID, userID, nil))
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "calendar_event_recordings"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), now))
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(recordingID1, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := repo.AddCalendarEventRecording(context.Background(), eventID, userID, recordingID1); err != nil {
		t.Fatalf("unexpected error adding first recording: %v", err)
	}

	// 2. Event already has recording_id -> inserts link only, does NOT overwrite recording_id
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE (id = $1 AND user_id = $2) AND "scheduled_calendar_events"."deleted_at" IS NULL ORDER BY "scheduled_calendar_events"."id" LIMIT $3`)).
		WithArgs(eventID, userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "recording_id"}).AddRow(eventID, userID, recordingID1))
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "calendar_event_recordings"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), now))
	mock.ExpectCommit()

	if err := repo.AddCalendarEventRecording(context.Background(), eventID, userID, recordingID2); err != nil {
		t.Fatalf("unexpected error adding second recording: %v", err)
	}
}

func TestRepositories_RemoveCalendarEventRecording(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()
	recordingID1 := uuid.New()
	recordingID2 := uuid.New()

	// 1. Remove primary recording -> promotes remaining recordingID2
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE (id = $1 AND user_id = $2) AND "scheduled_calendar_events"."deleted_at" IS NULL ORDER BY "scheduled_calendar_events"."id" LIMIT $3`)).
		WithArgs(eventID, userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "recording_id"}).AddRow(eventID, userID, recordingID1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "calendar_event_recordings" WHERE calendar_event_id = $1 AND recording_id = $2`)).
		WithArgs(eventID, recordingID1).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "calendar_event_recordings" WHERE calendar_event_id = $1 ORDER BY created_at ASC,"calendar_event_recordings"."id" LIMIT $2`)).
		WithArgs(eventID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "calendar_event_id", "recording_id"}).AddRow(uuid.New(), eventID, recordingID2))
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(&recordingID2, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := repo.RemoveCalendarEventRecording(context.Background(), eventID, userID, recordingID1); err != nil {
		t.Fatalf("unexpected error removing primary recording: %v", err)
	}

	// 2. Remove last recording -> sets recording_id = NULL
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE (id = $1 AND user_id = $2) AND "scheduled_calendar_events"."deleted_at" IS NULL ORDER BY "scheduled_calendar_events"."id" LIMIT $3`)).
		WithArgs(eventID, userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "recording_id"}).AddRow(eventID, userID, recordingID2))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "calendar_event_recordings" WHERE calendar_event_id = $1 AND recording_id = $2`)).
		WithArgs(eventID, recordingID2).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "calendar_event_recordings" WHERE calendar_event_id = $1 ORDER BY created_at ASC,"calendar_event_recordings"."id" LIMIT $2`)).
		WithArgs(eventID, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(nil, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := repo.RemoveCalendarEventRecording(context.Background(), eventID, userID, recordingID2); err != nil {
		t.Fatalf("unexpected error removing last recording: %v", err)
	}
}

func TestRepositories_ListScheduledCalendarEvents_OverlapAndPreload(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	userID := uuid.New()
	eventID := uuid.New()
	recordingID := uuid.New()
	startDate := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	endDate := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	now := time.Now().UTC()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "scheduled_calendar_events" WHERE user_id = $1 AND end_time >= $2 AND start_time <= $3 AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(userID, startDate, endDate).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))

	eventRows := sqlmock.NewRows([]string{
		"id", "user_id", "google_event_id", "title", "start_time", "end_time", "scheduled_dispatch_at",
		"meeting_url", "meeting_platform", "user_response_status", "auto_record_enabled", "dispatch_status",
		"recording_id", "created_at", "updated_at",
	}).AddRow(
		eventID, userID, "g-evt-1", "Weekly Sync", startDate.Add(-time.Hour), startDate.Add(time.Hour), startDate.Add(-62*time.Minute),
		"", constants.MeetingPlatformNone, constants.CalendarResponseStatusAccepted, false, constants.CalendarDispatchStatusPending,
		recordingID, now, now,
	)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE user_id = $1 AND end_time >= $2 AND start_time <= $3 AND "scheduled_calendar_events"."deleted_at" IS NULL ORDER BY start_time ASC LIMIT $4`)).
		WithArgs(userID, startDate, endDate, 20).
		WillReturnRows(eventRows)

	linkRows := sqlmock.NewRows([]string{"id", "calendar_event_id", "recording_id", "created_at"}).
		AddRow(uuid.New(), eventID, recordingID, now)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "calendar_event_recordings" WHERE "calendar_event_recordings"."calendar_event_id" = $1`)).
		WithArgs(eventID).
		WillReturnRows(linkRows)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recordings" WHERE "recordings"."id" = $1 AND "recordings"."deleted_at" IS NULL`)).
		WithArgs(recordingID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "title"}).AddRow(recordingID, "Linked Recording Title"))

	recRows := sqlmock.NewRows([]string{"id", "title"}).AddRow(recordingID, "Linked Recording Title")
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recordings" WHERE "recordings"."id" = $1 AND "recordings"."deleted_at" IS NULL`)).
		WithArgs(recordingID).
		WillReturnRows(recRows)

	events, total, err := repo.ListScheduledCalendarEvents(context.Background(), userID, CalendarEventFilter{
		StartDate: &startDate,
		EndDate:   &endDate,
	}, 20, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if total != 1 || len(events) != 1 {
		t.Fatalf("expected 1 event, got total=%d len=%d", total, len(events))
	}
	if events[0].Recording == nil || events[0].Recording.Title != "Linked Recording Title" {
		t.Errorf("expected preloaded Recording with title 'Linked Recording Title', got %+v", events[0].Recording)
	}
	if len(events[0].LinkedRecordings) != 1 || events[0].LinkedRecordings[0].Recording == nil {
		t.Errorf("expected 1 preloaded LinkedRecording, got %+v", events[0].LinkedRecordings)
	}
}

func TestRepositories_FindCalendarEventsByRecordingIDs(t *testing.T) {
	repo, mock, cleanup := setupMockCalendarDB(t)
	defer cleanup()

	// Empty input should return empty map without querying DB
	emptyRes, err := repo.FindCalendarEventsByRecordingIDs(context.Background(), nil)
	if err != nil {
		t.Fatalf("unexpected error on empty input: %v", err)
	}
	if len(emptyRes) != 0 {
		t.Fatalf("expected empty map, got %d entries", len(emptyRes))
	}

	recID1 := uuid.New()
	recID2 := uuid.New()
	evtID1 := uuid.New()
	evtID2 := uuid.New()
	start1 := time.Date(2026, 12, 19, 7, 30, 0, 0, time.UTC)
	end1 := start1.Add(time.Hour)
	start2 := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	end2 := start2.Add(30 * time.Minute)

	joinedRows := sqlmock.NewRows([]string{"id", "title", "start_time", "end_time", "linked_recording_id"}).
		AddRow(evtID1, "Weekly Sync", start1, end1, recID1)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT scheduled_calendar_events.*, calendar_event_recordings.recording_id AS linked_recording_id FROM "scheduled_calendar_events" INNER JOIN calendar_event_recordings ON calendar_event_recordings.calendar_event_id = scheduled_calendar_events.id WHERE calendar_event_recordings.recording_id IN ($1,$2) AND scheduled_calendar_events.deleted_at IS NULL ORDER BY scheduled_calendar_events.start_time ASC`)).
		WithArgs(recID1, recID2).
		WillReturnRows(joinedRows)

	legacyRows := sqlmock.NewRows([]string{"id", "title", "start_time", "end_time", "recording_id"}).
		AddRow(evtID1, "Weekly Sync", start1, end1, recID1). // duplicate of joined row for recID1
		AddRow(evtID2, "Design Review", start2, end2, recID2)

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE recording_id IN ($1,$2) AND "scheduled_calendar_events"."deleted_at" IS NULL ORDER BY start_time ASC`)).
		WithArgs(recID1, recID2).
		WillReturnRows(legacyRows)

	res, err := repo.FindCalendarEventsByRecordingIDs(context.Background(), []uuid.UUID{recID1, recID2})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res[recID1]) != 1 || res[recID1][0].Title != "Weekly Sync" {
		t.Errorf("expected 1 deduplicated event for recID1, got %+v", res[recID1])
	}
	if len(res[recID2]) != 1 || res[recID2][0].Title != "Design Review" {
		t.Errorf("expected 1 legacy event for recID2, got %+v", res[recID2])
	}
}
