package auth

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/yekern/gin-simple-framework/redis"
)

func TestRefreshStore(t *testing.T) {
	t.Run("memory put consume delete and isolation", func(t *testing.T) {
		store := NewMemoryRefreshStore()
		ctx := context.Background()
		record := RefreshRecord{UserID: "1001"}

		if err := store.Put(ctx, "user", "hash-1", record, time.Minute); err != nil {
			t.Fatalf("Put: %v", err)
		}
		got, ok, err := store.Consume(ctx, "user", "hash-1")
		if err != nil || !ok || got != record {
			t.Fatalf("Consume = (%+v, %v, %v), want record", got, ok, err)
		}
		if _, ok, err := store.Consume(ctx, "user", "hash-1"); err != nil || ok {
			t.Fatalf("second Consume = (%v, %v), want ok=false", ok, err)
		}

		if err := store.Put(ctx, "user", "same", record, time.Minute); err != nil {
			t.Fatalf("Put user: %v", err)
		}
		adminRecord := RefreshRecord{UserID: "2002"}
		if err := store.Put(ctx, "admin", "same", adminRecord, time.Minute); err != nil {
			t.Fatalf("Put admin: %v", err)
		}
		got, ok, err = store.Consume(ctx, "user", "same")
		if err != nil || !ok || got != record {
			t.Fatalf("Consume user = (%+v, %v, %v)", got, ok, err)
		}
		got, ok, err = store.Consume(ctx, "admin", "same")
		if err != nil || !ok || got != adminRecord {
			t.Fatalf("Consume admin = (%+v, %v, %v)", got, ok, err)
		}

		if err := store.Put(ctx, "user", "del", record, time.Minute); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := store.Delete(ctx, "user", "del"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, ok, err := store.Consume(ctx, "user", "del"); err != nil || ok {
			t.Fatalf("Consume after Delete = (%v, %v), want ok=false", ok, err)
		}
		if err := store.Delete(ctx, "user", "missing"); err != nil {
			t.Fatalf("Delete missing = %v, want nil", err)
		}
	})

	t.Run("memory expiry and zero ttl default", func(t *testing.T) {
		store := NewMemoryRefreshStore()
		ctx := context.Background()
		record := RefreshRecord{UserID: "1001"}

		if err := store.Put(ctx, "user", "expire", record, 10*time.Millisecond); err != nil {
			t.Fatalf("Put: %v", err)
		}
		time.Sleep(30 * time.Millisecond)
		if _, ok, err := store.Consume(ctx, "user", "expire"); err != nil || ok {
			t.Fatalf("Consume expired = (%v, %v), want ok=false", ok, err)
		}

		if err := store.Put(ctx, "user", "default", record, 0); err != nil {
			t.Fatalf("Put zero ttl: %v", err)
		}
		if got, ok, err := store.Consume(ctx, "user", "default"); err != nil || !ok || got != record {
			t.Fatalf("Consume zero ttl = (%+v, %v, %v)", got, ok, err)
		}
	})

	t.Run("memory concurrent consume succeeds once", func(t *testing.T) {
		store := NewMemoryRefreshStore()
		ctx := context.Background()
		record := RefreshRecord{UserID: "1001"}
		if err := store.Put(ctx, "user", "race", record, time.Minute); err != nil {
			t.Fatalf("Put: %v", err)
		}

		var successes atomic.Int32
		var wg sync.WaitGroup
		errCh := make(chan error, 8)
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, ok, err := store.Consume(ctx, "user", "race")
				if err != nil {
					errCh <- err
					return
				}
				if ok {
					if got.UserID != "1001" {
						errCh <- errors.New("consumed wrong record")
					}
					successes.Add(1)
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("Consume error: %v", err)
		}
		if successes.Load() != 1 {
			t.Fatalf("successes = %d, want 1", successes.Load())
		}
	})

	t.Run("memory canceled context returns error", func(t *testing.T) {
		store := NewMemoryRefreshStore()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := store.Put(ctx, "user", "hash", RefreshRecord{UserID: "1"}, time.Minute); !errors.Is(err, context.Canceled) {
			t.Fatalf("Put canceled = %v, want context.Canceled", err)
		}
		if _, _, err := store.Consume(ctx, "user", "hash"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Consume canceled = %v, want context.Canceled", err)
		}
		if err := store.Delete(ctx, "user", "hash"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Delete canceled = %v, want context.Canceled", err)
		}
	})

	t.Run("redis put consume delete ttl and isolation", func(t *testing.T) {
		client, mr := openAuthRedisClient(t, "")
		store := NewRedisRefreshStore(client)
		ctx := context.Background()
		record := RefreshRecord{UserID: "1001"}
		const hash = "hash-1"
		const key = "auth:refresh:user:hash-1"

		if err := store.Put(ctx, "user", hash, record, time.Minute); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if !mr.Exists(key) {
			t.Fatalf("key %q missing; keys = %v", key, mr.Keys())
		}
		raw, err := mr.Get(key)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if raw != `{"user_id":"1001"}` {
			t.Fatalf("stored value = %q, want JSON record", raw)
		}
		if ttl := mr.TTL(key); ttl <= 0 || ttl > time.Minute {
			t.Fatalf("TTL = %s, want positive <= 1m", ttl)
		}

		got, ok, err := store.Consume(ctx, "user", hash)
		if err != nil || !ok || got != record {
			t.Fatalf("Consume = (%+v, %v, %v), want record", got, ok, err)
		}
		if mr.Exists(key) {
			t.Fatalf("key %q still exists after Consume", key)
		}
		if _, ok, err := store.Consume(ctx, "user", hash); err != nil || ok {
			t.Fatalf("second Consume = (%v, %v), want ok=false", ok, err)
		}

		if err := store.Put(ctx, "user", "same", record, time.Minute); err != nil {
			t.Fatalf("Put user: %v", err)
		}
		adminRecord := RefreshRecord{UserID: "2002"}
		if err := store.Put(ctx, "admin", "same", adminRecord, time.Minute); err != nil {
			t.Fatalf("Put admin: %v", err)
		}
		got, ok, err = store.Consume(ctx, "user", "same")
		if err != nil || !ok || got != record {
			t.Fatalf("Consume user = (%+v, %v, %v)", got, ok, err)
		}
		if !mr.Exists("auth:refresh:admin:same") {
			t.Fatal("consuming user token removed admin token")
		}
		got, ok, err = store.Consume(ctx, "admin", "same")
		if err != nil || !ok || got != adminRecord {
			t.Fatalf("Consume admin = (%+v, %v, %v)", got, ok, err)
		}

		if err := store.Put(ctx, "user", "del", record, time.Minute); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if err := store.Delete(ctx, "user", "del"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if mr.Exists("auth:refresh:user:del") {
			t.Fatal("key still exists after Delete")
		}
		if err := store.Delete(ctx, "user", "missing"); err != nil {
			t.Fatalf("Delete missing = %v, want nil", err)
		}
	})

	t.Run("redis expiry, prefix, malformed record, and errors", func(t *testing.T) {
		client, mr := openAuthRedisClient(t, "app")
		store := NewRedisRefreshStore(client)
		ctx := context.Background()
		record := RefreshRecord{UserID: "1001"}

		if err := store.Put(ctx, "user", "exp", record, time.Second); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if !mr.Exists("app:auth:refresh:user:exp") {
			t.Fatalf("prefixed key missing; keys = %v", mr.Keys())
		}
		mr.FastForward(2 * time.Second)
		if _, ok, err := store.Consume(ctx, "user", "exp"); err != nil || ok {
			t.Fatalf("Consume expired = (%v, %v), want ok=false", ok, err)
		}

		if err := mr.Set("app:auth:refresh:user:bad", "not-json"); err != nil {
			t.Fatalf("Set malformed: %v", err)
		}
		if _, ok, err := store.Consume(ctx, "user", "bad"); err == nil || ok {
			t.Fatalf("Consume malformed = (%v, %v), want error", ok, err)
		}

		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		if err := store.Put(canceled, "user", "h", record, time.Minute); err == nil {
			t.Fatal("Put canceled succeeded")
		}
		if _, _, err := store.Consume(canceled, "user", "h"); err == nil {
			t.Fatal("Consume canceled succeeded")
		}
		if err := store.Delete(canceled, "user", "h"); err == nil {
			t.Fatal("Delete canceled succeeded")
		}

		nilStore := NewRedisRefreshStore(nil)
		if err := nilStore.Put(ctx, "user", "h", record, time.Minute); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("nil Put = %v, want ErrInvalidConfig", err)
		}
		if _, _, err := nilStore.Consume(ctx, "user", "h"); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("nil Consume = %v, want ErrInvalidConfig", err)
		}
		if err := nilStore.Delete(ctx, "user", "h"); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("nil Delete = %v, want ErrInvalidConfig", err)
		}
	})

	t.Run("redis concurrent consume succeeds once", func(t *testing.T) {
		client, _ := openAuthRedisClient(t, "")
		store := NewRedisRefreshStore(client)
		ctx := context.Background()
		record := RefreshRecord{UserID: "1001"}
		if err := store.Put(ctx, "user", "race", record, time.Minute); err != nil {
			t.Fatalf("Put: %v", err)
		}

		var successes atomic.Int32
		var wg sync.WaitGroup
		errCh := make(chan error, 8)
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, ok, err := store.Consume(ctx, "user", "race")
				if err != nil {
					errCh <- err
					return
				}
				if ok {
					if got.UserID != "1001" {
						errCh <- errors.New("consumed wrong record")
					}
					successes.Add(1)
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("Consume error: %v", err)
		}
		if successes.Load() != 1 {
			t.Fatalf("successes = %d, want 1", successes.Load())
		}
	})
}

func openAuthRedisClient(t *testing.T, prefix string) (*redis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	host, portText, err := net.SplitHostPort(mr.Addr())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("Atoi port: %v", err)
	}
	mgr, err := redis.Open(context.Background(), redis.Config{
		Default: "default",
		Connections: map[string]redis.ConnectionConfig{
			"default": {
				Mode:          "standalone",
				Host:          host,
				Port:          port,
				Prefix:        prefix,
				PoolSize:      10,
				DialTimeout:   time.Second,
				ReadTimeout:   time.Second,
				WriteTimeout:  time.Second,
				SlowThreshold: time.Millisecond,
			},
		},
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("redis.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr.Default(), mr
}
