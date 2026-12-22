package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"sync"
	"time"

	"github.com/yekern/gin-simple-framework/logging"
)

const (
	maxExecOutput = 4 * 1024

	logTaskStarted   = "schedule task started"
	logTaskSucceeded = "schedule task succeeded"
	logTaskFailed    = "schedule task failed"
	logTaskSkipped   = "schedule task skipped"
	logHookFailed    = "schedule task hook failed"
)

type panicError struct {
	value any
}

func (e *panicError) Error() string {
	return fmt.Sprintf("schedule: panic: %v", e.value)
}

func safely(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &panicError{value: r}
		}
	}()
	return fn()
}

// Run executes tasks due in the current minute using Config.Now.
func (s *Schedule) Run(ctx context.Context) error {
	return s.RunAt(ctx, s.now())
}

// RunAt executes tasks due at now, waits for all started tasks and their hooks
// to finish, and returns every failure joined together.
func (s *Schedule) RunAt(ctx context.Context, now time.Time) error {
	if err := s.Check(); err != nil {
		return err
	}

	taskErrs := make([]error, len(s.tasks))
	var wg sync.WaitGroup
	for i, task := range s.tasks {
		if task.syncMode {
			taskErrs[i] = s.executeTask(ctx, task, now)
			continue
		}
		wg.Add(1)
		go func(index int, t *Task) {
			defer wg.Done()
			taskErrs[index] = s.executeTask(ctx, t, now)
		}(i, task)
	}
	wg.Wait()

	errs := make([]error, 0, len(s.tasks))
	for _, err := range taskErrs {
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Schedule) executeTask(ctx context.Context, task *Task, now time.Time) error {
	info := task.info(s.cfg)
	taskLogger := s.logger.With("task", info.Name)

	taskCtx := ctx
	if timeout := task.effectiveTimeout(s.cfg.Timeout); timeout > 0 {
		var cancel context.CancelFunc
		taskCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	taskCtx = logging.Into(taskCtx, taskLogger)
	hookCtx := logging.Into(context.WithoutCancel(taskCtx), taskLogger)

	var reason string
	evalErr := safely(func() error {
		var err error
		reason, err = task.evaluate(taskCtx, now, s.cfg)
		return err
	})
	if evalErr != nil {
		return s.finishTask(task, taskLogger, hookCtx, Result{
			Task:      info,
			StartedAt: time.Now(),
			Err:       evalErr,
		})
	}
	if reason != "" {
		taskLogger.Debug(logTaskSkipped, "reason", reason)
		return nil
	}

	if s.cfg.Locker != nil {
		if _, ok, err := s.cfg.Locker.Acquire(taskCtx, s.minuteClaimKey(info.Name, now), minuteClaimTTL); err != nil {
			return s.finishTask(task, taskLogger, hookCtx, Result{
				Task:      info,
				StartedAt: time.Now(),
				Err:       err,
			})
		} else if !ok {
			taskLogger.Debug(logTaskSkipped, "reason", skipReasonClaimed)
			return nil
		}

		if task.overlapSet {
			overlapLock, ok, err := s.cfg.Locker.Acquire(taskCtx, s.overlapLockKey(info.Name), task.overlapTTL)
			if err != nil {
				return s.finishTask(task, taskLogger, hookCtx, Result{
					Task:      info,
					StartedAt: time.Now(),
					Err:       err,
				})
			}
			if !ok {
				taskLogger.Debug(logTaskSkipped, "reason", skipReasonOverlapping)
				return nil
			}
			stopRenewal := startOverlapRenewal(hookCtx, overlapLock, task.overlapTTL, taskLogger)
			defer func() {
				stopRenewal()
				releaseOverlapLock(hookCtx, overlapLock, taskLogger)
			}()
		}
	}

	taskLogger.Info(logTaskStarted)
	startedAt := time.Now()
	var beforeErrs []error
	for _, before := range task.before {
		if err := safely(func() error { return before(hookCtx) }); err != nil {
			taskLogger.Error(logHookFailed, "phase", "hook", "err", err)
			beforeErrs = append(beforeErrs, err)
		}
	}

	var taskErr error
	if len(beforeErrs) > 0 {
		taskErr = errors.Join(beforeErrs...)
	} else {
		taskErr = safely(func() error {
			return s.runTaskBody(taskCtx, task)
		})
		if taskErr == nil && taskCtx.Err() != nil {
			taskErr = fmt.Errorf("schedule: task %q: %w", info.Name, taskCtx.Err())
		}
	}

	result := Result{
		Task:      info,
		StartedAt: startedAt,
		Duration:  time.Since(startedAt),
		Err:       taskErr,
	}
	return s.finishTask(task, taskLogger, hookCtx, result)
}

func (s *Schedule) finishTask(task *Task, logger *slog.Logger, hookCtx context.Context, result Result) error {
	if result.Err != nil {
		logger.Error(logTaskFailed, "err", result.Err)
	} else {
		logger.Info(logTaskSucceeded, "duration", result.Duration)
	}

	var hookErrs []error
	for _, h := range task.after {
		if h.when != nil && !h.when(result.Succeeded()) {
			continue
		}
		if err := safely(func() error { return h.run(hookCtx, result) }); err != nil {
			logger.Error(logHookFailed, "phase", "hook", "err", err)
			hookErrs = append(hookErrs, err)
		}
	}

	errs := make([]error, 0, 1+len(hookErrs))
	if result.Err != nil {
		errs = append(errs, result.Err)
	}
	errs = append(errs, hookErrs...)
	return errors.Join(errs...)
}

func (s *Schedule) runTaskBody(ctx context.Context, task *Task) error {
	switch task.kind {
	case kindCall:
		return task.callFn(ctx)
	case kindJob:
		q := s.cfg.Queue
		if task.queue != "" {
			q = q.OnQueue(task.queue)
		}
		if _, err := q.Dispatch(ctx, task.job); err != nil {
			return fmt.Errorf("schedule: dispatch job %q: %w", task.taskName(), err)
		}
		return nil
	case kindExec:
		return s.runExec(ctx, task)
	default:
		return fmt.Errorf("schedule: unknown task kind %d", task.kind)
	}
}

func (s *Schedule) runExec(ctx context.Context, task *Task) error {
	cmd := exec.CommandContext(ctx, task.program, task.args...)
	cmd.Dir = s.cfg.WorkDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		cause := err
		if ctxErr := ctx.Err(); ctxErr != nil {
			cause = errors.Join(ctxErr, err)
		}
		return execFailure(task.program, cause, output)
	}

	if s.cfg.Output != nil {
		s.outputMu.Lock()
		_, writeErr := s.cfg.Output.Write(output)
		s.outputMu.Unlock()
		if writeErr != nil {
			return fmt.Errorf("schedule: exec %q write output: %w", task.program, writeErr)
		}
	}
	return nil
}

func execFailure(program string, cause error, output []byte) error {
	if len(output) == 0 {
		return fmt.Errorf("schedule: exec %q failed: %w", program, cause)
	}
	prefix := ""
	if len(output) > maxExecOutput {
		output = output[len(output)-maxExecOutput:]
		prefix = "...[truncated]\n"
	}
	return fmt.Errorf("schedule: exec %q failed: %w\n%s%s", program, cause, prefix, output)
}
