package schedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/queue"
)

var runFixedNow = time.Date(2026, 6, 15, 10, 30, 0, 0, time.UTC)

func runConfig(logger *slog.Logger) Config {
	if logger == nil {
		logger = discardLogger()
	}
	return Config{
		Timezone:    "UTC",
		Environment: "production",
		WorkDir:     ".",
		LockPrefix:  "schedule",
		Logger:      logger,
		Now:         func() time.Time { return runFixedNow },
	}
}

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) Logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(b, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func (b *logBuffer) records(t *testing.T) []map[string]any {
	t.Helper()
	b.mu.Lock()
	text := b.buf.String()
	b.mu.Unlock()

	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("invalid log line %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

func findLog(t *testing.T, records []map[string]any, msg, taskName string) map[string]any {
	t.Helper()
	for _, record := range records {
		if record["msg"] == msg && record["task"] == taskName {
			return record
		}
	}
	t.Fatalf("log %q for task %q not found in %v", msg, taskName, records)
	return nil
}

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func waitRunErr(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for RunAt to return")
		return nil
	}
}

func assertNotClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
		t.Fatalf("%s happened too early", what)
	case <-time.After(20 * time.Millisecond):
	}
}

func requireShell(t *testing.T) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not available")
	}
	return sh
}

func TestRun(t *testing.T) {
	t.Run("due tasks run and failures are joined", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		errA := errors.New("task-a-failed")
		errB := errors.New("task-b-failed")
		okRuns := 0
		notDueRuns := 0
		s.Call("fail-a", func(context.Context) error { return errA })
		s.Call("fail-b", func(context.Context) error { return errB })
		s.Call("ok", func(context.Context) error { okRuns++; return nil })
		s.Call("not-due", func(context.Context) error { notDueRuns++; return nil }).DailyAt("11:00")

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, errA) || !errors.Is(err, errB) {
			t.Fatalf("RunAt error = %v, want both task errors", err)
		}
		if !strings.Contains(err.Error(), "task-a-failed") || !strings.Contains(err.Error(), "task-b-failed") {
			t.Fatalf("RunAt error does not include both failures: %v", err)
		}
		if okRuns != 1 || notDueRuns != 0 {
			t.Fatalf("okRuns = %d, notDueRuns = %d, want 1 and 0", okRuns, notDueRuns)
		}
	})

	t.Run("empty and no due tasks return nil", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("empty RunAt = %v", err)
		}

		ran := false
		s.Call("nightly", func(context.Context) error { ran = true; return nil }).DailyAt("03:00")
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("no due tasks RunAt = %v", err)
		}
		if ran {
			t.Fatal("non-due task ran")
		}
	})

	t.Run("check failure prevents any execution", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		ran := false
		s.Call("ok", func(context.Context) error { ran = true; return nil })
		s.Call("bad name", noopCall)
		err := s.RunAt(context.Background(), runFixedNow)
		assertErrorContains(t, err, "invalid task name")
		if ran {
			t.Fatal("task ran even though Check failed")
		}
	})

	t.Run("Run uses Config.Now and RunAt uses given time", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		count := 0
		s.Call("morning", func(context.Context) error { count++; return nil }).DailyAt("10:30")

		if err := s.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if count != 1 {
			t.Fatalf("count = %d, want 1", count)
		}
		other := time.Date(2026, 6, 15, 11, 30, 0, 0, time.UTC)
		if err := s.RunAt(context.Background(), other); err != nil {
			t.Fatalf("RunAt(other): %v", err)
		}
		if count != 1 {
			t.Fatalf("count after non-matching RunAt = %d, want 1", count)
		}
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt(matching): %v", err)
		}
		if count != 2 {
			t.Fatalf("count after matching RunAt = %d, want 2", count)
		}
	})

	t.Run("second precision matching", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		everySecond, everyMinute, cronSecond := 0, 0, 0
		s.Call("every-second", func(context.Context) error { everySecond++; return nil }).EverySecond()
		s.Call("every-minute", func(context.Context) error { everyMinute++; return nil }).EveryMinute()
		s.Call("cron-second", func(context.Context) error { cronSecond++; return nil }).Cron("30 * * * * *")

		at17 := time.Date(2026, 6, 15, 10, 30, 17, 0, time.UTC)
		if err := s.RunAt(context.Background(), at17); err != nil {
			t.Fatalf("RunAt second 17: %v", err)
		}
		if everySecond != 1 || everyMinute != 0 || cronSecond != 0 {
			t.Fatalf("at second 17: everySecond=%d everyMinute=%d cronSecond=%d, want 1/0/0", everySecond, everyMinute, cronSecond)
		}

		at30 := time.Date(2026, 6, 15, 10, 30, 30, 0, time.UTC)
		if err := s.RunAt(context.Background(), at30); err != nil {
			t.Fatalf("RunAt second 30: %v", err)
		}
		if everySecond != 2 || everyMinute != 0 || cronSecond != 1 {
			t.Fatalf("at second 30: everySecond=%d everyMinute=%d cronSecond=%d, want 2/0/1", everySecond, everyMinute, cronSecond)
		}

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt second 0: %v", err)
		}
		if everySecond != 3 || everyMinute != 1 || cronSecond != 1 {
			t.Fatalf("at second 0: everySecond=%d everyMinute=%d cronSecond=%d, want 3/1/1", everySecond, everyMinute, cronSecond)
		}
	})

	t.Run("five-field cron runs only at second zero", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		runs := 0
		s.Call("five", func(context.Context) error { runs++; return nil }).Cron("15 10 * * *")

		if err := s.RunAt(context.Background(), time.Date(2026, 6, 15, 10, 15, 0, 0, time.UTC)); err != nil {
			t.Fatalf("RunAt second 0: %v", err)
		}
		if runs != 1 {
			t.Fatalf("runs at second 0 = %d, want 1", runs)
		}
		if err := s.RunAt(context.Background(), time.Date(2026, 6, 15, 10, 15, 1, 0, time.UTC)); err != nil {
			t.Fatalf("RunAt second 1: %v", err)
		}
		if runs != 1 {
			t.Fatalf("runs at second 1 = %d, want 1", runs)
		}
	})

	t.Run("same instant repeats and missed ticks are not replayed", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		count := 0
		s.Call("every", func(context.Context) error { count++; return nil }).EveryMinute()
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt first: %v", err)
		}
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt second: %v", err)
		}
		if count != 2 {
			t.Fatalf("count = %d, want 2 for repeated same-minute runs", count)
		}

		missed := mustSchedule(t, runConfig(nil))
		fiveRuns := 0
		missed.Call("five", func(context.Context) error { fiveRuns++; return nil }).EveryFiveMinutes()
		if err := missed.RunAt(context.Background(), time.Date(2026, 6, 15, 10, 31, 0, 0, time.UTC)); err != nil {
			t.Fatalf("RunAt 10:31: %v", err)
		}
		if fiveRuns != 0 {
			t.Fatalf("fiveRuns = %d after missed 10:30, want 0", fiveRuns)
		}
		if err := missed.RunAt(context.Background(), time.Date(2026, 6, 15, 10, 35, 0, 0, time.UTC)); err != nil {
			t.Fatalf("RunAt 10:35: %v", err)
		}
		if fiveRuns != 1 {
			t.Fatalf("fiveRuns = %d at 10:35, want 1", fiveRuns)
		}
	})

	t.Run("waits for async tasks and hooks", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		started := make(chan struct{})
		release := make(chan struct{})
		hookStarted := make(chan struct{})
		hookRelease := make(chan struct{})
		s.Call("slow", func(context.Context) error {
			close(started)
			<-release
			return nil
		}).After(func(context.Context, Result) error {
			close(hookStarted)
			<-hookRelease
			return nil
		})

		done := make(chan error, 1)
		go func() { done <- s.RunAt(context.Background(), runFixedNow) }()
		waitSignal(t, started, "task start")
		select {
		case err := <-done:
			t.Fatalf("RunAt returned while task was running: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		close(release)
		waitSignal(t, hookStarted, "hook start")
		select {
		case err := <-done:
			t.Fatalf("RunAt returned while hook was running: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		close(hookRelease)
		if err := waitRunErr(t, done); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
	})

	t.Run("logs lifecycle fields", func(t *testing.T) {
		logs := &logBuffer{}
		s := mustSchedule(t, runConfig(logs.Logger()))
		s.Call("log-ok", func(ctx context.Context) error {
			logging.From(ctx).Info("body-log")
			return nil
		})
		s.Call("log-fail", func(context.Context) error { return errors.New("log-boom") })
		s.Call("log-skip", noopCall).Environments("staging")

		err := s.RunAt(context.Background(), runFixedNow)
		if err == nil || !strings.Contains(err.Error(), "log-boom") {
			t.Fatalf("RunAt error = %v, want log-boom", err)
		}
		records := logs.records(t)
		for _, record := range records {
			if record["component"] != "schedule" {
				t.Fatalf("record missing component=schedule: %v", record)
			}
		}
		started := findLog(t, records, logTaskStarted, "log-ok")
		if started["level"] != "INFO" {
			t.Fatalf("started level = %v, want INFO", started["level"])
		}
		succeeded := findLog(t, records, logTaskSucceeded, "log-ok")
		if succeeded["level"] != "INFO" {
			t.Fatalf("succeeded level = %v, want INFO", succeeded["level"])
		}
		if _, ok := succeeded["duration"]; !ok {
			t.Fatalf("succeeded record missing duration: %v", succeeded)
		}
		bodyRecord := findLog(t, records, "body-log", "log-ok")
		if bodyRecord["component"] != "schedule" || bodyRecord["task"] != "log-ok" {
			t.Fatalf("body log missing task logger fields: %v", bodyRecord)
		}
		failed := findLog(t, records, logTaskFailed, "log-fail")
		if failed["level"] != "ERROR" || !strings.Contains(fmt.Sprint(failed["err"]), "log-boom") {
			t.Fatalf("failed record = %v", failed)
		}
		skipped := findLog(t, records, logTaskSkipped, "log-skip")
		if skipped["level"] != "DEBUG" || skipped["reason"] != "environment" {
			t.Fatalf("skipped record = %v", skipped)
		}
	})
}

func TestRunMode(t *testing.T) {
	t.Run("async tasks overlap", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		started := make(chan string, 2)
		release := make(chan struct{})
		s.Call("a", func(context.Context) error {
			started <- "a"
			<-release
			return nil
		})
		s.Call("b", func(context.Context) error {
			started <- "b"
			<-release
			return nil
		})

		done := make(chan error, 1)
		go func() { done <- s.RunAt(context.Background(), runFixedNow) }()
		seen := map[string]bool{}
		for len(seen) < 2 {
			select {
			case name := <-started:
				seen[name] = true
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for both async tasks, seen %v", seen)
			}
		}
		close(release)
		if err := waitRunErr(t, done); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
	})

	t.Run("sync task is a barrier and earlier async continues", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		asyncStarted := make(chan struct{})
		asyncRelease := make(chan struct{})
		asyncDone := make(chan struct{})
		syncStarted := make(chan struct{})
		syncRelease := make(chan struct{})
		syncDone := make(chan struct{})
		afterStarted := make(chan struct{})

		s.Call("async-before", func(context.Context) error {
			close(asyncStarted)
			<-asyncRelease
			close(asyncDone)
			return nil
		})
		s.Call("sync-middle", func(context.Context) error {
			close(syncStarted)
			<-syncRelease
			close(syncDone)
			return nil
		}).Sync()
		s.Call("async-after", func(context.Context) error {
			close(afterStarted)
			return nil
		})

		modes := []string{}
		for _, info := range s.Tasks() {
			modes = append(modes, info.Mode)
		}
		if !slices.Equal(modes, []string{"async", "sync", "async"}) {
			t.Fatalf("modes = %v", modes)
		}

		done := make(chan error, 1)
		go func() { done <- s.RunAt(context.Background(), runFixedNow) }()
		waitSignal(t, asyncStarted, "async task start")
		waitSignal(t, syncStarted, "sync task start")
		assertNotClosed(t, afterStarted, "task after sync")
		close(asyncRelease)
		waitSignal(t, asyncDone, "earlier async completion")
		assertNotClosed(t, afterStarted, "task after sync while sync still blocked")
		close(syncRelease)
		waitSignal(t, syncDone, "sync task completion")
		waitSignal(t, afterStarted, "task after sync start")
		if err := waitRunErr(t, done); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
	})

	t.Run("sync failure and panic do not block later tasks", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		syncErr := errors.New("sync-boom")
		var order []string
		s.Call("sync-fail", func(context.Context) error {
			order = append(order, "sync-fail")
			return syncErr
		}).Sync()
		s.Call("sync-ok", func(context.Context) error {
			order = append(order, "sync-ok")
			return nil
		}).Sync()
		s.Call("sync-panic", func(context.Context) error {
			order = append(order, "sync-panic")
			panic("sync-panic-boom")
		}).Sync()
		s.Call("after-panic", func(context.Context) error {
			order = append(order, "after-panic")
			return nil
		}).Sync()

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, syncErr) || !strings.Contains(err.Error(), "sync-panic-boom") {
			t.Fatalf("RunAt error = %v, want sync error and panic", err)
		}
		want := []string{"sync-fail", "sync-ok", "sync-panic", "after-panic"}
		if !slices.Equal(order, want) {
			t.Fatalf("order = %v, want %v", order, want)
		}
	})
}

