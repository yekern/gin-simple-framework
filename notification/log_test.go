package notification

import (
	"context"
	"log/slog"
	"sync"
	"testing"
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

type captureHandler struct {
	state  *captureState
	parent map[string]any
	groups []string
	min    slog.Level
}

func newCaptureHandler() *captureHandler {
	return &captureHandler{state: &captureState{}, parent: map[string]any{}, min: slog.LevelInfo}
}

func (h *captureHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.min
}

func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := make(map[string]any, len(h.parent)+r.NumAttrs())
	for k, v := range h.parent {
		attrs[k] = v
	}
	prefix := ""
	for _, g := range h.groups {
		prefix += g + "."
	}
	r.Attrs(func(a slog.Attr) bool {
		attrs[prefix+a.Key] = a.Value.Any()
		return true
	})
	h.state.mu.Lock()
	h.state.records = append(h.state.records, capturedRecord{level: r.Level, message: r.Message, attrs: attrs})
	h.state.mu.Unlock()
	return nil
}

func (h *captureHandler) with(attrs []slog.Attr, group string) *captureHandler {
	parent := make(map[string]any, len(h.parent)+len(attrs))
	for k, v := range h.parent {
		parent[k] = v
	}
	for _, a := range attrs {
		parent[a.Key] = a.Value.Any()
	}
	groups := append([]string(nil), h.groups...)
	if group != "" {
		groups = append(groups, group)
	}
	return &captureHandler{state: h.state, parent: parent, groups: groups, min: h.min}
}

func (h *captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return h.with(attrs, "")
}

func (h *captureHandler) WithGroup(name string) slog.Handler {
	return h.with(nil, name)
}

func (h *captureHandler) snapshot() []capturedRecord {
	h.state.mu.Lock()
	defer h.state.mu.Unlock()
	return append([]capturedRecord(nil), h.state.records...)
}

func TestLogChannel(t *testing.T) {
	ctx := context.Background()

	t.Run("logs Text at info level with required attributes", func(t *testing.T) {
		handler := newCaptureHandler()
		logger := slog.New(handler)
		ch := LogChannel(logger, func(u *testUser) (string, bool) {
			return "user:" + u.ID, u.ID != ""
		})
		if ch.name != ChannelLog {
			t.Fatalf("channel name = %q, want %q", ch.name, ChannelLog)
		}
		if ch.messageType.String() != "notification.Text" {
			t.Fatalf("channel message type = %s, want notification.Text", ch.messageType)
		}
		notifier, err := New(Options{Channels: []Channel{ch}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{ChannelLog: Text{
				Type:  "welcome",
				Title: "欢迎",
				Body:  "hello",
				Link:  "/welcome",
				Data:  map[string]any{"secret": "hidden"},
			}}, nil
		}}
		if err := notifier.Send(ctx, notif, &testUser{ID: "1"}, &testUser{ID: "2"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		records := handler.snapshot()
		if len(records) != 2 {
			t.Fatalf("records = %d, want 2", len(records))
		}
		for i, wantRecipient := range []string{"user:1", "user:2"} {
			rec := records[i]
			if rec.level != slog.LevelInfo {
				t.Fatalf("record %d level = %v, want Info", i, rec.level)
			}
			want := map[string]any{
				"component": "notification",
				"channel":   "log",
				"recipient": wantRecipient,
				"type":      "welcome",
				"title":     "欢迎",
				"body":      "hello",
				"link":      "/welcome",
			}
			for key, value := range want {
				if rec.attrs[key] != value {
					t.Fatalf("record %d attr %q = %v, want %v (attrs=%v)", i, key, rec.attrs[key], value, rec.attrs)
				}
			}
			if _, ok := rec.attrs["data"]; ok {
				t.Fatalf("record %d unexpectedly logged data attr: %v", i, rec.attrs)
			}
			if len(rec.attrs) != len(want) {
				t.Fatalf("record %d attrs = %v, want %d attrs", i, rec.attrs, len(want))
			}
		}
	})

	t.Run("route false skips logging", func(t *testing.T) {
		handler := newCaptureHandler()
		ch := LogChannel(slog.New(handler), func(u *testUser) (string, bool) {
			return u.ID, false
		})
		notifier, err := New(Options{Channels: []Channel{ch}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{ChannelLog: Text{Type: "t", Title: "t", Body: "b"}}, nil
		}}
		if err := notifier.Send(ctx, notif, &testUser{ID: "1"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		if records := handler.snapshot(); len(records) != 0 {
			t.Fatalf("records = %d, want 0", len(records))
		}
	})

	t.Run("nil logger uses slog.Default", func(t *testing.T) {
		previous := slog.Default()
		handler := newCaptureHandler()
		slog.SetDefault(slog.New(handler))
		t.Cleanup(func() { slog.SetDefault(previous) })

		ch := LogChannel(nil, func(u *testUser) (string, bool) { return u.ID, true })
		notifier, err := New(Options{Channels: []Channel{ch}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{ChannelLog: Text{Type: "t", Title: "title", Body: "body", Link: "/l"}}, nil
		}}
		if err := notifier.Send(ctx, notif, &testUser{ID: "u1"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		records := handler.snapshot()
		if len(records) != 1 {
			t.Fatalf("records = %d, want 1", len(records))
		}
		if records[0].attrs["recipient"] != "u1" || records[0].attrs["component"] != "notification" || records[0].attrs["channel"] != "log" {
			t.Fatalf("record attrs = %v", records[0].attrs)
		}
	})
}
