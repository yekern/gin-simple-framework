package database

import (
	"database/sql"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	gomysql "github.com/go-sql-driver/mysql"
)

func TestTimezone(t *testing.T) {
	t.Run("PRC normalizes to Asia/Shanghai and sets NowFunc", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  ":memory:",
			"APP_TIMEZONE": "PRC",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Timezone != "Asia/Shanghai" {
			t.Fatalf("Timezone = %q", cfg.Timezone)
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
		now := mgr.Default().Config.NowFunc()
		if now.Location().String() != "Asia/Shanghai" {
			t.Fatalf("NowFunc location = %q", now.Location())
		}
		if _, offset := now.Zone(); offset != 8*3600 {
			t.Fatalf("offset = %d", offset)
		}
		if delta := time.Since(now); delta < -time.Minute || delta > time.Minute {
			t.Fatalf("NowFunc not near current time: %v", delta)
		}
	})

	t.Run("NowFunc uses configured timezone", func(t *testing.T) {
		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  ":memory:",
			"APP_TIMEZONE": "Asia/Tokyo",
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
		now := mgr.Default().Config.NowFunc()
		if now.Location().String() != "Asia/Tokyo" {
			t.Fatalf("NowFunc location = %q", now.Location())
		}
		if _, offset := now.Zone(); offset != 9*3600 {
			t.Fatalf("offset = %d", offset)
		}
	})

	t.Run("invalid timezone fails startup", func(t *testing.T) {
		cfg := Config{
			Default: "default",
			Connections: map[string]ConnectionConfig{"default": {
				Driver: "sqlite", Database: ":memory:",
			}},
			Timezone: "Invalid/Zone",
		}
		_, err := Open(t.Context(), cfg, nil)
		assertErrorContains(t, err, "invalid timezone")

		env := databaseTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  ":memory:",
			"APP_TIMEZONE": "Invalid/Zone",
		})
		cfgFromEnv := ConfigFromEnv(env)
		if cfgFromEnv.Timezone != "Asia/Shanghai" {
			t.Fatalf("Timezone fallback = %q", cfgFromEnv.Timezone)
		}
		assertErrorContains(t, env.Err(), "APP_TIMEZONE")
	})

	t.Run("postgres DSN carries timezone", func(t *testing.T) {
		loc, err := loadTimezone("PRC")
		if err != nil {
			t.Fatalf("loadTimezone: %v", err)
		}
		if loc.String() != "Asia/Shanghai" {
			t.Fatalf("loc = %q", loc)
		}
		cfg := ConnectionConfig{
			Driver:   "postgres",
			Host:     "127.0.0.1",
			Port:     5432,
			User:     "postgres",
			Database: "app",
			SSLMode:  "disable",
		}
		dsn, err := buildDSN("postgres", cfg, loc)
		if err != nil {
			t.Fatalf("buildDSN: %v", err)
		}
		if !strings.Contains(dsn, "timezone=Asia/Shanghai") {
			t.Fatalf("DSN missing timezone: %q", dsn)
		}
	})

	t.Run("mysql session timezone value", func(t *testing.T) {
		shanghai, err := loadTimezone("PRC")
		if err != nil {
			t.Fatalf("loadTimezone: %v", err)
		}
		if got := mysqlTimeZoneValue(shanghai, time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)); got != "'+08:00'" {
			t.Fatalf("Asia/Shanghai value = %q", got)
		}
		newYork, err := loadTimezone("America/New_York")
		if err != nil {
			t.Fatalf("loadTimezone: %v", err)
		}
		if got := mysqlTimeZoneValue(newYork, time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)); got != "'-05:00'" {
			t.Fatalf("winter value = %q", got)
		}
		if got := mysqlTimeZoneValue(newYork, time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)); got != "'-04:00'" {
			t.Fatalf("summer value = %q", got)
		}
	})

	t.Run("mysql session timezone is set per physical connection", func(t *testing.T) {
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dsn == "" {
			t.Skip("TEST_MYSQL_DSN not set")
		}
		connCfg, err := connectionConfigFromMySQLDSN(dsn)
		if err != nil {
			t.Fatalf("parse TEST_MYSQL_DSN: %v", err)
		}
		cfg := Config{
			Default:     "default",
			Connections: map[string]ConnectionConfig{"default": connCfg},
			Timezone:    "PRC",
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
		assertMySQLSessionTimeZone(t, mgr.Default(), "+08:00")
	})

	t.Run("postgres session timezone is set per physical connection", func(t *testing.T) {
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN not set")
		}
		connCfg, err := connectionConfigFromPostgresDSN(dsn)
		if err != nil {
			t.Fatalf("parse TEST_POSTGRES_DSN: %v", err)
		}
		cfg := Config{
			Default:     "default",
			Connections: map[string]ConnectionConfig{"default": connCfg},
			Timezone:    "Asia/Shanghai",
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
		assertPostgresSessionTimeZone(t, mgr.Default(), "Asia/Shanghai")
	})
}

