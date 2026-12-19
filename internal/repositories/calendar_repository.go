package repositories

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"code-base-golang/internal/constants"
	"code-base-golang/internal/models"
)

// CalendarEventFilter encapsulates query scoping parameters for scheduled calendar events.
type CalendarEventFilter struct {
	StartDate      *time.Time
	EndDate        *time.Time
	Platform       string
	DispatchStatus string
}

func (f CalendarEventFilter) scope(db *gorm.DB) *gorm.DB {
	if f.StartDate != nil {
		db = db.Where("end_time >= ?", *f.StartDate)
	}
	if f.EndDate != nil {
		db = db.Where("start_time <= ?", *f.EndDate)
	}
	if f.Platform != "" {
		db = db.Where("meeting_platform = ?", f.Platform)
	}
	if f.DispatchStatus != "" {
		db = db.Where("dispatch_status = ?", f.DispatchStatus)
	}
	return db
}

// CreateGoogleCalendarConnection stores a new Google Calendar integration record.
func (r *Repositories) CreateGoogleCalendarConnection(ctx context.Context, conn *models.UserGoogleCalendarConnection) error {
	if conn == nil {
		return errors.New("calendar connection cannot be nil")
	}
	return r.db.WithContext(ctx).Create(conn).Error
}

// GetGoogleCalendarConnectionByUserID retrieves the active Google Calendar integration for a user.
func (r *Repositories) GetGoogleCalendarConnectionByUserID(ctx context.Context, userID uuid.UUID) (*models.UserGoogleCalendarConnection, error) {
	var conn models.UserGoogleCalendarConnection
	err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		First(&conn).Error
	if err != nil {
		return nil, err
	}
	return &conn, nil
}

// UpdateGoogleCalendarConnection updates an existing Google Calendar integration record.
func (r *Repositories) UpdateGoogleCalendarConnection(ctx context.Context, conn *models.UserGoogleCalendarConnection) error {
	if conn == nil {
		return errors.New("calendar connection cannot be nil")
	}
	return r.db.WithContext(ctx).Save(conn).Error
}

// DeleteGoogleCalendarConnection deletes the user's Google Calendar connection.
func (r *Repositories) DeleteGoogleCalendarConnection(ctx context.Context, userID uuid.UUID) error {
	return r.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Delete(&models.UserGoogleCalendarConnection{}).Error
}

// ListActiveGoogleCalendarConnections lists all active connections for the background sync worker.
func (r *Repositories) ListActiveGoogleCalendarConnections(ctx context.Context, limit, offset int) ([]models.UserGoogleCalendarConnection, error) {
	var conns []models.UserGoogleCalendarConnection
	err := r.db.WithContext(ctx).
		Where("status = ?", constants.CalendarConnectionStatusActive).
		Order("last_synced_at ASC NULLS FIRST").
		Limit(limit).
		Offset(offset).
		Find(&conns).Error
	if err != nil {
		return nil, err
	}
	return conns, nil
}

// UpsertScheduledCalendarEvents stores new calendar events or updates existing ones while preserving manual toggles.
func (r *Repositories) UpsertScheduledCalendarEvents(ctx context.Context, events []models.ScheduledCalendarEvent) error {
	if len(events) == 0 {
		return nil
	}

	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "user_id"},
			{Name: "google_event_id"},
		},
		TargetWhere: clause.Where{
			Exprs: []clause.Expression{
				clause.Expr{SQL: "deleted_at IS NULL"},
			},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"title",
			"description",
			"start_time",
			"end_time",
			"scheduled_dispatch_at",
			"meeting_url",
			"meeting_platform",
			"organizer_email",
			"user_response_status",
			"updated_at",
		}),
	}).Create(&events).Error
}

// GetScheduledCalendarEventByID retrieves a single scheduled calendar event by ID.
func (r *Repositories) GetScheduledCalendarEventByID(ctx context.Context, id uuid.UUID) (*models.ScheduledCalendarEvent, error) {
	var evt models.ScheduledCalendarEvent
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&evt).Error
	if err != nil {
		return nil, err
	}
	return &evt, nil
}

// ListScheduledCalendarEvents retrieves paginated calendar events for a user with filters.
func (r *Repositories) ListScheduledCalendarEvents(ctx context.Context, userID uuid.UUID, filter CalendarEventFilter, limit, offset int) ([]models.ScheduledCalendarEvent, int64, error) {
	var events []models.ScheduledCalendarEvent
	var total int64

	base := r.db.WithContext(ctx).Model(&models.ScheduledCalendarEvent{}).
		Where("user_id = ?", userID).
		Scopes(filter.scope)

	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	err := base.Preload("Recording").
		Preload("LinkedRecordings.Recording").
		Order("start_time ASC").
		Limit(limit).
		Offset(offset).
		Find(&events).Error
	if err != nil {
		return nil, 0, err
	}

	return events, total, nil
}

