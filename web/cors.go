package web

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/config"
)

var (
	defaultCORSMethods = []string{
		http.MethodGet,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodOptions,
		http.MethodHead,
	}
	defaultCORSHeaders = []string{
		"Origin",
		"Content-Type",
		"Accept",
		"Authorization",
		"X-Request-ID",
	}
)

// CORSConfig configures cross-origin resource sharing.
type CORSConfig struct {
	AllowedOrigins   []string
	AllowedMethods   []string
	AllowedHeaders   []string
	ExposedHeaders   []string
	AllowCredentials bool
	MaxAge           time.Duration
	AllowWildcard    bool
	AllowOriginFunc  func(origin string) bool
}

// CORSConfigFromEnv reads the CORS_* variables and fills documented defaults.
// List values are comma-separated, trimmed and cleared of empty items; methods
// are uppercased. Invalid bool/duration values and semantic errors (negative
// MaxAge, wildcard origin with credentials, multiple wildcards when
// AllowWildcard is enabled, invalid origins) are recorded in env.Err() under
// the responsible CORS_* key while the invalid values stay in the returned
// config for Validate/CORS to reject.
func CORSConfigFromEnv(env *config.Env) CORSConfig {
	cfg := CORSConfig{
		AllowedOrigins:   env.List("CORS_ALLOWED_ORIGINS"),
		AllowedMethods:   env.List("CORS_ALLOWED_METHODS"),
		AllowedHeaders:   env.List("CORS_ALLOWED_HEADERS"),
		ExposedHeaders:   env.List("CORS_EXPOSED_HEADERS"),
		AllowCredentials: env.Bool("CORS_ALLOW_CREDENTIALS", false),
		MaxAge:           env.Duration("CORS_MAX_AGE", 12*time.Hour),
		AllowWildcard:    env.Bool("CORS_ALLOW_WILDCARD", false),
	}
	cfg = cfg.normalized()
	recordCORSConfigErrors(env, cfg)
	return cfg
}

// recordCORSConfigErrors attaches every semantic failure to the CORS_* key a
// user has to fix, mirroring buildLibraryConfig's validation order.
func recordCORSConfigErrors(env *config.Env, cfg CORSConfig) {
	if env == nil {
		return
	}
	recorded := false
	if cfg.MaxAge < 0 {
		env.AddError("CORS_MAX_AGE", "must not be negative")
		recorded = true
	}
	if cfg.AllowCredentials {
		for _, origin := range cfg.AllowedOrigins {
			if origin == "*" {
				env.AddError("CORS_ALLOWED_ORIGINS", `wildcard "*" cannot be used with CORS_ALLOW_CREDENTIALS`)
				recorded = true
				break
			}
		}
	}
	if cfg.AllowWildcard {
		for _, origin := range cfg.AllowedOrigins {
			if strings.Count(origin, "*") > 1 {
				env.AddError("CORS_ALLOWED_ORIGINS", fmt.Sprintf("origin %q contains more than one wildcard", origin))
				recorded = true
				break
			}
		}
	}
	if recorded {
		return
	}
	if _, _, err := cfg.buildLibraryConfig(); err != nil {
		env.AddError("CORS_ALLOWED_ORIGINS", err.Error())
	}
}

func cleanStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		out = append(out, value)
	}
	return out
}

func normalizeMethods(values []string) []string {
	cleaned := cleanStrings(values)
	for i := range cleaned {
		cleaned[i] = strings.ToUpper(cleaned[i])
	}
	return cleaned
}

func (c CORSConfig) normalized() CORSConfig {
	c.AllowedOrigins = cleanStrings(c.AllowedOrigins)
	c.AllowedMethods = normalizeMethods(c.AllowedMethods)
	if len(c.AllowedMethods) == 0 {
		c.AllowedMethods = append([]string(nil), defaultCORSMethods...)
	}
	c.AllowedHeaders = cleanStrings(c.AllowedHeaders)
	if len(c.AllowedHeaders) == 0 {
		c.AllowedHeaders = append([]string(nil), defaultCORSHeaders...)
	}
	c.ExposedHeaders = cleanStrings(c.ExposedHeaders)
	return c
}

// Validate checks conflicts and invalid values. A config with no origins and
// no AllowOriginFunc is valid and disables CORS.
func (c CORSConfig) Validate() error {
	_, _, err := c.normalized().buildLibraryConfig()
	return err
}

// CORS validates cfg and maps it to gin-contrib/cors. An empty AllowedOrigins
// with a nil AllowOriginFunc returns a pass-through no-op middleware.
func CORS(cfg CORSConfig) (gin.HandlerFunc, error) {
	libCfg, enabled, err := cfg.normalized().buildLibraryConfig()
	if err != nil {
		return nil, err
	}
	if !enabled {
		return func(c *gin.Context) {
			c.Next()
		}, nil
	}
	return cors.New(libCfg), nil
}

func (c CORSConfig) buildLibraryConfig() (cors.Config, bool, error) {
	if c.MaxAge < 0 {
		return cors.Config{}, false, errors.New("web: CORS max age must not be negative")
	}
	if c.AllowOriginFunc == nil && len(c.AllowedOrigins) == 0 {
		return cors.Config{}, false, nil
	}
	if c.AllowCredentials {
		for _, origin := range c.AllowedOrigins {
			if origin == "*" {
				return cors.Config{}, false, errors.New("web: CORS wildcard origin \"*\" cannot be used with credentials")
			}
		}
	}

	libCfg := cors.Config{
		AllowMethods:     c.AllowedMethods,
		AllowHeaders:     c.AllowedHeaders,
		ExposeHeaders:    c.ExposedHeaders,
		AllowCredentials: c.AllowCredentials,
		MaxAge:           c.MaxAge,
		AllowWildcard:    c.AllowWildcard,
	}
	if c.AllowOriginFunc != nil {
		libCfg.AllowOriginFunc = c.AllowOriginFunc
	} else {
		allowAll := false
		explicit := make([]string, 0, len(c.AllowedOrigins))
		for _, origin := range c.AllowedOrigins {
			if origin == "*" {
				allowAll = true
				continue
			}
			explicit = append(explicit, origin)
		}
		if allowAll {
			libCfg.AllowAllOrigins = true
		} else {
			libCfg.AllowOrigins = explicit
		}
	}
	if libCfg.AllowWildcard {
		for _, origin := range libCfg.AllowOrigins {
			if strings.Count(origin, "*") > 1 {
				return cors.Config{}, false, fmt.Errorf("web: CORS origin %q contains more than one wildcard", origin)
			}
		}
	}
	if err := libCfg.Validate(); err != nil {
		return cors.Config{}, false, fmt.Errorf("web: invalid CORS config: %w", err)
	}
	return libCfg, true, nil
}
