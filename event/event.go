package event

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sync"

	"github.com/yekern/gin-simple-framework/queue"
)

// ErrNilEvent is returned by Dispatch when the event argument is nil.
var ErrNilEvent = errors.New("event: nil event")

// Listener is an opaque listener registration built by Listen or ListenQueued.
type Listener struct {
	// eventType is the registered event type E: a concrete type, an interface, or any.
	eventType reflect.Type
	// handle adapts the typed listener function to an untyped event value.
	handle func(ctx context.Context, event any) error
	// invalid records a construction problem New reports.
	invalid error
	// info holds the metadata exposed through Dispatcher.Listeners.
	info Info
}

// Info is listener metadata returned by Dispatcher.Listeners in registration order.
type Info struct {
	Event           string // event type name (interface or concrete type)
	Listener        string // listener function name; empty when unavailable
	Queued          bool
	ContinueOnError bool
}

// Listen registers a listener for event type E. E may be a concrete type, an
// interface, or any. When handle is nil the resulting Listener is invalid and
// New reports an error.
func Listen[E any](handle func(ctx context.Context, event E) error) Listener {
	eventType := reflect.TypeOf((*E)(nil)).Elem()

	listener := Listener{
		eventType: eventType,
		info: Info{
			Event:    eventType.String(),
			Listener: funcName(handle),
		},
	}
	if handle != nil {
		listener.handle = func(ctx context.Context, event any) error {
			return handle(ctx, event.(E))
		}
	}
	return listener
}

// ListenQueued registers a listener that turns event E into queue job J and
// enqueues it when the event is dispatched; it does not wait for a worker.
// A nil q or nil job yields an invalid Listener that New rejects.
func ListenQueued[E, J any](q *queue.Queue, job func(event E) J) Listener {
	eventType := reflect.TypeOf((*E)(nil)).Elem()
	listener := Listener{
		eventType: eventType,
		info: Info{
			Event:    eventType.String(),
			Listener: funcName(job),
			Queued:   true,
		},
	}
	switch {
	case q == nil:
		listener.invalid = errors.New("nil queue")
	case job == nil:
		listener.invalid = errors.New("nil job")
	default:
		listener.handle = func(ctx context.Context, event any) error {
			_, err := q.Dispatch(ctx, job(event.(E)))
			return err
		}
	}
	return listener
}

// ContinueOnError returns a copy of the listener that keeps dispatching after
// this listener fails; all errors are joined and returned at the end.
func (l Listener) ContinueOnError() Listener {
	l.info.ContinueOnError = true
	return l
}

// Dispatcher holds an immutable listener list and a per-event-type match cache.
type Dispatcher struct {
	listeners []Listener
	matches   sync.Map // reflect.Type -> []int (indices into listeners, in registration order)
}

// New validates listeners and returns a Dispatcher. The same listener may be
// registered multiple times and will run once per registration.
func New(listeners ...Listener) (*Dispatcher, error) {
	out := make([]Listener, len(listeners))
	for i, listener := range listeners {
		if listener.eventType == nil {
			return nil, fmt.Errorf("event: listener #%d: invalid listener", i+1)
		}
		if listener.invalid != nil {
			return nil, fmt.Errorf("event: listener #%d: %w", i+1, listener.invalid)
		}
		if listener.handle == nil {
			return nil, fmt.Errorf("event: listener #%d: nil handler", i+1)
		}
		out[i] = listener
	}
	return &Dispatcher{listeners: out}, nil
}

// Dispatch runs every listener matching the dynamic type of event in
// registration order on the calling goroutine. A nil event returns ErrNilEvent.
func (d *Dispatcher) Dispatch(ctx context.Context, event any) error {
	if event == nil {
		return ErrNilEvent
	}
	if d == nil {
		return nil
	}
	var errs []error
	for _, index := range d.matchIndices(reflect.TypeOf(event)) {
		listener := &d.listeners[index]
		err := listener.handle(ctx, event)
		if err == nil {
			continue
		}
		errs = append(errs, err)
		if !listener.info.ContinueOnError {
			if len(errs) == 1 {
				return err
			}
			return errors.Join(errs...)
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.Join(errs...)
}

// HasListeners reports whether any listener would receive event. A nil event
// or a nil dispatcher reports false.
func (d *Dispatcher) HasListeners(event any) bool {
	if event == nil || d == nil {
		return false
	}
	return len(d.matchIndices(reflect.TypeOf(event))) > 0
}

// Listeners returns a copy of the listener metadata in registration order.
func (d *Dispatcher) Listeners() []Info {
	if d == nil || len(d.listeners) == 0 {
		return nil
	}
	out := make([]Info, len(d.listeners))
	for i, listener := range d.listeners {
		out[i] = listener.info
	}
	return out
}

func (d *Dispatcher) matchIndices(eventType reflect.Type) []int {
	if cached, ok := d.matches.Load(eventType); ok {
		return cached.([]int)
	}
	var matched []int
	for i := range d.listeners {
		if listenerMatches(d.listeners[i].eventType, eventType) {
			matched = append(matched, i)
		}
	}
	actual, _ := d.matches.LoadOrStore(eventType, matched)
	return actual.([]int)
}

func listenerMatches(registered, dynamic reflect.Type) bool {
	if registered.Kind() == reflect.Interface {
		return dynamic.Implements(registered)
	}
	return dynamic == registered
}

func funcName(fn any) string {
	if fn == nil {
		return ""
	}
	value := reflect.ValueOf(fn)
	if value.Kind() != reflect.Func || value.IsNil() {
		return ""
	}
	f := runtime.FuncForPC(value.Pointer())
	if f == nil {
		return ""
	}
	return f.Name()
}
