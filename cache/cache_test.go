package cache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/redis"
)

func cacheTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()

	type savedValue struct {
		value string
		set   bool
	}
	keys := make(map[string]struct{})
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "CACHE_") || strings.HasPrefix(key, "APP_") {
			keys[key] = struct{}{}
		}
	}
	for key := range values {
		keys[key] = struct{}{}
	}

	saved := make(map[string]savedValue, len(keys))
	for key := range keys {
		value, ok := os.LookupEnv(key)
		saved[key] = savedValue{value: value, set: ok}
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
	t.Cleanup(func() {
		for key, original := range saved {
			if original.set {
				_ = os.Setenv(key, original.value)
			} else {
				_ = os.Unsetenv(key)
			}
		}
	})

	for key, value := range values {
		if err := os.Setenv(key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	return config.NewEnv(filepath.Join(t.TempDir(), "missing.env"))
}

func assertErrorContains(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("error %q does not contain %q", err, part)
		}
	}
}

func deleteTestDriver(name string) {
	driversMu.Lock()
	delete(drivers, normalizeDriverName(name))
	driversMu.Unlock()
}

func TestConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		env := cacheTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		want := Config{
			Driver:          "memory",
			Prefix:          "app",
			RedisConnection: "",
			FilePath:        "storage/cache",
			DBConnection:    "",
			DBTable:         "cache_entries",
		}
		if cfg != want {
			t.Fatalf("cfg = %+v, want %+v", cfg, want)
		}
	})

	t.Run("explicit values", func(t *testing.T) {
		env := cacheTestEnv(t, map[string]string{
			"CACHE_DRIVER":           " Redis ",
			"CACHE_PREFIX":           "cache",
			"CACHE_REDIS_CONNECTION": "cache_conn",
			"CACHE_FILE_PATH":        "tmp/cache",
			"CACHE_DB_CONNECTION":    "cache_db",
			"CACHE_DB_TABLE":         "my_cache",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		want := Config{
			Driver:          "redis",
			Prefix:          "cache",
			RedisConnection: "cache_conn",
			FilePath:        "tmp/cache",
			DBConnection:    "cache_db",
			DBTable:         "my_cache",
		}
		if cfg != want {
			t.Fatalf("cfg = %+v, want %+v", cfg, want)
		}
	})

	t.Run("prefix falls back to APP_NAME then app", func(t *testing.T) {
		env := cacheTestEnv(t, map[string]string{"APP_NAME": "gin-simple-framework"})
		cfg := ConfigFromEnv(env)
		if cfg.Prefix != "gin-simple-framework" {
			t.Fatalf("Prefix = %q", cfg.Prefix)
		}

		env = cacheTestEnv(t, map[string]string{"APP_NAME": ""})
		cfg = ConfigFromEnv(env)
		if cfg.Prefix != "app" {
			t.Fatalf("empty APP_NAME Prefix = %q, want app", cfg.Prefix)
		}

		env = cacheTestEnv(t, map[string]string{"APP_NAME": "   "})
		cfg = ConfigFromEnv(env)
		if cfg.Prefix != "app" {
			t.Fatalf("blank APP_NAME Prefix = %q, want app", cfg.Prefix)
		}

		env = cacheTestEnv(t, map[string]string{
			"APP_NAME":     "gin-simple-framework",
			"CACHE_PREFIX": "explicit",
		})
		cfg = ConfigFromEnv(env)
		if cfg.Prefix != "explicit" {
			t.Fatalf("CACHE_PREFIX override = %q", cfg.Prefix)
		}

		env = cacheTestEnv(t, map[string]string{
			"APP_NAME":     "gin-simple-framework",
			"CACHE_PREFIX": "",
		})
		cfg = ConfigFromEnv(env)
		if cfg.Prefix != "" {
			t.Fatalf("explicit empty CACHE_PREFIX = %q, want empty", cfg.Prefix)
		}
	})

	t.Run("open memory without redis manager", func(t *testing.T) {
		env := cacheTestEnv(t, map[string]string{"CACHE_DRIVER": "memory"})
		cfg := ConfigFromEnv(env)
		c, err := Open(cfg, Dependencies{Env: env, Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		if err := Put(t.Context(), c, "k", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		got, ok, err := Get[string](t.Context(), c, "k")
		if err != nil || !ok || got != "v" {
			t.Fatalf("Get = %q, %v, %v", got, ok, err)
		}
	})

	t.Run("unregistered or invalid driver errors", func(t *testing.T) {
		env := cacheTestEnv(t, map[string]string{"CACHE_DRIVER": "mongo"})
		cfg := ConfigFromEnv(env)
		_, err := Open(cfg, Dependencies{Env: env})
		assertErrorContains(t, err, "mongo", "not registered")

		_, err = Open(Config{Driver: ""}, Dependencies{Env: env})
		assertErrorContains(t, err, "not registered")
	})
}

func TestDriverRegistry(t *testing.T) {
	t.Run("built-in memory and reserved names", func(t *testing.T) {
		env := cacheTestEnv(t, map[string]string{"CACHE_DRIVER": "memory"})
		c, err := Open(ConfigFromEnv(env), Dependencies{Env: env, Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatalf("Open memory = %v", err)
		}
		if c == nil {
			t.Fatal("Open memory returned nil cache")
		}

		for _, name := range []string{"memory", "MEMORY", "redis", "file", "database"} {
			err := RegisterDriver(name, func(DriverContext) (Store, error) { return NewMemory(), nil })
			if err == nil {
				t.Fatalf("RegisterDriver(%q) succeeded, want reserved error", name)
			}
			assertErrorContains(t, err, "built in")
		}
	})

	t.Run("custom driver receives DriverContext", func(t *testing.T) {
		const name = "mongo_t27"
		deleteTestDriver(name)
		t.Cleanup(func() { deleteTestDriver(name) })

		var got DriverContext
		err := RegisterDriver("Mongo_T27", func(dc DriverContext) (Store, error) {
			got = dc
			return NewMemory(), nil
		})
		if err != nil {
			t.Fatalf("RegisterDriver = %v", err)
		}

		env := cacheTestEnv(t, map[string]string{
			"CACHE_DRIVER": "MONGO_T27",
			"CACHE_PREFIX": "cfgprefix",
		})
		cfg := ConfigFromEnv(env)
		logger := slog.New(slog.DiscardHandler)
		redisMgr := &redis.Manager{}
		dbMgr := &database.Manager{}
		c, err := Open(cfg, Dependencies{Env: env, Redis: redisMgr, DB: dbMgr, Logger: logger})
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		if got.Env != env || got.Config != cfg || got.Redis != redisMgr || got.DB != dbMgr || got.Logger != logger {
			t.Fatalf("DriverContext = %+v", got)
		}
		if c.prefix != "cfgprefix:" {
			t.Fatalf("cache prefix = %q, want cfgprefix:", c.prefix)
		}
		if err := Put(t.Context(), c, "k", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
	})

	t.Run("factory errors propagate and nil store rejected", func(t *testing.T) {
		const failName = "fail_t27"
		const nilName = "nilstore_t27"
		deleteTestDriver(failName)
		deleteTestDriver(nilName)
		t.Cleanup(func() {
			deleteTestDriver(failName)
			deleteTestDriver(nilName)
		})

		if err := RegisterDriver(failName, func(DriverContext) (Store, error) {
			return nil, errors.New("boom")
		}); err != nil {
			t.Fatalf("RegisterDriver fail = %v", err)
		}
		_, err := Open(Config{Driver: failName}, Dependencies{})
		assertErrorContains(t, err, failName, "boom")

		if err := RegisterDriver(nilName, func(DriverContext) (Store, error) {
			return nil, nil
		}); err != nil {
			t.Fatalf("RegisterDriver nil = %v", err)
		}
		_, err = Open(Config{Driver: nilName}, Dependencies{})
		assertErrorContains(t, err, "nil store")
	})

	t.Run("registration validation and duplicates", func(t *testing.T) {
		factory := func(DriverContext) (Store, error) { return NewMemory(), nil }
		for _, name := range []string{"", "   ", "bad-name", "has space", "中文"} {
			if err := RegisterDriver(name, factory); err == nil {
				t.Fatalf("RegisterDriver(%q) succeeded, want error", name)
			}
		}
		const nilFactory = "nilfactory_t27"
		deleteTestDriver(nilFactory)
		if err := RegisterDriver(nilFactory, nil); err == nil {
			t.Fatal("RegisterDriver nil factory succeeded")
		}
		if _, ok := lookupDriver(nilFactory); ok {
			t.Fatal("nil factory driver was registered")
		}

		const dupName = "dup_t27"
		deleteTestDriver(dupName)
		t.Cleanup(func() { deleteTestDriver(dupName) })
		if err := RegisterDriver(dupName, factory); err != nil {
			t.Fatalf("first RegisterDriver = %v", err)
		}
		err := RegisterDriver("DUP_T27", factory)
		assertErrorContains(t, err, "already registered")
	})

	t.Run("concurrent registration is safe", func(t *testing.T) {
		const count = 20
		names := make([]string, count)
		for i := range count {
			names[i] = fmt.Sprintf("concurrent_%d_t27", i)
			deleteTestDriver(names[i])
		}
		t.Cleanup(func() {
			for _, name := range names {
				deleteTestDriver(name)
			}
		})

		var wg sync.WaitGroup
		errs := make(chan error, count)
		for _, name := range names {
			wg.Add(1)
			go func(name string) {
				defer wg.Done()
				if err := RegisterDriver(name, func(DriverContext) (Store, error) { return NewMemory(), nil }); err != nil {
					errs <- err
				}
			}(name)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent RegisterDriver error = %v", err)
		}
		for _, name := range names {
			if _, ok := lookupDriver(name); !ok {
				t.Fatalf("driver %q not registered", name)
			}
		}

		const raceName = "race_t27"
		deleteTestDriver(raceName)
		t.Cleanup(func() { deleteTestDriver(raceName) })
		var successes atomic.Int32
		for range count {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := RegisterDriver(raceName, func(DriverContext) (Store, error) { return NewMemory(), nil }); err == nil {
					successes.Add(1)
				}
			}()
		}
		wg.Wait()
		if successes.Load() != 1 {
			t.Fatalf("duplicate concurrent registrations succeeded %d times, want 1", successes.Load())
		}
	})
}

func TestPrefix(t *testing.T) {
	cases := []struct {
		name       string
		prefix     string
		wantPrefix string
		wantKey    string
	}{
		{"plain", "cache", "cache:", "cache:user:1"},
		{"trailing colon", "cache:", "cache:", "cache:user:1"},
		{"surrounding spaces", " cache ", "cache:", "cache:user:1"},
		{"internal whitespace", "my cache", "my-cache:", "my-cache:user:1"},
		{"mixed whitespace and colon", " my  app: ", "my-app:", "my-app:user:1"},
		{"multiple colons", "cache::", "cache:", "cache:user:1"},
		{"empty", "", "", "user:1"},
		{"blank", "   ", "", "user:1"},
		{"colon only", ":", "", "user:1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mem := NewMemory()
			c := New(mem, tc.prefix, nil)
			if c.prefix != tc.wantPrefix {
				t.Fatalf("prefix = %q, want %q", c.prefix, tc.wantPrefix)
			}
			if err := Put(t.Context(), c, "user:1", "v", 0); err != nil {
				t.Fatalf("Put = %v", err)
			}
			stored, ok, err := mem.Get(t.Context(), tc.wantKey)
			if err != nil || !ok {
				t.Fatalf("stored key %q missing: ok=%v err=%v", tc.wantKey, ok, err)
			}
			if string(stored) != `"v"` {
				t.Fatalf("stored value = %s", stored)
			}
		})
	}

	t.Run("ConfigFromEnv prefix reaches cache", func(t *testing.T) {
		env := cacheTestEnv(t, map[string]string{"APP_NAME": "gin-simple-framework"})
		cfg := ConfigFromEnv(env)
		c := New(NewMemory(), cfg.Prefix, nil)
		if c.prefix != "gin-simple-framework:" {
			t.Fatalf("prefix = %q", c.prefix)
		}

		env = cacheTestEnv(t, map[string]string{"APP_NAME": "", "CACHE_PREFIX": ""})
		cfg = ConfigFromEnv(env)
		mem := NewMemory()
		c = New(mem, cfg.Prefix, nil)
		if c.prefix != "" {
			t.Fatalf("empty prefix = %q", c.prefix)
		}
		if err := Put(t.Context(), c, "user:1", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if _, ok, _ := mem.Get(t.Context(), "user:1"); !ok {
			t.Fatal("empty cache prefix did not leave key unprefixed")
		}
	})

	t.Run("ClearPrefix refuses empty prefix and deletes nothing", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "", slog.New(slog.DiscardHandler))
		ctx := t.Context()
		if err := Put(ctx, c, "k", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		err := c.ClearPrefix(ctx)
		if !errors.Is(err, ErrEmptyPrefix) {
			t.Fatalf("ClearPrefix error = %v, want ErrEmptyPrefix", err)
		}
		if ok, _ := c.Has(ctx, "k"); !ok {
			t.Fatal("ClearPrefix with empty prefix deleted a key")
		}
	})

	t.Run("ClearPrefix only clears this cache prefix", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "app", nil)
		ctx := t.Context()
		for _, key := range []string{"app:a", "app:b", "apple:x", "other"} {
			if err := mem.Put(ctx, key, []byte("v"), 0); err != nil {
				t.Fatalf("seed %s: %v", key, err)
			}
		}
		if err := c.ClearPrefix(ctx); err != nil {
			t.Fatalf("ClearPrefix = %v", err)
		}
		for _, key := range []string{"app:a", "app:b"} {
			if _, ok, _ := mem.Get(ctx, key); ok {
				t.Fatalf("%q still exists after ClearPrefix", key)
			}
		}
		for _, key := range []string{"apple:x", "other"} {
			if _, ok, _ := mem.Get(ctx, key); !ok {
				t.Fatalf("%q was deleted by ClearPrefix", key)
			}
		}
	})
}

type cacheTestProfile struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

func TestGeneric(t *testing.T) {
	mem := NewMemory()
	c := New(mem, "cache", nil)
	ctx := t.Context()

	t.Run("put get round trip", func(t *testing.T) {
		want := cacheTestProfile{Name: "tom", Age: 18}
		if err := Put(ctx, c, "user:1", want, 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		got, ok, err := Get[cacheTestProfile](ctx, c, "user:1")
		if err != nil || !ok || got != want {
			t.Fatalf("Get = %+v, %v, %v", got, ok, err)
		}
		if raw, ok, _ := mem.Get(ctx, "cache:user:1"); !ok || string(raw) != `{"name":"tom","age":18}` {
			t.Fatalf("raw stored value = %q, %v", raw, ok)
		}
	})

	t.Run("miss returns zero false nil", func(t *testing.T) {
		got, ok, err := Get[cacheTestProfile](ctx, c, "missing")
		if err != nil || ok || got != (cacheTestProfile{}) {
			t.Fatalf("Get missing = %+v, %v, %v", got, ok, err)
		}
	})

	t.Run("unmarshalable value is not written", func(t *testing.T) {
		err := Put(ctx, c, "bad-value", make(chan int), 0)
		if err == nil {
			t.Fatal("Put chan returned nil error")
		}
		ok, err := c.Has(ctx, "bad-value")
		if err != nil || ok {
			t.Fatalf("Has after failed Put = %v, %v", ok, err)
		}
	})

	t.Run("bad JSON returns error", func(t *testing.T) {
		if err := mem.Put(ctx, "cache:bad-json", []byte("{bad"), 0); err != nil {
			t.Fatalf("seed bad json: %v", err)
		}
		got, ok, err := Get[cacheTestProfile](ctx, c, "bad-json")
		if err == nil || ok || got != (cacheTestProfile{}) {
			t.Fatalf("Get bad json = %+v, %v, %v", got, ok, err)
		}
	})

	t.Run("ttl expires and ttl <= 0 does not expire", func(t *testing.T) {
		if err := Put(ctx, c, "short", "v", 25*time.Millisecond); err != nil {
			t.Fatalf("Put short = %v", err)
		}
		if _, ok, err := Get[string](ctx, c, "short"); err != nil || !ok {
			t.Fatalf("immediate Get short = %v, %v", ok, err)
		}
		time.Sleep(45 * time.Millisecond)
		if _, ok, err := Get[string](ctx, c, "short"); err != nil || ok {
			t.Fatalf("expired Get short = %v, %v, want miss", ok, err)
		}

		if err := Put(ctx, c, "zero", "v", 0); err != nil {
			t.Fatalf("Put zero = %v", err)
		}
		if entry := mem.entries["cache:zero"]; !entry.expiresAt.IsZero() {
			t.Fatalf("ttl=0 expiresAt = %v, want zero", entry.expiresAt)
		}
		if err := Put(ctx, c, "negative", "v", -time.Second); err != nil {
			t.Fatalf("Put negative = %v", err)
		}
		if entry := mem.entries["cache:negative"]; !entry.expiresAt.IsZero() {
			t.Fatalf("negative ttl expiresAt = %v, want zero", entry.expiresAt)
		}
		if err := PutForever(ctx, c, "forever", "v"); err != nil {
			t.Fatalf("PutForever = %v", err)
		}
		if entry := mem.entries["cache:forever"]; !entry.expiresAt.IsZero() {
			t.Fatalf("PutForever expiresAt = %v, want zero", entry.expiresAt)
		}
	})

	t.Run("Has and Forget", func(t *testing.T) {
		if err := Put(ctx, c, "exists", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if ok, err := c.Has(ctx, "exists"); err != nil || !ok {
			t.Fatalf("Has = %v, %v", ok, err)
		}
		if err := c.Forget(ctx, "exists"); err != nil {
			t.Fatalf("Forget = %v", err)
		}
		if ok, err := c.Has(ctx, "exists"); err != nil || ok {
			t.Fatalf("Has after Forget = %v, %v", ok, err)
		}
		if err := c.Forget(ctx, "missing"); err != nil {
			t.Fatalf("Forget missing = %v", err)
		}
	})
}

func TestRememberSameKeyDifferentTypes(t *testing.T) {
	mem := NewMemory()
	c := New(mem, "cache", nil)
	ctx := t.Context()

	var mapCalls, sliceCalls atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	var gotMap map[string]int
	var mapErr error
	var gotSlice []string
	var sliceErr error

	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		gotMap, mapErr = Remember(ctx, c, "shared-types", time.Minute, func(context.Context) (map[string]int, error) {
			mapCalls.Add(1)
			time.Sleep(20 * time.Millisecond)
			return map[string]int{"a": 1}, nil
		})
	}()
	go func() {
		defer wg.Done()
		<-start
		gotSlice, sliceErr = Remember(ctx, c, "shared-types", time.Minute, func(context.Context) ([]string, error) {
			sliceCalls.Add(1)
			time.Sleep(20 * time.Millisecond)
			return []string{"x", "y"}, nil
		})
	}()
	close(start)
	wg.Wait()

	if mapErr != nil {
		t.Fatalf("map Remember error = %v", mapErr)
	}
	if sliceErr != nil {
		t.Fatalf("slice Remember error = %v", sliceErr)
	}
	if !reflect.DeepEqual(gotMap, map[string]int{"a": 1}) {
		t.Fatalf("map result = %#v", gotMap)
	}
	if !reflect.DeepEqual(gotSlice, []string{"x", "y"}) {
		t.Fatalf("slice result = %#v", gotSlice)
	}
	if mapCalls.Load() != 1 || sliceCalls.Load() != 1 {
		t.Fatalf("loader calls map=%d slice=%d, want 1 each", mapCalls.Load(), sliceCalls.Load())
	}
}

func TestRemember(t *testing.T) {
	t.Run("hit does not call loader", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
		ctx := t.Context()
		if err := Put(ctx, c, "hit", cacheTestProfile{Name: "cached"}, time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		calls := 0
		got, err := Remember(ctx, c, "hit", time.Minute, func(context.Context) (cacheTestProfile, error) {
			calls++
			return cacheTestProfile{Name: "loaded"}, nil
		})
		if err != nil || got.Name != "cached" || calls != 0 {
			t.Fatalf("Remember hit = %+v, %v, calls=%d", got, err, calls)
		}
	})

	t.Run("miss loads once and backfills", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
		ctx := t.Context()
		calls := 0
		want := cacheTestProfile{Name: "tom", Age: 18}
		got, err := Remember(ctx, c, "user:2", time.Minute, func(context.Context) (cacheTestProfile, error) {
			calls++
			return want, nil
		})
		if err != nil || got != want || calls != 1 {
			t.Fatalf("Remember miss = %+v, %v, calls=%d", got, err, calls)
		}
		entry, ok := mem.entries["cache:user:2"]
		if !ok || entry.expiresAt.IsZero() {
			t.Fatalf("backfilled entry = %+v, ok=%v", entry, ok)
		}
		got2, err := Remember(ctx, c, "user:2", time.Minute, func(context.Context) (cacheTestProfile, error) {
			calls++
			return cacheTestProfile{}, nil
		})
		if err != nil || got2 != want || calls != 1 {
			t.Fatalf("second Remember = %+v, %v, calls=%d", got2, err, calls)
		}
	})

	t.Run("RememberForever stores without expiry", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
		got, err := RememberForever(t.Context(), c, "forever", func(context.Context) (string, error) {
			return "v", nil
		})
		if err != nil || got != "v" {
			t.Fatalf("RememberForever = %q, %v", got, err)
		}
		if entry := mem.entries["cache:forever"]; !entry.expiresAt.IsZero() {
			t.Fatalf("expiresAt = %v, want zero", entry.expiresAt)
		}
	})

	t.Run("loader error is not cached and all waiters get error", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
		ctx := t.Context()
		boom := errors.New("loader boom")
		started := make(chan struct{})
		release := make(chan struct{})
		var calls atomic.Int32
		loader := func(context.Context) (string, error) {
			calls.Add(1)
			close(started)
			<-release
			return "", boom
		}

		const workers = 5
		var wg sync.WaitGroup
		errs := make([]error, workers)
		for i := range workers {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				_, errs[i] = Remember(ctx, c, "err-key", time.Minute, loader)
			}(i)
		}
		<-started
		time.Sleep(40 * time.Millisecond)
		close(release)
		wg.Wait()

		if calls.Load() != 1 {
			t.Fatalf("loader calls = %d, want 1", calls.Load())
		}
		for i, err := range errs {
			if !errors.Is(err, boom) {
				t.Fatalf("waiter %d error = %v, want boom", i, err)
			}
		}
		if ok, _ := c.Has(ctx, "err-key"); ok {
			t.Fatal("loader error wrote cache entry")
		}
	})

	t.Run("loader panic is recovered and singleflight recovers", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
		ctx := t.Context()
		var calls atomic.Int32
		_, err := Remember(ctx, c, "panic-key", time.Minute, func(context.Context) (string, error) {
			calls.Add(1)
			panic("boom panic")
		})
		assertErrorContains(t, err, "boom panic")
		if calls.Load() != 1 {
			t.Fatalf("panic loader calls = %d", calls.Load())
		}

		got, err := Remember(ctx, c, "panic-key", time.Minute, func(context.Context) (string, error) {
			calls.Add(1)
			return "ok", nil
		})
		if err != nil || got != "ok" || calls.Load() != 2 {
			t.Fatalf("retry Remember = %q, %v, calls=%d", got, err, calls.Load())
		}
	})

	t.Run("concurrent same key executes loader once", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
		ctx := t.Context()
		var calls atomic.Int32
		const workers = 10
		start := make(chan struct{})
		results := make([]string, workers)
		errs := make([]error, workers)
		var wg sync.WaitGroup
		for i := range workers {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				results[i], errs[i] = Remember(ctx, c, "shared", time.Minute, func(context.Context) (string, error) {
					calls.Add(1)
					time.Sleep(20 * time.Millisecond)
					return "value", nil
				})
			}(i)
		}
		close(start)
		wg.Wait()
		if calls.Load() != 1 {
			t.Fatalf("loader calls = %d, want 1", calls.Load())
		}
		for i := range workers {
			if errs[i] != nil || results[i] != "value" {
				t.Fatalf("worker %d = %q, %v", i, results[i], errs[i])
			}
		}
	})

	t.Run("different keys do not block each other", func(t *testing.T) {
		c := New(NewMemory(), "cache", nil)
		ctx := t.Context()
		started := make(chan struct{})
		release := make(chan struct{})
		doneA := make(chan error, 1)
		go func() {
			_, err := Remember(ctx, c, "key-a", time.Minute, func(context.Context) (string, error) {
				close(started)
				<-release
				return "a", nil
			})
			doneA <- err
		}()
		<-started
		got, err := Remember(ctx, c, "key-b", time.Minute, func(context.Context) (string, error) {
			return "b", nil
		})
		if err != nil || got != "b" {
			t.Fatalf("Remember key-b = %q, %v", got, err)
		}
		close(release)
		if err := <-doneA; err != nil {
			t.Fatalf("Remember key-a = %v", err)
		}
	})

	t.Run("store read error prevents loader", func(t *testing.T) {
		boom := errors.New("store get boom")
		c := New(&failingStore{getErr: boom}, "cache", slog.New(slog.DiscardHandler))
		calls := 0
		_, err := Remember(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) {
			calls++
			return "v", nil
		})
		if !errors.Is(err, boom) || calls != 0 {
			t.Fatalf("Remember error = %v, calls=%d", err, calls)
		}
	})
}

