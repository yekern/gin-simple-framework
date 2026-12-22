package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Schedule holds scheduled tasks in registration order.
type Schedule struct {
	cfg      Config
	logger   *slog.Logger
	outputMu sync.Mutex
	tasks    []*Task
}

// New validates cfg, applies defaults, and returns an empty Schedule.
func New(cfg Config) (*Schedule, error) {
	normalized, err := normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Schedule{
		cfg:    normalized,
		logger: normalized.Logger.With("component", "schedule"),
	}, nil
}

// Call registers a Go function task under name.
func (s *Schedule) Call(name string, fn func(ctx context.Context) error) *Task {
	task := newTask(kindCall, name)
	task.callFn = fn
	return s.add(task)
}

// Job registers a task that dispatches job to the configured queue.
func (s *Schedule) Job(job any) *Task {
	name, _ := jobIdentity(job)
	task := newTask(kindJob, name)
	task.job = job
	return s.add(task)
}

// Exec registers an external program task that runs without a shell.
func (s *Schedule) Exec(program string, args ...string) *Task {
	task := newTask(kindExec, program)
	task.program = program
	task.args = append([]string(nil), args...)
	return s.add(task)
}

func (s *Schedule) add(task *Task) *Task {
	s.tasks = append(s.tasks, task)
	return task
}

// Tasks returns a snapshot of all tasks in registration order.
func (s *Schedule) Tasks() []TaskInfo {
	out := make([]TaskInfo, len(s.tasks))
	for i, task := range s.tasks {
		out[i] = task.info(s.cfg)
	}
	return out
}

// Check validates all registered tasks and returns every problem found.
func (s *Schedule) Check() error {
	var errs []error
	seen := make(map[string]int)
	for i, task := range s.tasks {
		name := task.taskName()
		label := name
		if label == "" {
			label = fmt.Sprintf("#%d", i+1)
		}
		for _, err := range task.validate(s.cfg) {
			errs = append(errs, fmt.Errorf("schedule: task %q: %w", label, err))
		}
		if name != "" && taskNamePattern.MatchString(name) {
			if first, exists := seen[name]; exists {
				errs = append(errs, fmt.Errorf("schedule: task %q: duplicate task name (first registered at position %d)", name, first+1))
			} else {
				seen[name] = i
			}
		}
	}
	return errors.Join(errs...)
}

func (s *Schedule) now() time.Time {
	return s.cfg.Now()
}
