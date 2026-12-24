package event

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/queue"
)

type queuedReceiptJob struct {
	OrderID int64 `json:"order_id"`
}

func (queuedReceiptJob) Handle(context.Context) error { return nil }

type unregisteredReceiptJob struct{}

func (unregisteredReceiptJob) Handle(context.Context) error { return nil }

type fakePush struct {
	queue   string
	id      string
	payload []byte
	delay   time.Duration
	ctx     context.Context
}

type fakeQueueDriver struct {
	mu      sync.Mutex
	pushes  []fakePush
	pushErr error
}

func (d *fakeQueueDriver) Push(ctx context.Context, queueName, id string, payload []byte, delay time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.pushErr != nil {
		return d.pushErr
	}
	d.pushes = append(d.pushes, fakePush{
		queue:   queueName,
		id:      id,
		payload: append([]byte(nil), payload...),
		delay:   delay,
		ctx:     ctx,
	})
	return nil
}

func (d *fakeQueueDriver) Reserve(context.Context, []string) (queue.Reserved, error) {
	return nil, errors.New("not used")
}

func (d *fakeQueueDriver) Clear(context.Context, string) (int64, error) { return 0, nil }

func (d *fakeQueueDriver) pushSnapshot() []fakePush {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]fakePush(nil), d.pushes...)
}

func (d *fakeQueueDriver) setPushError(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pushErr = err
}

var fakeDriverSeq atomic.Int64

func openQueuedTestQueue(t *testing.T, driver *fakeQueueDriver, jobs ...any) *queue.Queue {
	t.Helper()
	name := fmt.Sprintf("event_test_%d", fakeDriverSeq.Add(1))
	if err := queue.RegisterDriver(name, func(queue.DriverContext) (queue.Driver, error) {
		return driver, nil
	}); err != nil {
		t.Fatalf("RegisterDriver: %v", err)
	}
	q, err := queue.Open(queue.Config{
		Driver:       name,
		Queue:        "default",
		DBTable:      "queue_jobs",
		MaxAttempts:  1,
		Timeout:      time.Second,
		Backoff:      0,
		DLQ:          "failed",
		PollInterval: time.Second,
	}, queue.Dependencies{}, jobs...)
	if err != nil {
		t.Fatalf("queue.Open: %v", err)
	}
	return q
}

