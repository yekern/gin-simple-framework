package commands

import (
	"context"
	"errors"
	"time"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/logging"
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

func (c *scheduleRunCommand) Description() string { return "执行当前秒到期的定时任务" }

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
// whole second until ctx is canceled.
func ScheduleWork(s *schedule.Schedule) console.Command {
	return &scheduleWorkCommand{s: s}
}

func (c *scheduleWorkCommand) Name() string { return "schedule:work" }

func (c *scheduleWorkCommand) Description() string {
	return "按整秒循环执行到期定时任务（长驻运行器）"
}

// Test seams for deterministic second alignment.
var (
	scheduleWorkNow  = time.Now
	scheduleWorkWait = waitUntilNextSecond
)

func waitUntilNextSecond(ctx context.Context, target time.Time) bool {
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
		next := now.Truncate(time.Second).Add(time.Second)
		if !scheduleWorkWait(ctx, next) {
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
		if err := c.s.Run(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			// Task errors are already logged per task by the schedule package;
			// log the tick summary and keep the long-running loop alive.
			logging.From(ctx).Error("schedule:work tick failed", "err", err)
		}
	}
}
