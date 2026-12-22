package database

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// newGormLogger adapts gorm's logger interface to the caller's slog logger.
// Every record carries component=gorm and connection=<name>.
func newGormLogger(logger *slog.Logger, connection string, debug bool, slowThreshold time.Duration) gormlogger.Interface {
	if logger == nil {
		logger = slog.Default()
	}
	level := gormlogger.Warn
	if debug {
		level = gormlogger.Info
	}
	return &gormLogger{
		logger:        logger.With("component", "gorm", "connection", connection),
		level:         level,
		slowThreshold: slowThreshold,
		debug:         debug,
	}
}

type gormLogger struct {
	logger        *slog.Logger
	level         gormlogger.LogLevel
	slowThreshold time.Duration
	debug         bool
}

func (l *gormLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	clone := *l
	clone.level = level
	return &clone
}

func (l *gormLogger) Info(ctx context.Context, msg string, data ...any) {
	if l.level >= gormlogger.Info {
		l.logger.InfoContext(ctx, formatMessage(msg, data...))
	}
}

func (l *gormLogger) Warn(ctx context.Context, msg string, data ...any) {
	if l.level >= gormlogger.Warn {
		l.logger.WarnContext(ctx, formatMessage(msg, data...))
	}
}

func (l *gormLogger) Error(ctx context.Context, msg string, data ...any) {
	if l.level >= gormlogger.Error {
		l.logger.ErrorContext(ctx, formatMessage(msg, data...))
	}
}

func (l *gormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if l.level <= gormlogger.Silent {
		return
	}
	elapsed := time.Since(begin)
	notFound := errors.Is(err, gormlogger.ErrRecordNotFound)

	switch {
	case err != nil && !notFound && l.level >= gormlogger.Error:
		sql, rows := fc()
		l.logger.ErrorContext(ctx, "sql error", sqlAttrs(sql, rows, elapsed, err)...)
	case l.slowThreshold > 0 && elapsed >= l.slowThreshold && l.level >= gormlogger.Warn:
		sql, rows := fc()
		l.logger.WarnContext(ctx, "slow sql", sqlAttrs(sql, rows, elapsed, nil)...)
	case l.debug || l.level >= gormlogger.Info:
		sql, rows := fc()
		l.logger.DebugContext(ctx, "sql", sqlAttrs(sql, rows, elapsed, err)...)
	}
}

// ParamsFilter keeps placeholders unexpanded unless APP_DEBUG is enabled.
func (l *gormLogger) ParamsFilter(_ context.Context, sql string, params ...any) (string, []any) {
	if l.debug {
		return sql, params
	}
	return sql, nil
}

func sqlAttrs(sql string, rows int64, duration time.Duration, err error) []any {
	attrs := []any{"sql", sql, "duration", duration, "rows", rows}
	if err != nil {
		attrs = append(attrs, "err", err)
	}
	return attrs
}

func formatMessage(msg string, data ...any) string {
	if len(data) == 0 {
		return msg
	}
	return fmt.Sprintf(msg, data...)
}

// parameterizedDialector keeps SQL placeholders unexpanded when APP_DEBUG is
// off. gorm's Scan finisher bypasses logger.ParamsFilter via logger.Recorder,
// so filtering at Explain covers both regular callbacks and Scan.
type parameterizedDialector struct {
	gorm.Dialector
	expandParams bool
}

func wrapDialector(dialector gorm.Dialector, expandParams bool) gorm.Dialector {
	return &parameterizedDialector{Dialector: dialector, expandParams: expandParams}
}

func (d *parameterizedDialector) Explain(sql string, vars ...any) string {
	if !d.expandParams {
		return sql
	}
	return d.Dialector.Explain(sql, vars...)
}

func (d *parameterizedDialector) Apply(config *gorm.Config) error {
	if applier, ok := d.Dialector.(interface{ Apply(*gorm.Config) error }); ok {
		return applier.Apply(config)
	}
	return nil
}

func (d *parameterizedDialector) SavePoint(tx *gorm.DB, name string) error {
	if sp, ok := d.Dialector.(gorm.SavePointerDialectorInterface); ok {
		return sp.SavePoint(tx, name)
	}
	return errors.New("database: dialector does not support savepoints")
}

func (d *parameterizedDialector) RollbackTo(tx *gorm.DB, name string) error {
	if sp, ok := d.Dialector.(gorm.SavePointerDialectorInterface); ok {
		return sp.RollbackTo(tx, name)
	}
	return errors.New("database: dialector does not support savepoints")
}

func (d *parameterizedDialector) Translate(err error) error {
	if translator, ok := d.Dialector.(gorm.ErrorTranslator); ok {
		return translator.Translate(err)
	}
	return err
}