type runCaptureJob struct{}

func (runCaptureJob) Handle(context.Context) error { return nil }

type runJobOptionsJob struct{}

func (runJobOptionsJob) Handle(context.Context) error { return nil }
func (runJobOptionsJob) JobOptions() queue.Options {
	return queue.Options{Queue: "from-job"}
}

type runMarshalPanicJob struct{}

func (runMarshalPanicJob) Handle(context.Context) error { return nil }
func (runMarshalPanicJob) MarshalJSON() ([]byte, error) { panic("job-marshal-boom") }

type runPushRecord struct {
	queue   string
	id      string
	payload []byte
	delay   time.Duration
}

type runFakeDriver struct {
	mu         sync.Mutex
	pushes     []runPushRecord
	err        error
	panicValue any
}

func (d *runFakeDriver) Push(_ context.Context, queueName, id string, payload []byte, delay time.Duration) error {
	if d.panicValue != nil {
		panic(d.panicValue)
	}
	if d.err != nil {
		return d.err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pushes = append(d.pushes, runPushRecord{
		queue:   queueName,
		id:      id,
		payload: append([]byte(nil), payload...),
		delay:   delay,
	})
	return nil
}

func (d *runFakeDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, nil
}

func (d *runFakeDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

func (d *runFakeDriver) records() []runPushRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]runPushRecord(nil), d.pushes...)
}

