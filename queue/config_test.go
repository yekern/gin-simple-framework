package queue

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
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
			RedisConnection: "default",
			DBConnection:    "default",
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
