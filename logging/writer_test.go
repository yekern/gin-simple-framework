package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeLogFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func assertExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if want {
		if err != nil {
			t.Fatalf("expected %s to exist: %v", path, err)
		}
		return
	}
	if err == nil {
		t.Fatalf("expected %s not to exist", path)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat %s: %v", path, err)
	}
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestMode(t *testing.T) {
	t.Run("daily is default", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "logs", "app.log")
		fixed := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  false,
			Mode:     "",
			File:     file,
			Timezone: "UTC",
		}, &stdout, &stderr, func() time.Time { return fixed })
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("daily-entry")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		dated := filepath.Join(dir, "logs", "app-2026-12-22.log")
		if got := readFileString(t, dated); !strings.Contains(got, "msg=daily-entry") {
			t.Fatalf("dated file missing record: %q", got)
		}
		assertExists(t, file, false)
	})

	t.Run("single writes exact path and never rotates or cleans", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "app.log")
		oldLog := filepath.Join(dir, "app-2020-01-01.log")
		writeLogFile(t, oldLog, "keep me")

		current := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:         "info",
			Format:        "text",
			Console:       false,
			Mode:          "single",
			File:          file,
			RetentionDays: 7,
			Timezone:      "UTC",
		}, &stdout, &stderr, func() time.Time { return current })
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("day-one")
		current = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		logger.Info("day-two")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}

		got := readFileString(t, file)
		if !strings.Contains(got, "msg=day-one") || !strings.Contains(got, "msg=day-two") {
			t.Fatalf("single file should contain both days: %q", got)
		}
		assertExists(t, filepath.Join(dir, "app-2026-12-22.log"), false)
		assertExists(t, filepath.Join(dir, "app-2026-12-23.log"), false)
		if got := readFileString(t, oldLog); got != "keep me" {
			t.Fatalf("single mode should not clean old files, got %q", got)
		}
	})

	t.Run("invalid mode returns error", func(t *testing.T) {
		logger, closeLog, err := New(Config{
			Level:    "info",
			Format:   "text",
			Console:  true,
			Mode:     "weekly",
			File:     filepath.Join(t.TempDir(), "app.log"),
			Timezone: "UTC",
		})
		if err == nil {
			t.Fatal("expected invalid mode error")
		}
		if logger != nil || closeLog != nil {
			t.Fatal("expected nil logger and closeFunc on error")
		}
	})
}

func TestDailyRotate(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.log")
	// 23:59:59 on 2026-12-22 in Asia/Shanghai.
	current := time.Date(2026, 12, 22, 15, 59, 59, 0, time.UTC)
	var stdout, stderr bytes.Buffer
	logger, closeLog, err := newLogger(Config{
		Level:         "info",
		Format:        "text",
		Console:       false,
		Mode:          "daily",
		File:          file,
		RetentionDays: 0,
		Timezone:      "Asia/Shanghai",
	}, &stdout, &stderr, func() time.Time { return current })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	logger.Info("before-midnight")

	current = current.Add(2 * time.Second) // 00:00:01 on 2026-12-23 in Asia/Shanghai
	logger.Info("after-midnight")
	if err := closeLog(); err != nil {
		t.Fatalf("close: %v", err)
	}

	day1 := readFileString(t, filepath.Join(dir, "app-2026-12-22.log"))
	if !strings.Contains(day1, "msg=before-midnight") {
		t.Fatalf("day 1 file missing record: %q", day1)
	}
	if strings.Contains(day1, "msg=after-midnight") {
		t.Fatalf("day 1 file should not contain next-day record: %q", day1)
	}
	day2 := readFileString(t, filepath.Join(dir, "app-2026-12-23.log"))
	if !strings.Contains(day2, "msg=after-midnight") {
		t.Fatalf("day 2 file missing record: %q", day2)
	}
	if strings.Contains(day2, "msg=before-midnight") {
		t.Fatalf("day 2 file should not contain previous-day record: %q", day2)
	}
	assertExists(t, file, false)
}

func TestFileNaming(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return fixed }

	t.Run("with extension", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "nested", "logs", "app.log")
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  false,
			Mode:     "daily",
			File:     file,
			Timezone: "UTC",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("naming")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		want := filepath.Join(dir, "nested", "logs", "app-2026-12-22.log")
		if got := readFileString(t, want); !strings.Contains(got, "msg=naming") {
			t.Fatalf("missing record in %s: %q", want, got)
		}
		assertExists(t, file, false)
	})

	t.Run("without extension", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "app")
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  false,
			Mode:     "daily",
			File:     file,
			Timezone: "UTC",
		}, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("no-ext")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		want := filepath.Join(dir, "app-2026-12-22")
		if got := readFileString(t, want); !strings.Contains(got, "msg=no-ext") {
			t.Fatalf("missing record in %s: %q", want, got)
		}
		assertExists(t, file, false)
	})
}

