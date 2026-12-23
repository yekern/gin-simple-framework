package database

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

func databaseTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()

	type savedValue struct {
		value string
		set   bool
	}
	keys := make(map[string]struct{})
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "DB_") || strings.HasPrefix(key, "APP_") {
			keys[key] = struct{}{}
		}
	}
	for key := range values {
		keys[key] = struct{}{}
	}

	saved := make(map[string]savedValue, len(keys))
	for key := range keys {
		value, ok := os.LookupEnv(key)
		saved[key] = savedValue{value: value, set: ok}
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
	t.Cleanup(func() {
		for key, original := range saved {
			if original.set {
				_ = os.Setenv(key, original.value)
			} else {
				_ = os.Unsetenv(key)
			}
		}
	})

	for key, value := range values {
		if err := os.Setenv(key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	return config.NewEnv(filepath.Join(t.TempDir(), "missing.env"))
}

func assertErrorContains(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("error %q does not contain %q", err, part)
		}
	}
}

func TestConfigSingle(t *testing.T) {
	t.Run("mysql defaults and required database", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{"DB_DRIVER": "mysql"})
		cfg := ConfigFromEnv(env)

		if cfg.Default != "default" || cfg.Debug || cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("cfg = %+v", cfg)
		}
		if len(cfg.Connections) != 1 {
			t.Fatalf("connections = %v", cfg.Connections)
		}
		conn := cfg.Connections["default"]
		want := ConnectionConfig{
			Driver:          "mysql",
			Host:            "127.0.0.1",
			Port:            3306,
			User:            "root",
			Charset:         "utf8mb4",
			MaxOpenConns:    25,
			MaxIdleConns:    5,
			ConnMaxLifetime: 30 * time.Minute,
			SlowThreshold:   200 * time.Millisecond,
		}
		if conn != want {
			t.Fatalf("connection = %+v, want %+v", conn, want)
		}
		assertErrorContains(t, env.Err(), "DB_DATABASE", "is required")
	})

	t.Run("mysql explicit values", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":            "MySQL",
			"DB_HOST":              "db.local",
			"DB_PORT":              "3307",
			"DB_USER":              "appuser",
			"DB_PASSWORD":          "s3cret",
			"DB_DATABASE":          "appdb",
			"DB_CHARSET":           "latin1",
			"DB_SSLMODE":           "require",
			"DB_MAX_OPEN_CONNS":    "12",
			"DB_MAX_IDLE_CONNS":    "4",
			"DB_CONN_MAX_LIFETIME": "45s",
			"DB_SLOW_THRESHOLD":    "350ms",
			"APP_DEBUG":            "true",
			"APP_TIMEZONE":         "UTC",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if !cfg.Debug || cfg.Timezone != "UTC" {
			t.Fatalf("global config = %+v", cfg)
		}
		want := ConnectionConfig{
			Driver:          "mysql",
			Host:            "db.local",
			Port:            3307,
			User:            "appuser",
			Password:        "s3cret",
			Database:        "appdb",
			Charset:         "latin1",
			MaxOpenConns:    12,
			MaxIdleConns:    4,
			ConnMaxLifetime: 45 * time.Second,
			SlowThreshold:   350 * time.Millisecond,
		}
		if got := cfg.Connections["default"]; got != want {
			t.Fatalf("connection = %+v, want %+v", got, want)
		}
	})

	t.Run("postgres defaults and values", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":   "postgres",
			"DB_DATABASE": "app",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		conn := cfg.Connections["default"]
		if conn.Driver != "postgres" || conn.Host != "127.0.0.1" || conn.Port != 5432 || conn.User != "postgres" || conn.SSLMode != "disable" || conn.Charset != "" {
			t.Fatalf("postgres defaults = %+v", conn)
		}

		env = databaseTestEnv(t, map[string]string{
			"DB_DRIVER":   "postgres",
			"DB_DATABASE": "app",
			"DB_CHARSET":  "latin1",
			"DB_SSLMODE":  "require",
			"DB_PORT":     "5433",
		})
		cfg = ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		conn = cfg.Connections["default"]
		if conn.SSLMode != "require" || conn.Port != 5433 || conn.Charset != "" {
			t.Fatalf("postgres overrides = %+v", conn)
		}

		env = databaseTestEnv(t, map[string]string{"DB_DRIVER": "postgres"})
		ConfigFromEnv(env)
		assertErrorContains(t, env.Err(), "DB_DATABASE")
	})

	t.Run("sqlite defaults ignore unrelated keys", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":         " SQLite ",
			"DB_HOST":           "ignored",
			"DB_PORT":           "not-an-int",
			"DB_USER":           "ignored",
			"DB_PASSWORD":       "ignored",
			"DB_CHARSET":        "ignored",
			"DB_SSLMODE":        "ignored",
			"DB_MAX_OPEN_CONNS": "7",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("sqlite must not read host/port/user/password: %v", err)
		}
		conn := cfg.Connections["default"]
		want := ConnectionConfig{
			Driver:          "sqlite",
			Database:        "storage/database.sqlite",
			MaxOpenConns:    7,
			MaxIdleConns:    5,
			ConnMaxLifetime: 30 * time.Minute,
			SlowThreshold:   200 * time.Millisecond,
		}
		if conn != want {
			t.Fatalf("connection = %+v, want %+v", conn, want)
		}
	})

	t.Run("sqlite explicit path and empty database", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": "tmp/custom.db",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if got := cfg.Connections["default"].Database; got != "tmp/custom.db" {
			t.Fatalf("Database = %q", got)
		}

		env = databaseTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": "",
		})
		cfg = ConfigFromEnv(env)
		if got := cfg.Connections["default"].Database; got != "" {
			t.Fatalf("explicit empty Database = %q", got)
		}
	})

	t.Run("explicit empty values override defaults", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":   "mysql",
			"DB_DATABASE": "app",
			"DB_HOST":     "",
			"DB_PASSWORD": "",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if got := cfg.Connections["default"].Host; got != "" {
			t.Fatalf("explicit empty Host = %q", got)
		}

		env = databaseTestEnv(t, map[string]string{
			"DB_DRIVER":   "mysql",
			"DB_DATABASE": "",
		})
		ConfigFromEnv(env)
		assertErrorContains(t, env.Err(), "DB_DATABASE", "is required")
	})

	t.Run("invalid typed values are recorded without values", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":            "mysql",
			"DB_DATABASE":          "app",
			"DB_PORT":              "not-a-port",
			"DB_MAX_OPEN_CONNS":    "wide",
			"DB_CONN_MAX_LIFETIME": "soon",
			"DB_SLOW_THRESHOLD":    "slowly",
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		assertErrorContains(t, err, "DB_PORT", "DB_MAX_OPEN_CONNS", "DB_CONN_MAX_LIFETIME", "DB_SLOW_THRESHOLD")
		for _, value := range []string{"not-a-port", "wide", "soon", "slowly"} {
			if strings.Contains(err.Error(), value) {
				t.Fatalf("error leaked value %q: %v", value, err)
			}
		}
		conn := cfg.Connections["default"]
		if conn.Port != 3306 || conn.MaxOpenConns != 25 || conn.ConnMaxLifetime != 30*time.Minute || conn.SlowThreshold != 200*time.Millisecond {
			t.Fatalf("fallback connection = %+v", conn)
		}
	})

	t.Run("APP_DEBUG and APP_TIMEZONE", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"APP_DEBUG":    "true",
			"APP_TIMEZONE": "PRC",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if !cfg.Debug || cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("global config = %+v", cfg)
		}

		env = databaseTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"APP_TIMEZONE": "Not/AZone",
		})
		cfg = ConfigFromEnv(env)
		if cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("Timezone fallback = %q", cfg.Timezone)
		}
		assertErrorContains(t, env.Err(), "APP_TIMEZONE")
	})
}