// ToggleEventAutoRecord updates the auto_record_enabled flag for an individual meeting event.
func (r *Repositories) ToggleEventAutoRecord(ctx context.Context, eventID uuid.UUID, userID uuid.UUID, enabled bool) error {
	res := r.db.WithContext(ctx).Model(&models.ScheduledCalendarEvent{}).
		Where("id = ? AND user_id = ?", eventID, userID).
		Update("auto_record_enabled", enabled)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// LinkCalendarEventRecording updates the recording_id for a user's scheduled calendar event
// and keeps calendar_event_recordings synchronized for backward compatibility.
func (r *Repositories) LinkCalendarEventRecording(ctx context.Context, eventID, userID uuid.UUID, recordingID *uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.ScheduledCalendarEvent{}).
			Where("id = ? AND user_id = ?", eventID, userID).
			Update("recording_id", recordingID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if recordingID == nil {
			return tx.Where("calendar_event_id = ?", eventID).
				Delete(&models.CalendarEventRecording{}).Error
		}
		return upsertCalendarEventRecordingLink(tx, eventID, *recordingID)
	})
}

// AddCalendarEventRecording links a recording to a scheduled calendar event idempotently
// and populates scheduled_calendar_events.recording_id if currently nil.
func (r *Repositories) AddCalendarEventRecording(ctx context.Context, eventID, userID, recordingID uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var evt models.ScheduledCalendarEvent
		if err := tx.Where("id = ? AND user_id = ?", eventID, userID).First(&evt).Error; err != nil {
			return err
		}
		if err := upsertCalendarEventRecordingLink(tx, eventID, recordingID); err != nil {
			return err
		}
		if evt.RecordingID != nil {
			return nil
		}
		return tx.Model(&models.ScheduledCalendarEvent{}).
			Where("id = ? AND user_id = ?", eventID, userID).
			Update("recording_id", recordingID).Error
	})
}

// RemoveCalendarEventRecording unlinks a recording from a scheduled calendar event
// and updates scheduled_calendar_events.recording_id to the next remaining recording or NULL.
func (r *Repositories) RemoveCalendarEventRecording(ctx context.Context, eventID, userID, recordingID uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var evt models.ScheduledCalendarEvent
		if err := tx.Where("id = ? AND user_id = ?", eventID, userID).First(&evt).Error; err != nil {
			return err
		}
		if err := tx.Where("calendar_event_id = ? AND recording_id = ?", eventID, recordingID).
			Delete(&models.CalendarEventRecording{}).Error; err != nil {
			return err
		}
		if evt.RecordingID == nil || *evt.RecordingID != recordingID {
			return nil
		}
		return syncPrimaryCalendarEventRecording(tx, eventID, userID)
	})
}

func upsertCalendarEventRecordingLink(tx *gorm.DB, eventID, recordingID uuid.UUID) error {
	link := models.CalendarEventRecording{
		ID:              uuid.New(),
		CalendarEventID: eventID,
		RecordingID:     recordingID,
		CreatedAt:       time.Now().UTC(),
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "calendar_event_id"}, {Name: "recording_id"}},
		DoNothing: true,
	}).Create(&link).Error
}

func syncPrimaryCalendarEventRecording(tx *gorm.DB, eventID, userID uuid.UUID) error {
	var nextRec models.CalendarEventRecording
	err := tx.Where("calendar_event_id = ?", eventID).Order("created_at ASC").First(&nextRec).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var nextID *uuid.UUID
	if err == nil {
		nextID = &nextRec.RecordingID
	}
	return tx.Model(&models.ScheduledCalendarEvent{}).
		Where("id = ? AND user_id = ?", eventID, userID).
		Update("recording_id", nextID).Error
}

// GetPendingDispatches retrieves events due for bot dispatch across all users.
func (r *Repositories) GetPendingDispatches(ctx context.Context, scheduledBefore time.Time, limit int) ([]models.ScheduledCalendarEvent, error) {
	var events []models.ScheduledCalendarEvent
	err := r.db.WithContext(ctx).
		Where("auto_record_enabled = ? AND dispatch_status = ? AND scheduled_dispatch_at <= ?", true, constants.CalendarDispatchStatusPending, scheduledBefore).
		Order("scheduled_dispatch_at ASC").
		Limit(limit).
		Find(&events).Error
	if err != nil {
		return nil, err
	}
	return events, nil
}

