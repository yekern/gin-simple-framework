package datetime

import (
	"errors"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestFormat(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)
	instant := time.Date(2026, 12, 23, 9, 8, 7, 123456789, cst)

	if got, want := FormatDate(instant), "2026-12-23"; got != want {
		t.Errorf("FormatDate = %q, want %q", got, want)
	}
	if got, want := FormatDateTime(instant), "2026-12-23 09:08:07"; got != want {
		t.Errorf("FormatDateTime = %q, want %q", got, want)
	}
	if got, want := FormatClock(instant), "09:08:07"; got != want {
		t.Errorf("FormatClock = %q, want %q", got, want)
	}

	// Formatting uses t's own location rather than the host location.
	sameInstantUTC := instant.UTC()
	if got, want := FormatDateTime(sameInstantUTC), "2026-12-23 01:08:07"; got != want {
		t.Errorf("FormatDateTime(UTC) = %q, want %q", got, want)
	}
	if got, want := FormatDate(sameInstantUTC), "2026-12-23"; got != want {
		t.Errorf("FormatDate(UTC) = %q, want %q", got, want)
	}

	// Shortcut functions agree with the exported layout constants.
	if got := instant.Format(LayoutDate); got != FormatDate(instant) {
		t.Errorf("t.Format(LayoutDate) = %q, FormatDate = %q", got, FormatDate(instant))
	}
	if got := instant.Format(LayoutDateTime); got != FormatDateTime(instant) {
		t.Errorf("t.Format(LayoutDateTime) = %q, FormatDateTime = %q", got, FormatDateTime(instant))
	}
	if got := instant.Format(LayoutClock); got != FormatClock(instant) {
		t.Errorf("t.Format(LayoutClock) = %q, FormatClock = %q", got, FormatClock(instant))
	}

	// Date change across timezones reflects each location.
	utcLate := time.Date(2026, 12, 23, 23, 30, 0, 0, time.UTC)
	if got := FormatDate(utcLate); got != "2026-12-23" {
		t.Errorf("FormatDate(UTC late) = %q", got)
	}
	if got := FormatDate(utcLate.In(cst)); got != "2026-12-24" {
		t.Errorf("FormatDate(+08 late) = %q", got)
	}
}

func TestParse(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)
	utc := time.UTC

	t.Run("parse date", func(t *testing.T) {
		got, err := ParseDate("2026-12-23", cst)
		if err != nil {
			t.Fatalf("ParseDate error: %v", err)
		}
		want := time.Date(2026, 12, 23, 0, 0, 0, 0, cst)
		if !got.Equal(want) {
			t.Errorf("ParseDate = %v, want %v", got, want)
		}
		if got.Location() != cst {
			t.Errorf("ParseDate location = %v, want %v", got.Location(), cst)
		}
		if hour, min, sec := got.Clock(); hour != 0 || min != 0 || sec != 0 {
			t.Errorf("ParseDate clock = %d:%d:%d, want 00:00:00", hour, min, sec)
		}
	})

	t.Run("parse datetime", func(t *testing.T) {
		got, err := ParseDateTime("2026-12-23 15:04:05", cst)
		if err != nil {
			t.Fatalf("ParseDateTime error: %v", err)
		}
		want := time.Date(2026, 12, 23, 15, 4, 5, 0, cst)
		if !got.Equal(want) || got.Location() != cst {
			t.Errorf("ParseDateTime = %v (%v), want %v (%v)", got, got.Location(), want, cst)
		}
	})

	t.Run("parse in custom layout", func(t *testing.T) {
		got, err := ParseIn("2006/01/02 15:04", "2026/12/23 09:08", cst)
		if err != nil {
			t.Fatalf("ParseIn error: %v", err)
		}
		want := time.Date(2026, 12, 23, 9, 8, 0, 0, cst)
		if !got.Equal(want) || got.Location() != cst {
			t.Errorf("ParseIn = %v (%v), want %v (%v)", got, got.Location(), want, cst)
		}
	})

	t.Run("same wall clock in different locations", func(t *testing.T) {
		inCST, err := ParseDateTime("2026-12-23 12:00:00", cst)
		if err != nil {
			t.Fatal(err)
		}
		inUTC, err := ParseDateTime("2026-12-23 12:00:00", utc)
		if err != nil {
			t.Fatal(err)
		}
		if diff := inCST.Sub(inUTC); diff != -8*time.Hour {
			t.Errorf("CST - UTC = %v, want -8h", diff)
		}
		if inCST.Location() != cst || inUTC.Location() != utc {
			t.Errorf("locations = %v, %v; want %v, %v", inCST.Location(), inUTC.Location(), cst, utc)
		}
	})

	t.Run("nil location", func(t *testing.T) {
		if _, err := ParseDate("2026-12-23", nil); err == nil {
			t.Error("ParseDate nil loc returned nil error")
		}
		if _, err := ParseDateTime("2026-12-23 15:04:05", nil); err == nil {
			t.Error("ParseDateTime nil loc returned nil error")
		}
		if _, err := ParseIn(LayoutDate, "2026-12-23", nil); err == nil {
			t.Error("ParseIn nil loc returned nil error")
		}
	})

	t.Run("invalid input wraps ParseError", func(t *testing.T) {
		cases := []struct {
			name string
			call func() error
		}{
			{"ParseDate", func() error { _, err := ParseDate("2026-13-40", cst); return err }},
			{"ParseDateTime", func() error { _, err := ParseDateTime("not-a-datetime", cst); return err }},
			{"ParseIn", func() error { _, err := ParseIn("2006/01/02", "2026-12-23", cst); return err }},
		}
		for _, tc := range cases {
			err := tc.call()
			if err == nil {
				t.Errorf("%s invalid input returned nil error", tc.name)
				continue
			}
			var parseErr *time.ParseError
			if !errors.As(err, &parseErr) {
				t.Errorf("%s error %v does not wrap *time.ParseError", tc.name, err)
			}
		}
	})
}

