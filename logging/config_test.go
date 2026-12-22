package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

func missingEnv(t *testing.T) *config.Env {
	t.Helper()
	return config.NewEnv(filepath.Join(t.TempDir(), "missing.env"))
}

func unsetEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		key := key
		old, existed := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unsetenv %s: %v", key, err)
		}
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(key, old)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

func TestConfig(t *testing.T) {
	logKeys := []string{
		"LOG_LEVEL",
		"LOG_FORMAT",
		"LOG_CONSOLE",
		"LOG_MODE",
		"LOG_FILE",
		"LOG_RETENTION_DAYS",
	}
	appKeys := []string{
		"APP_NAME",
		"APP_ENV",
		"APP_DEBUG",
		"APP_TIMEZONE",
		"APP_LOCALE",
		"APP_FALLBACK_LOCALE",
	}

	t.Run("defaults", func(t *testing.T) {
		unsetEnv(t, append(logKeys, appKeys...)...)
		env := missingEnv(t)
		cfg := ConfigFromEnv(env)
		want := Config{
			Level:         "info",
			Format:        "text",
			Console:       true,
			Mode:          "daily",
			File:          "storage/logs/app.log",
			RetentionDays: 14,
			Timezone:      "Asia/Shanghai",
		}
		if cfg != want {
			t.Fatalf("got %+v, want %+v", cfg, want)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("explicit values", func(t *testing.T) {
		unsetEnv(t, append(logKeys, appKeys...)...)
		t.Setenv("LOG_LEVEL", "debug")
		t.Setenv("LOG_FORMAT", "json")
		t.Setenv("LOG_CONSOLE", "false")
		t.Setenv("LOG_MODE", "single")
		t.Setenv("LOG_FILE", "custom/app.log")
		t.Setenv("LOG_RETENTION_DAYS", "0")
		t.Setenv("APP_TIMEZONE", "PRC")

		env := missingEnv(t)
		cfg := ConfigFromEnv(env)
		want := Config{
			Level:         "debug",
			Format:        "json",
			Console:       false,
			Mode:          "single",
			File:          "custom/app.log",
			RetentionDays: 0,
			Timezone:      "Asia/Shanghai",
		}
		if cfg != want {
			t.Fatalf("got %+v, want %+v", cfg, want)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("level independent of APP_DEBUG", func(t *testing.T) {
		unsetEnv(t, append(logKeys, appKeys...)...)
		t.Setenv("APP_DEBUG", "true")

		env := missingEnv(t)
		cfg := ConfigFromEnv(env)
		if cfg.Level != "info" {
			t.Fatalf("LOG_LEVEL should default to info regardless of APP_DEBUG, got %q", cfg.Level)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("empty file disables file output", func(t *testing.T) {
		unsetEnv(t, append(logKeys, appKeys...)...)
		t.Setenv("LOG_FILE", "")

		env := missingEnv(t)
		cfg := ConfigFromEnv(env)
		if cfg.File != "" {
			t.Fatalf("explicit empty LOG_FILE should disable file output, got %q", cfg.File)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("invalid APP_TIMEZONE recorded in env.Err", func(t *testing.T) {
		const badTimezone = "Secret/Not_A_Zone"
		unsetEnv(t, append(logKeys, appKeys...)...)
		t.Setenv("APP_TIMEZONE", badTimezone)

		env := missingEnv(t)
		cfg := ConfigFromEnv(env)
		if cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("invalid timezone should fall back to Asia/Shanghai, got %q", cfg.Timezone)
		}
		err := env.Err()
		if err == nil {
			t.Fatal("expected invalid timezone error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "APP_TIMEZONE") {
			t.Fatalf("error should contain APP_TIMEZONE: %s", msg)
		}
		if strings.Contains(msg, badTimezone) {
			t.Fatalf("error leaked value: %s", msg)
		}
	})

	t.Run("New validation errors", func(t *testing.T) {
		base := Config{
			Level:         "info",
			Format:        "text",
			Console:       false,
			Mode:          "single",
			File:          filepath.Join(t.TempDir(), "app.log"),
			RetentionDays: 14,
			Timezone:      "UTC",
		}
		cases := []struct {
			name string
			edit func(cfg *Config)
		}{
			{"invalid level", func(cfg *Config) { cfg.Level = "trace" }},
			{"invalid format", func(cfg *Config) { cfg.Format = "xml" }},
			{"invalid mode", func(cfg *Config) { cfg.Mode = "weekly" }},
			{"negative retention", func(cfg *Config) { cfg.RetentionDays = -1 }},
			{"invalid timezone", func(cfg *Config) { cfg.Timezone = "Bad/Zone" }},
			{"no output", func(cfg *Config) { cfg.Console = false; cfg.File = "" }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cfg := base
				tc.edit(&cfg)
				logger, closeLog, err := New(cfg)
				if err == nil {
					t.Fatal("expected error")
				}
				if logger != nil || closeLog != nil {
					t.Fatalf("expected nil logger and closeFunc on error, got logger=%v closeFuncSet=%v", logger != nil, closeLog != nil)
				}
			})
		}
	})

	t.Run("New accepts valid variants", func(t *testing.T) {
		cases := []struct {
			name string
			cfg  Config
		}{
			{
				name: "uppercase level and mode",
				cfg: Config{
					Level:         "DEBUG",
					Format:        "json",
					Console:       true,
					Mode:          "SINGLE",
					File:          filepath.Join(t.TempDir(), "app.log"),
					RetentionDays: 0,
					Timezone:      "PRC",
				},
			},
			{
				name: "empty mode means daily",
				cfg: Config{
					Level:         "info",
					Format:        "text",
					Console:       true,
					Mode:          "",
					File:          filepath.Join(t.TempDir(), "logs", "app.log"),
					RetentionDays: 14,
					Timezone:      "Asia/Shanghai",
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				logger, closeLog, err := New(tc.cfg)
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if logger == nil || closeLog == nil {
					t.Fatal("expected logger and closeFunc")
				}
				if err := closeLog(); err != nil {
					t.Fatalf("close: %v", err)
				}
				if err := closeLog(); err != nil {
					t.Fatalf("second close should be idempotent: %v", err)
				}
			})
		}
	})
}

func TestFormat(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 1, 49, 0, 123000000, time.UTC) // 09:49:00.123 +08:00
	now := func() time.Time { return fixed }

	t.Run("text output", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  true,
			Timezone: "Asia/Shanghai",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("服务启动", "component", "http", "addr", ":8080")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}

		out := stdout.String()
		if !strings.HasSuffix(out, "\n") {
			t.Fatalf("text output should end with newline: %q", out)
		}
		if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != 1 {
			t.Fatalf("expected one line, got %d: %q", len(lines), out)
		}
		for _, want := range []string{
			"time=2026-12-22T09:49:00.123+08:00",
			"level=INFO",
			"msg=服务启动",
			"component=http",
			"addr=:8080",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("text output should contain %q, got %q", want, out)
			}
		}
		if stderr.Len() != 0 {
			t.Fatalf("unexpected stderr: %q", stderr.String())
		}
	})

	t.Run("json output", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "json",
			Console:  true,
			Timezone: "Asia/Shanghai",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Warn("slow", "component", "http", "err", errors.New("boom"))
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}

		out := strings.TrimSuffix(stdout.String(), "\n")
		if strings.Contains(out, "\n") {
			t.Fatalf("expected one JSON line, got %q", stdout.String())
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(out), &record); err != nil {
			t.Fatalf("json parse: %v (%q)", err, out)
		}
		if record["time"] != "2026-12-22T09:49:00.123+08:00" {
			t.Fatalf("time = %v", record["time"])
		}
		if record["level"] != "WARN" {
			t.Fatalf("level = %v", record["level"])
		}
		if record["msg"] != "slow" {
			t.Fatalf("msg = %v", record["msg"])
		}
		if record["component"] != "http" {
			t.Fatalf("component = %v", record["component"])
		}
		if record["err"] != "boom" {
			t.Fatalf("err = %v", record["err"])
		}
	})

	t.Run("level filtering", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "warn",
			Format:   "text",
			Console:  true,
			Timezone: "Asia/Shanghai",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Debug("debug-msg")
		logger.Info("info-msg")
		logger.Warn("warn-msg")
		logger.Error("error-msg")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		out := stdout.String()
		if strings.Contains(out, "debug-msg") || strings.Contains(out, "info-msg") {
			t.Fatalf("records below level should be filtered: %q", out)
		}
		if !strings.Contains(out, "warn-msg") || !strings.Contains(out, "error-msg") {
			t.Fatalf("records at or above level should be written: %q", out)
		}
		if lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n"); len(lines) != 2 {
			t.Fatalf("expected 2 lines, got %d: %q", len(lines), out)
		}
	})

	t.Run("one line per record", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  true,
			Timezone: "Asia/Shanghai",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("multi\nline", "body", "a\nb")
		logger.Info("second")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
		if len(lines) != 2 {
			t.Fatalf("newlines inside values should stay escaped; got %d lines: %q", len(lines), stdout.String())
		}
	})

	t.Run("console and file share output", func(t *testing.T) {
		filePath := filepath.Join(t.TempDir(), "app.log")
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  true,
			Mode:     "single",
			File:     filePath,
			Timezone: "Asia/Shanghai",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("shared", "component", "test")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		fileData, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("read log file: %v", err)
		}
		if stdout.String() == "" {
			t.Fatal("console output should be written")
		}
		if string(fileData) != stdout.String() {
			t.Fatalf("file and console outputs differ:\nfile:   %q\nstdout: %q", string(fileData), stdout.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("unexpected stderr: %q", stderr.String())
		}
	})

	t.Run("file only", func(t *testing.T) {
		filePath := filepath.Join(t.TempDir(), "logs", "app.log")
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  false,
			Mode:     "single",
			File:     filePath,
			Timezone: "Asia/Shanghai",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("file-only")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if stdout.Len() != 0 {
			t.Fatalf("console disabled but stdout got %q", stdout.String())
		}
		fileData, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("read log file: %v", err)
		}
		if !strings.Contains(string(fileData), "msg=file-only") {
			t.Fatalf("file missing record: %q", string(fileData))
		}
	})

	t.Run("console only", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  true,
			File:     "",
			Timezone: "Asia/Shanghai",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("console-only")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if !strings.Contains(stdout.String(), "msg=console-only") {
			t.Fatalf("console missing record: %q", stdout.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("unexpected stderr: %q", stderr.String())
		}
	})
}

func TestFallback(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 1, 49, 0, 0, time.UTC)
	now := func() time.Time { return fixed }

	t.Run("open failure falls back to stderr", func(t *testing.T) {
		dir := t.TempDir()
		blocker := filepath.Join(dir, "blocker")
		if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
			t.Fatalf("write blocker: %v", err)
		}
		badPath := filepath.Join(blocker, "app.log")

		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  false,
			Mode:     "single",
			File:     badPath,
			Timezone: "Asia/Shanghai",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("file failure should fall back, not fail New: %v", err)
		}
		logger.Info("first")
		logger.Info("second")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}

		if stdout.Len() != 0 {
			t.Fatalf("console disabled but stdout got %q", stdout.String())
		}
		errOut := stderr.String()
		if !strings.Contains(errOut, "logging:") {
			t.Fatalf("stderr should report file failure: %q", errOut)
		}
		if count := strings.Count(errOut, "logging:"); count != 1 {
			t.Fatalf("error report should be rate limited to once, got %d: %q", count, errOut)
		}
		if !strings.Contains(errOut, "msg=first") || !strings.Contains(errOut, "msg=second") {
			t.Fatalf("records should fall back to stderr: %q", errOut)
		}
	})

	t.Run("writes after close fall back to stderr", func(t *testing.T) {
		filePath := filepath.Join(t.TempDir(), "app.log")
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  false,
			Mode:     "single",
			File:     filePath,
			Timezone: "Asia/Shanghai",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("before-close")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		logger.Info("after-close")
		if err := closeLog(); err != nil {
			t.Fatalf("second close should be idempotent: %v", err)
		}

		fileData, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("read log file: %v", err)
		}
		if !strings.Contains(string(fileData), "msg=before-close") {
			t.Fatalf("file missing record written before close: %q", string(fileData))
		}
		if strings.Contains(string(fileData), "msg=after-close") {
			t.Fatalf("record written after close should not reach file: %q", string(fileData))
		}
		if !strings.Contains(stderr.String(), "msg=after-close") {
			t.Fatalf("record written after close should fall back to stderr: %q", stderr.String())
		}
	})
}
