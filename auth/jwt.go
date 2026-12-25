package auth

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	jwtv5 "github.com/golang-jwt/jwt/v5"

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

func (g JWT[U]) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g JWT[U]) issueAccess(user *U) (string, error) {
	if isNilValue(user) {
		return "", errors.New("auth: user must not be nil")
	}
	sub := (*user).AuthIdentifier()
	if sub == "" {
		return "", errors.New("auth: user identifier must not be empty")
	}
	now := g.now()
	claims := jwtv5.MapClaims{
		"sub":   sub,
		"guard": g.effectiveName(),
		"iss":   g.effectiveIssuer(),
		"iat":   now.Unix(),
		"exp":   now.Add(g.effectiveTTL()).Unix(),
	}
	token := jwtv5.NewWithClaims(jwtv5.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(g.Secret))
	if err != nil {
		return "", fmt.Errorf("auth: sign access token: %w", err)
	}
	return signed, nil
}

// Issue validates the guard and signs an HS256 access token for user.
func (g JWT[U]) Issue(_ context.Context, user *U) (string, error) {
	if err := g.Validate(); err != nil {
		return "", err
	}
	return g.issueAccess(user)
}

// Parse verifies token, validates its claims, and loads the user by sub.
func (g JWT[U]) Parse(ctx context.Context, tokenString string) (*U, error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	if tokenString == "" {
		return nil, ErrTokenInvalid
	}

	claims := jwtv5.MapClaims{}
	parsed, err := jwtv5.ParseWithClaims(
		tokenString,
		claims,
		func(token *jwtv5.Token) (any, error) {
			if token.Method != jwtv5.SigningMethodHS256 {
				return nil, fmt.Errorf("unexpected signing method %v", token.Header["alg"])
			}
			return []byte(g.Secret), nil
		},
		jwtv5.WithValidMethods([]string{jwtv5.SigningMethodHS256.Alg()}),
		jwtv5.WithoutClaimsValidation(),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTokenInvalid, err)
	}
	if !parsed.Valid {
		return nil, ErrTokenInvalid
	}

	guard, ok := claims["guard"].(string)
	if !ok || guard != g.effectiveName() {
		return nil, fmt.Errorf("%w: guard claim mismatch", ErrTokenInvalid)
	}
	issuer, err := claims.GetIssuer()
	if err != nil || issuer != g.effectiveIssuer() {
		return nil, fmt.Errorf("%w: issuer claim mismatch", ErrTokenInvalid)
	}
	sub, err := claims.GetSubject()
	if err != nil || sub == "" {
		return nil, fmt.Errorf("%w: subject claim is invalid", ErrTokenInvalid)
	}
	exp, err := claims.GetExpirationTime()
	if err != nil || exp == nil {
		return nil, fmt.Errorf("%w: expiration claim is invalid", ErrTokenInvalid)
	}
	if !g.now().Before(exp.Time) {
		return nil, fmt.Errorf("%w: %w", ErrTokenExpired, jwtv5.ErrTokenExpired)
	}

	user, err := g.Provider.Find(ctx, sub)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("auth: load user: %w", err)
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	return user, nil
}

func (g JWT[U]) extractToken(c *web.Context) string {
	if g.Extract != nil {
		return g.Extract(c)
	}
	parts := strings.Fields(c.GetHeader("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return parts[1]
}

// Authenticate extracts the access token from c and parses it.
func (g JWT[U]) Authenticate(c *web.Context) (*U, error) {
	if c == nil || c.Context == nil || c.Request == nil {
		return nil, ErrUnauthenticated
	}
	token := g.extractToken(c)
	if token == "" {
		return nil, ErrUnauthenticated
	}
	return g.Parse(c.Request.Context(), token)
}

const (
	internalErrorCode = 50000
	internalErrorMsg  = "系统内部错误"
)

// Middleware authenticates requests with the guard's Extract/Parse methods.
// Expected authentication failures (ErrUnauthenticated, ErrTokenInvalid,
// ErrTokenExpired, ErrUserNotFound) return the fixed 40100 envelope; any
// other error (provider/database failure, invalid guard configuration) is
// reported as a fixed 50000 internal failure while the original cause is
// logged without the token. Both cases abort the request chain.
func (g JWT[U]) Middleware() web.MiddlewareFunc {
	return func(c *web.Context) {
		user, err := g.Authenticate(c)
		if err != nil {
			if isExpectedAuthError(err) {
				c.Fail(web.NewBizError(CodeUnauthenticated, "未登录或登录已过期"))
			} else {
				failure := web.NewBizError(internalErrorCode, internalErrorMsg)
				failure.Cause = &authInternalError{cause: fmt.Errorf("auth: authenticate: %w", err)}
				c.Fail(failure)
			}
			c.Abort()
			return
		}
		storeContextUser(c, g.effectiveName(), user)
		c.Next()
	}
}

// authInternalError keeps the original cause text for logs while hiding
// errors.Is/As matches (for example context.DeadlineExceeded or io.EOF) that
// web.classifyFailure would otherwise turn into 50400/40000 instead of 50000.
type authInternalError struct {
	cause error
}

func (e *authInternalError) Error() string { return e.cause.Error() }

func isExpectedAuthError(err error) bool {
	return errors.Is(err, ErrUnauthenticated) ||
		errors.Is(err, ErrTokenInvalid) ||
		errors.Is(err, ErrTokenExpired) ||
		errors.Is(err, ErrUserNotFound)
}
