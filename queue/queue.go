package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/redis"
)

const bulkBatchSize = 1000

var (
	// ErrLeaseLost is reported when a reservation no longer belongs to the worker.
	ErrLeaseLost = errors.New("queue: lease lost")
	// ErrDeadLetterQueue is reported when a worker reserves from the dead-letter queue.
	ErrDeadLetterQueue = errors.New("queue: reserved from dead-letter queue")
	// ErrUnsupported is returned when the active driver lacks an optional capability.
	ErrUnsupported = errors.New("queue: unsupported operation")

	tableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Handler is implemented by every registered job type.
type Handler interface {
	Handle(ctx context.Context) error
}

// Named optionally overrides the default struct-type job name.
type Named interface {
	JobName() string
}

// Options describes a job's queue and retry behavior.
type Options struct {
	Queue   string
	Tries   int
	Timeout time.Duration
	Backoff time.Duration
}

// Optioned optionally supplies job-level options.
type Optioned interface {
	JobOptions() Options
}

// Envelope is the JSON payload stored in the queue for each job.
type Envelope struct {
	ID           string          `json:"id"`
	Job          string          `json:"job"`
	Data         json.RawMessage `json:"data"`
	DispatchedAt int64           `json:"dispatched_at"`
}

// DeadLetter is the JSON payload stored in the dead-letter queue.
type DeadLetter struct {
	ID       string          `json:"id"`
	Job      string          `json:"job"`
	Queue    string          `json:"queue"`
	Payload  json.RawMessage `json:"payload"`
	Attempts int             `json:"attempts"`
	Error    string          `json:"error"`
	FailedAt int64           `json:"failed_at"`
}

// JobInfo is shared by lifecycle events.
type JobInfo struct {
	ID          string
	Job         string
	Queue       string
	Attempt     int
	MaxAttempts int
}

// JobSucceeded is emitted after a job succeeds and its reservation is deleted.
type JobSucceeded struct {
	JobInfo
	Duration time.Duration
}

// JobFailed is emitted after every failed attempt.
type JobFailed struct {
	JobInfo
	Err      error
	Duration time.Duration
}

// JobRetrying is emitted after a failed attempt was released for retry.
type JobRetrying struct {
	JobInfo
	Err   error
	Delay time.Duration
}

// JobDeadLettered is emitted after a final failure was pushed to the DLQ.
type JobDeadLettered struct {
	JobInfo
	Err      error
	DLQ      string
	Duration time.Duration
}

// Dependencies are the optional managers injected into driver factories.
type Dependencies struct {
	Env    *config.Env       // custom drivers may read configuration keys
	Redis  *redis.Manager    // required by the redis driver
	DB     *database.Manager // required by the database driver
	Logger *slog.Logger      // defaults to slog.Default()
}

type eventHandlers struct {
	success    []func(context.Context, JobSucceeded)
	failure    []func(context.Context, JobFailed)
	retry      []func(context.Context, JobRetrying)
	deadLetter []func(context.Context, JobDeadLettered)
}

type jobRegistration struct {
	name    string
	typ     reflect.Type
	options Options
}

// Queue dispatches jobs and creates workers. It is safe for concurrent use.
type Queue struct {
	cfg    Config
	driver Driver
	jobs   map[string]jobRegistration
	byType map[reflect.Type]jobRegistration
	logger *slog.Logger
	queue  string
	delay  time.Duration
	events eventHandlers
}

// Open validates cfg, registers jobs, resolves cfg.Driver through the driver
// registry, and builds a Queue.
func Open(cfg Config, deps Dependencies, jobs ...any) (*Queue, error) {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}

	var errs []error

	driverName := normalizeDriverName(cfg.Driver)
	cfg.Driver = driverName
	if driverName == "" {
		errs = append(errs, errors.New("queue: QUEUE_DRIVER must not be empty"))
	}

	cfg.Queue = strings.TrimSpace(cfg.Queue)
	if cfg.Queue == "" {
		cfg.Queue = defaultQueueName
	}
	if cfg.MaxAttempts < 1 {
		errs = append(errs, fmt.Errorf("queue: QUEUE_MAX_ATTEMPTS must be at least 1, got %d", cfg.MaxAttempts))
	}
	if cfg.Timeout <= 0 {
		errs = append(errs, fmt.Errorf("queue: QUEUE_TIMEOUT must be positive, got %s", cfg.Timeout))
	}
	if cfg.Backoff < 0 {
		errs = append(errs, fmt.Errorf("queue: QUEUE_BACKOFF must not be negative, got %s", cfg.Backoff))
	}
	if cfg.PollInterval <= 0 {
		errs = append(errs, fmt.Errorf("queue: QUEUE_POLL_INTERVAL must be positive, got %s", cfg.PollInterval))
	}
	if !tableNamePattern.MatchString(cfg.DBTable) {
		errs = append(errs, fmt.Errorf("queue: QUEUE_DB_TABLE %q is not a valid table name", cfg.DBTable))
	}
	if cfg.DLQ != "" && cfg.Queue == cfg.DLQ {
		errs = append(errs, fmt.Errorf("queue: QUEUE_DLQ must differ from QUEUE_NAME (both %q)", cfg.DLQ))
	}

	var factory DriverFactory
	if driverName != "" {
		var ok bool
		factory, ok = lookupDriver(driverName)
		if !ok {
			errs = append(errs, fmt.Errorf("queue: QUEUE_DRIVER %q is not registered", driverName))
		}
	}

	byName := make(map[string]jobRegistration)
	byType := make(map[reflect.Type]jobRegistration)
	for _, job := range jobs {
		reg, err := inspectJob(job, cfg.DLQ)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if existing, ok := byName[reg.name]; ok {
			errs = append(errs, fmt.Errorf("queue: duplicate job name %q (%s and %s)", reg.name, existing.typ, reg.typ))
			continue
		}
		byName[reg.name] = reg
		byType[reg.typ] = reg
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	driver, err := factory(DriverContext{Dependencies: deps, Config: cfg})
	if err != nil {
		return nil, fmt.Errorf("queue: driver %q: %w", driverName, err)
	}
	if driver == nil {
		return nil, fmt.Errorf("queue: driver %q returned nil driver", driverName)
	}

	return &Queue{
		cfg:    cfg,
		driver: driver,
		jobs:   byName,
		byType: byType,
		logger: deps.Logger.With("component", "queue"),
	}, nil
}

func inspectJob(job any, dlq string) (jobRegistration, error) {
	typ, err := jobStructType(job)
	if err != nil {
		return jobRegistration{}, err
	}
	zero := reflect.New(typ).Interface()
	if _, ok := zero.(Handler); !ok {
		return jobRegistration{}, fmt.Errorf("queue: job %s must implement Handle(context.Context) error", typ)
	}

	name := typ.Name()
	if named, ok := zero.(Named); ok {
		name = named.JobName()
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return jobRegistration{}, fmt.Errorf("queue: job %s has an empty name", typ)
	}

	var opts Options
	if optioned, ok := zero.(Optioned); ok {
		opts = optioned.JobOptions()
	}
	if dlq != "" && opts.Queue == dlq {
		return jobRegistration{}, fmt.Errorf("queue: job %q targets QUEUE_DLQ %q", name, dlq)
	}

	return jobRegistration{name: name, typ: typ, options: opts}, nil
}

func jobStructType(job any) (reflect.Type, error) {
	if job == nil {
		return nil, errors.New("queue: job must not be nil")
	}
	typ := reflect.TypeOf(job)
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return nil, fmt.Errorf("queue: job %T must be a struct or pointer to struct", job)
	}
	return typ, nil
}

