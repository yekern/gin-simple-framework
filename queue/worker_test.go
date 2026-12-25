package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/logging"
)

type workerTestCtxKey struct{}

type coreTunedJob struct {
	Tries     int  `json:"tries,omitempty"`
	TimeoutMS int  `json:"timeout_ms,omitempty"`
	BackoffMS int  `json:"backoff_ms,omitempty"`
	Slow      bool `json:"slow,omitempty"`
	Fail      bool `json:"fail,omitempty"`
}

func (j coreTunedJob) Handle(ctx context.Context) error {
	if j.Slow {
		<-ctx.Done()
		return ctx.Err()
	}
	if j.Fail {
		return errors.New("tuned failed")
	}
	return nil
}

func (j coreTunedJob) JobOptions() Options {
	return Options{
		Tries:   j.Tries,
		Timeout: time.Duration(j.TimeoutMS) * time.Millisecond,
		Backoff: time.Duration(j.BackoffMS) * time.Millisecond,
	}
}

type corePanicJob struct{}

func (corePanicJob) Handle(context.Context) error {
	panic("boom")
}

type coreLoggedJob struct{}

func (coreLoggedJob) Handle(ctx context.Context) error {
	logging.From(ctx).Info("job handler log", "marker", "from-handle")
	return nil
}

type coreSecretJob struct {
	Secret string `json:"secret"`
}

func (coreSecretJob) Handle(context.Context) error { return nil }

var coreWorkerHooks sync.Map

type coreHookJob struct {
	Key string `json:"key"`
}

func (j coreHookJob) Handle(ctx context.Context) error {
	fn, ok := coreWorkerHooks.Load(j.Key)
	if !ok {
		return nil
	}
	return fn.(func(context.Context) error)(ctx)
}

func registerWorkerHook(t *testing.T, fn func(context.Context) error) string {
	t.Helper()
	key := t.Name()
	coreWorkerHooks.Store(key, fn)
	t.Cleanup(func() { coreWorkerHooks.Delete(key) })
	return key
}

type workerFakeReserved struct {
	queue    string
	payload  []byte
	attempts int

	mu              sync.Mutex
	deleteCalls     int
	deleteCtxErrs   []error
	deleteCtxValues []any
	deleteResult    bool
	deleteErr       error
	onDelete        func(context.Context)
	releaseCalls    int
	releaseDelays   []time.Duration
	releaseCtxErrs  []error
	releaseCtxValue []any
	releaseResult   bool
	releaseErr      error
	onRelease       func(context.Context)
	renewResult     bool
	renewErr        error
	renewCalls      int
	renewCtxErrs    []error
	onRenew         func(context.Context)
}

func (r *workerFakeReserved) Queue() string   { return r.queue }
func (r *workerFakeReserved) Payload() []byte { return r.payload }
func (r *workerFakeReserved) Attempts() int   { return r.attempts }

func (r *workerFakeReserved) Renew(ctx context.Context) (bool, error) {
	r.mu.Lock()
	hook := r.onRenew
	r.mu.Unlock()
	if hook != nil {
		hook(ctx)
	}
	r.mu.Lock()
	r.renewCalls++
	r.renewCtxErrs = append(r.renewCtxErrs, ctx.Err())
	r.mu.Unlock()
	if r.renewErr != nil {
		return false, r.renewErr
	}
	return r.renewResult, nil
}

func (r *workerFakeReserved) renewState() (int, []error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.renewCalls, append([]error(nil), r.renewCtxErrs...)
}

func (r *workerFakeReserved) Delete(ctx context.Context) (bool, error) {
	r.mu.Lock()
	hook := r.onDelete
	result := r.deleteResult
	err := r.deleteErr
	r.mu.Unlock()

	if hook != nil {
		hook(ctx)
	}

	r.mu.Lock()
	r.deleteCalls++
	r.deleteCtxErrs = append(r.deleteCtxErrs, ctx.Err())
	r.deleteCtxValues = append(r.deleteCtxValues, ctx.Value(workerTestCtxKey{}))
	r.mu.Unlock()

	if err != nil {
		return false, err
	}
	return result, nil
}

func (r *workerFakeReserved) Release(ctx context.Context, delay time.Duration) (bool, error) {
	r.mu.Lock()
	hook := r.onRelease
	result := r.releaseResult
	err := r.releaseErr
	r.mu.Unlock()

	if hook != nil {
		hook(ctx)
	}

	r.mu.Lock()
	r.releaseCalls++
	r.releaseDelays = append(r.releaseDelays, delay)
	r.releaseCtxErrs = append(r.releaseCtxErrs, ctx.Err())
	r.releaseCtxValue = append(r.releaseCtxValue, ctx.Value(workerTestCtxKey{}))
	r.mu.Unlock()

	if err != nil {
		return false, err
	}
	return result, nil
}

func (r *workerFakeReserved) deleteState() (int, []error, []any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.deleteCalls, append([]error(nil), r.deleteCtxErrs...), append([]any(nil), r.deleteCtxValues...)
}

func (r *workerFakeReserved) releaseState() (int, []time.Duration, []error, []any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.releaseCalls, append([]time.Duration(nil), r.releaseDelays...),
		append([]error(nil), r.releaseCtxErrs...), append([]any(nil), r.releaseCtxValue...)
}

type workerFakeDriver struct {
	mu           sync.Mutex
	reserveFn    func(context.Context, []string) (Reserved, error)
	reserveCalls [][]string
	pushes       []corePushCall
	pushCtxErrs  []error
	pushErr      error
}

func (d *workerFakeDriver) Push(ctx context.Context, queue, id string, payload []byte, delay time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pushErr != nil {
		d.pushCtxErrs = append(d.pushCtxErrs, ctx.Err())
		return d.pushErr
	}
	d.pushes = append(d.pushes, corePushCall{
		queue:   queue,
		id:      id,
		payload: append([]byte(nil), payload...),
		delay:   delay,
	})
	d.pushCtxErrs = append(d.pushCtxErrs, ctx.Err())
	return nil
}

func (d *workerFakeDriver) snapshotPushes() ([]corePushCall, []error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	pushes := make([]corePushCall, len(d.pushes))
	for i, push := range d.pushes {
		pushes[i] = corePushCall{
			queue:   push.queue,
			id:      push.id,
			payload: append([]byte(nil), push.payload...),
			delay:   push.delay,
		}
	}
	return pushes, append([]error(nil), d.pushCtxErrs...)
}

func (d *workerFakeDriver) Reserve(ctx context.Context, queues []string) (Reserved, error) {
	d.mu.Lock()
	d.reserveCalls = append(d.reserveCalls, append([]string(nil), queues...))
	fn := d.reserveFn
	d.mu.Unlock()
	if fn != nil {
		return fn(ctx, queues)
	}
	return nil, nil
}

