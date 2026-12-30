package commands

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/schedule"
)

func newCommandSchedule(t *testing.T, now func() time.Time) *schedule.Schedule {
	t.Helper()
	s, err := schedule.New(schedule.Config{
		Timezone:    "UTC",
		Environment: "testing",
		Logger:      discardLogger(),
		Output:      io.Discard,
		Now:         now,
	})
	if err != nil {
		t.Fatalf("schedule.New: %v", err)
	}
	return s
}

func TestSchedule(t *testing.T) {
	t.Run("command metadata", func(t *testing.T) {
		s := newCommandSchedule(t, time.Now)
		run := ScheduleRun(s)
		work := ScheduleWork(s)
		if run.Name() != "schedule:run" || run.Description() == "" {
			t.Fatalf("run name=%q desc=%q", run.Name(), run.Description())
		}
		if work.Name() != "schedule:work" || work.Description() == "" {
			t.Fatalf("work name=%q desc=%q", work.Name(), work.Description())
		}
	})

	t.Run("run executes due second tasks", func(t *testing.T) {
		now := time.Date(2026, 12, 22, 10, 0, 30, 0, time.UTC)
		s := newCommandSchedule(t, func() time.Time { return now })
		var secondRuns, minuteRuns int
		s.Call("second-task", func(context.Context) error {
			secondRuns++
			return nil
		}).EverySecond()
		s.Call("minute-task", func(context.Context) error {
			minuteRuns++
			return nil
		}).EveryMinute()

		code, out, errBuf := runDBCommand(t, ScheduleRun(s))
		if code != 0 || errBuf != "" {
			t.Fatalf("code=%d stderr=%q", code, errBuf)
		}
		if secondRuns != 1 {
			t.Fatalf("second task ran %d times, want 1", secondRuns)
		}
		if minuteRuns != 0 {
			t.Fatalf("minute task ran %d times at second 30, want 0", minuteRuns)
		}
		if out != "" {
			t.Fatalf("stdout = %q, want quiet", out)
		}
	})

	t.Run("run propagates check error", func(t *testing.T) {
		now := time.Date(2026, 12, 22, 10, 0, 30, 0, time.UTC)
		s := newCommandSchedule(t, func() time.Time { return now })
		var ran int
		s.Call("bad", func(context.Context) error {
			ran++
			return nil
		}).Cron("not-a-cron")

		code, out, errBuf := runDBCommand(t, ScheduleRun(s))
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if ran != 0 {
			t.Fatalf("invalid task ran %d times", ran)
		}
		if out != "" {
			t.Fatalf("stdout = %q", out)
		}
		if errBuf == "" {
			t.Fatal("expected error on stderr")
		}
	})

	t.Run("run propagates task error", func(t *testing.T) {
		now := time.Date(2026, 12, 22, 10, 0, 30, 0, time.UTC)
		s := newCommandSchedule(t, func() time.Time { return now })
		s.Call("boom", func(context.Context) error {
			return errors.New("task boom")
		}).EverySecond()

		code, out, errBuf := runDBCommand(t, ScheduleRun(s))
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out != "" {
			t.Fatalf("stdout = %q", out)
		}
		if !strings.Contains(errBuf, "error:") || !strings.Contains(errBuf, "task boom") {
			t.Fatalf("stderr = %q", errBuf)
		}
	})

	t.Run("nil schedules return errors", func(t *testing.T) {
		app, _, errBuf := newCommandsApp(t, ScheduleRun(nil))
		if code := app.Run(context.Background(), []string{"schedule:run"}); code != 1 {
			t.Fatalf("schedule:run exit = %d, want 1", code)
		}
		if !strings.Contains(errBuf.String(), "schedule:run: nil schedule") {
			t.Fatalf("stderr = %q", errBuf.String())
		}

		app2, _, errBuf2 := newCommandsApp(t, ScheduleWork(nil))
		if code := app2.Run(context.Background(), []string{"schedule:work"}); code != 1 {
			t.Fatalf("schedule:work exit = %d, want 1", code)
		}
		if !strings.Contains(errBuf2.String(), "schedule:work: nil schedule") {
			t.Fatalf("stderr = %q", errBuf2.String())
		}
	})

	t.Run("work aligns to whole seconds and stops on cancel", func(t *testing.T) {
		base := time.Date(2026, 12, 22, 10, 0, 30, 500_000_000, time.UTC)
		wantTarget := time.Date(2026, 12, 22, 10, 0, 31, 0, time.UTC)
		runTime := wantTarget

		oldNow, oldWait := scheduleWorkNow, scheduleWorkWait
		t.Cleanup(func() {
			scheduleWorkNow, scheduleWorkWait = oldNow, oldWait
		})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		waitCalls := 0
		var targets []time.Time
		scheduleWorkNow = func() time.Time { return base.Add(time.Duration(waitCalls) * time.Second) }
		scheduleWorkWait = func(ctx context.Context, target time.Time) bool {
			waitCalls++
			targets = append(targets, target)
			if waitCalls >= 3 {
				cancel()
				return false
			}
			return ctx.Err() == nil
		}

		s := newCommandSchedule(t, func() time.Time { return runTime })
		var ran int
		s.Call("tick", func(context.Context) error {
			ran++
			return nil
		}).EverySecond()

		app, out, errBuf := newCommandsApp(t, ScheduleWork(s))
		code := app.Run(ctx, []string{"schedule:work"})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr=%q", code, errBuf.String())
		}
		if ran != 2 {
			t.Fatalf("task ran %d times, want 2", ran)
		}
		if waitCalls != 3 {
			t.Fatalf("wait calls = %d, want 3", waitCalls)
		}
		for i, target := range targets {
			want := wantTarget.Add(time.Duration(i) * time.Second)
			if !target.Equal(want) {
				t.Fatalf("wait target[%d] = %s, want %s", i, target, want)
			}
		}
		if out.Len() != 0 || errBuf.Len() != 0 {
			t.Fatalf("unexpected output: out=%q err=%q", out.String(), errBuf.String())
		}
	})

	t.Run("work continues after task error", func(t *testing.T) {
		base := time.Date(2026, 12, 22, 10, 0, 30, 0, time.UTC)
		runTime := time.Date(2026, 12, 22, 10, 1, 0, 0, time.UTC)
		oldNow, oldWait := scheduleWorkNow, scheduleWorkWait
		t.Cleanup(func() {
			scheduleWorkNow, scheduleWorkWait = oldNow, oldWait
		})
		scheduleWorkNow = func() time.Time { return base }
		waitCalls := 0
		scheduleWorkWait = func(context.Context, time.Time) bool {
			waitCalls++
			return waitCalls < 2
		}

		s := newCommandSchedule(t, func() time.Time { return runTime })
		runs := 0
		s.Call("boom", func(context.Context) error {
			runs++
			return errors.New("task boom")
		}).EverySecond()

		app, out, errBuf := newCommandsApp(t, ScheduleWork(s))
		code := app.Run(context.Background(), []string{"schedule:work"})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr=%q", code, errBuf.String())
		}
		if waitCalls != 2 {
			t.Fatalf("wait calls = %d, want 2", waitCalls)
		}
		if runs != 1 {
			t.Fatalf("task ran %d times, want 1", runs)
		}
		if out.Len() != 0 || errBuf.Len() != 0 {
			t.Fatalf("unexpected output: out=%q err=%q", out.String(), errBuf.String())
		}
	})

	t.Run("waitUntilNextSecond waits for target or cancel", func(t *testing.T) {
		target := time.Now().Add(20 * time.Millisecond)
		if !waitUntilNextSecond(context.Background(), target) {
			t.Fatal("waitUntilNextSecond returned false without cancel")
		}
		if time.Now().Before(target) {
			t.Fatal("waitUntilNextSecond returned before target")
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if waitUntilNextSecond(ctx, time.Now().Add(time.Hour)) {
			t.Fatal("waitUntilNextSecond returned true for canceled context")
		}
	})

	t.Run("work fails fast on check error", func(t *testing.T) {
		oldNow, oldWait := scheduleWorkNow, scheduleWorkWait
		t.Cleanup(func() {
			scheduleWorkNow, scheduleWorkWait = oldNow, oldWait
		})
		scheduleWorkNow = func() time.Time {
			t.Fatal("should not wait on invalid schedule")
			return time.Time{}
		}
		scheduleWorkWait = func(context.Context, time.Time) bool {
			t.Fatal("should not wait on invalid schedule")
			return false
		}
		s := newCommandSchedule(t, time.Now)
		s.Call("bad", func(context.Context) error { return nil }).Cron("not-a-cron")

		app, out, errBuf := newCommandsApp(t, ScheduleWork(s))
		code := app.Run(context.Background(), []string{"schedule:work"})
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out.Len() != 0 {
			t.Fatalf("stdout = %q", out.String())
		}
		if !strings.Contains(errBuf.String(), "error:") {
			t.Fatalf("stderr = %q", errBuf.String())
		}
	})

	t.Run("work exits when context already canceled", func(t *testing.T) {
		s := newCommandSchedule(t, time.Now)
		var ran int
		s.Call("never", func(context.Context) error {
			ran++
			return nil
		}).EveryMinute()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		app, out, errBuf := newCommandsApp(t, ScheduleWork(s))
		start := time.Now()
		code := app.Run(ctx, []string{"schedule:work"})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr=%q", code, errBuf.String())
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("canceled work waited %s", elapsed)
		}
		if ran != 0 {
			t.Fatalf("task ran %d times", ran)
		}
		if out.Len() != 0 || errBuf.Len() != 0 {
			t.Fatalf("unexpected output: out=%q err=%q", out.String(), errBuf.String())
		}
	})
}

var _ console.Command = (*scheduleRunCommand)(nil)
var _ console.Command = (*scheduleWorkCommand)(nil)
