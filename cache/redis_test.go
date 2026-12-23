package cache

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/yekern/gin-simple-framework/redis"
)

func redisTestConnection(addr string) redis.ConnectionConfig {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		panic(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		panic(err)
	}
	return redis.ConnectionConfig{
		Mode:          "standalone",
		Host:          host,
		Port:          port,
		PoolSize:      10,
		DialTimeout:   time.Second,
		ReadTimeout:   time.Second,
		WriteTimeout:  time.Second,
		SlowThreshold: time.Millisecond,
	}
}

func openTestRedisStore(t *testing.T, prefix string) (*Cache, *redis.Client, *miniredis.Miniredis, *redis.Manager) {
	t.Helper()
	mr := miniredis.RunT(t)
	rcfg := redis.Config{
		Default: "default",
		Connections: map[string]redis.ConnectionConfig{
			"default": redisTestConnection(mr.Addr()),
		},
	}
	mgr, err := redis.Open(t.Context(), rcfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("redis.Open = %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	client, err := mgr.Client("default")
	if err != nil {
		t.Fatalf("Client(default) = %v", err)
	}
	c := New(NewRedis(client), prefix, slog.New(slog.DiscardHandler))
	return c, client, mr, mgr
}

type redisCommandCapture struct {
	mu    sync.Mutex
	names []string
}

func (h *redisCommandCapture) DialHook(next goredis.DialHook) goredis.DialHook {
	return next
}

func (h *redisCommandCapture) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		h.record(cmd.Name())
		return next(ctx, cmd)
	}
}

func (h *redisCommandCapture) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []goredis.Cmder) error {
		for _, cmd := range cmds {
			h.record(cmd.Name())
		}
		return next(ctx, cmds)
	}
}

func (h *redisCommandCapture) record(name string) {
	h.mu.Lock()
	h.names = append(h.names, name)
	h.mu.Unlock()
}

func (h *redisCommandCapture) snapshot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.names...)
}

func (h *redisCommandCapture) reset() {
	h.mu.Lock()
	h.names = nil
	h.mu.Unlock()
}

