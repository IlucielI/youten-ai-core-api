package dtos

import (
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/google/uuid"
)

// GoogleCalendarAuthURLResponse returns the OAuth authorization URL.
type GoogleCalendarAuthURLResponse struct {
	AuthURL string `json:"auth_url"`
	State   string `json:"state"`
}

// GoogleCalendarCallbackRequest carries authorization code and state from OAuth redirect.
type GoogleCalendarCallbackRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
}

// GoogleCalendarConnectionResponse summarizes integration status for the authenticated user.
type GoogleCalendarConnectionResponse struct {
	Connected           bool       `json:"connected"`
	GoogleEmail         string     `json:"google_email,omitempty"`
	IsAutoRecordEnabled bool       `json:"is_auto_record_enabled"`
	LeadTimeMinutes     int        `json:"lead_time_minutes"`
	LastSyncedAt        *time.Time `json:"last_synced_at,omitempty"`
	Status              string     `json:"status"`
}

// UpdateCalendarSettingsRequest carries settings updates for calendar auto-recording.
type UpdateCalendarSettingsRequest struct {
	IsAutoRecordEnabled *bool `json:"is_auto_record_enabled,omitempty"`
	LeadTimeMinutes     *int  `json:"lead_time_minutes,omitempty"`
}

// ToggleEventAutoRecordRequest enables or disables auto-recording for an individual meeting event.
type ToggleEventAutoRecordRequest struct {
	AutoRecordEnabled bool `json:"auto_record_enabled"`
}

// LinkCalendarEventRecordingRequest links or unlinks a recording to a scheduled calendar event.
type LinkCalendarEventRecordingRequest struct {
	RecordingID *string `json:"recording_id"`
}

// Validate validates the LinkCalendarEventRecordingRequest payload.
func (r LinkCalendarEventRecordingRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.RecordingID, validation.When(r.RecordingID != nil && *r.RecordingID != "", is.UUID)),
	)
}

// AddCalendarEventRecordingRequest links a recording to a scheduled calendar event.
type AddCalendarEventRecordingRequest struct {
	RecordingID string `json:"recording_id"`
}

// Validate validates the AddCalendarEventRecordingRequest payload.
func (r AddCalendarEventRecordingRequest) Validate() error {
	return validation.ValidateStruct(&r,
		validation.Field(&r.RecordingID, validation.Required, is.UUID),
	)
}

// CalendarEventRecordingDTO represents a recording linked to a calendar event.
type CalendarEventRecordingDTO struct {
	ID              uuid.UUID `json:"id"`
	Title           string    `json:"title"`
	Status          string    `json:"status"`
	DurationSeconds float64   `json:"duration_seconds"`
	CreatedAt       time.Time `json:"created_at"`
}

// CalendarEventDTO represents a scheduled calendar event response for UI presentation.
type CalendarEventDTO struct {
	ID                  uuid.UUID                   `json:"id"`
	GoogleEventID       string                      `json:"google_event_id"`
	Title               string                      `json:"title"`
	Description         *string                     `json:"description,omitempty"`
	StartTime           time.Time                   `json:"start_time"`
	EndTime             time.Time                   `json:"end_time"`
	ScheduledDispatchAt time.Time                   `json:"scheduled_dispatch_at"`
	MeetingURL          string                      `json:"meeting_url"`
	MeetingPlatform     string                      `json:"meeting_platform"`
	OrganizerEmail      *string                     `json:"organizer_email,omitempty"`
	UserResponseStatus  string                      `json:"user_response_status"`
	AutoRecordEnabled   bool                        `json:"auto_record_enabled"`
	DispatchStatus      string                      `json:"dispatch_status"`
	BotSessionID        *uuid.UUID                  `json:"bot_session_id,omitempty"`
	RecordingID         *uuid.UUID                  `json:"recording_id,omitempty"`
	RecordingTitle      *string                     `json:"recording_title,omitempty"`
	Recordings          []CalendarEventRecordingDTO `json:"recordings"`
	ErrorMessage        *string                     `json:"error_message,omitempty"`
	CreatedAt           time.Time                   `json:"created_at"`
}

// ListCalendarEventsQuery carries filtering and pagination parameters for calendar events.
type ListCalendarEventsQuery struct {
	StartDate      *time.Time `form:"start_date" json:"start_date,omitempty"`
	EndDate        *time.Time `form:"end_date" json:"end_date,omitempty"`
	Platform       string     `form:"platform" json:"platform,omitempty"`
	DispatchStatus string     `form:"dispatch_status" json:"dispatch_status,omitempty"`
	Page           int        `form:"page" json:"page"`
	Limit          int        `form:"limit" json:"limit"`
}

// SetDefaults assigns sensible pagination boundaries.
func (q *ListCalendarEventsQuery) SetDefaults() {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.Limit < 1 {
		q.Limit = 20
	} else if q.Limit > 100 {
		q.Limit = 100
	}
}

