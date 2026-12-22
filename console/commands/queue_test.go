package commands

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/queue"
)

var (
	queueTestDriverRegisterOnce sync.Once
	queueTestDriverRegisterErr  error
	queueTestDriverMu           sync.Mutex
	queueTestDriverCurrent      *fakeQueueDriver
	queueDeadlineReports        = make(chan time.Duration, 4)
)

type fakeQueueDriver struct {
	mu            sync.Mutex
	reserveQueues [][]string
	reserveCalls  int
	jobs          []*fakeQueueReserved
	reserveErr    error
	releaseDelays []time.Duration
	deletes       int
}

func (d *fakeQueueDriver) Push(_ context.Context, queueName, _ string, payload []byte, _ time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.jobs = append(d.jobs, &fakeQueueReserved{
		driver:   d,
		queue:    queueName,
		payload:  append([]byte(nil), payload...),
		attempts: 1,
	})
	return nil
}

func (d *fakeQueueDriver) Reserve(ctx context.Context, queues []string) (queue.Reserved, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reserveCalls++
	d.reserveQueues = append(d.reserveQueues, append([]string(nil), queues...))
	if d.reserveErr != nil {
		return nil, d.reserveErr
	}
	if len(d.jobs) == 0 {
		return nil, nil
	}
	reserved := d.jobs[0]
	d.jobs = d.jobs[1:]
	return reserved, nil
}

func (d *fakeQueueDriver) Clear(context.Context, string) (int64, error) { return 0, nil }

func (d *fakeQueueDriver) snapshotQueues() [][]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][]string, len(d.reserveQueues))
	for i, queues := range d.reserveQueues {
		out[i] = append([]string(nil), queues...)
	}
	return out
}

func (d *fakeQueueDriver) snapshotReleaseDelays() []time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]time.Duration(nil), d.releaseDelays...)
}

func (d *fakeQueueDriver) reserveCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reserveCalls
}

func (d *fakeQueueDriver) deleteCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.deletes
}

type fakeQueueReserved struct {
	driver   *fakeQueueDriver
	queue    string
	payload  []byte
	attempts int
}

func (r *fakeQueueReserved) Queue() string   { return r.queue }
func (r *fakeQueueReserved) Payload() []byte { return r.payload }
func (r *fakeQueueReserved) Attempts() int   { return r.attempts }
func (r *fakeQueueReserved) Renew(context.Context) (bool, error) {
	return true, nil
}

func (r *fakeQueueReserved) Delete(context.Context) (bool, error) {
	r.driver.mu.Lock()
	r.driver.deletes++
	r.driver.mu.Unlock()
	return true, nil
}

func (r *fakeQueueReserved) Release(_ context.Context, delay time.Duration) (bool, error) {
	r.driver.mu.Lock()
	defer r.driver.mu.Unlock()
	r.driver.releaseDelays = append(r.driver.releaseDelays, delay)
	r.driver.jobs = append(r.driver.jobs, &fakeQueueReserved{
		driver:   r.driver,
		queue:    r.queue,
		payload:  r.payload,
		attempts: r.attempts + 1,
	})
	return true, nil
}

type workSuccessJob struct{}

func (workSuccessJob) JobName() string              { return "console_work_success" }
func (workSuccessJob) Handle(context.Context) error { return nil }

type workFailJob struct{}

func (workFailJob) JobName() string              { return "console_work_fail" }
func (workFailJob) Handle(context.Context) error { return errors.New("job failed") }

type workDeadlineJob struct{}

func (workDeadlineJob) JobName() string { return "console_work_deadline" }
func (workDeadlineJob) Handle(ctx context.Context) error {
	deadline, ok := ctx.Deadline()
	if !ok {
		return errors.New("no deadline")
	}
	select {
	case queueDeadlineReports <- time.Until(deadline):
	default:
	}
	return nil
}

