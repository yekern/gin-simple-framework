// Package redis wraps go-redis with environment-driven connection management,
// key prefixing, common commands, atomic operations, and slog logging.
package redis

import (
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

const (
	defaultMode          = "standalone"
	defaultHost          = "127.0.0.1"
	defaultPort          = 6379
	defaultDB            = 0
	defaultPoolSize      = 10
	defaultDialTimeout   = 5 * time.Second
	defaultReadTimeout   = 3 * time.Second
	defaultWriteTimeout  = 3 * time.Second
	defaultSlowThreshold = 50 * time.Millisecond
)

// Config describes all Redis connections and the global Redis options.
type Config struct {
	Default     string                      // default connection name; ConfigFromEnv uses the first REDIS_CONNECTIONS entry
	Connections map[string]ConnectionConfig // connection name -> configuration
	Debug       bool                        // APP_DEBUG, default false

	// names preserves the normalized REDIS_CONNECTIONS order, including
	// duplicate or invalid entries that a map cannot represent, so Open can
	// reject them.
	names []string
}

// ConnectionConfig describes one Redis connection.
type ConnectionConfig struct {
	Mode          string        // standalone | sentinel | cluster, default standalone
	Host          string        // standalone only, default 127.0.0.1
	Port          int           // standalone only, default 6379
	Addrs         []string      // sentinel/cluster only, host:port list, required
	MasterName    string        // sentinel only, required
	Username      string        // default empty
	Password      string        // default empty; never included in errors or logs
	DB            int           // default 0; cluster must be 0
	Prefix        string        // default empty
	PoolSize      int           // default 10
	DialTimeout   time.Duration // default 5s
	ReadTimeout   time.Duration // default 3s
	WriteTimeout  time.Duration // default 3s
	SlowThreshold time.Duration // default 50ms
}

// ConfigFromEnv reads REDIS_* settings and the global APP_* debug flag.
// Without REDIS_CONNECTIONS it creates a single connection named "default".
// With REDIS_CONNECTIONS, each named connection inherits unprefixed REDIS_*
// values before applying its own REDIS_<NAME>_* overrides.
func ConfigFromEnv(env *config.Env) Config {
	app := config.AppFromEnv(env)
	base := env.Group("REDIS_")

	rawList, connectionsSet := lookupString(base, "CONNECTIONS")
	rawNames := splitList(rawList)
	multi := connectionsSet && len(rawNames) > 0
	if !multi {
		rawNames = []string{"default"}
	} else {
		for i, name := range rawNames {
			rawNames[i] = strings.ToLower(strings.TrimSpace(name))
		}
	}

	cfg := Config{
		Default:     rawNames[0],
		Connections: make(map[string]ConnectionConfig, len(rawNames)),
		Debug:       app.Debug,
		names:       rawNames,
	}
	seen := make(map[string]struct{}, len(rawNames))
	for _, name := range rawNames {
		if name == "" || !connectionNamePattern.MatchString(name) {
			continue
		}
		if _, duplicate := seen[name]; duplicate {
			continue
		}
		seen[name] = struct{}{}
		conn := base
		if multi {
			conn = env.Group("REDIS_" + strings.ToUpper(name) + "_")
		}
		cfg.Connections[name] = readConnection(base, conn)
	}
	return cfg
}

// unsetSentinel lets lookupString distinguish a missing key from an explicitly
// set empty string. NUL cannot appear in real environment values.
const unsetSentinel = "\x00__redis_unset__\x00"

func lookupString(env *config.Env, key string) (string, bool) {
	value := env.String(key, unsetSentinel)
	if value == unsetSentinel {
		return "", false
	}
	return value, true
}

func readConnection(base, conn *config.Env) ConnectionConfig {
	mode := strings.ToLower(strings.TrimSpace(inheritString(conn, base, "MODE", defaultMode)))
	cfg := ConnectionConfig{
		Mode:          mode,
		Username:      inheritString(conn, base, "USERNAME", ""),
		Password:      inheritString(conn, base, "PASSWORD", ""),
		DB:            inheritInt(conn, base, "DB", defaultDB),
		Prefix:        inheritString(conn, base, "PREFIX", ""),
		PoolSize:      inheritInt(conn, base, "POOL_SIZE", defaultPoolSize),
		DialTimeout:   inheritDuration(conn, base, "DIAL_TIMEOUT", defaultDialTimeout),
		ReadTimeout:   inheritDuration(conn, base, "READ_TIMEOUT", defaultReadTimeout),
		WriteTimeout:  inheritDuration(conn, base, "WRITE_TIMEOUT", defaultWriteTimeout),
		SlowThreshold: inheritDuration(conn, base, "SLOW_THRESHOLD", defaultSlowThreshold),
	}

	switch mode {
	case "standalone":
		cfg.Host = inheritString(conn, base, "HOST", defaultHost)
		cfg.Port = inheritInt(conn, base, "PORT", defaultPort)
	case "sentinel":
		cfg.Addrs = inheritList(conn, base, "ADDRS")
		cfg.MasterName = inheritString(conn, base, "MASTER_NAME", "")
	case "cluster":
		cfg.Addrs = inheritList(conn, base, "ADDRS")
	}
	return cfg
}

func inheritString(conn, base *config.Env, key, def string) string {
	if value, ok := lookupString(conn, key); ok {
		return value
	}
	if conn != base {
		if value, ok := lookupString(base, key); ok {
			return value
		}
	}
	return def
}

func inheritInt(conn, base *config.Env, key string, def int) int {
	if _, ok := lookupString(conn, key); ok {
		return conn.Int(key, def)
	}
	if conn != base {
		if _, ok := lookupString(base, key); ok {
			return base.Int(key, def)
		}
	}
	return def
}

func inheritDuration(conn, base *config.Env, key string, def time.Duration) time.Duration {
	if _, ok := lookupString(conn, key); ok {
		return conn.Duration(key, def)
	}
	if conn != base {
		if _, ok := lookupString(base, key); ok {
			return base.Duration(key, def)
		}
	}
	return def
}

func inheritList(conn, base *config.Env, key string) []string {
	if raw, ok := lookupString(conn, key); ok {
		return splitList(raw)
	}
	if conn != base {
		if raw, ok := lookupString(base, key); ok {
			return splitList(raw)
		}
	}
	return nil
}

func splitList(raw string) []string {
	items := strings.Split(raw, ",")
	values := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item != "" {
			values = append(values, item)
		}
	}
	return values
}
