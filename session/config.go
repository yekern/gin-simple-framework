package session

import (
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/redis"
)

const (
	driverMemory   = "memory"
	driverDatabase = "database"
	driverRedis    = "redis"

	defaultDriver   = driverDatabase
	defaultLifetime = 2 * time.Hour
	defaultCookie   = "session"
	defaultDBTable  = "sessions"
)

var (
	cookieNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	tableNamePattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Config describes session driver selection and defaults.
type Config struct {
	Driver          string        // SESSION_DRIVER, default database
	Lifetime        time.Duration // SESSION_LIFETIME, default 2h; must be positive
	Cookie          string        // SESSION_COOKIE, default session
	DBConnection    string        // SESSION_DB_CONNECTION; empty selects the manager default
	DBTable         string        // SESSION_DB_TABLE, default sessions
	RedisConnection string        // SESSION_REDIS_CONNECTION; empty selects the manager default
}

// Dependencies are the external components injected by Open.
type Dependencies struct {
	Cookie *cookie.Jar       // required: session cookie defaults and request helpers
	DB     *database.Manager // required when Driver is database
	Redis  *redis.Manager    // required when Driver is redis
	Logger *slog.Logger      // optional; nil uses slog.Default()
}

func defaultConfig() Config {
	return Config{
		Driver:   defaultDriver,
		Lifetime: defaultLifetime,
		Cookie:   defaultCookie,
		DBTable:  defaultDBTable,
	}
}

// ConfigFromEnv reads the SESSION_* keys. Invalid driver, duration, cookie
// name, or table name are recorded in env.Err and fall back to their defaults;
// the driver value is normalized to lowercase.
func ConfigFromEnv(env *config.Env) Config {
	cfg := defaultConfig()

	driver := strings.ToLower(strings.TrimSpace(env.String("SESSION_DRIVER", cfg.Driver)))
	switch driver {
	case driverMemory, driverDatabase, driverRedis:
		cfg.Driver = driver
	default:
		env.AddError("SESSION_DRIVER", "invalid driver")
		cfg.Driver = defaultDriver
	}

	cfg.Lifetime = env.Duration("SESSION_LIFETIME", cfg.Lifetime)
	if cfg.Lifetime <= 0 {
		env.AddError("SESSION_LIFETIME", "must be positive")
		cfg.Lifetime = defaultLifetime
	}

	cfg.Cookie = env.String("SESSION_COOKIE", cfg.Cookie)
	if !validCookieName(cfg.Cookie) {
		env.AddError("SESSION_COOKIE", "invalid cookie name")
		cfg.Cookie = defaultCookie
	}

	cfg.DBConnection = env.String("SESSION_DB_CONNECTION", "")
	cfg.RedisConnection = env.String("SESSION_REDIS_CONNECTION", "")

	cfg.DBTable = env.String("SESSION_DB_TABLE", cfg.DBTable)
	if !validTableName(cfg.DBTable) {
		env.AddError("SESSION_DB_TABLE", "invalid table name")
		cfg.DBTable = defaultDBTable
	}

	return cfg
}

func validCookieName(name string) bool {
	return cookieNamePattern.MatchString(name)
}

func validTableName(name string) bool {
	return tableNamePattern.MatchString(name)
}

func validateConfig(cfg Config) (Config, error) {
	cfg.Driver = strings.ToLower(cfg.Driver)
	switch cfg.Driver {
	case driverMemory, driverDatabase, driverRedis:
	default:
		return Config{}, fmt.Errorf("session: unknown driver %q", cfg.Driver)
	}
	if cfg.Lifetime <= 0 {
		return Config{}, errors.New("session: lifetime must be positive")
	}
	if !validCookieName(cfg.Cookie) {
		return Config{}, errors.New("session: invalid cookie name")
	}
	if !validTableName(cfg.DBTable) {
		return Config{}, errors.New("session: invalid table name")
	}
	return cfg, nil
}

// Open validates cfg and dependencies, then builds a Manager backed by the
// built-in store selected by cfg.Driver.
func Open(cfg Config, deps Dependencies) (*Manager, error) {
	normalized, err := validateConfig(cfg)
	if err != nil {
		return nil, err
	}
	if deps.Cookie == nil {
		return nil, errors.New("session: cookie jar is nil")
	}

	switch normalized.Driver {
	case driverMemory:
		return New(NewMemoryStore(), deps.Cookie, normalized, deps.Logger)
	case driverDatabase:
		if deps.DB == nil {
			return nil, errors.New("session: database driver requires a database manager")
		}
		db, err := deps.DB.DB(normalized.DBConnection)
		if err != nil {
			return nil, fmt.Errorf("session: %w", err)
		}
		return New(NewDatabaseStore(db, normalized.DBTable), deps.Cookie, normalized, deps.Logger)
	case driverRedis:
		if deps.Redis == nil {
			return nil, errors.New("session: redis driver requires a redis manager")
		}
		client, err := deps.Redis.Client(normalized.RedisConnection)
		if err != nil {
			return nil, fmt.Errorf("session: %w", err)
		}
		return New(NewRedisStore(client), deps.Cookie, normalized, deps.Logger)
	default:
		return nil, fmt.Errorf("session: unknown driver %q", normalized.Driver)
	}
}

// New builds a Manager around an explicit Store. It validates cfg, the store,
// and the cookie jar; a nil logger falls back to slog.Default().
func New(store Store, jar *cookie.Jar, cfg Config, logger *slog.Logger) (*Manager, error) {
	if store == nil {
		return nil, errors.New("session: store is nil")
	}
	if jar == nil {
		return nil, errors.New("session: cookie jar is nil")
	}
	normalized, err := validateConfig(cfg)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		cfg:    normalized,
		store:  store,
		jar:    jar,
		logger: logger,
	}, nil
}
