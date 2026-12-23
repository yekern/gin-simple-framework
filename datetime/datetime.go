// Package datetime provides date/time formatting, parsing in an explicit
// location, and day/week/month boundary helpers.
package datetime

import (
	"errors"
	"fmt"
	"time"
)

const (
	// LayoutDate is the date-only layout.
	LayoutDate = "2006-01-02"
	// LayoutDateTime is the date and time layout.
	LayoutDateTime = "2006-01-02 15:04:05"
	// LayoutClock is the time-only layout.
	LayoutClock = "15:04:05"
)

// FormatDate formats t as LayoutDate in t's own location.
func FormatDate(t time.Time) string { return t.Format(LayoutDate) }

// FormatDateTime formats t as LayoutDateTime in t's own location.
func FormatDateTime(t time.Time) string { return t.Format(LayoutDateTime) }

// FormatClock formats t as LayoutClock in t's own location.
func FormatClock(t time.Time) string { return t.Format(LayoutClock) }

// ParseDate parses s as LayoutDate interpreted in loc.
func ParseDate(s string, loc *time.Location) (time.Time, error) {
	return ParseIn(LayoutDate, s, loc)
}

// ParseDateTime parses s as LayoutDateTime interpreted in loc.
func ParseDateTime(s string, loc *time.Location) (time.Time, error) {
	return ParseIn(LayoutDateTime, s, loc)
}

// ParseIn parses s with the given Go layout interpreted as wall-clock time in
// loc. A nil loc is an error; parse failures wrap *time.ParseError.
func ParseIn(layout, s string, loc *time.Location) (time.Time, error) {
	if loc == nil {
		return time.Time{}, errors.New("datetime: nil location")
	}
	t, err := time.ParseInLocation(layout, s, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("datetime: parse %q: %w", layout, err)
	}
	return t, nil
}

// StartOfDay returns the start of t's day (00:00:00.000000000) in t's location.
func StartOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// EndOfDay returns the last nanosecond of t's day in t's location, equal to
// the start of the next day minus 1ns.
func EndOfDay(t time.Time) time.Time {
	return StartOfDay(t.AddDate(0, 0, 1)).Add(-time.Nanosecond)
}

// StartOfWeek returns Monday 00:00:00.000000000 of t's week in t's location.
func StartOfWeek(t time.Time) time.Time {
	offset := (int(t.Weekday()) + 6) % 7 // Monday=0 ... Sunday=6
	return StartOfDay(t.AddDate(0, 0, -offset))
}

// EndOfWeek returns Sunday 23:59:59.999999999 of t's week in t's location,
// equal to the next Monday's StartOfWeek minus 1ns.
func EndOfWeek(t time.Time) time.Time {
	return StartOfWeek(t.AddDate(0, 0, 7)).Add(-time.Nanosecond)
}

// StartOfMonth returns the first day of t's month at 00:00:00.000000000 in
// t's location.
func StartOfMonth(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
}

// EndOfMonth returns the last nanosecond of t's month in t's location, equal
// to the start of the next month minus 1ns.
func EndOfMonth(t time.Time) time.Time {
	next := time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, t.Location())
	return next.Add(-time.Nanosecond)
}
