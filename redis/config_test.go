package redis

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

func redisTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()

	type savedValue struct {
		value string
		set   bool
	}
	keys := make(map[string]struct{})
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "REDIS_") || strings.HasPrefix(key, "APP_") {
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

func assertNoSecret(t *testing.T, text string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(text, secret) {
			t.Fatalf("text leaked secret %q: %s", secret, text)
		}
	}
}

func defaultConnection() ConnectionConfig {
	return ConnectionConfig{
		Mode:          "standalone",
		Host:          "127.0.0.1",
		Port:          6379,
		DB:            0,
		PoolSize:      10,
		DialTimeout:   5 * time.Second,
		ReadTimeout:   3 * time.Second,
		WriteTimeout:  3 * time.Second,
		SlowThreshold: 50 * time.Millisecond,
	}
}

func TestConfigSingle(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		env := redisTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "default" || cfg.Debug {
			t.Fatalf("cfg = %+v", cfg)
		}
		if len(cfg.Connections) != 1 {
			t.Fatalf("connections = %v", cfg.Connections)
		}
		if got := cfg.Connections["default"]; !reflect.DeepEqual(got, defaultConnection()) {
			t.Fatalf("connection = %+v, want %+v", got, defaultConnection())
		}
	})

	t.Run("explicit values", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_MODE":           " STANDALONE ",
			"REDIS_HOST":           "redis.local",
			"REDIS_PORT":           "6380",
			"REDIS_USERNAME":       "appuser",
			"REDIS_PASSWORD":       "s3cret-pass",
			"REDIS_DB":             "3",
			"REDIS_PREFIX":         "app",
			"REDIS_POOL_SIZE":      "20",
			"REDIS_DIAL_TIMEOUT":   "1s",
			"REDIS_READ_TIMEOUT":   "2s",
			"REDIS_WRITE_TIMEOUT":  "4s",
			"REDIS_SLOW_THRESHOLD": "75ms",
			"APP_DEBUG":            "true",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if !cfg.Debug {
			t.Fatal("Debug = false, want true")
		}
		want := ConnectionConfig{
			Mode:          "standalone",
			Host:          "redis.local",
			Port:          6380,
			Username:      "appuser",
			Password:      "s3cret-pass",
			DB:            3,
			Prefix:        "app",
			PoolSize:      20,
			DialTimeout:   time.Second,
			ReadTimeout:   2 * time.Second,
			WriteTimeout:  4 * time.Second,
			SlowThreshold: 75 * time.Millisecond,
		}
		if got := cfg.Connections["default"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("connection = %+v, want %+v", got, want)
		}
	})

	t.Run("sentinel mode reads addrs and master name", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_MODE":        "sentinel",
			"REDIS_ADDRS":       "10.0.0.1:26379, 10.0.0.2:26379,",
			"REDIS_MASTER_NAME": "mymaster",
			"REDIS_DB":          "2",
			"REDIS_PORT":        "not-an-int",
			"REDIS_HOST":        "ignored.local",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("sentinel must ignore standalone host/port: %v", err)
		}
		conn := cfg.Connections["default"]
		if conn.Mode != "sentinel" || conn.MasterName != "mymaster" || conn.DB != 2 {
			t.Fatalf("connection = %+v", conn)
		}
		if conn.Host != "" || conn.Port != 0 {
			t.Fatalf("sentinel host/port = %q/%d, want zero values", conn.Host, conn.Port)
		}
		wantAddrs := []string{"10.0.0.1:26379", "10.0.0.2:26379"}
		if !reflect.DeepEqual(conn.Addrs, wantAddrs) {
			t.Fatalf("Addrs = %v, want %v", conn.Addrs, wantAddrs)
		}
	})

	t.Run("cluster mode reads addrs and ignores host port", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_MODE":  "cluster",
			"REDIS_ADDRS": "10.0.0.1:6379,10.0.0.2:6379",
			"REDIS_PORT":  "not-an-int",
			"REDIS_HOST":  "ignored.local",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("cluster must ignore standalone host/port: %v", err)
		}
		conn := cfg.Connections["default"]
		if conn.Mode != "cluster" || conn.Host != "" || conn.Port != 0 || len(conn.Addrs) != 2 {
			t.Fatalf("connection = %+v", conn)
		}
	})

	t.Run("explicit empty values override defaults", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_HOST":   "",
			"REDIS_PREFIX": "",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		conn := cfg.Connections["default"]
		if conn.Host != "" {
			t.Fatalf("explicit empty Host = %q", conn.Host)
		}
	})

	t.Run("invalid typed values are recorded without values", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_PORT":           "not-a-port",
			"REDIS_DB":             "bad-db",
			"REDIS_POOL_SIZE":      "wide",
			"REDIS_DIAL_TIMEOUT":   "soon",
			"REDIS_READ_TIMEOUT":   "later",
			"REDIS_WRITE_TIMEOUT":  "never",
			"REDIS_SLOW_THRESHOLD": "slowly",
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		assertErrorContains(t, err, "REDIS_PORT", "REDIS_DB", "REDIS_POOL_SIZE",
			"REDIS_DIAL_TIMEOUT", "REDIS_READ_TIMEOUT", "REDIS_WRITE_TIMEOUT", "REDIS_SLOW_THRESHOLD")
		assertNoSecret(t, err.Error(), "not-a-port", "bad-db", "wide", "soon", "later", "never", "slowly")
		if got := cfg.Connections["default"]; !reflect.DeepEqual(got, defaultConnection()) {
			t.Fatalf("fallback connection = %+v", got)
		}
	})

	t.Run("empty connections list falls back to single default and ignores prefixed keys", func(t *testing.T) {
		for _, value := range []string{"", ",,", " , , "} {
			env := redisTestEnv(t, map[string]string{
				"REDIS_CONNECTIONS":  value,
				"REDIS_DEFAULT_HOST": "ignored.local",
			})
			cfg := ConfigFromEnv(env)
			if err := env.Err(); err != nil {
				t.Fatalf("REDIS_CONNECTIONS=%q: env.Err = %v", value, err)
			}
			if cfg.Default != "default" || len(cfg.Connections) != 1 {
				t.Fatalf("REDIS_CONNECTIONS=%q: cfg = %+v", value, cfg)
			}
			if got := cfg.Connections["default"].Host; got != "127.0.0.1" {
				t.Fatalf("REDIS_CONNECTIONS=%q: single mode read prefixed key: Host = %q", value, got)
			}
		}
	})
}