var runQueueDriverSeq atomic.Uint64

func openRunQueue(t *testing.T, driver queue.Driver, jobs ...any) *queue.Queue {
	t.Helper()
	name := fmt.Sprintf("schedtest_driver_%d", runQueueDriverSeq.Add(1))
	if err := queue.RegisterDriver(name, func(queue.DriverContext) (queue.Driver, error) {
		return driver, nil
	}); err != nil {
		t.Fatalf("RegisterDriver(%q): %v", name, err)
	}
	q, err := queue.Open(queue.Config{
		Driver:          name,
		Queue:           "default",
		RedisConnection: "default",
		DBConnection:    "default",
		DBTable:         "queue_jobs",
		MaxAttempts:     3,
		Timeout:         time.Minute,
		Backoff:         time.Second,
		DLQ:             "failed",
		PollInterval:    time.Second,
	}, queue.Dependencies{Logger: discardLogger()}, jobs...)
	if err != nil {
		t.Fatalf("queue.Open: %v", err)
	}
	return q
}

func TestJobTask(t *testing.T) {
	t.Run("dispatches to default and OnQueue queues", func(t *testing.T) {
		driver := &runFakeDriver{}
		q := openRunQueue(t, driver, runCaptureJob{}, runJobOptionsJob{})
		cfg := runConfig(nil)
		cfg.Queue = q
		s := mustSchedule(t, cfg)
		s.Job(runCaptureJob{}).EveryMinute().Sync()
		s.Job(runCaptureJob{}).Name("report").EveryMinute().OnQueue("reports").Sync()
		s.Job(runJobOptionsJob{}).Name("from-options").EveryMinute().Sync()
		s.Job(runCaptureJob{}).Name("empty-override").EveryMinute().OnQueue("").Sync()

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		pushes := driver.records()
		if len(pushes) != 4 {
			t.Fatalf("len(pushes) = %d, want 4", len(pushes))
		}
		wantQueues := []string{"default", "reports", "from-job", "default"}
		for i, want := range wantQueues {
			if pushes[i].queue != want {
				t.Fatalf("push %d queue = %q, want %q", i, pushes[i].queue, want)
			}
			if len(pushes[i].id) != 32 {
				t.Fatalf("push %d id = %q, want 32 hex chars", i, pushes[i].id)
			}
		}
		var envelope queue.Envelope
		if err := json.Unmarshal(pushes[0].payload, &envelope); err != nil {
			t.Fatalf("decode envelope: %v", err)
		}
		if envelope.Job != "runCaptureJob" || envelope.ID != pushes[0].id {
			t.Fatalf("envelope = %+v", envelope)
		}
	})

	t.Run("dispatch failure fails task and runs OnFailure", func(t *testing.T) {
		dispatchErr := errors.New("push-failed")
		driver := &runFakeDriver{err: dispatchErr}
		q := openRunQueue(t, driver, runCaptureJob{})
		cfg := runConfig(nil)
		cfg.Queue = q
		s := mustSchedule(t, cfg)
		var hookResult Result
		s.Job(runCaptureJob{}).EveryMinute().OnFailure(func(_ context.Context, result Result) error {
			hookResult = result
			return nil
		})

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, dispatchErr) {
			t.Fatalf("RunAt error = %v, want dispatch error", err)
		}
		if !errors.Is(hookResult.Err, dispatchErr) {
			t.Fatalf("OnFailure Result.Err = %v, want dispatch error", hookResult.Err)
		}
		if len(driver.records()) != 0 {
			t.Fatalf("pushes = %v, want none", driver.records())
		}
	})

	t.Run("dispatch panic is recovered", func(t *testing.T) {
		driver := &runFakeDriver{panicValue: "driver-panic"}
		q := openRunQueue(t, driver, runCaptureJob{})
		cfg := runConfig(nil)
		cfg.Queue = q
		s := mustSchedule(t, cfg)
		otherRan := false
		s.Job(runCaptureJob{}).EveryMinute()
		s.Call("other", func(context.Context) error { otherRan = true; return nil })

		err := s.RunAt(context.Background(), runFixedNow)
		if err == nil || !strings.Contains(err.Error(), "driver-panic") {
			t.Fatalf("RunAt error = %v, want panic value", err)
		}
		if !otherRan {
			t.Fatal("other task did not run after job panic")
		}
	})

	t.Run("job marshal panic is recovered", func(t *testing.T) {
		driver := &runFakeDriver{}
		q := openRunQueue(t, driver, runMarshalPanicJob{})
		cfg := runConfig(nil)
		cfg.Queue = q
		s := mustSchedule(t, cfg)
		s.Job(runMarshalPanicJob{}).EveryMinute()

		err := s.RunAt(context.Background(), runFixedNow)
		if err == nil || !strings.Contains(err.Error(), "job-marshal-boom") {
			t.Fatalf("RunAt error = %v, want marshal panic value", err)
		}
	})

	t.Run("missing queue fails check and unregistered job fails dispatch", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		otherRan := false
		s.Call("other", func(context.Context) error { otherRan = true; return nil })
		s.Job(runCaptureJob{})
		err := s.RunAt(context.Background(), runFixedNow)
		assertErrorContains(t, err, "Config.Queue")
		if otherRan {
			t.Fatal("task ran even though Check failed")
		}

		driver := &runFakeDriver{}
		q := openRunQueue(t, driver)
		cfg := runConfig(nil)
		cfg.Queue = q
		s = mustSchedule(t, cfg)
		s.Job(runCaptureJob{})
		if err := s.Check(); err != nil {
			t.Fatalf("Check before dispatch = %v", err)
		}
		err = s.RunAt(context.Background(), runFixedNow)
		assertErrorContains(t, err, "not registered")
	})
}

