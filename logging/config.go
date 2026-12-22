// Package logging builds *slog.Logger from configuration and supports
// console and file outputs.
package logging

import "github.com/yekern/gin-simple-framework/config"

const (
	defaultLevel         = "info"
	defaultFormat        = "text"
	defaultMode          = "daily"
	defaultFile          = "storage/logs/app.log"
	defaultRetentionDays = 14
	defaultTimezone      = "Asia/Shanghai"
)

// Config controls how logging.New builds a logger.
type Config struct {
	Level         string // LOG_LEVEL, default "info"
	Format        string // LOG_FORMAT, default "text"
	Console       bool   // LOG_CONSOLE, default true
	Mode          string // LOG_MODE, default "daily"
	File          string // LOG_FILE, default "storage/logs/app.log"; empty disables file output
	RetentionDays int    // LOG_RETENTION_DAYS, default 14
	Timezone      string // APP_TIMEZONE via config.AppFromEnv, default "Asia/Shanghai"
}

// ConfigFromEnv reads LOG_* from env and the global timezone from APP_TIMEZONE.
func ConfigFromEnv(env *config.Env) Config {
	e := env.Group("LOG_")
	app := config.AppFromEnv(env)
	return Config{
		Level:         e.String("LEVEL", defaultLevel),
		Format:        e.String("FORMAT", defaultFormat),
		Console:       e.Bool("CONSOLE", true),
		Mode:          e.String("MODE", defaultMode),
		File:          e.String("FILE", defaultFile),
		RetentionDays: e.Int("RETENTION_DAYS", defaultRetentionDays),
		Timezone:      app.Timezone,
	}
}
