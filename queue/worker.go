package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/yekern/gin-simple-framework/logging"
)

const settleTimeout = 30 * time.Second

// heartbeatInterval is a package test seam; it defaults to Heartbeat.
var heartbeatInterval = Heartbeat

// WorkerOptions overrides job options for one worker. Zero values inherit the
// next layer (job JobOptions, then Config).
type WorkerOptions struct {
	MaxAttempts  int
	Timeout      time.Duration
	Backoff      time.Duration
	PollInterval time.Duration
}

// Outcome describes how a processed job finished.
type Outcome string

const (
	OutcomeSucceeded Outcome = "succeeded"
	OutcomeRetrying  Outcome = "retrying"
	OutcomeFailed    Outcome = "failed"
	OutcomeLeaseLost Outcome = "lease_lost"
)

// Result is returned by Worker.Work for one reserve attempt.
type Result struct {
	Processed bool
	ID        string
	Job       string
	Queue     string
	Attempts  int
	Outcome   Outcome
	Err       error
}

// Worker processes jobs from one Queue. Use Queue.Worker to create one.
type Worker struct {
	q      *Queue
	queues []string
	opts   WorkerOptions
}

type jobPanicError struct {
	value any
}

func (e *jobPanicError) Error() string {
	return fmt.Sprintf("queue: job panicked: %v", e.value)
}

// Worker creates a worker that reserves from queues in order. Without queues
// it listens to the configured default queue.
func (q *Queue) Worker(queues ...string) *Worker {
	if len(queues) == 0 {
		queues = []string{q.cfg.Queue}
	}
	return &Worker{
		q:      q,
		queues: append([]string(nil), queues...),
	}
}

// WithOptions returns a Worker copy with overrides applied. Negative values
// are rejected; zero values keep inheriting.
func (w *Worker) WithOptions(opts WorkerOptions) (*Worker, error) {
	if opts.MaxAttempts < 0 {
		return nil, fmt.Errorf("queue: worker MaxAttempts must be >= 0, got %d", opts.MaxAttempts)
	}
	if opts.Timeout < 0 {
		return nil, fmt.Errorf("queue: worker Timeout must be >= 0, got %s", opts.Timeout)
	}
	if opts.Backoff < 0 {
		return nil, fmt.Errorf("queue: worker Backoff must be >= 0, got %s", opts.Backoff)
	}
	if opts.PollInterval < 0 {
		return nil, fmt.Errorf("queue: worker PollInterval must be >= 0, got %s", opts.PollInterval)
	}
	next := *w
	next.queues = append([]string(nil), w.queues...)
	next.opts = opts
	return &next, nil
}

func (w *Worker) pollInterval() time.Duration {
	if w.opts.PollInterval > 0 {
		return w.opts.PollInterval
	}
	return w.q.cfg.PollInterval
}

func effectiveAttempts(workerValue, jobValue, configValue int) int {
	if workerValue > 0 {
		return workerValue
	}
	if jobValue > 0 {
		return jobValue
	}
	return configValue
}

func effectiveDuration(workerValue, jobValue, configValue time.Duration) time.Duration {
	if workerValue > 0 {
		return workerValue
	}
	if jobValue > 0 {
		return jobValue
	}
	return configValue
}

func settleContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
}

func (w *Worker) taskLogger(jobName, id, queueName string, attempt int) *slog.Logger {
	return w.q.logger.With("job", jobName, "id", id, "queue", queueName, "attempt", attempt)
}