func TestExec(t *testing.T) {
	sh := requireShell(t)

	t.Run("runs program with literal args and writes success output", func(t *testing.T) {
		var out bytes.Buffer
		cfg := runConfig(nil)
		cfg.Output = &out
		s := mustSchedule(t, cfg)
		s.Exec(sh, "-c", `printf "%s" "$1"`, "sh", "a b;c").Name("args").EveryMinute()

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if out.String() != "a b;c" {
			t.Fatalf("output = %q, want literal argument", out.String())
		}
	})

	t.Run("work dir is applied and missing dir fails at run", func(t *testing.T) {
		dir := t.TempDir()
		var out bytes.Buffer
		cfg := runConfig(nil)
		cfg.WorkDir = dir
		cfg.Output = &out
		s := mustSchedule(t, cfg)
		s.Exec(sh, "-c", "pwd").Name("pwd").EveryMinute()
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		got, err := filepath.EvalSymlinks(strings.TrimSpace(out.String()))
		if err != nil {
			t.Fatalf("EvalSymlinks(output): %v", err)
		}
		want, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatalf("EvalSymlinks(dir): %v", err)
		}
		if got != want {
			t.Fatalf("pwd = %q, want %q", got, want)
		}

		out.Reset()
		cfg = runConfig(nil)
		cfg.WorkDir = ""
		cfg.Output = &out
		s = mustSchedule(t, cfg)
		s.Exec(sh, "-c", "pwd").Name("pwd-default").EveryMinute()
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt(default workdir) = %v", err)
		}
		got, err = filepath.EvalSymlinks(strings.TrimSpace(out.String()))
		if err != nil {
			t.Fatalf("EvalSymlinks(output): %v", err)
		}
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatalf("Getwd: %v", err)
		}
		want, err = filepath.EvalSymlinks(cwd)
		if err != nil {
			t.Fatalf("EvalSymlinks(cwd): %v", err)
		}
		if got != want {
			t.Fatalf("default pwd = %q, want %q", got, want)
		}

		missing := filepath.Join(dir, "does-not-exist")
		cfg = runConfig(nil)
		cfg.WorkDir = missing
		s = mustSchedule(t, cfg)
		s.Exec(sh, "-c", "pwd").Name("pwd-missing").EveryMinute()
		if err := s.Check(); err != nil {
			t.Fatalf("Check must not inspect WorkDir: %v", err)
		}
		if err := s.RunAt(context.Background(), runFixedNow); err == nil {
			t.Fatal("missing WorkDir RunAt succeeded, want task failure")
		}
	})

	t.Run("failure writes output to configured writer", func(t *testing.T) {
		var out bytes.Buffer
		cfg := runConfig(nil)
		cfg.Output = &out
		s := mustSchedule(t, cfg)
		s.Exec(sh, "-c", "printf boom; exit 3").Name("short-fail").EveryMinute()
		err := s.RunAt(context.Background(), runFixedNow)
		assertErrorContains(t, err, "exit status 3")
		if out.String() != "boom" {
			t.Fatalf("failure output = %q, want boom", out.String())
		}
		if strings.Contains(err.Error(), "boom") {
			t.Fatalf("configured output duplicated in error: %v", err)
		}
	})

	t.Run("cancellation terminates process", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := mustSchedule(t, runConfig(nil))
		s.Exec(sh, "-c", "sleep 5").Name("cancelled").EveryMinute()

		done := make(chan error, 1)
		go func() { done <- s.RunAt(ctx, runFixedNow) }()
		time.Sleep(30 * time.Millisecond)
		cancel()
		start := time.Now()
		err := waitRunErr(t, done)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunAt error = %v, want context.Canceled", err)
		}
		if time.Since(start) > 2*time.Second {
			t.Fatal("process was not terminated promptly")
		}
	})

	t.Run("nonexistent program fails and nil output is discarded", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		s.Exec("schedule-no-such-program").EveryMinute()
		if err := s.Check(); err != nil {
			t.Fatalf("Check = %v", err)
		}
		if err := s.RunAt(context.Background(), runFixedNow); err == nil {
			t.Fatal("RunAt succeeded for nonexistent program")
		}

		s = mustSchedule(t, runConfig(nil))
		s.Exec(sh, "-c", "printf discarded").Name("discard").EveryMinute()
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt with nil output = %v", err)
		}
	})
}

func TestExecProcessTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process group termination is not available on windows")
	}
	sh := requireShell(t)

	t.Run("timeout kills grandchildren holding pipes", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		s.Exec(sh, "-c", "sleep 2; echo done").Name("tree-timeout").Timeout(200 * time.Millisecond)
		start := time.Now()
		err := s.RunAt(context.Background(), runFixedNow)
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("RunAt error = %v, want DeadlineExceeded", err)
		}
		if elapsed >= time.Second {
			t.Fatalf("RunAt took %s, want < 1s", elapsed)
		}
		if strings.Contains(err.Error(), "done") {
			t.Fatalf("grandchild output unexpectedly present: %v", err)
		}
	})

	t.Run("cancellation kills grandchildren holding pipes", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := mustSchedule(t, runConfig(nil))
		s.Exec(sh, "-c", "sleep 2; echo done").Name("tree-cancel").EveryMinute()

		done := make(chan error, 1)
		go func() { done <- s.RunAt(ctx, runFixedNow) }()
		time.Sleep(50 * time.Millisecond)
		start := time.Now()
		cancel()
		err := waitRunErr(t, done)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("RunAt error = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed >= time.Second {
			t.Fatalf("RunAt took %s after cancel, want < 1s", elapsed)
		}
	})
}

type streamProbe struct {
	mu    sync.Mutex
	buf   strings.Builder
	once  sync.Once
	first chan struct{}
}

func (w *streamProbe) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	w.mu.Unlock()
	w.once.Do(func() { close(w.first) })
	return n, err
}

