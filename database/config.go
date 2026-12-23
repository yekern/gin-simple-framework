// Package database provides environment-driven connection management on top
// of gorm.
package database

import (
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

const (
	defaultDriver          = "mysql"
	defaultHost            = "127.0.0.1"
	defaultMySQLPort       = 3306
	defaultPostgresPort    = 5432
	defaultMySQLUser       = "root"
	defaultPostgresUser    = "postgres"
	defaultCharset         = "utf8mb4"
	defaultSSLMode         = "disable"
	defaultSQLiteDatabase  = "storage/database.sqlite"
	defaultMaxOpenConns    = 25
	defaultMaxIdleConns    = 5
	defaultConnMaxLifetime = 30 * time.Minute
	defaultSlowThreshold   = 200 * time.Millisecond
)

// Config describes all database connections and the global database options.
type Config struct {
	Default     string                      // default connection name
	Connections map[string]ConnectionConfig // connection name -> configuration
	Timezone    string                      // APP_TIMEZONE, default Asia/Shanghai; PRC is normalized
	Debug       bool                        // APP_DEBUG, default false

	// names preserves the normalized DB_CONNECTIONS order, including duplicate
	// entries that a map cannot represent, so Open can reject them.
	names []string
}

// ConnectionConfig describes one database connection.
type ConnectionConfig struct {
	Driver          string        // mysql | postgres | sqlite, default mysql
	Host            string        // default 127.0.0.1
	Port            int           // default 3306 for mysql / 5432 for postgres
	User            string        // default root for mysql / postgres for postgres
	Password        string        // never included in errors or logs
	Database        string        // required for mysql/postgres; sqlite path or memory URI
	Charset         string        // mysql only, default utf8mb4
	SSLMode         string        // postgres only, default disable
	MaxOpenConns    int           // default 25
	MaxIdleConns    int           // default 5
	ConnMaxLifetime time.Duration // default 30m
	SlowThreshold   time.Duration // default 200ms
}

// ConfigFromEnv reads DB_* settings and the global APP_* debug and timezone.
// When no DB_* key is present it returns an empty Config without recording
// errors. Without DB_CONNECTIONS it creates a single connection named
// "default"; with DB_CONNECTIONS, each named connection inherits unprefixed
// DB_* values before applying its own DB_<NAME>_* overrides.
func ConfigFromEnv(env *config.Env) Config {
	if !env.HasPrefix("DB_") {
		return Config{}
	}
	app := config.AppFromEnv(env)
	base := env.Group("DB_")

	rawList, listSet := lookupString(base, "CONNECTIONS")
	multi := listSet
	var rawNames []string
	if listSet {
		rawNames = strings.Split(rawList, ",")
	} else {
		rawNames = []string{"default"}
	}

	names := make([]string, 0, len(rawNames))
	for _, name := range rawNames {
		names = append(names, strings.ToLower(strings.TrimSpace(name)))
	}

	cfg := Config{
		Default:     names[0],
		Connections: make(map[string]ConnectionConfig, len(names)),
		Timezone:    app.Timezone,
		Debug:       app.Debug,
		names:       names,
	}
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if name == "" || !connectionNamePattern.MatchString(name) {
			continue
		}
		if _, duplicate := seen[name]; duplicate {
			continue
		}
		seen[name] = struct{}{}
		conn := base
		if multi {
			conn = env.Group("DB_" + strings.ToUpper(name) + "_")
		}
		cfg.Connections[name] = readConnection(base, conn, multi)
	}
	return cfg
}

// unsetSentinel lets lookupString distinguish a missing key from an explicitly
// set empty string. NUL cannot appear in real environment values.
const unsetSentinel = "\x00__database_unset__\x00"

func lookupString(env *config.Env, key string) (string, bool) {
	value := env.String(key, unsetSentinel)
	if value == unsetSentinel {
		return "", false
	}
	return value, true
}

func readConnection(base, conn *config.Env, multi bool) ConnectionConfig {
	driver := strings.ToLower(strings.TrimSpace(inheritString(conn, base, "DRIVER", defaultDriver)))
	cfg := ConnectionConfig{
		Driver:          driver,
		MaxOpenConns:    inheritInt(conn, base, "MAX_OPEN_CONNS", defaultMaxOpenConns),
		MaxIdleConns:    inheritInt(conn, base, "MAX_IDLE_CONNS", defaultMaxIdleConns),
		ConnMaxLifetime: inheritDuration(conn, base, "CONN_MAX_LIFETIME", defaultConnMaxLifetime),
		SlowThreshold:   inheritDuration(conn, base, "SLOW_THRESHOLD", defaultSlowThreshold),
	}

	switch driver {
	case "mysql":
		cfg.Host = inheritString(conn, base, "HOST", defaultHost)
		cfg.Port = inheritInt(conn, base, "PORT", defaultMySQLPort)
		cfg.User = inheritString(conn, base, "USER", defaultMySQLUser)
		cfg.Password = inheritString(conn, base, "PASSWORD", "")
		cfg.Database = readDatabase(conn, base, driver, multi)
		cfg.Charset = inheritString(conn, base, "CHARSET", defaultCharset)
	case "postgres":
		cfg.Host = inheritString(conn, base, "HOST", defaultHost)
		cfg.Port = inheritInt(conn, base, "PORT", defaultPostgresPort)
		cfg.User = inheritString(conn, base, "USER", defaultPostgresUser)
		cfg.Password = inheritString(conn, base, "PASSWORD", "")
		cfg.Database = readDatabase(conn, base, driver, multi)
		cfg.SSLMode = inheritString(conn, base, "SSLMODE", defaultSSLMode)
	case "sqlite":
		cfg.Database = readDatabase(conn, base, driver, multi)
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

func requiresDatabase(driver string, multi bool) bool {
	switch driver {
	case "mysql", "postgres":
		return true
	case "sqlite":
		return multi
	default:
		return false
	}
}

func readDatabase(conn, base *config.Env, driver string, multi bool) string {
	required := requiresDatabase(driver, multi)
	if value, ok := lookupString(conn, "DATABASE"); ok {
		if value == "" && required {
			return conn.Require("DATABASE")
		}
		return value
	}
	if conn != base {
		if value, ok := lookupString(base, "DATABASE"); ok {
			if value == "" && required {
				return base.Require("DATABASE")
			}
			return value
		}
	}
	if driver == "sqlite" && !multi {
		return defaultSQLiteDatabase
	}
	if required {
		if conn != base {
			return conn.Require("DATABASE")
		}
		return base.Require("DATABASE")
	}
	return ""
}