func assertMySQLSessionTimeZone(t *testing.T, db interface{ DB() (*sql.DB, error) }, want string) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("DB(): %v", err)
	}
	ctx := t.Context()
	conn1, err := sqlDB.Conn(ctx)
	if err != nil {
		t.Fatalf("conn1: %v", err)
	}
	defer conn1.Close()
	conn2, err := sqlDB.Conn(ctx)
	if err != nil {
		t.Fatalf("conn2: %v", err)
	}
	defer conn2.Close()
	for i, conn := range []*sql.Conn{conn1, conn2} {
		var tz string
		if err := conn.QueryRowContext(ctx, "SELECT @@session.time_zone").Scan(&tz); err != nil {
			t.Fatalf("conn%d query: %v", i+1, err)
		}
		if tz != want {
			t.Fatalf("conn%d time_zone = %q, want %q", i+1, tz, want)
		}
	}
}

func assertPostgresSessionTimeZone(t *testing.T, db interface{ DB() (*sql.DB, error) }, want string) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("DB(): %v", err)
	}
	ctx := t.Context()
	conn1, err := sqlDB.Conn(ctx)
	if err != nil {
		t.Fatalf("conn1: %v", err)
	}
	defer conn1.Close()
	conn2, err := sqlDB.Conn(ctx)
	if err != nil {
		t.Fatalf("conn2: %v", err)
	}
	defer conn2.Close()
	for i, conn := range []*sql.Conn{conn1, conn2} {
		var tz string
		if err := conn.QueryRowContext(ctx, "SHOW timezone").Scan(&tz); err != nil {
			t.Fatalf("conn%d query: %v", i+1, err)
		}
		if tz != want {
			t.Fatalf("conn%d timezone = %q, want %q", i+1, tz, want)
		}
	}
}

func connectionConfigFromMySQLDSN(dsn string) (ConnectionConfig, error) {
	parsed, err := gomysql.ParseDSN(dsn)
	if err != nil {
		return ConnectionConfig{}, err
	}
	host, port := parsed.Addr, 3306
	if h, p, err := net.SplitHostPort(parsed.Addr); err == nil {
		host = h
		if parsedPort, convErr := strconv.Atoi(p); convErr == nil {
			port = parsedPort
		}
	}
	charset := parsed.Params["charset"]
	if charset == "" {
		charset = defaultCharset
	}
	return ConnectionConfig{
		Driver:          "mysql",
		Host:            host,
		Port:            port,
		User:            parsed.User,
		Password:        parsed.Passwd,
		Database:        parsed.DBName,
		Charset:         charset,
		MaxOpenConns:    4,
		MaxIdleConns:    2,
		ConnMaxLifetime: 30 * time.Minute,
		SlowThreshold:   200 * time.Millisecond,
	}, nil
}

func connectionConfigFromPostgresDSN(dsn string) (ConnectionConfig, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return ConnectionConfig{}, err
	}
	port := 5432
	if u.Port() != "" {
		parsedPort, convErr := strconv.Atoi(u.Port())
		if convErr != nil {
			return ConnectionConfig{}, convErr
		}
		port = parsedPort
	}
	var user, password string
	if u.User != nil {
		user = u.User.Username()
		password, _ = u.User.Password()
	}
	sslmode := u.Query().Get("sslmode")
	if sslmode == "" {
		sslmode = defaultSSLMode
	}
	return ConnectionConfig{
		Driver:          "postgres",
		Host:            u.Hostname(),
		Port:            port,
		User:            user,
		Password:        password,
		Database:        strings.TrimPrefix(u.Path, "/"),
		SSLMode:         sslmode,
		MaxOpenConns:    4,
		MaxIdleConns:    2,
		ConnMaxLifetime: 30 * time.Minute,
		SlowThreshold:   200 * time.Millisecond,
	}, nil
}