func TestRetention(t *testing.T) {
	// 2026-12-22 08:00 in Asia/Shanghai.
	fixed := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)

	t.Run("startup cleanup removes only expired matching files", func(t *testing.T) {
		dir := t.TempDir()
		expired := filepath.Join(dir, "app-2026-12-07.log")
		expiredOlder := filepath.Join(dir, "app-2026-12-01.log")
		boundary := filepath.Join(dir, "app-2026-12-08.log")
		unexpired := filepath.Join(dir, "app-2026-12-21.log")
		otherBase := filepath.Join(dir, "other-2026-12-07.log")
		notes := filepath.Join(dir, "app-notes.log")
		wrongExt := filepath.Join(dir, "app-2026-12-07.txt")
		invalidDate := filepath.Join(dir, "app-2026-13-01.log")
		dirNamedLog := filepath.Join(dir, "app-2020-01-01.log")

		for _, path := range []string{expired, expiredOlder, boundary, unexpired, otherBase, notes, wrongExt, invalidDate} {
			writeLogFile(t, path, "x")
		}
		if err := os.Mkdir(dirNamedLog, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dirNamedLog, err)
		}

		var stdout, stderr bytes.Buffer
		_, closeLog, err := newLogger(Config{
			Level:         "info",
			Format:        "text",
			Console:       false,
			Mode:          "daily",
			File:          filepath.Join(dir, "app.log"),
			RetentionDays: 14,
			Timezone:      "Asia/Shanghai",
		}, &stdout, &stderr, func() time.Time { return fixed })
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}

		assertExists(t, expired, false)
		assertExists(t, expiredOlder, false)
		for _, path := range []string{boundary, unexpired, otherBase, notes, wrongExt, invalidDate, dirNamedLog} {
			assertExists(t, path, true)
		}
		assertExists(t, filepath.Join(dir, "app-2026-12-22.log"), true)
	})

	t.Run("retention zero disables cleanup", func(t *testing.T) {
		dir := t.TempDir()
		old := filepath.Join(dir, "app-2020-01-01.log")
		writeLogFile(t, old, "old")

		var stdout, stderr bytes.Buffer
		_, closeLog, err := newLogger(Config{
			Level:         "info",
			Format:        "text",
			Console:       false,
			Mode:          "daily",
			File:          filepath.Join(dir, "app.log"),
			RetentionDays: 0,
			Timezone:      "Asia/Shanghai",
		}, &stdout, &stderr, func() time.Time { return fixed })
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		assertExists(t, old, true)
	})

	t.Run("cross-day rotation cleans expired files", func(t *testing.T) {
		dir := t.TempDir()
		current := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) // 2026-12-22 20:00 Asia/Shanghai
		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(Config{
			Level:         "info",
			Format:        "text",
			Console:       false,
			Mode:          "daily",
			File:          filepath.Join(dir, "app.log"),
			RetentionDays: 1,
			Timezone:      "Asia/Shanghai",
		}, &stdout, &stderr, func() time.Time { return current })
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("day22")

		oldBoundary := filepath.Join(dir, "app-2026-12-21.log")
		older := filepath.Join(dir, "app-2026-12-20.log")
		writeLogFile(t, oldBoundary, "old boundary")
		writeLogFile(t, older, "older")

		current = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		logger.Info("day23")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}

		assertExists(t, oldBoundary, false)
		assertExists(t, older, false)
		assertExists(t, filepath.Join(dir, "app-2026-12-22.log"), true)
		assertExists(t, filepath.Join(dir, "app-2026-12-23.log"), true)
		if got := readFileString(t, filepath.Join(dir, "app-2026-12-23.log")); !strings.Contains(got, "msg=day23") {
			t.Fatalf("new day file missing record: %q", got)
		}
	})
}