func (w *streamProbe) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestExecOutputBounded(t *testing.T) {
	sh := requireShell(t)

	t.Run("nil output keeps only trailing 4 KiB for errors", func(t *testing.T) {
		script := `printf START; i=0; while [ $i -lt 5000 ]; do printf x; i=$((i+1)); done; printf END; exit 1`
		s := mustSchedule(t, runConfig(nil))
		s.Exec(sh, "-c", script).Name("bounded-tail").EveryMinute()
		err := s.RunAt(context.Background(), runFixedNow)
		assertErrorContains(t, err, "...[truncated]\n", "END")
		if strings.Contains(err.Error(), "START") {
			t.Fatalf("truncated error kept beginning of output: %q", err)
		}
	})

	t.Run("exact 4 KiB output is not marked truncated", func(t *testing.T) {
		script := `i=0; while [ $i -lt 4096 ]; do printf x; i=$((i+1)); done; exit 1`
		s := mustSchedule(t, runConfig(nil))
		s.Exec(sh, "-c", script).Name("exact-tail").EveryMinute()
		err := s.RunAt(context.Background(), runFixedNow)
		assertErrorContains(t, err, strings.Repeat("x", 4096))
		if strings.Contains(err.Error(), "...[truncated]") {
			t.Fatalf("exact 4 KiB output marked truncated: %v", err)
		}
	})

	t.Run("configured writer receives output while command runs", func(t *testing.T) {
		dir := t.TempDir()
		gate := filepath.Join(dir, "release")
		probe := &streamProbe{first: make(chan struct{})}
		cfg := runConfig(nil)
		cfg.WorkDir = dir
		cfg.Output = probe
		s := mustSchedule(t, cfg)
		s.Exec(sh, "-c", `printf first; while [ ! -f "$1" ]; do sleep 0.01; done; printf second`, "sh", gate).
			Name("streamed").EveryMinute().Timeout(3 * time.Second)

		done := make(chan error, 1)
		go func() { done <- s.RunAt(context.Background(), runFixedNow) }()
		select {
		case <-probe.first:
		case <-time.After(2 * time.Second):
			_ = os.WriteFile(gate, nil, 0o600)
			t.Fatal("output was not streamed before command exit")
		}
		if err := os.WriteFile(gate, nil, 0o600); err != nil {
			t.Fatalf("release gate: %v", err)
		}
		if err := waitRunErr(t, done); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if got := probe.String(); got != "firstsecond" {
			t.Fatalf("streamed output = %q, want firstsecond", got)
		}
	})

	t.Run("configured writer error is reported even when command fails", func(t *testing.T) {
		writeErr := errors.New("sink broken")
		cfg := runConfig(nil)
		cfg.Output = failingWriter{err: writeErr}
		s := mustSchedule(t, cfg)
		s.Exec(sh, "-c", "printf boom; exit 3").Name("writer-error").EveryMinute()
		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, writeErr) {
			t.Fatalf("RunAt error = %v, want write error %v", err, writeErr)
		}
		assertErrorContains(t, err, "exit status 3")
	})

	t.Run("concurrent tasks serialize configured writer", func(t *testing.T) {
		var out bytes.Buffer
		cfg := runConfig(nil)
		cfg.Output = &out
		s := mustSchedule(t, cfg)
		s.Exec(sh, "-c", "printf A; printf B; printf C").Name("concurrent-a").EveryMinute()
		s.Exec(sh, "-c", "printf X; printf Y; printf Z").Name("concurrent-b").EveryMinute()
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if out.Len() != 6 {
			t.Fatalf("output = %q, want 6 bytes", out.String())
		}
	})
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestHooks(t *testing.T) {
	t.Run("success runs hooks in registration order", func(t *testing.T) {
		logs := &logBuffer{}
		s := mustSchedule(t, runConfig(logs.Logger()))
		var order []string
		var afterResult Result
		s.Call("hook-ok", func(ctx context.Context) error {
			order = append(order, "body")
			logging.From(ctx).Info("hook-body-log")
			time.Sleep(time.Millisecond)
			return nil
		}).
			Before(func(context.Context) error { order = append(order, "before-1"); return nil }).
			Before(func(context.Context) error { order = append(order, "before-2"); return nil }).
			After(func(_ context.Context, result Result) error {
				order = append(order, "after")
				afterResult = result
				return nil
			}).
			OnSuccess(func(context.Context, Result) error { order = append(order, "success"); return nil }).
			OnFailure(func(context.Context, Result) error { order = append(order, "failure"); return nil })

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		want := []string{"before-1", "before-2", "body", "after", "success"}
		if !slices.Equal(order, want) {
			t.Fatalf("order = %v, want %v", order, want)
		}
		if !afterResult.Succeeded() || afterResult.Err != nil {
			t.Fatalf("Result = %+v, want success", afterResult)
		}
		if afterResult.Task.Name != "hook-ok" || afterResult.Task.Kind != "call" ||
			afterResult.Task.Expression != "0 * * * * *" || afterResult.Task.Timezone != "UTC" {
			t.Fatalf("Result.Task = %+v", afterResult.Task)
		}
		if afterResult.StartedAt.IsZero() || afterResult.Duration <= 0 {
			t.Fatalf("Result timing = started %s duration %s", afterResult.StartedAt, afterResult.Duration)
		}
		record := findLog(t, logs.records(t), "hook-body-log", "hook-ok")
		if record["component"] != "schedule" || record["task"] != "hook-ok" {
			t.Fatalf("task logger fields = %v", record)
		}
	})

	t.Run("before error prevents body and runs after and failure", func(t *testing.T) {
		sentinel := errors.New("before-boom")
		s := mustSchedule(t, runConfig(nil))
		var order []string
		var afterErr, failureErr error
		bodyRan := false
		successRan := false
		s.Call("before-fail", func(context.Context) error {
			bodyRan = true
			return nil
		}).
			Before(func(context.Context) error { order = append(order, "before-1"); return sentinel }).
			Before(func(context.Context) error { order = append(order, "before-2"); return nil }).
			After(func(_ context.Context, result Result) error {
				order = append(order, "after")
				afterErr = result.Err
				return nil
			}).
			OnSuccess(func(context.Context, Result) error { successRan = true; return nil }).
			OnFailure(func(_ context.Context, result Result) error {
				order = append(order, "failure")
				failureErr = result.Err
				return nil
			})

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, sentinel) {
			t.Fatalf("RunAt error = %v, want before error", err)
		}
		if bodyRan || successRan {
			t.Fatalf("bodyRan = %v, successRan = %v, want false", bodyRan, successRan)
		}
		if !errors.Is(afterErr, sentinel) || !errors.Is(failureErr, sentinel) {
			t.Fatalf("hook Result.Err: after=%v failure=%v, want sentinel", afterErr, failureErr)
		}
		want := []string{"before-1", "before-2", "after", "failure"}
		if !slices.Equal(order, want) {
			t.Fatalf("order = %v, want %v", order, want)
		}
	})

	t.Run("after hook error is recorded without changing result", func(t *testing.T) {
		hookErr := errors.New("hook-boom")
		logs := &logBuffer{}
		s := mustSchedule(t, runConfig(logs.Logger()))
		var order []string
		var successResult Result
		failureRan := false
		s.Call("after-error", func(context.Context) error {
			order = append(order, "body")
			return nil
		}).
			After(func(context.Context, Result) error { order = append(order, "after-1"); return hookErr }).
			OnSuccess(func(_ context.Context, result Result) error {
				order = append(order, "success")
				successResult = result
				return nil
			}).
			After(func(context.Context, Result) error { order = append(order, "after-2"); return nil }).
			OnFailure(func(context.Context, Result) error { failureRan = true; return nil })

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, hookErr) {
			t.Fatalf("RunAt error = %v, want hook error", err)
		}
		if !successResult.Succeeded() || successResult.Err != nil {
			t.Fatalf("OnSuccess Result.Err = %v, want nil", successResult.Err)
		}
		if failureRan {
			t.Fatal("OnFailure ran after successful body")
		}
		want := []string{"body", "after-1", "success", "after-2"}
		if !slices.Equal(order, want) {
			t.Fatalf("order = %v, want %v", order, want)
		}
		record := findLog(t, logs.records(t), logHookFailed, "after-error")
		if record["phase"] != "hook" || !strings.Contains(fmt.Sprint(record["err"]), "hook-boom") {
			t.Fatalf("hook error log = %v", record)
		}
	})

	t.Run("onFailure hook error is aggregated without changing result", func(t *testing.T) {
		bodyErr := errors.New("body-boom")
		hookErr := errors.New("onfailure-boom")
		s := mustSchedule(t, runConfig(nil))
		var afterErr, failureErr error
		s.Call("failure-error", func(context.Context) error { return bodyErr }).
			After(func(_ context.Context, result Result) error { afterErr = result.Err; return nil }).
			OnSuccess(func(context.Context, Result) error {
				t.Error("OnSuccess ran for a failed task")
				return nil
			}).
			OnFailure(func(_ context.Context, result Result) error {
				failureErr = result.Err
				return hookErr
			})

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, bodyErr) || !errors.Is(err, hookErr) {
			t.Fatalf("RunAt error = %v, want body and hook errors", err)
		}
		if !errors.Is(afterErr, bodyErr) || !errors.Is(failureErr, bodyErr) {
			t.Fatalf("Result.Err after=%v failure=%v, want body error", afterErr, failureErr)
		}
	})

	t.Run("hook panic is recovered and later hooks continue", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		var order []string
		s.Call("hook-panic", func(context.Context) error {
			order = append(order, "body")
			return nil
		}).
			After(func(context.Context, Result) error {
				order = append(order, "after-panic")
				panic("after-hook-boom")
			}).
			OnSuccess(func(context.Context, Result) error {
				order = append(order, "success-after-panic")
				return nil
			})

		err := s.RunAt(context.Background(), runFixedNow)
		if err == nil || !strings.Contains(err.Error(), "after-hook-boom") {
			t.Fatalf("RunAt error = %v, want hook panic value", err)
		}
		want := []string{"body", "after-panic", "success-after-panic"}
		if !slices.Equal(order, want) {
			t.Fatalf("order = %v, want %v", order, want)
		}

		bodyRan := false
		failureRan := false
		s = mustSchedule(t, runConfig(nil))
		s.Call("before-panic", func(context.Context) error {
			bodyRan = true
			return nil
		}).
			Before(func(context.Context) error { panic("before-hook-boom") }).
			OnFailure(func(context.Context, Result) error { failureRan = true; return nil })

		err = s.RunAt(context.Background(), runFixedNow)
		if err == nil || !strings.Contains(err.Error(), "before-hook-boom") {
			t.Fatalf("RunAt error = %v, want before panic value", err)
		}
		if bodyRan || !failureRan {
			t.Fatalf("bodyRan = %v, failureRan = %v, want false and true", bodyRan, failureRan)
		}
	})

	t.Run("condition error runs after and failure without body or before", func(t *testing.T) {
		condErr := errors.New("when-failed")
		s := mustSchedule(t, runConfig(nil))
		beforeRan := false
		bodyRan := false
		successRan := false
		var afterErr, failureErr error
		s.Call("condition-fail", func(context.Context) error {
			bodyRan = true
			return nil
		}).
			Before(func(context.Context) error { beforeRan = true; return nil }).
			When(func(context.Context) (bool, error) { return false, condErr }).
			After(func(_ context.Context, result Result) error { afterErr = result.Err; return nil }).
			OnSuccess(func(context.Context, Result) error { successRan = true; return nil }).
			OnFailure(func(_ context.Context, result Result) error { failureErr = result.Err; return nil })

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, condErr) {
			t.Fatalf("RunAt error = %v, want condition error", err)
		}
		if beforeRan || bodyRan || successRan {
			t.Fatalf("beforeRan=%v bodyRan=%v successRan=%v, want false", beforeRan, bodyRan, successRan)
		}
		if !errors.Is(afterErr, condErr) || !errors.Is(failureErr, condErr) {
			t.Fatalf("Result.Err after=%v failure=%v, want condition error", afterErr, failureErr)
		}
	})

	t.Run("skip does not run hooks", func(t *testing.T) {
		logs := &logBuffer{}
		s := mustSchedule(t, runConfig(logs.Logger()))
		bodyRan := false
		hookCalls := 0
		s.Call("skipped", func(context.Context) error { bodyRan = true; return nil }).
			When(func(context.Context) (bool, error) { return false, nil }).
			Before(func(context.Context) error { hookCalls++; return nil }).
			After(func(context.Context, Result) error { hookCalls++; return nil }).
			OnFailure(func(context.Context, Result) error { hookCalls++; return nil })

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if bodyRan || hookCalls != 0 {
			t.Fatalf("bodyRan=%v hookCalls=%d, want false and 0", bodyRan, hookCalls)
		}
		record := findLog(t, logs.records(t), logTaskSkipped, "skipped")
		if record["reason"] != "when" {
			t.Fatalf("skip reason = %v, want when", record["reason"])
		}
	})

	t.Run("hook context drops task timeout and keeps task logger", func(t *testing.T) {
		logs := &logBuffer{}
		s := mustSchedule(t, runConfig(logs.Logger()))
		var hookCtxErr error
		var hookHasDeadline bool
		s.Call("hook-context", func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}).Timeout(20 * time.Millisecond).After(func(ctx context.Context, _ Result) error {
			hookCtxErr = ctx.Err()
			_, hookHasDeadline = ctx.Deadline()
			logging.From(ctx).Info("hook-context-log")
			return nil
		})

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("RunAt error = %v, want DeadlineExceeded", err)
		}
		if hookCtxErr != nil || hookHasDeadline {
			t.Fatalf("hook ctx err=%v deadline=%v, want uncanceled", hookCtxErr, hookHasDeadline)
		}
		record := findLog(t, logs.records(t), "hook-context-log", "hook-context")
		if record["component"] != "schedule" || record["task"] != "hook-context" {
			t.Fatalf("hook logger fields = %v", record)
		}
	})
}