func newQueueWithFakeDriver(t *testing.T, driver *fakeQueueDriver, cfg queue.Config, jobs ...any) *queue.Queue {
	t.Helper()
	queueTestDriverRegisterOnce.Do(func() {
		queueTestDriverRegisterErr = queue.RegisterDriver("console_test_driver", func(queue.DriverContext) (queue.Driver, error) {
			queueTestDriverMu.Lock()
			defer queueTestDriverMu.Unlock()
			if queueTestDriverCurrent == nil {
				return nil, errors.New("no test driver configured")
			}
			return queueTestDriverCurrent, nil
		})
	})
	if queueTestDriverRegisterErr != nil {
		t.Fatalf("register test queue driver: %v", queueTestDriverRegisterErr)
	}
	queueTestDriverMu.Lock()
	queueTestDriverCurrent = driver
	queueTestDriverMu.Unlock()

	if cfg.Driver == "" {
		cfg.Driver = "console_test_driver"
	}
	if cfg.Queue == "" {
		cfg.Queue = "default"
	}
	if cfg.MaxAttempts == 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	if cfg.Backoff == 0 {
		cfg.Backoff = 10 * time.Second
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.DBTable == "" {
		cfg.DBTable = "queue_jobs"
	}
	q, err := queue.Open(cfg, queue.Dependencies{Logger: discardLogger()}, jobs...)
	if err != nil {
		t.Fatalf("queue.Open: %v", err)
	}
	return q
}

func TestQueue(t *testing.T) {
	t.Run("command metadata and help flags", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := newQueueWithFakeDriver(t, driver, queue.Config{}, workSuccessJob{})
		cmd := QueueWork(q)
		if cmd.Name() != "queue:work" || cmd.Description() == "" {
			t.Fatalf("name=%q desc=%q", cmd.Name(), cmd.Description())
		}
		app, out, errBuf := newCommandsApp(t, cmd)
		if code := app.Run(context.Background(), []string{"queue:work", "--help"}); code != 0 {
			t.Fatalf("help exit = %d stderr=%q", code, errBuf.String())
		}
		for _, want := range []string{"-queue", "-once", "-tries", "-timeout", "-backoff", "-sleep"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("help missing %q:\n%s", want, out.String())
			}
		}
	})

	t.Run("once with empty queue", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := newQueueWithFakeDriver(t, driver, queue.Config{}, workSuccessJob{})
		code, out, errBuf := runDBCommand(t, QueueWork(q), "--once")
		if code != 0 || errBuf != "" {
			t.Fatalf("code=%d stderr=%q", code, errBuf)
		}
		want := "processed=false id=- job=- queue=- attempts=0 outcome=- err=-\n"
		if out != want {
			t.Fatalf("stdout = %q, want %q", out, want)
		}
		if got := driver.snapshotQueues(); !reflect.DeepEqual(got, [][]string{{"default"}}) {
			t.Fatalf("reserve queues = %v", got)
		}
	})

	t.Run("once success", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := newQueueWithFakeDriver(t, driver, queue.Config{}, workSuccessJob{})
		id, err := q.Dispatch(context.Background(), workSuccessJob{})
		if err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		code, out, errBuf := runDBCommand(t, QueueWork(q), "--once")
		if code != 0 || errBuf != "" {
			t.Fatalf("code=%d stderr=%q", code, errBuf)
		}
		want := "processed=true id=" + id + " job=console_work_success queue=default attempts=1 outcome=succeeded err=-\n"
		if out != want {
			t.Fatalf("stdout = %q, want %q", out, want)
		}
		if driver.deleteCount() != 1 {
			t.Fatalf("delete count = %d", driver.deleteCount())
		}
	})

	t.Run("once failure retries then fails with tries and backoff", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := newQueueWithFakeDriver(t, driver, queue.Config{}, workFailJob{})
		id, err := q.Dispatch(context.Background(), workFailJob{})
		if err != nil {
			t.Fatalf("dispatch: %v", err)
		}

		code, out, errBuf := runDBCommand(t, QueueWork(q), "--once", "--tries=2", "--backoff=5s")
		if code != 0 || errBuf != "" {
			t.Fatalf("first: code=%d stderr=%q", code, errBuf)
		}
		wantFirst := "processed=true id=" + id + " job=console_work_fail queue=default attempts=1 outcome=retrying err=job failed\n"
		if out != wantFirst {
			t.Fatalf("first stdout = %q, want %q", out, wantFirst)
		}
		if got := driver.snapshotReleaseDelays(); !reflect.DeepEqual(got, []time.Duration{5 * time.Second}) {
			t.Fatalf("release delays = %v", got)
		}

		code, out, errBuf = runDBCommand(t, QueueWork(q), "--once", "--tries=2", "--backoff=5s")
		if code != 0 || errBuf != "" {
			t.Fatalf("second: code=%d stderr=%q", code, errBuf)
		}
		wantSecond := "processed=true id=" + id + " job=console_work_fail queue=default attempts=2 outcome=failed err=job failed\n"
		if out != wantSecond {
			t.Fatalf("second stdout = %q, want %q", out, wantSecond)
		}
		if got := driver.snapshotReleaseDelays(); len(got) != 1 {
			t.Fatalf("release delays after final failure = %v", got)
		}
	})

	t.Run("tries zero inherits config and positive overrides", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := newQueueWithFakeDriver(t, driver, queue.Config{MaxAttempts: 3}, workFailJob{})
		if _, err := q.Dispatch(context.Background(), workFailJob{}); err != nil {
			t.Fatal(err)
		}
		code, out, errBuf := runDBCommand(t, QueueWork(q), "--once", "--tries=0")
		if code != 0 || errBuf != "" {
			t.Fatalf("inherited tries: code=%d stderr=%q", code, errBuf)
		}
		if !strings.Contains(out, "attempts=1 outcome=retrying") {
			t.Fatalf("expected retry with inherited tries=3, got %q", out)
		}

		driver2 := &fakeQueueDriver{}
		q2 := newQueueWithFakeDriver(t, driver2, queue.Config{MaxAttempts: 3}, workFailJob{})
		if _, err := q2.Dispatch(context.Background(), workFailJob{}); err != nil {
			t.Fatal(err)
		}
		code, out, errBuf = runDBCommand(t, QueueWork(q2), "--once", "--tries=1")
		if code != 0 || errBuf != "" {
			t.Fatalf("override tries: code=%d stderr=%q", code, errBuf)
		}
		if !strings.Contains(out, "attempts=1 outcome=failed") {
			t.Fatalf("expected failed at tries=1, got %q", out)
		}
	})

	t.Run("timeout flag overrides config", func(t *testing.T) {
		for len(queueDeadlineReports) > 0 {
			<-queueDeadlineReports
		}
		driver := &fakeQueueDriver{}
		q := newQueueWithFakeDriver(t, driver, queue.Config{Timeout: 5 * time.Second}, workDeadlineJob{})
		if _, err := q.Dispatch(context.Background(), workDeadlineJob{}); err != nil {
			t.Fatal(err)
		}
		code, out, errBuf := runDBCommand(t, QueueWork(q), "--once", "--tries=1", "--timeout=50ms")
		if code != 0 || errBuf != "" {
			t.Fatalf("code=%d stderr=%q", code, errBuf)
		}
		if !strings.Contains(out, "outcome=succeeded") || !strings.Contains(out, "err=-") {
			t.Fatalf("stdout = %q", out)
		}
		select {
		case remaining := <-queueDeadlineReports:
			if remaining <= 0 || remaining > time.Second {
				t.Fatalf("job deadline remaining = %s, want override around 50ms", remaining)
			}
		default:
			t.Fatal("job did not observe a deadline")
		}
	})

	t.Run("queue flag parsing and defaults", func(t *testing.T) {
		cases := []struct {
			name          string
			defaultQueues []string
			args          []string
			want          []string
		}{
			{name: "no flags no defaults", args: []string{"--once"}, want: []string{"default"}},
			{name: "no flags uses defaults", defaultQueues: []string{"bulk", "high"}, args: []string{"--once"}, want: []string{"bulk", "high"}},
			{name: "flag splits trims and drops empties", defaultQueues: []string{"bulk", "high"}, args: []string{"--once", "--queue=one,, two"}, want: []string{"one", "two"}},
			{name: "empty flag values fall back to defaults", defaultQueues: []string{"bulk", "high"}, args: []string{"--once", "--queue= , ,"}, want: []string{"bulk", "high"}},
			{name: "flag overrides defaults", defaultQueues: []string{"bulk"}, args: []string{"--once", "--queue=explicit"}, want: []string{"explicit"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				driver := &fakeQueueDriver{}
				q := newQueueWithFakeDriver(t, driver, queue.Config{}, workSuccessJob{})
				code, out, errBuf := runDBCommand(t, QueueWork(q, tc.defaultQueues...), tc.args...)
				if code != 0 || errBuf != "" {
					t.Fatalf("code=%d stderr=%q", code, errBuf)
				}
				if !strings.Contains(out, "processed=false") {
					t.Fatalf("stdout = %q", out)
				}
				got := driver.snapshotQueues()
				if len(got) != 1 || !reflect.DeepEqual(got[0], tc.want) {
					t.Fatalf("reserve queues = %v, want [%v]", got, tc.want)
				}
			})
		}
	})

	t.Run("invalid flag values return usage error", func(t *testing.T) {
		cases := []struct {
			name string
			args []string
		}{
			{name: "invalid timeout duration", args: []string{"--once", "--timeout=abc"}},
			{name: "negative timeout", args: []string{"--once", "--timeout=-1s"}},
			{name: "negative backoff", args: []string{"--once", "--backoff=-1s"}},
			{name: "negative sleep", args: []string{"--once", "--sleep=-1s"}},
			{name: "negative tries", args: []string{"--once", "--tries=-1"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				driver := &fakeQueueDriver{}
				q := newQueueWithFakeDriver(t, driver, queue.Config{}, workSuccessJob{})
				code, out, errBuf := runDBCommand(t, QueueWork(q), tc.args...)
				if code != 2 {
					t.Fatalf("exit code = %d, want 2; stderr=%q", code, errBuf)
				}
				if out != "" {
					t.Fatalf("stdout = %q", out)
				}
				if !strings.Contains(errBuf, "error:") || !strings.Contains(errBuf, "Usage: app queue:work") {
					t.Fatalf("stderr = %q", errBuf)
				}
			})
		}
	})

	t.Run("work error is returned after printing result", func(t *testing.T) {
		driver := &fakeQueueDriver{reserveErr: errors.New("reserve boom")}
		q := newQueueWithFakeDriver(t, driver, queue.Config{}, workSuccessJob{})
		code, out, errBuf := runDBCommand(t, QueueWork(q), "--once")
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		want := "processed=false id=- job=- queue=- attempts=0 outcome=- err=-\n"
		if out != want {
			t.Fatalf("stdout = %q, want %q", out, want)
		}
		if !strings.Contains(errBuf, "queue: reserve: reserve boom") {
			t.Fatalf("stderr = %q", errBuf)
		}
	})

	t.Run("non-once runs worker loop with sleep until canceled", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := newQueueWithFakeDriver(t, driver, queue.Config{}, workSuccessJob{})
		app, out, errBuf := newCommandsApp(t, QueueWork(q))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan int, 1)
		go func() { done <- app.Run(ctx, []string{"queue:work", "--sleep=10ms"}) }()

		deadline := time.Now().Add(500 * time.Millisecond)
		for driver.reserveCount() < 3 {
			if time.Now().After(deadline) {
				t.Fatalf("worker did not poll with --sleep=10ms; reserve calls = %d", driver.reserveCount())
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("exit code = %d, want 0; stderr=%q", code, errBuf.String())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("worker did not stop after context cancel")
		}
		if out.Len() != 0 || errBuf.Len() != 0 {
			t.Fatalf("unexpected output: out=%q err=%q", out.String(), errBuf.String())
		}
	})

	t.Run("non-once cancellation interrupts long sleep", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := newQueueWithFakeDriver(t, driver, queue.Config{}, workSuccessJob{})
		app, _, errBuf := newCommandsApp(t, QueueWork(q))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan int, 1)
		go func() { done <- app.Run(ctx, []string{"queue:work", "--sleep=10s"}) }()

		deadline := time.Now().Add(time.Second)
		for driver.reserveCount() < 1 {
			if time.Now().After(deadline) {
				t.Fatal("worker did not reserve")
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("exit code = %d, want 0; stderr=%q", code, errBuf.String())
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatal("worker did not wake from sleep after cancel")
		}
	})

	t.Run("nil queue returns error", func(t *testing.T) {
		app, _, errBuf := newCommandsApp(t, QueueWork(nil))
		code := app.Run(context.Background(), []string{"queue:work", "--once"})
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if !strings.Contains(errBuf.String(), "queue:work: nil queue") {
			t.Fatalf("stderr = %q", errBuf.String())
		}
	})
}

var _ console.Command = (*queueWorkCommand)(nil)
