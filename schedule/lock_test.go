package schedule

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/yekern/gin-simple-framework/redis"
)

type lockAcquisition struct {
	key string
	ttl time.Duration
}

type memoryLocker struct {
	mu                  sync.Mutex
	held                map[string]*memoryLock
	acquires            []lockAcquisition
	acquireErr          error
	acquireErrSubstr    string
	extendResult        *bool
	extendErr           error
	releaseResult       *bool
	releaseErr          error
	extendCalls         int
	releaseCalls        int
	extendHadDeadline   []bool
	extendCtxErrors     []error
	extendNotifications chan struct{}
}

type memoryLock struct {
	locker   *memoryLocker
	key      string
	released bool
}

func newMemoryLocker() *memoryLocker {
	return &memoryLocker{held: make(map[string]*memoryLock)}
}

func (l *memoryLocker) Acquire(_ context.Context, key string, ttl time.Duration) (Lock, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.acquires = append(l.acquires, lockAcquisition{key: key, ttl: ttl})
	if l.acquireErr != nil && (l.acquireErrSubstr == "" || strings.Contains(key, l.acquireErrSubstr)) {
		return nil, false, l.acquireErr
	}
	if _, exists := l.held[key]; exists {
		return nil, false, nil
	}
	lock := &memoryLock{locker: l, key: key}
	l.held[key] = lock
	return lock, true, nil
}

func (l *memoryLock) Extend(ctx context.Context) (bool, error) {
	l.locker.mu.Lock()
	defer l.locker.mu.Unlock()
	l.locker.extendCalls++
	_, hasDeadline := ctx.Deadline()
	l.locker.extendHadDeadline = append(l.locker.extendHadDeadline, hasDeadline)
	l.locker.extendCtxErrors = append(l.locker.extendCtxErrors, ctx.Err())
	if l.locker.extendNotifications != nil {
		select {
		case l.locker.extendNotifications <- struct{}{}:
		default:
		}
	}
	if l.locker.extendErr != nil {
		return false, l.locker.extendErr
	}
	if l.released {
		return false, nil
	}
	if l.locker.extendResult != nil {
		return *l.locker.extendResult, nil
	}
	return true, nil
}

func (l *memoryLock) Release(context.Context) (bool, error) {
	l.locker.mu.Lock()
	defer l.locker.mu.Unlock()
	l.locker.releaseCalls++
	if l.locker.releaseErr != nil {
		return false, l.locker.releaseErr
	}
	if l.locker.releaseResult != nil {
		return *l.locker.releaseResult, nil
	}
	if l.released {
		return false, nil
	}
	l.released = true
	delete(l.locker.held, l.key)
	return true, nil
}

func (l *memoryLocker) acquisitions() []lockAcquisition {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]lockAcquisition(nil), l.acquires...)
}

func (l *memoryLocker) isHeld(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.held[key]
	return ok
}

func (l *memoryLocker) extendCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.extendCalls
}

func (l *memoryLocker) releaseCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.releaseCalls
}

func (l *memoryLocker) extendStats() ([]bool, []error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]bool(nil), l.extendHadDeadline...), append([]error(nil), l.extendCtxErrors...)
}