// ClaimEventForDispatch attempts to atomically transition an event from PENDING to DISPATCHING.
// Returns true if claimed, false if another worker already claimed it.
func (r *Repositories) ClaimEventForDispatch(ctx context.Context, eventID uuid.UUID) (bool, error) {
	res := r.db.WithContext(ctx).Model(&models.ScheduledCalendarEvent{}).
		Where("id = ? AND dispatch_status = ? AND auto_record_enabled = ?", eventID, constants.CalendarDispatchStatusPending, true).
		Update("dispatch_status", constants.CalendarDispatchStatusDispatching)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// MarkEventDispatched updates a scheduled event with its associated bot session and recording.
func (r *Repositories) MarkEventDispatched(ctx context.Context, eventID uuid.UUID, botSessionID uuid.UUID, recordingID uuid.UUID) error {
	updates := map[string]interface{}{
		"dispatch_status": constants.CalendarDispatchStatusDispatched,
		"bot_session_id":  botSessionID,
		"recording_id":    recordingID,
		"updated_at":      time.Now().UTC(),
	}
	return r.db.WithContext(ctx).Model(&models.ScheduledCalendarEvent{}).
		Where("id = ?", eventID).
		Updates(updates).Error
}

// MarkEventSkippedOrFailed updates a scheduled event status to skipped or failed with an error message.
func (r *Repositories) MarkEventSkippedOrFailed(ctx context.Context, eventID uuid.UUID, status string, errorMsg *string) error {
	updates := map[string]interface{}{
		"dispatch_status": status,
		"error_message":   errorMsg,
		"updated_at":      time.Now().UTC(),
	}
	return r.db.WithContext(ctx).Model(&models.ScheduledCalendarEvent{}).
		Where("id = ?", eventID).
		Updates(updates).Error
}

type recordingCalendarEventRow struct {
	models.ScheduledCalendarEvent
	LinkedRecordingID uuid.UUID `gorm:"column:linked_recording_id"`
}

// FindCalendarEventsByRecordingIDs retrieves scheduled calendar events linked to the given recording IDs
// via both the join table (calendar_event_recordings) and the legacy scheduled_calendar_events.recording_id column,
// deduplicated by event ID per recording.
func (r *Repositories) FindCalendarEventsByRecordingIDs(
	ctx context.Context,
	recordingIDs []uuid.UUID,
) (map[uuid.UUID][]models.ScheduledCalendarEvent, error) {
	result := make(map[uuid.UUID][]models.ScheduledCalendarEvent)
	if len(recordingIDs) == 0 {
		return result, nil
	}

	var linkedRows []recordingCalendarEventRow
	err := r.db.WithContext(ctx).
		Table("scheduled_calendar_events").
		Select("scheduled_calendar_events.*, calendar_event_recordings.recording_id AS linked_recording_id").
		Joins("INNER JOIN calendar_event_recordings ON calendar_event_recordings.calendar_event_id = scheduled_calendar_events.id").
		Where("calendar_event_recordings.recording_id IN ? AND scheduled_calendar_events.deleted_at IS NULL", recordingIDs).
		Order("scheduled_calendar_events.start_time ASC").
		Scan(&linkedRows).Error
	if err != nil {
		return nil, err
	}

	var legacyEvents []models.ScheduledCalendarEvent
	err = r.db.WithContext(ctx).
		Where("recording_id IN ?", recordingIDs).
		Order("start_time ASC").
		Find(&legacyEvents).Error
	if err != nil {
		return nil, err
	}

	seen := make(map[uuid.UUID]map[uuid.UUID]struct{})
	for _, row := range linkedRows {
		appendUniqueCalendarEvent(result, seen, row.LinkedRecordingID, row.ScheduledCalendarEvent)
	}
	for _, evt := range legacyEvents {
		if evt.RecordingID != nil {
			appendUniqueCalendarEvent(result, seen, *evt.RecordingID, evt)
		}
	}

	return result, nil
}

func appendUniqueCalendarEvent(
	result map[uuid.UUID][]models.ScheduledCalendarEvent,
	seen map[uuid.UUID]map[uuid.UUID]struct{},
	recordingID uuid.UUID,
	evt models.ScheduledCalendarEvent,
) {
	if seen[recordingID] == nil {
		seen[recordingID] = make(map[uuid.UUID]struct{})
	}
	if _, exists := seen[recordingID][evt.ID]; exists {
		return
	}
	seen[recordingID][evt.ID] = struct{}{}
	result[recordingID] = append(result[recordingID], evt)
}

