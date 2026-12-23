package controllers

import (
	"bytes"
	"context"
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
	"code-base-golang/internal/services"
)

type dummyCalendarClient struct{}

func (d *dummyCalendarClient) GetAuthURL(state string, loginHint ...string) string {
	return "https://accounts.google.com/o/oauth2/v2/auth?state=" + state
}

func (d *dummyCalendarClient) ExchangeCode(ctx context.Context, code string) (*services.CalendarOAuthTokenResult, *services.CalendarUserInfo, error) {
	return &services.CalendarOAuthTokenResult{
		AccessToken:  "access",
		RefreshToken: "refresh",
		ExpiresIn:    time.Hour,
	}, &services.CalendarUserInfo{ID: "usr-1", Email: "usr@example.com"}, nil
}

func (d *dummyCalendarClient) RefreshToken(ctx context.Context, refreshToken string) (*services.CalendarOAuthTokenResult, error) {
	return &services.CalendarOAuthTokenResult{AccessToken: "acc", ExpiresIn: time.Hour}, nil
}

func (d *dummyCalendarClient) FetchEvents(ctx context.Context, accessToken string, syncToken string, timeMin time.Time) (*services.CalendarSyncResult, error) {
	return &services.CalendarSyncResult{Events: nil, NextSyncToken: "next"}, nil
}

func TestController_GetGoogleCalendarAuthURL(t *testing.T) {
	ctrls, _, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	ctrls.Service().SetGoogleCalendarClient(&dummyCalendarClient{})
	userID := uuid.New()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/v1/integrations/google-calendar/auth-url", nil)
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	c.Request = req

	ctrls.GetGoogleCalendarAuthURL(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var resp dtos.APIResponse[dtos.GoogleCalendarAuthURLResponse]
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp.Data.AuthURL == "" || resp.Data.State == "" {
		t.Errorf("unexpected empty auth url or state: %+v", resp.Data)
	}
}

func TestController_GetGoogleCalendarStatus_NotConnected(t *testing.T) {
	ctrls, mock, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	ctrls.Service().SetGoogleCalendarClient(&dummyCalendarClient{})
	userID := uuid.New()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/v1/integrations/google-calendar/status", nil)
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	c.Request = req

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "user_google_calendar_connections" WHERE user_id = $1`)).
		WithArgs(userID, 1).
		WillReturnError(gorm.ErrRecordNotFound)

	ctrls.GetGoogleCalendarStatus(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var resp dtos.APIResponse[dtos.GoogleCalendarConnectionResponse]
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp.Data.Connected {
		t.Errorf("expected connected=false, got true")
	}
}

func TestController_ToggleEventAutoRecord_NotFound(t *testing.T) {
	ctrls, mock, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: eventID.String()}}

	bodyBytes, _ := json.Marshal(dtos.ToggleEventAutoRecordRequest{AutoRecordEnabled: true})
	req := httptest.NewRequest(http.MethodPatch, "/v1/calendar/events/"+eventID.String()+"/auto-record", bytes.NewReader(bodyBytes))
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "auto_record_enabled"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(true, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(0, 0)) // 0 rows affected -> record not found
	mock.ExpectCommit()

	ctrls.ToggleEventAutoRecord(c)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 Not Found, got %d: %s", w.Code, w.Body.String())
	}
}

func TestController_LinkEventRecording_Success(t *testing.T) {
	ctrls, mock, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()
	recordingID := uuid.New()
	recIDStr := recordingID.String()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: eventID.String()}}

	bodyBytes, _ := json.Marshal(dtos.LinkCalendarEventRecordingRequest{RecordingID: &recIDStr})
	req := httptest.NewRequest(http.MethodPatch, "/v1/calendar/events/"+eventID.String()+"/recording", bytes.NewReader(bodyBytes))
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE id = $1 AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(eventID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).AddRow(eventID, userID))

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recordings" WHERE id = $1 AND "recordings"."deleted_at" IS NULL`)).
		WithArgs(recordingID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).AddRow(recordingID, userID))

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(&recordingID, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "calendar_event_recordings"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), time.Now().UTC()))
	mock.ExpectCommit()

	ctrls.LinkEventRecording(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}
}