func (d *workerFakeDriver) Clear(context.Context, string) (int64, error) {
	return 0, nil
}

func (d *workerFakeDriver) calls() [][]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][]string, len(d.reserveCalls))
	for i, call := range d.reserveCalls {
		out[i] = append([]string(nil), call...)
	}
	return out
}

type workerFakeFailerReserved struct {
	*workerFakeReserved
	mu          sync.Mutex
	failCalls   int
	failErrors  []error
	failCtxErrs []error
	failErr     error
	failResult  bool
}

func (r *workerFakeFailerReserved) Fail(ctx context.Context, err error) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failCalls++
	r.failErrors = append(r.failErrors, err)
	r.failCtxErrs = append(r.failCtxErrs, ctx.Err())
	if r.failErr != nil {
		return false, r.failErr
	}
	return r.failResult, nil
}

func (r *workerFakeFailerReserved) failState() (int, []error, []error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.failCalls, append([]error(nil), r.failErrors...), append([]error(nil), r.failCtxErrs...)
}

func newWorkerQueue(t *testing.T, drv Driver, cfg Config, logger *slog.Logger, jobs ...any) *Queue {
	t.Helper()
	registerCoreDriver(t, cfg.Driver, func(DriverContext) (Driver, error) {
		return drv, nil
	})
	deps := Dependencies{}
	if logger != nil {
		deps.Logger = logger
	}
	q, err := Open(cfg, deps, jobs...)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return q
}

func workerTestPayload(t *testing.T, id, jobName string, job any) []byte {
	t.Helper()
	data, err := json.Marshal(job)
	if err != nil {
		t.Fatalf("marshal job: %v", err)
	}
	payload, err := json.Marshal(Envelope{
		ID:           id,
		Job:          jobName,
		Data:         data,
		DispatchedAt: time.Now().UnixMilli(),
	})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	return payload
}

func newWorkerQueueWithReserved(t *testing.T, name string, cfg Config, logger *slog.Logger, reserved Reserved, jobs ...any) *Queue {
	t.Helper()
	drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
		return reserved, nil
	}}
	cfg.Driver = name
	return newWorkerQueue(t, drv, cfg, logger, jobs...)
}

func executeTuned(t *testing.T, driverName string, cfg Config, opts *WorkerOptions, job coreTunedJob, attempts int) (Result, error, *workerFakeReserved) {
	t.Helper()
	reserved := &workerFakeReserved{
		queue:         "default",
		payload:       workerTestPayload(t, "id-"+driverName, "coreTunedJob", job),
		attempts:      attempts,
		deleteResult:  true,
		releaseResult: true,
	}
	drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
		return reserved, nil
	}}
	cfg.Driver = driverName
	q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
	w := q.Worker()
	if opts != nil {
		var err error
		w, err = w.WithOptions(*opts)
		if err != nil {
			t.Fatalf("WithOptions: %v", err)
		}
	}
	res, err := w.Work(context.Background())
	return res, err, reserved
}

func parseLogRecords(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	records := []map[string]any{}
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("parse log line %q: %v", line, err)
		}
		records = append(records, rec)
	}
	return records
}

func findLogRecord(records []map[string]any, msg string) map[string]any {
	for _, rec := range records {
		if rec["msg"] == msg {
			return rec
		}
	}
	return nil
}