type outboundJob struct {
	id      string
	queue   string
	payload []byte
	delay   time.Duration
}

func (q *Queue) effectiveQueue(reg jobRegistration) string {
	if q.queue != "" {
		return q.queue
	}
	if reg.options.Queue != "" {
		return reg.options.Queue
	}
	return q.cfg.Queue
}

func (q *Queue) prepare(job any) (outboundJob, error) {
	typ, err := jobStructType(job)
	if err != nil {
		return outboundJob{}, err
	}
	reg, ok := q.byType[typ]
	if !ok {
		return outboundJob{}, fmt.Errorf("queue: job %s is not registered", typ)
	}

	queueName := q.effectiveQueue(reg)
	if q.cfg.DLQ != "" && queueName == q.cfg.DLQ {
		return outboundJob{}, fmt.Errorf("queue: refusing to dispatch job %q to dead-letter queue %q", reg.name, queueName)
	}

	data, err := json.Marshal(job)
	if err != nil {
		return outboundJob{}, fmt.Errorf("queue: encode job %q: %w", reg.name, err)
	}
	id, err := newJobID()
	if err != nil {
		return outboundJob{}, err
	}
	payload, err := json.Marshal(Envelope{
		ID:           id,
		Job:          reg.name,
		Data:         json.RawMessage(data),
		DispatchedAt: time.Now().UnixMilli(),
	})
	if err != nil {
		return outboundJob{}, fmt.Errorf("queue: encode envelope for job %q: %w", reg.name, err)
	}

	return outboundJob{
		id:      id,
		queue:   queueName,
		payload: payload,
		delay:   q.delay,
	}, nil
}