func TestController_LinkEventRecording_UnlinkNull(t *testing.T) {
	ctrls, mock, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: eventID.String()}}

	bodyBytes := []byte(`{"recording_id": null}`)
	req := httptest.NewRequest(http.MethodPatch, "/v1/calendar/events/"+eventID.String()+"/recording", bytes.NewReader(bodyBytes))
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE id = $1 AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(eventID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).AddRow(eventID, userID))

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(nil, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "calendar_event_recordings" WHERE calendar_event_id = $1`)).
		WithArgs(eventID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	ctrls.LinkEventRecording(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}
}

func TestController_LinkEventRecording_InvalidRecordingID(t *testing.T) {
	ctrls, _, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()
	badID := "not-a-uuid"

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: eventID.String()}}

	bodyBytes, _ := json.Marshal(dtos.LinkCalendarEventRecordingRequest{RecordingID: &badID})
	req := httptest.NewRequest(http.MethodPatch, "/v1/calendar/events/"+eventID.String()+"/recording", bytes.NewReader(bodyBytes))
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req

	ctrls.LinkEventRecording(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request, got %d: %s", w.Code, w.Body.String())
	}
}

func TestController_AddEventRecording_Success(t *testing.T) {
	ctrls, mock, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()
	recordingID := uuid.New()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: eventID.String()}}

	bodyBytes, _ := json.Marshal(dtos.AddCalendarEventRecordingRequest{RecordingID: recordingID.String()})
	req := httptest.NewRequest(http.MethodPost, "/v1/calendar/events/"+eventID.String()+"/recordings", bytes.NewReader(bodyBytes))
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE id = $1 AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(eventID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).AddRow(eventID, userID))

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "recordings" WHERE id = $1 AND "recordings"."deleted_at" IS NULL`)).
		WithArgs(recordingID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).AddRow(recordingID, userID))

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE (id = $1 AND user_id = $2) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(eventID, userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "recording_id"}).AddRow(eventID, userID, nil))
	mock.ExpectQuery(regexp.QuoteMeta(`INSERT INTO "calendar_event_recordings"`)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(uuid.New(), time.Now().UTC()))
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(recordingID, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	ctrls.AddEventRecording(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}
}

func TestController_AddEventRecording_InvalidRecordingID(t *testing.T) {
	ctrls, _, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: eventID.String()}}

	bodyBytes, _ := json.Marshal(dtos.AddCalendarEventRecordingRequest{RecordingID: "not-a-uuid"})
	req := httptest.NewRequest(http.MethodPost, "/v1/calendar/events/"+eventID.String()+"/recordings", bytes.NewReader(bodyBytes))
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req

	ctrls.AddEventRecording(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request, got %d: %s", w.Code, w.Body.String())
	}
}

func TestController_RemoveEventRecording_Success(t *testing.T) {
	ctrls, mock, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()
	recordingID := uuid.New()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: eventID.String()}, {Key: "recordingId", Value: recordingID.String()}}

	req := httptest.NewRequest(http.MethodDelete, "/v1/calendar/events/"+eventID.String()+"/recordings/"+recordingID.String(), nil)
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	c.Request = req

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE id = $1 AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(eventID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id"}).AddRow(eventID, userID))

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "scheduled_calendar_events" WHERE (id = $1 AND user_id = $2) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(eventID, userID, 1).
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "recording_id"}).AddRow(eventID, userID, recordingID))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "calendar_event_recordings" WHERE calendar_event_id = $1 AND recording_id = $2`)).
		WithArgs(eventID, recordingID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT * FROM "calendar_event_recordings" WHERE calendar_event_id = $1 ORDER BY created_at ASC,"calendar_event_recordings"."id" LIMIT $2`)).
		WithArgs(eventID, 1).
		WillReturnError(gorm.ErrRecordNotFound)
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE "scheduled_calendar_events" SET "recording_id"=$1,"updated_at"=$2 WHERE (id = $3 AND user_id = $4) AND "scheduled_calendar_events"."deleted_at" IS NULL`)).
		WithArgs(nil, sqlmock.AnyArg(), eventID, userID).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	ctrls.RemoveEventRecording(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}
}

func TestController_RemoveEventRecording_InvalidRecordingID(t *testing.T) {
	ctrls, _, _, cleanup := setupRecordingTestControllers(t)
	defer cleanup()

	eventID := uuid.New()
	userID := uuid.New()

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: eventID.String()}, {Key: "recordingId", Value: "bad-id"}}

	req := httptest.NewRequest(http.MethodDelete, "/v1/calendar/events/"+eventID.String()+"/recordings/bad-id", nil)
	req = req.WithContext(ctxmeta.WithAuthUser(context.Background(), ctxmeta.AuthUser{UserID: userID}))
	c.Request = req

	ctrls.RemoveEventRecording(c)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request, got %d: %s", w.Code, w.Body.String())
	}
}