func TestSecondClaim(t *testing.T) {
	t.Run("shared locker runs one instance per task and second", func(t *testing.T) {
		locker := newMemoryLocker()
		logs1 := &logBuffer{}
		logs2 := &logBuffer{}
		cfg1 := runConfig(logs1.Logger())
		cfg1.Locker = locker
		cfg2 := runConfig(logs2.Logger())
		cfg2.Locker = locker
		s1 := mustSchedule(t, cfg1)
		s2 := mustSchedule(t, cfg2)

		var runs atomic.Int32
		body := func(context.Context) error {
			runs.Add(1)
			return nil
		}
		s1.Call("shared-task", body)
		s2.Call("shared-task", body)

		start := make(chan struct{})
		var wg sync.WaitGroup
		var err1, err2 error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			err1 = s1.RunAt(context.Background(), runFixedNow)
		}()
		go func() {
			defer wg.Done()
			<-start
			err2 = s2.RunAt(context.Background(), runFixedNow)
		}()
		close(start)
		wg.Wait()

		if err1 != nil || err2 != nil {
			t.Fatalf("RunAt errors = %v, %v, want nil", err1, err2)
		}
		if got := runs.Load(); got != 1 {
			t.Fatalf("runs = %d, want 1 across two instances", got)
		}
		combined := append(logs1.records(t), logs2.records(t)...)
		found := false
		for _, record := range combined {
			if record["msg"] == logTaskSkipped && record["task"] == "shared-task" && record["reason"] == skipReasonClaimed {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing claimed skip log in %v", combined)
		}
	})

	t.Run("key uses RunAt second in UTC and TTL is not released", func(t *testing.T) {
		locker := newMemoryLocker()
		cfg := runConfig(nil)
		cfg.Locker = locker
		cfg.LockPrefix = "fleet"
		s := mustSchedule(t, cfg)
		runs := 0
		s.Call("alpha", func(context.Context) error {
			runs++
			return nil
		})

		// 18:30 +08:00 is 10:30 UTC.
		now := time.Date(2026, 6, 15, 18, 30, 0, 0, time.FixedZone("CST", 8*60*60))
		if err := s.RunAt(context.Background(), now); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if runs != 1 {
			t.Fatalf("runs = %d, want 1", runs)
		}
		const key = "fleet:second:alpha:20260615103000"
		gets := locker.acquisitions()
		if len(gets) != 1 || gets[0].key != key || gets[0].ttl != claimTTL {
			t.Fatalf("acquisitions = %+v, want key=%q ttl=%s", gets, key, claimTTL)
		}
		if !locker.isHeld(key) {
			t.Fatalf("claim key %q was not held", key)
		}
		if locker.releaseCount() != 0 {
			t.Fatalf("claim lock was released %d times, want 0", locker.releaseCount())
		}
	})

	t.Run("same instance skips repeated second and runs next second", func(t *testing.T) {
		logs := &logBuffer{}
		locker := newMemoryLocker()
		cfg := runConfig(logs.Logger())
		cfg.Locker = locker
		s := mustSchedule(t, cfg)
		runs := 0
		s.Call("repeat", func(context.Context) error {
			runs++
			return nil
		}).EverySecond()

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt first = %v", err)
		}
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt second = %v", err)
		}
		if runs != 1 {
			t.Fatalf("runs after same second = %d, want 1", runs)
		}
		skip := findLog(t, logs.records(t), logTaskSkipped, "repeat")
		if skip["reason"] != skipReasonClaimed {
			t.Fatalf("skip reason = %v, want %q", skip["reason"], skipReasonClaimed)
		}

		if err := s.RunAt(context.Background(), runFixedNow.Add(time.Second)); err != nil {
			t.Fatalf("RunAt next second = %v", err)
		}
		if runs != 2 {
			t.Fatalf("runs after next second = %d, want 2", runs)
		}
		if !locker.isHeld("schedule:second:repeat:20260615103000") ||
			!locker.isHeld("schedule:second:repeat:20260615103001") {
			t.Fatalf("claim keys not held: %+v", locker.acquisitions())
		}
	})

	t.Run("different tasks claim independently", func(t *testing.T) {
		locker := newMemoryLocker()
		cfg := runConfig(nil)
		cfg.Locker = locker
		s := mustSchedule(t, cfg)
		ranA, ranB := false, false
		s.Call("task-a", func(context.Context) error {
			ranA = true
			return nil
		}).Sync()
		s.Call("task-b", func(context.Context) error {
			ranB = true
			return nil
		}).Sync()

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if !ranA || !ranB {
			t.Fatalf("ranA=%v ranB=%v, want both true", ranA, ranB)
		}
		if !locker.isHeld("schedule:second:task-a:20260615103000") ||
			!locker.isHeld("schedule:second:task-b:20260615103000") {
			t.Fatalf("task keys not held: %+v", locker.acquisitions())
		}
	})

	t.Run("acquire error fails closed and runs failure hooks", func(t *testing.T) {
		lockErr := errors.New("claim-lock-down")
		locker := newMemoryLocker()
		locker.acquireErr = lockErr
		locker.acquireErrSubstr = ":second:"
		logs := &logBuffer{}
		cfg := runConfig(logs.Logger())
		cfg.Locker = locker
		s := mustSchedule(t, cfg)

		beforeRan, bodyRan, successRan := false, false, false
		var afterErr, failureErr error
		s.Call("blocked", func(context.Context) error {
			bodyRan = true
			return nil
		}).
			Before(func(context.Context) error { beforeRan = true; return nil }).
			After(func(_ context.Context, result Result) error { afterErr = result.Err; return nil }).
			OnSuccess(func(context.Context, Result) error { successRan = true; return nil }).
			OnFailure(func(_ context.Context, result Result) error { failureErr = result.Err; return nil })

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, lockErr) {
			t.Fatalf("RunAt error = %v, want lock error", err)
		}
		if beforeRan || bodyRan || successRan {
			t.Fatalf("beforeRan=%v bodyRan=%v successRan=%v, want false", beforeRan, bodyRan, successRan)
		}
		if !errors.Is(afterErr, lockErr) || !errors.Is(failureErr, lockErr) {
			t.Fatalf("hook Result.Err: after=%v failure=%v, want lock error", afterErr, failureErr)
		}
		failed := findLog(t, logs.records(t), logTaskFailed, "blocked")
		if !strings.Contains(fmt.Sprint(failed["err"]), "claim-lock-down") {
			t.Fatalf("failure log = %v", failed)
		}
		if locker.releaseCount() != 0 {
			t.Fatalf("releaseCalls = %d, want 0", locker.releaseCount())
		}
	})
}

