package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gomysql "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError + 100}))
}

func TestDSN(t *testing.T) {
	loc, err := loadTimezone("Asia/Shanghai")
	if err != nil {
		t.Fatalf("loadTimezone: %v", err)
	}

	t.Run("mysql", func(t *testing.T) {
		cfg := ConnectionConfig{
			Driver:   "mysql",
			Host:     "db.example",
			Port:     3307,
			User:     "root",
			Password: "p@ss:w/rd?#&",
			Database: "app_db",
			Charset:  "utf8mb4",
		}
		dsn, err := buildDSN("mysql", cfg, loc)
		if err != nil {
			t.Fatalf("buildDSN: %v", err)
		}
		parsed, err := gomysql.ParseDSN(dsn)
		if err != nil {
			t.Fatalf("ParseDSN(%q): %v", dsn, err)
		}
		if parsed.User != cfg.User || parsed.Passwd != cfg.Password {
			t.Fatalf("credentials = %q/%q", parsed.User, parsed.Passwd)
		}
		if parsed.Net != "tcp" || parsed.Addr != "db.example:3307" || parsed.DBName != cfg.Database {
			t.Fatalf("parsed = %+v", parsed)
		}
		if !parsed.ParseTime || parsed.Loc == nil || parsed.Loc.String() != loc.String() {
			t.Fatalf("parseTime/loc = %v/%v", parsed.ParseTime, parsed.Loc)
		}
		if parsed.Params["charset"] != "utf8mb4" {
			t.Fatalf("charset = %q", parsed.Params["charset"])
		}
	})

	t.Run("mysql escapes database and defaults charset", func(t *testing.T) {
		cfg := ConnectionConfig{
			Driver:   "mysql",
			Host:     "127.0.0.1",
			Port:     3306,
			User:     "root",
			Database: "app db/name",
		}
		dsn, err := buildDSN("mysql", cfg, loc)
		if err != nil {
			t.Fatalf("buildDSN: %v", err)
		}
		if !strings.Contains(dsn, "app%20db%2Fname") {
			t.Fatalf("database not escaped: %q", dsn)
		}
		parsed, err := gomysql.ParseDSN(dsn)
		if err != nil {
			t.Fatalf("ParseDSN: %v", err)
		}
		if parsed.DBName != cfg.Database {
			t.Fatalf("DBName = %q", parsed.DBName)
		}
		if parsed.Params["charset"] != "utf8mb4" {
			t.Fatalf("charset = %q", parsed.Params["charset"])
		}
	})

	t.Run("postgres", func(t *testing.T) {
		cfg := ConnectionConfig{
			Driver:   "postgres",
			Host:     "::1",
			Port:     5432,
			User:     "us@er",
			Password: "p@ss:w/rd?#%",
			Database: "app db",
			SSLMode:  "require",
		}
		dsn, err := buildDSN("postgres", cfg, loc)
		if err != nil {
			t.Fatalf("buildDSN: %v", err)
		}
		if strings.Contains(dsn, cfg.Password) {
			t.Fatalf("raw password leaked into DSN: %q", dsn)
		}
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatalf("url.Parse: %v", err)
		}
		if u.Scheme != "postgres" || u.Hostname() != "::1" || u.Port() != "5432" {
			t.Fatalf("url = %s", dsn)
		}
		if u.User == nil || u.User.Username() != cfg.User {
			t.Fatalf("user = %v", u.User)
		}
		if password, ok := u.User.Password(); !ok || password != cfg.Password {
			t.Fatalf("password = %q, ok=%v", password, ok)
		}
		if u.Path != "/app db" {
			t.Fatalf("path = %q", u.Path)
		}
		if got := u.Query().Get("sslmode"); got != "require" {
			t.Fatalf("sslmode = %q", got)
		}

		cfg.Password = ""
		cfg.SSLMode = ""
		dsn, err = buildDSN("postgres", cfg, loc)
		if err != nil {
			t.Fatalf("buildDSN: %v", err)
		}
		u, err = url.Parse(dsn)
		if err != nil {
			t.Fatalf("url.Parse: %v", err)
		}
		if _, hasPassword := u.User.Password(); hasPassword {
			t.Fatalf("empty password should be omitted: %s", dsn)
		}
		if got := u.Query().Get("sslmode"); got != "disable" {
			t.Fatalf("default sslmode = %q", got)
		}
	})

	t.Run("sqlite", func(t *testing.T) {
		for _, database := range []string{"storage/database.sqlite", ":memory:", "file:test.db?mode=memory&cache=shared"} {
			cfg := ConnectionConfig{Driver: "sqlite", Database: database}
			dsn, err := buildDSN("sqlite", cfg, loc)
			if err != nil {
				t.Fatalf("buildDSN(%q): %v", database, err)
			}
			if dsn != database {
				t.Fatalf("sqlite DSN = %q, want %q", dsn, database)
			}
		}
	})

	t.Run("unknown driver error does not leak password", func(t *testing.T) {
		cfg := ConnectionConfig{Driver: "oracle", Password: "TopSecretPw9"}
		_, err := buildDSN("oracle", cfg, loc)
		if err == nil {
			t.Fatal("expected error")
		}
		if strings.Contains(err.Error(), cfg.Password) {
			t.Fatalf("password leaked: %v", err)
		}
	})
}