func TestAtomic(t *testing.T) {
	ctx := t.Context()

	t.Run("Pull returns and deletes", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
		want := cacheTestProfile{Name: "tom"}
		if err := Put(ctx, c, "user:1", want, time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		got, ok, err := Pull[cacheTestProfile](ctx, c, "user:1")
		if err != nil || !ok || got != want {
			t.Fatalf("Pull = %+v, %v, %v", got, ok, err)
		}
		if _, ok, err := Get[cacheTestProfile](ctx, c, "user:1"); err != nil || ok {
			t.Fatalf("Get after Pull = %v, %v", ok, err)
		}
		got, ok, err = Pull[cacheTestProfile](ctx, c, "missing")
		if err != nil || ok || got != (cacheTestProfile{}) {
			t.Fatalf("Pull missing = %+v, %v, %v", got, ok, err)
		}
		if err := mem.Put(ctx, "cache:bad", []byte("{bad"), 0); err != nil {
			t.Fatalf("seed bad: %v", err)
		}
		if _, ok, err := Pull[cacheTestProfile](ctx, c, "bad"); err == nil || ok {
			t.Fatalf("Pull bad json = %v, %v, want error", ok, err)
		}
	})

	t.Run("concurrent Pull succeeds once", func(t *testing.T) {
		c := New(NewMemory(), "cache", nil)
		if err := Put(ctx, c, "once", "v", time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		const workers = 10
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

	t.Run("Increment sets new ttl and preserves existing ttl", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
		n, err := c.Increment(ctx, "hits", 5, time.Minute)
		if err != nil || n != 5 {
			t.Fatalf("Increment new = %d, %v", n, err)
		}
		entry := mem.entries["cache:hits"]
		if string(entry.data) != "5" {
			t.Fatalf("stored counter = %q, want decimal ASCII 5", entry.data)
		}
		if entry.expiresAt.IsZero() {
			t.Fatal("new counter has no TTL")
		}
		firstExpiry := entry.expiresAt

		n, err = c.Increment(ctx, "hits", -2, time.Hour)
		if err != nil || n != 3 {
			t.Fatalf("Increment existing = %d, %v", n, err)
		}
		entry = mem.entries["cache:hits"]
		if !entry.expiresAt.Equal(firstExpiry) {
			t.Fatalf("existing ttl changed from %v to %v", firstExpiry, entry.expiresAt)
		}

		n, err = c.Increment(ctx, "forever", -3, 0)
		if err != nil || n != -3 {
			t.Fatalf("Increment forever = %d, %v", n, err)
		}
		if entry := mem.entries["cache:forever"]; !entry.expiresAt.IsZero() {
			t.Fatalf("ttl<=0 counter expiresAt = %v, want zero", entry.expiresAt)
		}
	})

	t.Run("Increment rejects non-integer and overflow", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
		if err := mem.Put(ctx, "cache:bad", []byte("not-an-int"), 0); err != nil {
			t.Fatalf("seed bad: %v", err)
		}
		if _, err := c.Increment(ctx, "bad", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("non-integer Increment error = %v, want ErrInvalidCounter", err)
		}
		if err := mem.Put(ctx, "cache:max", []byte(strconv.FormatInt(math.MaxInt64, 10)), 0); err != nil {
			t.Fatalf("seed max: %v", err)
		}
		if _, err := c.Increment(ctx, "max", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("overflow Increment error = %v, want ErrInvalidCounter", err)
		}
	})

	t.Run("concurrent Increment is accurate", func(t *testing.T) {
		mem := NewMemory()
		c := New(mem, "cache", nil)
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
		entry, ok := mem.entries["cache:counter"]
		if !ok {
			t.Fatal("counter missing")
		}
		if string(entry.data) != strconv.Itoa(workers) {
			t.Fatalf("counter = %q, want %d", entry.data, workers)
		}
	})

	t.Run("RedisStore", testRedisAtomic)
	t.Run("FileStore", testFileAtomic)
}

type failingStore struct {
	getErr       error
	putErr       error
	deleteErr    error
	pullErr      error
	incrementErr error
	clearErr     error
}

func (s *failingStore) Get(context.Context, string) ([]byte, bool, error) {
	return nil, false, s.getErr
}

func (s *failingStore) Put(context.Context, string, []byte, time.Duration) error {
	return s.putErr
}

func (s *failingStore) Delete(context.Context, string) error {
	return s.deleteErr
}

func (s *failingStore) Pull(context.Context, string) ([]byte, bool, error) {
	return nil, false, s.pullErr
}

func (s *failingStore) Increment(context.Context, string, int64, time.Duration) (int64, error) {
	return 0, s.incrementErr
}

func (s *failingStore) ClearPrefix(context.Context, string) error {
	return s.clearErr
}

type cacheLogRecord struct {
	level   slog.Level
	message string
	attrs   map[string]any
}

type cacheLogState struct {
	mu      sync.Mutex
	records []cacheLogRecord
}

func (s *cacheLogState) snapshot() []cacheLogRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]cacheLogRecord(nil), s.records...)
}

