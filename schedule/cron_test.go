package schedule

import (
	"context"
	"testing"
	"time"
)

func TestCron(t *testing.T) {
	t.Run("matches fields and special weekday zero and seven", func(t *testing.T) {
		cases := []struct {
			name string
			expr string
			at   time.Time
			want bool
		}{
			{
				name: "five-field wildcard matches second zero",
				expr: "* * * * *",
				at:   time.Date(2026, 1, 1, 12, 34, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "five-field wildcard does not match other seconds",
				expr: "* * * * *",
				at:   time.Date(2026, 1, 1, 12, 34, 1, 0, time.UTC),
				want: false,
			},
			{
				name: "six-field second match",
				expr: "30 * * * * *",
				at:   time.Date(2026, 1, 1, 12, 34, 30, 0, time.UTC),
				want: true,
			},
			{
				name: "six-field second mismatch",
				expr: "30 * * * * *",
				at:   time.Date(2026, 1, 1, 12, 34, 31, 0, time.UTC),
				want: false,
			},
			{
				name: "six-field second step match",
				expr: "*/15 10 10 * * *",
				at:   time.Date(2026, 1, 1, 10, 10, 45, 0, time.UTC),
				want: true,
			},
			{
				name: "six-field second step mismatch",
				expr: "*/15 10 10 * * *",
				at:   time.Date(2026, 1, 1, 10, 10, 46, 0, time.UTC),
				want: false,
			},
			{
				name: "six-field day fields restricted match day of month",
				expr: "0 0 0 15 * 1",
				at:   time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "minute and hour match",
				expr: "15 10 * * *",
				at:   time.Date(2026, 1, 1, 10, 15, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "minute mismatch",
				expr: "15 10 * * *",
				at:   time.Date(2026, 1, 1, 10, 16, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "hour mismatch",
				expr: "15 10 * * *",
				at:   time.Date(2026, 1, 1, 11, 15, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "minute step",
				expr: "*/5 * * * *",
				at:   time.Date(2026, 1, 1, 12, 55, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "minute step mismatch",
				expr: "*/5 * * * *",
				at:   time.Date(2026, 1, 1, 12, 56, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "weekday seven is Sunday",
				expr: "0 0 * * 7",
				at:   time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "weekday seven does not match Monday",
				expr: "0 0 * * 7",
				at:   time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "case insensitive month and weekday names",
				expr: "0 9 * jan mon",
				at:   time.Date(2026, 1, 5, 9, 0, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "month name mismatch",
				expr: "0 9 * JAN MON",
				at:   time.Date(2026, 2, 2, 9, 0, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "weekday range Monday to Friday",
				expr: "0 8 * * MON-FRI",
				at:   time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "weekday range excludes Saturday",
				expr: "0 8 * * MON-FRI",
				at:   time.Date(2026, 1, 3, 8, 0, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "list matches",
				expr: "5,10,15 * * * *",
				at:   time.Date(2026, 1, 1, 12, 10, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "list mismatch",
				expr: "5,10,15 * * * *",
				at:   time.Date(2026, 1, 1, 12, 11, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "stepped range matches",
				expr: "5-20/5 * * * *",
				at:   time.Date(2026, 1, 1, 12, 15, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "stepped range mismatch",
				expr: "5-20/5 * * * *",
				at:   time.Date(2026, 1, 1, 12, 21, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "both day fields restricted match day of month",
				expr: "0 0 15 * 1",
				at:   time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "both day fields restricted match weekday",
				expr: "0 0 15 * 1",
				at:   time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "both day fields restricted mismatch both",
				expr: "0 0 15 * 1",
				at:   time.Date(2026, 1, 14, 0, 0, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "only day of month restricted",
				expr: "0 0 15 * *",
				at:   time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "only day of month restricted mismatch",
				expr: "0 0 15 * *",
				at:   time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC),
				want: false,
			},
			{
				name: "only weekday restricted",
				expr: "0 0 * * 1",
				at:   time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC),
				want: true,
			},
			{
				name: "only weekday restricted mismatch",
				expr: "0 0 * * 1",
				at:   time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
				want: false,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				expr, err := parseCron(tc.expr)
				if err != nil {
					t.Fatalf("parseCron(%q): %v", tc.expr, err)
				}
				if got := expr.matches(tc.at); got != tc.want {
					t.Fatalf("matches(%q, %s) = %v, want %v", tc.expr, tc.at, got, tc.want)
				}
			})
		}
	})

	t.Run("rejects invalid expressions", func(t *testing.T) {
		invalid := []string{
			"",
			"* * * *",
			"* * * * * * *",
			"60 * * * * *",
			"*/0 * * * * *",
			"* * * * * 8",
			"60 * * * *",
			"* 24 * * *",
			"* * 0 * *",
			"* * 32 * *",
			"* * * 0 *",
			"* * * 13 *",
			"* * * * 8",
			"10-5 * * * *",
			"*/0 * * * *",
			"*/x * * * *",
			"* * * FOO *",
			"0 0 L * *",
			"0 0 * * 1#2",
			"@daily",
			"1,,2 * * * *",
			",1 * * * *",
			"1/ * * * *",
		}
		for _, expr := range invalid {
			t.Run(expr, func(t *testing.T) {
				if _, err := parseCron(expr); err == nil {
					t.Fatalf("parseCron(%q) succeeded, want error", expr)
				}
			})
		}
	})

	t.Run("timezone conversion matches local time", func(t *testing.T) {
		s := mustSchedule(t, Config{
			Timezone:    "Asia/Shanghai",
			Environment: "production",
			Logger:      discardLogger(),
		})
		daily := s.Call("daily", func(context.Context) error { return nil }).DailyAt("03:00")

		// 19:00 UTC is 03:00 the next day in Asia/Shanghai.
		match := time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC)
		if reason, err := daily.evaluate(context.Background(), match, s.cfg); err != nil || reason != "" {
			t.Fatalf("evaluate(matching instant) = (%q, %v), want run", reason, err)
		}
		earlier := time.Date(2026, 12, 22, 18, 59, 0, 0, time.UTC)
		if reason, err := daily.evaluate(context.Background(), earlier, s.cfg); err != nil || reason != skipReasonCron {
			t.Fatalf("evaluate(non-matching instant) = (%q, %v), want %q", reason, err, skipReasonCron)
		}

		utcTask := s.Call("utc", func(context.Context) error { return nil }).
			Timezone("UTC").
			DailyAt("19:00")
		if reason, err := utcTask.evaluate(context.Background(), match, s.cfg); err != nil || reason != "" {
			t.Fatalf("evaluate(UTC override) = (%q, %v), want run", reason, err)
		}
		other := time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC)
		utcHourly := s.Call("utc-hourly", func(context.Context) error { return nil }).
			Timezone("UTC").
			DailyAt("03:00")
		if reason, err := utcHourly.evaluate(context.Background(), other, s.cfg); err != nil || reason != skipReasonCron {
			t.Fatalf("evaluate(UTC task at 19:00 UTC) = (%q, %v), want %q", reason, err, skipReasonCron)
		}
	})
}
