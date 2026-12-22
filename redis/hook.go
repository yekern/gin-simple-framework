package redis

import (
	"context"
	"errors"
	"log/slog"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

type loggingHook struct {
	logger        *slog.Logger
	debug         bool
	slowThreshold time.Duration
}

func newLoggingHook(logger *slog.Logger, debug bool, slowThreshold time.Duration) goredis.Hook {
	return &loggingHook{
		logger:        logger,
		debug:         debug,
		slowThreshold: slowThreshold,
	}
}

func (h *loggingHook) DialHook(next goredis.DialHook) goredis.DialHook {
	return next
}

func (h *loggingHook) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		start := time.Now()
		err := next(ctx, cmd)
		h.logCommand(ctx, cmd, time.Since(start), err)
		return err
	}
}

func (h *loggingHook) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []goredis.Cmder) error {
		start := time.Now()
		err := next(ctx, cmds)
		elapsed := time.Since(start)
		for _, cmd := range cmds {
			cmdErr := cmd.Err()
			if cmdErr == nil {
				cmdErr = err
			}
			h.logCommand(ctx, cmd, elapsed, cmdErr)
		}
		return err
	}
}

func (h *loggingHook) logCommand(ctx context.Context, cmd goredis.Cmder, elapsed time.Duration, err error) {
	if cmd.Name() == "hello" {
		return
	}
	attrs := commandAttrs(cmd, elapsed, err)
	switch {
	case err != nil && !errors.Is(err, goredis.Nil):
		h.logger.ErrorContext(ctx, "redis command error", attrs...)
	case h.slowThreshold > 0 && elapsed >= h.slowThreshold:
		h.logger.WarnContext(ctx, "redis slow command", attrs...)
	case h.debug:
		h.logger.DebugContext(ctx, "redis command", attrs...)
	}
}

func commandAttrs(cmd goredis.Cmder, elapsed time.Duration, err error) []any {
	attrs := []any{"command", cmd.Name(), "duration", elapsed}
	if key, ok := firstKey(cmd); ok {
		attrs = append(attrs, "key", key)
	}
	if err != nil {
		attrs = append(attrs, "err", err)
	}
	return attrs
}

// firstKey returns the command's first key argument when the command's second
// argument is a key. Commands whose second argument carries a script, secret,
// subcommand, or non-key value are excluded so values and credentials never
// reach logs.
func firstKey(cmd goredis.Cmder) (string, bool) {
	switch cmd.Name() {
	case "auth", "hello", "config", "acl", "client", "cluster", "command", "object",
		"script", "eval", "evalsha", "eval_ro", "evalsha_ro", "function", "fcall", "fcall_ro",
		"subscribe", "psubscribe", "unsubscribe", "punsubscribe", "ssubscribe", "sunsubscribe",
		"publish", "spublish", "ping", "echo", "info", "select", "quit", "multi", "exec",
		"discard", "scan", "sscan", "hscan", "zscan", "keys", "randomkey", "time", "dbsize",
		"flushdb", "flushall", "swapdb", "shutdown", "monitor", "slowlog", "memory", "module",
		"latency", "migrate", "wait", "waitaof", "role", "replicaof", "slaveof", "save",
		"bgsave", "bgrewriteaof", "lastsave", "debug", "reset", "sentinel", "unwatch":
		return "", false
	}
	args := cmd.Args()
	if len(args) < 2 {
		return "", false
	}
	key, ok := args[1].(string)
	return key, ok
}
