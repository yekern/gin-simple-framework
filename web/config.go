package web

import (
	"log/slog"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/validation"
)

const defaultBodyLimit int64 = 1048576

// Config groups the settings shared by the web protocol stack.
type Config struct {
	Debug          bool
	Logger         *slog.Logger
	Server         ServerConfig
	TrustedProxies []string
	BodyLimit      int64
	Validator      *validation.Validator
}

// ConfigFromEnv reads APP_DEBUG, HTTP_TRUSTED_PROXIES, HTTP_BODY_LIMIT, and the
// HTTP server settings. HTTP_BODY_LIMIT defaults to 1 MiB; 0 disables the
// limit and negative values are recorded in env.Err() and fall back to the
// default. Logger and Validator are non-env fields and stay nil.
func ConfigFromEnv(env *config.Env) Config {
	app := config.AppFromEnv(env)
	return Config{
		Debug:          app.Debug,
		TrustedProxies: env.List("HTTP_TRUSTED_PROXIES"),
		BodyLimit:      bodyLimitFromEnv(env),
		Server:         ServerConfigFromEnv(env),
	}
}

func bodyLimitFromEnv(env *config.Env) int64 {
	value := env.Int64("HTTP_BODY_LIMIT", defaultBodyLimit)
	if value < 0 {
		env.AddError("HTTP_BODY_LIMIT", "must be non-negative")
		return defaultBodyLimit
	}
	return value
}