func TestQueued(t *testing.T) {
	t.Run("dispatch enqueues job and passes context", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := openQueuedTestQueue(t, driver, queuedReceiptJob{})
		type ctxKey struct{}
		wantCtx := context.WithValue(context.Background(), ctxKey{}, "value")

		events, err := New(ListenQueued(q, func(e orderPlaced) queuedReceiptJob {
			return queuedReceiptJob{OrderID: e.OrderID}
		}))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := events.Dispatch(wantCtx, orderPlaced{OrderID: 42}); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		pushes := driver.pushSnapshot()
		if len(pushes) != 1 {
			t.Fatalf("pushes = %d, want 1", len(pushes))
		}
		push := pushes[0]
		if push.queue != "default" {
			t.Fatalf("queue = %q, want default", push.queue)
		}
		if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(push.id) {
			t.Fatalf("id = %q, want 32 hex chars", push.id)
		}
		if push.ctx != wantCtx {
			t.Fatal("driver Push received a different context")
		}
		var envelope queue.Envelope
		if err := json.Unmarshal(push.payload, &envelope); err != nil {
			t.Fatalf("decode envelope: %v", err)
		}
		if envelope.Job != "queuedReceiptJob" {
			t.Fatalf("envelope.Job = %q, want queuedReceiptJob", envelope.Job)
		}
		var data queuedReceiptJob
		if err := json.Unmarshal(envelope.Data, &data); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		if data.OrderID != 42 {
			t.Fatalf("data.OrderID = %d, want 42", data.OrderID)
		}
	})

	t.Run("New rejects nil queue and nil job", func(t *testing.T) {
		if _, err := New(ListenQueued[orderPlaced, queuedReceiptJob](nil, func(orderPlaced) queuedReceiptJob {
			return queuedReceiptJob{}
		})); err == nil || !strings.Contains(err.Error(), "nil queue") {
			t.Fatalf("New(nil queue) = %v, want nil queue error", err)
		}
		driver := &fakeQueueDriver{}
		q := openQueuedTestQueue(t, driver, queuedReceiptJob{})
		if _, err := New(ListenQueued[orderPlaced, queuedReceiptJob](q, nil)); err == nil || !strings.Contains(err.Error(), "nil job") {
			t.Fatalf("New(nil job) = %v, want nil job error", err)
		}
	})

	t.Run("unregistered job returns queue error", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := openQueuedTestQueue(t, driver)
		events, err := New(ListenQueued(q, func(orderPlaced) unregisteredReceiptJob {
			return unregisteredReceiptJob{}
		}))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		err = events.Dispatch(context.Background(), orderPlaced{OrderID: 1})
		if err == nil || !strings.Contains(err.Error(), "not registered") {
			t.Fatalf("Dispatch = %v, want not registered error", err)
		}
		if pushes := driver.pushSnapshot(); len(pushes) != 0 {
			t.Fatalf("pushes = %d, want 0", len(pushes))
		}
	})

	t.Run("enqueue failure returns queue error", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		pushErr := errors.New("driver unavailable")
		driver.setPushError(pushErr)
		q := openQueuedTestQueue(t, driver, queuedReceiptJob{})
		events, err := New(ListenQueued(q, func(e orderPlaced) queuedReceiptJob {
			return queuedReceiptJob{OrderID: e.OrderID}
		}))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		err = events.Dispatch(context.Background(), orderPlaced{OrderID: 1})
		if !errors.Is(err, pushErr) {
			t.Fatalf("Dispatch = %v, want %v", err, pushErr)
		}
	})

	t.Run("ContinueOnError keeps running after enqueue failure", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		pushErr := errors.New("driver unavailable")
		driver.setPushError(pushErr)
		q := openQueuedTestQueue(t, driver, queuedReceiptJob{})
		var order []string
		events, err := New(
			ListenQueued(q, func(e orderPlaced) queuedReceiptJob {
				return queuedReceiptJob{OrderID: e.OrderID}
			}).ContinueOnError(),
			Listen(func(context.Context, orderPlaced) error {
				order = append(order, "next")
				return nil
			}),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		err = events.Dispatch(context.Background(), orderPlaced{OrderID: 1})
		if !errors.Is(err, pushErr) {
			t.Fatalf("Dispatch = %v, want %v", err, pushErr)
		}
		if len(order) != 1 || order[0] != "next" {
			t.Fatalf("order = %v, want [next]", order)
		}
	})

	t.Run("ContinueOnError unregistered job does not block later listener", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := openQueuedTestQueue(t, driver, queuedReceiptJob{})
		var order []string
		events, err := New(
			ListenQueued(q, func(orderPlaced) unregisteredReceiptJob {
				return unregisteredReceiptJob{}
			}).ContinueOnError(),
			ListenQueued(q, func(e orderPlaced) queuedReceiptJob {
				return queuedReceiptJob{OrderID: e.OrderID}
			}),
			Listen(func(context.Context, orderPlaced) error {
				order = append(order, "tail")
				return nil
			}),
		)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		err = events.Dispatch(context.Background(), orderPlaced{OrderID: 7})
		if err == nil || !strings.Contains(err.Error(), "not registered") {
			t.Fatalf("Dispatch = %v, want not registered error", err)
		}
		if len(order) != 1 || order[0] != "tail" {
			t.Fatalf("order = %v, want [tail]", order)
		}
		pushes := driver.pushSnapshot()
		if len(pushes) != 1 {
			t.Fatalf("pushes = %d, want 1", len(pushes))
		}
		var envelope queue.Envelope
		if err := json.Unmarshal(pushes[0].payload, &envelope); err != nil {
			t.Fatalf("decode envelope: %v", err)
		}
		if envelope.Job != "queuedReceiptJob" {
			t.Fatalf("envelope.Job = %q, want queuedReceiptJob", envelope.Job)
		}
	})

	t.Run("metadata marks queued listener", func(t *testing.T) {
		driver := &fakeQueueDriver{}
		q := openQueuedTestQueue(t, driver, queuedReceiptJob{})
		events, err := New(ListenQueued(q, func(e orderPlaced) queuedReceiptJob {
			return queuedReceiptJob{OrderID: e.OrderID}
		}).ContinueOnError())
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		infos := events.Listeners()
		if len(infos) != 1 {
			t.Fatalf("Listeners len = %d, want 1", len(infos))
		}
		if !infos[0].Queued || !infos[0].ContinueOnError {
			t.Fatalf("flags = queued:%v continue:%v, want true/true", infos[0].Queued, infos[0].ContinueOnError)
		}
		if infos[0].Listener == "" {
			t.Fatal("Listener name is empty")
		}
	})
}
