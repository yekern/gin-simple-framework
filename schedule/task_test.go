package schedule

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/queue"
)

func mustSchedule(t *testing.T, cfg Config) *Schedule {
	t.Helper()
	s, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func noopCall(context.Context) error { return nil }

func TestFrequencies(t *testing.T) {
	cases := []struct {
		name      string
		configure func(*Task)
		want      string
	}{
		{"default every minute", func(*Task) {}, "0 * * * * *"},
		{"every second", func(t *Task) { t.EverySecond() }, "* * * * * *"},
		{"every five seconds", func(t *Task) { t.EverySeconds(5) }, "*/5 * * * * *"},
		{"every minute", func(t *Task) { t.EveryMinute() }, "0 * * * * *"},
		{"every minute after every second resets seconds", func(t *Task) { t.EverySecond().EveryMinute() }, "0 * * * * *"},
		{"every five minutes", func(t *Task) { t.EveryFiveMinutes() }, "0 */5 * * * *"},
		{"every ten minutes", func(t *Task) { t.EveryTenMinutes() }, "0 */10 * * * *"},
		{"every fifteen minutes", func(t *Task) { t.EveryFifteenMinutes() }, "0 */15 * * * *"},
		{"every thirty minutes", func(t *Task) { t.EveryThirtyMinutes() }, "0 */30 * * * *"},
		{"hourly", func(t *Task) { t.Hourly() }, "0 0 * * * *"},
		{"hourly at", func(t *Task) { t.HourlyAt(17) }, "0 17 * * * *"},
		{"daily", func(t *Task) { t.Daily() }, "0 0 0 * * *"},
		{"daily at", func(t *Task) { t.DailyAt("03:00") }, "0 0 3 * * *"},
		{
			"at preserves other fields",
			func(t *Task) { t.Cron("10 5 15 6 2").At("23:59") },
			"0 59 23 15 6 2",
		},
		{
			"daily at preserves other fields",
			func(t *Task) { t.Cron("10 5 15 6 2").DailyAt("03:00") },
			"0 0 3 15 6 2",
		},
		{
			"days",
			func(t *Task) { t.Days(time.Monday, time.Wednesday) },
			"0 * * * * 1,3",
		},
		{"weekdays", func(t *Task) { t.Weekdays() }, "0 * * * * 1-5"},
		{"weekends", func(t *Task) { t.Weekends() }, "0 * * * * 0,6"},
		{
			"weekly on",
			func(t *Task) { t.WeeklyOn(time.Monday, "08:00") },
			"0 0 8 * * 1",
		},
		{
			"monthly on",
			func(t *Task) { t.MonthlyOn(4, "15:00") },
			"0 0 15 4 * *",
		},
		{
			"cron replaces expression with five fields",
			func(t *Task) { t.Cron("*/10 8-17 * * MON-FRI") },
			"0 */10 8-17 * * MON-FRI",
		},
		{
			"cron replaces expression with six fields",
			func(t *Task) { t.Cron("30 */10 8-17 * * MON-FRI") },
			"30 */10 8-17 * * MON-FRI",
		},
		{
			"frequency changes only its field",
			func(t *Task) { t.Cron("5 4 3 2 1").EveryFiveMinutes() },
			"0 */5 4 3 2 1",
		},
		{
			"every five minutes resets non-zero seconds",
			func(t *Task) { t.Cron("30 5 4 3 2 1").EveryFiveMinutes() },
			"0 */5 4 3 2 1",
		},
		{
			"at resets non-zero seconds",
			func(t *Task) { t.Cron("30 10 5 15 6 2").At("23:59") },
			"0 59 23 15 6 2",
		},
		{
			"chain frequency and weekday",
			func(t *Task) { t.EveryFiveMinutes().Weekdays() },
			"0 */5 * * * 1-5",
		},
		{
			"weekdays preserves seconds",
			func(t *Task) { t.Cron("30 * * * * *").Weekdays() },
			"30 * * * * 1-5",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := mustSchedule(t, Config{Timezone: "UTC", Logger: discardLogger()})
			task := s.Call("task", noopCall)
			tc.configure(task)
			if got := task.expression(); got != tc.want {
				t.Fatalf("expression = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConstraints(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 30, 0, 0, time.UTC)
	baseCfg := Config{
		Timezone:    "UTC",
		Environment: "production",
		Logger:      discardLogger(),
		Now:         func() time.Time { return fixed },
	}
	at := func(hour, minute int) time.Time {
		return time.Date(2026, 12, 22, hour, minute, 0, 0, time.UTC)
	}
	newTask := func(t *testing.T, cfg Config) (*Schedule, *Task) {
		t.Helper()
		s := mustSchedule(t, cfg)
		return s, s.Call("task", noopCall)
	}

	t.Run("cron mismatch skips before conditions", func(t *testing.T) {
		s, task := newTask(t, baseCfg)
		called := 0
		task.Cron("0 11 * * *").
			When(func(context.Context) (bool, error) { called++; return true, nil }).
			Skip(func(context.Context) (bool, error) { called++; return false, nil })
		reason, err := task.evaluate(context.Background(), fixed, s.cfg)
		if err != nil || reason != skipReasonCron {
			t.Fatalf("evaluate = (%q, %v), want (%q, nil)", reason, err, skipReasonCron)
		}
		if called != 0 {
			t.Fatalf("conditions called %d times, want 0", called)
		}
	})

	t.Run("environment match and mismatch", func(t *testing.T) {
		s, task := newTask(t, baseCfg)
		called := 0
		task.Environments("local").
			When(func(context.Context) (bool, error) { called++; return true, nil })
		reason, err := task.evaluate(context.Background(), fixed, s.cfg)
		if err != nil || reason != skipReasonEnvironment {
			t.Fatalf("evaluate = (%q, %v), want (%q, nil)", reason, err, skipReasonEnvironment)
		}
		if called != 0 {
			t.Fatalf("When called %d times after environment skip, want 0", called)
		}

		s, task = newTask(t, baseCfg)
		task.Environments("local", "production")
		if reason, err := task.evaluate(context.Background(), fixed, s.cfg); err != nil || reason != "" {
			t.Fatalf("matching environment = (%q, %v), want run", reason, err)
		}

		s, task = newTask(t, baseCfg)
		if reason, err := task.evaluate(context.Background(), fixed, s.cfg); err != nil || reason != "" {
			t.Fatalf("empty environments = (%q, %v), want run", reason, err)
		}
	})

	t.Run("between is inclusive", func(t *testing.T) {
		s, task := newTask(t, baseCfg)
		task.Between("10:30", "11:00")
		if reason, err := task.evaluate(context.Background(), at(10, 30), s.cfg); err != nil || reason != "" {
			t.Fatalf("start boundary = (%q, %v), want run", reason, err)
		}
		if reason, err := task.evaluate(context.Background(), at(11, 0), s.cfg); err != nil || reason != "" {
			t.Fatalf("end boundary = (%q, %v), want run", reason, err)
		}
		if reason, err := task.evaluate(context.Background(), at(10, 29), s.cfg); err != nil || reason != skipReasonWindow {
			t.Fatalf("before start = (%q, %v), want %q", reason, err, skipReasonWindow)
		}
		if reason, err := task.evaluate(context.Background(), at(11, 1), s.cfg); err != nil || reason != skipReasonWindow {
			t.Fatalf("after end = (%q, %v), want %q", reason, err, skipReasonWindow)
		}
	})

	t.Run("between across midnight", func(t *testing.T) {
		s, task := newTask(t, baseCfg)
		task.Between("23:00", "04:00")
		for _, tc := range []struct {
			name string
			now  time.Time
			want string
		}{
			{"late night", at(23, 0), ""},
			{"midnight", at(0, 0), ""},
			{"end boundary", at(4, 0), ""},
			{"after end", at(4, 1), skipReasonWindow},
			{"before start", at(22, 59), skipReasonWindow},
		} {
			if reason, err := task.evaluate(context.Background(), tc.now, s.cfg); err != nil || reason != tc.want {
				t.Fatalf("%s = (%q, %v), want (%q, nil)", tc.name, reason, err, tc.want)
			}
		}
	})

	t.Run("unless between inverts the window", func(t *testing.T) {
		s, task := newTask(t, baseCfg)
		task.UnlessBetween("10:00", "11:00")
		for _, tc := range []struct {
			name string
			now  time.Time
			want string
		}{
			{"start boundary", at(10, 0), skipReasonWindow},
			{"inside", at(10, 30), skipReasonWindow},
			{"end boundary", at(11, 0), skipReasonWindow},
			{"after", at(11, 1), ""},
			{"before", at(9, 59), ""},
		} {
			if reason, err := task.evaluate(context.Background(), tc.now, s.cfg); err != nil || reason != tc.want {
				t.Fatalf("%s = (%q, %v), want (%q, nil)", tc.name, reason, err, tc.want)
			}
		}

		s, task = newTask(t, baseCfg)
		task.UnlessBetween("23:00", "04:00")
		if reason, err := task.evaluate(context.Background(), at(23, 30), s.cfg); err != nil || reason != skipReasonWindow {
			t.Fatalf("cross-midnight skipped = (%q, %v)", reason, err)
		}
		if reason, err := task.evaluate(context.Background(), at(2, 0), s.cfg); err != nil || reason != skipReasonWindow {
			t.Fatalf("cross-midnight skipped at night = (%q, %v)", reason, err)
		}
		if reason, err := task.evaluate(context.Background(), at(12, 0), s.cfg); err != nil || reason != "" {
			t.Fatalf("cross-midnight outside = (%q, %v), want run", reason, err)
		}
	})

	t.Run("multiple windows all must admit", func(t *testing.T) {
		s, task := newTask(t, baseCfg)
		task.Between("08:00", "17:00").Between("10:00", "11:00")
		if reason, err := task.evaluate(context.Background(), at(10, 30), s.cfg); err != nil || reason != "" {
			t.Fatalf("inside both = (%q, %v), want run", reason, err)
		}
		if reason, err := task.evaluate(context.Background(), at(9, 0), s.cfg); err != nil || reason != skipReasonWindow {
			t.Fatalf("outside second = (%q, %v), want %q", reason, err, skipReasonWindow)
		}
		if reason, err := task.evaluate(context.Background(), at(12, 0), s.cfg); err != nil || reason != skipReasonWindow {
			t.Fatalf("outside second later = (%q, %v), want %q", reason, err, skipReasonWindow)
		}
	})

	t.Run("when all true or skips or fails", func(t *testing.T) {
		s, task := newTask(t, baseCfg)
		calls := 0
		task.When(func(context.Context) (bool, error) { calls++; return true, nil }).
			When(func(context.Context) (bool, error) { calls++; return true, nil })
		if reason, err := task.evaluate(context.Background(), fixed, s.cfg); err != nil || reason != "" {
			t.Fatalf("all true = (%q, %v), want run", reason, err)
		}
		if calls != 2 {
			t.Fatalf("When calls = %d, want 2", calls)
		}

		s, task = newTask(t, baseCfg)
		skipCalled := 0
		task.When(func(context.Context) (bool, error) { return true, nil }).
			When(func(context.Context) (bool, error) { return false, nil }).
			Skip(func(context.Context) (bool, error) { skipCalled++; return true, nil })
		reason, err := task.evaluate(context.Background(), fixed, s.cfg)
		if err != nil || reason != skipReasonWhen {
			t.Fatalf("When false = (%q, %v), want (%q, nil)", reason, err, skipReasonWhen)
		}
		if skipCalled != 0 {
			t.Fatalf("Skip called %d times after When false, want 0", skipCalled)
		}

		s, task = newTask(t, baseCfg)
		sentinel := errors.New("condition failed")
		skipCalled = 0
		task.When(func(context.Context) (bool, error) { return false, sentinel }).
			Skip(func(context.Context) (bool, error) { skipCalled++; return true, nil })
		reason, err = task.evaluate(context.Background(), fixed, s.cfg)
		if reason != "" || !errors.Is(err, sentinel) {
			t.Fatalf("When error = (%q, %v), want empty reason and sentinel error", reason, err)
		}
		if skipCalled != 0 {
			t.Fatalf("Skip called %d times after When error, want 0", skipCalled)
		}
	})

	t.Run("skip true skips and error fails", func(t *testing.T) {
		s, task := newTask(t, baseCfg)
		calls := 0
		task.Skip(func(context.Context) (bool, error) { calls++; return false, nil }).
			Skip(func(context.Context) (bool, error) { calls++; return true, nil })
		if reason, err := task.evaluate(context.Background(), fixed, s.cfg); err != nil || reason != skipReasonSkip {
			t.Fatalf("Skip true = (%q, %v), want (%q, nil)", reason, err, skipReasonSkip)
		}
		if calls != 2 {
			t.Fatalf("Skip calls = %d, want 2", calls)
		}

		s, task = newTask(t, baseCfg)
		sentinel := errors.New("skip check failed")
		task.Skip(func(context.Context) (bool, error) { return false, sentinel })
		reason, err := task.evaluate(context.Background(), fixed, s.cfg)
		if reason != "" || !errors.Is(err, sentinel) {
			t.Fatalf("Skip error = (%q, %v), want empty reason and sentinel error", reason, err)
		}
	})

	t.Run("timezone applies to windows and cron", func(t *testing.T) {
		cfg := baseCfg
		cfg.Timezone = "Asia/Shanghai"
		s, task := newTask(t, cfg)
		task.Between("09:00", "09:30").DailyAt("09:00")
		localNine := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC) // 09:00 Asia/Shanghai
		if reason, err := task.evaluate(context.Background(), localNine, s.cfg); err != nil || reason != "" {
			t.Fatalf("local 09:00 = (%q, %v), want run", reason, err)
		}
		localBefore := time.Date(2026, 12, 22, 0, 59, 0, 0, time.UTC) // 08:59 Asia/Shanghai
		if reason, err := task.evaluate(context.Background(), localBefore, s.cfg); err != nil || reason != skipReasonCron {
			t.Fatalf("local 08:59 = (%q, %v), want %q", reason, err, skipReasonCron)
		}

		s, task = newTask(t, cfg)
		task.Timezone("UTC").Between("09:00", "09:30")
		if reason, err := task.evaluate(context.Background(), localNine, s.cfg); err != nil || reason != skipReasonWindow {
			t.Fatalf("UTC override at 01:00 = (%q, %v), want %q", reason, err, skipReasonWindow)
		}
		utcNine := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
		if reason, err := task.evaluate(context.Background(), utcNine, s.cfg); err != nil || reason != "" {
			t.Fatalf("UTC override at 09:00 = (%q, %v), want run", reason, err)
		}
	})

	t.Run("passes context to conditions", func(t *testing.T) {
		type ctxKey struct{}
		ctx := context.WithValue(context.Background(), ctxKey{}, "marker")
		s, task := newTask(t, baseCfg)
		seen := ""
		task.When(func(ctx context.Context) (bool, error) {
			seen, _ = ctx.Value(ctxKey{}).(string)
			return true, nil
		})
		if reason, err := task.evaluate(ctx, fixed, s.cfg); err != nil || reason != "" {
			t.Fatalf("evaluate = (%q, %v), want run", reason, err)
		}
		if seen != "marker" {
			t.Fatalf("condition context value = %q, want marker", seen)
		}
	})
}

type checkJob struct{}

func (checkJob) Handle(context.Context) error { return nil }

type checkNamedJob struct{}

func (checkNamedJob) Handle(context.Context) error { return nil }
func (checkNamedJob) JobName() string              { return "scheduled_named" }

type checkQueuedJob struct{}

func (checkQueuedJob) Handle(context.Context) error { return nil }
func (checkQueuedJob) JobOptions() queue.Options {
	return queue.Options{Queue: "reports"}
}

type checkPointerJob struct{}

func (*checkPointerJob) Handle(context.Context) error { return nil }

type checkNoHandler struct{}

type checkLocker struct{}

func (checkLocker) Acquire(context.Context, string, time.Duration) (Lock, bool, error) {
	return nil, false, nil
}

func checkConfig() Config {
	return Config{
		Timezone:    "Asia/Shanghai",
		Environment: "production",
		Timeout:     time.Minute,
		WorkDir:     ".",
		LockPrefix:  "schedule",
		Logger:      discardLogger(),
	}
}

func TestCheck(t *testing.T) {
	t.Run("valid schedule and task snapshots", func(t *testing.T) {
		cfg := checkConfig()
		cfg.Queue = new(queue.Queue)
		s := mustSchedule(t, cfg)
		s.Call("prune", noopCall).DailyAt("03:00").Environments("production", "staging")
		s.Exec("echo", "hi", "there").EveryFiveMinutes().Timeout(5 * time.Second).Sync()
		s.Job(checkQueuedJob{}).Name("report-job").Timezone("PRC")
		s.Job(checkJob{}).OnQueue("custom")

		if err := s.Check(); err != nil {
			t.Fatalf("Check: %v", err)
		}
		infos := s.Tasks()
		if len(infos) != 4 {
			t.Fatalf("len(Tasks) = %d, want 4", len(infos))
		}
		if infos[0].Name != "prune" || infos[0].Kind != "call" || infos[0].Expression != "0 0 3 * * *" ||
			infos[0].Timezone != "Asia/Shanghai" || infos[0].Timeout != time.Minute ||
			infos[0].Mode != "async" || infos[0].Queue != "" {
			t.Fatalf("call info = %+v", infos[0])
		}
		if len(infos[0].Environments) != 2 || infos[0].Environments[0] != "production" {
			t.Fatalf("call environments = %v", infos[0].Environments)
		}
		if infos[1].Name != "echo" || infos[1].Kind != "exec" || infos[1].Expression != "0 */5 * * * *" ||
			infos[1].Timeout != 5*time.Second || infos[1].Mode != "sync" ||
			infos[1].Command != "echo" || len(infos[1].Args) != 2 || infos[1].Args[0] != "hi" {
			t.Fatalf("exec info = %+v", infos[1])
		}
		if infos[2].Name != "report-job" || infos[2].Kind != "job" || infos[2].Timezone != "Asia/Shanghai" ||
			infos[2].Queue != "reports" {
			t.Fatalf("job info = %+v", infos[2])
		}
		if infos[3].Name != "checkJob" || infos[3].Queue != "custom" {
			t.Fatalf("job override info = %+v", infos[3])
		}

		infos[0].Environments[0] = "mutated"
		infos[1].Args[0] = "mutated"
		again := s.Tasks()
		if again[0].Environments[0] != "production" {
			t.Fatalf("Environments leaked mutation: %v", again[0].Environments)
		}
		if again[1].Args[0] != "hi" {
			t.Fatalf("Args leaked mutation: %v", again[1].Args)
		}
	})

	t.Run("call validation", func(t *testing.T) {
		s := mustSchedule(t, checkConfig())
		s.Call("", noopCall)
		s.Call("bad name", noopCall)
		s.Call("valid", nil)
		err := s.Check()
		assertErrorContains(t, err, "task name must not be empty", "invalid task name", "call function must not be nil")
	})

	t.Run("exec validation", func(t *testing.T) {
		s := mustSchedule(t, checkConfig())
		s.Exec("")
		assertErrorContains(t, s.Check(), "task name must not be empty", "exec program must not be empty")

		s = mustSchedule(t, checkConfig())
		s.Exec("/bin/echo")
		assertErrorContains(t, s.Check(), "invalid task name")

		s = mustSchedule(t, checkConfig())
		s.Exec("/bin/echo").Name("bin-echo")
		if err := s.Check(); err != nil {
			t.Fatalf("Check(exec with explicit name) = %v", err)
		}

		s = mustSchedule(t, checkConfig())
		s.Exec("echo").Name("bad name")
		assertErrorContains(t, s.Check(), "invalid task name")

		s = mustSchedule(t, checkConfig())
		s.Exec("echo").OnQueue("q")
		assertErrorContains(t, s.Check(), "OnQueue only applies to Job")
	})

	t.Run("cron time and frequency validation", func(t *testing.T) {
		cases := []struct {
			name      string
			configure func(*Task)
			want      string
		}{
			{"wrong field count", func(t *Task) { t.Cron("bad") }, "5 or 6 fields"},
			{"out of range second", func(t *Task) { t.Cron("60 * * * * *") }, "second"},
			{"invalid every seconds high", func(t *Task) { t.EverySeconds(60) }, "second step"},
			{"invalid every seconds low", func(t *Task) { t.EverySeconds(0) }, "second step"},
			{"out of range minute", func(t *Task) { t.Cron("61 * * * *") }, "minute"},
			{"invalid hourly at high", func(t *Task) { t.HourlyAt(60) }, "minute"},
			{"invalid hourly at low", func(t *Task) { t.HourlyAt(-1) }, "minute"},
			{"monthly day zero", func(t *Task) { t.MonthlyOn(0, "00:00") }, "day of the month"},
			{"monthly day 32", func(t *Task) { t.MonthlyOn(32, "00:00") }, "day of the month"},
			{"invalid daily at", func(t *Task) { t.DailyAt("24:00") }, "time"},
			{"short time", func(t *Task) { t.At("9:00") }, "HH:MM"},
			{"invalid between end", func(t *Task) { t.Between("08:00", "25:00") }, "time"},
			{"invalid unless between", func(t *Task) { t.UnlessBetween("08:00", "08:60") }, "time"},
			{"invalid days high", func(t *Task) { t.Days(time.Weekday(7)) }, "day of week"},
			{"invalid days low", func(t *Task) { t.Days(time.Weekday(-1)) }, "day of week"},
			{"invalid weekly at", func(t *Task) { t.WeeklyOn(time.Monday, "08:60") }, "time"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				s := mustSchedule(t, checkConfig())
				task := s.Call("task", noopCall)
				tc.configure(task)
				assertErrorContains(t, s.Check(), tc.want)
			})
		}

		s := mustSchedule(t, checkConfig())
		s.Call("valid", noopCall).
			Days(time.Sunday).
			MonthlyOn(31, "23:59").
			Between("00:00", "23:59")
		if err := s.Check(); err != nil {
			t.Fatalf("Check(valid boundaries) = %v", err)
		}
	})

	t.Run("timezone validation", func(t *testing.T) {
		s := mustSchedule(t, checkConfig())
		s.Call("task", noopCall).Timezone("Not/AZone")
		assertErrorContains(t, s.Check(), "invalid timezone")

		s = mustSchedule(t, checkConfig())
		s.Call("task", noopCall).Timezone("PRC")
		if err := s.Check(); err != nil {
			t.Fatalf("Check(PRC timezone) = %v", err)
		}
		if got := s.Tasks()[0].Timezone; got != "Asia/Shanghai" {
			t.Fatalf("TaskInfo.Timezone = %q, want Asia/Shanghai", got)
		}
	})

	t.Run("timeout validation and effective timeout", func(t *testing.T) {
		s := mustSchedule(t, checkConfig())
		s.Call("negative", noopCall).Timeout(-time.Second)
		assertErrorContains(t, s.Check(), "timeout must not be negative")

		cfg := checkConfig()
		s = mustSchedule(t, cfg)
		s.Call("default", noopCall)
		s.Call("zero", noopCall).Timeout(0)
		s.Call("override", noopCall).Timeout(5 * time.Second)
		if err := s.Check(); err != nil {
			t.Fatalf("Check: %v", err)
		}
		infos := s.Tasks()
		if infos[0].Timeout != time.Minute || infos[1].Timeout != time.Minute || infos[2].Timeout != 5*time.Second {
			t.Fatalf("effective timeouts = %s, %s, %s", infos[0].Timeout, infos[1].Timeout, infos[2].Timeout)
		}
	})

	t.Run("job validation", func(t *testing.T) {
		s := mustSchedule(t, checkConfig())
		s.Job(checkJob{})
		assertErrorContains(t, s.Check(), "job task requires Config.Queue")

		cfg := checkConfig()
		cfg.Queue = new(queue.Queue)
		s = mustSchedule(t, cfg)
		s.Job(nil)
		assertErrorContains(t, s.Check(), "job must not be nil")

		s = mustSchedule(t, cfg)
		s.Job(42)
		assertErrorContains(t, s.Check(), "struct or pointer to struct")

		s = mustSchedule(t, cfg)
		s.Job(checkNoHandler{})
		assertErrorContains(t, s.Check(), "queue.Handler")

		s = mustSchedule(t, cfg)
		s.Job(&checkPointerJob{})
		s.Job(checkNamedJob{})
		if err := s.Check(); err != nil {
			t.Fatalf("Check(valid jobs) = %v", err)
		}
		infos := s.Tasks()
		if infos[0].Name != "checkPointerJob" || infos[1].Name != "scheduled_named" {
			t.Fatalf("job names = %q, %q", infos[0].Name, infos[1].Name)
		}

		s = mustSchedule(t, cfg)
		s.Call("task", noopCall).OnQueue("q")
		assertErrorContains(t, s.Check(), "OnQueue only applies to Job")
	})

	t.Run("without overlapping validation", func(t *testing.T) {
		s := mustSchedule(t, checkConfig())
		s.Call("locked", noopCall).WithoutOverlapping()
		assertErrorContains(t, s.Check(), "Config.Locker")

		s = mustSchedule(t, checkConfig())
		s.Call("locked", noopCall).WithoutOverlappingFor(time.Minute)
		assertErrorContains(t, s.Check(), "Config.Locker")

		cfg := checkConfig()
		cfg.Locker = checkLocker{}
		s = mustSchedule(t, cfg)
		s.Call("locked", noopCall).WithoutOverlapping()
		if err := s.Check(); err != nil {
			t.Fatalf("Check(valid overlap) = %v", err)
		}

		s = mustSchedule(t, cfg)
		s.Call("zero", noopCall).WithoutOverlappingFor(0)
		assertErrorContains(t, s.Check(), "positive")

		s = mustSchedule(t, cfg)
		s.Call("negative", noopCall).WithoutOverlappingFor(-time.Second)
		assertErrorContains(t, s.Check(), "positive")
	})

	t.Run("duplicate final names", func(t *testing.T) {
		cfg := checkConfig()
		cfg.Queue = new(queue.Queue)

		s := mustSchedule(t, cfg)
		s.Call("dup", noopCall)
		s.Call("dup", noopCall)
		assertErrorContains(t, s.Check(), "duplicate task name")

		s = mustSchedule(t, cfg)
		s.Call("dup", noopCall)
		s.Exec("echo").Name("dup")
		assertErrorContains(t, s.Check(), "duplicate task name")

		s = mustSchedule(t, cfg)
		s.Job(checkJob{})
		s.Call("checkJob", noopCall)
		assertErrorContains(t, s.Check(), "duplicate task name")

		s = mustSchedule(t, cfg)
		s.Exec("echo", "a")
		s.Exec("echo", "b")
		assertErrorContains(t, s.Check(), "duplicate task name")

		s = mustSchedule(t, cfg)
		s.Call("one", noopCall)
		s.Exec("echo").Name("two")
		s.Job(checkJob{})
		if err := s.Check(); err != nil {
			t.Fatalf("Check(unique names) = %v", err)
		}
	})

	t.Run("check aggregates every task error", func(t *testing.T) {
		s := mustSchedule(t, checkConfig())
		s.Call("", nil)
		s.Call("bad cron", noopCall).Cron("bad")
		s.Exec("")
		err := s.Check()
		assertErrorContains(t, err,
			"task name must not be empty",
			"call function must not be nil",
			"5 or 6 fields",
			"exec program must not be empty",
		)
		if count := strings.Count(err.Error(), "schedule: task"); count < 3 {
			t.Fatalf("expected errors from at least 3 tasks, got %d in %q", count, err)
		}
	})

	t.Run("empty schedule passes", func(t *testing.T) {
		s := mustSchedule(t, checkConfig())
		if err := s.Check(); err != nil {
			t.Fatalf("Check(empty) = %v", err)
		}
		if len(s.Tasks()) != 0 {
			t.Fatalf("len(Tasks) = %d, want 0", len(s.Tasks()))
		}
	})
}
