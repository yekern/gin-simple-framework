package redis

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

func openQuietTestClient(t *testing.T, prefix string) (*Client, *miniredis.Miniredis, *Manager) {
	t.Helper()
	mr := miniredis.RunT(t)
	host, port := splitRedisAddr(t, mr.Addr())
	env := redisTestEnv(t, map[string]string{
		"REDIS_HOST":   host,
		"REDIS_PORT":   strconv.Itoa(port),
		"REDIS_PREFIX": prefix,
	})
	cfg := ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		t.Fatalf("env.Err = %v", err)
	}
	mgr, err := Open(t.Context(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Open = %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr.Default(), mr, mgr
}

func TestLock(t *testing.T) {
	t.Run("creates unique token with default ttl and prefixed key", func(t *testing.T) {
		client, _, _ := openQuietTestClient(t, "app")
		lock1, err := client.Lock("report:daily", 0)
		if err != nil {
			t.Fatalf("Lock = %v", err)
		}
		if lock1.ttl != 30*time.Second {
			t.Fatalf("default ttl = %v, want 30s", lock1.ttl)
		}
		if lock1.key != "app:report:daily" {
			t.Fatalf("lock key = %q, want app:report:daily", lock1.key)
		}
		if lock1.token == "" {
			t.Fatal("lock token is empty")
		}
		lock2, err := client.Lock("report:daily", 2*time.Second)
		if err != nil {
			t.Fatalf("second Lock = %v", err)
		}
		if lock2.token == lock1.token {
			t.Fatalf("two locks share token %q", lock1.token)
		}
		if lock2.ttl != 2*time.Second {
			t.Fatalf("custom ttl = %v, want 2s", lock2.ttl)
		}
	})

	t.Run("acquire is mutually exclusive and uses prefix", func(t *testing.T) {
		client, mr, _ := openQuietTestClient(t, "app")
		ctx := t.Context()
		lockA, err := client.Lock("lock:key", 10*time.Second)
		if err != nil {
			t.Fatalf("Lock A = %v", err)
		}
		lockB, err := client.Lock("lock:key", 10*time.Second)
		if err != nil {
			t.Fatalf("Lock B = %v", err)
		}
		ok, err := lockA.Acquire(ctx)
		if err != nil || !ok {
			t.Fatalf("Acquire A = %v, %v", ok, err)
		}
		if !mr.Exists("app:lock:key") {
			t.Fatal("lock key is not prefixed")
		}
		if got, _ := mr.Get("app:lock:key"); got != lockA.token {
			t.Fatalf("stored token = %q, want %q", got, lockA.token)
		}
		ok, err = lockB.Acquire(ctx)
		if err != nil || ok {
			t.Fatalf("Acquire B = %v, %v, want false", ok, err)
		}
		ok, err = lockA.Acquire(ctx)
		if err != nil || ok {
			t.Fatalf("second Acquire A = %v, %v, want false", ok, err)
		}
	})

	t.Run("extend and release require matching token", func(t *testing.T) {
		client, mr, _ := openQuietTestClient(t, "app")
		ctx := t.Context()
		lockA, err := client.Lock("lock:key", 10*time.Second)
		if err != nil {
			t.Fatalf("Lock A = %v", err)
		}
		lockB, err := client.Lock("lock:key", 10*time.Second)
		if err != nil {
			t.Fatalf("Lock B = %v", err)
		}
		if ok, err := lockA.Acquire(ctx); err != nil || !ok {
			t.Fatalf("Acquire A = %v, %v", ok, err)
		}

		if ok, err := lockB.Extend(ctx); err != nil || ok {
			t.Fatalf("non-holder Extend = %v, %v, want false", ok, err)
		}
		if ok, err := lockB.Release(ctx); err != nil || ok {
			t.Fatalf("non-holder Release = %v, %v, want false", ok, err)
		}
		if got, _ := mr.Get("app:lock:key"); got != lockA.token {
			t.Fatalf("non-holder changed lock token to %q", got)
		}

		mr.FastForward(4 * time.Second)
		remaining := mr.TTL("app:lock:key")
		if remaining <= 0 || remaining > 7*time.Second {
			t.Fatalf("TTL before Extend = %v", remaining)
		}
		if ok, err := lockA.Extend(ctx); err != nil || !ok {
			t.Fatalf("holder Extend = %v, %v, want true", ok, err)
		}
		extended := mr.TTL("app:lock:key")
		if extended <= remaining || extended < 8*time.Second {
			t.Fatalf("TTL after Extend = %v, want extended from %v", extended, remaining)
		}

		if ok, err := lockA.Release(ctx); err != nil || !ok {
			t.Fatalf("holder Release = %v, %v, want true", ok, err)
		}
		if mr.Exists("app:lock:key") {
			t.Fatal("lock key still exists after Release")
		}
		if ok, err := lockA.Release(ctx); err != nil || ok {
			t.Fatalf("second Release = %v, %v, want false", ok, err)
		}
	})

	t.Run("expired lock cannot be extended or released by old holder", func(t *testing.T) {
		client, mr, _ := openQuietTestClient(t, "app")
		ctx := t.Context()
		lockA, err := client.Lock("exp", 5*time.Second)
		if err != nil {
			t.Fatalf("Lock A = %v", err)
		}
		if ok, err := lockA.Acquire(ctx); err != nil || !ok {
			t.Fatalf("Acquire A = %v, %v", ok, err)
		}
		mr.FastForward(6 * time.Second)
		if mr.Exists("app:exp") {
			t.Fatal("lock did not expire")
		}
		if ok, err := lockA.Extend(ctx); err != nil || ok {
			t.Fatalf("expired Extend = %v, %v, want false", ok, err)
		}
		if ok, err := lockA.Release(ctx); err != nil || ok {
			t.Fatalf("expired Release = %v, %v, want false", ok, err)
		}

		lockB, err := client.Lock("exp", 5*time.Second)
		if err != nil {
			t.Fatalf("Lock B = %v", err)
		}
		if ok, err := lockB.Acquire(ctx); err != nil || !ok {
			t.Fatalf("Acquire after expiry = %v, %v", ok, err)
		}
	})

	t.Run("redis errors are returned", func(t *testing.T) {
		client, _, mgr := openQuietTestClient(t, "app")
		ctx := t.Context()
		lock, err := client.Lock("err:lock", 10*time.Second)
		if err != nil {
			t.Fatalf("Lock = %v", err)
		}
		if ok, err := lock.Acquire(ctx); err != nil || !ok {
			t.Fatalf("Acquire = %v, %v", ok, err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close = %v", err)
		}
		if _, err := lock.Extend(ctx); err == nil {
			t.Fatal("Extend on closed client returned nil error")
		}
		if _, err := lock.Release(ctx); err == nil {
			t.Fatal("Release on closed client returned nil error")
		}
		if _, err := lock.Acquire(ctx); err == nil {
			t.Fatal("Acquire on closed client returned nil error")
		}
	})
}

func TestEval(t *testing.T) {
	client, mr, _ := openQuietTestClient(t, "app")
	ctx := t.Context()

	t.Run("keys are prefixed and args passed", func(t *testing.T) {
		result, err := client.Eval(ctx, `return {KEYS[1], KEYS[2], ARGV[1]}`, []string{"k1", "k2"}, "arg")
		if err != nil {
			t.Fatalf("Eval = %v", err)
		}
		want := []any{"app:k1", "app:k2", "arg"}
		if !reflect.DeepEqual(result, want) {
			t.Fatalf("Eval result = %#v, want %#v", result, want)
		}
	})

	t.Run("writes through prefixed key and returns raw result", func(t *testing.T) {
		result, err := client.Eval(ctx, `return redis.call("SET", KEYS[1], ARGV[1])`, []string{"k"}, "v")
		if err != nil || result != "OK" {
			t.Fatalf("Eval SET = %#v, %v", result, err)
		}
		if got, _ := mr.Get("app:k"); got != "v" {
			t.Fatalf("stored value = %q, want v", got)
		}

		if err := mr.Set("app:counter", "10"); err != nil {
			t.Fatalf("seed counter: %v", err)
		}
		result, err = client.Eval(ctx, `return redis.call("INCR", KEYS[1])`, []string{"counter"})
		if err != nil || result != int64(11) {
			t.Fatalf("Eval INCR = %#v, %v, want int64(11)", result, err)
		}
	})

	t.Run("nil result follows go-redis Nil rule", func(t *testing.T) {
		result, err := client.Eval(ctx, `return nil`, nil)
		if result != nil || !errors.Is(err, ErrNotFound) {
			t.Fatalf("Eval nil = %#v, %v, want nil/ErrNotFound", result, err)
		}
	})

	t.Run("script error returned", func(t *testing.T) {
		_, err := client.Eval(ctx, `return redis.error_reply("boom")`, nil)
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("Eval error = %v, want boom", err)
		}
	})
}

type commandCaptureHook struct {
	mu       sync.Mutex
	commands []string
}

func (h *commandCaptureHook) DialHook(next goredis.DialHook) goredis.DialHook {
	return next
}

func (h *commandCaptureHook) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		h.record(cmd.Name())
		return next(ctx, cmd)
	}
}

