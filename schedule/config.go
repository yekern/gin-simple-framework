// Package schedule defines recurring application tasks, such as daily
// cleanup routines or queue dispatches, using five-field cron expressions,
// convenience frequency methods, and task-level conditions and hooks.
package schedule

import (
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/queue"
)

const (
	defaultTimezone    = "Asia/Shanghai"
	defaultEnvironment = "production"
	defaultWorkDir     = "."
	defaultLockPrefix  = "schedule"
	defaultOverlapTTL  = 24 * time.Hour
)

// Config describes how a Schedule executes its tasks.
type Config struct {
	Timezone    string           // APP_TIMEZONE; default Asia/Shanghai ("PRC" normalized)
	Environment string           // APP_ENV; default production
	Timeout     time.Duration    // SCHEDULE_TIMEOUT; default 0 (unlimited)
	WorkDir     string           // SCHEDULE_WORK_DIR; default "."
	LockPrefix  string           // SCHEDULE_LOCK_PREFIX; default "schedule"
	Queue       *queue.Queue     // optional: required when scheduling Job tasks
	Locker      Locker           // optional: shared lock backend for multi-instance runs
	Logger      *slog.Logger     // defaults to slog.Default()
	Output      io.Writer        // Exec output stream (stdout+stderr); nil discards success output and keeps the last 4 KiB for failure errors
	Now         func() time.Time // test clock; nil uses time.Now
}

// ConfigFromEnv reads APP_TIMEZONE and APP_ENV through config.AppFromEnv and
// the SCHEDULE_* settings with their defaults. Memory-only fields are left for
// the caller to fill in.
func ConfigFromEnv(env *config.Env) Config {
	app := config.AppFromEnv(env)
	workDir := env.String("SCHEDULE_WORK_DIR", defaultWorkDir)
	if workDir == "" {
		workDir = defaultWorkDir
	}
	lockPrefix := env.String("SCHEDULE_LOCK_PREFIX", defaultLockPrefix)
	if lockPrefix == "" {
		lockPrefix = defaultLockPrefix
	}
	return Config{
		Timezone:    app.Timezone,
		Environment: app.Env,
		Timeout:     env.Duration("SCHEDULE_TIMEOUT", 0),
		WorkDir:     workDir,
		LockPrefix:  lockPrefix,
	}
}

func normalizeTimezone(name string) string {
	if name == "" {
		return defaultTimezone
	}
	if name == "PRC" {
		return defaultTimezone
	}
	return name
}

func normalizeConfig(cfg Config) (Config, error) {
	cfg.Timezone = normalizeTimezone(cfg.Timezone)
	if _, err := time.LoadLocation(cfg.Timezone); err != nil {
		return Config{}, fmt.Errorf("schedule: invalid timezone %q: %w", cfg.Timezone, err)
	}
	if cfg.Timeout < 0 {
		return Config{}, fmt.Errorf("schedule: timeout must not be negative, got %s", cfg.Timeout)
	}
	if cfg.Environment == "" {
		cfg.Environment = defaultEnvironment
	}
	if cfg.WorkDir == "" {
		cfg.WorkDir = defaultWorkDir
	}
	if cfg.LockPrefix == "" {
		cfg.LockPrefix = defaultLockPrefix
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return cfg, nil
}
