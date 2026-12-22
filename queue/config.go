// Package queue provides a driver-based job queue with a driver registry,
// envelope serialization, dispatch helpers, and a worker loop.
package queue

import (
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

const (
	defaultDriver       = "redis"
	defaultQueueName    = "default"
	defaultConnection   = "default"
	defaultTable        = "queue_jobs"
	defaultMaxAttempts  = 3
	defaultTimeout      = 60 * time.Second
	defaultBackoff      = 10 * time.Second
	defaultDLQ          = "failed"
	defaultPollInterval = time.Second
)

// Config describes queue driver selection, defaults, and worker settings.
type Config struct {
	Driver          string        // QUEUE_DRIVER: redis | database | registered driver name; default redis
	Queue           string        // QUEUE_NAME: default queue; default default
	RedisConnection string        // QUEUE_REDIS_CONNECTION: redis connection name; default default
	DBConnection    string        // QUEUE_DB_CONNECTION: database connection name; default default
	DBTable         string        // QUEUE_DB_TABLE: database queue table; default queue_jobs
	MaxAttempts     int           // QUEUE_MAX_ATTEMPTS: default max attempts; default 3
	Timeout         time.Duration // QUEUE_TIMEOUT: default job timeout; default 60s
	Backoff         time.Duration // QUEUE_BACKOFF: retry delay; default 10s
	DLQ             string        // QUEUE_DLQ: dead-letter queue name; default failed, empty disables
	PollInterval    time.Duration // QUEUE_POLL_INTERVAL: worker poll sleep; default 1s
}

// ConfigFromEnv reads QUEUE_* settings with their defaults.
func ConfigFromEnv(env *config.Env) Config {
	return Config{
		Driver:          strings.ToLower(strings.TrimSpace(env.String("QUEUE_DRIVER", defaultDriver))),
		Queue:           env.String("QUEUE_NAME", defaultQueueName),
		RedisConnection: env.String("QUEUE_REDIS_CONNECTION", defaultConnection),
		DBConnection:    env.String("QUEUE_DB_CONNECTION", defaultConnection),
		DBTable:         env.String("QUEUE_DB_TABLE", defaultTable),
		MaxAttempts:     env.Int("QUEUE_MAX_ATTEMPTS", defaultMaxAttempts),
		Timeout:         env.Duration("QUEUE_TIMEOUT", defaultTimeout),
		Backoff:         env.Duration("QUEUE_BACKOFF", defaultBackoff),
		DLQ:             env.String("QUEUE_DLQ", defaultDLQ),
		PollInterval:    env.Duration("QUEUE_POLL_INTERVAL", defaultPollInterval),
	}
}