func (h *commandCaptureHook) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []goredis.Cmder) error {
		for _, cmd := range cmds {
			h.record(cmd.Name())
		}
		return next(ctx, cmds)
	}
}

func (h *commandCaptureHook) record(name string) {
	h.mu.Lock()
	h.commands = append(h.commands, name)
	h.mu.Unlock()
}

func (h *commandCaptureHook) snapshot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.commands...)
}

func (h *commandCaptureHook) reset() {
	h.mu.Lock()
	h.commands = nil
	h.mu.Unlock()
}

func TestScript(t *testing.T) {
	t.Run("evalsha falls back to eval then reuses cache", func(t *testing.T) {
		client, mr, _ := openQuietTestClient(t, "app")
		ctx := t.Context()
		if err := client.Ping(ctx); err != nil {
			t.Fatalf("Ping = %v", err)
		}
		capture := &commandCaptureHook{}
		client.Raw().AddHook(capture)

		script := NewScript(`return redis.call("SET", KEYS[1], ARGV[1])`)
		result, err := client.RunScript(ctx, script, []string{"k"}, "v1")
		if err != nil || result != "OK" {
			t.Fatalf("first RunScript = %#v, %v", result, err)
		}
		if got, _ := mr.Get("app:k"); got != "v1" {
			t.Fatalf("stored value = %q, want v1", got)
		}
		if got, want := capture.snapshot(), []string{"evalsha", "eval"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("first command sequence = %v, want %v", got, want)
		}
		capture.reset()
		result, err = client.RunScript(ctx, script, []string{"k"}, "v2")
		if err != nil || result != "OK" {
			t.Fatalf("second RunScript = %#v, %v", result, err)
		}
		if got, _ := mr.Get("app:k"); got != "v2" {
			t.Fatalf("stored value = %q, want v2", got)
		}
		if got, want := capture.snapshot(), []string{"evalsha"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("second command sequence = %v, want %v", got, want)
		}
	})

	t.Run("nil and empty script errors", func(t *testing.T) {
		client, _, _ := openQuietTestClient(t, "app")
		ctx := t.Context()
		if _, err := client.RunScript(ctx, nil, nil); err == nil || !strings.Contains(err.Error(), "nil") {
			t.Fatalf("nil script error = %v", err)
		}
		if _, err := client.RunScript(ctx, NewScript(""), nil); err == nil || !strings.Contains(err.Error(), "empty") {
			t.Fatalf("empty script error = %v", err)
		}
		if _, err := client.RunScript(ctx, NewScript("   "), nil); err == nil || !strings.Contains(err.Error(), "empty") {
			t.Fatalf("blank script error = %v", err)
		}
	})

	t.Run("script error returned", func(t *testing.T) {
		client, _, _ := openQuietTestClient(t, "app")
		script := NewScript(`return redis.error_reply("boom")`)
		_, err := client.RunScript(t.Context(), script, nil)
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("RunScript error = %v, want boom", err)
		}
	})

	t.Run("concurrent reuse is safe", func(t *testing.T) {
		client, mr, _ := openQuietTestClient(t, "app")
		script := NewScript(`return redis.call("INCR", KEYS[1])`)
		ctx := t.Context()

		const workers = 20
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		results := make(chan int64, workers)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				result, err := client.RunScript(ctx, script, []string{"counter"})
				if err != nil {
					errs <- err
					return
				}
				n, ok := result.(int64)
				if !ok {
					errs <- &unexpectedResultError{typeName: reflect.TypeOf(result).String()}
					return
				}
				results <- n
			}()
		}
		wg.Wait()
		close(errs)
		close(results)
		for err := range errs {
			t.Fatalf("concurrent RunScript error = %v", err)
		}
		seen := make(map[int64]bool, workers)
		for n := range results {
			seen[n] = true
		}
		if len(seen) != workers {
			t.Fatalf("got %d distinct INCR results, want %d", len(seen), workers)
		}
		if got, _ := mr.Get("app:counter"); got != strconv.Itoa(workers) {
			t.Fatalf("counter = %q, want %d", got, workers)
		}
	})
}

type unexpectedResultError struct {
	typeName string
}

func (e *unexpectedResultError) Error() string {
	return "unexpected script result type " + e.typeName
}
