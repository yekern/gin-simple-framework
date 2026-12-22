package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/logging"
)

type corePlainJob struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (corePlainJob) Handle(context.Context) error { return nil }

type coreNamedJob struct{}

func (coreNamedJob) Handle(context.Context) error { return nil }
func (coreNamedJob) JobName() string              { return "core_named" }

type corePointerJob struct{}

func (*corePointerJob) Handle(context.Context) error { return nil }

type coreQueuedJob struct{}

func (coreQueuedJob) Handle(context.Context) error { return nil }
func (coreQueuedJob) JobOptions() Options {
	return Options{Queue: "jobq"}
}

type coreDeadLetterJob struct{}

func (coreDeadLetterJob) Handle(context.Context) error { return nil }
func (coreDeadLetterJob) JobOptions() Options {
	return Options{Queue: "failed"}
}

type coreNoHandleJob struct{}

type coreEmptyNameJob struct{}

func (coreEmptyNameJob) Handle(context.Context) error { return nil }
func (coreEmptyNameJob) JobName() string              { return "" }

type coreBlankNameJob struct{}

func (coreBlankNameJob) Handle(context.Context) error { return nil }
func (coreBlankNameJob) JobName() string              { return "   " }

type coreDupJobA struct{}

func (coreDupJobA) Handle(context.Context) error { return nil }
func (coreDupJobA) JobName() string              { return "core_dup" }

type coreDupJobB struct{}

func (coreDupJobB) Handle(context.Context) error { return nil }
func (coreDupJobB) JobName() string              { return "core_dup" }

type coreUnregisteredJob struct{}

func (coreUnregisteredJob) Handle(context.Context) error { return nil }

type coreBadJSONJob struct {
	Ch chan int
}

func (coreBadJSONJob) Handle(context.Context) error { return nil }

func coreBaseConfig(driver string) Config {
	return Config{
		Driver:          driver,
		Queue:           "default",
		RedisConnection: "default",
		DBConnection:    "default",
		DBTable:         "queue_jobs",
		MaxAttempts:     3,
		Timeout:         60 * time.Second,
		Backoff:         10 * time.Second,
		DLQ:             "failed",
		PollInterval:    time.Second,
	}
}

func deleteCoreDriver(name string) {
	driversMu.Lock()
	delete(drivers, normalizeDriverName(name))
	driversMu.Unlock()
}

func registerCoreDriver(t *testing.T, name string, factory DriverFactory) {
	t.Helper()
	if err := RegisterDriver(name, factory); err != nil {
		t.Fatalf("RegisterDriver(%q): %v", name, err)
	}
	t.Cleanup(func() { deleteCoreDriver(name) })
}

func newCoreQueue(t *testing.T, drv Driver, cfg Config, jobs ...any) *Queue {
	t.Helper()
	registerCoreDriver(t, cfg.Driver, func(DriverContext) (Driver, error) {
		return drv, nil
	})
	q, err := Open(cfg, Dependencies{}, jobs...)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return q
}

type corePushCall struct {
	queue   string
	id      string
	payload []byte
	delay   time.Duration
}

type recordingDriver struct {
	mu         sync.Mutex
	pushes     []corePushCall
	pushErr    error
	clearCalls []string
	clearCount int64
	clearErr   error
}

func (d *recordingDriver) Push(_ context.Context, queue, id string, payload []byte, delay time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pushErr != nil {
		return d.pushErr
	}
	d.pushes = append(d.pushes, corePushCall{
		queue:   queue,
		id:      id,
		payload: append([]byte(nil), payload...),
		delay:   delay,
	})
	return nil
}

func (d *recordingDriver) Reserve(context.Context, []string) (Reserved, error) {
	return nil, nil
}

func (d *recordingDriver) Clear(_ context.Context, queue string) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clearCalls = append(d.clearCalls, queue)
	if d.clearErr != nil {
		return 0, d.clearErr
	}
	return d.clearCount, nil
}

func (d *recordingDriver) snapshotPushes() []corePushCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]corePushCall(nil), d.pushes...)
}

type coreBulkCall struct {
	queue string
	items []PushItem
}

type recordingBulkDriver struct {
	base      *recordingDriver
	mu        sync.Mutex
	bulkCalls []coreBulkCall
	bulkErr   error
}

func (d *recordingBulkDriver) Push(ctx context.Context, queue, id string, payload []byte, delay time.Duration) error {
	return d.base.Push(ctx, queue, id, payload, delay)
}

func (d *recordingBulkDriver) Reserve(context.Context, []string) (Reserved, error) {
	return nil, nil
}

func (d *recordingBulkDriver) Clear(ctx context.Context, queue string) (int64, error) {
	return d.base.Clear(ctx, queue)
}

func (d *recordingBulkDriver) PushBulk(_ context.Context, queue string, items []PushItem) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.bulkErr != nil {
		return d.bulkErr
	}
	copied := make([]PushItem, len(items))
	for i, item := range items {
		copied[i] = PushItem{
			ID:      item.ID,
			Payload: append([]byte(nil), item.Payload...),
			Delay:   item.Delay,
		}
	}
	d.bulkCalls = append(d.bulkCalls, coreBulkCall{queue: queue, items: copied})
	return nil
}

func (d *recordingBulkDriver) snapshotBulkCalls() []coreBulkCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]coreBulkCall(nil), d.bulkCalls...)
}

type sizerDriver struct {
	*recordingDriver
	sizes    Sizes
	sizesErr error
}

func (d *sizerDriver) Sizes(context.Context, string) (Sizes, error) {
	return d.sizes, d.sizesErr
}

func decodeCoreEnvelope(t *testing.T, payload []byte) Envelope {
	t.Helper()
	var env Envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	return env
}

var coreIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestOpen(t *testing.T) {
	t.Run("rejects invalid config values and aggregates errors", func(t *testing.T) {
		name := "core_open_invalid"
		called := false
		registerCoreDriver(t, name, func(DriverContext) (Driver, error) {
			called = true
			return &recordingDriver{}, nil
		})

		cfg := coreBaseConfig(name)
		cfg.Queue = "same"
		cfg.DLQ = "same"
		cfg.MaxAttempts = 0
		cfg.Timeout = 0
		cfg.Backoff = -time.Second
		cfg.PollInterval = 0
		cfg.DBTable = "bad-name"

		_, err := Open(cfg, Dependencies{})
		assertErrorContains(t, err,
			"QUEUE_MAX_ATTEMPTS",
			"QUEUE_TIMEOUT",
			"QUEUE_BACKOFF",
			"QUEUE_POLL_INTERVAL",
			"QUEUE_DB_TABLE",
			"QUEUE_DLQ",
		)
		if called {
			t.Fatal("driver factory should not run when config is invalid")
		}
	})

	t.Run("validates DB table name", func(t *testing.T) {
		name := "core_open_table"
		registerCoreDriver(t, name, func(DriverContext) (Driver, error) {
			return &recordingDriver{}, nil
		})

		for _, table := range []string{"", "1jobs", "bad-name", "bad name", "jobs;drop", "jobs.table"} {
			cfg := coreBaseConfig(name)
			cfg.DBTable = table
			_, err := Open(cfg, Dependencies{})
			assertErrorContains(t, err, "QUEUE_DB_TABLE")
		}

		for _, table := range []string{"queue_jobs", "_jobs_2", "Jobs123"} {
			cfg := coreBaseConfig(name)
			cfg.DBTable = table
			if _, err := Open(cfg, Dependencies{}); err != nil {
				t.Fatalf("table %q rejected: %v", table, err)
			}
		}
	})

	t.Run("rejects empty and unknown driver", func(t *testing.T) {
		cfg := coreBaseConfig("")
		_, err := Open(cfg, Dependencies{})
		assertErrorContains(t, err, "QUEUE_DRIVER")

		cfg = coreBaseConfig("core_open_missing")
		_, err = Open(cfg, Dependencies{})
		assertErrorContains(t, err, "QUEUE_DRIVER", "core_open_missing", "not registered")
	})

	t.Run("normalizes queue and passes dependencies to driver factory", func(t *testing.T) {
		env := queueTestEnv(t, map[string]string{"QUEUE_CUSTOM_FLAG": "yes"})
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))

		var got DriverContext
		drv := &recordingDriver{}
		registerCoreDriver(t, "core_open_context", func(dc DriverContext) (Driver, error) {
			got = dc
			return drv, nil
		})

		cfg := coreBaseConfig("  CORE_OPEN_CONTEXT  ")
		cfg.Queue = "   "
		q, err := Open(cfg, Dependencies{Env: env, Logger: logger}, corePlainJob{})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if got.Config.Driver != "core_open_context" {
			t.Fatalf("factory Config.Driver = %q", got.Config.Driver)
		}
		if got.Config.Queue != "default" {
			t.Fatalf("factory Config.Queue = %q, want default", got.Config.Queue)
		}
		if got.Env != env || got.Logger != logger {
			t.Fatalf("factory dependencies not preserved: Env=%p Logger=%p", got.Env, got.Logger)
		}
		if got.Redis != nil || got.DB != nil {
			t.Fatalf("expected nil Redis/DB, got %v / %v", got.Redis, got.DB)
		}
		if got.Env.String("QUEUE_CUSTOM_FLAG", "") != "yes" {
			t.Fatal("factory Env did not expose environment values")
		}
		if q.DLQ() != "failed" {
			t.Fatalf("DLQ() = %q", q.DLQ())
		}

		if _, err := q.Dispatch(context.Background(), corePlainJob{}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		pushes := drv.snapshotPushes()
		if len(pushes) != 1 || pushes[0].queue != "default" {
			t.Fatalf("pushes = %+v", pushes)
		}

		var nilLoggerCtx DriverContext
		registerCoreDriver(t, "core_open_nil_logger", func(dc DriverContext) (Driver, error) {
			nilLoggerCtx = dc
			return &recordingDriver{}, nil
		})
		cfg = coreBaseConfig("core_open_nil_logger")
		if _, err := Open(cfg, Dependencies{}); err != nil {
			t.Fatalf("Open with nil logger: %v", err)
		}
		if nilLoggerCtx.Logger == nil {
			t.Fatal("nil logger should default to slog.Default")
		}
	})

	t.Run("wraps factory errors and rejects nil driver", func(t *testing.T) {
		sentinel := errors.New("factory boom")
		registerCoreDriver(t, "core_open_factory_err", func(DriverContext) (Driver, error) {
			return nil, sentinel
		})
		_, err := Open(coreBaseConfig("core_open_factory_err"), Dependencies{})
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want wrapped %v", err, sentinel)
		}
		assertErrorContains(t, err, "core_open_factory_err")

		registerCoreDriver(t, "core_open_nil_driver", func(DriverContext) (Driver, error) {
			return nil, nil
		})
		_, err = Open(coreBaseConfig("core_open_nil_driver"), Dependencies{})
		assertErrorContains(t, err, "nil driver", "core_open_nil_driver")
	})

	t.Run("rejects job options targeting DLQ unless disabled", func(t *testing.T) {
		name := "core_open_dlq_job"
		registerCoreDriver(t, name, func(DriverContext) (Driver, error) {
			return &recordingDriver{}, nil
		})

		cfg := coreBaseConfig(name)
		_, err := Open(cfg, Dependencies{}, coreDeadLetterJob{})
		assertErrorContains(t, err, "QUEUE_DLQ", "coreDeadLetterJob")

		cfg.DLQ = ""
		q, err := Open(cfg, Dependencies{}, coreDeadLetterJob{})
		if err != nil {
			t.Fatalf("Open with disabled DLQ: %v", err)
		}
		if q.DLQ() != "" {
			t.Fatalf("DLQ() = %q, want empty", q.DLQ())
		}
	})
}

func TestDriverRegistry(t *testing.T) {
	t.Run("registers custom driver and selects it from env", func(t *testing.T) {
		env := queueTestEnv(t, map[string]string{
			"QUEUE_DRIVER":     "CORE_REG_DRIVER",
			"QUEUE_CUSTOM_KEY": "value",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}

		drv := &recordingDriver{}
		calls := 0
		var got DriverContext
		registerCoreDriver(t, cfg.Driver, func(dc DriverContext) (Driver, error) {
			calls++
			got = dc
			return drv, nil
		})

		q, err := Open(cfg, Dependencies{Env: env}, corePlainJob{})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if calls != 1 {
			t.Fatalf("factory calls = %d, want 1", calls)
		}
		if got.Env == nil || got.Env.String("QUEUE_CUSTOM_KEY", "") != "value" {
			t.Fatal("factory did not receive Env")
		}
		if got.Logger == nil {
			t.Fatal("factory did not receive a logger")
		}
		if got.Config.Queue != "default" || got.Config.Driver != "core_reg_driver" {
			t.Fatalf("factory Config = %+v", got.Config)
		}
		if _, err := q.Dispatch(context.Background(), corePlainJob{}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if len(drv.snapshotPushes()) != 1 {
			t.Fatal("selected driver did not receive push")
		}
	})

	t.Run("rejects invalid names and nil factories", func(t *testing.T) {
		cases := []string{"", "   ", "bad-name", "bad name", "bad.name", "bad/name", "bad:name", "中文"}
		for _, name := range cases {
			if err := RegisterDriver(name, func(DriverContext) (Driver, error) {
				return &recordingDriver{}, nil
			}); err == nil {
				t.Fatalf("RegisterDriver(%q) succeeded, want error", name)
			}
		}

		validName := "core_reg_nil_factory"
		t.Cleanup(func() { deleteCoreDriver(validName) })
		if err := RegisterDriver(validName, nil); err == nil {
			t.Fatal("RegisterDriver with nil factory succeeded")
		}
		if _, ok := lookupDriver(validName); ok {
			t.Fatal("failed registration left driver registered")
		}
	})

	t.Run("matches names case-insensitively and rejects duplicates", func(t *testing.T) {
		name := "core_reg_mixed"
		t.Cleanup(func() { deleteCoreDriver(name) })
		factory := func(DriverContext) (Driver, error) { return &recordingDriver{}, nil }
		if err := RegisterDriver("Core_Mixed", factory); err != nil {
			t.Fatalf("RegisterDriver mixed case: %v", err)
		}
		assertErrorContains(t, RegisterDriver("core_mixed", factory), "already registered")
		assertErrorContains(t, RegisterDriver("CORE_MIXED", factory), "already registered")

		cfg := coreBaseConfig("CORE_MIXED")
		if _, err := Open(cfg, Dependencies{}); err != nil {
			t.Fatalf("Open uppercase driver: %v", err)
		}
	})

	t.Run("reserves built-in driver names", func(t *testing.T) {
		for _, name := range []string{"redis", "database", "Redis", " DATABASE "} {
			err := RegisterDriver(name, func(DriverContext) (Driver, error) {
				return &recordingDriver{}, nil
			})
			assertErrorContains(t, err, "built in")
		}
	})

	t.Run("reports unregistered driver name", func(t *testing.T) {
		_, err := Open(coreBaseConfig("core_reg_missing"), Dependencies{})
		assertErrorContains(t, err, "core_reg_missing", "not registered")
	})

	t.Run("concurrent registration is safe", func(t *testing.T) {
		const count = 40
		names := make([]string, count)
		for i := range names {
			names[i] = fmt.Sprintf("core_reg_conc_%d", i)
		}
		t.Cleanup(func() {
			for _, name := range names {
				deleteCoreDriver(name)
			}
		})

		var wg sync.WaitGroup
		errs := make(chan error, count)
		for i := 0; i < count; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs <- RegisterDriver(names[i], func(DriverContext) (Driver, error) {
					return &recordingDriver{}, nil
				})
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent RegisterDriver: %v", err)
			}
		}
		for _, name := range names {
			if _, ok := lookupDriver(name); !ok {
				t.Fatalf("driver %q missing after concurrent registration", name)
			}
		}

		const attempts = 20
		duplicate := "core_reg_conc_dup"
		t.Cleanup(func() { deleteCoreDriver(duplicate) })
		var successes atomic.Int32
		var dupWG sync.WaitGroup
		dupErrs := make(chan error, attempts)
		for range attempts {
			dupWG.Add(1)
			go func() {
				defer dupWG.Done()
				err := RegisterDriver(duplicate, func(DriverContext) (Driver, error) {
					return &recordingDriver{}, nil
				})
				if err == nil {
					successes.Add(1)
					return
				}
				dupErrs <- err
			}()
		}
		dupWG.Wait()
		close(dupErrs)
		if got := successes.Load(); got != 1 {
			t.Fatalf("duplicate registrations succeeded %d times, want 1", got)
		}
		for err := range dupErrs {
			assertErrorContains(t, err, "already registered")
		}
	})
}

