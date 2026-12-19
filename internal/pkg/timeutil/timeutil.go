package timeutil

import (
	"fmt"
	"strings"
	"time"
)

const (
	wibTimestampLayout = "Monday, 02 Jan 2006, 15:04 WIB"
	wibDateLayout      = "Monday, 02 Jan 2006"
	wibTimeLayout      = "15:04"
)

var jakartaLoc = loadJakartaLocation()

func loadJakartaLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		return time.FixedZone("WIB", 7*3600)
	}
	return loc
}

// FormatWIBTimestamp formats a timestamp in Asia/Jakarta (WIB, UTC+7) with weekday.
func FormatWIBTimestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(jakartaLoc).Format(wibTimestampLayout)
}

// FormatWIBEventRange formats a calendar event start and end time in Asia/Jakarta (WIB, UTC+7).
// Same-day events render as "Monday, 02 Jan 2006, 15:04 - 16:04 WIB"; multi-day events include the end date.
func FormatWIBEventRange(start, end time.Time) string {
	if start.IsZero() {
		return ""
	}
	s := start.In(jakartaLoc)
	if end.IsZero() {
		return s.Format(wibTimestampLayout)
	}
	e := end.In(jakartaLoc)
	if s.Year() == e.Year() && s.YearDay() == e.YearDay() {
		return fmt.Sprintf("%s, %s - %s WIB", s.Format(wibDateLayout), s.Format(wibTimeLayout), e.Format(wibTimeLayout))
	}
	return fmt.Sprintf("%s - %s", s.Format(wibTimestampLayout), e.Format(wibTimestampLayout))
}

// FormatCalendarEventLabel formats a calendar event title with its WIB time range.
func FormatCalendarEventLabel(title string, start, end time.Time) string {
	cleanTitle := strings.TrimSpace(title)
	rangeStr := FormatWIBEventRange(start, end)
	if cleanTitle == "" {
		return rangeStr
	}
	if rangeStr == "" {
		return cleanTitle
	}
	return fmt.Sprintf("%s (%s)", cleanTitle, rangeStr)
}

// FormatTimestamp converts seconds into a human-readable [MM:SS] or [HH:MM:SS] string.
// Negative seconds are safely clamped to 00:00.
func FormatTimestamp(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	totalSec := int(seconds)
	hours := totalSec / 3600
	minutes := (totalSec % 3600) / 60
	secs := totalSec % 60

	if hours > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", hours, minutes, secs)
	}
	return fmt.Sprintf("%02d:%02d", minutes, secs)
}