func TestWorker(t *testing.T) {
	ctx := context.Background()

	t.Run("reports no job as unprocessed", func(t *testing.T) {
		drv := &workerFakeDriver{}
		cfg := coreBaseConfig("core_worker_empty")
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		res, err := q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Processed || res.Outcome != "" || res.Err != nil {
			t.Fatalf("res = %+v, want unprocessed zero result", res)
		}
		calls := drv.calls()
		if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != "default" {
			t.Fatalf("reserve calls = %v", calls)
		}
	})

	t.Run("executes handler and deletes on success", func(t *testing.T) {
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-1", "coreTunedJob", coreTunedJob{}),
			attempts:     1,
			deleteResult: true,
		}
		cfg := coreBaseConfig("core_worker_success")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreTunedJob{})
		res, err := q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if !res.Processed || res.ID != "id-1" || res.Job != "coreTunedJob" || res.Queue != "default" ||
			res.Attempts != 1 || res.Outcome != OutcomeSucceeded || res.Err != nil {
			t.Fatalf("res = %+v", res)
		}
		deleteCalls, deleteErrs, _ := reserved.deleteState()
		if deleteCalls != 1 || len(deleteErrs) != 1 || deleteErrs[0] != nil {
			t.Fatalf("delete calls=%d ctxErrs=%v", deleteCalls, deleteErrs)
		}
		releaseCalls, _, _, _ := reserved.releaseState()
		if releaseCalls != 0 {
			t.Fatalf("release calls = %d, want 0", releaseCalls)
		}
	})

	t.Run("uses custom JobName from envelope", func(t *testing.T) {
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-named", "core_named", coreNamedJob{}),
			attempts:     1,
			deleteResult: true,
		}
		cfg := coreBaseConfig("core_worker_named")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreNamedJob{})
		res, err := q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Job != "core_named" || res.Outcome != OutcomeSucceeded {
			t.Fatalf("res = %+v", res)
		}
	})

	t.Run("retries failures below max attempts", func(t *testing.T) {
		cfg := coreBaseConfig("core_worker_retry_1")
		cfg.MaxAttempts = 3
		cfg.Backoff = 7 * time.Second
		res, err, reserved := executeTuned(t, cfg.Driver, cfg, nil, coreTunedJob{Fail: true}, 1)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Outcome != OutcomeRetrying || res.Err == nil || !strings.Contains(res.Err.Error(), "tuned failed") {
			t.Fatalf("res = %+v", res)
		}
		releaseCalls, delays, ctxErrs, _ := reserved.releaseState()
		if releaseCalls != 1 || len(delays) != 1 || delays[0] != 7*time.Second || ctxErrs[0] != nil {
			t.Fatalf("release calls=%d delays=%v ctxErrs=%v", releaseCalls, delays, ctxErrs)
		}
		deleteCalls, _, _ := reserved.deleteState()
		if deleteCalls != 0 {
			t.Fatalf("delete calls = %d, want 0", deleteCalls)
		}

		cfg2 := coreBaseConfig("core_worker_retry_2")
		cfg2.MaxAttempts = 3
		cfg2.Backoff = 7 * time.Second
		res, err, _ = executeTuned(t, cfg2.Driver, cfg2, nil, coreTunedJob{Fail: true}, 2)
		if err != nil || res.Outcome != OutcomeRetrying {
			t.Fatalf("attempts=2 res=%+v err=%v", res, err)
		}
	})

	t.Run("marks final failure at max attempts", func(t *testing.T) {
		cfg := coreBaseConfig("core_worker_final")
		cfg.MaxAttempts = 3
		cfg.Backoff = 7 * time.Second
		res, err, reserved := executeTuned(t, cfg.Driver, cfg, nil, coreTunedJob{Fail: true}, 3)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Outcome != OutcomeFailed || res.Err == nil || !strings.Contains(res.Err.Error(), "tuned failed") {
			t.Fatalf("res = %+v", res)
		}
		deleteCalls, _, _ := reserved.deleteState()
		if deleteCalls != 1 {
			t.Fatalf("delete calls = %d, want 1", deleteCalls)
		}
		releaseCalls, _, _, _ := reserved.releaseState()
		if releaseCalls != 0 {
			t.Fatalf("release calls = %d, want 0", releaseCalls)
		}
	})

	t.Run("times out and retries", func(t *testing.T) {
		cfg := coreBaseConfig("core_worker_timeout")
		cfg.Timeout = 20 * time.Millisecond
		cfg.Backoff = 2 * time.Second
		cfg.MaxAttempts = 3
		start := time.Now()
		res, err, reserved := executeTuned(t, cfg.Driver, cfg, nil, coreTunedJob{Slow: true}, 1)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if elapsed := time.Since(start); elapsed >= time.Second {
			t.Fatalf("timeout took too long: %s", elapsed)
		}
		if res.Outcome != OutcomeRetrying || !errors.Is(res.Err, context.DeadlineExceeded) {
			t.Fatalf("res = %+v", res)
		}
		_, delays, ctxErrs, _ := reserved.releaseState()
		if len(delays) != 1 || delays[0] != 2*time.Second || ctxErrs[0] != nil {
			t.Fatalf("delays=%v ctxErrs=%v", delays, ctxErrs)
		}
	})

	t.Run("settles timeout when handler ignores context", func(t *testing.T) {
		block := make(chan struct{})
		t.Cleanup(func() { close(block) })
		key := registerWorkerHook(t, func(context.Context) error {
			<-block
			return nil
		})
		reserved := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-ignore", "coreHookJob", coreHookJob{Key: key}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
		}
		cfg := coreBaseConfig("core_worker_ignore_ctx")
		cfg.Timeout = 20 * time.Millisecond
		cfg.Backoff = time.Second
		cfg.MaxAttempts = 3
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreHookJob{})
		start := time.Now()
		res, err := q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if elapsed := time.Since(start); elapsed >= time.Second {
			t.Fatalf("Work blocked on handler ignoring ctx: %s", elapsed)
		}
		if res.Outcome != OutcomeRetrying || !errors.Is(res.Err, context.DeadlineExceeded) {
			t.Fatalf("res = %+v", res)
		}
	})

	t.Run("recovers panics into failures", func(t *testing.T) {
		reserved := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-panic", "corePanicJob", corePanicJob{}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
		}
		cfg := coreBaseConfig("core_worker_panic")
		cfg.MaxAttempts = 3
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, corePanicJob{})
		res, err := q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Outcome != OutcomeRetrying || res.Err == nil {
			t.Fatalf("res = %+v", res)
		}
		if !strings.Contains(res.Err.Error(), "boom") || !strings.Contains(res.Err.Error(), "panicked") {
			t.Fatalf("panic error = %v", res.Err)
		}
	})

	t.Run("treats unreadable payload and unknown jobs as permanent failures", func(t *testing.T) {
		drv := &workerFakeDriver{}
		var next Reserved
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			return next, nil
		}
		cfg := coreBaseConfig("core_worker_invalid")
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		w := q.Worker()

		badPayload := &workerFakeReserved{queue: "default", payload: []byte("{not-json"), attempts: 1, deleteResult: true}
		next = badPayload
		res, err := w.Work(ctx)
		if err != nil {
			t.Fatalf("bad payload Work: %v", err)
		}
		if !res.Processed || res.Outcome != OutcomeFailed || res.Err == nil {
			t.Fatalf("bad payload res = %+v", res)
		}
		if calls, _, _ := badPayload.deleteState(); calls != 1 {
			t.Fatalf("bad payload delete calls = %d", calls)
		}

		unknown := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-missing", "missing_job", map[string]any{}),
			attempts:     1,
			deleteResult: true,
		}
		next = unknown
		res, err = w.Work(ctx)
		if err != nil {
			t.Fatalf("unknown job Work: %v", err)
		}
		if res.Outcome != OutcomeFailed || res.Job != "missing_job" || res.ID != "id-missing" ||
			res.Err == nil || !strings.Contains(res.Err.Error(), "not registered") {
			t.Fatalf("unknown job res = %+v", res)
		}
		if calls, _, _ := unknown.deleteState(); calls != 1 {
			t.Fatalf("unknown delete calls = %d", calls)
		}

		badDataEnv, err := json.Marshal(Envelope{
			ID:           "id-bad-data",
			Job:          "coreTunedJob",
			Data:         json.RawMessage(`"not-an-object"`),
			DispatchedAt: time.Now().UnixMilli(),
		})
		if err != nil {
			t.Fatalf("marshal bad data envelope: %v", err)
		}
		badData := &workerFakeReserved{queue: "default", payload: badDataEnv, attempts: 1, deleteResult: true}
		next = badData
		res, err = w.Work(ctx)
		if err != nil {
			t.Fatalf("bad data Work: %v", err)
		}
		if res.Outcome != OutcomeFailed || res.Err == nil || !strings.Contains(res.Err.Error(), "decode job") {
			t.Fatalf("bad data res = %+v", res)
		}
		if calls, _, _ := badData.deleteState(); calls != 1 {
			t.Fatalf("bad data delete calls = %d", calls)
		}
	})

	t.Run("reports lease lost when delete or release returns false", func(t *testing.T) {
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-lost-del", "coreTunedJob", coreTunedJob{}),
			attempts:     1,
			deleteResult: false,
		}
		cfg := coreBaseConfig("core_worker_lost_delete")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreTunedJob{})
		res, err := q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Outcome != OutcomeLeaseLost || !errors.Is(res.Err, ErrLeaseLost) {
			t.Fatalf("res = %+v", res)
		}

		reserved = &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-lost-rel", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: false,
		}
		cfg = coreBaseConfig("core_worker_lost_release")
		cfg.MaxAttempts = 3
		q = newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreTunedJob{})
		res, err = q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Outcome != OutcomeLeaseLost || !errors.Is(res.Err, ErrLeaseLost) {
			t.Fatalf("res = %+v", res)
		}
		if calls, _, _ := reserved.deleteState(); calls != 0 {
			t.Fatalf("delete calls = %d, want 0", calls)
		}
	})

	t.Run("returns settle errors from Work", func(t *testing.T) {
		sentinel := errors.New("delete settle boom")
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-del-err", "coreTunedJob", coreTunedJob{}),
			attempts:     1,
			deleteResult: true,
			deleteErr:    sentinel,
		}
		cfg := coreBaseConfig("core_worker_settle_delete_err")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreTunedJob{})
		res, err := q.Worker().Work(ctx)
		if !errors.Is(err, sentinel) {
			t.Fatalf("Work err = %v, want %v", err, sentinel)
		}
		if res.Outcome != OutcomeSucceeded {
			t.Fatalf("res = %+v", res)
		}

		releaseSentinel := errors.New("release settle boom")
		reserved = &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-rel-err", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
			releaseErr:    releaseSentinel,
		}
		cfg = coreBaseConfig("core_worker_settle_release_err")
		cfg.MaxAttempts = 3
		q = newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreTunedJob{})
		res, err = q.Worker().Work(ctx)
		if !errors.Is(err, releaseSentinel) {
			t.Fatalf("Work err = %v, want %v", err, releaseSentinel)
		}
		if res.Outcome != OutcomeRetrying || res.Err == nil {
			t.Fatalf("res = %+v", res)
		}
	})
}