func TestJobs(t *testing.T) {
	t.Run("registers values and pointers by struct type", func(t *testing.T) {
		drv := &recordingDriver{}
		q := newCoreQueue(t, drv, coreBaseConfig("core_jobs_value"), corePlainJob{})
		if _, err := q.Dispatch(context.Background(), corePlainJob{Name: "alice", Count: 2}); err != nil {
			t.Fatalf("Dispatch value: %v", err)
		}
		if _, err := q.Dispatch(context.Background(), &corePlainJob{Name: "bob"}); err != nil {
			t.Fatalf("Dispatch pointer: %v", err)
		}
		pushes := drv.snapshotPushes()
		if len(pushes) != 2 {
			t.Fatalf("pushes = %d, want 2", len(pushes))
		}
		for _, push := range pushes {
			if env := decodeCoreEnvelope(t, push.payload); env.Job != "corePlainJob" {
				t.Fatalf("envelope job = %q, want corePlainJob", env.Job)
			}
		}

		drvPtr := &recordingDriver{}
		q2 := newCoreQueue(t, drvPtr, coreBaseConfig("core_jobs_pointer"), &corePlainJob{})
		if _, err := q2.Dispatch(context.Background(), corePlainJob{}); err != nil {
			t.Fatalf("Dispatch after pointer registration: %v", err)
		}
		if env := decodeCoreEnvelope(t, drvPtr.snapshotPushes()[0].payload); env.Job != "corePlainJob" {
			t.Fatalf("envelope job = %q", env.Job)
		}

		drvNil := &recordingDriver{}
		q3 := newCoreQueue(t, drvNil, coreBaseConfig("core_jobs_nil_pointer"), (*corePlainJob)(nil))
		if _, err := q3.Dispatch(context.Background(), corePlainJob{}); err != nil {
			t.Fatalf("Dispatch after nil pointer registration: %v", err)
		}
	})

	t.Run("accepts pointer receiver handlers for values and pointers", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			job  any
		}{
			{name: "core_jobs_ptrrecv_value", job: corePointerJob{}},
			{name: "core_jobs_ptrrecv_pointer", job: &corePointerJob{}},
		} {
			drv := &recordingDriver{}
			q := newCoreQueue(t, drv, coreBaseConfig(tc.name), tc.job)
			if _, err := q.Dispatch(context.Background(), corePointerJob{}); err != nil {
				t.Fatalf("%s Dispatch: %v", tc.name, err)
			}
			if env := decodeCoreEnvelope(t, drv.snapshotPushes()[0].payload); env.Job != "corePointerJob" {
				t.Fatalf("%s envelope job = %q", tc.name, env.Job)
			}
		}
	})

	t.Run("uses JobName override", func(t *testing.T) {
		drv := &recordingDriver{}
		q := newCoreQueue(t, drv, coreBaseConfig("core_jobs_named"), coreNamedJob{})
		if _, err := q.Dispatch(context.Background(), coreNamedJob{}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if env := decodeCoreEnvelope(t, drv.snapshotPushes()[0].payload); env.Job != "core_named" {
			t.Fatalf("envelope job = %q, want core_named", env.Job)
		}
	})

	t.Run("aggregates config and job errors in one Open call", func(t *testing.T) {
		name := "core_jobs_aggregate"
		called := false
		registerCoreDriver(t, name, func(DriverContext) (Driver, error) {
			called = true
			return &recordingDriver{}, nil
		})
		cfg := coreBaseConfig(name)
		cfg.MaxAttempts = 0

		_, err := Open(cfg, Dependencies{},
			coreNoHandleJob{},
			42,
			nil,
			coreEmptyNameJob{},
			coreBlankNameJob{},
			coreDupJobA{},
			coreDupJobB{},
		)
		assertErrorContains(t, err,
			"QUEUE_MAX_ATTEMPTS",
			"coreNoHandleJob",
			"must implement Handle",
			"int",
			"job must not be nil",
			"empty name",
			"core_dup",
			"duplicate job name",
		)
		if called {
			t.Fatal("factory should not run when jobs are invalid")
		}
	})

	t.Run("rejects empty names and non-struct jobs", func(t *testing.T) {
		name := "core_jobs_invalid"
		registerCoreDriver(t, name, func(DriverContext) (Driver, error) {
			return &recordingDriver{}, nil
		})
		cfg := coreBaseConfig(name)

		for _, job := range []any{coreEmptyNameJob{}, coreBlankNameJob{}} {
			_, err := Open(cfg, Dependencies{}, job)
			assertErrorContains(t, err, "empty name")
		}
		for _, job := range []any{42, "job", []int{1}, map[string]string{}, func() {}} {
			_, err := Open(cfg, Dependencies{}, job)
			assertErrorContains(t, err, "struct or pointer to struct")
		}
	})

	t.Run("rejects duplicate names including same type twice", func(t *testing.T) {
		name := "core_jobs_duplicate"
		registerCoreDriver(t, name, func(DriverContext) (Driver, error) {
			return &recordingDriver{}, nil
		})
		cfg := coreBaseConfig(name)

		_, err := Open(cfg, Dependencies{}, coreDupJobA{}, coreDupJobB{})
		assertErrorContains(t, err, "duplicate job name", "core_dup")

		_, err = Open(cfg, Dependencies{}, corePlainJob{}, corePlainJob{})
		assertErrorContains(t, err, "duplicate job name", "corePlainJob")
	})

	t.Run("rejects job options queue equal to DLQ", func(t *testing.T) {
		name := "core_jobs_dlq"
		registerCoreDriver(t, name, func(DriverContext) (Driver, error) {
			return &recordingDriver{}, nil
		})
		_, err := Open(coreBaseConfig(name), Dependencies{}, coreDeadLetterJob{})
		assertErrorContains(t, err, "QUEUE_DLQ", "coreDeadLetterJob")
	})
}

