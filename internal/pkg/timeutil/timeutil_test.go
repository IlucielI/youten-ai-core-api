package timeutil_test

import (
	"testing"
	"time"

	"code-base-golang/internal/pkg/timeutil"
)

func TestFormatTimestamp(t *testing.T) {
	tests := []struct {
		name     string
		seconds  float64
		expected string
	}{
		{name: "negative clamped to zero", seconds: -5, expected: "00:00"},
		{name: "zero seconds", seconds: 0, expected: "00:00"},
		{name: "fractional seconds ignored", seconds: 12.8, expected: "00:12"},
		{name: "59 seconds", seconds: 59, expected: "00:59"},
		{name: "exactly 1 minute", seconds: 60, expected: "01:00"},
		{name: "minutes and seconds", seconds: 125, expected: "02:05"},
		{name: "59 minutes 59 seconds", seconds: 3599, expected: "59:59"},
		{name: "exactly 1 hour", seconds: 3600, expected: "01:00:00"},
		{name: "hours minutes seconds", seconds: 3661, expected: "01:01:01"},
		{name: "multiple hours", seconds: 7325, expected: "02:02:05"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := timeutil.FormatTimestamp(tt.seconds)
			if got != tt.expected {
				t.Errorf("FormatTimestamp(%v) = %q, want %q", tt.seconds, got, tt.expected)
			}
		})
	}
}

func TestFormatWIBTimestamp(t *testing.T) {
	if got := timeutil.FormatWIBTimestamp(time.Time{}); got != "" {
		t.Errorf("expected empty string for zero time, got %q", got)
	}
	// 2026-12-19 07:30 UTC == Saturday, 19 Dec 2026, 14:30 WIB
	utcTime := time.Date(2026, 12, 19, 7, 30, 0, 0, time.UTC)
	want := "Saturday, 19 Dec 2026, 14:30 WIB"
	if got := timeutil.FormatWIBTimestamp(utcTime); got != want {
		t.Errorf("FormatWIBTimestamp() = %q, want %q", got, want)
	}
}

func TestFormatWIBEventRange(t *testing.T) {
	start := time.Date(2026, 12, 19, 7, 30, 0, 0, time.UTC)
	sameDayEnd := time.Date(2026, 12, 19, 8, 30, 0, 0, time.UTC)
	if got := timeutil.FormatWIBEventRange(start, sameDayEnd); got != "Saturday, 19 Dec 2026, 14:30 - 15:30 WIB" {
		t.Errorf("same-day range = %q", got)
	}

	nextDayEnd := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	if got := timeutil.FormatWIBEventRange(start, nextDayEnd); got != "Saturday, 19 Dec 2026, 14:30 WIB - Sunday, 20 Dec 2026, 09:00 WIB" {
		t.Errorf("multi-day range = %q", got)
	}
}

func TestFormatCalendarEventLabel(t *testing.T) {
	start := time.Date(2026, 12, 19, 7, 30, 0, 0, time.UTC)
	end := time.Date(2026, 12, 19, 8, 30, 0, 0, time.UTC)
	got := timeutil.FormatCalendarEventLabel("Weekly Sync", start, end)
	want := "Weekly Sync (Saturday, 19 Dec 2026, 14:30 - 15:30 WIB)"
	if got != want {
		t.Errorf("FormatCalendarEventLabel() = %q, want %q", got, want)
	}
}
