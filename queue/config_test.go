package queue

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/redis"
)

func queueTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()

	type savedValue struct {
		value string
		set   bool
	}
	keys := make(map[string]struct{})
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "QUEUE_") || strings.HasPrefix(key, "APP_") {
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

func TestMultiConnectionDefaults(t *testing.T) {
	ctx := context.Background()
	discard := slog.New(slog.DiscardHandler)

	t.Run("redis follows manager default and explicit connection", func(t *testing.T) {
		primaryMini := miniredis.RunT(t)
		queueMini := miniredis.RunT(t)
		mgr := openQueueRedisManager(t, "primary", map[string]redis.ConnectionConfig{
			"primary": queueRedisConnection(primaryMini.Addr(), ""),
			"queue":   queueRedisConnection(queueMini.Addr(), ""),
		})

		for _, tc := range []struct {
			name   string
			values map[string]string
		}{
			{
				name:   "unset",
				values: map[string]string{"QUEUE_DRIVER": "redis"},
			},
			{
				name: "empty",
				values: map[string]string{
					"QUEUE_DRIVER":           "redis",
					"QUEUE_REDIS_CONNECTION": "",
				},
			},
		} {
			env := queueTestEnv(t, tc.values)
			cfg := ConfigFromEnv(env)
			if cfg.RedisConnection != "" {
				t.Fatalf("%s: RedisConnection = %q, want empty", tc.name, cfg.RedisConnection)
			}
			q, err := Open(cfg, Dependencies{Redis: mgr}, corePlainJob{})
			if err != nil {
				t.Fatalf("%s: Open = %v", tc.name, err)
			}
			if _, err := q.Dispatch(ctx, corePlainJob{Name: tc.name}); err != nil {
				t.Fatalf("%s: Dispatch = %v", tc.name, err)
			}
			if !primaryMini.Exists("queues:{default}:payloads") {
				t.Fatalf("%s: job not stored in manager default connection; keys=%v", tc.name, primaryMini.Keys())
			}
			if len(queueMini.Keys()) != 0 {
				t.Fatalf("%s: non-default connection untouched, keys=%v", tc.name, queueMini.Keys())
			}
		}

		primaryMini.FlushAll()
		queueMini.FlushAll()
		env := queueTestEnv(t, map[string]string{
			"QUEUE_DRIVER":           "redis",
			"QUEUE_REDIS_CONNECTION": "queue",
		})
		cfg := ConfigFromEnv(env)
		if cfg.RedisConnection != "queue" {
			t.Fatalf("explicit RedisConnection = %q, want queue", cfg.RedisConnection)
		}
		q, err := Open(cfg, Dependencies{Redis: mgr}, corePlainJob{})
		if err != nil {
			t.Fatalf("Open explicit = %v", err)
		}
		if _, err := q.Dispatch(ctx, corePlainJob{Name: "explicit"}); err != nil {
			t.Fatalf("Dispatch explicit = %v", err)
		}
		if !queueMini.Exists("queues:{default}:payloads") {
			t.Fatalf("explicit job not stored in queue connection; keys=%v", queueMini.Keys())
		}
		if len(primaryMini.Keys()) != 0 {
			t.Fatalf("explicit job written to manager default connection; keys=%v", primaryMini.Keys())
		}
	})

	t.Run("database follows manager default and explicit connection", func(t *testing.T) {
		mgr, err := database.Open(ctx, database.Config{
			Default:  "primary",
			Timezone: "Asia/Shanghai",
			Connections: map[string]database.ConnectionConfig{
				"primary": {Driver: "sqlite", Database: filepath.Join(t.TempDir(), "primary.db"), MaxOpenConns: 1, MaxIdleConns: 1},
				"queue":   {Driver: "sqlite", Database: filepath.Join(t.TempDir(), "queue.db"), MaxOpenConns: 1, MaxIdleConns: 1},
			},
		}, discard)
		if err != nil {
			t.Fatalf("database.Open = %v", err)
		}
		t.Cleanup(func() { _ = mgr.Close() })

		primaryDB, err := mgr.DB("primary")
		if err != nil {
			t.Fatalf("DB(primary) = %v", err)
		}
		queueDB, err := mgr.DB("queue")
		if err != nil {
			t.Fatalf("DB(queue) = %v", err)
		}
		if err := CreateTable(ctx, database.NewSchema(ctx, primaryDB), ""); err != nil {
			t.Fatalf("CreateTable(primary) = %v", err)
		}
		if err := CreateTable(ctx, database.NewSchema(ctx, queueDB), ""); err != nil {
			t.Fatalf("CreateTable(queue) = %v", err)
		}

		for _, tc := range []struct {
			name   string
			values map[string]string
		}{
			{
				name:   "unset",
				values: map[string]string{"QUEUE_DRIVER": "database"},
			},
			{
				name: "empty",
				values: map[string]string{
					"QUEUE_DRIVER":        "database",
					"QUEUE_DB_CONNECTION": "",
				},
			},
		} {
			env := queueTestEnv(t, tc.values)
			cfg := ConfigFromEnv(env)
			if cfg.DBConnection != "" {
				t.Fatalf("%s: DBConnection = %q, want empty", tc.name, cfg.DBConnection)
			}
			q, err := Open(cfg, Dependencies{DB: mgr}, corePlainJob{})
			if err != nil {
				t.Fatalf("%s: Open = %v", tc.name, err)
			}
			if _, err := q.Dispatch(ctx, corePlainJob{Name: tc.name}); err != nil {
				t.Fatalf("%s: Dispatch = %v", tc.name, err)
			}
		}
		if n := dbScalarInt(t, primaryDB, "SELECT COUNT(*) FROM queue_jobs"); n != 2 {
			t.Fatalf("primary rows = %d, want 2", n)
		}
		if n := dbScalarInt(t, queueDB, "SELECT COUNT(*) FROM queue_jobs"); n != 0 {
			t.Fatalf("queue rows = %d, want 0", n)
		}

		env := queueTestEnv(t, map[string]string{
			"QUEUE_DRIVER":        "database",
			"QUEUE_DB_CONNECTION": "queue",
		})
		cfg := ConfigFromEnv(env)
		if cfg.DBConnection != "queue" {
			t.Fatalf("explicit DBConnection = %q, want queue", cfg.DBConnection)
		}
		q, err := Open(cfg, Dependencies{DB: mgr}, corePlainJob{})
		if err != nil {
			t.Fatalf("Open explicit = %v", err)
		}
		if _, err := q.Dispatch(ctx, corePlainJob{Name: "explicit"}); err != nil {
			t.Fatalf("Dispatch explicit = %v", err)
		}
		if n := dbScalarInt(t, queueDB, "SELECT COUNT(*) FROM queue_jobs"); n != 1 {
			t.Fatalf("queue rows = %d, want 1", n)
		}
		if n := dbScalarInt(t, primaryDB, "SELECT COUNT(*) FROM queue_jobs"); n != 2 {
			t.Fatalf("primary rows = %d, want 2", n)
		}
	})
}

func TestConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		env := queueTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		want := Config{
			Driver:          "redis",
			Queue:           "default",
			RedisConnection: "",
			DBConnection:    "",
			DBTable:         "queue_jobs",
			MaxAttempts:     3,
			Timeout:         60 * time.Second,
			Backoff:         10 * time.Second,
			DLQ:             "failed",
			PollInterval:    time.Second,
		}
		if cfg != want {
			t.Fatalf("cfg = %+v, want %+v", cfg, want)
		}
	})

	t.Run("explicit values", func(t *testing.T) {
		env := queueTestEnv(t, map[string]string{
			"QUEUE_DRIVER":           " Redis ",
			"QUEUE_NAME":             "high",
			"QUEUE_REDIS_CONNECTION": "queue",
			"QUEUE_DB_CONNECTION":    "primary",
			"QUEUE_DB_TABLE":         "jobs_2",
			"QUEUE_MAX_ATTEMPTS":     "7",
			"QUEUE_TIMEOUT":          "45s",
			"QUEUE_BACKOFF":          "3s",
			"QUEUE_DLQ":              "dead",
			"QUEUE_POLL_INTERVAL":    "250ms",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		want := Config{
			Driver:          "redis",
			Queue:           "high",
			RedisConnection: "queue",
			DBConnection:    "primary",
			DBTable:         "jobs_2",
			MaxAttempts:     7,
			Timeout:         45 * time.Second,
			Backoff:         3 * time.Second,
			DLQ:             "dead",
			PollInterval:    250 * time.Millisecond,
		}
		if cfg != want {
			t.Fatalf("cfg = %+v, want %+v", cfg, want)
		}
	})

	t.Run("explicit empty dlq disables dead letter queue", func(t *testing.T) {
		env := queueTestEnv(t, map[string]string{"QUEUE_DLQ": ""})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.DLQ != "" {
			t.Fatalf("DLQ = %q, want empty", cfg.DLQ)
		}
	})

	t.Run("invalid values are recorded in env error", func(t *testing.T) {
		env := queueTestEnv(t, map[string]string{
			"QUEUE_MAX_ATTEMPTS":  "abc",
			"QUEUE_TIMEOUT":       "soon",
			"QUEUE_BACKOFF":       "later",
			"QUEUE_POLL_INTERVAL": "sometimes",
		})
		cfg := ConfigFromEnv(env)
		assertErrorContains(t, env.Err(),
			"QUEUE_MAX_ATTEMPTS",
			"QUEUE_TIMEOUT",
			"QUEUE_BACKOFF",
			"QUEUE_POLL_INTERVAL",
		)
		if cfg.MaxAttempts != 3 || cfg.Timeout != 60*time.Second || cfg.Backoff != 10*time.Second || cfg.PollInterval != time.Second {
			t.Fatalf("invalid values should fall back to defaults: %+v", cfg)
		}
	})
}