func TestDispatch(t *testing.T) {
	ctx := context.Background()

	t.Run("encodes envelope and returns a 32 char hex id", func(t *testing.T) {
		drv := &recordingDriver{}
		q := newCoreQueue(t, drv, coreBaseConfig("core_dispatch_basic"), corePlainJob{})

		before := time.Now().UnixMilli()
		id, err := q.Dispatch(ctx, corePlainJob{Name: "alice", Count: 3})
		after := time.Now().UnixMilli()
		if err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if !coreIDPattern.MatchString(id) {
			t.Fatalf("id = %q, want 32 lowercase hex chars", id)
		}

		pushes := drv.snapshotPushes()
		if len(pushes) != 1 {
			t.Fatalf("pushes = %d, want 1", len(pushes))
		}
		push := pushes[0]
		if push.queue != "default" || push.id != id || push.delay != 0 {
			t.Fatalf("push = %+v", push)
		}

		var raw map[string]json.RawMessage
		if err := json.Unmarshal(push.payload, &raw); err != nil {
			t.Fatalf("unmarshal raw envelope: %v", err)
		}
		if len(raw) != 4 {
			t.Fatalf("envelope keys = %v, want id/job/data/dispatched_at", raw)
		}
		for _, key := range []string{"id", "job", "data", "dispatched_at"} {
			if _, ok := raw[key]; !ok {
				t.Fatalf("envelope missing key %q: %v", key, raw)
			}
		}

		env := decodeCoreEnvelope(t, push.payload)
		if env.ID != id {
			t.Fatalf("envelope ID = %q, want %q", env.ID, id)
		}
		if env.Job != "corePlainJob" {
			t.Fatalf("envelope Job = %q", env.Job)
		}
		if env.DispatchedAt < before || env.DispatchedAt > after {
			t.Fatalf("DispatchedAt = %d, want within [%d, %d]", env.DispatchedAt, before, after)
		}
		var data corePlainJob
		if err := json.Unmarshal(env.Data, &data); err != nil {
			t.Fatalf("unmarshal envelope data: %v", err)
		}
		if data != (corePlainJob{Name: "alice", Count: 3}) {
			t.Fatalf("envelope data = %+v", data)
		}
	})

	t.Run("generates unique ids", func(t *testing.T) {
		drv := &recordingDriver{}
		q := newCoreQueue(t, drv, coreBaseConfig("core_dispatch_ids"), corePlainJob{})
		seen := make(map[string]struct{}, 100)
		for i := range 100 {
			id, err := q.Dispatch(ctx, corePlainJob{Name: fmt.Sprintf("job-%d", i)})
			if err != nil {
				t.Fatalf("Dispatch: %v", err)
			}
			if !coreIDPattern.MatchString(id) {
				t.Fatalf("id = %q", id)
			}
			if _, dup := seen[id]; dup {
				t.Fatalf("duplicate id %q", id)
			}
			seen[id] = struct{}{}
		}
	})

	t.Run("resolves queue priority and returns copies", func(t *testing.T) {
		drv := &recordingDriver{}
		cfg := coreBaseConfig("core_dispatch_queue")
		cfg.Queue = "cfgq"
		q := newCoreQueue(t, drv, cfg, corePlainJob{}, coreQueuedJob{})

		if _, err := q.Dispatch(ctx, corePlainJob{}); err != nil {
			t.Fatalf("Dispatch plain: %v", err)
		}
		if _, err := q.Dispatch(ctx, coreQueuedJob{}); err != nil {
			t.Fatalf("Dispatch queued: %v", err)
		}

		qHigh := q.OnQueue("override")
		if qHigh == q {
			t.Fatal("OnQueue returned same pointer")
		}
		if _, err := qHigh.Dispatch(ctx, corePlainJob{}); err != nil {
			t.Fatalf("Dispatch high plain: %v", err)
		}
		if _, err := qHigh.Dispatch(ctx, coreQueuedJob{}); err != nil {
			t.Fatalf("Dispatch high queued: %v", err)
		}
		if _, err := q.Dispatch(ctx, corePlainJob{}); err != nil {
			t.Fatalf("Dispatch original: %v", err)
		}

		pushes := drv.snapshotPushes()
		wantQueues := []string{"cfgq", "jobq", "override", "override", "cfgq"}
		if len(pushes) != len(wantQueues) {
			t.Fatalf("pushes = %d, want %d", len(pushes), len(wantQueues))
		}
		for i, want := range wantQueues {
			if pushes[i].queue != want {
				t.Fatalf("push[%d].queue = %q, want %q", i, pushes[i].queue, want)
			}
		}
	})

	t.Run("delay returns a copy and is passed to driver", func(t *testing.T) {
		drv := &recordingDriver{}
		q := newCoreQueue(t, drv, coreBaseConfig("core_dispatch_delay"), corePlainJob{})

		qDelay := q.Delay(5 * time.Second)
		if qDelay == q {
			t.Fatal("Delay returned same pointer")
		}
		if _, err := qDelay.Dispatch(ctx, corePlainJob{}); err != nil {
			t.Fatalf("Dispatch delayed: %v", err)
		}
		if _, err := q.Dispatch(ctx, corePlainJob{}); err != nil {
			t.Fatalf("Dispatch original: %v", err)
		}
		chained := q.OnQueue("high").Delay(2 * time.Second)
		if _, err := chained.Dispatch(ctx, corePlainJob{}); err != nil {
			t.Fatalf("Dispatch chained: %v", err)
		}

		pushes := drv.snapshotPushes()
		if len(pushes) != 3 {
			t.Fatalf("pushes = %d, want 3", len(pushes))
		}
		if pushes[0].queue != "default" || pushes[0].delay != 5*time.Second {
			t.Fatalf("delayed push = %+v", pushes[0])
		}
		if pushes[1].delay != 0 {
			t.Fatalf("original push delay = %s, want 0", pushes[1].delay)
		}
		if pushes[2].queue != "high" || pushes[2].delay != 2*time.Second {
			t.Fatalf("chained push = %+v", pushes[2])
		}
	})

	t.Run("rejects unregistered, nil, non-struct, and unencodable jobs", func(t *testing.T) {
		drv := &recordingDriver{}
		q := newCoreQueue(t, drv, coreBaseConfig("core_dispatch_errors"), corePlainJob{}, coreBadJSONJob{})

		_, err := q.Dispatch(ctx, coreUnregisteredJob{})
		assertErrorContains(t, err, "coreUnregisteredJob", "not registered")

		_, err = q.Dispatch(ctx, nil)
		assertErrorContains(t, err, "must not be nil")

		_, err = q.Dispatch(ctx, 123)
		assertErrorContains(t, err, "struct")

		_, err = q.Dispatch(ctx, coreBadJSONJob{})
		assertErrorContains(t, err, "encode job", "coreBadJSONJob")

		if pushes := drv.snapshotPushes(); len(pushes) != 0 {
			t.Fatalf("pushes = %d, want 0", len(pushes))
		}
	})

	t.Run("propagates driver push errors", func(t *testing.T) {
		sentinel := errors.New("push boom")
		drv := &recordingDriver{pushErr: sentinel}
		q := newCoreQueue(t, drv, coreBaseConfig("core_dispatch_push_err"), corePlainJob{})

		id, err := q.Dispatch(ctx, corePlainJob{})
		if id != "" {
			t.Fatalf("id = %q, want empty", id)
		}
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want wrapped %v", err, sentinel)
		}
	})

	t.Run("rejects dispatch to dead-letter queue unless disabled", func(t *testing.T) {
		drv := &recordingDriver{}
		cfg := coreBaseConfig("core_dispatch_dlq")
		q := newCoreQueue(t, drv, cfg, corePlainJob{})

		_, err := q.OnQueue("failed").Dispatch(ctx, corePlainJob{})
		assertErrorContains(t, err, "dead-letter", "failed")
		if len(drv.snapshotPushes()) != 0 {
			t.Fatal("dispatch to DLQ reached driver")
		}

		cfgOff := coreBaseConfig("core_dispatch_dlq_off")
		cfgOff.DLQ = ""
		drv2 := &recordingDriver{}
		q2 := newCoreQueue(t, drv2, cfgOff, corePlainJob{})
		if _, err := q2.OnQueue("failed").Dispatch(ctx, corePlainJob{}); err != nil {
			t.Fatalf("Dispatch with disabled DLQ: %v", err)
		}
		if pushes := drv2.snapshotPushes(); len(pushes) != 1 || pushes[0].queue != "failed" {
			t.Fatalf("pushes = %+v", pushes)
		}
	})

	t.Run("clears and reports sizes", func(t *testing.T) {
		sdrv := &sizerDriver{
			recordingDriver: &recordingDriver{clearCount: 4},
			sizes:           Sizes{Pending: 1, Delayed: 2, Reserved: 3},
		}
		q := newCoreQueue(t, sdrv, coreBaseConfig("core_dispatch_sizes"), corePlainJob{})

		count, err := q.Clear(ctx, "high")
		if err != nil || count != 4 {
			t.Fatalf("Clear = (%d, %v), want (4, nil)", count, err)
		}
		sdrv.mu.Lock()
		clearCalls := append([]string(nil), sdrv.clearCalls...)
		sdrv.mu.Unlock()
		if len(clearCalls) != 1 || clearCalls[0] != "high" {
			t.Fatalf("clearCalls = %v", clearCalls)
		}

		sizes, err := q.Sizes(ctx, "high")
		if err != nil {
			t.Fatalf("Sizes: %v", err)
		}
		if sizes != (Sizes{Pending: 1, Delayed: 2, Reserved: 3}) || sizes.Total() != 6 {
			t.Fatalf("Sizes = %+v total=%d", sizes, sizes.Total())
		}

		sentinel := errors.New("clear boom")
		sdrv.clearErr = sentinel
		if _, err := q.Clear(ctx, "high"); !errors.Is(err, sentinel) {
			t.Fatalf("Clear err = %v, want %v", err, sentinel)
		}

		drv := &recordingDriver{}
		q2 := newCoreQueue(t, drv, coreBaseConfig("core_dispatch_no_sizer"), corePlainJob{})
		if _, err := q2.Sizes(ctx, "high"); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("Sizes without Sizer err = %v, want ErrUnsupported", err)
		}
	})

	t.Run("bulk uses bulk pusher with grouping and chunking", func(t *testing.T) {
		bdrv := &recordingBulkDriver{base: &recordingDriver{}}
		q := newCoreQueue(t, bdrv, coreBaseConfig("core_dispatch_bulk"), corePlainJob{}, coreQueuedJob{})

		ids, err := q.Bulk(ctx, corePlainJob{Name: "a"}, coreQueuedJob{}, corePlainJob{Name: "b"})
		if err != nil {
			t.Fatalf("Bulk: %v", err)
		}
		if len(ids) != 3 {
			t.Fatalf("ids = %v", ids)
		}
		for _, id := range ids {
			if !coreIDPattern.MatchString(id) {
				t.Fatalf("id = %q", id)
			}
		}
		calls := bdrv.snapshotBulkCalls()
		if len(calls) != 2 {
			t.Fatalf("bulk calls = %d, want 2", len(calls))
		}
		if calls[0].queue != "default" || len(calls[0].items) != 2 {
			t.Fatalf("first bulk call = %+v", calls[0])
		}
		if calls[0].items[0].ID != ids[0] || calls[0].items[1].ID != ids[2] {
			t.Fatalf("default bulk item ids = %q, %q; want %q, %q", calls[0].items[0].ID, calls[0].items[1].ID, ids[0], ids[2])
		}
		if calls[1].queue != "jobq" || len(calls[1].items) != 1 || calls[1].items[0].ID != ids[1] {
			t.Fatalf("second bulk call = %+v", calls[1])
		}
		for _, call := range calls {
			for _, item := range call.items {
				if item.Delay != 0 {
					t.Fatalf("bulk item delay = %s, want 0", item.Delay)
				}
				if env := decodeCoreEnvelope(t, item.Payload); env.ID != item.ID {
					t.Fatalf("item payload id = %q, item id = %q", env.ID, item.ID)
				}
			}
		}
		if pushes := bdrv.base.snapshotPushes(); len(pushes) != 0 {
			t.Fatalf("bulk pusher path called Push %d times", len(pushes))
		}

		delayed := q.OnQueue("high").Delay(3 * time.Second)
		if _, err := delayed.Bulk(ctx, corePlainJob{}, corePlainJob{}); err != nil {
			t.Fatalf("delayed Bulk: %v", err)
		}
		calls = bdrv.snapshotBulkCalls()
		last := calls[len(calls)-1]
		if last.queue != "high" || len(last.items) != 2 {
			t.Fatalf("delayed bulk call = %+v", last)
		}
		for _, item := range last.items {
			if item.Delay != 3*time.Second {
				t.Fatalf("delayed bulk item delay = %s", item.Delay)
			}
		}

		before := len(bdrv.snapshotBulkCalls())
		if _, err := q.Bulk(ctx, corePlainJob{}, coreUnregisteredJob{}); err == nil {
			t.Fatal("Bulk with unregistered job succeeded")
		}
		if after := len(bdrv.snapshotBulkCalls()); after != before {
			t.Fatalf("bulk calls after prepare error = %d, want %d", after, before)
		}

		sentinel := errors.New("bulk boom")
		bdrv.bulkErr = sentinel
		if ids, err := q.Bulk(ctx, corePlainJob{}); ids != nil || !errors.Is(err, sentinel) {
			t.Fatalf("Bulk error = (%v, %v), want (nil, %v)", ids, err, sentinel)
		}
	})

	t.Run("bulk chunks at 1000 items per PushBulk call", func(t *testing.T) {
		bdrv := &recordingBulkDriver{base: &recordingDriver{}}
		q := newCoreQueue(t, bdrv, coreBaseConfig("core_dispatch_bulk_chunk"), corePlainJob{})

		jobs := make([]any, 1001)
		for i := range jobs {
			jobs[i] = corePlainJob{Name: fmt.Sprintf("job-%d", i)}
		}
		ids, err := q.Bulk(ctx, jobs...)
		if err != nil {
			t.Fatalf("Bulk: %v", err)
		}
		if len(ids) != 1001 {
			t.Fatalf("ids = %d, want 1001", len(ids))
		}
		seen := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			if _, dup := seen[id]; dup {
				t.Fatalf("duplicate id %q", id)
			}
			seen[id] = struct{}{}
		}
		calls := bdrv.snapshotBulkCalls()
		if len(calls) != 2 {
			t.Fatalf("bulk calls = %d, want 2", len(calls))
		}
		if len(calls[0].items) != 1000 || len(calls[1].items) != 1 {
			t.Fatalf("batch sizes = %d, %d; want 1000, 1", len(calls[0].items), len(calls[1].items))
		}
	})

	t.Run("bulk falls back to sequential push", func(t *testing.T) {
		drv := &recordingDriver{}
		q := newCoreQueue(t, drv, coreBaseConfig("core_dispatch_bulk_seq"), corePlainJob{})

		ids, err := q.Bulk(ctx, corePlainJob{Name: "a"}, corePlainJob{Name: "b"})
		if err != nil {
			t.Fatalf("Bulk: %v", err)
		}
		if len(ids) != 2 {
			t.Fatalf("ids = %v", ids)
		}
		pushes := drv.snapshotPushes()
		if len(pushes) != 2 {
			t.Fatalf("pushes = %d, want 2", len(pushes))
		}
		for i, push := range pushes {
			if push.id != ids[i] || push.queue != "default" {
				t.Fatalf("push[%d] = %+v, id = %q", i, push, ids[i])
			}
		}

		empty, err := q.Bulk(ctx)
		if err != nil || len(empty) != 0 {
			t.Fatalf("empty Bulk = (%v, %v)", empty, err)
		}

		sentinel := errors.New("seq boom")
		drv2 := &recordingDriver{pushErr: sentinel}
		q2 := newCoreQueue(t, drv2, coreBaseConfig("core_dispatch_bulk_seq_err"), corePlainJob{})
		if ids, err := q2.Bulk(ctx, corePlainJob{}); ids != nil || !errors.Is(err, sentinel) {
			t.Fatalf("Bulk error = (%v, %v), want (nil, %v)", ids, err, sentinel)
		}
	})

	t.Run("concurrent dispatch is safe", func(t *testing.T) {
		drv := &recordingDriver{}
		q := newCoreQueue(t, drv, coreBaseConfig("core_dispatch_concurrent"), corePlainJob{})

		const workers = 8
		const perWorker = 10
		ids := make(chan string, workers*perWorker)
		errs := make(chan error, workers*perWorker)
		var wg sync.WaitGroup
		for w := range workers {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for i := range perWorker {
					id, err := q.Dispatch(ctx, corePlainJob{Name: fmt.Sprintf("%d-%d", w, i)})
					if err != nil {
						errs <- err
						continue
					}
					ids <- id
				}
			}(w)
		}
		wg.Wait()
		close(ids)
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent Dispatch: %v", err)
		}
		seen := make(map[string]struct{}, workers*perWorker)
		for id := range ids {
			if _, dup := seen[id]; dup {
				t.Fatalf("duplicate id %q", id)
			}
			seen[id] = struct{}{}
		}
		if len(seen) != workers*perWorker {
			t.Fatalf("ids = %d, want %d", len(seen), workers*perWorker)
		}
		if pushes := drv.snapshotPushes(); len(pushes) != workers*perWorker {
			t.Fatalf("pushes = %d, want %d", len(pushes), workers*perWorker)
		}
	})
}