func (s *cacheLogState) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = nil
}

type cacheLogHandler struct {
	state *cacheLogState
	base  []slog.Attr
}

func newCacheLogHandler() (*cacheLogHandler, *cacheLogState) {
	state := &cacheLogState{}
	return &cacheLogHandler{state: state}, state
}

func (h *cacheLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *cacheLogHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := make(map[string]any, len(h.base)+r.NumAttrs())
	for _, a := range h.base {
		attrs[a.Key] = a.Value.Any()
	}
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Any()
		return true
	})
	h.state.mu.Lock()
	h.state.records = append(h.state.records, cacheLogRecord{
		level:   r.Level,
		message: r.Message,
		attrs:   attrs,
	})
	h.state.mu.Unlock()
	return nil
}

func (h *cacheLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &cacheLogHandler{
		state: h.state,
		base:  append(append([]slog.Attr(nil), h.base...), attrs...),
	}
}

func (h *cacheLogHandler) WithGroup(string) slog.Handler { return h }

func assertLogRecord(t *testing.T, rec cacheLogRecord, op, key string, wantErr error) {
	t.Helper()
	if rec.level != slog.LevelError {
		t.Fatalf("log level = %v, want ERROR", rec.level)
	}
	if rec.attrs["component"] != "cache" {
		t.Fatalf("component = %v, want cache", rec.attrs["component"])
	}
	if rec.attrs["op"] != op {
		t.Fatalf("op = %v, want %q", rec.attrs["op"], op)
	}
	if gotKey, _ := rec.attrs["key"].(string); !strings.Contains(gotKey, key) {
		t.Fatalf("key = %v, want contains %q", rec.attrs["key"], key)
	}
	if gotErr, ok := rec.attrs["err"].(error); !ok || !errors.Is(gotErr, wantErr) {
		t.Fatalf("err = %v, want %v", rec.attrs["err"], wantErr)
	}
	if _, ok := rec.attrs["value"]; ok {
		t.Fatalf("log record contains value attr: %v", rec.attrs)
	}
	if len(rec.attrs) != 4 {
		t.Fatalf("unexpected attrs: %v", rec.attrs)
	}
}

