package database

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type capturedLog struct {
	Level   slog.Level
	Message string
	Attrs   map[string]any
}

type logCapture struct {
	mu      sync.Mutex
	records []capturedLog
}

func (c *logCapture) add(record capturedLog) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, record)
}

func (c *logCapture) snapshot() []capturedLog {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]capturedLog(nil), c.records...)
}

func (c *logCapture) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = nil
}

type captureHandler struct {
	capture *logCapture
	level   slog.Level
	attrs   []slog.Attr
}

func newCaptureLogger(level slog.Level) (*slog.Logger, *logCapture) {
	capture := &logCapture{}
	return slog.New(&captureHandler{capture: capture, level: level}), capture
}

func (h *captureHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *captureHandler) Handle(_ context.Context, record slog.Record) error {
	attrs := make(map[string]any, len(h.attrs)+4)
	for _, attr := range h.attrs {
		attrs[attr.Key] = attr.Value.Any()
	}
	record.Attrs(func(attr slog.Attr) bool {
		attrs[attr.Key] = attr.Value.Any()
		return true
	})
	h.capture.add(capturedLog{Level: record.Level, Message: record.Message, Attrs: attrs})
	return nil
}

func (h *captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	combined := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	combined = append(combined, h.attrs...)
	combined = append(combined, attrs...)
	return &captureHandler{capture: h.capture, level: h.level, attrs: combined}
}

func (h *captureHandler) WithGroup(string) slog.Handler {
	return h
}

type loggerTestItem struct {
	ID   uint
	Name string
}

func (loggerTestItem) TableName() string { return "log_items" }