func TestRedis(t *testing.T) {
	t.Run("Open resolves named redis connection", func(t *testing.T) {
		defaultMini := miniredis.RunT(t)
		cacheMini := miniredis.RunT(t)
		rcfg := redis.Config{
			Default: "default",
			Connections: map[string]redis.ConnectionConfig{
				"default": redisTestConnection(defaultMini.Addr()),
				"cache":   redisTestConnection(cacheMini.Addr()),
			},
		}
		mgr, err := redis.Open(t.Context(), rcfg, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("redis.Open = %v", err)
		}
		defer mgr.Close()

		env := cacheTestEnv(t, map[string]string{
			"CACHE_DRIVER":           "redis",
			"CACHE_REDIS_CONNECTION": "cache",
			"CACHE_PREFIX":           "app",
		})
		cfg := ConfigFromEnv(env)
		c, err := Open(cfg, Dependencies{Env: env, Redis: mgr, Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		if err := Put(t.Context(), c, "user:1", "tom", time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if got, err := cacheMini.Get("app:user:1"); err != nil || got != `"tom"` {
			t.Fatalf("selected connection key = %q, %v", got, err)
		}
		if defaultMini.Exists("app:user:1") {
			t.Fatal("key written to default connection instead of selected cache connection")
		}

		if _, err := Open(cfg, Dependencies{Env: env, Logger: slog.New(slog.DiscardHandler)}); err == nil {
			t.Fatal("Open with nil redis manager succeeded")
		} else {
			assertErrorContains(t, err, "redis manager")
		}

		cfg.RedisConnection = "missing"
		if _, err := Open(cfg, Dependencies{Env: env, Redis: mgr, Logger: slog.New(slog.DiscardHandler)}); err == nil {
			t.Fatal("Open with unknown connection succeeded")
		} else {
			assertErrorContains(t, err, "missing", "unknown connection")
		}
	})

	t.Run("CRUD through Cache and direct store", func(t *testing.T) {
		c, client, mr, _ := openTestRedisStore(t, "cache")
		ctx := t.Context()

		want := cacheTestProfile{Name: "tom", Age: 18}
		if err := Put(ctx, c, "user:1", want, time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if got, err := mr.Get("cache:user:1"); err != nil || got != `{"name":"tom","age":18}` {
			t.Fatalf("raw stored value = %q, %v", got, err)
		}
		if got, ok, err := Get[cacheTestProfile](ctx, c, "user:1"); err != nil || !ok || got != want {
			t.Fatalf("Get = %+v, %v, %v", got, ok, err)
		}
		if _, ok, err := Get[cacheTestProfile](ctx, c, "missing"); err != nil || ok {
			t.Fatalf("Get missing = %v, %v", ok, err)
		}
		if ok, err := c.Has(ctx, "user:1"); err != nil || !ok {
			t.Fatalf("Has = %v, %v", ok, err)
		}
		if err := c.Forget(ctx, "user:1"); err != nil {
			t.Fatalf("Forget = %v", err)
		}
		if mr.Exists("cache:user:1") {
			t.Fatal("Forget did not delete redis key")
		}
		if err := c.Forget(ctx, "missing"); err != nil {
			t.Fatalf("Forget missing = %v", err)
		}
		if err := mr.Set("cache:bad", "{bad"); err != nil {
			t.Fatalf("seed bad json: %v", err)
		}
		if _, ok, err := Get[cacheTestProfile](ctx, c, "bad"); err == nil || ok {
			t.Fatalf("Get bad json = %v, %v, want error", ok, err)
		}

		store := NewRedis(client)
		if value, ok, err := store.Get(ctx, "missing-direct"); err != nil || ok || value != nil {
			t.Fatalf("direct Get missing = %q, %v, %v", value, ok, err)
		}
		if err := store.Put(ctx, "direct", []byte("v"), 0); err != nil {
			t.Fatalf("direct Put = %v", err)
		}
		if value, ok, err := store.Get(ctx, "direct"); err != nil || !ok || string(value) != "v" {
			t.Fatalf("direct Get = %q, %v, %v", value, ok, err)
		}
		if err := store.Delete(ctx, "direct"); err != nil {
			t.Fatalf("direct Delete = %v", err)
		}
		if err := store.Delete(ctx, "direct-missing"); err != nil {
			t.Fatalf("direct Delete missing = %v", err)
		}
	})

	t.Run("nil client errors", func(t *testing.T) {
		store := NewRedis(nil)
		ctx := t.Context()
		if _, _, err := store.Get(ctx, "k"); err == nil {
			t.Fatal("Get nil client returned nil error")
		}
		if err := store.Put(ctx, "k", []byte("v"), 0); err == nil {
			t.Fatal("Put nil client returned nil error")
		}
		if err := store.Delete(ctx, "k"); err == nil {
			t.Fatal("Delete nil client returned nil error")
		}
		if _, _, err := store.Pull(ctx, "k"); err == nil {
			t.Fatal("Pull nil client returned nil error")
		}
		if _, err := store.Increment(ctx, "k", 1, 0); err == nil {
			t.Fatal("Increment nil client returned nil error")
		}
		if err := store.ClearPrefix(ctx, "p:"); err == nil {
			t.Fatal("ClearPrefix nil client returned nil error")
		}
	})

	t.Run("redis errors propagate", func(t *testing.T) {
		c, _, mr, mgr := openTestRedisStore(t, "cache")
		ctx := t.Context()
		if err := Put(ctx, c, "user:1", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close = %v", err)
		}
		if _, ok, err := Get[string](ctx, c, "user:1"); err == nil || ok {
			t.Fatalf("Get after close = %v, %v, want error", ok, err)
		}
		if err := Put(ctx, c, "user:2", "v", 0); err == nil {
			t.Fatal("Put after close returned nil error")
		}
		if _, err := c.Increment(ctx, "hits", 1, time.Minute); err == nil {
			t.Fatal("Increment after close returned nil error")
		}
		if err := c.ClearPrefix(ctx); err == nil {
			t.Fatal("ClearPrefix after close returned nil error")
		}
		_ = mr
	})

	t.Run("increment and pull Lua semantics", testRedisAtomic)

	t.Run("ClearPrefix uses Scan and per-key Delete", func(t *testing.T) {
		c, client, mr, _ := openTestRedisStore(t, "cache")
		ctx := t.Context()
		for _, key := range []string{"a", "b"} {
			if err := Put(ctx, c, key, "v", 0); err != nil {
				t.Fatalf("Put %s: %v", key, err)
			}
		}
		for _, key := range []string{"other", "cachex:z"} {
			if err := mr.Set(key, "v"); err != nil {
				t.Fatalf("seed %s: %v", key, err)
			}
		}

		capture := &redisCommandCapture{}
		client.Raw().AddHook(capture)
		capture.reset()
		if err := c.ClearPrefix(ctx); err != nil {
			t.Fatalf("ClearPrefix = %v", err)
		}
		commands := capture.snapshot()
		hasScan, hasDel, hasKeys := false, false, false
		for _, name := range commands {
			switch name {
			case "scan":
				hasScan = true
			case "del":
				hasDel = true
			case "keys":
				hasKeys = true
			}
		}
		if !hasScan || !hasDel {
			t.Fatalf("ClearPrefix commands = %v, want scan and del", commands)
		}
		if hasKeys {
			t.Fatalf("ClearPrefix used KEYS: %v", commands)
		}
		for _, key := range []string{"cache:a", "cache:b"} {
			if mr.Exists(key) {
				t.Fatalf("%q still exists after ClearPrefix", key)
			}
		}
		for _, key := range []string{"other", "cachex:z"} {
			if !mr.Exists(key) {
				t.Fatalf("%q was deleted by ClearPrefix", key)
			}
		}
	})
}

func TestRedisClearPrefixEscapesGlob(t *testing.T) {
	cases := []struct {
		name      string
		prefix    string
		lookalike string
	}{
		{name: "brackets", prefix: "app[1]", lookalike: "app1:k"},
		{name: "wildcards", prefix: "a*b?c", lookalike: "axbyc:k"},
		{name: "backslash", prefix: `a\b`, lookalike: "ab:k"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, mr, _ := openTestRedisStore(t, tc.prefix)
			ctx := t.Context()
			if err := Put(ctx, c, "k", "v", 0); err != nil {
				t.Fatalf("Put = %v", err)
			}
			wantKey := normalizePrefix(tc.prefix) + "k"
			if !mr.Exists(wantKey) {
				t.Fatalf("expected key %q not seeded", wantKey)
			}
			if err := mr.Set(tc.lookalike, "keep"); err != nil {
				t.Fatalf("seed lookalike %q: %v", tc.lookalike, err)
			}

			if err := c.ClearPrefix(ctx); err != nil {
				t.Fatalf("ClearPrefix = %v", err)
			}
			if mr.Exists(wantKey) {
				t.Fatalf("intended key %q still exists after ClearPrefix", wantKey)
			}
			if !mr.Exists(tc.lookalike) {
				t.Fatalf("glob lookalike %q was deleted by ClearPrefix", tc.lookalike)
			}
		})
	}
}

func TestRedisPrefixLayering(t *testing.T) {
	mr := miniredis.RunT(t)
	conn := redisTestConnection(mr.Addr())
	conn.Prefix = "app"
	mgr, err := redis.Open(t.Context(), redis.Config{
		Default:     "app",
		Connections: map[string]redis.ConnectionConfig{"app": conn},
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("redis.Open = %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	client, err := mgr.Client("app")
	if err != nil {
		t.Fatalf("Client(app) = %v", err)
	}
	c := New(NewRedis(client), "app", slog.New(slog.DiscardHandler))
	ctx := t.Context()

	if err := Put(ctx, c, "user:1", "tom", 0); err != nil {
		t.Fatalf("Put = %v", err)
	}
	if got, err := mr.Get("app:app:user:1"); err != nil || got != `"tom"` {
		t.Fatalf("layered raw key = %q, %v", got, err)
	}
	if mr.Exists("app:user:1") {
		t.Fatal("cache prefix and redis prefix must form two layers")
	}
	if got, ok, err := Get[string](ctx, c, "user:1"); err != nil || !ok || got != "tom" {
		t.Fatalf("Get = %q, %v, %v", got, ok, err)
	}
	if _, err := c.Increment(ctx, "count", 1, 0); err != nil {
		t.Fatalf("Increment = %v", err)
	}
	if got, err := mr.Get("app:app:count"); err != nil || got != "1" {
		t.Fatalf("layered counter = %q, %v", got, err)
	}
	if err := c.Forget(ctx, "user:1"); err != nil {
		t.Fatalf("Forget = %v", err)
	}
	if mr.Exists("app:app:user:1") {
		t.Fatal("Forget did not delete layered key")
	}

	if err := mr.Set("app:user:single", "keep"); err != nil {
		t.Fatalf("seed single-layer key: %v", err)
	}
	if err := mr.Set("other:key", "keep"); err != nil {
		t.Fatalf("seed unrelated key: %v", err)
	}
	if err := Put(ctx, c, "user:2", "jerry", 0); err != nil {
		t.Fatalf("Put user:2 = %v", err)
	}
	if err := c.ClearPrefix(ctx); err != nil {
		t.Fatalf("ClearPrefix = %v", err)
	}
	for _, key := range []string{"app:app:count", "app:app:user:2"} {
		if mr.Exists(key) {
			t.Fatalf("%q still exists after ClearPrefix", key)
		}
	}
	for _, key := range []string{"app:user:single", "other:key"} {
		if !mr.Exists(key) {
			t.Fatalf("%q was deleted by ClearPrefix", key)
		}
	}
}

func TestRedisClusterClearPrefix(t *testing.T) {
	addrs := strings.TrimSpace(os.Getenv("TEST_REDIS_CLUSTER_ADDRS"))
	if addrs == "" {
		t.Skip("TEST_REDIS_CLUSTER_ADDRS not set")
	}
	var nodes []string
	for _, item := range strings.Split(addrs, ",") {
		if item = strings.TrimSpace(item); item != "" {
			nodes = append(nodes, item)
		}
	}
	rcfg := redis.Config{
		Default: "default",
		Connections: map[string]redis.ConnectionConfig{
			"default": {
				Mode:          "cluster",
				Addrs:         nodes,
				DB:            0,
				PoolSize:      10,
				DialTimeout:   5 * time.Second,
				ReadTimeout:   3 * time.Second,
				WriteTimeout:  3 * time.Second,
				SlowThreshold: time.Millisecond,
			},
		},
	}
	mgr, err := redis.Open(t.Context(), rcfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("redis.Open cluster = %v", err)
	}
	defer mgr.Close()
	client, err := mgr.Client("default")
	if err != nil {
		t.Fatalf("Client(default) = %v", err)
	}
	c := New(NewRedis(client), "cache", slog.New(slog.DiscardHandler))
	ctx := t.Context()
	for _, key := range []string{"key1", "key2", "key3"} {
		if err := Put(ctx, c, key, "v", time.Minute); err != nil {
			t.Fatalf("Put %s = %v", key, err)
		}
	}
	if err := client.Raw().Set(ctx, "other", "v", 0).Err(); err != nil {
		t.Fatalf("seed other = %v", err)
	}
	if err := c.ClearPrefix(ctx); err != nil {
		t.Fatalf("ClearPrefix = %v", err)
	}
	for _, key := range []string{"key1", "key2", "key3"} {
		if ok, err := c.Has(ctx, key); err != nil || ok {
			t.Fatalf("Has %s after ClearPrefix = %v, %v", key, ok, err)
		}
	}
	if got, err := client.Raw().Get(ctx, "other").Result(); err != nil || got != "v" {
		t.Fatalf("other key = %q, %v", got, err)
	}
}

func testRedisAtomic(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	c, _, mr, _ := openTestRedisStore(t, "cache")

	t.Run("Pull returns and deletes", func(t *testing.T) {
		want := cacheTestProfile{Name: "tom"}
		if err := Put(ctx, c, "user:1", want, time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		got, ok, err := Pull[cacheTestProfile](ctx, c, "user:1")
		if err != nil || !ok || got != want {
			t.Fatalf("Pull = %+v, %v, %v", got, ok, err)
		}
		if mr.Exists("cache:user:1") {
			t.Fatal("Pull did not delete redis key")
		}
		got, ok, err = Pull[cacheTestProfile](ctx, c, "missing")
		if err != nil || ok || got != (cacheTestProfile{}) {
			t.Fatalf("Pull missing = %+v, %v, %v", got, ok, err)
		}
		if err := mr.Set("cache:bad", "{bad"); err != nil {
			t.Fatalf("seed bad json: %v", err)
		}
		if _, ok, err := Pull[cacheTestProfile](ctx, c, "bad"); err == nil || ok {
			t.Fatalf("Pull bad json = %v, %v, want error", ok, err)
		}
	})

	t.Run("concurrent Pull succeeds once", func(t *testing.T) {
		if err := Put(ctx, c, "once", "v", time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		const workers = 8
		var wg sync.WaitGroup
		var wins atomic.Int32
		errs := make(chan error, workers)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, ok, err := Pull[string](ctx, c, "once")
				if err != nil {
					errs <- err
					return
				}
				if ok {
					wins.Add(1)
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent Pull error = %v", err)
		}
		if wins.Load() != 1 {
			t.Fatalf("Pull successes = %d, want 1", wins.Load())
		}
	})

	t.Run("Increment TTL rules and errors", func(t *testing.T) {
		n, err := c.Increment(ctx, "hits", 5, time.Minute)
		if err != nil || n != 5 {
			t.Fatalf("Increment new = %d, %v", n, err)
		}
		if raw, err := mr.Get("cache:hits"); err != nil || raw != "5" {
			t.Fatalf("raw hits = %q, %v, want decimal ASCII 5", raw, err)
		}
		ttl := mr.TTL("cache:hits")
		if ttl <= 0 {
			t.Fatalf("new counter TTL = %v, want > 0", ttl)
		}

		n, err = c.Increment(ctx, "hits", -2, time.Hour)
		if err != nil || n != 3 {
			t.Fatalf("Increment existing = %d, %v", n, err)
		}
		if got := mr.TTL("cache:hits"); got != ttl {
			t.Fatalf("existing TTL changed from %v to %v", ttl, got)
		}

		n, err = c.Increment(ctx, "forever", 7, 0)
		if err != nil || n != 7 {
			t.Fatalf("Increment ttl=0 = %d, %v", n, err)
		}
		if got := mr.TTL("cache:forever"); got != 0 {
			t.Fatalf("ttl=0 counter TTL = %v, want 0", got)
		}

		n, err = c.Increment(ctx, "neg", -3, 0)
		if err != nil || n != -3 {
			t.Fatalf("Increment negative delta = %d, %v", n, err)
		}
		if raw, _ := mr.Get("cache:neg"); raw != "-3" {
			t.Fatalf("raw neg = %q, want -3", raw)
		}

		if err := mr.Set("cache:bad", "not-an-int"); err != nil {
			t.Fatalf("seed bad: %v", err)
		}
		if _, err := c.Increment(ctx, "bad", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("non-integer Increment error = %v, want ErrInvalidCounter", err)
		}
		if err := mr.Set("cache:max", strconv.FormatInt(math.MaxInt64, 10)); err != nil {
			t.Fatalf("seed max: %v", err)
		}
		if _, err := c.Increment(ctx, "max", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("overflow Increment error = %v, want ErrInvalidCounter", err)
		}
	})

	t.Run("concurrent Increment is accurate", func(t *testing.T) {
		const workers = 20
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := c.Increment(ctx, "counter", 1, time.Hour); err != nil {
					errs <- err
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent Increment error = %v", err)
		}
		if raw, err := mr.Get("cache:counter"); err != nil || raw != strconv.Itoa(workers) {
			t.Fatalf("counter = %q, %v, want %d", raw, err, workers)
		}
	})
}
