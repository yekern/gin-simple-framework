package auth

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/web"
)

const (
	defaultGuardName  = "default"
	defaultIssuer     = "gin-simple-framework"
	defaultJWTTTL     = 2 * time.Hour
	defaultRefreshTTL = 168 * time.Hour
	minSecretLength   = 32
)

var guardNamePattern = regexp.MustCompile(`^[a-z0-9_]+$`)

// JWTConfig holds the environment-derived settings for one guard.
type JWTConfig struct {
	Name       string
	Secret     string
	Issuer     string
	TTL        time.Duration
	RefreshTTL time.Duration
}

// JWTConfigFromEnv reads JWT_* with JWT_<NAME>_* overrides for guard.
// Missing secrets are recorded through env.Require("JWT_SECRET"); invalid or
// negative durations are recorded and replaced with defaults.
func JWTConfigFromEnv(env *config.Env, guard string) JWTConfig {
	name := normalizeGuardName(guard)
	prefix := "JWT_" + strings.ToUpper(name) + "_"
	app := config.AppFromEnv(env)

	secret := env.String(prefix+"SECRET", "")
	if secret == "" {
		secret = env.Require("JWT_SECRET")
	}

	baseIssuer := env.String("JWT_ISSUER", "")
	if baseIssuer == "" {
		baseIssuer = app.Name
	}
	if baseIssuer == "" {
		baseIssuer = defaultIssuer
	}
	issuer := env.String(prefix+"ISSUER", "")
	if issuer == "" {
		issuer = baseIssuer
	}

	ttl := durationFromEnv(env, "JWT_TTL", defaultJWTTTL, defaultJWTTTL)
	ttl = durationFromEnv(env, prefix+"TTL", ttl, defaultJWTTTL)
	refreshTTL := durationFromEnv(env, "JWT_REFRESH_TTL", defaultRefreshTTL, defaultRefreshTTL)
	refreshTTL = durationFromEnv(env, prefix+"REFRESH_TTL", refreshTTL, defaultRefreshTTL)

	return JWTConfig{
		Name:       name,
		Secret:     secret,
		Issuer:     issuer,
		TTL:        ttl,
		RefreshTTL: refreshTTL,
	}
}

func durationFromEnv(env *config.Env, key string, fallback, invalidFallback time.Duration) time.Duration {
	value := env.Duration(key, fallback)
	if value < 0 {
		env.AddError(key, "must not be negative")
		return invalidFallback
	}
	return value
}

func normalizeGuardName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return defaultGuardName
	}
	return name
}

// JWT is a value-type guard for user type U.
type JWT[U Authenticatable] struct {
	Name         string
	Secret       string
	Issuer       string
	TTL          time.Duration
	RefreshTTL   time.Duration
	Provider     Provider[U]
	RefreshStore RefreshStore
	Extract      func(c *web.Context) string
	Now          func() time.Time
}

func (g JWT[U]) effectiveName() string {
	return normalizeGuardName(g.Name)
}

func (g JWT[U]) effectiveIssuer() string {
	if g.Issuer == "" {
		return defaultIssuer
	}
	return g.Issuer
}

func (g JWT[U]) effectiveTTL() time.Duration {
	if g.TTL == 0 {
		return defaultJWTTTL
	}
	return g.TTL
}

func (g JWT[U]) effectiveRefreshTTL() time.Duration {
	if g.RefreshTTL == 0 {
		return defaultRefreshTTL
	}
	return g.RefreshTTL
}

// Validate reports every configuration problem in the guard without mutating
// it. Zero TTLs and empty names or issuers are valid and use defaults.
func (g JWT[U]) Validate() error {
	var errs []error
	name := g.effectiveName()
	if !guardNamePattern.MatchString(name) {
		errs = append(errs, fmt.Errorf("%w: invalid guard name %q", ErrInvalidConfig, g.Name))
	}
	if len(g.Secret) < minSecretLength {
		errs = append(errs, fmt.Errorf("%w: secret must be at least %d bytes", ErrInvalidConfig, minSecretLength))
	}
	if isNilValue(g.Provider) {
		errs = append(errs, fmt.Errorf("%w: Provider must not be nil", ErrInvalidConfig))
	} else if validator, ok := any(g.Provider).(interface{ Validate() error }); ok {
		if err := validator.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("%w: %w", ErrInvalidConfig, err))
		}
	}
	if g.TTL < 0 {
		errs = append(errs, fmt.Errorf("%w: TTL must not be negative", ErrInvalidConfig))
	}
	if g.RefreshTTL < 0 {
		errs = append(errs, fmt.Errorf("%w: RefreshTTL must not be negative", ErrInvalidConfig))
	}
	return errors.Join(errs...)
}