func TestEvents(t *testing.T) {
	ctx := context.Background()

	t.Run("returns copies and keeps callbacks isolated", func(t *testing.T) {
		q := newCoreQueue(t, &recordingDriver{}, coreBaseConfig("core_events_copy"), corePlainJob{})

		var order []string
		cb1 := func(context.Context, JobSucceeded) { order = append(order, "s1") }
		cb2 := func(context.Context, JobSucceeded) { order = append(order, "s2") }

		qS1 := q.OnSuccess(cb1)
		if qS1 == q {
			t.Fatal("OnSuccess returned same pointer")
		}
		if len(q.events.success) != 0 {
			t.Fatalf("original success callbacks = %d, want 0", len(q.events.success))
		}
		if len(qS1.events.success) != 1 {
			t.Fatalf("copy success callbacks = %d, want 1", len(qS1.events.success))
		}
		qS2 := qS1.OnSuccess(cb2)
		if len(qS1.events.success) != 1 {
			t.Fatalf("first copy mutated: callbacks = %d, want 1", len(qS1.events.success))
		}
		if len(qS2.events.success) != 2 {
			t.Fatalf("second copy success callbacks = %d, want 2", len(qS2.events.success))
		}
		for _, fn := range qS2.events.success {
			fn(ctx, JobSucceeded{})
		}
		if len(order) != 2 || order[0] != "s1" || order[1] != "s2" {
			t.Fatalf("callback order = %v, want [s1 s2]", order)
		}

		var failed int
		qF := q.OnFailure(func(context.Context, JobFailed) { failed++ })
		qF = qF.OnFailure(func(context.Context, JobFailed) { failed++ })
		if len(q.events.failure) != 0 || len(qF.events.failure) != 2 {
			t.Fatalf("failure callbacks original=%d copy=%d", len(q.events.failure), len(qF.events.failure))
		}
		for _, fn := range qF.events.failure {
			fn(ctx, JobFailed{})
		}
		if failed != 2 {
			t.Fatalf("failure callbacks invoked %d times, want 2", failed)
		}

		var retried, deadLettered int
		qR := q.OnRetry(func(context.Context, JobRetrying) { retried++ })
		qD := q.OnDeadLetter(func(context.Context, JobDeadLettered) { deadLettered++ })
		if len(q.events.retry) != 0 || len(qR.events.retry) != 1 || len(qR.events.success) != 0 {
			t.Fatalf("retry copy event lists wrong")
		}
		if len(q.events.deadLetter) != 0 || len(qD.events.deadLetter) != 1 || len(qD.events.failure) != 0 {
			t.Fatalf("dead-letter copy event lists wrong")
		}
		qR.events.retry[0](ctx, JobRetrying{})
		qD.events.deadLetter[0](ctx, JobDeadLettered{})
		if retried != 1 || deadLettered != 1 {
			t.Fatalf("retried=%d deadLettered=%d, want 1/1", retried, deadLettered)
		}

		chained := q.
			OnSuccess(cb1).
			OnFailure(func(context.Context, JobFailed) {}).
			OnRetry(func(context.Context, JobRetrying) {}).
			OnDeadLetter(func(context.Context, JobDeadLettered) {})
		if len(chained.events.success) != 1 || len(chained.events.failure) != 1 ||
			len(chained.events.retry) != 1 || len(chained.events.deadLetter) != 1 {
			t.Fatalf("chained events wrong: %+v", chained.events)
		}
		if len(q.events.success) != 0 || len(q.events.failure) != 0 ||
			len(q.events.retry) != 0 || len(q.events.deadLetter) != 0 {
			t.Fatalf("original mutated by chaining: %+v", q.events)
		}
	})

	t.Run("ignores nil callbacks", func(t *testing.T) {
		q := newCoreQueue(t, &recordingDriver{}, coreBaseConfig("core_events_nil"), corePlainJob{})

		if got := q.OnSuccess(nil); got == q || len(got.events.success) != 0 {
			t.Fatalf("OnSuccess(nil) = same=%v callbacks=%d", got == q, len(got.events.success))
		}
		if got := q.OnFailure(nil); got == q || len(got.events.failure) != 0 {
			t.Fatalf("OnFailure(nil) = same=%v callbacks=%d", got == q, len(got.events.failure))
		}
		if got := q.OnRetry(nil); got == q || len(got.events.retry) != 0 {
			t.Fatalf("OnRetry(nil) = same=%v callbacks=%d", got == q, len(got.events.retry))
		}
		if got := q.OnDeadLetter(nil); got == q || len(got.events.deadLetter) != 0 {
			t.Fatalf("OnDeadLetter(nil) = same=%v callbacks=%d", got == q, len(got.events.deadLetter))
		}
	})

	t.Run("preserves event fields and context", func(t *testing.T) {
		type ctxKey struct{}
		key := ctxKey{}
		ctxWithValue := context.WithValue(ctx, key, "v")

		q := newCoreQueue(t, &recordingDriver{}, coreBaseConfig("core_events_fields"), corePlainJob{})

		var gotSucceeded JobSucceeded
		var gotCtxValue any
		q = q.OnSuccess(func(c context.Context, e JobSucceeded) {
			gotCtxValue = c.Value(key)
			gotSucceeded = e
		})
		q.events.success[0](ctxWithValue, JobSucceeded{
			JobInfo:  JobInfo{ID: "id-1", Job: "corePlainJob", Queue: "high", Attempt: 2, MaxAttempts: 3},
			Duration: 1500 * time.Millisecond,
		})
		if gotCtxValue != "v" {
			t.Fatalf("ctx value = %v, want v", gotCtxValue)
		}
		if gotSucceeded.ID != "id-1" || gotSucceeded.Job != "corePlainJob" || gotSucceeded.Queue != "high" ||
			gotSucceeded.Attempt != 2 || gotSucceeded.MaxAttempts != 3 || gotSucceeded.Duration != 1500*time.Millisecond {
			t.Fatalf("succeeded event = %+v", gotSucceeded)
		}

		sentinel := errors.New("job failed")
		var gotFailed JobFailed
		q = q.OnFailure(func(_ context.Context, e JobFailed) { gotFailed = e })
		q.events.failure[0](ctx, JobFailed{
			JobInfo:  JobInfo{ID: "id-2", Job: "corePlainJob", Queue: "default", Attempt: 1, MaxAttempts: 3},
			Err:      sentinel,
			Duration: time.Second,
		})
		if gotFailed.ID != "id-2" || !errors.Is(gotFailed.Err, sentinel) || gotFailed.Duration != time.Second {
			t.Fatalf("failed event = %+v", gotFailed)
		}

		var gotRetrying JobRetrying
		q = q.OnRetry(func(_ context.Context, e JobRetrying) { gotRetrying = e })
		q.events.retry[0](ctx, JobRetrying{
			JobInfo: JobInfo{ID: "id-3", Attempt: 2, MaxAttempts: 3},
			Err:     sentinel,
			Delay:   4 * time.Second,
		})
		if gotRetrying.ID != "id-3" || gotRetrying.Attempt != 2 || !errors.Is(gotRetrying.Err, sentinel) || gotRetrying.Delay != 4*time.Second {
			t.Fatalf("retrying event = %+v", gotRetrying)
		}

		var gotDeadLetter JobDeadLettered
		q = q.OnDeadLetter(func(_ context.Context, e JobDeadLettered) { gotDeadLetter = e })
		q.events.deadLetter[0](ctx, JobDeadLettered{
			JobInfo:  JobInfo{ID: "id-4", Attempt: 3, MaxAttempts: 3},
			Err:      sentinel,
			DLQ:      "failed",
			Duration: 2 * time.Second,
		})
		if gotDeadLetter.ID != "id-4" || gotDeadLetter.DLQ != "failed" || !errors.Is(gotDeadLetter.Err, sentinel) || gotDeadLetter.Duration != 2*time.Second {
			t.Fatalf("dead-letter event = %+v", gotDeadLetter)
		}
	})

	t.Run("keeps callbacks independent across OnQueue and Delay copies", func(t *testing.T) {
		q := newCoreQueue(t, &recordingDriver{}, coreBaseConfig("core_events_copies"), corePlainJob{})
		a := q.OnQueue("a").OnSuccess(func(context.Context, JobSucceeded) {})
		b := q.OnQueue("b").OnFailure(func(context.Context, JobFailed) {})
		if a.queue != "a" || b.queue != "b" {
			t.Fatalf("queues a=%q b=%q", a.queue, b.queue)
		}
		if len(a.events.success) != 1 || len(a.events.failure) != 0 {
			t.Fatalf("a events = %+v", a.events)
		}
		if len(b.events.success) != 0 || len(b.events.failure) != 1 {
			t.Fatalf("b events = %+v", b.events)
		}
		if q.queue != "" || len(q.events.success) != 0 || len(q.events.failure) != 0 {
			t.Fatalf("base queue mutated: queue=%q events=%+v", q.queue, q.events)
		}
		if d := q.Delay(time.Second).OnRetry(func(context.Context, JobRetrying) {}); len(d.events.retry) != 1 || len(q.events.retry) != 0 {
			t.Fatalf("delay copy events leaked")
		}
	})

	t.Run("concurrent callback registration is safe", func(t *testing.T) {
		q := newCoreQueue(t, &recordingDriver{}, coreBaseConfig("core_events_concurrent"), corePlainJob{})

		const n = 20
		var wg sync.WaitGroup
		errs := make(chan string, n)
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				copyQ := q.OnFailure(func(context.Context, JobFailed) {})
				if len(copyQ.events.failure) != 1 {
					errs <- fmt.Sprintf("copy failure callbacks = %d, want 1", len(copyQ.events.failure))
				}
				if len(q.events.failure) != 0 {
					errs <- "original gained a callback"
				}
			}()
		}
		wg.Wait()
		close(errs)
		for msg := range errs {
			t.Fatal(msg)
		}
	})

	t.Run("success triggers only OnSuccess after settle with logger context", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		parent := context.WithValue(context.Background(), workerTestCtxKey{}, "event-value")
		ctx, cancel := context.WithCancel(parent)
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-ev-ok", "coreTunedJob", coreTunedJob{}),
			attempts:     1,
			deleteResult: true,
			onDelete: func(context.Context) {
				cancel()
			},
		}
		drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return reserved, nil
		}}
		cfg := coreBaseConfig("core_events_trigger_success")
		q := newWorkerQueue(t, drv, cfg, logger, coreTunedJob{})

		var events []string
		var got JobSucceeded
		var cbCtxErr error
		var cbCtxValue any
		var settledCalls int
		q = q.
			OnSuccess(func(c context.Context, e JobSucceeded) {
				events = append(events, "s1")
				got = e
				cbCtxErr = c.Err()
				cbCtxValue = c.Value(workerTestCtxKey{})
				settledCalls, _, _ = reserved.deleteState()
				logging.From(c).Info("callback log", "marker", "success")
			}).
			OnSuccess(func(context.Context, JobSucceeded) { events = append(events, "s2") }).
			OnFailure(func(context.Context, JobFailed) { events = append(events, "failure") }).
			OnRetry(func(context.Context, JobRetrying) { events = append(events, "retry") }).
			OnDeadLetter(func(context.Context, JobDeadLettered) { events = append(events, "dead_letter") })

		res, err := q.Worker().Work(ctx)
		if err != nil || res.Outcome != OutcomeSucceeded {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		if len(events) != 2 || events[0] != "s1" || events[1] != "s2" {
			t.Fatalf("events = %v, want [s1 s2]", events)
		}
		if got.ID != "id-ev-ok" || got.Job != "coreTunedJob" || got.Queue != "default" ||
			got.Attempt != 1 || got.MaxAttempts != 3 || got.Duration <= 0 {
			t.Fatalf("JobSucceeded = %+v", got)
		}
		if cbCtxErr != nil || cbCtxValue != "event-value" {
			t.Fatalf("callback ctx err=%v value=%v", cbCtxErr, cbCtxValue)
		}
		if settledCalls != 1 {
			t.Fatalf("callback ran before settle: delete calls = %d", settledCalls)
		}

		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "callback log")
		if rec == nil {
			t.Fatalf("missing callback log: %s", buf.String())
		}
		if rec["level"] != "INFO" || rec["component"] != "queue" ||
			rec["job"] != "coreTunedJob" || rec["id"] != "id-ev-ok" ||
			rec["queue"] != "default" || rec["attempt"] != float64(1) || rec["marker"] != "success" {
			t.Fatalf("callback log = %v", rec)
		}
	})

	t.Run("failure retry triggers OnFailure then OnRetry after settle", func(t *testing.T) {
		reserved := &workerFakeReserved{
			queue:         "default",
			payload:       workerTestPayload(t, "id-ev-retry", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:      1,
			deleteResult:  true,
			releaseResult: true,
		}
		drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return reserved, nil
		}}
		cfg := coreBaseConfig("core_events_trigger_retry")
		cfg.MaxAttempts = 3
		cfg.Backoff = 5 * time.Second
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})

		var events []string
		var gotFailed JobFailed
		var gotRetrying JobRetrying
		var settledReleaseCalls int
		q = q.
			OnSuccess(func(context.Context, JobSucceeded) { events = append(events, "success") }).
			OnFailure(func(_ context.Context, e JobFailed) {
				events = append(events, "failure")
				gotFailed = e
			}).
			OnRetry(func(_ context.Context, e JobRetrying) {
				events = append(events, "retry")
				gotRetrying = e
				settledReleaseCalls, _, _, _ = reserved.releaseState()
			}).
			OnDeadLetter(func(context.Context, JobDeadLettered) { events = append(events, "dead_letter") })

		res, err := q.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeRetrying {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		if len(events) != 2 || events[0] != "failure" || events[1] != "retry" {
			t.Fatalf("events = %v, want [failure retry]", events)
		}
		if gotFailed.ID != "id-ev-retry" || gotFailed.Job != "coreTunedJob" || gotFailed.Queue != "default" ||
			gotFailed.Attempt != 1 || gotFailed.MaxAttempts != 3 || gotFailed.Err == nil ||
			gotFailed.Duration < 0 {
			t.Fatalf("JobFailed = %+v", gotFailed)
		}
		if gotRetrying.ID != "id-ev-retry" || gotRetrying.Attempt != 1 || gotRetrying.MaxAttempts != 3 ||
			gotRetrying.Err == nil || gotRetrying.Delay != 5*time.Second {
			t.Fatalf("JobRetrying = %+v", gotRetrying)
		}
		if settledReleaseCalls != 1 {
			t.Fatalf("retry callback ran before settle: release calls = %d", settledReleaseCalls)
		}
	})

	t.Run("final failure triggers OnFailure then OnDeadLetter", func(t *testing.T) {
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-ev-dlq", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:     3,
			deleteResult: true,
		}
		drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return reserved, nil
		}}
		cfg := coreBaseConfig("core_events_trigger_dlq")
		cfg.MaxAttempts = 3
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})

		var events []string
		var gotFailed JobFailed
		var gotDead JobDeadLettered
		var deadAfterDelete int
		var deadPushCount int
		q = q.
			OnSuccess(func(context.Context, JobSucceeded) { events = append(events, "success") }).
			OnFailure(func(_ context.Context, e JobFailed) {
				events = append(events, "failure")
				gotFailed = e
			}).
			OnRetry(func(context.Context, JobRetrying) { events = append(events, "retry") }).
			OnDeadLetter(func(_ context.Context, e JobDeadLettered) {
				events = append(events, "dead_letter")
				gotDead = e
				deadAfterDelete, _, _ = reserved.deleteState()
				pushes, _ := drv.snapshotPushes()
				deadPushCount = len(pushes)
			})

		res, err := q.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeFailed {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		if len(events) != 2 || events[0] != "failure" || events[1] != "dead_letter" {
			t.Fatalf("events = %v, want [failure dead_letter]", events)
		}
		if gotFailed.ID != "id-ev-dlq" || gotFailed.Attempt != 3 || gotFailed.MaxAttempts != 3 || gotFailed.Err == nil {
			t.Fatalf("JobFailed = %+v", gotFailed)
		}
		if gotDead.ID != "id-ev-dlq" || gotDead.Job != "coreTunedJob" || gotDead.Queue != "default" ||
			gotDead.Attempt != 3 || gotDead.MaxAttempts != 3 || gotDead.DLQ != "failed" ||
			gotDead.Err == nil || gotDead.Duration <= 0 {
			t.Fatalf("JobDeadLettered = %+v", gotDead)
		}
		if deadAfterDelete != 1 || deadPushCount != 1 {
			t.Fatalf("dead-letter callback ran before settle: deletes=%d pushes=%d", deadAfterDelete, deadPushCount)
		}
	})

	t.Run("dead letter push failure suppresses OnDeadLetter", func(t *testing.T) {
		sentinel := errors.New("push boom")
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-ev-push-fail", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:     3,
			deleteResult: true,
		}
		drv := &workerFakeDriver{
			pushErr: sentinel,
			reserveFn: func(context.Context, []string) (Reserved, error) {
				return reserved, nil
			},
		}
		cfg := coreBaseConfig("core_events_trigger_push_fail")
		cfg.MaxAttempts = 3
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		var events []string
		q = q.
			OnSuccess(func(context.Context, JobSucceeded) { events = append(events, "success") }).
			OnFailure(func(context.Context, JobFailed) { events = append(events, "failure") }).
			OnRetry(func(context.Context, JobRetrying) { events = append(events, "retry") }).
			OnDeadLetter(func(context.Context, JobDeadLettered) { events = append(events, "dead_letter") })

		res, err := q.Worker().Work(context.Background())
		if !errors.Is(err, sentinel) || res.Outcome != OutcomeFailed {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		if len(events) != 1 || events[0] != "failure" {
			t.Fatalf("events = %v, want [failure]", events)
		}
		if calls, _, _ := reserved.deleteState(); calls != 0 {
			t.Fatalf("delete calls = %d, want 0", calls)
		}
	})

	t.Run("DLQ disabled final failure triggers only OnFailure", func(t *testing.T) {
		reserved := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-ev-no-dlq", "coreTunedJob", coreTunedJob{Fail: true}),
			attempts:     3,
			deleteResult: true,
		}
		drv := &workerFakeDriver{reserveFn: func(context.Context, []string) (Reserved, error) {
			return reserved, nil
		}}
		cfg := coreBaseConfig("core_events_trigger_no_dlq")
		cfg.MaxAttempts = 3
		cfg.DLQ = ""
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		var events []string
		q = q.
			OnSuccess(func(context.Context, JobSucceeded) { events = append(events, "success") }).
			OnFailure(func(context.Context, JobFailed) { events = append(events, "failure") }).
			OnRetry(func(context.Context, JobRetrying) { events = append(events, "retry") }).
			OnDeadLetter(func(context.Context, JobDeadLettered) { events = append(events, "dead_letter") })

		res, err := q.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeFailed {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		if len(events) != 1 || events[0] != "failure" {
			t.Fatalf("events = %v, want [failure]", events)
		}
		if calls, _, _ := reserved.deleteState(); calls != 1 {
			t.Fatalf("delete calls = %d, want 1", calls)
		}
		if pushes, _ := drv.snapshotPushes(); len(pushes) != 0 {
			t.Fatalf("pushes = %d, want 0", len(pushes))
		}
	})

	t.Run("invalid payload and unknown job trigger failure and dead letter events", func(t *testing.T) {
		drv := &workerFakeDriver{}
		var mu sync.Mutex
		var next Reserved
		drv.reserveFn = func(context.Context, []string) (Reserved, error) {
			mu.Lock()
			defer mu.Unlock()
			return next, nil
		}
		cfg := coreBaseConfig("core_events_trigger_invalid")
		cfg.MaxAttempts = 3
		cfg.DLQ = "failed"
		q := newWorkerQueue(t, drv, cfg, nil, coreTunedJob{})
		var events []string
		var gotFailed JobFailed
		var gotDead JobDeadLettered
		q = q.
			OnSuccess(func(context.Context, JobSucceeded) { events = append(events, "success") }).
			OnFailure(func(_ context.Context, e JobFailed) {
				events = append(events, "failure")
				gotFailed = e
			}).
			OnRetry(func(context.Context, JobRetrying) { events = append(events, "retry") }).
			OnDeadLetter(func(_ context.Context, e JobDeadLettered) {
				events = append(events, "dead_letter")
				gotDead = e
			})

		bad := &workerFakeReserved{queue: "default", payload: []byte("{bad"), attempts: 1, deleteResult: true}
		mu.Lock()
		next = bad
		mu.Unlock()
		if _, err := q.Worker().Work(context.Background()); err != nil {
			t.Fatalf("Work bad payload: %v", err)
		}
		if len(events) != 2 || events[0] != "failure" || events[1] != "dead_letter" {
			t.Fatalf("bad payload events = %v", events)
		}
		if gotFailed.Job != "" || gotFailed.ID != "" || gotFailed.Queue != "default" ||
			gotFailed.Attempt != 1 || gotFailed.MaxAttempts != 3 || gotFailed.Err == nil {
			t.Fatalf("bad payload JobFailed = %+v", gotFailed)
		}
		if gotDead.DLQ != "failed" || gotDead.Err == nil {
			t.Fatalf("bad payload JobDeadLettered = %+v", gotDead)
		}

		events = nil
		unknown := &workerFakeReserved{
			queue:        "default",
			payload:      workerTestPayload(t, "id-unknown", "missing_job", map[string]any{}),
			attempts:     2,
			deleteResult: true,
		}
		mu.Lock()
		next = unknown
		mu.Unlock()
		if _, err := q.Worker().Work(context.Background()); err != nil {
			t.Fatalf("Work unknown job: %v", err)
		}
		if len(events) != 2 || events[0] != "failure" || events[1] != "dead_letter" {
			t.Fatalf("unknown events = %v", events)
		}
		if gotFailed.Job != "missing_job" || gotFailed.ID != "id-unknown" || gotFailed.Attempt != 2 {
			t.Fatalf("unknown JobFailed = %+v", gotFailed)
		}
	})

	t.Run("callback panic is recovered and later callbacks still run", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		reserved := []*workerFakeReserved{
			{queue: "default", payload: workerTestPayload(t, "id-ev-panic-1", "coreTunedJob", coreTunedJob{}), attempts: 1, deleteResult: true},
			{queue: "default", payload: workerTestPayload(t, "id-ev-panic-2", "coreTunedJob", coreTunedJob{}), attempts: 1, deleteResult: true},
		}
		var mu sync.Mutex
		var idx int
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
		cfg := coreBaseConfig("core_events_trigger_panic")
		q := newWorkerQueue(t, drv, cfg, logger, coreTunedJob{})
		var secondCalled int
		q = q.
			OnSuccess(func(context.Context, JobSucceeded) { panic("callback boom") }).
			OnSuccess(func(context.Context, JobSucceeded) { secondCalled++ })

		res, err := q.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeSucceeded || secondCalled != 1 {
			t.Fatalf("first Work res=%+v err=%v secondCalled=%d", res, err, secondCalled)
		}
		records := parseLogRecords(t, buf.Bytes())
		rec := findLogRecord(records, "queue callback panicked")
		if rec == nil {
			t.Fatalf("missing callback panic log: %s", buf.String())
		}
		if rec["level"] != "ERROR" || rec["component"] != "queue" || rec["phase"] != "callback" ||
			rec["event"] != "success" || rec["job"] != "coreTunedJob" ||
			rec["id"] != "id-ev-panic-1" || rec["queue"] != "default" {
			t.Fatalf("callback panic log = %v", rec)
		}
		if errString, _ := rec["err"].(string); !strings.Contains(errString, "callback boom") {
			t.Fatalf("callback panic err = %v", rec["err"])
		}

		res, err = q.Worker().Work(context.Background())
		if err != nil || res.Outcome != OutcomeSucceeded || secondCalled != 2 {
			t.Fatalf("second Work res=%+v err=%v secondCalled=%d", res, err, secondCalled)
		}
	})
}