func TestManager(t *testing.T) {
	t.Run("single connection and idempotent close", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": ":memory:",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}

		mgr, err := Open(t.Context(), cfg, discardLogger())
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if mgr.Default() == nil {
			t.Fatal("default connection is nil")
		}
		if mgr.DefaultName() != "default" {
			t.Fatalf("DefaultName = %q", mgr.DefaultName())
		}
		if names := mgr.Names(); len(names) != 1 || names[0] != "default" {
			t.Fatalf("Names = %v", names)
		}
		empty, err := mgr.DB("")
		if err != nil || empty != mgr.Default() {
			t.Fatalf("DB(\"\") = %v, %v", empty, err)
		}
		named, err := mgr.DB("default")
		if err != nil || named != mgr.Default() {
			t.Fatalf("DB(\"default\") = %v, %v", named, err)
		}
		if _, err := mgr.DB("missing"); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatalf("DB(\"missing\") error = %v", err)
		}

		var one int
		if err := mgr.Default().Raw("SELECT 1").Scan(&one).Error; err != nil {
			t.Fatalf("query: %v", err)
		}
		if one != 1 {
			t.Fatalf("SELECT 1 = %d", one)
		}

		if err := mgr.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		if err := mgr.Default().Raw("SELECT 1").Scan(&one).Error; err == nil {
			t.Fatal("query after Close should fail")
		}
	})

	t.Run("multiple connections sorted names and default", func(t *testing.T) {
		dir := t.TempDir()
		zetaPath := filepath.Join(dir, "zeta.sqlite")
		alphaPath := filepath.Join(dir, "alpha.sqlite")
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS":    "zeta,alpha",
			"DB_DRIVER":         "sqlite",
			"DB_ZETA_DATABASE":  zetaPath,
			"DB_ALPHA_DATABASE": alphaPath,
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}

		mgr, err := Open(t.Context(), cfg, nil)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if names := mgr.Names(); len(names) != 2 || names[0] != "alpha" || names[1] != "zeta" {
			t.Fatalf("Names = %v", names)
		}
		if mgr.DefaultName() != "zeta" {
			t.Fatalf("DefaultName = %q", mgr.DefaultName())
		}
		zeta, err := mgr.DB("zeta")
		if err != nil {
			t.Fatalf("DB(\"zeta\"): %v", err)
		}
		alpha, err := mgr.DB("alpha")
		if err != nil {
			t.Fatalf("DB(\"alpha\"): %v", err)
		}
		if mgr.Default() != zeta {
			t.Fatal("Default should return first DB_CONNECTIONS entry")
		}
		if empty, err := mgr.DB(""); err != nil || empty != zeta {
			t.Fatalf("DB(\"\") = %v, %v", empty, err)
		}
		for name, db := range map[string]*gorm.DB{"alpha": alpha, "zeta": zeta} {
			var one int
			if err := db.Raw("SELECT 1").Scan(&one).Error; err != nil {
				t.Fatalf("%s query: %v", name, err)
			}
			if one != 1 {
				t.Fatalf("%s SELECT 1 = %d", name, one)
			}
		}
		for _, path := range []string{alphaPath, zetaPath} {
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("stat %s: %v", path, err)
			}
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		var one int
		if err := alpha.Raw("SELECT 1").Scan(&one).Error; err == nil {
			t.Fatal("alpha query after Close should fail")
		}
		if err := zeta.Raw("SELECT 1").Scan(&one).Error; err == nil {
			t.Fatal("zeta query after Close should fail")
		}
	})

	t.Run("close joins multiple errors", func(t *testing.T) {
		name := fmt.Sprintf("database_close_error_%d", closeErrorDriverSeq.Add(1))
		sentinel := errors.New("close failure")
		sql.Register(name, closeErrorDriver{err: sentinel})

		dbA, err := sql.Open(name, "")
		if err != nil {
			t.Fatalf("sql.Open a: %v", err)
		}
		dbB, err := sql.Open(name, "")
		if err != nil {
			t.Fatalf("sql.Open b: %v", err)
		}
		if err := dbA.Ping(); err != nil {
			t.Fatalf("ping a: %v", err)
		}
		if err := dbB.Ping(); err != nil {
			t.Fatalf("ping b: %v", err)
		}

		mgr := &Manager{
			gormDBs:     map[string]*gorm.DB{},
			sqlDBs:      map[string]*sql.DB{"a": dbA, "b": dbB},
			defaultName: "a",
			names:       []string{"a", "b"},
		}
		err = mgr.Close()
		if err == nil {
			t.Fatal("Close should return joined errors")
		}
		if !errors.Is(err, sentinel) {
			t.Fatalf("Close error does not wrap sentinel: %v", err)
		}
		for _, part := range []string{`"a"`, `"b"`, "close failure"} {
			if !strings.Contains(err.Error(), part) {
				t.Fatalf("Close error %q missing %q", err, part)
			}
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("second Close = %v", err)
		}
	})
}

