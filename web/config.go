package web

import (
	"log/slog"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/validation"
)

// Config groups the settings shared by the web protocol stack.
type Config struct {
	Debug          bool
	Logger         *slog.Logger
	Server         ServerConfig
	TrustedProxies []string
	Validator      *validation.Validator
}

// ConfigFromEnv reads APP_DEBUG, HTTP_TRUSTED_PROXIES, and the HTTP server
// settings. Logger and Validator are non-env fields and stay nil.
func ConfigFromEnv(env *config.Env) Config {
	app := config.AppFromEnv(env)
	return Config{
		Debug:          app.Debug,
		TrustedProxies: env.List("HTTP_TRUSTED_PROXIES"),
		Server:         ServerConfigFromEnv(env),
	}
}