func TestTimezone(t *testing.T) {
	keys := []string{
		"LOG_LEVEL", "LOG_FORMAT", "LOG_CONSOLE", "LOG_MODE", "LOG_FILE", "LOG_RETENTION_DAYS",
		"APP_NAME", "APP_ENV", "APP_DEBUG", "APP_TIMEZONE", "APP_LOCALE", "APP_FALLBACK_LOCALE",
	}
	unsetEnv(t, keys...)

	// 2026-12-22 20:00 UTC: 2026-12-23 04:00 in Asia/Shanghai.
	fixed := time.Date(2026, 12, 22, 20, 0, 0, 0, time.UTC)
	now := func() time.Time { return fixed }

	t.Run("PRC alias uses Asia/Shanghai", func(t *testing.T) {
		t.Setenv("APP_TIMEZONE", "PRC")
		env := missingEnv(t)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected config error: %v", err)
		}
		if cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("PRC should normalize to Asia/Shanghai, got %q", cfg.Timezone)
		}
		dir := t.TempDir()
		cfg.File = filepath.Join(dir, "app.log")
		cfg.RetentionDays = 0

		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(cfg, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("tz")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if !strings.Contains(stdout.String(), "time=2026-12-23T04:00:00.000+08:00") {
			t.Fatalf("expected Asia/Shanghai time, got %q", stdout.String())
		}
		assertExists(t, filepath.Join(dir, "app-2026-12-23.log"), true)
	})

	t.Run("UTC date and offset", func(t *testing.T) {
		t.Setenv("APP_TIMEZONE", "UTC")
		env := missingEnv(t)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected config error: %v", err)
		}
		dir := t.TempDir()
		cfg.File = filepath.Join(dir, "app.log")
		cfg.RetentionDays = 0

		var stdout, stderr bytes.Buffer
		logger, closeLog, err := newLogger(cfg, &stdout, &stderr, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		logger.Info("tz")
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if !strings.Contains(stdout.String(), "time=2026-12-22T20:00:00.000Z") {
			t.Fatalf("expected UTC time, got %q", stdout.String())
		}
		assertExists(t, filepath.Join(dir, "app-2026-12-22.log"), true)
	})
}

func TestClose(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.log")
	fixed := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var stdout, stderr bytes.Buffer
	logger, closeLog, err := newLogger(Config{
		Level:    "info",
		Format:   "text",
		Console:  false,
		Mode:     "daily",
		File:     file,
		Timezone: "UTC",
	}, &stdout, &stderr, func() time.Time { return fixed })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	logger.Info("before-close")
	if err := closeLog(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := closeLog(); err != nil {
		t.Fatalf("second close should be idempotent: %v", err)
	}
	logger.Info("after-close")
	if err := closeLog(); err != nil {
		t.Fatalf("third close should be idempotent: %v", err)
	}

	dated := filepath.Join(dir, "app-2026-12-22.log")
	got := readFileString(t, dated)
	if !strings.Contains(got, "msg=before-close") {
		t.Fatalf("file missing record written before close: %q", got)
	}
	if strings.Contains(got, "msg=after-close") {
		t.Fatalf("record written after close should not reach file: %q", got)
	}
	if !strings.Contains(stderr.String(), "msg=after-close") {
		t.Fatalf("record written after close should fall back to stderr: %q", stderr.String())
	}

	t.Run("console only close", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		_, closeLog, err := newLogger(Config{
			Level:    "info",
			Format:   "text",
			Console:  true,
			File:     "",
			Timezone: "UTC",
		}, &stdout, &stderr, func() time.Time { return fixed })
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := closeLog(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if err := closeLog(); err != nil {
			t.Fatalf("second close should be idempotent: %v", err)
		}
	})
}

func TestConcurrentWrites(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app.log")
	fixed := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var stdout, stderr bytes.Buffer
	logger, closeLog, err := newLogger(Config{
		Level:    "info",
		Format:   "json",
		Console:  false,
		Mode:     "single",
		File:     file,
		Timezone: "UTC",
	}, &stdout, &stderr, func() time.Time { return fixed })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	const goroutines = 16
	const perGoroutine = 50
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := range perGoroutine {
				logger.Info("concurrent", "g", g, "i", i)
			}
		}(g)
	}
	wg.Wait()
	if err := closeLog(); err != nil {
		t.Fatalf("close: %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(readFileString(t, file), "\n"), "\n")
	if len(lines) != goroutines*perGoroutine {
		t.Fatalf("expected %d lines, got %d", goroutines*perGoroutine, len(lines))
	}
	seen := make(map[string]bool, len(lines))
	for _, line := range lines {
		var record struct {
			Msg string `json:"msg"`
			G   int    `json:"g"`
			I   int    `json:"i"`
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("invalid JSON line (interleaved write?): %v (%q)", err, line)
		}
		if record.Msg != "concurrent" {
			t.Fatalf("unexpected msg: %q", record.Msg)
		}
		key := fmt.Sprintf("%d-%d", record.G, record.I)
		if seen[key] {
			t.Fatalf("duplicate record %s", key)
		}
		seen[key] = true
	}
}