func TestManagerFailures(t *testing.T) {
	sqliteConn := ConnectionConfig{
		Driver:          "sqlite",
		Database:        ":memory:",
		MaxOpenConns:    25,
		MaxIdleConns:    5,
		ConnMaxLifetime: 30 * time.Minute,
		SlowThreshold:   200 * time.Millisecond,
	}

	t.Run("empty connection table", func(t *testing.T) {
		_, err := Open(t.Context(), Config{Default: "default", Timezone: "Asia/Shanghai"}, nil)
		assertErrorContains(t, err, "no connections")
	})

	t.Run("invalid default connection", func(t *testing.T) {
		cfg := Config{
			Default:     "missing",
			Connections: map[string]ConnectionConfig{"main": sqliteConn},
			Timezone:    "Asia/Shanghai",
		}
		_, err := Open(t.Context(), cfg, nil)
		assertErrorContains(t, err, "default connection", "missing")

		cfg.Default = ""
		_, err = Open(t.Context(), cfg, nil)
		assertErrorContains(t, err, "default connection")
	})

	t.Run("invalid connection names", func(t *testing.T) {
		for _, name := range []string{"", "Bad", "bad-name", "bad name"} {
			cfg := Config{
				Default:     "placeholder",
				Connections: map[string]ConnectionConfig{name: sqliteConn},
				Timezone:    "Asia/Shanghai",
			}
			if name != "" {
				cfg.Default = name
			}
			_, err := Open(t.Context(), cfg, nil)
			assertErrorContains(t, err, "connection name")
		}
	})

	t.Run("multi connection failure closes opened connections", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS":    "a_ok,z_bad",
			"DB_A_OK_DRIVER":    "sqlite",
			"DB_A_OK_DATABASE":  ":memory:",
			"DB_Z_BAD_DRIVER":   "sqlite",
			"DB_Z_BAD_DATABASE": t.TempDir(),
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		mgr, err := Open(t.Context(), cfg, nil)
		if mgr != nil {
			t.Fatal("manager should be nil on failure")
		}
		if err == nil || !strings.Contains(err.Error(), "z_bad") {
			t.Fatalf("Open error = %v, want z_bad failure", err)
		}
	})

	t.Run("postgres parse errors redact DSN", func(t *testing.T) {
		p := plannedConnection{
			name:   "default",
			driver: "postgres",
			cfg:    ConnectionConfig{Password: "TopSecretPw9"},
		}
		dsn := "postgres://postgres:TopSecretPw9@127.0.0.1:5432/appdb?sslmode=bogus&timezone=Asia/Shanghai"
		cause := errors.New("cannot parse `postgres://postgres:xxxxx@127.0.0.1:5432/appdb?sslmode=bogus&timezone=Asia/Shanghai`: sslmode is invalid")
		err := connectionError(p, dsn, "open", cause)
		assertErrorContains(t, err, "default", "open failed")
		for _, leaked := range []string{"postgres://", "xxxxx", "TopSecretPw9", "sslmode="} {
			if strings.Contains(err.Error(), leaked) {
				t.Fatalf("error leaked %q: %v", leaked, err)
			}
		}
	})

	t.Run("sqlite open failure", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": t.TempDir(),
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		_, err := Open(t.Context(), cfg, nil)
		assertErrorContains(t, err, "default")
	})
}

