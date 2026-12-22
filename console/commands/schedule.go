package commands

import (
	"context"
	"errors"
	"time"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/schedule"
)

type scheduleRunCommand struct {
	s *schedule.Schedule
}

// ScheduleRun returns the schedule:run command that executes due tasks once.
func ScheduleRun(s *schedule.Schedule) console.Command {
	return &scheduleRunCommand{s: s}
}

func (c *scheduleRunCommand) Name() string { return "schedule:run" }

func (c *scheduleRunCommand) Description() string { return "执行当前分钟到期的定时任务" }

func (c *scheduleRunCommand) Run(ctx context.Context, _ *console.Context) error {
	if c.s == nil {
		return errors.New("schedule:run: nil schedule")
	}
	if err := c.s.Check(); err != nil {
		return err
	}
	return c.s.Run(ctx)
}

type scheduleWorkCommand struct {
	s *schedule.Schedule
}

// ScheduleWork returns the schedule:work command that runs due tasks at each
// whole minute until ctx is canceled.
func ScheduleWork(s *schedule.Schedule) console.Command {
	return &scheduleWorkCommand{s: s}
}

func (c *scheduleWorkCommand) Name() string { return "schedule:work" }

func (c *scheduleWorkCommand) Description() string {
	return "每分钟循环执行定时任务（仅本地开发）"
}

// Test seams for deterministic minute alignment.
var (
	scheduleWorkNow  = time.Now
	scheduleWorkWait = waitUntilNextMinute
)

func waitUntilNextMinute(ctx context.Context, target time.Time) bool {
	timer := time.NewTimer(time.Until(target))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *scheduleWorkCommand) Run(ctx context.Context, _ *console.Context) error {
	if c.s == nil {
		return errors.New("schedule:work: nil schedule")
	}
	if err := c.s.Check(); err != nil {
		return err
	}
	for {
		now := scheduleWorkNow()
		next := now.Truncate(time.Minute).Add(time.Minute)
		if !scheduleWorkWait(ctx, next) {
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
		if err := c.s.Run(ctx); err != nil {
			return err
		}
	}
}