func TestWorkerOptions(t *testing.T) {
	ctx := context.Background()

	t.Run("WithOptions returns a copy and rejects negative values", func(t *testing.T) {
		drv := &workerFakeDriver{}
		cfg := coreBaseConfig("core_wopts_copy")
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		base := q.Worker("high")
		opts := WorkerOptions{
			MaxAttempts:  5,
			Timeout:      2 * time.Second,
			Backoff:      3 * time.Second,
			PollInterval: 4 * time.Second,
		}
		next, err := base.WithOptions(opts)
		if err != nil {
			t.Fatalf("WithOptions: %v", err)
		}
		if next == base {
			t.Fatal("WithOptions returned same pointer")
		}
		if base.opts != (WorkerOptions{}) {
			t.Fatalf("original worker mutated: %+v", base.opts)
		}
		if next.opts != opts {
			t.Fatalf("next opts = %+v, want %+v", next.opts, opts)
		}
		if len(next.queues) != 1 || next.queues[0] != "high" {
			t.Fatalf("next queues = %v", next.queues)
		}

		for _, invalid := range []WorkerOptions{
			{MaxAttempts: -1},
			{Timeout: -time.Second},
			{Backoff: -time.Second},
			{PollInterval: -time.Second},
		} {
			got, err := base.WithOptions(invalid)
			if err == nil {
				t.Fatalf("WithOptions(%+v) succeeded, want error", invalid)
			}
			if got != nil {
				t.Fatalf("WithOptions(%+v) returned worker %+v on error", invalid, got)
			}
		}
		if _, err := base.WithOptions(WorkerOptions{}); err != nil {
			t.Fatalf("zero WorkerOptions rejected: %v", err)
		}
	})

	t.Run("Worker defaults to configured queue and preserves queue order", func(t *testing.T) {
		drv := &workerFakeDriver{}
		cfg := coreBaseConfig("core_wopts_default_queue")
		cfg.Queue = "customq"
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})

		if _, err := q.Worker().Work(ctx); err != nil {
			t.Fatalf("Work default: %v", err)
		}
		if _, err := q.Worker("high", "default").Work(ctx); err != nil {
			t.Fatalf("Work ordered: %v", err)
		}
		calls := drv.calls()
		if len(calls) != 2 {
			t.Fatalf("reserve calls = %v", calls)
		}
		if len(calls[0]) != 1 || calls[0][0] != "customq" {
			t.Fatalf("default queues = %v", calls[0])
		}
		if len(calls[1]) != 2 || calls[1][0] != "high" || calls[1][1] != "default" {
			t.Fatalf("ordered queues = %v", calls[1])
		}
	})

	t.Run("max attempts priority WorkerOptions over JobOptions over Config", func(t *testing.T) {
		cfg := coreBaseConfig("core_wopts_attempt_config")
		cfg.MaxAttempts = 2
		cfg.Backoff = time.Second
		res, err, reserved := executeTuned(t, cfg.Driver, cfg, nil, coreTunedJob{Fail: true, Tries: 0}, 2)
		if err != nil || res.Outcome != OutcomeFailed {
			t.Fatalf("config fallback res=%+v err=%v", res, err)
		}
		if calls, _, _ := reserved.deleteState(); calls != 1 {
			t.Fatalf("config fallback delete calls = %d", calls)
		}

		cfg = coreBaseConfig("core_wopts_attempt_job")
		cfg.MaxAttempts = 2
		cfg.Backoff = time.Second
		res, err, reserved = executeTuned(t, cfg.Driver, cfg, nil, coreTunedJob{Fail: true, Tries: 4}, 2)
		if err != nil || res.Outcome != OutcomeRetrying {
			t.Fatalf("job tries res=%+v err=%v", res, err)
		}
		if calls, _, _, _ := reserved.releaseState(); calls != 1 {
			t.Fatalf("job tries release calls = %d", calls)
		}

		cfg = coreBaseConfig("core_wopts_attempt_worker_low")
		cfg.MaxAttempts = 2
		cfg.Backoff = time.Second
		opts := WorkerOptions{MaxAttempts: 2}
		res, err, reserved = executeTuned(t, cfg.Driver, cfg, &opts, coreTunedJob{Fail: true, Tries: 4}, 2)
		if err != nil || res.Outcome != OutcomeFailed {
			t.Fatalf("worker low res=%+v err=%v", res, err)
		}
		if calls, _, _ := reserved.deleteState(); calls != 1 {
			t.Fatalf("worker low delete calls = %d", calls)
		}

		cfg = coreBaseConfig("core_wopts_attempt_worker_high")
		cfg.MaxAttempts = 2
		cfg.Backoff = time.Second
		opts = WorkerOptions{MaxAttempts: 5}
		res, err, reserved = executeTuned(t, cfg.Driver, cfg, &opts, coreTunedJob{Fail: true, Tries: 2}, 2)
		if err != nil || res.Outcome != OutcomeRetrying {
			t.Fatalf("worker high res=%+v err=%v", res, err)
		}
		if calls, _, _, _ := reserved.releaseState(); calls != 1 {
			t.Fatalf("worker high release calls = %d", calls)
		}
	})

	t.Run("backoff priority WorkerOptions over JobOptions over Config", func(t *testing.T) {
		cfg := coreBaseConfig("core_wopts_backoff_job")
		cfg.Backoff = 7 * time.Second
		cfg.MaxAttempts = 3
		res, err, reserved := executeTuned(t, cfg.Driver, cfg, nil, coreTunedJob{Fail: true, BackoffMS: 3000}, 1)
		if err != nil || res.Outcome != OutcomeRetrying {
			t.Fatalf("job backoff res=%+v err=%v", res, err)
		}
		_, delays, _, _ := reserved.releaseState()
		if len(delays) != 1 || delays[0] != 3*time.Second {
			t.Fatalf("job backoff delays = %v", delays)
		}

		cfg = coreBaseConfig("core_wopts_backoff_worker")
		cfg.Backoff = 7 * time.Second
		cfg.MaxAttempts = 3
		opts := WorkerOptions{Backoff: 5 * time.Second}
		res, err, reserved = executeTuned(t, cfg.Driver, cfg, &opts, coreTunedJob{Fail: true, BackoffMS: 3000}, 1)
		if err != nil || res.Outcome != OutcomeRetrying {
			t.Fatalf("worker backoff res=%+v err=%v", res, err)
		}
		_, delays, _, _ = reserved.releaseState()
		if len(delays) != 1 || delays[0] != 5*time.Second {
			t.Fatalf("worker backoff delays = %v", delays)
		}

		cfg = coreBaseConfig("core_wopts_backoff_config")
		cfg.Backoff = 7 * time.Second
		cfg.MaxAttempts = 3
		res, err, reserved = executeTuned(t, cfg.Driver, cfg, nil, coreTunedJob{Fail: true}, 1)
		if err != nil || res.Outcome != OutcomeRetrying {
			t.Fatalf("config backoff res=%+v err=%v", res, err)
		}
		_, delays, _, _ = reserved.releaseState()
		if len(delays) != 1 || delays[0] != 7*time.Second {
			t.Fatalf("config backoff delays = %v", delays)
		}
	})

	t.Run("timeout priority WorkerOptions over JobOptions over Config", func(t *testing.T) {
		cfg := coreBaseConfig("core_wopts_timeout_config")
		cfg.Timeout = 20 * time.Millisecond
		cfg.Backoff = time.Second
		res, err, _ := executeTuned(t, cfg.Driver, cfg, nil, coreTunedJob{Slow: true}, 1)
		if err != nil || res.Outcome != OutcomeRetrying || !errors.Is(res.Err, context.DeadlineExceeded) {
			t.Fatalf("config timeout res=%+v err=%v", res, err)
		}

		cfg = coreBaseConfig("core_wopts_timeout_job")
		cfg.Timeout = time.Hour
		cfg.Backoff = time.Second
		res, err, _ = executeTuned(t, cfg.Driver, cfg, nil, coreTunedJob{Slow: true, TimeoutMS: 20}, 1)
		if err != nil || res.Outcome != OutcomeRetrying || !errors.Is(res.Err, context.DeadlineExceeded) {
			t.Fatalf("job timeout res=%+v err=%v", res, err)
		}

		cfg = coreBaseConfig("core_wopts_timeout_worker")
		cfg.Timeout = time.Hour
		cfg.Backoff = time.Second
		opts := WorkerOptions{Timeout: 20 * time.Millisecond}
		res, err, _ = executeTuned(t, cfg.Driver, cfg, &opts, coreTunedJob{Slow: true, TimeoutMS: 60000}, 1)
		if err != nil || res.Outcome != OutcomeRetrying || !errors.Is(res.Err, context.DeadlineExceeded) {
			t.Fatalf("worker timeout res=%+v err=%v", res, err)
		}
	})

	t.Run("poll interval override only affects that worker", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var calls atomic.Int32
		drv := &workerFakeDriver{}
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			if calls.Add(1) >= 2 {
				cancel()
			}
			return nil, nil
		}
		cfg := coreBaseConfig("core_wopts_poll")
		cfg.PollInterval = time.Hour
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		base := q.Worker()
		worker, err := base.WithOptions(WorkerOptions{PollInterval: 5 * time.Millisecond})
		if err != nil {
			t.Fatalf("WithOptions: %v", err)
		}

		done := make(chan error, 1)
		go func() { done <- worker.Run(ctx) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not exit; PollInterval override was not applied")
		}
		if base.opts.PollInterval != 0 {
			t.Fatalf("base worker mutated: %+v", base.opts)
		}
		if calls.Load() < 2 {
			t.Fatalf("reserve calls = %d, want >= 2", calls.Load())
		}
	})

	t.Run("two workers keep independent attempts and timeout options", func(t *testing.T) {
		cfg := coreBaseConfig("core_wopts_independent")
		cfg.MaxAttempts = 3
		cfg.Backoff = time.Second

		reserved := []*workerFakeReserved{
			{queue: "default", payload: workerTestPayload(t, "id-a", "coreTunedJob", coreTunedJob{Fail: true, Tries: 4}), attempts: 2, deleteResult: true, releaseResult: true},
			{queue: "default", payload: workerTestPayload(t, "id-b", "coreTunedJob", coreTunedJob{Fail: true, Tries: 4}), attempts: 2, deleteResult: true, releaseResult: true},
			{queue: "default", payload: workerTestPayload(t, "id-c", "coreTunedJob", coreTunedJob{Fail: true, Tries: 4}), attempts: 2, deleteResult: true, releaseResult: true},
		}
		var idx int
		var mu sync.Mutex
		drv := &workerFakeDriver{}
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			mu.Lock()
			defer mu.Unlock()
			if idx >= len(reserved) {
				return nil, nil
			}
			r := reserved[idx]
			idx++
			return r, nil
		}
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		workerA, err := q.Worker().WithOptions(WorkerOptions{MaxAttempts: 5})
		if err != nil {
			t.Fatalf("WithOptions A: %v", err)
		}
		workerB, err := q.Worker().WithOptions(WorkerOptions{MaxAttempts: 2})
		if err != nil {
			t.Fatalf("WithOptions B: %v", err)
		}

		resA, err := workerA.Work(ctx)
		if err != nil || resA.Outcome != OutcomeRetrying {
			t.Fatalf("worker A res=%+v err=%v", resA, err)
		}
		resB, err := workerB.Work(ctx)
		if err != nil || resB.Outcome != OutcomeFailed {
			t.Fatalf("worker B res=%+v err=%v", resB, err)
		}
		resBase, err := q.Worker().Work(ctx)
		if err != nil || resBase.Outcome != OutcomeRetrying {
			t.Fatalf("base worker res=%+v err=%v", resBase, err)
		}
	})
}

