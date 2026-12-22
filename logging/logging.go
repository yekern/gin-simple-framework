package logging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"
)

const timeLayout = "2006-01-02T15:04:05.000Z07:00"

// New builds a logger and a close function for the configured outputs.
func New(cfg Config) (*slog.Logger, func() error, error) {
	return newLogger(cfg, os.Stdout, os.Stderr, time.Now)
}

type loggerKey struct{}

// Into returns a context carrying logger. A nil logger stores slog.Default().
// It never changes the global default logger.
func Into(ctx context.Context, logger *slog.Logger) context.Context {
	if logger == nil {
		logger = slog.Default()
	}
	return context.WithValue(ctx, loggerKey{}, logger)
}

// From returns the logger stored in ctx, falling back to slog.Default().
func From(ctx context.Context) *slog.Logger {
	if logger, ok := ctx.Value(loggerKey{}).(*slog.Logger); ok && logger != nil {
		return logger
	}
	return slog.Default()
}

func newLogger(cfg Config, stdout, stderr io.Writer, now func() time.Time) (*slog.Logger, func() error, error) {
	level, err := parseLevel(cfg.Level)
	if err != nil {
		return nil, nil, err
	}
	format, err := parseFormat(cfg.Format)
	if err != nil {
		return nil, nil, err
	}
	mode, err := parseMode(cfg.Mode)
	if err != nil {
		return nil, nil, err
	}
	if cfg.RetentionDays < 0 {
		return nil, nil, errors.New("logging: retention days must not be negative")
	}
	loc, err := parseTimezone(cfg.Timezone)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Console && cfg.File == "" {
		return nil, nil, errors.New("logging: at least one output must be enabled")
	}

	writers := make([]io.Writer, 0, 2)
	if cfg.Console {
		writers = append(writers, stdout)
	}
	var sink *fileSink
	if cfg.File != "" {
		sink = newFileSink(cfg.File, mode, cfg.RetentionDays, loc, stderr, now)
		writers = append(writers, sink)
	}

	out := &fanoutWriter{writers: writers}
	opts := &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.String(slog.TimeKey, a.Value.Time().Format(timeLayout))
			}
			return a
		},
	}

	var inner slog.Handler
	switch format {
	case "json":
		inner = slog.NewJSONHandler(out, opts)
	default:
		inner = slog.NewTextHandler(out, opts)
	}

	logger := slog.New(&locationHandler{inner: inner, loc: loc, now: now})
	closeLog := func() error {
		if sink != nil {
			return sink.Close()
		}
		return nil
	}
	return logger, closeLog, nil
}

func parseLevel(value string) (slog.Level, error) {
	switch strings.ToLower(value) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("logging: invalid level")
	}
}

func parseFormat(value string) (string, error) {
	switch value {
	case "text", "json":
		return value, nil
	default:
		return "", fmt.Errorf("logging: invalid format")
	}
}

func parseMode(value string) (string, error) {
	if value == "" {
		return defaultMode, nil
	}
	switch strings.ToLower(value) {
	case "daily", "single":
		return strings.ToLower(value), nil
	default:
		return "", fmt.Errorf("logging: invalid mode")
	}
}

func parseTimezone(value string) (*time.Location, error) {
	if value == "" {
		value = defaultTimezone
	}
	if value == "PRC" {
		value = defaultTimezone
	}
	loc, err := time.LoadLocation(value)
	if err != nil {
		return nil, fmt.Errorf("logging: invalid timezone: %w", err)
	}
	return loc, nil
}

type fanoutWriter struct {
	writers []io.Writer
}

func (w *fanoutWriter) Write(p []byte) (int, error) {
	for _, out := range w.writers {
		_, _ = out.Write(p)
	}
	return len(p), nil
}

// locationHandler stamps each record in the configured timezone and injected
// clock before delegating to the text or JSON handler.
type locationHandler struct {
	inner slog.Handler
	loc   *time.Location
	now   func() time.Time
}

func (h *locationHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *locationHandler) Handle(ctx context.Context, r slog.Record) error {
	r.Time = h.now().In(h.loc)
	return h.inner.Handle(ctx, r)
}

func (h *locationHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &locationHandler{inner: h.inner.WithAttrs(attrs), loc: h.loc, now: h.now}
}

func (h *locationHandler) WithGroup(name string) slog.Handler {
	return &locationHandler{inner: h.inner.WithGroup(name), loc: h.loc, now: h.now}
}