func TestTimeoutPanic(t *testing.T) {
	t.Run("task timeout overrides config timeout", func(t *testing.T) {
		cfg := runConfig(nil)
		cfg.Timeout = 2 * time.Second
		s := mustSchedule(t, cfg)
		var deadlineRemaining time.Duration
		var failureErr error
		s.Call("short-timeout", func(ctx context.Context) error {
			if deadline, ok := ctx.Deadline(); ok {
				deadlineRemaining = time.Until(deadline)
			}
			<-ctx.Done()
			return ctx.Err()
		}).Timeout(20 * time.Millisecond).OnFailure(func(_ context.Context, result Result) error {
			failureErr = result.Err
			return nil
		})

		start := time.Now()
		err := s.RunAt(context.Background(), runFixedNow)
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("RunAt error = %v, want DeadlineExceeded", err)
		}
		if deadlineRemaining > 200*time.Millisecond {
			t.Fatalf("deadline remaining = %s, task timeout was not applied", deadlineRemaining)
		}
		if elapsed > time.Second {
			t.Fatalf("elapsed = %s, config timeout may have been used", elapsed)
		}
		if !errors.Is(failureErr, context.DeadlineExceeded) {
			t.Fatalf("OnFailure Result.Err = %v, want DeadlineExceeded", failureErr)
		}
	})

	t.Run("config timeout applies when task timeout is zero", func(t *testing.T) {
		cfg := runConfig(nil)
		cfg.Timeout = 20 * time.Millisecond
		s := mustSchedule(t, cfg)
		s.Call("config-timeout", func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}).Timeout(0)
		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("RunAt error = %v, want DeadlineExceeded", err)
		}
	})

	t.Run("zero timeout does not set a deadline", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		hadDeadline := true
		s.Call("no-timeout", func(ctx context.Context) error {
			_, hadDeadline = ctx.Deadline()
			return nil
		})
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if hadDeadline {
			t.Fatal("task context had a deadline with zero timeout")
		}
	})

	t.Run("function returning after deadline still fails", func(t *testing.T) {
		cfg := runConfig(nil)
		cfg.Timeout = 10 * time.Millisecond
		s := mustSchedule(t, cfg)
		s.Call("ignores-context", func(context.Context) error {
			time.Sleep(30 * time.Millisecond)
			return nil
		})
		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("RunAt error = %v, want DeadlineExceeded", err)
		}
	})

	t.Run("call panic is recovered and other tasks run", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		otherRan := false
		var failureErr error
		s.Call("panics", func(context.Context) error { panic("call-panic-boom") }).
			OnFailure(func(_ context.Context, result Result) error {
				failureErr = result.Err
				return nil
			})
		s.Call("other", func(context.Context) error { otherRan = true; return nil })

		err := s.RunAt(context.Background(), runFixedNow)
		if err == nil || !strings.Contains(err.Error(), "call-panic-boom") {
			t.Fatalf("RunAt error = %v, want panic value", err)
		}
		if failureErr == nil || !strings.Contains(failureErr.Error(), "call-panic-boom") {
			t.Fatalf("OnFailure Result.Err = %v, want panic value", failureErr)
		}
		if !otherRan {
			t.Fatal("other task did not run after panic")
		}
	})

	t.Run("exec timeout terminates process", func(t *testing.T) {
		sh := requireShell(t)
		s := mustSchedule(t, runConfig(nil))
		s.Exec(sh, "-c", "sleep 5").Name("exec-timeout").Timeout(50 * time.Millisecond)

		start := time.Now()
		err := s.RunAt(context.Background(), runFixedNow)
		elapsed := time.Since(start)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("RunAt error = %v, want DeadlineExceeded", err)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("elapsed = %s, process was not terminated promptly", elapsed)
		}
	})
}

