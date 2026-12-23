package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/redis"
)

var sessionEnvKeys = []string{
	"SESSION_DRIVER",
	"SESSION_LIFETIME",
	"SESSION_COOKIE",
	"SESSION_DB_CONNECTION",
	"SESSION_DB_TABLE",
	"SESSION_REDIS_CONNECTION",
}

func sessionTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	for _, key := range sessionEnvKeys {
		old, had := os.LookupEnv(key)
		if had {
			t.Cleanup(func() { _ = os.Setenv(key, old) })
		} else {
			t.Cleanup(func() { _ = os.Unsetenv(key) })
		}
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
	for key, value := range values {
		if err := os.Setenv(key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	return config.NewEnv(filepath.Join(t.TempDir(), "missing.env"))
}

func validTestConfig() Config {
	return Config{
		Driver:   driverMemory,
		Lifetime: 2 * time.Hour,
		Cookie:   defaultCookie,
		DBTable:  defaultDBTable,
	}
}

func testJar(t *testing.T) *cookie.Jar {
	t.Helper()
	jar, err := cookie.New(cookie.Config{})
	if err != nil {
		t.Fatalf("cookie.New: %v", err)
	}
	return jar
}

func testManager(t *testing.T) *Manager {
	t.Helper()
	mgr, err := New(NewMemoryStore(), testJar(t), validTestConfig(), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return mgr
}

type stubStore struct {
	loadCalls   int
	saveCalls   int
	deleteCalls int
}

func (s *stubStore) Load(context.Context, string) ([]byte, bool, error) {
	s.loadCalls++
	return nil, false, nil
}

func (s *stubStore) Save(context.Context, string, []byte, time.Duration) error {
	s.saveCalls++
	return nil
}

func (s *stubStore) Delete(context.Context, string) error {
	s.deleteCalls++
	return nil
}

func TestConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		env := sessionTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Driver != driverDatabase || cfg.Lifetime != 2*time.Hour ||
			cfg.Cookie != "session" || cfg.DBTable != "sessions" ||
			cfg.DBConnection != "" || cfg.RedisConnection != "" {
			t.Fatalf("unexpected defaults: %+v", cfg)
		}
	})

	t.Run("all keys", func(t *testing.T) {
		env := sessionTestEnv(t, map[string]string{
			"SESSION_DRIVER":           "  REDIS ",
			"SESSION_LIFETIME":         "30m",
			"SESSION_COOKIE":           "my_sess-1",
			"SESSION_DB_CONNECTION":    "replica",
			"SESSION_DB_TABLE":         "user_sessions",
			"SESSION_REDIS_CONNECTION": "cache",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Driver != driverRedis || cfg.Lifetime != 30*time.Minute ||
			cfg.Cookie != "my_sess-1" || cfg.DBConnection != "replica" ||
			cfg.DBTable != "user_sessions" || cfg.RedisConnection != "cache" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})

	t.Run("driver normalization", func(t *testing.T) {
		for raw, want := range map[string]string{
			"MEMORY":   driverMemory,
			"Database": driverDatabase,
			"redis":    driverRedis,
		} {
			env := sessionTestEnv(t, map[string]string{"SESSION_DRIVER": raw})
			cfg := ConfigFromEnv(env)
			if err := env.Err(); err != nil {
				t.Fatalf("%q: unexpected error: %v", raw, err)
			}
			if cfg.Driver != want {
				t.Fatalf("%q: got %q, want %q", raw, cfg.Driver, want)
			}
		}
	})

	t.Run("invalid driver falls back", func(t *testing.T) {
		for _, raw := range []string{"file", "", "postgres"} {
			env := sessionTestEnv(t, map[string]string{"SESSION_DRIVER": raw})
			cfg := ConfigFromEnv(env)
			err := env.Err()
			if err == nil || !strings.Contains(err.Error(), "SESSION_DRIVER") {
				t.Fatalf("%q: expected SESSION_DRIVER error, got %v", raw, err)
			}
			if raw != "" && strings.Contains(err.Error(), raw) {
				t.Fatalf("%q: error leaks value: %v", raw, err)
			}
			if cfg.Driver != driverDatabase {
				t.Fatalf("%q: expected fallback database, got %q", raw, cfg.Driver)
			}
		}
	})

	t.Run("invalid and non-positive lifetime fall back", func(t *testing.T) {
		for _, raw := range []string{"soon", "", "0s", "-5m"} {
			env := sessionTestEnv(t, map[string]string{"SESSION_LIFETIME": raw})
			cfg := ConfigFromEnv(env)
			err := env.Err()
			if err == nil || !strings.Contains(err.Error(), "SESSION_LIFETIME") {
				t.Fatalf("%q: expected SESSION_LIFETIME error, got %v", raw, err)
			}
			if cfg.Lifetime != defaultLifetime {
				t.Fatalf("%q: expected fallback %v, got %v", raw, defaultLifetime, cfg.Lifetime)
			}
		}
	})

	t.Run("invalid cookie name falls back", func(t *testing.T) {
		for _, raw := range []string{"bad name", "bad;name", ""} {
			env := sessionTestEnv(t, map[string]string{"SESSION_COOKIE": raw})
			cfg := ConfigFromEnv(env)
			err := env.Err()
			if err == nil || !strings.Contains(err.Error(), "SESSION_COOKIE") {
				t.Fatalf("%q: expected SESSION_COOKIE error, got %v", raw, err)
			}
			if raw != "" && strings.Contains(err.Error(), raw) {
				t.Fatalf("%q: error leaks value: %v", raw, err)
			}
			if cfg.Cookie != defaultCookie {
				t.Fatalf("%q: expected fallback %q, got %q", raw, defaultCookie, cfg.Cookie)
			}
		}
	})

	t.Run("invalid table name falls back", func(t *testing.T) {
		for _, raw := range []string{"1bad", "bad-name", "drop table", ""} {
			env := sessionTestEnv(t, map[string]string{"SESSION_DB_TABLE": raw})
			cfg := ConfigFromEnv(env)
			err := env.Err()
			if err == nil || !strings.Contains(err.Error(), "SESSION_DB_TABLE") {
				t.Fatalf("%q: expected SESSION_DB_TABLE error, got %v", raw, err)
			}
			if raw != "" && strings.Contains(err.Error(), raw) {
				t.Fatalf("%q: error leaks value: %v", raw, err)
			}
			if cfg.DBTable != defaultDBTable {
				t.Fatalf("%q: expected fallback %q, got %q", raw, defaultDBTable, cfg.DBTable)
			}
		}
	})

	t.Run("valid edge names", func(t *testing.T) {
		env := sessionTestEnv(t, map[string]string{
			"SESSION_COOKIE":   "A-z_0",
			"SESSION_DB_TABLE": "_sessions2",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Cookie != "A-z_0" || cfg.DBTable != "_sessions2" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})
}

func TestNew(t *testing.T) {
	t.Run("new with memory store", func(t *testing.T) {
		store := NewMemoryStore()
		jar := testJar(t)
		cfg := validTestConfig()
		mgr, err := New(store, jar, cfg, nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if mgr.cfg != cfg || mgr.store != store || mgr.jar != jar || mgr.logger == nil {
			t.Fatalf("unexpected manager: %+v", mgr)
		}
	})

	t.Run("new normalizes driver case", func(t *testing.T) {
		cfg := validTestConfig()
		cfg.Driver = "MEMORY"
		mgr, err := New(NewMemoryStore(), testJar(t), cfg, nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if mgr.cfg.Driver != driverMemory {
			t.Fatalf("got driver %q", mgr.cfg.Driver)
		}
	})

	t.Run("new with explicit custom store", func(t *testing.T) {
		store := &stubStore{}
		mgr, err := New(store, testJar(t), validTestConfig(), nil)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if mgr.store != store {
			t.Fatalf("manager did not keep explicit store")
		}
	})

	t.Run("new validation", func(t *testing.T) {
		jar := testJar(t)

		if _, err := New(nil, jar, validTestConfig(), nil); err == nil {
			t.Fatal("expected nil store error")
		}
		if _, err := New(NewMemoryStore(), nil, validTestConfig(), nil); err == nil {
			t.Fatal("expected nil jar error")
		}

		cfg := validTestConfig()
		cfg.Lifetime = 0
		if _, err := New(NewMemoryStore(), jar, cfg, nil); err == nil {
			t.Fatal("expected lifetime error")
		}
		cfg.Lifetime = -time.Second
		if _, err := New(NewMemoryStore(), jar, cfg, nil); err == nil {
			t.Fatal("expected negative lifetime error")
		}

		cfg = validTestConfig()
		cfg.Cookie = "bad name"
		if _, err := New(NewMemoryStore(), jar, cfg, nil); err == nil {
			t.Fatal("expected cookie name error")
		}
		cfg.Cookie = ""
		if _, err := New(NewMemoryStore(), jar, cfg, nil); err == nil {
			t.Fatal("expected empty cookie name error")
		}

		cfg = validTestConfig()
		cfg.DBTable = "1bad"
		if _, err := New(NewMemoryStore(), jar, cfg, nil); err == nil {
			t.Fatal("expected table name error")
		}
		cfg.DBTable = ""
		if _, err := New(NewMemoryStore(), jar, cfg, nil); err == nil {
			t.Fatal("expected empty table name error")
		}

		for _, driver := range []string{"", "file", "unknown"} {
			cfg = validTestConfig()
			cfg.Driver = driver
			if _, err := New(NewMemoryStore(), jar, cfg, nil); err == nil {
				t.Fatalf("driver %q: expected unknown driver error", driver)
			}
		}
	})

	t.Run("open memory", func(t *testing.T) {
		jar := testJar(t)
		cfg := validTestConfig()
		mgr, err := Open(cfg, Dependencies{Cookie: jar})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if mgr.cfg != cfg || mgr.jar != jar {
			t.Fatalf("unexpected manager: %+v", mgr)
		}
		if _, ok := mgr.store.(*MemoryStore); !ok {
			t.Fatalf("expected MemoryStore, got %T", mgr.store)
		}
	})

	t.Run("open validation", func(t *testing.T) {
		jar := testJar(t)
		cfg := validTestConfig()

		if _, err := Open(cfg, Dependencies{}); err == nil {
			t.Fatal("expected nil jar error")
		}

		bad := cfg
		bad.Lifetime = 0
		if _, err := Open(bad, Dependencies{Cookie: jar}); err == nil {
			t.Fatal("expected lifetime error")
		}
		bad = cfg
		bad.Cookie = "bad name"
		if _, err := Open(bad, Dependencies{Cookie: jar}); err == nil {
			t.Fatal("expected cookie name error")
		}
		bad = cfg
		bad.DBTable = "bad-name"
		if _, err := Open(bad, Dependencies{Cookie: jar}); err == nil {
			t.Fatal("expected table name error")
		}
		bad = cfg
		bad.Driver = "unknown"
		if _, err := Open(bad, Dependencies{Cookie: jar}); err == nil {
			t.Fatal("expected unknown driver error")
		}
	})

	t.Run("open database dependencies", func(t *testing.T) {
		jar := testJar(t)
		cfg := validTestConfig()
		cfg.Driver = driverDatabase

		if _, err := Open(cfg, Dependencies{Cookie: jar}); err == nil {
			t.Fatal("expected missing database manager error")
		}

		dbMgr, err := database.Open(context.Background(), database.Config{
			Default: "default",
			Connections: map[string]database.ConnectionConfig{
				"default": {
					Driver:   "sqlite",
					Database: filepath.Join(t.TempDir(), "session.db"),
				},
			},
		}, nil)
		if err != nil {
			t.Fatalf("database.Open: %v", err)
		}
		t.Cleanup(func() { _ = dbMgr.Close() })

		badConn := cfg
		badConn.DBConnection = "missing"
		_, err = Open(badConn, Dependencies{Cookie: jar, DB: dbMgr})
		if err == nil || !strings.Contains(err.Error(), "unknown connection") {
			t.Fatalf("expected unknown connection error, got %v", err)
		}

		mgr, err := Open(cfg, Dependencies{Cookie: jar, DB: dbMgr})
		if err != nil {
			t.Fatalf("Open database: %v", err)
		}
		if _, ok := mgr.store.(*DatabaseStore); !ok {
			t.Fatalf("store type = %T, want *DatabaseStore", mgr.store)
		}
	})

	t.Run("open redis dependencies", func(t *testing.T) {
		jar := testJar(t)
		cfg := validTestConfig()
		cfg.Driver = driverRedis

		if _, err := Open(cfg, Dependencies{Cookie: jar}); err == nil {
			t.Fatal("expected missing redis manager error")
		}

		redisMgr, err := redis.Open(context.Background(), redis.Config{
			Default: "default",
			Connections: map[string]redis.ConnectionConfig{
				"default": {
					Mode: "standalone",
					Host: "127.0.0.1",
					Port: 6379,
				},
			},
		}, nil)
		if err != nil {
			t.Fatalf("redis.Open: %v", err)
		}
		t.Cleanup(func() { _ = redisMgr.Close() })

		badConn := cfg
		badConn.RedisConnection = "missing"
		_, err = Open(badConn, Dependencies{Cookie: jar, Redis: redisMgr})
		if err == nil || !strings.Contains(err.Error(), "unknown connection") {
			t.Fatalf("expected unknown connection error, got %v", err)
		}

		mgr, err := Open(cfg, Dependencies{Cookie: jar, Redis: redisMgr})
		if err != nil {
			t.Fatalf("Open redis: %v", err)
		}
		if _, ok := mgr.store.(*RedisStore); !ok {
			t.Fatalf("store type = %T, want *RedisStore", mgr.store)
		}
	})
}