func TestConfigUnconfigured(t *testing.T) {
	t.Run("no DB keys returns no connections without errors", func(t *testing.T) {
		env := databaseTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "" || len(cfg.Connections) != 0 {
			t.Fatalf("cfg = %+v", cfg)
		}
	})

	t.Run("APP settings alone do not enable database", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"APP_DEBUG":    "true",
			"APP_TIMEZONE": "Not/AZone",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "" || len(cfg.Connections) != 0 {
			t.Fatalf("cfg = %+v", cfg)
		}
	})

	t.Run("any DB key enables defaults and validation", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{"DB_DATABASE": "app"})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "default" || len(cfg.Connections) != 1 {
			t.Fatalf("cfg = %+v", cfg)
		}
		conn := cfg.Connections["default"]
		if conn.Driver != "mysql" || conn.Host != "127.0.0.1" || conn.Port != 3306 || conn.User != "root" || conn.Database != "app" || conn.Charset != "utf8mb4" {
			t.Fatalf("connection = %+v", conn)
		}

		env = databaseTestEnv(t, map[string]string{"DB_HOST": "db.local"})
		ConfigFromEnv(env)
		assertErrorContains(t, env.Err(), "DB_DATABASE", "is required")

		env = databaseTestEnv(t, map[string]string{"DB_UNLISTED_KEY": "value"})
		ConfigFromEnv(env)
		assertErrorContains(t, env.Err(), "DB_DATABASE", "is required")

		env = databaseTestEnv(t, map[string]string{"DB_DATABASE": ""})
		ConfigFromEnv(env)
		assertErrorContains(t, env.Err(), "DB_DATABASE", "is required")
	})
}