func TestWorkerRun(t *testing.T) {
	t.Run("polls until canceled and exits nil", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		calls := make(chan struct{}, 10)
		drv := &workerFakeDriver{}
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			select {
			case calls <- struct{}{}:
			default:
			}
			return nil, nil
		}
		cfg := coreBaseConfig("core_wrun_poll")
		cfg.PollInterval = 5 * time.Millisecond
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})

		done := make(chan error, 1)
		go func() { done <- q.Worker().Run(ctx) }()

		for i := range 2 {
			select {
			case <-calls:
			case <-time.After(time.Second):
				t.Fatalf("timed out waiting for reserve call %d", i+1)
			}
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after cancel")
		}
		reserveCalls := drv.calls()
		if len(reserveCalls) < 2 {
			t.Fatalf("reserve calls = %d, want >= 2", len(reserveCalls))
		}
		for _, call := range reserveCalls {
			if len(call) != 1 || call[0] != "default" {
				t.Fatalf("reserve queues = %v", call)
			}
		}
	})

	t.Run("logs reserve errors and retries", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		sentinel := errors.New("reserve boom")
		second := make(chan struct{}, 1)
		var calls atomic.Int32
		drv := &workerFakeDriver{}
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			n := calls.Add(1)
			if n == 1 {
				return nil, sentinel
			}
			select {
			case second <- struct{}{}:
			default:
			}
			return nil, nil
		}
		cfg := coreBaseConfig("core_wrun_reserve_err")
		cfg.PollInterval = 5 * time.Millisecond
		q := newWorkerQueue(t, drv, cfg, logger, coreTunedJob{})

		done := make(chan error, 1)
		go func() { done <- q.Worker().Run(ctx) }()
		select {
		case <-second:
		case <-time.After(time.Second):
			t.Fatal("worker did not retry after reserve error")
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after cancel")
		}
		if calls.Load() < 2 {
			t.Fatalf("reserve calls = %d, want >= 2", calls.Load())
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue worker reserve failed")
		if rec == nil {
			t.Fatalf("missing reserve warning log: %s", buf.String())
		}
		if rec["level"] != "WARN" || rec["component"] != "queue" {
			t.Fatalf("reserve log = %v", rec)
		}
		if errString, _ := rec["err"].(string); !strings.Contains(errString, "reserve boom") {
			t.Fatalf("reserve log err = %v", rec["err"])
		}
	})

	t.Run("processes multiple jobs then exits on cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		reserved := []*workerFakeReserved{
			{queue: "default", payload: workerTestPayload(t, "id-1", "coreTunedJob", coreTunedJob{}), attempts: 1, deleteResult: true},
			{queue: "default", payload: workerTestPayload(t, "id-2", "coreTunedJob", coreTunedJob{}), attempts: 1, deleteResult: true},
			{queue: "default", payload: workerTestPayload(t, "id-3", "coreTunedJob", coreTunedJob{}), attempts: 1, deleteResult: true},
		}
		empty := make(chan struct{}, 1)
		var mu sync.Mutex
		var idx int
		drv := &workerFakeDriver{}
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			mu.Lock()
			if idx < len(reserved) {
				r := reserved[idx]
				idx++
				mu.Unlock()
				return r, nil
			}
			mu.Unlock()
			select {
			case empty <- struct{}{}:
			default:
			}
			return nil, nil
		}
		cfg := coreBaseConfig("core_wrun_multi")
		cfg.PollInterval = 5 * time.Millisecond
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})

		done := make(chan error, 1)
		go func() { done <- q.Worker().Run(ctx) }()
		select {
		case <-empty:
		case <-time.After(time.Second):
			t.Fatal("worker did not finish queued jobs")
		}
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after cancel")
		}
		for i, r := range reserved {
			if calls, _, _ := r.deleteState(); calls != 1 {
				t.Fatalf("job %d delete calls = %d, want 1", i, calls)
			}
		}
	})

	t.Run("settles current job then exits when canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		started := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseJob := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseJob)
		key := registerWorkerHook(t, func(ctx context.Context) error {
			close(started)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		})
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-cancel", "coreHookJob", coreHookJob{Key: key}),
			attempts:     1,
			deleteResult: true,
		}
		var reserveCalls atomic.Int32
		drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			if reserveCalls.Add(1) > 1 {
				t.Error("worker reserved a new job after cancellation")
				return nil, nil
			}
			return reserved, nil
		}}
		cfg := coreBaseConfig("core_wrun_cancel_job")
		cfg.MaxAttempts = 3
		cfg.Backoff = time.Second
		cfg.PollInterval = 5 * time.Millisecond
		q := newWorkerQueue(t, drv, cfg, nil, coreHookJob{})

		done := make(chan error, 1)
		go func() { done <- q.Worker().Run(ctx) }()
		<-started
		cancel()
		select {
		case err := <-done:
			t.Fatalf("Run exited before in-flight job completed: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
		releaseJob()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after cancel and job completion")
		}
		deleteCalls, deleteErrs, _ := reserved.deleteState()
		if deleteCalls != 1 || len(deleteErrs) != 1 || deleteErrs[0] != nil {
			t.Fatalf("delete calls=%d ctxErrs=%v", deleteCalls, deleteErrs)
		}
		if calls := reserveCalls.Load(); calls != 1 {
			t.Fatalf("reserve calls = %d, want 1", calls)
		}
	})
}