func TestLogger(t *testing.T) {
	setup := func(t *testing.T, values map[string]string, level slog.Level) (*Manager, *gorm.DB, *logCapture) {
		t.Helper()
		envValues := map[string]string{
			"DB_DRIVER":         "sqlite",
			"DB_DATABASE":       ":memory:",
			"APP_DEBUG":         "false",
			"DB_SLOW_THRESHOLD": "1h",
		}
		for key, value := range values {
			envValues[key] = value
		}
		env := databaseTestEnv(t, envValues)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		logger, capture := newCaptureLogger(level)
		mgr, err := Open(t.Context(), cfg, logger)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() {
			if err := mgr.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
		db := mgr.Default()
		if err := db.Exec("CREATE TABLE log_items (id INTEGER PRIMARY KEY, name TEXT)").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
		capture.reset()
		return mgr, db, capture
	}

	t.Run("normal SQL not logged when debug false", func(t *testing.T) {
		_, db, capture := setup(t, nil, slog.LevelDebug)
		var one int
		if err := db.Raw("SELECT 1").Scan(&one).Error; err != nil {
			t.Fatalf("select: %v", err)
		}
		if err := db.Exec("INSERT INTO log_items (id, name) VALUES (1, ?)", "alice").Error; err != nil {
			t.Fatalf("insert: %v", err)
		}
		if records := capture.snapshot(); len(records) != 0 {
			t.Fatalf("unexpected logs: %+v", records)
		}
	})

	t.Run("errors log to slog without params", func(t *testing.T) {
		_, db, capture := setup(t, nil, slog.LevelDebug)
		var out []loggerTestItem
		err := db.Raw("SELECT * FROM missing_table WHERE name = ?", "secret-param").Scan(&out).Error
		if err == nil {
			t.Fatal("expected query error")
		}
		records := capture.snapshot()
		if len(records) != 1 {
			t.Fatalf("records = %+v", records)
		}
		record := records[0]
		if record.Level != slog.LevelError {
			t.Fatalf("level = %v", record.Level)
		}
		assertLogAttrs(t, record, "default")
		sql, _ := record.Attrs["sql"].(string)
		if !strings.Contains(sql, "missing_table") {
			t.Fatalf("sql = %q", sql)
		}
		if strings.Contains(sql, "secret-param") {
			t.Fatalf("params expanded when debug is false: %q", sql)
		}
		if _, ok := record.Attrs["err"].(error); !ok {
			t.Fatalf("err attr = %#v", record.Attrs["err"])
		}
	})

	t.Run("slow SQL logs warn", func(t *testing.T) {
		_, db, capture := setup(t, map[string]string{"DB_SLOW_THRESHOLD": "1ns"}, slog.LevelDebug)
		var one int
		if err := db.Raw("SELECT 1").Scan(&one).Error; err != nil {
			t.Fatalf("select: %v", err)
		}
		records := capture.snapshot()
		if len(records) != 1 {
			t.Fatalf("records = %+v", records)
		}
		record := records[0]
		if record.Level != slog.LevelWarn {
			t.Fatalf("level = %v", record.Level)
		}
		assertLogAttrs(t, record, "default")
		if _, ok := record.Attrs["err"]; ok {
			t.Fatalf("slow SQL must not carry err: %+v", record.Attrs)
		}
	})

	t.Run("record not found is not logged as error", func(t *testing.T) {
		_, db, capture := setup(t, nil, slog.LevelDebug)
		var item loggerTestItem
		err := db.First(&item, 999).Error
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("First error = %v", err)
		}
		for _, record := range capture.snapshot() {
			if record.Level >= slog.LevelError {
				t.Fatalf("NotFound logged as error: %+v", record)
			}
		}

		_, debugDB, debugCapture := setup(t, map[string]string{"APP_DEBUG": "true"}, slog.LevelDebug)
		if err := debugDB.First(&item, 999).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("First error = %v", err)
		}
		records := debugCapture.snapshot()
		if len(records) == 0 {
			t.Fatal("debug mode should record SQL")
		}
		for _, record := range records {
			if record.Level >= slog.LevelError {
				t.Fatalf("NotFound logged as error in debug mode: %+v", record)
			}
		}
	})

	t.Run("debug mode logs all SQL with params", func(t *testing.T) {
		_, db, capture := setup(t, map[string]string{"APP_DEBUG": "true"}, slog.LevelDebug)
		if err := db.Exec("INSERT INTO log_items (id, name) VALUES (?, ?)", 2, "visible_value").Error; err != nil {
			t.Fatalf("insert: %v", err)
		}
		records := capture.snapshot()
		if len(records) != 1 {
			t.Fatalf("records = %+v", records)
		}
		record := records[0]
		if record.Level != slog.LevelDebug {
			t.Fatalf("level = %v", record.Level)
		}
		assertLogAttrs(t, record, "default")
		sql, _ := record.Attrs["sql"].(string)
		if !strings.Contains(sql, "visible_value") {
			t.Fatalf("params not expanded in debug mode: %q", sql)
		}
	})

	t.Run("multiple connections carry their names", func(t *testing.T) {
		dir := t.TempDir()
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS":    "main,read",
			"DB_DRIVER":         "sqlite",
			"DB_DATABASE":       dir + "/main.sqlite",
			"DB_READ_DATABASE":  dir + "/read.sqlite",
			"APP_DEBUG":         "false",
			"DB_SLOW_THRESHOLD": "1ns",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		logger, capture := newCaptureLogger(slog.LevelDebug)
		mgr, err := Open(t.Context(), cfg, logger)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() {
			if err := mgr.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
		capture.reset()

		seen := make(map[string]bool)
		for _, name := range []string{"main", "read"} {
			db, err := mgr.DB(name)
			if err != nil {
				t.Fatalf("DB(%q): %v", name, err)
			}
			var one int
			if err := db.Raw("SELECT 1").Scan(&one).Error; err != nil {
				t.Fatalf("%s select: %v", name, err)
			}
		}
		for _, record := range capture.snapshot() {
			if record.Level != slog.LevelWarn {
				continue
			}
			assertLogAttrs(t, record, "")
			connection, _ := record.Attrs["connection"].(string)
			seen[connection] = true
		}
		for _, name := range []string{"main", "read"} {
			if !seen[name] {
				t.Fatalf("missing slow log for connection %q: %+v", name, capture.snapshot())
			}
		}
	})

	t.Run("postgres placeholders stay intact when debug false", func(t *testing.T) {
		dsn := "postgres://user:pass@127.0.0.1:5432/app?sslmode=disable"
		hidden := wrapDialector(postgres.Open(dsn), false)
		got := hidden.Explain("SELECT * FROM users WHERE id = $1 AND name = $2", 7, "bob")
		want := "SELECT * FROM users WHERE id = $1 AND name = $2"
		if got != want {
			t.Fatalf("hidden Explain = %q, want %q", got, want)
		}
		expanded := wrapDialector(postgres.Open(dsn), true)
		got = expanded.Explain("SELECT * FROM users WHERE id = $1 AND name = $2", 7, "bob")
		if !strings.Contains(got, "7") || !strings.Contains(got, "bob") {
			t.Fatalf("expanded Explain = %q", got)
		}
	})

	t.Run("wrapped dialector keeps nested transactions", func(t *testing.T) {
		_, db, _ := setup(t, nil, slog.LevelDebug)
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("INSERT INTO log_items (id, name) VALUES (1, ?)", "outer").Error; err != nil {
				return err
			}
			return tx.Transaction(func(inner *gorm.DB) error {
				return inner.Exec("INSERT INTO log_items (id, name) VALUES (2, ?)", "inner").Error
			})
		})
		if err != nil {
			t.Fatalf("nested transaction: %v", err)
		}
		var count int64
		if err := db.Table("log_items").Count(&count).Error; err != nil {
			t.Fatalf("count: %v", err)
		}
		if count != 2 {
			t.Fatalf("count = %d", count)
		}
	})

	t.Run("nil logger uses slog default", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":         "sqlite",
			"DB_DATABASE":       ":memory:",
			"DB_SLOW_THRESHOLD": "1ns",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		logger, capture := newCaptureLogger(slog.LevelDebug)
		old := slog.Default()
		slog.SetDefault(logger)
		t.Cleanup(func() { slog.SetDefault(old) })

		mgr, err := Open(t.Context(), cfg, nil)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() {
			if err := mgr.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		}()
		capture.reset()
		var one int
		if err := mgr.Default().Raw("SELECT 1").Scan(&one).Error; err != nil {
			t.Fatalf("select: %v", err)
		}
		records := capture.snapshot()
		if len(records) != 1 || records[0].Level != slog.LevelWarn {
			t.Fatalf("records = %+v", records)
		}
		assertLogAttrs(t, records[0], "default")
	})
}

func assertLogAttrs(t *testing.T, record capturedLog, connection string) {
	t.Helper()
	if got := record.Attrs["component"]; got != "gorm" {
		t.Fatalf("component = %#v", got)
	}
	if connection != "" {
		if got := record.Attrs["connection"]; got != connection {
			t.Fatalf("connection = %#v, want %q", got, connection)
		}
	} else if _, ok := record.Attrs["connection"].(string); !ok {
		t.Fatalf("connection attr = %#v", record.Attrs["connection"])
	}
	if _, ok := record.Attrs["sql"].(string); !ok {
		t.Fatalf("sql attr = %#v", record.Attrs["sql"])
	}
	if _, ok := record.Attrs["duration"].(time.Duration); !ok {
		t.Fatalf("duration attr = %#v", record.Attrs["duration"])
	}
	if _, ok := record.Attrs["rows"].(int64); !ok {
		t.Fatalf("rows attr = %#v", record.Attrs["rows"])
	}
}