// Run reserves and processes jobs until ctx is canceled. Cancellation stops
// new reservations; an in-flight job is allowed to finish under its own
// timeout and settle before Run returns nil.
func (w *Worker) Run(ctx context.Context) error {
	poll := w.pollInterval()
	for {
		if ctx.Err() != nil {
			return nil
		}

		res, err := w.Work(ctx)
		if err != nil {
			if !res.Processed && ctx.Err() != nil {
				return nil
			}
			if res.Processed {
				w.q.logger.Error("queue worker settlement failed", "err", err)
			} else {
				w.q.logger.Warn("queue worker reserve failed", "err", err)
			}
			if ctx.Err() != nil {
				return nil
			}
			if !sleepContext(ctx, poll) {
				return nil
			}
			continue
		}

		if !res.Processed {
			if !sleepContext(ctx, poll) {
				return nil
			}
			continue
		}

		if ctx.Err() != nil {
			return nil
		}
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Work reserves at most one job and processes it. Business failures are
// reported in Result.Err; driver settle failures are returned as errors.
func (w *Worker) Work(ctx context.Context) (Result, error) {
	reserved, err := w.q.driver.Reserve(ctx, w.queues)
	if err != nil {
		return Result{}, fmt.Errorf("queue: reserve: %w", err)
	}
	if reserved == nil {
		return Result{Processed: false}, nil
	}

	start := time.Now()
	queueName := reserved.Queue()
	attempts := reserved.Attempts()
	payload := reserved.Payload()

	// Never parse or execute a job reserved from the dead-letter queue.
	if w.q.cfg.DLQ != "" && queueName == w.q.cfg.DLQ {
		return w.handleDLQReserved(ctx, reserved, queueName, attempts)
	}

	var env Envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		taskLog := w.taskLogger(env.Job, env.ID, queueName, attempts)
		wrapped := fmt.Errorf("queue: decode payload: %w", err)
		taskLog.Error("queue job payload invalid", "err", wrapped)
		maxAttempts := effectiveAttempts(w.opts.MaxAttempts, 0, w.q.cfg.MaxAttempts)
		info := JobInfo{
			ID:          env.ID,
			Job:         env.Job,
			Queue:       queueName,
			Attempt:     attempts,
			MaxAttempts: maxAttempts,
		}
		result := Result{
			Processed: true,
			ID:        env.ID,
			Job:       env.Job,
			Queue:     queueName,
			Attempts:  attempts,
			Outcome:   OutcomeFailed,
			Err:       wrapped,
		}
		return w.settlePermanentFailure(ctx, reserved, taskLog, result, info, wrapped, payload, start)
	}

	reg, ok := w.q.jobs[env.Job]
	if !ok {
		taskLog := w.taskLogger(env.Job, env.ID, queueName, attempts)
		wrapped := fmt.Errorf("queue: job %q is not registered", env.Job)
		taskLog.Error("queue job unknown", "err", wrapped)
		maxAttempts := effectiveAttempts(w.opts.MaxAttempts, 0, w.q.cfg.MaxAttempts)
		info := JobInfo{
			ID:          env.ID,
			Job:         env.Job,
			Queue:       queueName,
			Attempt:     attempts,
			MaxAttempts: maxAttempts,
		}
		result := Result{
			Processed: true,
			ID:        env.ID,
			Job:       env.Job,
			Queue:     queueName,
			Attempts:  attempts,
			Outcome:   OutcomeFailed,
			Err:       wrapped,
		}
		return w.settlePermanentFailure(ctx, reserved, taskLog, result, info, wrapped, payload, start)
	}

	jobPtr := reflect.New(reg.typ).Interface()
	if err := json.Unmarshal(env.Data, jobPtr); err != nil {
		taskLog := w.taskLogger(reg.name, env.ID, queueName, attempts)
		wrapped := fmt.Errorf("queue: decode job %q: %w", reg.name, err)
		taskLog.Error("queue job decode failed", "err", wrapped)
		maxAttempts := effectiveAttempts(w.opts.MaxAttempts, 0, w.q.cfg.MaxAttempts)
		info := JobInfo{
			ID:          env.ID,
			Job:         reg.name,
			Queue:       queueName,
			Attempt:     attempts,
			MaxAttempts: maxAttempts,
		}
		result := Result{
			Processed: true,
			ID:        env.ID,
			Job:       reg.name,
			Queue:     queueName,
			Attempts:  attempts,
			Outcome:   OutcomeFailed,
			Err:       wrapped,
		}
		return w.settlePermanentFailure(ctx, reserved, taskLog, result, info, wrapped, payload, start)
	}

	handler, _ := jobPtr.(Handler)
	var jobOpts Options
	if optioned, ok := jobPtr.(Optioned); ok {
		jobOpts = optioned.JobOptions()
	}
	maxAttempts := effectiveAttempts(w.opts.MaxAttempts, jobOpts.Tries, w.q.cfg.MaxAttempts)
	timeout := effectiveDuration(w.opts.Timeout, jobOpts.Timeout, w.q.cfg.Timeout)
	backoff := effectiveDuration(w.opts.Backoff, jobOpts.Backoff, w.q.cfg.Backoff)

	taskLog := w.taskLogger(reg.name, env.ID, queueName, attempts)
	info := JobInfo{
		ID:          env.ID,
		Job:         reg.name,
		Queue:       queueName,
		Attempt:     attempts,
		MaxAttempts: maxAttempts,
	}
	result := Result{
		Processed: true,
		ID:        env.ID,
		Job:       reg.name,
		Queue:     queueName,
		Attempts:  attempts,
	}

	runErr := w.runAttempt(ctx, reserved, taskLog, handler, timeout)
	if runErr != nil {
		var panicErr *jobPanicError
		if errors.As(runErr, &panicErr) {
			taskLog.Error("queue job panicked", "err", runErr)
		}
		result.Err = runErr

		if attempts < maxAttempts {
			result.Outcome = OutcomeRetrying
			released, releaseErr := w.releaseReserved(ctx, reserved, backoff)
			duration := time.Since(start)
			if releaseErr != nil {
				taskLog.Error("queue job settle failed", "phase", "settle", "err", releaseErr)
				w.emitFailure(ctx, taskLog, info, runErr, duration)
				return result, releaseErr
			}
			if !released {
				taskLog.Warn("queue job lease lost", "phase", "settle", "reason", "lease_lost", "err", runErr)
				result.Outcome = OutcomeLeaseLost
				result.Err = ErrLeaseLost
				w.emitFailure(ctx, taskLog, info, runErr, duration)
				return result, nil
			}
			taskLog.Warn("queue job failed, retrying",
				"max_attempts", maxAttempts,
				"retry_in", backoff,
				"err", runErr,
			)
			w.emitFailure(ctx, taskLog, info, runErr, duration)
			w.emitRetry(ctx, taskLog, info, runErr, backoff)
			return result, nil
		}

		result.Outcome = OutcomeFailed
		return w.settlePermanentFailure(ctx, reserved, taskLog, result, info, runErr, payload, start)
	}

	result.Outcome = OutcomeSucceeded
	deleted, deleteErr := w.deleteReserved(ctx, reserved)
	duration := time.Since(start)
	if deleteErr != nil {
		taskLog.Error("queue job settle failed", "phase", "settle", "err", deleteErr)
		return result, deleteErr
	}
	if !deleted {
		taskLog.Warn("queue job lease lost", "phase", "settle", "reason", "lease_lost")
		result.Outcome = OutcomeLeaseLost
		result.Err = ErrLeaseLost
		return result, nil
	}
	taskLog.Debug("queue job succeeded",
		"attempts", attempts,
		"duration", duration,
	)
	w.emitSuccess(ctx, taskLog, info, duration)
	return result, nil
}

func (w *Worker) handleDLQReserved(ctx context.Context, reserved Reserved, queueName string, attempts int) (Result, error) {
	taskLog := w.taskLogger("", "", queueName, attempts)
	taskLog.Error("queue worker reserved from dead-letter queue", "reason", "dlq_in_worker", "err", ErrDeadLetterQueue)
	result := Result{
		Processed: true,
		Queue:     queueName,
		Attempts:  attempts,
		Outcome:   OutcomeFailed,
		Err:       ErrDeadLetterQueue,
	}

	settleCtx, cancel := settleContext(ctx)
	defer cancel()

	if failer, ok := reserved.(Failer); ok {
		if _, failErr := failer.Fail(settleCtx, ErrDeadLetterQueue); failErr != nil {
			taskLog.Error("queue job settle failed", "phase", "settle", "err", failErr)
			return result, failErr
		}
	}
	deleted, deleteErr := reserved.Delete(settleCtx)
	if deleteErr != nil {
		taskLog.Error("queue job settle failed", "phase", "settle", "err", deleteErr)
		return result, deleteErr
	}
	if !deleted {
		taskLog.Warn("queue job lease lost", "phase", "settle", "reason", "lease_lost")
	}
	return result, nil
}

func (w *Worker) settlePermanentFailure(
	ctx context.Context,
	reserved Reserved,
	taskLog *slog.Logger,
	result Result,
	info JobInfo,
	cause error,
	payload []byte,
	start time.Time,
) (Result, error) {
	dlq := w.q.cfg.DLQ
	var settleErr error
	deadLetterPushed := false

	if dlq != "" {
		deadLetter := DeadLetter{
			ID:       info.ID,
			Job:      info.Job,
			Queue:    info.Queue,
			Payload:  deadLetterPayload(payload),
			Attempts: info.Attempt,
			Error:    cause.Error(),
			FailedAt: time.Now().UnixMilli(),
		}
		encoded, err := json.Marshal(deadLetter)
		if err != nil {
			settleErr = fmt.Errorf("queue: encode dead letter: %w", err)
			taskLog.Error("queue job settle failed", "phase", "settle", "err", settleErr)
		} else {
			dlqID, idErr := newJobID()
			if idErr != nil {
				settleErr = idErr
				taskLog.Error("queue job settle failed", "phase", "settle", "err", settleErr)
			} else {
				settleCtx, cancel := settleContext(ctx)
				pushErr := w.q.driver.Push(settleCtx, dlq, dlqID, encoded, 0)
				cancel()
				if pushErr != nil {
					settleErr = pushErr
					taskLog.Error("queue job settle failed", "phase", "settle", "err", pushErr)
				} else {
					deadLetterPushed = true
					deleted, deleteErr := w.deleteReserved(ctx, reserved)
					if deleteErr != nil {
						settleErr = deleteErr
						taskLog.Error("queue job settle failed", "phase", "settle", "err", deleteErr)
					} else if !deleted {
						taskLog.Warn("queue job lease lost", "phase", "settle", "reason", "lease_lost_after_dlq")
					}
				}
			}
		}
	} else {
		if failer, ok := reserved.(Failer); ok {
			settleCtx, cancel := settleContext(ctx)
			failed, failErr := failer.Fail(settleCtx, cause)
			cancel()
			if failErr != nil {
				settleErr = failErr
				taskLog.Error("queue job settle failed", "phase", "settle", "err", failErr)
			} else if !failed {
				taskLog.Warn("queue job lease lost", "phase", "settle", "reason", "lease_lost")
			}
		} else {
			deleted, deleteErr := w.deleteReserved(ctx, reserved)
			if deleteErr != nil {
				settleErr = deleteErr
				taskLog.Error("queue job settle failed", "phase", "settle", "err", deleteErr)
			} else if !deleted {
				taskLog.Warn("queue job lease lost", "phase", "settle", "reason", "lease_lost")
			}
		}
	}

	duration := time.Since(start)
	taskLog.Error("queue job failed",
		"attempts", info.Attempt,
		"max_attempts", info.MaxAttempts,
		"dlq", dlq,
		"err", cause,
	)
	w.emitFailure(ctx, taskLog, info, cause, duration)
	if deadLetterPushed {
		w.emitDeadLetter(ctx, taskLog, info, cause, dlq, duration)
	}
	return result, settleErr
}

func deadLetterPayload(payload []byte) json.RawMessage {
	if json.Valid(payload) {
		return append(json.RawMessage(nil), payload...)
	}
	encoded, err := json.Marshal(string(payload))
	if err != nil {
		return json.RawMessage(`null`)
	}
	return json.RawMessage(encoded)
}

func (w *Worker) runAttempt(ctx context.Context, reserved Reserved, taskLog *slog.Logger, handler Handler, timeout time.Duration) error {
	// Detach from worker shutdown so cancellation stops new reservations and
	// lets the in-flight job finish; the job timeout still bounds the attempt.
	runCtx, cancel := context.WithTimeout(logging.Into(context.WithoutCancel(ctx), taskLog), timeout)
	defer cancel()

	hbDone := make(chan struct{})
	hbStop := make(chan struct{})
	go w.heartbeat(runCtx, hbStop, reserved, taskLog, hbDone)

	err := executeHandler(runCtx, handler)
	close(hbStop)
	<-hbDone

	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("queue: job timed out: %w", err)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("queue: job canceled: %w", err)
	}
	return err
}