func TestBoundaries(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)

	t.Run("day", func(t *testing.T) {
		in := time.Date(2026, 12, 23, 15, 4, 5, 123, cst)
		start := StartOfDay(in)
		end := EndOfDay(in)

		wantStart := time.Date(2026, 12, 23, 0, 0, 0, 0, cst)
		if !start.Equal(wantStart) || start.Location() != cst {
			t.Errorf("StartOfDay = %v (%v), want %v", start, start.Location(), wantStart)
		}
		if got := FormatDateTime(end); got != "2026-12-23 23:59:59" {
			t.Errorf("FormatDateTime(EndOfDay) = %q", got)
		}
		if end.Nanosecond() != 999999999 || end.Location() != cst {
			t.Errorf("EndOfDay = %v (%v)", end, end.Location())
		}
		nextStart := StartOfDay(in.AddDate(0, 0, 1))
		if !end.Add(time.Nanosecond).Equal(nextStart) {
			t.Errorf("EndOfDay + 1ns = %v, want %v", end.Add(time.Nanosecond), nextStart)
		}
	})

	t.Run("week", func(t *testing.T) {
		// 2026-12-23 is a Wednesday; week starts Monday 2026-12-21.
		wed := time.Date(2026, 12, 23, 15, 0, 0, 0, cst)
		wantMonday := time.Date(2026, 12, 21, 0, 0, 0, 0, cst)
		if got := StartOfWeek(wed); !got.Equal(wantMonday) || got.Location() != cst {
			t.Errorf("StartOfWeek(Wed) = %v (%v), want %v", got, got.Location(), wantMonday)
		}
		// Sunday belongs to the same Monday-start week.
		sun := time.Date(2026, 12, 27, 10, 0, 0, 0, cst)
		if got := StartOfWeek(sun); !got.Equal(wantMonday) {
			t.Errorf("StartOfWeek(Sun) = %v, want %v", got, wantMonday)
		}
		if got := EndOfWeek(sun); got.Year() != 2026 || got.Month() != 12 || got.Day() != 27 ||
			got.Hour() != 23 || got.Minute() != 59 || got.Second() != 59 || got.Nanosecond() != 999999999 {
			t.Errorf("EndOfWeek(Sun) = %v", got)
		}
		// Monday itself.
		mon := time.Date(2026, 12, 21, 8, 0, 0, 0, cst)
		if got := StartOfWeek(mon); !got.Equal(wantMonday) {
			t.Errorf("StartOfWeek(Mon) = %v, want %v", got, wantMonday)
		}
		end := EndOfWeek(wed)
		if !end.Equal(time.Date(2026, 12, 27, 23, 59, 59, 999999999, cst)) || end.Location() != cst {
			t.Errorf("EndOfWeek(Wed) = %v", end)
		}
		if !end.Add(time.Nanosecond).Equal(StartOfWeek(wed.AddDate(0, 0, 7))) {
			t.Errorf("EndOfWeek + 1ns = %v", end.Add(time.Nanosecond))
		}
	})

	t.Run("month", func(t *testing.T) {
		in := time.Date(2026, 12, 23, 15, 0, 0, 0, cst)
		start := StartOfMonth(in)
		end := EndOfMonth(in)
		if !start.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, cst)) || start.Location() != cst {
			t.Errorf("StartOfMonth = %v", start)
		}
		if !end.Equal(time.Date(2026, 12, 31, 23, 59, 59, 999999999, cst)) || end.Location() != cst {
			t.Errorf("EndOfMonth = %v", end)
		}
		// Cross-month: last day of January.
		jan := time.Date(2026, 1, 15, 0, 0, 0, 0, cst)
		if got := EndOfMonth(jan); !got.Equal(time.Date(2026, 1, 31, 23, 59, 59, 999999999, cst)) {
			t.Errorf("EndOfMonth(Jan) = %v", got)
		}
		// Leap year February has 29 days.
		leapFeb := time.Date(2024, 2, 10, 0, 0, 0, 0, cst)
		if got := EndOfMonth(leapFeb); got.Day() != 29 || got.Month() != time.February {
			t.Errorf("EndOfMonth(Feb 2024) = %v", got)
		}
		// Non-leap February has 28 days.
		feb := time.Date(2026, 2, 10, 0, 0, 0, 0, cst)
		if got := EndOfMonth(feb); got.Day() != 28 || got.Month() != time.February {
			t.Errorf("EndOfMonth(Feb 2026) = %v", got)
		}
		if !EndOfMonth(in).Add(time.Nanosecond).Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, cst)) {
			t.Errorf("EndOfMonth(Dec) + 1ns = %v", EndOfMonth(in).Add(time.Nanosecond))
		}
	})

	t.Run("dst safe", func(t *testing.T) {
		ny, err := time.LoadLocation("America/New_York")
		if err != nil {
			t.Skipf("America/New_York unavailable: %v", err)
		}
		spring := time.Date(2026, 3, 8, 12, 0, 0, 0, ny) // DST starts this day
		springStart := StartOfDay(spring)
		springEnd := EndOfDay(spring)
		if springStart.Location() != ny || springEnd.Location() != ny {
			t.Errorf("DST locations = %v, %v; want %v", springStart.Location(), springEnd.Location(), ny)
		}
		if dayLen := springEnd.Sub(springStart) + time.Nanosecond; dayLen != 23*time.Hour {
			t.Errorf("spring day length = %v, want 23h", dayLen)
		}
		if nextDay := StartOfDay(spring.AddDate(0, 0, 1)); !springEnd.Add(time.Nanosecond).Equal(nextDay) {
			t.Errorf("spring EndOfDay + 1ns = %v, want %v", springEnd.Add(time.Nanosecond), nextDay)
		}

		fall := time.Date(2026, 11, 1, 12, 0, 0, 0, ny) // DST ends this day
		fallStart := StartOfDay(fall)
		fallEnd := EndOfDay(fall)
		if dayLen := fallEnd.Sub(fallStart) + time.Nanosecond; dayLen != 25*time.Hour {
			t.Errorf("fall day length = %v, want 25h", dayLen)
		}
		if fallEnd.Location() != ny {
			t.Errorf("fall EndOfDay location = %v, want %v", fallEnd.Location(), ny)
		}
		if !EndOfMonth(fall).Add(time.Nanosecond).Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, ny)) {
			t.Errorf("EndOfMonth across DST = %v", EndOfMonth(fall))
		}
	})
}
