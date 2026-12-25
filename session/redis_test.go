package session

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/yekern/gin-simple-framework/redis"
)

func sessionRedisConnection(addr, prefix string) redis.ConnectionConfig {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		panic(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		panic(err)
	}
	return redis.ConnectionConfig{
		Mode:          "standalone",
		Host:          host,
		Port:          port,
		Prefix:        prefix,
		PoolSize:      10,
		DialTimeout:   time.Second,
		ReadTimeout:   time.Second,
		WriteTimeout:  time.Second,
		SlowThreshold: time.Millisecond,
	}
}

func openSessionRedisStore(t *testing.T, prefix string) (*RedisStore, *redis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	cfg := redis.Config{
		Default: "default",
		Connections: map[string]redis.ConnectionConfig{
			"default": sessionRedisConnection(mr.Addr(), prefix),
		},
	}
	mgr, err := redis.Open(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("redis.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	client, err := mgr.Client("default")
	if err != nil {
		t.Fatalf("redis.Client: %v", err)
	}
	return NewRedisStore(client), client, mr
}

func TestStoreRedis(t *testing.T) {
	ctx := context.Background()

	t.Run("load save delete and ttl", func(t *testing.T) {
		store, _, mr := openSessionRedisStore(t, "")

		if payload, found, err := store.Load(ctx, "missing"); err != nil || found || payload != nil {
			t.Fatalf("Load missing = %q, %v, %v", payload, found, err)
		}

		want := []byte(`{"data":{"name":"alice"}}`)
		if err := store.Save(ctx, "id-1", want, 2*time.Minute); err != nil {
			t.Fatalf("Save: %v", err)
		}
		got, found, err := store.Load(ctx, "id-1")
		if err != nil || !found || !bytes.Equal(got, want) {
			t.Fatalf("Load = %q, %v, %v", got, found, err)
		}
		key := redisSessionKey("id-1")
		if !mr.Exists(key) {
			t.Fatalf("redis key %q not found", key)
		}
		if ttl := mr.TTL(key); ttl <= 0 || ttl > 2*time.Minute {
			t.Fatalf("key ttl = %v", ttl)
		}

		mr.FastForward(2 * time.Minute)
		if _, found, err := store.Load(ctx, "id-1"); err != nil || found {
			t.Fatalf("Load expired = %v, %v", found, err)
		}
		if mr.Exists(key) {
			t.Fatalf("expired key %q still exists", key)
		}

		if err := store.Save(ctx, "id-2", []byte("first"), time.Minute); err != nil {
			t.Fatalf("Save id-2: %v", err)
		}
		mr.FastForward(30 * time.Second)
		if err := store.Save(ctx, "id-2", []byte("second"), time.Minute); err != nil {
			t.Fatalf("Save id-2 refresh: %v", err)
		}
		mr.FastForward(45 * time.Second)
		got, found, err = store.Load(ctx, "id-2")
		if err != nil || !found || string(got) != "second" {
			t.Fatalf("Load refreshed = %q, %v, %v", got, found, err)
		}
		mr.FastForward(20 * time.Second)
		if _, found, err := store.Load(ctx, "id-2"); err != nil || found {
			t.Fatalf("Load after second expiry = %v, %v", found, err)
		}

		if err := store.Save(ctx, "id-3", []byte("third"), time.Hour); err != nil {
			t.Fatalf("Save id-3: %v", err)
		}
		if err := store.Delete(ctx, "id-3"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, found, err := store.Load(ctx, "id-3"); err != nil || found {
			t.Fatalf("Load deleted = %v, %v", found, err)
		}
		if mr.Exists(redisSessionKey("id-3")) {
			t.Fatal("deleted key still exists")
		}
		if err := store.Delete(ctx, "missing"); err != nil {
			t.Fatalf("Delete missing: %v", err)
		}
	})

	t.Run("connection prefix layering", func(t *testing.T) {
		for _, prefix := range []string{"app", "app:"} {
			store, client, mr := openSessionRedisStore(t, prefix)
			if err := store.Save(ctx, "id-1", []byte("payload"), time.Minute); err != nil {
				t.Fatalf("prefix %q Save: %v", prefix, err)
			}
			hashed := redisSessionKey("id-1")
			if !mr.Exists("app:" + hashed) {
				t.Fatalf("prefix %q missing app:%s", prefix, hashed)
			}
			if mr.Exists(hashed) {
				t.Fatalf("prefix %q wrote unprefixed key", prefix)
			}
			if got := client.Key(hashed); got != "app:"+hashed {
				t.Fatalf("prefix %q client key = %q", prefix, got)
			}
			got, found, err := store.Load(ctx, "id-1")
			if err != nil || !found || string(got) != "payload" {
				t.Fatalf("prefix %q Load = %q, %v, %v", prefix, got, found, err)
			}
			if err := store.Delete(ctx, "id-1"); err != nil {
				t.Fatalf("prefix %q Delete: %v", prefix, err)
			}
			if mr.Exists("app:" + hashed) {
				t.Fatalf("prefix %q key still exists after delete", prefix)
			}
		}
	})

	t.Run("nil client errors", func(t *testing.T) {
		var nilStore *RedisStore
		for _, store := range []*RedisStore{nilStore, NewRedisStore(nil)} {
			if _, _, err := store.Load(ctx, "id"); err == nil || !strings.Contains(err.Error(), "redis client is nil") {
				t.Fatalf("Load error = %v", err)
			}
			if err := store.Save(ctx, "id", []byte("v"), time.Minute); err == nil || !strings.Contains(err.Error(), "redis client is nil") {
				t.Fatalf("Save error = %v", err)
			}
			if err := store.Delete(ctx, "id"); err == nil || !strings.Contains(err.Error(), "redis client is nil") {
				t.Fatalf("Delete error = %v", err)
			}
		}
	})
}

func TestStoreRedisHidesSessionID(t *testing.T) {
	ctx := context.Background()
	store, client, mr := openSessionRedisStore(t, "app:")

	id := "raw-session-id-secret-123"
	payload := []byte(`{"data":{"name":"alice"}}`)
	if err := store.Save(ctx, id, payload, time.Minute); err != nil {
		t.Fatalf("Save: %v", err)
	}
	sum := sha256.Sum256([]byte(id))
	hashed := "session:" + hex.EncodeToString(sum[:])
	wantKey := "app:" + hashed
	keys := mr.Keys()
	if len(keys) != 1 || keys[0] != wantKey {
		t.Fatalf("redis keys = %v, want [%q]", keys, wantKey)
	}
	if strings.Contains(wantKey, id) || strings.Contains(hashed, id) {
		t.Fatalf("redis key %q exposes raw session ID", wantKey)
	}
	if got := client.Key(hashed); got != wantKey {
		t.Fatalf("client.Key = %q, want %q", got, wantKey)
	}

	got, found, err := store.Load(ctx, id)
	if err != nil || !found || !bytes.Equal(got, payload) {
		t.Fatalf("Load = %q, %v, %v", got, found, err)
	}

	legacyID := "legacy-session-id"
	legacyKey := "app:session:" + legacyID
	if err := mr.Set(legacyKey, "legacy"); err != nil {
		t.Fatalf("seed legacy key: %v", err)
	}
	if payload, found, err := store.Load(ctx, legacyID); err != nil || found || payload != nil {
		t.Fatalf("Load legacy key = %q, %v, %v, want not found", payload, found, err)
	}
	if err := store.Save(ctx, legacyID, []byte("new"), time.Minute); err != nil {
		t.Fatalf("Save legacy id: %v", err)
	}
	if !mr.Exists(legacyKey) {
		t.Fatal("legacy key should stay untouched")
	}
	legacyHash := sha256.Sum256([]byte(legacyID))
	legacyHashedKey := "app:session:" + hex.EncodeToString(legacyHash[:])
	if !mr.Exists(legacyHashedKey) {
		t.Fatal("new hashed key not stored for legacy id")
	}
	if err := store.Delete(ctx, legacyID); err != nil {
		t.Fatalf("Delete legacy id: %v", err)
	}
	if !mr.Exists(legacyKey) {
		t.Fatal("Delete should leave legacy key untouched")
	}
	if mr.Exists(legacyHashedKey) {
		t.Fatal("Delete should remove the hashed key")
	}

	if err := store.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, found, err := store.Load(ctx, id); err != nil || found {
		t.Fatalf("Load after delete = %v, %v", found, err)
	}
	if mr.Exists(wantKey) {
		t.Fatalf("deleted key %q still exists", wantKey)
	}
}

func TestRedisCluster(t *testing.T) {
	raw := strings.TrimSpace(os.Getenv("TEST_REDIS_CLUSTER_ADDRS"))
	if raw == "" {
		t.Skip("TEST_REDIS_CLUSTER_ADDRS not set")
	}
	var nodes []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			nodes = append(nodes, item)
		}
	}
	cfg := redis.Config{
		Default: "default",
		Connections: map[string]redis.ConnectionConfig{
			"default": {
				Mode:          "cluster",
				Addrs:         nodes,
				DB:            0,
				PoolSize:      10,
				DialTimeout:   5 * time.Second,
				ReadTimeout:   3 * time.Second,
				WriteTimeout:  3 * time.Second,
				SlowThreshold: time.Millisecond,
			},
		},
	}
	mgr, err := redis.Open(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("redis.Open cluster: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	client, err := mgr.Client("default")
	if err != nil {
		t.Fatalf("redis.Client: %v", err)
	}
	store := NewRedisStore(client)
	ctx := context.Background()
	id := fmt.Sprintf("cluster-%d", time.Now().UnixNano())
	payload := []byte("cluster-payload")
	t.Cleanup(func() { _ = store.Delete(context.Background(), id) })

	if err := store.Save(ctx, id, payload, time.Minute); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, found, err := store.Load(ctx, id)
	if err != nil || !found || !bytes.Equal(got, payload) {
		t.Fatalf("Load = %q, %v, %v", got, found, err)
	}
	if err := store.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, found, err := store.Load(ctx, id); err != nil || found {
		t.Fatalf("Load after delete = %v, %v", found, err)
	}
}