func (w *Worker) heartbeat(ctx context.Context, stop <-chan struct{}, reserved Reserved, taskLog *slog.Logger, done chan<- struct{}) {
	defer close(done)
	interval := heartbeatInterval
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stop:
			return
		case <-ticker.C:
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			default:
			}
			renewed, err := reserved.Renew(ctx)
			if err != nil {
				taskLog.Error("queue job heartbeat failed", "phase", "heartbeat", "err", err)
				continue
			}
			if !renewed {
				taskLog.Warn("queue job lease lost", "phase", "heartbeat", "reason", "lease_lost")
				return
			}
		}
	}
}

func executeHandler(runCtx context.Context, handler Handler) error {
	done := make(chan error, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				done <- &jobPanicError{value: recovered}
			}
		}()
		done <- handler.Handle(runCtx)
	}()

	var err error
	select {
	case err = <-done:
	case <-runCtx.Done():
		select {
		case err = <-done:
		default:
			err = runCtx.Err()
		}
	}

	if err == nil {
		if ctxErr := runCtx.Err(); ctxErr != nil {
			err = ctxErr
		}
	}
	return err
}

func invokeCallbacks[T any](ctx context.Context, taskLog *slog.Logger, event string, callbacks []func(context.Context, T), payload T) {
	if len(callbacks) == 0 {
		return
	}
	cbCtx := logging.Into(context.WithoutCancel(ctx), taskLog)
	for _, callback := range callbacks {
		if callback == nil {
			continue
		}
		func(cb func(context.Context, T)) {
			defer func() {
				if recovered := recover(); recovered != nil {
					taskLog.Error("queue callback panicked",
						"phase", "callback",
						"event", event,
						"err", fmt.Errorf("panic: %v", recovered),
					)
				}
			}()
			cb(cbCtx, payload)
		}(callback)
	}
}

