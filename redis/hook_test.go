package redis

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

type capturedRecord struct {
	level   slog.Level
	message string
	attrs   map[string]any
}

type captureState struct {
	mu      sync.Mutex
	records []capturedRecord
}

func (s *captureState) snapshot() []capturedRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]capturedRecord(nil), s.records...)
}

func (s *captureState) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = nil
}

type captureHandler struct {
	state *captureState
	level slog.Level
	base  []slog.Attr
}

func newCaptureHandler() (*captureHandler, *captureState) {
	state := &captureState{}
	return &captureHandler{state: state, level: slog.LevelDebug}, state
}

func (h *captureHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := make(map[string]any, len(h.base)+r.NumAttrs())
	for _, a := range h.base {
		attrs[a.Key] = a.Value.Any()
	}
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Any()
		return true
	})
	h.state.mu.Lock()
	h.state.records = append(h.state.records, capturedRecord{
		level:   r.Level,
		message: r.Message,
		attrs:   attrs,
	})
	h.state.mu.Unlock()
	return nil
}

func (h *captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clone := &captureHandler{
		state: h.state,
		level: h.level,
		base:  append(append([]slog.Attr(nil), h.base...), attrs...),
	}
	return clone
}

func (h *captureHandler) WithGroup(string) slog.Handler {
	return h
}

func TestHook(t *testing.T) {
	const password = "hunter2-secret-password"
	const secretValue = "secret-value-123"
	mr := miniredis.RunT(t)
	mr.RequireAuth(password)
	host, port := splitRedisAddr(t, mr.Addr())

	openWith := func(t *testing.T, logger *slog.Logger, debug bool, slow time.Duration) *Manager {
		t.Helper()
		cfg := Config{
			Default: "default",
			Debug:   debug,
			Connections: map[string]ConnectionConfig{
				"default": {
					Mode:          "standalone",
					Host:          host,
					Port:          port,
					Password:      password,
					PoolSize:      10,
					DialTimeout:   time.Second,
					ReadTimeout:   time.Second,
					WriteTimeout:  time.Second,
					SlowThreshold: slow,
				},
			},
		}
		mgr, err := Open(t.Context(), cfg, logger)
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		return mgr
	}

	assertNoArgsOrSecret := func(t *testing.T, rec capturedRecord) {
		t.Helper()
		text := fmt.Sprintf("%v", rec.attrs)
		assertNoSecret(t, text, password, secretValue)
		if _, ok := rec.attrs["args"]; ok {
			t.Fatalf("record includes args: %v", rec.attrs)
		}
		if _, ok := rec.attrs["value"]; ok {
			t.Fatalf("record includes value: %v", rec.attrs)
		}
	}

	t.Run("errors logged and normal commands silent", func(t *testing.T) {
		handler, state := newCaptureHandler()
		mgr := openWith(t, slog.New(handler), false, 50*time.Millisecond)
		defer mgr.Close()
		state.reset()

		client := mgr.Default()
		ctx := t.Context()
		if err := client.Raw().Set(ctx, "user:1", secretValue, 0).Err(); err != nil {
			t.Fatalf("Set = %v", err)
		}
		if _, err := client.Raw().Get(ctx, "missing").Result(); !errors.Is(err, goredis.Nil) {
			t.Fatalf("Get missing error = %v", err)
		}
		if _, err := client.Raw().HGet(ctx, "user:1", "field").Result(); err == nil {
			t.Fatal("expected WRONGTYPE error")
		}

		records := state.snapshot()
		if len(records) != 1 {
			t.Fatalf("records = %+v, want only the error record", records)
		}
		rec := records[0]
		if rec.level != slog.LevelError {
			t.Fatalf("level = %v, want ERROR", rec.level)
		}
		if rec.attrs["component"] != "redis" || rec.attrs["connection"] != "default" {
			t.Fatalf("attrs = %v", rec.attrs)
		}
		if rec.attrs["command"] != "hget" || rec.attrs["key"] != "user:1" {
			t.Fatalf("command/key attrs = %v", rec.attrs)
		}
		if _, ok := rec.attrs["duration"].(time.Duration); !ok {
			t.Fatalf("duration attr = %T", rec.attrs["duration"])
		}
		if rec.attrs["err"] == nil {
			t.Fatalf("err attr missing: %v", rec.attrs)
		}
		if len(rec.attrs) != 6 {
			t.Fatalf("unexpected attrs: %v", rec.attrs)
		}
		assertNoArgsOrSecret(t, rec)
	})

	t.Run("slow commands logged at warn", func(t *testing.T) {
		handler, state := newCaptureHandler()
		mgr := openWith(t, slog.New(handler), false, time.Nanosecond)
		defer mgr.Close()
		state.reset()

		if err := mgr.Default().Raw().Set(t.Context(), "user:1", secretValue, 0).Err(); err != nil {
			t.Fatalf("Set = %v", err)
		}
		records := state.snapshot()
		if len(records) != 1 {
			t.Fatalf("records = %+v, want 1 slow record", records)
		}
		rec := records[0]
		if rec.level != slog.LevelWarn {
			t.Fatalf("level = %v, want WARN", rec.level)
		}
		if rec.attrs["command"] != "set" || rec.attrs["key"] != "user:1" {
			t.Fatalf("attrs = %v", rec.attrs)
		}
		if _, ok := rec.attrs["err"]; ok {
			t.Fatalf("slow record must not carry err: %v", rec.attrs)
		}
		if len(rec.attrs) != 5 {
			t.Fatalf("unexpected attrs: %v", rec.attrs)
		}
		assertNoArgsOrSecret(t, rec)
	})

	t.Run("debug logs every command without values and covers pipelines", func(t *testing.T) {
		handler, state := newCaptureHandler()
		mgr := openWith(t, slog.New(handler), true, time.Hour)
		defer mgr.Close()
		state.reset()

		ctx := t.Context()
		raw := mgr.Default().Raw()
		if err := raw.Set(ctx, "user:1", secretValue, 0).Err(); err != nil {
			t.Fatalf("Set = %v", err)
		}
		if _, err := raw.Get(ctx, "user:1").Result(); err != nil {
			t.Fatalf("Get = %v", err)
		}
		pipe := raw.Pipeline()
		pipe.Set(ctx, "p:1", secretValue, 0)
		pipe.Get(ctx, "p:1")
		if _, err := pipe.Exec(ctx); err != nil {
			t.Fatalf("Pipeline = %v", err)
		}

		records := state.snapshot()
		if len(records) != 4 {
			t.Fatalf("records = %+v, want 4", records)
		}
		wantCommands := []string{"set", "get", "set", "get"}
		wantKeys := []string{"user:1", "user:1", "p:1", "p:1"}
		for i, rec := range records {
			if rec.level != slog.LevelDebug {
				t.Fatalf("record %d level = %v, want DEBUG", i, rec.level)
			}
			if rec.attrs["command"] != wantCommands[i] || rec.attrs["key"] != wantKeys[i] {
				t.Fatalf("record %d attrs = %v", i, rec.attrs)
			}
			if len(rec.attrs) != 5 {
				t.Fatalf("record %d unexpected attrs: %v", i, rec.attrs)
			}
			assertNoArgsOrSecret(t, rec)
		}
	})
}