func TestLog(t *testing.T) {
	ctx := t.Context()

	t.Run("store, encode, and loader errors log fields without values", func(t *testing.T) {
		handler, state := newCacheLogHandler()
		logger := slog.New(handler)
		boom := errors.New("store boom")
		store := &failingStore{
			getErr:       boom,
			putErr:       boom,
			deleteErr:    boom,
			pullErr:      boom,
			incrementErr: boom,
			clearErr:     boom,
		}
		c := New(store, "app", logger)

		if _, _, err := Get[string](ctx, c, "user:1"); !errors.Is(err, boom) {
			t.Fatalf("Get error = %v", err)
		}
		if _, err := c.Has(ctx, "user:2"); !errors.Is(err, boom) {
			t.Fatalf("Has error = %v", err)
		}
		if err := c.Forget(ctx, "user:3"); !errors.Is(err, boom) {
			t.Fatalf("Forget error = %v", err)
		}
		if _, _, err := Pull[string](ctx, c, "user:4"); !errors.Is(err, boom) {
			t.Fatalf("Pull error = %v", err)
		}
		if _, err := c.Increment(ctx, "user:5", 1, time.Minute); !errors.Is(err, boom) {
			t.Fatalf("Increment error = %v", err)
		}
		if err := c.ClearPrefix(ctx); !errors.Is(err, boom) {
			t.Fatalf("ClearPrefix error = %v", err)
		}
		if _, err := Remember(ctx, c, "user:6", time.Minute, func(context.Context) (string, error) {
			t.Fatal("loader must not run after store read error")
			return "", nil
		}); !errors.Is(err, boom) {
			t.Fatalf("Remember read error = %v", err)
		}
		if err := Put(ctx, c, "user:7", "secret-value-xyz", time.Minute); !errors.Is(err, boom) {
			t.Fatalf("Put store error = %v", err)
		}
		if err := Put(ctx, c, "user:8", make(chan int), time.Minute); err == nil {
			t.Fatal("Put marshal error = nil")
		}
		loaderErr := errors.New("loader boom")
		memCache := New(NewMemory(), "app", logger)
		if _, err := Remember(ctx, memCache, "user:9", time.Minute, func(context.Context) (string, error) {
			return "secret-value-xyz", loaderErr
		}); !errors.Is(err, loaderErr) {
			t.Fatalf("Remember loader error = %v", err)
		}
		putFailCache := New(&failingStore{putErr: boom}, "app", logger)
		if _, err := Remember(ctx, putFailCache, "user:10", time.Minute, func(context.Context) (string, error) {
			return "secret-value-xyz", nil
		}); !errors.Is(err, boom) {
			t.Fatalf("Remember put error = %v", err)
		}

		records := state.snapshot()
		wantOps := []string{"get", "has", "forget", "pull", "increment", "clear_prefix", "remember", "put", "put", "remember", "remember"}
		wantKeys := []string{"user:1", "user:2", "user:3", "user:4", "user:5", "app:", "user:6", "user:7", "user:8", "user:9", "user:10"}
		wantErrs := []error{boom, boom, boom, boom, boom, boom, boom, boom, nil, loaderErr, boom}
		if len(records) != len(wantOps) {
			t.Fatalf("records = %d, want %d: %+v", len(records), len(wantOps), records)
		}
		for i, rec := range records {
			wantErr := wantErrs[i]
			if wantErr == nil {
				if rec.attrs["err"] == nil {
					t.Fatalf("record %d missing err", i)
				}
				if _, ok := rec.attrs["err"].(error); !ok {
					t.Fatalf("record %d err type = %T", i, rec.attrs["err"])
				}
			} else {
				assertLogRecord(t, rec, wantOps[i], wantKeys[i], wantErr)
				continue
			}
			if rec.attrs["op"] != wantOps[i] {
				t.Fatalf("record %d op = %v, want %v", i, rec.attrs["op"], wantOps[i])
			}
			if gotKey, _ := rec.attrs["key"].(string); !strings.Contains(gotKey, wantKeys[i]) {
				t.Fatalf("record %d key = %v, want contains %q", i, rec.attrs["key"], wantKeys[i])
			}
			if rec.attrs["component"] != "cache" {
				t.Fatalf("record %d component = %v", i, rec.attrs["component"])
			}
		}
		text := fmt.Sprintf("%+v", records)
		if strings.Contains(text, "secret-value-xyz") {
			t.Fatalf("logs leaked value: %s", text)
		}
	})

	t.Run("successful operations are silent", func(t *testing.T) {
		handler, state := newCacheLogHandler()
		c := New(NewMemory(), "app", slog.New(handler))
		if err := Put(ctx, c, "k", "secret-value-xyz", time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if v, ok, err := Get[string](ctx, c, "k"); err != nil || !ok || v != "secret-value-xyz" {
			t.Fatalf("Get = %q, %v, %v", v, ok, err)
		}
		if _, err := c.Has(ctx, "k"); err != nil {
			t.Fatalf("Has = %v", err)
		}
		if _, _, err := Pull[string](ctx, c, "k"); err != nil {
			t.Fatalf("Pull = %v", err)
		}
		if _, err := c.Increment(ctx, "n", 1, time.Minute); err != nil {
			t.Fatalf("Increment = %v", err)
		}
		if err := c.Forget(ctx, "n"); err != nil {
			t.Fatalf("Forget = %v", err)
		}
		if err := c.ClearPrefix(ctx); err != nil {
			t.Fatalf("ClearPrefix = %v", err)
		}
		if _, err := Remember(ctx, c, "remember", time.Minute, func(context.Context) (string, error) {
			return "v", nil
		}); err != nil {
			t.Fatalf("Remember = %v", err)
		}
		if records := state.snapshot(); len(records) != 0 {
			t.Fatalf("successful operations logged %+v", records)
		}
	})

	t.Run("nil logger falls back without panic", func(t *testing.T) {
		c := New(NewMemory(), "app", nil)
		if err := Put(ctx, c, "k", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if got, ok, err := Get[string](ctx, c, "k"); err != nil || !ok || got != "v" {
			t.Fatalf("Get = %q, %v, %v", got, ok, err)
		}
	})
}

func TestMemory(t *testing.T) {
	ctx := t.Context()

	t.Run("put get delete and byte copies", func(t *testing.T) {
		mem := NewMemory()
		input := []byte("v1")
		if err := mem.Put(ctx, "k", input, 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		input[0] = 'X'
		got, ok, err := mem.Get(ctx, "k")
		if err != nil || !ok || !reflect.DeepEqual(got, []byte("v1")) {
			t.Fatalf("Get after input mutation = %q, %v, %v", got, ok, err)
		}
		got[0] = 'Y'
		again, ok, err := mem.Get(ctx, "k")
		if err != nil || !ok || !reflect.DeepEqual(again, []byte("v1")) {
			t.Fatalf("Get after output mutation = %q, %v, %v", again, ok, err)
		}
		if err := mem.Delete(ctx, "k"); err != nil {
			t.Fatalf("Delete = %v", err)
		}
		if _, ok, err := mem.Get(ctx, "k"); err != nil || ok {
			t.Fatalf("Get after Delete = %v, %v", ok, err)
		}
		if err := mem.Delete(ctx, "missing"); err != nil {
			t.Fatalf("Delete missing = %v", err)
		}
		if _, ok, err := mem.Pull(ctx, "missing"); err != nil || ok {
			t.Fatalf("Pull missing = %v, %v", ok, err)
		}
	})

	t.Run("ttl lazy expiration", func(t *testing.T) {
		mem := NewMemory()
		if err := mem.Put(ctx, "short", []byte("v"), 25*time.Millisecond); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if _, ok, err := mem.Get(ctx, "short"); err != nil || !ok {
			t.Fatalf("immediate Get = %v, %v", ok, err)
		}
		time.Sleep(45 * time.Millisecond)
		if _, ok, err := mem.Get(ctx, "short"); err != nil || ok {
			t.Fatalf("expired Get = %v, %v, want miss", ok, err)
		}
		if _, exists := mem.entries["short"]; exists {
			t.Fatal("expired entry was not lazily deleted")
		}

		if err := mem.Put(ctx, "forever", []byte("v"), 0); err != nil {
			t.Fatalf("Put forever = %v", err)
		}
		if entry := mem.entries["forever"]; !entry.expiresAt.IsZero() {
			t.Fatalf("ttl=0 expiresAt = %v", entry.expiresAt)
		}

		if err := mem.Put(ctx, "pull-expire", []byte("v"), 20*time.Millisecond); err != nil {
			t.Fatalf("Put pull-expire = %v", err)
		}
		time.Sleep(40 * time.Millisecond)
		if _, ok, err := mem.Pull(ctx, "pull-expire"); err != nil || ok {
			t.Fatalf("Pull expired = %v, %v, want miss", ok, err)
		}
		if _, exists := mem.entries["pull-expire"]; exists {
			t.Fatal("expired Pull entry was not deleted")
		}
	})

	t.Run("pull deletes existing entry", func(t *testing.T) {
		mem := NewMemory()
		if err := mem.Put(ctx, "k", []byte("v"), 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		got, ok, err := mem.Pull(ctx, "k")
		if err != nil || !ok || string(got) != "v" {
			t.Fatalf("Pull = %q, %v, %v", got, ok, err)
		}
		if _, ok, _ := mem.Get(ctx, "k"); ok {
			t.Fatal("Pull did not delete key")
		}
	})

	t.Run("increment rules", func(t *testing.T) {
		mem := NewMemory()
		n, err := mem.Increment(ctx, "n", 4, time.Minute)
		if err != nil || n != 4 {
			t.Fatalf("new Increment = %d, %v", n, err)
		}
		entry := mem.entries["n"]
		if string(entry.data) != "4" {
			t.Fatalf("stored = %q, want decimal ASCII 4", entry.data)
		}
		if entry.expiresAt.IsZero() {
			t.Fatal("new increment missing ttl")
		}
		expiry := entry.expiresAt

		n, err = mem.Increment(ctx, "n", -1, time.Hour)
		if err != nil || n != 3 {
			t.Fatalf("existing Increment = %d, %v", n, err)
		}
		if entry := mem.entries["n"]; !entry.expiresAt.Equal(expiry) {
			t.Fatalf("existing ttl changed from %v to %v", expiry, entry.expiresAt)
		}

		n, err = mem.Increment(ctx, "zero", 7, 0)
		if err != nil || n != 7 {
			t.Fatalf("ttl=0 Increment = %d, %v", n, err)
		}
		if entry := mem.entries["zero"]; !entry.expiresAt.IsZero() {
			t.Fatalf("ttl=0 expiresAt = %v", entry.expiresAt)
		}

		if err := mem.Put(ctx, "bad", []byte("abc"), 0); err != nil {
			t.Fatalf("%v", err)
		}
		if _, err := mem.Increment(ctx, "bad", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("non-integer error = %v", err)
		}
		if err := mem.Put(ctx, "max", []byte(strconv.FormatInt(math.MaxInt64, 10)), 0); err != nil {
			t.Fatalf("%v", err)
		}
		if _, err := mem.Increment(ctx, "max", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("overflow error = %v", err)
		}

		if err := mem.Put(ctx, "expired-counter", []byte("10"), 20*time.Millisecond); err != nil {
			t.Fatalf("%v", err)
		}
		time.Sleep(40 * time.Millisecond)
		n, err = mem.Increment(ctx, "expired-counter", 2, time.Minute)
		if err != nil || n != 2 {
			t.Fatalf("expired counter Increment = %d, %v, want 2", n, err)
		}
		if mem.entries["expired-counter"].expiresAt.IsZero() {
			t.Fatal("recreated counter missing new ttl")
		}
	})

	t.Run("clear prefix", func(t *testing.T) {
		mem := NewMemory()
		for _, key := range []string{"app:a", "app:b", "apple", "other"} {
			if err := mem.Put(ctx, key, []byte("v"), 0); err != nil {
				t.Fatalf("%v", err)
			}
		}
		if err := mem.ClearPrefix(ctx, "app:"); err != nil {
			t.Fatalf("ClearPrefix = %v", err)
		}
		for _, key := range []string{"app:a", "app:b"} {
			if _, ok, _ := mem.Get(ctx, key); ok {
				t.Fatalf("%q not deleted", key)
			}
		}
		for _, key := range []string{"apple", "other"} {
			if _, ok, _ := mem.Get(ctx, key); !ok {
				t.Fatalf("%q wrongly deleted", key)
			}
		}
		if err := mem.ClearPrefix(ctx, ""); err != nil {
			t.Fatalf("ClearPrefix all = %v", err)
		}
		if len(mem.entries) != 0 {
			t.Fatalf("entries after empty prefix clear = %d", len(mem.entries))
		}
	})

	t.Run("concurrent operations", func(t *testing.T) {
		mem := NewMemory()
		const workers = 20
		var wg sync.WaitGroup
		errs := make(chan error, workers*2)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := mem.Increment(ctx, "counter", 1, time.Hour); err != nil {
					errs <- err
				}
				if err := mem.Put(ctx, "shared", []byte("v"), time.Minute); err != nil {
					errs <- err
				}
				if _, _, err := mem.Get(ctx, "shared"); err != nil {
					errs <- err
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent error = %v", err)
		}
		got, ok, err := mem.Get(ctx, "counter")
		if err != nil || !ok || string(got) != strconv.Itoa(workers) {
			t.Fatalf("counter = %q, %v, %v, want %d", got, ok, err, workers)
		}
	})
}