func (w *Worker) emitSuccess(ctx context.Context, taskLog *slog.Logger, info JobInfo, duration time.Duration) {
	invokeCallbacks(ctx, taskLog, "success", w.q.events.success, JobSucceeded{
		JobInfo:  info,
		Duration: duration,
	})
}

func (w *Worker) emitFailure(ctx context.Context, taskLog *slog.Logger, info JobInfo, err error, duration time.Duration) {
	invokeCallbacks(ctx, taskLog, "failure", w.q.events.failure, JobFailed{
		JobInfo:  info,
		Err:      err,
		Duration: duration,
	})
}

func (w *Worker) emitRetry(ctx context.Context, taskLog *slog.Logger, info JobInfo, err error, delay time.Duration) {
	invokeCallbacks(ctx, taskLog, "retry", w.q.events.retry, JobRetrying{
		JobInfo: info,
		Err:     err,
		Delay:   delay,
	})
}

func (w *Worker) emitDeadLetter(ctx context.Context, taskLog *slog.Logger, info JobInfo, err error, dlq string, duration time.Duration) {
	invokeCallbacks(ctx, taskLog, "dead_letter", w.q.events.deadLetter, JobDeadLettered{
		JobInfo:  info,
		Err:      err,
		DLQ:      dlq,
		Duration: duration,
	})
}

func (w *Worker) deleteReserved(ctx context.Context, reserved Reserved) (bool, error) {
	settleCtx, cancel := settleContext(ctx)
	defer cancel()
	return reserved.Delete(settleCtx)
}

func (w *Worker) releaseReserved(ctx context.Context, reserved Reserved, delay time.Duration) (bool, error) {
	settleCtx, cancel := settleContext(ctx)
	defer cancel()
	return reserved.Release(settleCtx, delay)
}