func TestWithoutOverlapping(t *testing.T) {
	t.Run("skips while held and releases after completion", func(t *testing.T) {
		locker := newMemoryLocker()
		logs1 := &logBuffer{}
		logs2 := &logBuffer{}
		cfg1 := runConfig(logs1.Logger())
		cfg1.Locker = locker
		cfg2 := runConfig(logs2.Logger())
		cfg2.Locker = locker
		s1 := mustSchedule(t, cfg1)
		s2 := mustSchedule(t, cfg2)

		started := make(chan struct{})
		release := make(chan struct{})
		runs1 := 0
		s1.Call("long", func(context.Context) error {
			runs1++
			close(started)
			<-release
			return nil
		}).WithoutOverlapping()
		runs2 := 0
		s2.Call("long", func(context.Context) error {
			runs2++
			return nil
		}).WithoutOverlapping()

		done := make(chan error, 1)
		go func() { done <- s1.RunAt(context.Background(), runFixedNow) }()
		waitSignal(t, started, "long task start")

		nextMinute := runFixedNow.Add(time.Minute)
		if err := s2.RunAt(context.Background(), nextMinute); err != nil {
			t.Fatalf("second RunAt = %v", err)
		}
		if runs2 != 0 {
			t.Fatalf("second instance ran while overlap lock held")
		}
		skip := findLog(t, logs2.records(t), logTaskSkipped, "long")
		if skip["reason"] != skipReasonOverlapping {
			t.Fatalf("skip reason = %v, want %q", skip["reason"], skipReasonOverlapping)
		}

		foundOverlap := false
		for _, acquisition := range locker.acquisitions() {
			if acquisition.key == "schedule:overlap:long" {
				foundOverlap = true
				if acquisition.ttl != defaultOverlapTTL {
					t.Fatalf("overlap ttl = %s, want %s", acquisition.ttl, defaultOverlapTTL)
				}
			}
		}
		if !foundOverlap {
			t.Fatalf("missing overlap acquisition: %+v", locker.acquisitions())
		}
		if !locker.isHeld("schedule:overlap:long") {
			t.Fatal("overlap lock not held while task runs")
		}

		close(release)
		if err := waitRunErr(t, done); err != nil {
			t.Fatalf("first RunAt = %v", err)
		}
		if runs1 != 1 {
			t.Fatalf("runs1 = %d, want 1", runs1)
		}
		if locker.isHeld("schedule:overlap:long") {
			t.Fatal("overlap lock was not released")
		}
		if locker.releaseCount() != 1 {
			t.Fatalf("releaseCalls = %d, want 1", locker.releaseCount())
		}

		if err := s2.RunAt(context.Background(), nextMinute.Add(time.Minute)); err != nil {
			t.Fatalf("third RunAt = %v", err)
		}
		if runs2 != 1 {
			t.Fatalf("runs2 after release = %d, want 1", runs2)
		}
	})

	t.Run("custom TTL is passed to acquire", func(t *testing.T) {
		locker := newMemoryLocker()
		cfg := runConfig(nil)
		cfg.Locker = locker
		s := mustSchedule(t, cfg)
		s.Call("custom-ttl", noopCall).WithoutOverlappingFor(5 * time.Second)

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		found := false
		for _, acquisition := range locker.acquisitions() {
			if acquisition.key == "schedule:overlap:custom-ttl" {
				found = true
				if acquisition.ttl != 5*time.Second {
					t.Fatalf("overlap ttl = %s, want 5s", acquisition.ttl)
				}
			}
		}
		if !found {
			t.Fatalf("missing overlap acquisition: %+v", locker.acquisitions())
		}
		if locker.isHeld("schedule:overlap:custom-ttl") {
			t.Fatal("custom overlap lock not released")
		}
	})

	t.Run("overlap acquire error fails closed and runs failure hooks", func(t *testing.T) {
		overlapErr := errors.New("overlap-lock-down")
		locker := newMemoryLocker()
		locker.acquireErr = overlapErr
		locker.acquireErrSubstr = ":overlap:"
		logs := &logBuffer{}
		cfg := runConfig(logs.Logger())
		cfg.Locker = locker
		s := mustSchedule(t, cfg)

		beforeRan, bodyRan, successRan := false, false, false
		var afterErr, failureErr error
		s.Call("overlap-blocked", func(context.Context) error {
			bodyRan = true
			return nil
		}).
			WithoutOverlapping().
			Before(func(context.Context) error { beforeRan = true; return nil }).
			After(func(_ context.Context, result Result) error { afterErr = result.Err; return nil }).
			OnSuccess(func(context.Context, Result) error { successRan = true; return nil }).
			OnFailure(func(_ context.Context, result Result) error { failureErr = result.Err; return nil })

		err := s.RunAt(context.Background(), runFixedNow)
		if !errors.Is(err, overlapErr) {
			t.Fatalf("RunAt error = %v, want overlap error", err)
		}
		if beforeRan || bodyRan || successRan {
			t.Fatalf("beforeRan=%v bodyRan=%v successRan=%v, want false", beforeRan, bodyRan, successRan)
		}
		if !errors.Is(afterErr, overlapErr) || !errors.Is(failureErr, overlapErr) {
			t.Fatalf("hook Result.Err: after=%v failure=%v, want overlap error", afterErr, failureErr)
		}
		failed := findLog(t, logs.records(t), logTaskFailed, "overlap-blocked")
		if !strings.Contains(fmt.Sprint(failed["err"]), "overlap-lock-down") {
			t.Fatalf("failure log = %v", failed)
		}
		if !locker.isHeld("schedule:second:overlap-blocked:20260615103000") {
			t.Fatal("claim lock should remain held after overlap failure")
		}
		if locker.isHeld("schedule:overlap:overlap-blocked") {
			t.Fatal("overlap lock should not be held after acquire error")
		}
		if locker.releaseCount() != 0 {
			t.Fatalf("releaseCalls = %d, want 0", locker.releaseCount())
		}
	})

	t.Run("check requires locker and positive duration", func(t *testing.T) {
		s := mustSchedule(t, runConfig(nil))
		s.Call("needs-locker", noopCall).WithoutOverlapping()
		assertErrorContains(t, s.Check(), "Config.Locker")

		cfg := runConfig(nil)
		cfg.Locker = newMemoryLocker()
		s = mustSchedule(t, cfg)
		s.Call("invalid-ttl", noopCall).WithoutOverlappingFor(0)
		assertErrorContains(t, s.Check(), "positive")
	})

	t.Run("long task renews every half ttl with uncanceled context", func(t *testing.T) {
		locker := newMemoryLocker()
		locker.extendNotifications = make(chan struct{}, 8)
		cfg := runConfig(nil)
		cfg.Locker = locker
		s := mustSchedule(t, cfg)

		s.Call("renew", func(context.Context) error {
			for range 2 {
				select {
				case <-locker.extendNotifications:
				case <-time.After(2 * time.Second):
					return errors.New("timed out waiting for lock extend")
				}
			}
			return nil
		}).WithoutOverlappingFor(40 * time.Millisecond).Timeout(5 * time.Second)

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v", err)
		}
		if got := locker.extendCount(); got < 2 {
			t.Fatalf("extendCalls = %d, want at least 2", got)
		}
		if locker.releaseCount() != 1 {
			t.Fatalf("releaseCalls = %d, want 1", locker.releaseCount())
		}
		if locker.isHeld("schedule:overlap:renew") {
			t.Fatal("overlap lock not released after renewal task")
		}
		deadlines, ctxErrs := locker.extendStats()
		for i, hasDeadline := range deadlines {
			if hasDeadline {
				t.Fatalf("extend %d context had a deadline", i)
			}
		}
		for i, ctxErr := range ctxErrs {
			if ctxErr != nil {
				t.Fatalf("extend %d context err = %v", i, ctxErr)
			}
		}
	})

	t.Run("extend false logs warn without failing task", func(t *testing.T) {
		falseValue := false
		locker := newMemoryLocker()
		locker.extendNotifications = make(chan struct{}, 4)
		locker.extendResult = &falseValue
		logs := &logBuffer{}
		cfg := runConfig(logs.Logger())
		cfg.Locker = locker
		s := mustSchedule(t, cfg)

		s.Call("extend-false", func(context.Context) error {
			select {
			case <-locker.extendNotifications:
				return nil
			case <-time.After(2 * time.Second):
				return errors.New("timed out waiting for lock extend")
			}
		}).WithoutOverlappingFor(20 * time.Millisecond)

		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v, want nil despite rejected extend", err)
		}
		record := findLog(t, logs.records(t), logLockExtendRejected, "extend-false")
		if record["level"] != "WARN" {
			t.Fatalf("extend rejected log level = %v, want WARN", record["level"])
		}
	})

	t.Run("release false logs warn without failing task", func(t *testing.T) {
		falseValue := false
		locker := newMemoryLocker()
		locker.releaseResult = &falseValue
		logs := &logBuffer{}
		cfg := runConfig(logs.Logger())
		cfg.Locker = locker
		s := mustSchedule(t, cfg)

		s.Call("release-false", noopCall).WithoutOverlapping()
		if err := s.RunAt(context.Background(), runFixedNow); err != nil {
			t.Fatalf("RunAt = %v, want nil despite rejected release", err)
		}
		record := findLog(t, logs.records(t), logLockReleaseRejected, "release-false")
		if record["level"] != "WARN" {
			t.Fatalf("release rejected log level = %v, want WARN", record["level"])
		}
	})

	t.Run("releases lock on failure timeout and panic", func(t *testing.T) {
		cases := []struct {
			name    string
			body    func(context.Context) error
			wantErr string
		}{
			{
				name:    "failure",
				body:    func(context.Context) error { return errors.New("overlap-body-fail") },
				wantErr: "overlap-body-fail",
			},
			{
				name: "timeout",
				body: func(ctx context.Context) error {
					<-ctx.Done()
					return ctx.Err()
				},
				wantErr: "deadline exceeded",
			},
			{
				name:    "panic",
				body:    func(context.Context) error { panic("overlap-panic-boom") },
				wantErr: "overlap-panic-boom",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				locker := newMemoryLocker()
				cfg := runConfig(nil)
				cfg.Locker = locker
				s := mustSchedule(t, cfg)
				taskName := "release-" + tc.name
				task := s.Call(taskName, tc.body).WithoutOverlapping()
				if tc.name == "timeout" {
					task.Timeout(20 * time.Millisecond)
				}

				err := s.RunAt(context.Background(), runFixedNow)
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("RunAt error = %v, want %q", err, tc.wantErr)
				}
				if locker.isHeld("schedule:overlap:" + taskName) {
					t.Fatal("overlap lock still held")
				}
				if locker.releaseCount() != 1 {
					t.Fatalf("releaseCalls = %d, want 1", locker.releaseCount())
				}
			})
		}
	})
}