func TestConfigMulti(t *testing.T) {
	t.Run("inheritance and overrides", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_CONNECTIONS":    "cache,queue",
			"REDIS_MODE":           "standalone",
			"REDIS_HOST":           "redis.local",
			"REDIS_PORT":           "6380",
			"REDIS_USERNAME":       "appuser",
			"REDIS_PASSWORD":       "s3cret-pass",
			"REDIS_DB":             "0",
			"REDIS_PREFIX":         "base",
			"REDIS_POOL_SIZE":      "15",
			"REDIS_DIAL_TIMEOUT":   "2s",
			"REDIS_READ_TIMEOUT":   "4s",
			"REDIS_WRITE_TIMEOUT":  "5s",
			"REDIS_SLOW_THRESHOLD": "60ms",
			"REDIS_CACHE_DB":       "1",
			"REDIS_CACHE_PREFIX":   "cache",
			"REDIS_QUEUE_DB":       "2",
			"REDIS_OTHER_DB":       "9",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "cache" {
			t.Fatalf("Default = %q, want cache", cfg.Default)
		}
		if len(cfg.Connections) != 2 {
			t.Fatalf("connections = %v", cfg.Connections)
		}
		cache := cfg.Connections["cache"]
		queue := cfg.Connections["queue"]
		if cache.Mode != "standalone" || cache.Host != "redis.local" || cache.Port != 6380 ||
			cache.Username != "appuser" || cache.Password != "s3cret-pass" ||
			cache.PoolSize != 15 || cache.DialTimeout != 2*time.Second ||
			cache.ReadTimeout != 4*time.Second || cache.WriteTimeout != 5*time.Second ||
			cache.SlowThreshold != 60*time.Millisecond {
			t.Fatalf("cache did not inherit base config: %+v", cache)
		}
		if cache.DB != 1 || cache.Prefix != "cache" {
			t.Fatalf("cache overrides = %+v", cache)
		}
		if queue.DB != 2 || queue.Prefix != "base" {
			t.Fatalf("queue overrides/inheritance = %+v", queue)
		}
		if _, ok := cfg.Connections["other"]; ok {
			t.Fatal("unlisted REDIS_OTHER_* must not create a connection")
		}
	})

	t.Run("explicit empty prefixed value overrides base", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_CONNECTIONS":    "cache,queue",
			"REDIS_PASSWORD":       "base-pass",
			"REDIS_PREFIX":         "base",
			"REDIS_CACHE_PASSWORD": "",
			"REDIS_CACHE_PREFIX":   "",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		cache := cfg.Connections["cache"]
		queue := cfg.Connections["queue"]
		if cache.Password != "" || cache.Prefix != "" {
			t.Fatalf("cache explicit empty did not override base: %+v", cache)
		}
		if queue.Password != "base-pass" || queue.Prefix != "base" {
			t.Fatalf("queue did not inherit base: %+v", queue)
		}
	})

	t.Run("names are trimmed lowercased and empty items dropped", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_CONNECTIONS": " Cache , , QUEUE ",
			"REDIS_CACHE_DB":    "1",
			"REDIS_QUEUE_DB":    "2",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "cache" || len(cfg.Connections) != 2 {
			t.Fatalf("cfg = %+v", cfg)
		}
		if cfg.Connections["cache"].DB != 1 || cfg.Connections["queue"].DB != 2 {
			t.Fatalf("connections = %+v", cfg.Connections)
		}
	})

	t.Run("duplicate and invalid names fail on Open", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{"REDIS_CONNECTIONS": "cache,cache"})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		_, err := Open(t.Context(), cfg, nil)
		assertErrorContains(t, err, "duplicate connection name", "cache")

		env = redisTestEnv(t, map[string]string{"REDIS_CONNECTIONS": "Bad-Name"})
		cfg = ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		_, err = Open(t.Context(), cfg, nil)
		assertErrorContains(t, err, "invalid connection name", "bad-name")
	})

	t.Run("per-connection mode override and inherited values", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_CONNECTIONS":    "cache,queue",
			"REDIS_HOST":           "redis.local",
			"REDIS_CACHE_MODE":     "cluster",
			"REDIS_CACHE_ADDRS":    "10.0.0.1:6379,10.0.0.2:6379",
			"REDIS_CACHE_DB":       "0",
			"REDIS_QUEUE_PASSWORD": "qpass",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		cache := cfg.Connections["cache"]
		queue := cfg.Connections["queue"]
		if cache.Mode != "cluster" || len(cache.Addrs) != 2 || cache.DB != 0 {
			t.Fatalf("cache = %+v", cache)
		}
		if queue.Mode != "standalone" || queue.Host != "redis.local" || queue.Port != 6379 || queue.Password != "qpass" {
			t.Fatalf("queue = %+v", queue)
		}
	})

	t.Run("per-connection invalid typed value records full key", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_CONNECTIONS": "cache",
			"REDIS_CACHE_PORT":  "bad",
		})
		ConfigFromEnv(env)
		assertErrorContains(t, env.Err(), "REDIS_CACHE_PORT")
	})

	t.Run("default is the first listed connection", func(t *testing.T) {
		env := redisTestEnv(t, map[string]string{
			"REDIS_CONNECTIONS": "queue,cache",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Default != "queue" {
			t.Fatalf("Default = %q, want queue", cfg.Default)
		}
	})
}

func validStandaloneConfig() Config {
	return Config{
		Default: "main",
		Connections: map[string]ConnectionConfig{
			"main": {
				Mode:          "standalone",
				Host:          "127.0.0.1",
				Port:          6379,
				Password:      "super-secret-password",
				PoolSize:      10,
				DialTimeout:   time.Second,
				ReadTimeout:   time.Second,
				WriteTimeout:  time.Second,
				SlowThreshold: time.Millisecond,
			},
		},
	}
}

func TestConfigValidation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ConnectionConfig)
		parts  []string
	}{
		{"invalid mode", func(c *ConnectionConfig) { c.Mode = "replica" }, []string{"main", "MODE"}},
		{"standalone empty host", func(c *ConnectionConfig) { c.Host = "" }, []string{"main", "HOST"}},
		{"standalone port zero", func(c *ConnectionConfig) { c.Port = 0 }, []string{"main", "PORT"}},
		{"standalone port too large", func(c *ConnectionConfig) { c.Port = 65536 }, []string{"main", "PORT"}},
		{"sentinel empty addrs", func(c *ConnectionConfig) { c.Mode = "sentinel"; c.MasterName = "m" }, []string{"main", "ADDRS"}},
		{"sentinel invalid addr", func(c *ConnectionConfig) {
			c.Mode, c.MasterName, c.Addrs = "sentinel", "m", []string{"localhost"}
		}, []string{"main", "ADDRS"}},
		{"sentinel invalid port", func(c *ConnectionConfig) {
			c.Mode, c.MasterName, c.Addrs = "sentinel", "m", []string{"127.0.0.1:notaport"}
		}, []string{"main", "ADDRS"}},
		{"sentinel empty host", func(c *ConnectionConfig) {
			c.Mode, c.MasterName, c.Addrs = "sentinel", "m", []string{":26379"}
		}, []string{"main", "ADDRS"}},
		{"sentinel empty master", func(c *ConnectionConfig) {
			c.Mode, c.Addrs = "sentinel", []string{"127.0.0.1:26379"}
		}, []string{"main", "MASTER_NAME"}},
		{"cluster empty addrs", func(c *ConnectionConfig) { c.Mode = "cluster" }, []string{"main", "ADDRS"}},
		{"cluster invalid addr", func(c *ConnectionConfig) {
			c.Mode, c.Addrs = "cluster", []string{"127.0.0.1"}
		}, []string{"main", "ADDRS"}},
		{"cluster non-zero db", func(c *ConnectionConfig) {
			c.Mode, c.Addrs, c.DB = "cluster", []string{"127.0.0.1:6379"}, 1
		}, []string{"main", "DB"}},
		{"negative db", func(c *ConnectionConfig) { c.DB = -1 }, []string{"main", "DB"}},
		{"negative pool size", func(c *ConnectionConfig) { c.PoolSize = -1 }, []string{"main", "POOL_SIZE"}},
		{"negative dial timeout", func(c *ConnectionConfig) { c.DialTimeout = -time.Second }, []string{"main", "DIAL_TIMEOUT"}},
		{"negative read timeout", func(c *ConnectionConfig) { c.ReadTimeout = -time.Second }, []string{"main", "READ_TIMEOUT"}},
		{"negative write timeout", func(c *ConnectionConfig) { c.WriteTimeout = -time.Second }, []string{"main", "WRITE_TIMEOUT"}},
		{"negative slow threshold", func(c *ConnectionConfig) { c.SlowThreshold = -time.Millisecond }, []string{"main", "SLOW_THRESHOLD"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validStandaloneConfig()
			conn := cfg.Connections["main"]
			tc.mutate(&conn)
			cfg.Connections["main"] = conn
			_, err := Open(t.Context(), cfg, nil)
			assertErrorContains(t, err, tc.parts...)
			assertNoSecret(t, err.Error(), conn.Password)
		})
	}

	t.Run("no connections", func(t *testing.T) {
		_, err := Open(t.Context(), Config{}, nil)
		assertErrorContains(t, err, "no connections")
	})

	t.Run("default selection and connection name rules", func(t *testing.T) {
		single := validStandaloneConfig()
		single.Default = ""
		planned, defaultName, err := validateConfig(single)
		if err != nil {
			t.Fatalf("validateConfig = %v", err)
		}
		if defaultName != "main" || len(planned) != 1 {
			t.Fatalf("defaultName = %q, planned = %v", defaultName, planned)
		}

		multi := Config{
			Connections: map[string]ConnectionConfig{
				"b": validStandaloneConfig().Connections["main"],
				"a": validStandaloneConfig().Connections["main"],
			},
		}
		_, _, err = validateConfig(multi)
		assertErrorContains(t, err, "default connection must be set")

		multi.Default = "missing"
		_, _, err = validateConfig(multi)
		assertErrorContains(t, err, "default connection", "missing", "not configured")

		invalidName := Config{
			Default:     "Main",
			Connections: map[string]ConnectionConfig{"Main": validStandaloneConfig().Connections["main"]},
		}
		_, _, err = validateConfig(invalidName)
		assertErrorContains(t, err, "invalid connection name", "Main")

		duplicate := validStandaloneConfig()
		duplicate.names = []string{"main", "main"}
		_, _, err = validateConfig(duplicate)
		assertErrorContains(t, err, "duplicate connection name", "main")

		emptyName := validStandaloneConfig()
		emptyName.names = []string{""}
		_, _, err = validateConfig(emptyName)
		assertErrorContains(t, err, "connection name must not be empty")

		missing := validStandaloneConfig()
		missing.names = []string{"main", "other"}
		_, _, err = validateConfig(missing)
		assertErrorContains(t, err, "other", "missing from config")

		extra := validStandaloneConfig()
		extra.names = []string{"main"}
		extra.Connections["other"] = validStandaloneConfig().Connections["main"]
		_, _, err = validateConfig(extra)
		assertErrorContains(t, err, "does not match")
	})
}
