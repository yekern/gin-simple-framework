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

// Run reserves and processes jobs until ctx is canceled. It returns nil after
// the current job settles.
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

	queueName := reserved.Queue()
	attempts := reserved.Attempts()
	payload := reserved.Payload()

	var env Envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		taskLog := w.taskLogger(env.Job, env.ID, queueName, attempts)
		wrapped := fmt.Errorf("queue: decode payload: %w", err)
		taskLog.Error("queue job payload invalid", "err", wrapped)
		result := Result{
			Processed: true,
			ID:        env.ID,
			Job:       env.Job,
			Queue:     queueName,
			Attempts:  attempts,
			Outcome:   OutcomeFailed,
			Err:       wrapped,
		}
		return w.settlePermanentDelete(ctx, taskLog, reserved, result)
	}

	reg, ok := w.q.jobs[env.Job]
	if !ok {
		taskLog := w.taskLogger(env.Job, env.ID, queueName, attempts)
		wrapped := fmt.Errorf("queue: job %q is not registered", env.Job)
		taskLog.Error("queue job unknown", "err", wrapped)
		result := Result{
			Processed: true,
			ID:        env.ID,
			Job:       env.Job,
			Queue:     queueName,
			Attempts:  attempts,
			Outcome:   OutcomeFailed,
			Err:       wrapped,
		}
		return w.settlePermanentDelete(ctx, taskLog, reserved, result)
	}

	jobPtr := reflect.New(reg.typ).Interface()
	if err := json.Unmarshal(env.Data, jobPtr); err != nil {
		taskLog := w.taskLogger(reg.name, env.ID, queueName, attempts)
		wrapped := fmt.Errorf("queue: decode job %q: %w", reg.name, err)
		taskLog.Error("queue job decode failed", "err", wrapped)
		result := Result{
			Processed: true,
			ID:        env.ID,
			Job:       reg.name,
			Queue:     queueName,
			Attempts:  attempts,
			Outcome:   OutcomeFailed,
			Err:       wrapped,
		}
		return w.settlePermanentDelete(ctx, taskLog, reserved, result)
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
	result := Result{
		Processed: true,
		ID:        env.ID,
		Job:       reg.name,
		Queue:     queueName,
		Attempts:  attempts,
	}

	start := time.Now()
	runErr := runJob(ctx, taskLog, handler, timeout)
	if runErr != nil {
		var panicErr *jobPanicError
		if errors.As(runErr, &panicErr) {
			taskLog.Error("queue job panicked", "err", runErr)
		}
		result.Err = runErr

		if attempts < maxAttempts {
			result.Outcome = OutcomeRetrying
			released, releaseErr := w.releaseReserved(ctx, reserved, backoff)
			if releaseErr != nil {
				taskLog.Error("queue job settle failed", "phase", "settle", "err", releaseErr)
				return result, releaseErr
			}
			if !released {
				taskLog.Warn("queue job lease lost", "phase", "settle", "reason", "lease_lost", "err", runErr)
				result.Outcome = OutcomeLeaseLost
				result.Err = ErrLeaseLost
				return result, nil
			}
			taskLog.Warn("queue job failed, retrying",
				"max_attempts", maxAttempts,
				"retry_in", backoff,
				"err", runErr,
			)
			return result, nil
		}

		result.Outcome = OutcomeFailed
		taskLog.Error("queue job failed",
			"attempts", attempts,
			"max_attempts", maxAttempts,
			"err", runErr,
		)
		deleted, deleteErr := w.deleteReserved(ctx, reserved)
		if deleteErr != nil {
			taskLog.Error("queue job settle failed", "phase", "settle", "err", deleteErr)
			return result, deleteErr
		}
		if !deleted {
			taskLog.Warn("queue job lease lost", "phase", "settle", "reason", "lease_lost_after_dlq")
		}
		return result, nil
	}

	result.Outcome = OutcomeSucceeded
	deleted, deleteErr := w.deleteReserved(ctx, reserved)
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
		"duration", time.Since(start),
	)
	return result, nil
}

func (w *Worker) settlePermanentDelete(ctx context.Context, taskLog *slog.Logger, reserved Reserved, result Result) (Result, error) {
	deleted, deleteErr := w.deleteReserved(ctx, reserved)
	if deleteErr != nil {
		taskLog.Error("queue job settle failed", "phase", "settle", "err", deleteErr)
		return result, deleteErr
	}
	if !deleted {
		taskLog.Warn("queue job lease lost", "phase", "settle", "reason", "lease_lost")
	}
	return result, nil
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

func runJob(ctx context.Context, logger *slog.Logger, handler Handler, timeout time.Duration) error {
	runCtx, cancel := context.WithTimeout(logging.Into(ctx, logger), timeout)
	defer cancel()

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