func openScheduleRedisClient(t *testing.T, prefix string) (*redis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	host, portText, err := net.SplitHostPort(mr.Addr())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("Atoi port: %v", err)
	}
	mgr, err := redis.Open(context.Background(), redis.Config{
		Default: "default",
		Connections: map[string]redis.ConnectionConfig{
			"default": {
				Mode:          "standalone",
				Host:          host,
				Port:          port,
				Prefix:        prefix,
				PoolSize:      10,
				DialTimeout:   time.Second,
				ReadTimeout:   time.Second,
				WriteTimeout:  time.Second,
				SlowThreshold: time.Millisecond,
			},
		},
	}, discardLogger())
	if err != nil {
		t.Fatalf("redis.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr.Default(), mr
}

func TestRedisLocker(t *testing.T) {
	t.Run("acquire extend release with redis prefix and expiry", func(t *testing.T) {
		client, mr := openScheduleRedisClient(t, "app")
		locker := NewRedisLocker(client)
		ctx := context.Background()
		const key = "schedule:second:job:20260615103000"
		const prefixed = "app:" + key

		lock, ok, err := locker.Acquire(ctx, key, 5*time.Second)
		if err != nil || !ok || lock == nil {
			t.Fatalf("Acquire = (%v, %v, %v), want lock", lock, ok, err)
		}
		if !mr.Exists(prefixed) {
			t.Fatalf("prefixed key %q missing; keys = %v", prefixed, mr.Keys())
		}
		if mr.Exists(key) {
			t.Fatalf("unprefixed key %q exists", key)
		}

		if _, ok, err := locker.Acquire(ctx, key, 5*time.Second); err != nil || ok {
			t.Fatalf("second Acquire = (%v, %v), want ok=false", ok, err)
		}
		if other := NewRedisLocker(client); other != nil {
			if _, ok, err := other.Acquire(ctx, key, 5*time.Second); err != nil || ok {
				t.Fatalf("other locker Acquire = (%v, %v), want ok=false", ok, err)
			}
		}

		mr.FastForward(3 * time.Second)
		extended, err := lock.Extend(ctx)
		if err != nil || !extended {
			t.Fatalf("Extend = (%v, %v), want true", extended, err)
		}
		if ttl := mr.TTL(prefixed); ttl < 4*time.Second {
			t.Fatalf("TTL after Extend = %s, want about 5s", ttl)
		}

		released, err := lock.Release(ctx)
		if err != nil || !released {
			t.Fatalf("Release = (%v, %v), want true", released, err)
		}
		if mr.Exists(prefixed) {
			t.Fatalf("key %q still exists after Release", prefixed)
		}

		stale, ok, err := locker.Acquire(ctx, key, 5*time.Second)
		if err != nil || !ok {
			t.Fatalf("Acquire after release = (%v, %v), want true", ok, err)
		}
		mr.FastForward(6 * time.Second)
		if mr.Exists(prefixed) {
			t.Fatalf("expected key %q to expire", prefixed)
		}
		fresh, ok, err := locker.Acquire(ctx, key, 5*time.Second)
		if err != nil || !ok {
			t.Fatalf("Acquire after expiry = (%v, %v), want true", ok, err)
		}
		if extended, err := stale.Extend(ctx); err != nil || extended {
			t.Fatalf("stale Extend = (%v, %v), want false", extended, err)
		}
		if released, err := stale.Release(ctx); err != nil || released {
			t.Fatalf("stale Release = (%v, %v), want false", released, err)
		}
		if !mr.Exists(prefixed) {
			t.Fatalf("stale Release deleted the new owner's lock")
		}
		if extended, err := fresh.Extend(ctx); err != nil || !extended {
			t.Fatalf("new owner Extend = (%v, %v), want true", extended, err)
		}
		if released, err := fresh.Release(ctx); err != nil || !released {
			t.Fatalf("new owner Release = (%v, %v), want true", released, err)
		}
		if mr.Exists(prefixed) {
			t.Fatalf("key %q still exists after final Release", prefixed)
		}
	})

	t.Run("nil redis client returns error", func(t *testing.T) {
		_, ok, err := NewRedisLocker(nil).Acquire(context.Background(), "key", time.Second)
		if err == nil || ok {
			t.Fatalf("Acquire on nil client = (ok=%v, err=%v), want error", ok, err)
		}
	})
}
