package cache

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/redis"
)

func TestMultiConnectionDefaults(t *testing.T) {
	ctx := context.Background()
	discard := slog.New(slog.DiscardHandler)

	t.Run("redis follows manager default and explicit connection", func(t *testing.T) {
		primaryMini := miniredis.RunT(t)
		otherMini := miniredis.RunT(t)
		mgr, err := redis.Open(ctx, redis.Config{
			Default: "primary",
			Connections: map[string]redis.ConnectionConfig{
				"primary": redisTestConnection(primaryMini.Addr()),
				"other":   redisTestConnection(otherMini.Addr()),
			},
		}, discard)
		if err != nil {
			t.Fatalf("redis.Open = %v", err)
		}
		t.Cleanup(func() { _ = mgr.Close() })

		for _, tc := range []struct {
			name   string
			values map[string]string
		}{
			{
				name: "unset",
				values: map[string]string{
					"CACHE_DRIVER": "redis",
					"CACHE_PREFIX": "app",
				},
			},
			{
				name: "empty",
				values: map[string]string{
					"CACHE_DRIVER":           "redis",
					"CACHE_PREFIX":           "app",
					"CACHE_REDIS_CONNECTION": "",
				},
			},
		} {
			env := cacheTestEnv(t, tc.values)
			cfg := ConfigFromEnv(env)
			if cfg.RedisConnection != "" {
				t.Fatalf("%s: RedisConnection = %q, want empty", tc.name, cfg.RedisConnection)
			}
			c, err := Open(cfg, Dependencies{Env: env, Redis: mgr, Logger: discard})
			if err != nil {
				t.Fatalf("%s: Open = %v", tc.name, err)
			}
			key := "key:" + tc.name
			if err := Put(ctx, c, key, "value", 0); err != nil {
				t.Fatalf("%s: Put = %v", tc.name, err)
			}
			if got, err := primaryMini.Get("app:" + key); err != nil || got != `"value"` {
				t.Fatalf("%s: manager default key = %q, %v", tc.name, got, err)
			}
			if otherMini.Exists("app:" + key) {
				t.Fatalf("%s: key written to non-default connection", tc.name)
			}
		}

		env := cacheTestEnv(t, map[string]string{
			"CACHE_DRIVER":           "redis",
			"CACHE_PREFIX":           "app",
			"CACHE_REDIS_CONNECTION": "other",
		})
		cfg := ConfigFromEnv(env)
		if cfg.RedisConnection != "other" {
			t.Fatalf("explicit RedisConnection = %q, want other", cfg.RedisConnection)
		}
		c, err := Open(cfg, Dependencies{Env: env, Redis: mgr, Logger: discard})
		if err != nil {
			t.Fatalf("Open explicit = %v", err)
		}
		if err := Put(ctx, c, "key:explicit", "value", 0); err != nil {
			t.Fatalf("Put explicit = %v", err)
		}
		if got, err := otherMini.Get("app:key:explicit"); err != nil || got != `"value"` {
			t.Fatalf("explicit connection key = %q, %v", got, err)
		}
		if primaryMini.Exists("app:key:explicit") {
			t.Fatal("explicit key written to manager default connection")
		}
	})

	t.Run("database follows manager default and explicit connection", func(t *testing.T) {
		mgr, err := database.Open(ctx, database.Config{
			Default:  "primary",
			Timezone: "Asia/Shanghai",
			Connections: map[string]database.ConnectionConfig{
				"primary": {Driver: "sqlite", Database: filepath.Join(t.TempDir(), "primary.db"), MaxOpenConns: 1, MaxIdleConns: 1},
				"other":   {Driver: "sqlite", Database: filepath.Join(t.TempDir(), "other.db"), MaxOpenConns: 1, MaxIdleConns: 1},
			},
		}, discard)
		if err != nil {
			t.Fatalf("database.Open = %v", err)
		}
		t.Cleanup(func() { _ = mgr.Close() })

		primaryDB, err := mgr.DB("primary")
		if err != nil {
			t.Fatalf("DB(primary) = %v", err)
		}
		otherDB, err := mgr.DB("other")
		if err != nil {
			t.Fatalf("DB(other) = %v", err)
		}
		if err := CreateTable(ctx, database.NewSchema(ctx, primaryDB), ""); err != nil {
			t.Fatalf("CreateTable(primary) = %v", err)
		}
		if err := CreateTable(ctx, database.NewSchema(ctx, otherDB), ""); err != nil {
			t.Fatalf("CreateTable(other) = %v", err)
		}

		for _, tc := range []struct {
			name   string
			values map[string]string
		}{
			{
				name: "unset",
				values: map[string]string{
					"CACHE_DRIVER": "database",
					"CACHE_PREFIX": "app",
				},
			},
			{
				name: "empty",
				values: map[string]string{
					"CACHE_DRIVER":        "database",
					"CACHE_PREFIX":        "app",
					"CACHE_DB_CONNECTION": "",
				},
			},
		} {
			env := cacheTestEnv(t, tc.values)
			cfg := ConfigFromEnv(env)
			if cfg.DBConnection != "" {
				t.Fatalf("%s: DBConnection = %q, want empty", tc.name, cfg.DBConnection)
			}
			c, err := Open(cfg, Dependencies{Env: env, DB: mgr, Logger: discard})
			if err != nil {
				t.Fatalf("%s: Open = %v", tc.name, err)
			}
			if err := Put(ctx, c, "key:"+tc.name, "value", 0); err != nil {
				t.Fatalf("%s: Put = %v", tc.name, err)
			}
		}
		if n := cacheRowCount(t, primaryDB, defaultDBTable); n != 2 {
			t.Fatalf("primary rows = %d, want 2", n)
		}
		if n := cacheRowCount(t, otherDB, defaultDBTable); n != 0 {
			t.Fatalf("other rows = %d, want 0", n)
		}

		env := cacheTestEnv(t, map[string]string{
			"CACHE_DRIVER":        "database",
			"CACHE_PREFIX":        "app",
			"CACHE_DB_CONNECTION": "other",
		})
		cfg := ConfigFromEnv(env)
		if cfg.DBConnection != "other" {
			t.Fatalf("explicit DBConnection = %q, want other", cfg.DBConnection)
		}
		c, err := Open(cfg, Dependencies{Env: env, DB: mgr, Logger: discard})
		if err != nil {
			t.Fatalf("Open explicit = %v", err)
		}
		if err := Put(ctx, c, "key:explicit", "value", 0); err != nil {
			t.Fatalf("Put explicit = %v", err)
		}
		if n := cacheRowCount(t, otherDB, defaultDBTable); n != 1 {
			t.Fatalf("other rows = %d, want 1", n)
		}
		if n := cacheRowCount(t, primaryDB, defaultDBTable); n != 2 {
			t.Fatalf("primary rows = %d, want 2", n)
		}
	})
}