func TestConfigMulti(t *testing.T) {
	t.Run("inheritance and overrides", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS":         "main,read",
			"DB_DRIVER":              "mysql",
			"DB_HOST":                "10.0.0.1",
			"DB_PORT":                "3306",
			"DB_USER":                "baseuser",
			"DB_PASSWORD":            "basepass",
			"DB_DATABASE":            "basedb",
			"DB_CHARSET":             "utf8mb4",
			"DB_MAX_OPEN_CONNS":      "15",
			"DB_MAX_IDLE_CONNS":      "3",
			"DB_CONN_MAX_LIFETIME":   "1m",
			"DB_SLOW_THRESHOLD":      "100ms",
			"DB_READ_HOST":           "10.0.0.2",
			"DB_READ_PORT":           "3307",
			"DB_READ_USER":           "readuser",
			"DB_READ_PASSWORD":       "readpass",
			"DB_READ_DATABASE":       "readdb",
			"DB_READ_CHARSET":        "latin1",
			"DB_READ_MAX_OPEN_CONNS": "10",
			"DB_UNLISTED_HOST":       "ignored",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "main" || len(cfg.Connections) != 2 {
			t.Fatalf("cfg = %+v", cfg)
		}
		mainConn := cfg.Connections["main"]
		wantMain := ConnectionConfig{
			Driver:          "mysql",
			Host:            "10.0.0.1",
			Port:            3306,
			User:            "baseuser",
			Password:        "basepass",
			Database:        "basedb",
			Charset:         "utf8mb4",
			MaxOpenConns:    15,
			MaxIdleConns:    3,
			ConnMaxLifetime: time.Minute,
			SlowThreshold:   100 * time.Millisecond,
		}
		if mainConn != wantMain {
			t.Fatalf("main = %+v, want %+v", mainConn, wantMain)
		}
		readConn := cfg.Connections["read"]
		wantRead := wantMain
		wantRead.Host = "10.0.0.2"
		wantRead.Port = 3307
		wantRead.User = "readuser"
		wantRead.Password = "readpass"
		wantRead.Database = "readdb"
		wantRead.Charset = "latin1"
		wantRead.MaxOpenConns = 10
		if readConn != wantRead {
			t.Fatalf("read = %+v, want %+v", readConn, wantRead)
		}
		if _, ok := cfg.Connections["unlisted"]; ok {
			t.Fatal("unlisted connection must not be read")
		}
	})

	t.Run("normalizes names to lower case", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS":   " MAIN , Read ",
			"DB_DRIVER":        "sqlite",
			"DB_MAIN_DATABASE": "main.db",
			"DB_READ_DATABASE": "read.db",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "main" || len(cfg.Connections) != 2 {
			t.Fatalf("cfg = %+v", cfg)
		}
		if got := cfg.Connections["main"].Database; got != "main.db" {
			t.Fatalf("main Database = %q", got)
		}
		if got := cfg.Connections["read"].Database; got != "read.db" {
			t.Fatalf("read Database = %q", got)
		}
	})

	t.Run("explicit empty named value overrides base", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS":   "main,read",
			"DB_DRIVER":        "mysql",
			"DB_DATABASE":      "basedb",
			"DB_PASSWORD":      "basepass",
			"DB_MAIN_PASSWORD": "",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if got := cfg.Connections["main"].Password; got != "" {
			t.Fatalf("main Password = %q", got)
		}
		if got := cfg.Connections["read"].Password; got != "basepass" {
			t.Fatalf("read Password = %q", got)
		}
	})

	t.Run("per-connection driver defaults", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS": "main,pg",
			"DB_DRIVER":      "sqlite",
			"DB_DATABASE":    "base.db",
			"DB_PG_DRIVER":   "postgres",
			"DB_PG_DATABASE": "pgdb",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if conn := cfg.Connections["main"]; conn.Driver != "sqlite" || conn.Database != "base.db" {
			t.Fatalf("main = %+v", conn)
		}
		pg := cfg.Connections["pg"]
		if pg.Driver != "postgres" || pg.Database != "pgdb" || pg.Host != "127.0.0.1" || pg.Port != 5432 || pg.User != "postgres" || pg.SSLMode != "disable" || pg.Charset != "" {
			t.Fatalf("pg = %+v", pg)
		}
	})

	t.Run("sqlite inheritance and required database", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS":   "main,read",
			"DB_DRIVER":        "sqlite",
			"DB_DATABASE":      "base.db",
			"DB_READ_DATABASE": "read.db",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Connections["main"].Database != "base.db" || cfg.Connections["read"].Database != "read.db" {
			t.Fatalf("sqlite connections = %+v", cfg.Connections)
		}

		env = databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS": "main,read",
			"DB_DRIVER":      "sqlite",
		})
		ConfigFromEnv(env)
		assertErrorContains(t, env.Err(), "DB_MAIN_DATABASE", "DB_READ_DATABASE")
	})

	t.Run("mysql named database requirement", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS":   "main,read",
			"DB_DRIVER":        "mysql",
			"DB_MAIN_DATABASE": "maindb",
		})
		cfg := ConfigFromEnv(env)
		if got := cfg.Connections["main"].Database; got != "maindb" {
			t.Fatalf("main Database = %q", got)
		}
		if got := cfg.Connections["read"].Database; got != "" {
			t.Fatalf("read Database = %q", got)
		}
		err := env.Err()
		assertErrorContains(t, err, "DB_READ_DATABASE")
		if strings.Contains(err.Error(), "DB_MAIN_DATABASE") {
			t.Fatalf("unexpected main database error: %v", err)
		}
	})

	t.Run("empty connection names fail in Open", func(t *testing.T) {
		for _, list := range []string{"", " , ", "main,", "main,,read"} {
			env := databaseTestEnv(t, map[string]string{
				"DB_CONNECTIONS": list,
				"DB_DRIVER":      "sqlite",
				"DB_DATABASE":    ":memory:",
			})
			cfg := ConfigFromEnv(env)
			if err := env.Err(); err != nil {
				t.Fatalf("list %q env.Err = %v", list, err)
			}
			_, err := Open(t.Context(), cfg, nil)
			assertErrorContains(t, err, "connection name")
		}
	})

	t.Run("duplicate and invalid names fail in Open", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS": "main,MAIN",
			"DB_DRIVER":      "sqlite",
			"DB_DATABASE":    ":memory:",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "main" || len(cfg.Connections) != 1 {
			t.Fatalf("cfg = %+v", cfg)
		}
		_, err := Open(t.Context(), cfg, nil)
		assertErrorContains(t, err, "duplicate connection name", "main")

		env = databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS": "bad-name",
			"DB_DRIVER":      "sqlite",
			"DB_DATABASE":    ":memory:",
		})
		cfg = ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		_, err = Open(t.Context(), cfg, nil)
		assertErrorContains(t, err, "invalid connection name", "bad-name")
	})
}