func TestWorkerCancellation(t *testing.T) {
	t.Run("job context ignores worker cancellation and Release settle keeps values", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseJob := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseJob)
		jobErr := errors.New("job failed after worker cancel")
		var handlerCtxErr error
		var handlerValue any
		key := registerWorkerHook(t, func(ctx context.Context) error {
			close(started)
			<-release
			handlerCtxErr = ctx.Err()
			handlerValue = ctx.Value(workerTestCtxKey{})
			return jobErr
		})

		var observedValue any
		reserved := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-cancel-release", "coreHookJob", coreHookJob{Key: key}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
			onRelease: func(ctx context.Context) {
				observedValue = ctx.Value(workerTestCtxKey{})
			},
		}
		cfg := coreBaseConfig("core_wcancel_release")
		cfg.MaxAttempts = 3
		cfg.Backoff = 2 * time.Second
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreHookJob{})
		w := q.Worker()

		parent := context.WithValue(context.Background(), workerTestCtxKey{}, "keep")
		ctx, cancel := context.WithCancel(parent)
		done := make(chan struct {
			res Result
			err error
		}, 1)
		go func() {
			res, err := w.Work(ctx)
			done <- struct {
				res Result
				err error
			}{res: res, err: err}
		}()
		<-started
		cancel()
		select {
		case out := <-done:
			t.Fatalf("Work returned before handler completed: %+v", out)
		case <-time.After(50 * time.Millisecond):
		}
		releaseJob()
		out := <-done
		if out.err != nil {
			t.Fatalf("Work: %v", out.err)
		}
		if out.res.Outcome != OutcomeRetrying || !errors.Is(out.res.Err, jobErr) {
			t.Fatalf("res = %+v", out.res)
		}
		if handlerCtxErr != nil || handlerValue != "keep" {
			t.Fatalf("handler ctx err=%v value=%v, want nil/keep", handlerCtxErr, handlerValue)
		}
		releaseCalls, delays, ctxErrs, values := reserved.releaseState()
		if releaseCalls != 1 || len(delays) != 1 || delays[0] != 2*time.Second {
			t.Fatalf("release calls=%d delays=%v", releaseCalls, delays)
		}
		if len(ctxErrs) != 1 || ctxErrs[0] != nil {
			t.Fatalf("release ctx errors = %v", ctxErrs)
		}
		if len(values) != 1 || values[0] != "keep" || observedValue != "keep" {
			t.Fatalf("release ctx value = %v observed=%v", values, observedValue)
		}
	})

	t.Run("Delete settle context ignores cancellation during settle", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.WithValue(context.Background(), workerTestCtxKey{}, "keep-delete"))
		defer cancel()

		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-cancel-delete", "coreTunedJob", coreTunedJob{}),
			attempts:     1,
			deleteResult: true,
			onDelete: func(context.Context) {
				cancel()
			},
		}
		cfg := coreBaseConfig("core_wcancel_delete")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreTunedJob{})
		res, err := q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Outcome != OutcomeSucceeded {
			t.Fatalf("res = %+v", res)
		}
		deleteCalls, deleteErrs, values := reserved.deleteState()
		if deleteCalls != 1 {
			t.Fatalf("delete calls = %d", deleteCalls)
		}
		if len(deleteErrs) != 1 || deleteErrs[0] != nil {
			t.Fatalf("delete ctx errors = %v", deleteErrs)
		}
		if len(values) != 1 || values[0] != "keep-delete" {
			t.Fatalf("delete ctx values = %v", values)
		}
	})

	t.Run("Release settle context ignores cancellation during settle", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.WithValue(context.Background(), workerTestCtxKey{}, "keep-release"))
		defer cancel()

		reserved := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-cancel-release-2", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
			onRelease: func(context.Context) {
				cancel()
			},
		}
		cfg := coreBaseConfig("core_wcancel_release_2")
		cfg.MaxAttempts = 3
		cfg.Backoff = time.Second
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreTunedJob{})
		res, err := q.Worker().Work(ctx)
		if err != nil {
			t.Fatalf("Work: %v", err)
		}
		if res.Outcome != OutcomeRetrying {
			t.Fatalf("res = %+v", res)
		}
		releaseCalls, _, ctxErrs, values := reserved.releaseState()
		if releaseCalls != 1 || len(ctxErrs) != 1 || ctxErrs[0] != nil {
			t.Fatalf("release calls=%d ctxErrs=%v", releaseCalls, ctxErrs)
		}
		if len(values) != 1 || values[0] != "keep-release" {
			t.Fatalf("release ctx values = %v", values)
		}
	})

	t.Run("Run logs settle errors returned by Work", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		sentinel := errors.New("delete settle boom")
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-run-settle-err", "coreTunedJob", coreTunedJob{}),
			attempts:     1,
			deleteResult: true,
			deleteErr:    sentinel,
		}
		var calls atomic.Int32
		drv := &workerFakeDriver{}
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			if calls.Add(1) == 1 {
				return reserved, nil
			}
			cancel()
			return nil, nil
		}
		cfg := coreBaseConfig("core_wcancel_run_settle")
		cfg.PollInterval = 5 * time.Millisecond
		q := newWorkerQueue(t, drv, cfg, logger, coreTunedJob{})

		done := make(chan error, 1)
		go func() { done <- q.Worker().Run(ctx) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Run did not exit")
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue job settle failed")
		if rec == nil {
			t.Fatalf("missing settle error log: %s", buf.String())
		}
		if rec["level"] != "ERROR" || rec["component"] != "queue" || rec["phase"] != "settle" {
			t.Fatalf("settle log = %v", rec)
		}
		if errString, _ := rec["err"].(string); !strings.Contains(errString, "delete settle boom") {
			t.Fatalf("settle log err = %v", rec["err"])
		}
	})
}