func TestOpenDoesNotConnect(t *testing.T) {
	for _, driver := range []string{"mysql", "postgres"} {
		t.Run(driver+" opens lazily and fails on first query", func(t *testing.T) {
			cfg := Config{
				Default:  "remote",
				Timezone: "Asia/Shanghai",
				Connections: map[string]ConnectionConfig{
					"sqlite_ok": {
						Driver:          "sqlite",
						Database:        ":memory:",
						MaxOpenConns:    25,
						MaxIdleConns:    5,
						ConnMaxLifetime: 30 * time.Minute,
						SlowThreshold:   200 * time.Millisecond,
					},
					"remote": {
						Driver:          driver,
						Host:            "127.0.0.1",
						Port:            1,
						User:            "app",
						Password:        "TopSecretPw9",
						Database:        "appdb",
						SSLMode:         "disable",
						MaxOpenConns:    25,
						MaxIdleConns:    5,
						ConnMaxLifetime: 30 * time.Minute,
						SlowThreshold:   200 * time.Millisecond,
					},
				},
			}

			mgr, err := Open(t.Context(), cfg, nil)
			if err != nil {
				t.Fatalf("Open %s = %v, want lazy manager", driver, err)
			}
			if mgr.DefaultName() != "remote" {
				t.Fatalf("DefaultName = %q", mgr.DefaultName())
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			remote, err := mgr.DB("remote")
			if err != nil {
				t.Fatalf("DB(remote) = %v", err)
			}
			var one int
			if err := remote.WithContext(ctx).Raw("SELECT 1").Scan(&one).Error; err == nil {
				t.Fatalf("first %s query succeeded without a server", driver)
			}
			if err := mgr.Close(); err != nil {
				t.Fatalf("Close = %v", err)
			}
		})
	}
}

func TestOpenValidation(t *testing.T) {
	secret := "TopSecretPw9"
	validMySQL := ConnectionConfig{
		Driver:          "mysql",
		Host:            "127.0.0.1",
		Port:            3306,
		User:            "root",
		Password:        secret,
		Database:        "app",
		Charset:         "utf8mb4",
		MaxOpenConns:    25,
		MaxIdleConns:    5,
		ConnMaxLifetime: 30 * time.Minute,
		SlowThreshold:   200 * time.Millisecond,
	}
	validPostgres := ConnectionConfig{
		Driver:          "postgres",
		Host:            "127.0.0.1",
		Port:            5432,
		User:            "postgres",
		Password:        secret,
		Database:        "app",
		SSLMode:         "disable",
		MaxOpenConns:    25,
		MaxIdleConns:    5,
		ConnMaxLifetime: 30 * time.Minute,
		SlowThreshold:   200 * time.Millisecond,
	}
	validSQLite := ConnectionConfig{
		Driver:          "sqlite",
		Password:        secret,
		Database:        ":memory:",
		MaxOpenConns:    25,
		MaxIdleConns:    5,
		ConnMaxLifetime: 30 * time.Minute,
		SlowThreshold:   200 * time.Millisecond,
	}
	configWith := func(conn ConnectionConfig) Config {
		return Config{
			Default:     "default",
			Connections: map[string]ConnectionConfig{"default": conn},
			Timezone:    "Asia/Shanghai",
		}
	}

	cases := []struct {
		name string
		conn func() ConnectionConfig
		want string
	}{
		{
			name: "invalid driver",
			conn: func() ConnectionConfig {
				c := validMySQL
				c.Driver = "oracle"
				return c
			},
			want: "unsupported driver",
		},
		{
			name: "mysql port zero",
			conn: func() ConnectionConfig {
				c := validMySQL
				c.Port = 0
				return c
			},
			want: "port",
		},
		{
			name: "mysql port too large",
			conn: func() ConnectionConfig {
				c := validMySQL
				c.Port = 65536
				return c
			},
			want: "port",
		},
		{
			name: "mysql empty host",
			conn: func() ConnectionConfig {
				c := validMySQL
				c.Host = ""
				return c
			},
			want: "host",
		},
		{
			name: "mysql empty user",
			conn: func() ConnectionConfig {
				c := validMySQL
				c.User = ""
				return c
			},
			want: "user",
		},
		{
			name: "mysql empty database",
			conn: func() ConnectionConfig {
				c := validMySQL
				c.Database = ""
				return c
			},
			want: "database",
		},
		{
			name: "postgres port zero",
			conn: func() ConnectionConfig {
				c := validPostgres
				c.Port = 0
				return c
			},
			want: "port",
		},
		{
			name: "postgres port too large",
			conn: func() ConnectionConfig {
				c := validPostgres
				c.Port = 70000
				return c
			},
			want: "port",
		},
		{
			name: "postgres invalid sslmode",
			conn: func() ConnectionConfig {
				c := validPostgres
				c.SSLMode = "bogus"
				return c
			},
			want: "sslmode",
		},
		{
			name: "postgres empty host",
			conn: func() ConnectionConfig {
				c := validPostgres
				c.Host = ""
				return c
			},
			want: "host",
		},
		{
			name: "postgres empty user",
			conn: func() ConnectionConfig {
				c := validPostgres
				c.User = ""
				return c
			},
			want: "user",
		},
		{
			name: "postgres empty database",
			conn: func() ConnectionConfig {
				c := validPostgres
				c.Database = ""
				return c
			},
			want: "database",
		},
		{
			name: "sqlite empty database",
			conn: func() ConnectionConfig {
				c := validSQLite
				c.Database = ""
				return c
			},
			want: "database",
		},
		{
			name: "negative max open conns",
			conn: func() ConnectionConfig {
				c := validSQLite
				c.MaxOpenConns = -1
				return c
			},
			want: "max open conns",
		},
		{
			name: "negative max idle conns",
			conn: func() ConnectionConfig {
				c := validSQLite
				c.MaxIdleConns = -1
				return c
			},
			want: "max idle conns",
		},
		{
			name: "negative conn max lifetime",
			conn: func() ConnectionConfig {
				c := validSQLite
				c.ConnMaxLifetime = -time.Second
				return c
			},
			want: "conn max lifetime",
		},
		{
			name: "negative slow threshold",
			conn: func() ConnectionConfig {
				c := validSQLite
				c.SlowThreshold = -time.Millisecond
				return c
			},
			want: "slow threshold",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Open(t.Context(), configWith(tc.conn()), nil)
			assertErrorContains(t, err, "default", tc.want)
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaked password: %v", err)
			}
		})
	}

	t.Run("invalid timezone", func(t *testing.T) {
		cfg := configWith(validSQLite)
		cfg.Timezone = "No/Such_Zone"
		_, err := Open(t.Context(), cfg, nil)
		assertErrorContains(t, err, "invalid timezone")
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked password: %v", err)
		}
	})

	t.Run("PRC and empty timezone are accepted", func(t *testing.T) {
		for _, tz := range []string{"PRC", ""} {
			cfg := configWith(validSQLite)
			cfg.Timezone = tz
			mgr, err := Open(t.Context(), cfg, nil)
			if err != nil {
				t.Fatalf("Timezone %q: %v", tz, err)
			}
			if err := mgr.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		}
	})

	t.Run("driver name is case insensitive", func(t *testing.T) {
		c := validSQLite
		c.Driver = "SQLite"
		mgr, err := Open(t.Context(), configWith(c), nil)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

func TestOpenSQLite(t *testing.T) {
	t.Run("creates parent directories and persists", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "nested", "data", "app.sqlite")
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":            "sqlite",
			"DB_DATABASE":          dbPath,
			"DB_MAX_OPEN_CONNS":    "7",
			"DB_MAX_IDLE_CONNS":    "3",
			"DB_CONN_MAX_LIFETIME": "1m",
			"DB_SLOW_THRESHOLD":    "150ms",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}

		mgr, err := Open(t.Context(), cfg, nil)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := os.Stat(dbPath); err != nil {
			t.Fatalf("stat db: %v", err)
		}
		if got := mgr.Default().Dialector.Name(); got != "sqlite" {
			t.Fatalf("Dialector.Name = %q", got)
		}
		sqlDB, err := mgr.Default().DB()
		if err != nil {
			t.Fatalf("DB(): %v", err)
		}
		if got := sqlDB.Stats().MaxOpenConnections; got != 7 {
			t.Fatalf("MaxOpenConnections = %d", got)
		}
		var one int
		if err := mgr.Default().Raw("SELECT 1").Scan(&one).Error; err != nil {
			t.Fatalf("query: %v", err)
		}
		if one != 1 {
			t.Fatalf("SELECT 1 = %d", one)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}

		reopened, err := Open(t.Context(), cfg, nil)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		if err := reopened.Close(); err != nil {
			t.Fatalf("reopen Close: %v", err)
		}
	})

	t.Run("file URI", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "uri.sqlite")
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": "file:" + filepath.ToSlash(path) + "?mode=rwc",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		mgr, err := Open(t.Context(), cfg, nil)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		var one int
		if err := mgr.Default().Raw("SELECT 1").Scan(&one).Error; err != nil {
			t.Fatalf("query: %v", err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("stat uri db: %v", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("memory forces single connection and shares schema", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":         "sqlite",
			"DB_DATABASE":       ":memory:",
			"DB_MAX_OPEN_CONNS": "20",
			"DB_MAX_IDLE_CONNS": "15",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		mgr, err := Open(t.Context(), cfg, nil)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer func() {
			if err := mgr.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		}()
		sqlDB, err := mgr.Default().DB()
		if err != nil {
			t.Fatalf("DB(): %v", err)
		}
		if got := sqlDB.Stats().MaxOpenConnections; got != 1 {
			t.Fatalf("MaxOpenConnections = %d, want 1", got)
		}
		db := mgr.Default()
		if err := db.Exec("CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
		if err := db.Exec("INSERT INTO items (id, name) VALUES (1, 'a')").Error; err != nil {
			t.Fatalf("insert: %v", err)
		}

		const workers = 16
		var wg sync.WaitGroup
		errCh := make(chan error, workers)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var count int64
				if err := db.Raw("SELECT COUNT(*) FROM items").Scan(&count).Error; err != nil {
					errCh <- err
					return
				}
				if count != 1 {
					errCh <- fmt.Errorf("count = %d", count)
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent query: %v", err)
		}
	})

	t.Run("multiple sqlite connections", func(t *testing.T) {
		dir := t.TempDir()
		mainPath := filepath.Join(dir, "main.sqlite")
		readPath := filepath.Join(dir, "read.sqlite")
		env := databaseTestEnv(t, map[string]string{
			"DB_CONNECTIONS":   "main,read",
			"DB_DRIVER":        "sqlite",
			"DB_DATABASE":      mainPath,
			"DB_READ_DATABASE": readPath,
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		mgr, err := Open(t.Context(), cfg, nil)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if names := mgr.Names(); len(names) != 2 || names[0] != "main" || names[1] != "read" {
			t.Fatalf("Names = %v", names)
		}
		for _, name := range []string{"main", "read"} {
			db, err := mgr.DB(name)
			if err != nil {
				t.Fatalf("DB(%q): %v", name, err)
			}
			var one int
			if err := db.Raw("SELECT 1").Scan(&one).Error; err != nil {
				t.Fatalf("%s query: %v", name, err)
			}
		}
		for _, path := range []string{mainPath, readPath} {
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("stat %s: %v", path, err)
			}
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

var closeErrorDriverSeq atomic.Int64

type closeErrorDriver struct {
	err error
}

func (d closeErrorDriver) Open(string) (driver.Conn, error) {
	return closeErrorConn{err: d.err}, nil
}

type closeErrorConn struct {
	err error
}

func (c closeErrorConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("not implemented")
}

func (c closeErrorConn) Close() error { return c.err }

func (c closeErrorConn) Begin() (driver.Tx, error) {
	return nil, errors.New("not implemented")
}
