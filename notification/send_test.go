package notification

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type sendRecorder struct {
	mu    sync.Mutex
	calls []string
}

func (r *sendRecorder) add(call string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
}

func (r *sendRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

func TestSend(t *testing.T) {
	ctx := context.Background()

	t.Run("delivers in recipient order then channel registration order", func(t *testing.T) {
		var rec sendRecorder
		route := func(u *testUser) (string, bool) { return u.ID, true }
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("first", route, func(ctx context.Context, r string, m Text) error {
				rec.add("first:" + r)
				return nil
			}),
			NewChannel("second", route, func(ctx context.Context, r string, m Text) error {
				rec.add("second:" + r)
				return nil
			}),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			// Deliberately reverse map insertion order; delivery must follow
			// channel registration order.
			return Messages{
				"second": Text{Type: "t", Title: "t", Body: "b"},
				"first":  Text{Type: "t", Title: "t", Body: "b"},
			}, nil
		}}
		if err := notifier.Send(ctx, notif, &testUser{ID: "u1"}, &testUser{ID: "u2"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		want := []string{"first:u1", "second:u1", "first:u2", "second:u2"}
		got := rec.snapshot()
		if len(got) != len(want) {
			t.Fatalf("calls = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("calls = %v, want %v", got, want)
			}
		}
	})

	t.Run("skips missing nil route-false and recipient-type-mismatch", func(t *testing.T) {
		var rec sendRecorder
		adminRouteCalls := 0
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("present", func(u *testUser) (string, bool) { return u.ID, true }, func(ctx context.Context, r string, m Text) error {
				rec.add("present:" + r)
				return nil
			}),
			NewChannel("missing_key", func(u *testUser) (string, bool) { return u.ID, true }, func(ctx context.Context, r string, m Text) error {
				rec.add("missing_key:" + r)
				return nil
			}),
			NewChannel("nil_payload", func(u *testUser) (string, bool) { return u.ID, true }, func(ctx context.Context, r string, m Text) error {
				rec.add("nil_payload:" + r)
				return nil
			}),
			NewChannel("typed_nil_payload", func(u *testUser) (string, bool) { return u.ID, true }, func(ctx context.Context, r string, m *Text) error {
				rec.add("typed_nil_payload:" + r)
				return nil
			}),
			NewChannel("route_false", func(u *testUser) (string, bool) { return u.ID, false }, func(ctx context.Context, r string, m Text) error {
				rec.add("route_false:" + r)
				return nil
			}),
			NewChannel("admin_only", func(a *testAdmin) (string, bool) {
				adminRouteCalls++
				return a.ID, true
			}, func(ctx context.Context, r string, m Text) error {
				rec.add("admin_only:" + r)
				return nil
			}),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{
				"present":           Text{Type: "t", Title: "t", Body: "b"},
				"nil_payload":       nil,
				"typed_nil_payload": (*Text)(nil),
				"route_false":       Text{Type: "t", Title: "t", Body: "b"},
				"admin_only":        Text{Type: "t", Title: "t", Body: "b"},
			}, nil
		}}
		if err := notifier.Send(ctx, notif, &testUser{ID: "u1"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		got := rec.snapshot()
		if len(got) != 1 || got[0] != "present:u1" {
			t.Fatalf("calls = %v, want [present:u1]", got)
		}
		if adminRouteCalls != 0 {
			t.Fatalf("admin route called %d times, want 0", adminRouteCalls)
		}
	})

	t.Run("all channels skipped is a no-op", func(t *testing.T) {
		var rec sendRecorder
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("route_false", func(u *testUser) (string, bool) { return u.ID, false }, func(ctx context.Context, r string, m Text) error {
				rec.add("called")
				return nil
			}),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{"route_false": Text{Type: "t", Title: "t", Body: "b"}}, nil
		}}
		if err := notifier.Send(ctx, notif, &testUser{ID: "u1"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		if got := rec.snapshot(); len(got) != 0 {
			t.Fatalf("calls = %v, want none", got)
		}
	})

	t.Run("messages error delivers nothing for any recipient", func(t *testing.T) {
		var rec sendRecorder
		route := func(u *testUser) (string, bool) { return u.ID, true }
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("ch", route, func(ctx context.Context, r string, m Text) error {
				rec.add("ch:" + r)
				return nil
			}),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		wantErr := errors.New("build failed")
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			if u.ID == "u2" {
				return nil, wantErr
			}
			return Messages{"ch": Text{Type: "t", Title: "t", Body: "b"}}, nil
		}}
		err = notifier.Send(ctx, notif, &testUser{ID: "u1"}, &testUser{ID: "u2"})
		if err == nil || !errors.Is(err, wantErr) {
			t.Fatalf("Send error = %v, want wrapping build failed", err)
		}
		if got := rec.snapshot(); len(got) != 0 {
			t.Fatalf("calls = %v, want none", got)
		}
	})

	t.Run("unknown channel delivers nothing", func(t *testing.T) {
		var rec sendRecorder
		route := func(u *testUser) (string, bool) { return u.ID, true }
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("ch", route, func(ctx context.Context, r string, m Text) error {
				rec.add("ch:" + r)
				return nil
			}),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{
				"ch":    Text{Type: "t", Title: "t", Body: "b"},
				"ghost": Text{Type: "t", Title: "t", Body: "b"},
			}, nil
		}}
		err = notifier.Send(ctx, notif, &testUser{ID: "u1"})
		if err == nil || !strings.Contains(err.Error(), "ghost") {
			t.Fatalf("Send error = %v, want unknown channel ghost", err)
		}
		if got := rec.snapshot(); len(got) != 0 {
			t.Fatalf("calls = %v, want none", got)
		}
	})

	t.Run("payload type mismatch delivers nothing and distinguishes pointer types", func(t *testing.T) {
		var rec sendRecorder
		route := func(u *testUser) (string, bool) { return u.ID, true }
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("text", route, func(ctx context.Context, r string, m Text) error {
				rec.add("text:" + r)
				return nil
			}),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{"text": &Text{Type: "t", Title: "t", Body: "b"}}, nil
		}}
		err = notifier.Send(ctx, notif, &testUser{ID: "u1"})
		if err == nil || !strings.Contains(err.Error(), "text") || !strings.Contains(err.Error(), "message type") {
			t.Fatalf("Send error = %v, want channel/payload type error", err)
		}
		if got := rec.snapshot(); len(got) != 0 {
			t.Fatalf("calls = %v, want none", got)
		}
	})

	t.Run("delivery error stops and includes channel and route without body or data", func(t *testing.T) {
		var rec sendRecorder
		route := func(u *testUser) (string, bool) { return u.ID, true }
		boom := errors.New("smtp down")
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("ok", route, func(ctx context.Context, r string, m Text) error {
				rec.add("ok:" + r)
				return nil
			}),
			NewChannel("broken", route, func(ctx context.Context, r string, m Text) error {
				rec.add("broken:" + r)
				return boom
			}),
			NewChannel("after", route, func(ctx context.Context, r string, m Text) error {
				rec.add("after:" + r)
				return nil
			}),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{
				"ok":     Text{Type: "t", Title: "SECRET_TITLE", Body: "SECRET_BODY", Data: map[string]any{"secret": "SECRET_DATA"}},
				"broken": Text{Type: "t", Title: "SECRET_TITLE", Body: "SECRET_BODY", Data: map[string]any{"secret": "SECRET_DATA"}},
				"after":  Text{Type: "t", Title: "t", Body: "b"},
			}, nil
		}}
		err = notifier.Send(ctx, notif, &testUser{ID: "u1"}, &testUser{ID: "u2"})
		if err == nil || !errors.Is(err, boom) {
			t.Fatalf("Send error = %v, want wrapping smtp down", err)
		}
		if !strings.Contains(err.Error(), `"broken"`) || !strings.Contains(err.Error(), "u1") {
			t.Fatalf("Send error = %q, want channel broken and route u1", err)
		}
		for _, secret := range []string{"SECRET_TITLE", "SECRET_BODY", "SECRET_DATA"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("Send error leaked %q: %v", secret, err)
			}
		}
		got := rec.snapshot()
		want := []string{"ok:u1", "broken:u1"}
		if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("calls = %v, want %v", got, want)
		}
	})

	t.Run("zero recipients no-op does not call Messages", func(t *testing.T) {
		var rec sendRecorder
		route := func(u *testUser) (string, bool) { return u.ID, true }
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("ch", route, func(ctx context.Context, r string, m Text) error {
				rec.add("ch:" + r)
				return nil
			}),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		called := false
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			called = true
			return Messages{"ch": Text{Type: "t", Title: "t", Body: "b"}}, nil
		}}
		if err := notifier.Send(ctx, notif); err != nil {
			t.Fatalf("Send: %v", err)
		}
		if called {
			t.Fatalf("Messages called for zero recipients")
		}
		if got := rec.snapshot(); len(got) != 0 {
			t.Fatalf("calls = %v, want none", got)
		}
	})

	t.Run("nil notification and nil notifier return errors", func(t *testing.T) {
		route := func(u *testUser) (string, bool) { return u.ID, true }
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("ch", route, func(ctx context.Context, r string, m Text) error { return nil }),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := notifier.Send(ctx, nil, &testUser{ID: "u1"}); err == nil {
			t.Fatalf("Send nil notification = nil error")
		}
		typedNilCalls.Store(0)
		var typedNil *ptrNotification
		if err := notifier.Send(ctx, typedNil, &testUser{ID: "u1"}); err == nil {
			t.Fatalf("Send typed nil notification = nil error")
		}
		if n := typedNilCalls.Load(); n != 0 {
			t.Fatalf("typed nil Messages called %d times", n)
		}
		var nilNotifier *Notifier
		if err := nilNotifier.Send(ctx, funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return nil, nil
		}}, &testUser{ID: "u1"}); err == nil {
			t.Fatalf("nil notifier Send = nil error")
		}
	})

	t.Run("concurrent send", func(t *testing.T) {
		var mu sync.Mutex
		calls := 0
		route := func(u *testUser) (string, bool) { return u.ID, true }
		notifier, err := New(Options{Channels: []Channel{
			NewChannel("one", route, func(ctx context.Context, r string, m Text) error {
				mu.Lock()
				calls++
				mu.Unlock()
				return nil
			}),
			NewChannel("two", route, func(ctx context.Context, r string, m Text) error {
				mu.Lock()
				calls++
				mu.Unlock()
				return nil
			}),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{
				"one": Text{Type: "t", Title: "t", Body: "b"},
				"two": Text{Type: "t", Title: "t", Body: "b"},
			}, nil
		}}
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 10 {
					if err := notifier.Send(ctx, notif, &testUser{ID: "u1"}, &testUser{ID: "u2"}); err != nil {
						t.Errorf("Send: %v", err)
					}
				}
			}()
		}
		wg.Wait()
		if calls != 8*10*2*2 {
			t.Fatalf("calls = %d, want %d", calls, 8*10*2*2)
		}
	})
}

var typedNilCalls atomic.Int32

type ptrNotification struct{}

func (p *ptrNotification) Messages(u *testUser) (Messages, error) {
	if p == nil {
		typedNilCalls.Add(1)
	}
	return nil, nil
}