func TestWorkerGracefulShutdown(t *testing.T) {
	t.Run("cancel waits for in-flight job and stops reserving", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseJob := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseJob)
		handlerDone := make(chan struct{})
		handlerCtxErr := make(chan error, 1)
		key := registerWorkerHook(t, func(ctx context.Context) error {
			close(started)
			defer close(handlerDone)
			select {
			case <-ctx.Done():
				handlerCtxErr <- ctx.Err()
				return ctx.Err()
			case <-release:
			}
			handlerCtxErr <- ctx.Err()
			return nil
		})
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-graceful", "coreHookJob", coreHookJob{Key: key}),
			attempts:     1,
			deleteResult: true,
		}
		var reserveCalls atomic.Int32
		drv := &workerFakeDriver{}
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			if reserveCalls.Add(1) == 1 {
				return reserved, nil
			}
			return nil, nil
		}
		cfg := coreBaseConfig("core_graceful_shutdown")
		cfg.Timeout = 5 * time.Second
		cfg.PollInterval = 5 * time.Millisecond
		q := newWorkerQueue(t, drv, cfg, nil, coreHookJob{})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- q.Worker().Run(ctx) }()

		<-started
		cancel()
		select {
		case <-handlerDone:
			t.Fatal("worker cancellation canceled the in-flight job")
		case <-time.After(50 * time.Millisecond):
		}
		select {
		case err := <-done:
			t.Fatalf("Run returned before in-flight job settled: %v", err)
		default:
		}

		releaseJob()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Run did not exit after in-flight job completed")
		}
		if err := <-handlerCtxErr; err != nil {
			t.Fatalf("in-flight job ctx = %v, want nil", err)
		}
		if calls := reserveCalls.Load(); calls != 1 {
			t.Fatalf("reserve calls = %d, want 1 (no new reserve after cancel)", calls)
		}
		deleteCalls, deleteErrs, _ := reserved.deleteState()
		if deleteCalls != 1 || len(deleteErrs) != 1 || deleteErrs[0] != nil {
			t.Fatalf("delete calls=%d ctxErrs=%v", deleteCalls, deleteErrs)
		}
	})

	t.Run("job timeout still cancels handler and retries", func(t *testing.T) {
		started := make(chan struct{})
		key := registerWorkerHook(t, func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		})
		reserved := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-timeout", "coreHookJob", coreHookJob{Key: key}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
		}
		cfg := coreBaseConfig("core_graceful_timeout")
		cfg.MaxAttempts = 3
		cfg.Backoff = time.Second
		cfg.Timeout = 50 * time.Millisecond
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, nil, reserved, coreHookJob{})
		w := q.Worker()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan struct {
			res Result
			err error
		}, 1)
		go func() {
			res, err := w.Work(ctx)
			done <- struct {
				res Result
				err error
			}{res: res, err: err}
		}()
		<-started
		cancel()
		select {
		case out := <-done:
			if out.err != nil {
				t.Fatalf("Work: %v", out.err)
			}
			if out.res.Outcome != OutcomeRetrying || !errors.Is(out.res.Err, context.DeadlineExceeded) {
				t.Fatalf("res = %+v", out.res)
			}
		case <-time.After(time.Second):
			t.Fatal("job timeout did not cancel handler")
		}
		releaseCalls, _, ctxErrs, _ := reserved.releaseState()
		if releaseCalls != 1 || len(ctxErrs) != 1 || ctxErrs[0] != nil {
			t.Fatalf("release calls=%d ctxErrs=%v", releaseCalls, ctxErrs)
		}
	})
}