func TestTimezone(t *testing.T) {
	t.Run("global timezone matches local time and fills result info", func(t *testing.T) {
		cfg := runConfig(nil)
		cfg.Timezone = "Asia/Shanghai"
		s := mustSchedule(t, cfg)
		ran := 0
		var got Result
		s.Call("nightly", func(context.Context) error { ran++; return nil }).
			DailyAt("03:00").
			After(func(_ context.Context, result Result) error { got = result; return nil })

		atThree := time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC) // 03:00 next day in Asia/Shanghai
		if err := s.RunAt(context.Background(), atThree); err != nil {
			t.Fatalf("RunAt(local 03:00) = %v", err)
		}
		if ran != 1 {
			t.Fatalf("ran = %d, want 1", ran)
		}
		if got.Task.Timezone != "Asia/Shanghai" || got.Task.Expression != "0 0 3 * * *" {
			t.Fatalf("Result.Task = %+v", got.Task)
		}

		before := time.Date(2026, 12, 22, 18, 59, 0, 0, time.UTC) // 02:59 local
		if err := s.RunAt(context.Background(), before); err != nil {
			t.Fatalf("RunAt(local 02:59) = %v", err)
		}
		if ran != 1 {
			t.Fatalf("ran after non-matching local time = %d, want 1", ran)
		}
	})

	t.Run("task timezone overrides global", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil)) // global UTC
		ran := 0
		var got Result
		s.Call("utc-task", func(context.Context) error { ran++; return nil }).
			Timezone("UTC").
			DailyAt("19:00").
			After(func(_ context.Context, result Result) error { got = result; return nil })

		atNineteen := time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC)
		if err := s.RunAt(context.Background(), atNineteen); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if ran != 1 {
			t.Fatalf("ran = %d, want 1", ran)
		}
		if got.Task.Timezone != "UTC" || got.Task.Expression != "0 0 19 * * *" {
			t.Fatalf("Result.Task = %+v", got.Task)
		}
	})

	t.Run("PRC normalizes for config and task", func(t *testing.T) {
		cfg := runConfig(nil)
		cfg.Timezone = "PRC"
		s := mustSchedule(t, cfg)
		ran := 0
		var got Result
		s.Call("prc-task", func(context.Context) error { ran++; return nil }).
			Timezone("PRC").
			DailyAt("03:00").
			After(func(_ context.Context, result Result) error { got = result; return nil })

		atThree := time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC)
		if err := s.RunAt(context.Background(), atThree); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if ran != 1 {
			t.Fatalf("ran = %d, want 1", ran)
		}
		if got.Task.Timezone != "Asia/Shanghai" {
			t.Fatalf("Result.Task.Timezone = %q, want Asia/Shanghai", got.Task.Timezone)
		}
	})
}
