package event

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type orderPlaced struct {
	OrderID int64
}

type auditable interface {
	AuditEntry() string
}

func (e orderPlaced) AuditEntry() string { return fmt.Sprintf("order %d", e.OrderID) }

type pointerAuditable struct {
	Entry string
}

func (p *pointerAuditable) AuditEntry() string { return p.Entry }

type notAuditable struct{}

var errBoom = errors.New("boom")

func handleOrder(_ context.Context, _ orderPlaced) error { return nil }

func TestListen(t *testing.T) {
	t.Run("exact type matches only identical dynamic type", func(t *testing.T) {
		var calls []string
		events, err := New(
			Listen(func(context.Context, orderPlaced) error {
				calls = append(calls, "value")
				return nil
			}),
			Listen(func(context.Context, *orderPlaced) error {
				calls = append(calls, "pointer")
				return nil
			}),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := events.Dispatch(context.Background(), orderPlaced{OrderID: 1}); err != nil {
			t.Fatalf("Dispatch value: %v", err)
		}
		if err := events.Dispatch(context.Background(), &orderPlaced{OrderID: 2}); err != nil {
			t.Fatalf("Dispatch pointer: %v", err)
		}
		if len(calls) != 2 || calls[0] != "value" || calls[1] != "pointer" {
			t.Fatalf("calls = %v, want [value pointer]", calls)
		}
	})

	t.Run("interface matches implementing types", func(t *testing.T) {
		var got []string
		events, err := New(Listen(func(_ context.Context, e auditable) error {
			if pointer, ok := e.(*orderPlaced); ok && pointer == nil {
				got = append(got, "typed-nil")
				return nil
			}
			got = append(got, e.AuditEntry())
			return nil
		}))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		dispatches := []any{
			orderPlaced{OrderID: 42},
			&pointerAuditable{Entry: "pointer impl"},
			(*orderPlaced)(nil),
			notAuditable{},
		}
		for _, event := range dispatches {
			if err := events.Dispatch(context.Background(), event); err != nil {
				t.Fatalf("Dispatch %T: %v", event, err)
			}
		}
		want := []string{"order 42", "pointer impl", "typed-nil"}
		if len(got) != len(want) {
			t.Fatalf("got = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got = %v, want %v", got, want)
			}
		}
	})

	t.Run("any matches every event", func(t *testing.T) {
		count := 0
		events, err := New(Listen(func(context.Context, any) error {
			count++
			return nil
		}))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		for _, event := range []any{orderPlaced{}, &orderPlaced{}, 7, "text"} {
			if err := events.Dispatch(context.Background(), event); err != nil {
				t.Fatalf("Dispatch %T: %v", event, err)
			}
		}
		if count != 4 {
			t.Fatalf("count = %d, want 4", count)
		}
	})

	t.Run("duplicate registration executes once per registration", func(t *testing.T) {
		count := 0
		listener := Listen(func(context.Context, orderPlaced) error {
			count++
			return nil
		})
		events, err := New(listener, listener)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := events.Dispatch(context.Background(), orderPlaced{}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if count != 2 {
			t.Fatalf("count = %d, want 2", count)
		}
	})

	t.Run("ContinueOnError returns a copy", func(t *testing.T) {
		original := Listen(func(context.Context, orderPlaced) error { return errBoom })
		derived := original.ContinueOnError()
		if original.info.ContinueOnError {
			t.Fatal("original listener mutated by ContinueOnError")
		}
		if !derived.info.ContinueOnError {
			t.Fatal("derived listener does not continue on error")
		}
		events, err := New(original, Listen(func(context.Context, orderPlaced) error { return nil }))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := events.Dispatch(context.Background(), orderPlaced{}); !errors.Is(err, errBoom) {
			t.Fatalf("Dispatch = %v, want %v", err, errBoom)
		}
	})

	t.Run("New rejects nil handler", func(t *testing.T) {
		if _, err := New(Listen[int](nil)); err == nil {
			t.Fatal("New(nil handler) = nil error, want error")
		}
		if _, err := New(Listener{}); err == nil {
			t.Fatal("New(zero listener) = nil error, want error")
		}
	})
}

func TestDispatch(t *testing.T) {
	t.Run("runs matching listeners in registration order", func(t *testing.T) {
		var order []int
		events, err := New(
			Listen(func(context.Context, orderPlaced) error { order = append(order, 1); return nil }),
			Listen(func(context.Context, any) error { order = append(order, 2); return nil }),
			Listen(func(context.Context, orderPlaced) error { order = append(order, 3); return nil }),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := events.Dispatch(context.Background(), orderPlaced{}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if len(order) != 3 || order[0] != 1 || order[1] != 2 || order[2] != 3 {
			t.Fatalf("order = %v, want [1 2 3]", order)
		}
	})

	t.Run("stops at first error by default", func(t *testing.T) {
		var order []int
		events, err := New(
			Listen(func(context.Context, orderPlaced) error { order = append(order, 1); return nil }),
			Listen(func(context.Context, orderPlaced) error { order = append(order, 2); return errBoom }),
			Listen(func(context.Context, orderPlaced) error { order = append(order, 3); return nil }),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		err = events.Dispatch(context.Background(), orderPlaced{})
		if !errors.Is(err, errBoom) {
			t.Fatalf("Dispatch error = %v, want %v", err, errBoom)
		}
		if len(order) != 2 || order[0] != 1 || order[1] != 2 {
			t.Fatalf("order = %v, want [1 2]", order)
		}
	})

	t.Run("ContinueOnError continues and joins errors", func(t *testing.T) {
		errOther := errors.New("other")
		var order []int
		events, err := New(
			Listen(func(context.Context, orderPlaced) error { order = append(order, 1); return errBoom }).ContinueOnError(),
			Listen(func(context.Context, orderPlaced) error { order = append(order, 2); return nil }),
			Listen(func(context.Context, orderPlaced) error { order = append(order, 3); return errOther }),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		err = events.Dispatch(context.Background(), orderPlaced{})
		if !errors.Is(err, errBoom) || !errors.Is(err, errOther) {
			t.Fatalf("Dispatch error = %v, want join of %v and %v", err, errBoom, errOther)
		}
		if len(order) != 3 || order[0] != 1 || order[1] != 2 || order[2] != 3 {
			t.Fatalf("order = %v, want [1 2 3]", order)
		}
	})

	t.Run("nil event returns ErrNilEvent", func(t *testing.T) {
		events, err := New(Listen(func(context.Context, any) error { return nil }))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := events.Dispatch(context.Background(), nil); !errors.Is(err, ErrNilEvent) {
			t.Fatalf("Dispatch(nil) = %v, want %v", err, ErrNilEvent)
		}
	})

	t.Run("context is passed through unchanged", func(t *testing.T) {
		type ctxKey struct{}
		want := context.WithValue(context.Background(), ctxKey{}, "value")
		var got context.Context
		events, err := New(Listen(func(ctx context.Context, _ orderPlaced) error {
			got = ctx
			return nil
		}))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := events.Dispatch(want, orderPlaced{}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if got != want {
			t.Fatal("listener received a different context")
		}
	})

	t.Run("HasListeners reflects matching registrations", func(t *testing.T) {
		events, err := New(Listen(func(context.Context, orderPlaced) error { return nil }))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if !events.HasListeners(orderPlaced{}) {
			t.Fatal("HasListeners(orderPlaced) = false, want true")
		}
		if events.HasListeners(&orderPlaced{}) {
			t.Fatal("HasListeners(*orderPlaced) = true, want false")
		}
		if events.HasListeners(nil) {
			t.Fatal("HasListeners(nil) = true, want false")
		}
	})

	t.Run("nil dispatcher is safe", func(t *testing.T) {
		var events *Dispatcher
		if err := events.Dispatch(context.Background(), orderPlaced{}); err != nil {
			t.Fatalf("nil Dispatch = %v, want nil", err)
		}
		if err := events.Dispatch(context.Background(), nil); !errors.Is(err, ErrNilEvent) {
			t.Fatalf("nil Dispatch(nil) = %v, want %v", err, ErrNilEvent)
		}
		if events.HasListeners(orderPlaced{}) {
			t.Fatal("nil HasListeners = true, want false")
		}
		if infos := events.Listeners(); infos != nil {
			t.Fatalf("nil Listeners = %v, want nil", infos)
		}
	})

	t.Run("panic propagates without recovery", func(t *testing.T) {
		events, err := New(Listen(func(context.Context, orderPlaced) error {
			panic("listener panic")
		}))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() {
			if recovered := recover(); recovered != "listener panic" {
				t.Fatalf("recovered = %v, want listener panic", recovered)
			}
		}()
		_ = events.Dispatch(context.Background(), orderPlaced{})
		t.Fatal("Dispatch did not panic")
	})

	t.Run("concurrent Dispatch is safe", func(t *testing.T) {
		var calls atomic.Int64
		events, err := New(
			Listen(func(context.Context, orderPlaced) error {
				calls.Add(1)
				return nil
			}),
			Listen(func(context.Context, any) error {
				calls.Add(1)
				return nil
			}),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		const workers = 16
		const iterations = 100
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range iterations {
					if err := events.Dispatch(context.Background(), orderPlaced{OrderID: 1}); err != nil {
						t.Errorf("Dispatch: %v", err)
						return
					}
					if !events.HasListeners(orderPlaced{}) {
						t.Error("HasListeners = false, want true")
						return
					}
					if len(events.Listeners()) != 2 {
						t.Errorf("Listeners len = %d, want 2", len(events.Listeners()))
						return
					}
				}
			}()
		}
		wg.Wait()
		want := int64(workers * iterations * 2)
		if got := calls.Load(); got != want {
			t.Fatalf("calls = %d, want %d", got, want)
		}
	})
}

func TestListeners(t *testing.T) {
	t.Run("returns metadata in registration order", func(t *testing.T) {
		events, err := New(
			Listen(handleOrder),
			Listen(func(context.Context, auditable) error { return nil }).ContinueOnError(),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		infos := events.Listeners()
		if len(infos) != 2 {
			t.Fatalf("Listeners len = %d, want 2", len(infos))
		}
		if !strings.HasSuffix(infos[0].Event, "orderPlaced") {
			t.Fatalf("infos[0].Event = %q, want suffix orderPlaced", infos[0].Event)
		}
		if !strings.HasSuffix(infos[0].Listener, "handleOrder") {
			t.Fatalf("infos[0].Listener = %q, want suffix handleOrder", infos[0].Listener)
		}
		if infos[0].Queued || infos[0].ContinueOnError {
			t.Fatalf("infos[0] flags = queued:%v continue:%v, want false/false", infos[0].Queued, infos[0].ContinueOnError)
		}
		if !strings.HasSuffix(infos[1].Event, "auditable") {
			t.Fatalf("infos[1].Event = %q, want suffix auditable", infos[1].Event)
		}
		if infos[1].Listener == "" {
			t.Fatal("infos[1].Listener is empty, want closure name")
		}
		if infos[1].Queued || !infos[1].ContinueOnError {
			t.Fatalf("infos[1] flags = queued:%v continue:%v, want false/true", infos[1].Queued, infos[1].ContinueOnError)
		}
	})

	t.Run("returns a copy unaffected by caller mutation", func(t *testing.T) {
		events, err := New(
			Listen(handleOrder),
			Listen(func(context.Context, auditable) error { return nil }),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		first := events.Listeners()
		first[0] = Info{}
		second := events.Listeners()
		if second[0].Event == "" || second[0].Listener == "" {
			t.Fatalf("second Listeners = %+v, want original metadata", second)
		}
	})

	t.Run("empty dispatcher returns nil", func(t *testing.T) {
		events, err := New()
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if infos := events.Listeners(); len(infos) != 0 {
			t.Fatalf("Listeners = %v, want empty", infos)
		}
	})
}