func TestLogging(t *testing.T) {
	newLogger := func(t *testing.T) (*slog.Logger, *bytes.Buffer) {
		t.Helper()
		var buf bytes.Buffer
		return slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
	}

	t.Run("success logs debug with task fields and no payload", func(t *testing.T) {
		logger, buf := newLogger(t)
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-log-ok", "coreSecretJob", coreSecretJob{Secret: "super-secret-payload"}),
			attempts:     1,
			deleteResult: true,
		}
		cfg := coreBaseConfig("core_log_success")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, logger, reserved, coreSecretJob{})
		res, err := q.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeSucceeded {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue job succeeded")
		if rec == nil {
			t.Fatalf("missing success log: %s", buf.String())
		}
		if rec["level"] != "DEBUG" || rec["component"] != "queue" || rec["job"] != "coreSecretJob" ||
			rec["id"] != "id-log-ok" || rec["queue"] != "default" ||
			rec["attempt"] != float64(1) || rec["attempts"] != float64(1) {
			t.Fatalf("success log = %v", rec)
		}
		if _, ok := rec["duration"]; !ok {
			t.Fatalf("success log missing duration: %v", rec)
		}
		if strings.Contains(buf.String(), "super-secret-payload") {
			t.Fatalf("logs leaked payload data: %s", buf.String())
		}
	})

	t.Run("handler logger carries task fields", func(t *testing.T) {
		logger, buf := newLogger(t)
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-log-handler", "coreLoggedJob", coreLoggedJob{}),
			attempts:     2,
			deleteResult: true,
		}
		cfg := coreBaseConfig("core_log_handler")
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, logger, reserved, coreLoggedJob{})
		if _, err := q.Worker().Work(context.Background()); err != nil {
			t.Fatalf("Work: %v", err)
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "job handler log")
		if rec == nil {
			t.Fatalf("missing handler log: %s", buf.String())
		}
		if rec["level"] != "INFO" || rec["component"] != "queue" || rec["job"] != "coreLoggedJob" ||
			rec["id"] != "id-log-handler" || rec["queue"] != "default" ||
			rec["attempt"] != float64(2) || rec["marker"] != "from-handle" {
			t.Fatalf("handler log = %v", rec)
		}
	})

	t.Run("retry logs warn with max attempts and retry delay", func(t *testing.T) {
		logger, buf := newLogger(t)
		cfg := coreBaseConfig("core_log_retry")
		cfg.MaxAttempts = 3
		cfg.Backoff = 10 * time.Second
		reserved := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-log-retry", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
		}
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, logger, reserved, coreTunedJob{})
		res, err := q.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeRetrying {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue job failed, retrying")
		if rec == nil {
			t.Fatalf("missing retry log: %s", buf.String())
		}
		if rec["level"] != "WARN" || rec["component"] != "queue" || rec["job"] != "coreTunedJob" ||
			rec["id"] != "id-log-retry" || rec["queue"] != "default" ||
			rec["attempt"] != float64(1) || rec["max_attempts"] != float64(3) {
			t.Fatalf("retry log = %v", rec)
		}
		if _, ok := rec["retry_in"]; !ok {
			t.Fatalf("retry log missing retry_in: %v", rec)
		}
		if errString, _ := rec["err"].(string); !strings.Contains(errString, "tuned failed") {
			t.Fatalf("retry log err = %v", rec["err"])
		}
	})

	t.Run("final failure logs error", func(t *testing.T) {
		logger, buf := newLogger(t)
		cfg := coreBaseConfig("core_log_final")
		cfg.MaxAttempts = 3
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-log-final", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:     3,
			deleteResult: true,
		}
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, logger, reserved, coreTunedJob{})
		res, err := q.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeFailed {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue job failed")
		if rec == nil {
			t.Fatalf("missing final error log: %s", buf.String())
		}
		if rec["level"] != "ERROR" || rec["component"] != "queue" || rec["job"] != "coreTunedJob" ||
			rec["id"] != "id-log-final" || rec["queue"] != "default" ||
			rec["attempt"] != float64(3) || rec["max_attempts"] != float64(3) {
			t.Fatalf("final log = %v", rec)
		}
		if errString, _ := rec["err"].(string); !strings.Contains(errString, "tuned failed") {
			t.Fatalf("final log err = %v", rec["err"])
		}
	})

	t.Run("panic logs an error and settle error logs error", func(t *testing.T) {
		logger, buf := newLogger(t)
		cfg := coreBaseConfig("core_log_panic")
		cfg.MaxAttempts = 3
		reserved := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-log-panic", "corePanicJob", corePanicJob{}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
		}
		q := newWorkerQueueWithReserved(t, cfg.Driver, cfg, logger, reserved, corePanicJob{})
		if _, err := q.Worker().Work(context.Background()); err != nil {
			t.Fatalf("Work panic job: %v", err)
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue job panicked")
		if rec == nil {
			t.Fatalf("missing panic log: %s", buf.String())
		}
		if rec["level"] != "ERROR" || rec["component"] != "queue" || rec["job"] != "corePanicJob" {
			t.Fatalf("panic log = %v", rec)
		}

		logger2, buf2 := newLogger(t)
		sentinel := errors.New("release settle boom")
		reserved2 := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-log-settle", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
			releaseErr:    sentinel,
		}
		cfg2 := coreBaseConfig("core_log_settle_err")
		cfg2.MaxAttempts = 3
		q2 := newWorkerQueueWithReserved(t, cfg2.Driver, cfg2, logger2, reserved2, coreTunedJob{})
		if _, err := q2.Worker().Work(context.Background()); !errors.Is(err, sentinel) {
			t.Fatalf("Work settle err = %v, want %v", err, sentinel)
		}
		records2 := parseLogRecords(t, buf2.Bytes())
		rec2 := findLogRecord(records2, "queue job settle failed")
		if rec2 == nil {
			t.Fatalf("missing settle error log: %s", buf2.String())
		}
		if rec2["level"] != "ERROR" || rec2["component"] != "queue" || rec2["phase"] != "settle" {
			t.Fatalf("settle log = %v", rec2)
		}
	})
}
