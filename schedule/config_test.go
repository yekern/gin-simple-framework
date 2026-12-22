package schedule

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

func scheduleTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()

	type savedValue struct {
		value string
		set   bool
	}
	keys := make(map[string]struct{})
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "APP_") || strings.HasPrefix(key, "SCHEDULE_") || key == "TIMEZONE" {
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

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestConfig(t *testing.T) {
	t.Run("defaults from env", func(t *testing.T) {
		env := scheduleTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("Timezone = %q, want Asia/Shanghai", cfg.Timezone)
		}
		if cfg.Environment != "production" {
			t.Fatalf("Environment = %q, want production", cfg.Environment)
		}
		if cfg.Timeout != 0 {
			t.Fatalf("Timeout = %s, want 0", cfg.Timeout)
		}
		if cfg.WorkDir != "." {
			t.Fatalf("WorkDir = %q, want .", cfg.WorkDir)
		}
		if cfg.LockPrefix != "schedule" {
			t.Fatalf("LockPrefix = %q, want schedule", cfg.LockPrefix)
		}
		if cfg.Queue != nil || cfg.Locker != nil || cfg.Logger != nil || cfg.Output != nil || cfg.Now != nil {
			t.Fatalf("memory-only fields should be nil: %+v", cfg)
		}
	})

	t.Run("explicit values", func(t *testing.T) {
		env := scheduleTestEnv(t, map[string]string{
			"APP_TIMEZONE":         "UTC",
			"APP_ENV":              "local",
			"SCHEDULE_TIMEOUT":     "5m",
			"SCHEDULE_WORK_DIR":    "/var/tmp/sched",
			"SCHEDULE_LOCK_PREFIX": "fleet",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Timezone != "UTC" {
			t.Fatalf("Timezone = %q, want UTC", cfg.Timezone)
		}
		if cfg.Environment != "local" {
			t.Fatalf("Environment = %q, want local", cfg.Environment)
		}
		if cfg.Timeout != 5*time.Minute {
			t.Fatalf("Timeout = %s, want 5m", cfg.Timeout)
		}
		if cfg.WorkDir != "/var/tmp/sched" {
			t.Fatalf("WorkDir = %q", cfg.WorkDir)
		}
		if cfg.LockPrefix != "fleet" {
			t.Fatalf("LockPrefix = %q", cfg.LockPrefix)
		}
	})

	t.Run("PRC normalizes and empty APP_ENV uses production", func(t *testing.T) {
		env := scheduleTestEnv(t, map[string]string{
			"APP_TIMEZONE": "PRC",
			"APP_ENV":      "",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("Timezone = %q, want Asia/Shanghai", cfg.Timezone)
		}
		if cfg.Environment != "production" {
			t.Fatalf("Environment = %q, want production", cfg.Environment)
		}
	})

	t.Run("bare TIMEZONE is ignored", func(t *testing.T) {
		env := scheduleTestEnv(t, map[string]string{"TIMEZONE": "UTC"})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("Timezone = %q, want Asia/Shanghai", cfg.Timezone)
		}
	})

	t.Run("empty schedule values use defaults", func(t *testing.T) {
		env := scheduleTestEnv(t, map[string]string{
			"SCHEDULE_WORK_DIR":    "",
			"SCHEDULE_LOCK_PREFIX": "",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.WorkDir != "." {
			t.Fatalf("WorkDir = %q, want .", cfg.WorkDir)
		}
		if cfg.LockPrefix != "schedule" {
			t.Fatalf("LockPrefix = %q, want schedule", cfg.LockPrefix)
		}
	})

	t.Run("invalid env values are recorded", func(t *testing.T) {
		env := scheduleTestEnv(t, map[string]string{
			"APP_TIMEZONE":     "Bad/Zone",
			"SCHEDULE_TIMEOUT": "soon",
		})
		cfg := ConfigFromEnv(env)
		assertErrorContains(t, env.Err(), "APP_TIMEZONE", "SCHEDULE_TIMEOUT")
		if cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("Timezone = %q, want fallback Asia/Shanghai", cfg.Timezone)
		}
		if cfg.Timeout != 0 {
			t.Fatalf("Timeout = %s, want fallback 0", cfg.Timeout)
		}
	})

	t.Run("New applies defaults", func(t *testing.T) {
		s, err := New(Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if s.cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("Timezone = %q", s.cfg.Timezone)
		}
		if s.cfg.Environment != "production" {
			t.Fatalf("Environment = %q", s.cfg.Environment)
		}
		if s.cfg.Timeout != 0 {
			t.Fatalf("Timeout = %s", s.cfg.Timeout)
		}
		if s.cfg.WorkDir != "." {
			t.Fatalf("WorkDir = %q", s.cfg.WorkDir)
		}
		if s.cfg.LockPrefix != "schedule" {
			t.Fatalf("LockPrefix = %q", s.cfg.LockPrefix)
		}
		if s.cfg.Logger == nil {
			t.Fatal("Logger is nil")
		}
		if s.cfg.Now == nil || s.now().IsZero() {
			t.Fatal("Now was not defaulted")
		}
		if s.cfg.Output != nil || s.cfg.Queue != nil || s.cfg.Locker != nil {
			t.Fatal("optional fields should stay nil")
		}
	})

	t.Run("New normalizes PRC and keeps explicit values", func(t *testing.T) {
		fixed := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
		logger := discardLogger()
		s, err := New(Config{
			Timezone:    "PRC",
			Environment: "staging",
			Timeout:     2 * time.Second,
			WorkDir:     "/tmp/work",
			LockPrefix:  "jobs",
			Logger:      logger,
			Now:         func() time.Time { return fixed },
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if s.cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("Timezone = %q, want Asia/Shanghai", s.cfg.Timezone)
		}
		if s.cfg.Environment != "staging" || s.cfg.Timeout != 2*time.Second ||
			s.cfg.WorkDir != "/tmp/work" || s.cfg.LockPrefix != "jobs" {
			t.Fatalf("unexpected config: %+v", s.cfg)
		}
		if s.cfg.Logger != logger {
			t.Fatal("Logger was not preserved")
		}
		if got := s.now(); !got.Equal(fixed) {
			t.Fatalf("now = %s, want %s", got, fixed)
		}
	})

	t.Run("New rejects invalid timezone and negative timeout", func(t *testing.T) {
		if s, err := New(Config{Timezone: "Not/AZone"}); err == nil || s != nil {
			t.Fatalf("New(invalid timezone) = (%v, %v), want error", s, err)
		} else {
			assertErrorContains(t, err, "timezone")
		}
		if s, err := New(Config{Timeout: -time.Second}); err == nil || s != nil {
			t.Fatalf("New(negative timeout) = (%v, %v), want error", s, err)
		} else {
			assertErrorContains(t, err, "timeout")
		}
	})
}