func newJobID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("queue: generate job id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// Dispatch encodes job into an Envelope, pushes it through the driver, and
// returns the generated 32-character lowercase hex job ID.
func (q *Queue) Dispatch(ctx context.Context, job any) (string, error) {
	out, err := q.prepare(job)
	if err != nil {
		return "", err
	}
	if err := q.driver.Push(ctx, out.queue, out.id, out.payload, out.delay); err != nil {
		return "", fmt.Errorf("queue: push to %q: %w", out.queue, err)
	}
	return out.id, nil
}

// Bulk dispatches every job. It validates and encodes all jobs before pushing;
// partial failures are possible once pushing starts and return no IDs.
func (q *Queue) Bulk(ctx context.Context, jobs ...any) ([]string, error) {
	if len(jobs) == 0 {
		return []string{}, nil
	}

	outbound := make([]outboundJob, len(jobs))
	ids := make([]string, len(jobs))
	for i, job := range jobs {
		out, err := q.prepare(job)
		if err != nil {
			return nil, err
		}
		outbound[i] = out
		ids[i] = out.id
	}

	if pusher, ok := q.driver.(BulkPusher); ok {
		if err := q.bulkPush(ctx, pusher, outbound); err != nil {
			return nil, err
		}
		return ids, nil
	}

	for _, out := range outbound {
		if err := q.driver.Push(ctx, out.queue, out.id, out.payload, out.delay); err != nil {
			return nil, fmt.Errorf("queue: push to %q: %w", out.queue, err)
		}
	}
	return ids, nil
}

type queueItems struct {
	queue string
	items []PushItem
}

func (q *Queue) bulkPush(ctx context.Context, pusher BulkPusher, outbound []outboundJob) error {
	groups := make([]queueItems, 0)
	index := make(map[string]int)
	for _, out := range outbound {
		i, ok := index[out.queue]
		if !ok {
			i = len(groups)
			index[out.queue] = i
			groups = append(groups, queueItems{queue: out.queue})
		}
		groups[i].items = append(groups[i].items, PushItem{
			ID:      out.id,
			Payload: out.payload,
			Delay:   out.delay,
		})
	}

	for _, group := range groups {
		for start := 0; start < len(group.items); start += bulkBatchSize {
			end := start + bulkBatchSize
			if end > len(group.items) {
				end = len(group.items)
			}
			if err := pusher.PushBulk(ctx, group.queue, group.items[start:end]); err != nil {
				return fmt.Errorf("queue: bulk push to %q: %w", group.queue, err)
			}
		}
	}
	return nil
}

// OnQueue returns a Queue copy that dispatches to name.
func (q *Queue) OnQueue(name string) *Queue {
	next := *q
	next.queue = name
	return &next
}

// Delay returns a Queue copy that delays its next dispatches by d.
func (q *Queue) Delay(d time.Duration) *Queue {
	next := *q
	next.delay = d
	return &next
}

// Clear removes all jobs from queue through the driver.
func (q *Queue) Clear(ctx context.Context, queue string) (int64, error) {
	return q.driver.Clear(ctx, queue)
}

// Sizes returns queue sizes when the driver implements Sizer, otherwise
// ErrUnsupported.
func (q *Queue) Sizes(ctx context.Context, queue string) (Sizes, error) {
	sizer, ok := q.driver.(Sizer)
	if !ok {
		return Sizes{}, ErrUnsupported
	}
	return sizer.Sizes(ctx, queue)
}

// DLQ returns the effective dead-letter queue name; empty means disabled.
func (q *Queue) DLQ() string {
	return q.cfg.DLQ
}

// RetryDeadLetters reserves dead letters from the configured DLQ and pushes
// re-encoded envelopes back to their original queues. limit <= 0 means
// unlimited. Each replay gets a fresh job ID and DispatchedAt timestamp.
func (q *Queue) RetryDeadLetters(ctx context.Context, limit int) (int, error) {
	dlq := q.cfg.DLQ
	if dlq == "" {
		return 0, errors.New("queue: dead-letter queue is disabled")
	}

	processed := 0
	for limit <= 0 || processed < limit {
		reserved, err := q.driver.Reserve(ctx, []string{dlq})
		if err != nil {
			return processed, fmt.Errorf("queue: reserve dead letter: %w", err)
		}
		if reserved == nil {
			return processed, nil
		}
		if reserved.Queue() != dlq {
			return processed, fmt.Errorf("queue: reserved %q from dead-letter queue %q", reserved.Queue(), dlq)
		}

		var deadLetter DeadLetter
		if err := json.Unmarshal(reserved.Payload(), &deadLetter); err != nil {
			return processed, fmt.Errorf("queue: decode dead letter: %w", err)
		}
		var env Envelope
		if err := json.Unmarshal(deadLetter.Payload, &env); err != nil {
			return processed, fmt.Errorf("queue: decode dead letter envelope: %w", err)
		}

		target := deadLetter.Queue
		if target == "" {
			target = q.cfg.Queue
		}
		if target == dlq {
			return processed, fmt.Errorf("queue: dead letter targets dead-letter queue %q", target)
		}

		newID, err := newJobID()
		if err != nil {
			return processed, err
		}
		env.ID = newID
		env.DispatchedAt = time.Now().UnixMilli()
		payload, err := json.Marshal(env)
		if err != nil {
			return processed, fmt.Errorf("queue: encode replayed envelope: %w", err)
		}

		pushCtx, cancelPush := settleContext(ctx)
		pushErr := q.driver.Push(pushCtx, target, newID, payload, 0)
		cancelPush()
		if pushErr != nil {
			releaseCtx, cancelRelease := settleContext(ctx)
			_, _ = reserved.Release(releaseCtx, 0)
			cancelRelease()
			return processed, fmt.Errorf("queue: retry dead letter push: %w", pushErr)
		}

		deleteCtx, cancelDelete := settleContext(ctx)
		deleted, deleteErr := reserved.Delete(deleteCtx)
		cancelDelete()
		if deleteErr != nil {
			return processed, fmt.Errorf("queue: retry dead letter delete: %w", deleteErr)
		}
		if !deleted {
			return processed, fmt.Errorf("queue: retry dead letter delete: %w", ErrLeaseLost)
		}
		processed++
	}
	return processed, nil
}

func appendCallback[T any](existing []T, fn T) []T {
	next := make([]T, len(existing)+1)
	copy(next, existing)
	next[len(existing)] = fn
	return next
}

// OnSuccess registers a success callback on a Queue copy.
func (q *Queue) OnSuccess(fn func(ctx context.Context, e JobSucceeded)) *Queue {
	next := *q
	if fn != nil {
		next.events.success = appendCallback(q.events.success, fn)
	}
	return &next
}

// OnFailure registers a failure callback on a Queue copy.
func (q *Queue) OnFailure(fn func(ctx context.Context, e JobFailed)) *Queue {
	next := *q
	if fn != nil {
		next.events.failure = appendCallback(q.events.failure, fn)
	}
	return &next
}

// OnRetry registers a retry callback on a Queue copy.
func (q *Queue) OnRetry(fn func(ctx context.Context, e JobRetrying)) *Queue {
	next := *q
	if fn != nil {
		next.events.retry = appendCallback(q.events.retry, fn)
	}
	return &next
}

// OnDeadLetter registers a dead-letter callback on a Queue copy.
func (q *Queue) OnDeadLetter(fn func(ctx context.Context, e JobDeadLettered)) *Queue {
	next := *q
	if fn != nil {
		next.events.deadLetter = appendCallback(q.events.deadLetter, fn)
	}
	return &next
}
