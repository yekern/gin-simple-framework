package queue

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/yekern/gin-simple-framework/redis"
)

func queueRedisConnection(addr, prefix string) redis.ConnectionConfig {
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

func openQueueRedisManager(t *testing.T, defaultName string, connections map[string]redis.ConnectionConfig) *redis.Manager {
	t.Helper()
	mgr, err := redis.Open(context.Background(), redis.Config{
		Default:     defaultName,
		Connections: connections,
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("redis.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr
}

func newRedisQueueTestDriver(t *testing.T, prefix string) (*RedisDriver, *redis.Client, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	mgr := openQueueRedisManager(t, "default", map[string]redis.ConnectionConfig{
		"default": queueRedisConnection(mr.Addr(), prefix),
	})
	client := mgr.Default()
	return NewRedisDriver(client), client, mr
}

func rawList(t *testing.T, client *redis.Client, key string) []string {
	t.Helper()
	values, err := client.Raw().LRange(context.Background(), key, 0, -1).Result()
	if err != nil {
		t.Fatalf("LRange(%s): %v", key, err)
	}
	return values
}

func rawZCard(t *testing.T, client *redis.Client, key string) int64 {
	t.Helper()
	n, err := client.Raw().ZCard(context.Background(), key).Result()
	if err != nil {
		t.Fatalf("ZCard(%s): %v", key, err)
	}
	return n
}

func rawZScore(t *testing.T, client *redis.Client, key, member string) float64 {
	t.Helper()
	score, err := client.Raw().ZScore(context.Background(), key, member).Result()
	if err != nil {
		t.Fatalf("ZScore(%s,%s): %v", key, member, err)
	}
	return score
}

func rawHGet(t *testing.T, client *redis.Client, key, field string) string {
	t.Helper()
	value, err := client.Raw().HGet(context.Background(), key, field).Result()
	if err != nil {
		t.Fatalf("HGet(%s,%s): %v", key, field, err)
	}
	return value
}

func rawExists(t *testing.T, client *redis.Client, keys ...string) int64 {
	t.Helper()
	n, err := client.Raw().Exists(context.Background(), keys...).Result()
	if err != nil {
		t.Fatalf("Exists(%v): %v", keys, err)
	}
	return n
}

func setZScore(t *testing.T, client *redis.Client, key, member string, score float64) {
	t.Helper()
	if err := client.Raw().ZAdd(context.Background(), key, goredis.Z{Score: score, Member: member}).Err(); err != nil {
		t.Fatalf("ZAdd(%s,%s): %v", key, member, err)
	}
}

func TestRedisDriver(t *testing.T) {
	ctx := context.Background()

	t.Run("built-in driver Open uses named connection", func(t *testing.T) {
		defaultMini := miniredis.RunT(t)
		queueMini := miniredis.RunT(t)
		mgr := openQueueRedisManager(t, "default", map[string]redis.ConnectionConfig{
			"default": queueRedisConnection(defaultMini.Addr(), ""),
			"queue":   queueRedisConnection(queueMini.Addr(), ""),
		})

		env := queueTestEnv(t, map[string]string{
			"QUEUE_DRIVER":           "redis",
			"QUEUE_REDIS_CONNECTION": "queue",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		q, err := Open(cfg, Dependencies{Redis: mgr}, corePlainJob{})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, ok := q.driver.(*RedisDriver); !ok {
			t.Fatalf("driver type = %T, want *RedisDriver", q.driver)
		}

		id, err := q.Dispatch(ctx, corePlainJob{Name: "alice", Count: 1})
		if err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if !coreIDPattern.MatchString(id) {
			t.Fatalf("id = %q", id)
		}
		queueClient, err := mgr.Client("queue")
		if err != nil {
			t.Fatalf("Client(queue): %v", err)
		}
		if queueMini.Exists("queues:{default}:payloads") == false {
			t.Fatalf("job was not stored in the selected redis connection; keys=%v", queueMini.Keys())
		}
		if len(defaultMini.Keys()) != 0 {
			t.Fatalf("default redis connection should be untouched, keys=%v", defaultMini.Keys())
		}
		payload := rawHGet(t, queueClient, "queues:{default}:payloads", id)
		envl := decodeCoreEnvelope(t, []byte(payload))
		if envl.ID != id || envl.Job != "corePlainJob" {
			t.Fatalf("stored envelope = %+v", envl)
		}

		sizes, err := q.Sizes(ctx, "default")
		if err != nil || sizes.Pending != 1 || sizes.Total() != 1 {
			t.Fatalf("Sizes = (%+v, %v), want pending 1", sizes, err)
		}
		if cleared, err := q.Clear(ctx, "default"); err != nil || cleared != 1 {
			t.Fatalf("Clear = (%d, %v), want (1, nil)", cleared, err)
		}

		if _, err := q.Dispatch(ctx, corePlainJob{Name: "bob"}); err != nil {
			t.Fatalf("Dispatch second: %v", err)
		}
		res, err := q.Worker().Work(ctx)
		if err != nil || !res.Processed || res.Outcome != OutcomeSucceeded {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		if queueMini.Exists("queues:{default}:payloads") {
			t.Fatalf("job not deleted after Work: keys=%v", queueMini.Keys())
		}
	})

	t.Run("built-in driver reports missing manager and unknown connection", func(t *testing.T) {
		cfg := coreBaseConfig("redis")
		cfg.RedisConnection = "default"
		_, err := Open(cfg, Dependencies{})
		assertErrorContains(t, err, "redis manager", "redis")

		mr := miniredis.RunT(t)
		mgr := openQueueRedisManager(t, "default", map[string]redis.ConnectionConfig{
			"default": queueRedisConnection(mr.Addr(), ""),
		})
		cfg.RedisConnection = "missing"
		_, err = Open(cfg, Dependencies{Redis: mgr})
		assertErrorContains(t, err, "redis connection", "missing")
	})

	t.Run("push stores key layout and reserve is FIFO", func(t *testing.T) {
		driver, client, _ := newRedisQueueTestDriver(t, "")
		if err := driver.Push(ctx, "high", "id-1", []byte(`{"n":1}`), 0); err != nil {
			t.Fatalf("Push id-1: %v", err)
		}
		if err := driver.Push(ctx, "high", "id-2", []byte(`{"n":2}`), time.Hour); err != nil {
			t.Fatalf("Push id-2: %v", err)
		}
		keys := redisKeys("high")
		fullPayloads := client.Key(keys.payloads)
		fullAvailable := client.Key(keys.available)
		fullDelayed := client.Key(keys.delayed)

		available := rawList(t, client, fullAvailable)
		if len(available) != 1 || available[0] != "id-1" {
			t.Fatalf("available = %v, want [id-1]", available)
		}
		if n := rawZCard(t, client, fullDelayed); n != 1 {
			t.Fatalf("delayed card = %d, want 1", n)
		}
		if score := rawZScore(t, client, fullDelayed, "id-2"); score <= float64(time.Now().UnixMilli()) {
			t.Fatalf("delayed score = %v, want future", score)
		}
		if got := rawHGet(t, client, fullPayloads, "id-1"); got != `{"n":1}` {
			t.Fatalf("payload id-1 = %q", got)
		}
		if got := rawHGet(t, client, fullPayloads, "id-2"); got != `{"n":2}` {
			t.Fatalf("payload id-2 = %q", got)
		}

		reserved, err := driver.Reserve(ctx, []string{"high"})
		if err != nil || reserved == nil {
			t.Fatalf("Reserve = (%v, %v)", reserved, err)
		}
		if reserved.Queue() != "high" || reserved.Attempts() != 1 || string(reserved.Payload()) != `{"n":1}` {
			t.Fatalf("reserved queue=%q attempts=%d payload=%q", reserved.Queue(), reserved.Attempts(), reserved.Payload())
		}
		if n := rawZCard(t, client, client.Key(keys.reserved)); n != 1 {
			t.Fatalf("reserved card = %d, want 1", n)
		}
		if score := rawZScore(t, client, client.Key(keys.reserved), "id-1"); score <= float64(time.Now().UnixMilli()) {
			t.Fatalf("reserved score = %v, want future lease", score)
		}
		if got := rawHGet(t, client, client.Key(keys.attempts), "id-1"); got != "1" {
			t.Fatalf("attempts id-1 = %q, want 1", got)
		}

		noJob, err := driver.Reserve(ctx, []string{"high"})
		if err != nil || noJob != nil {
			t.Fatalf("Reserve delayed-only = (%v, %v)", noJob, err)
		}

		setZScore(t, client, fullDelayed, "id-2", 0)
		delayedReserved, err := driver.Reserve(ctx, []string{"high"})
		if err != nil || delayedReserved == nil {
			t.Fatalf("Reserve due delayed = (%v, %v)", delayedReserved, err)
		}
		if delayedReserved.Attempts() != 1 || string(delayedReserved.Payload()) != `{"n":2}` {
			t.Fatalf("delayed reserved attempts=%d payload=%q", delayedReserved.Attempts(), delayedReserved.Payload())
		}
		if n := rawZCard(t, client, fullDelayed); n != 0 {
			t.Fatalf("delayed card after due reserve = %d, want 0", n)
		}

		for _, id := range []string{"id-3", "id-4"} {
			if err := driver.Push(ctx, "high", id, []byte(id), 0); err != nil {
				t.Fatalf("Push %s: %v", id, err)
			}
		}
		for _, want := range []string{"id-3", "id-4"} {
			r, err := driver.Reserve(ctx, []string{"high"})
			if err != nil || r == nil || string(r.Payload()) != want {
				t.Fatalf("FIFO Reserve = (%v, %v), want payload %q", r, err, want)
			}
		}
	})

	t.Run("delayed migration moves at most 100 per reserve", func(t *testing.T) {
		driver, client, _ := newRedisQueueTestDriver(t, "")
		items := make([]PushItem, 101)
		for i := range items {
			items[i] = PushItem{
				ID:      fmt.Sprintf("job-%03d", i),
				Payload: []byte(fmt.Sprintf("p-%d", i)),
				Delay:   time.Hour,
			}
		}
		if err := driver.PushBulk(ctx, "bulk", items); err != nil {
			t.Fatalf("PushBulk: %v", err)
		}
		keys := redisKeys("bulk")
		fullDelayed := client.Key(keys.delayed)
		if n := rawZCard(t, client, fullDelayed); n != 101 {
			t.Fatalf("delayed card = %d, want 101", n)
		}
		for i := range items {
			setZScore(t, client, fullDelayed, fmt.Sprintf("job-%03d", i), 0)
		}
		reserved, err := driver.Reserve(ctx, []string{"bulk"})
		if err != nil || reserved == nil {
			t.Fatalf("Reserve = (%v, %v)", reserved, err)
		}
		if reserved.Attempts() != 1 {
			t.Fatalf("attempts = %d", reserved.Attempts())
		}
		if available := rawList(t, client, client.Key(keys.available)); len(available) != 99 {
			t.Fatalf("available after reserve = %d, want 99", len(available))
		}
		if remaining := rawZCard(t, client, fullDelayed); remaining != 1 {
			t.Fatalf("remaining delayed = %d, want 1", remaining)
		}
		if members, err := client.Raw().ZRange(ctx, fullDelayed, 0, -1).Result(); err != nil || len(members) != 1 || members[0] != "job-100" {
			t.Fatalf("remaining delayed members = %v, err=%v", members, err)
		}
		if payloads, err := client.Raw().HLen(ctx, client.Key(keys.payloads)).Result(); err != nil || payloads != 101 {
			t.Fatalf("payloads len = %d, err=%v", payloads, err)
		}
	})

	t.Run("bulk pusher chunks and honors prefix", func(t *testing.T) {
		driver, client, _ := newRedisQueueTestDriver(t, "app")
		many := make([]PushItem, 1001)
		for i := range many {
			many[i] = PushItem{ID: fmt.Sprintf("bulk-%04d", i), Payload: []byte("p")}
		}
		if err := driver.PushBulk(ctx, "bulk", many); err != nil {
			t.Fatalf("PushBulk many: %v", err)
		}
		keys := redisKeys("bulk")
		if got := rawList(t, client, client.Key(keys.available)); len(got) != 1001 {
			t.Fatalf("available len = %d, want 1001", len(got))
		}
		if payloads, err := client.Raw().HLen(ctx, client.Key(keys.payloads)).Result(); err != nil || payloads != 1001 {
			t.Fatalf("payloads len = %d, err=%v", payloads, err)
		}

		if err := driver.PushBulk(ctx, "mixed", []PushItem{
			{ID: "now-1", Payload: []byte("a"), Delay: 0},
			{ID: "later-1", Payload: []byte("b"), Delay: time.Minute},
		}); err != nil {
			t.Fatalf("PushBulk mixed: %v", err)
		}
		mixedKeys := redisKeys("mixed")
		if got := rawList(t, client, client.Key(mixedKeys.available)); len(got) != 1 || got[0] != "now-1" {
			t.Fatalf("mixed available = %v", got)
		}
		if n := rawZCard(t, client, client.Key(mixedKeys.delayed)); n != 1 {
			t.Fatalf("mixed delayed = %d, want 1", n)
		}
		if err := driver.Push(ctx, "pref", "p-1", []byte("payload"), 0); err != nil {
			t.Fatalf("Push prefixed: %v", err)
		}
		prefKeys := redisKeys("pref")
		if got := rawList(t, client, "app:queues:{pref}:available"); len(got) != 1 || got[0] != "p-1" {
			t.Fatalf("prefixed raw available = %v", got)
		}
		if got := rawList(t, client, client.Key(prefKeys.available)); len(got) != 1 {
			t.Fatalf("client.Key prefixed available = %v", got)
		}
		reserved, err := driver.Reserve(ctx, []string{"pref"})
		if err != nil || reserved == nil || string(reserved.Payload()) != "payload" {
			t.Fatalf("prefixed Reserve = (%v, %v)", reserved, err)
		}
	})

	t.Run("clear and sizes count queue state", func(t *testing.T) {
		driver, client, _ := newRedisQueueTestDriver(t, "")
		// Push j0 first so Reserve leases it; j3 stays available and j2 is delayed.
		if err := driver.Push(ctx, "q1", "j0", []byte("0"), 0); err != nil {
			t.Fatalf("Push j0: %v", err)
		}
		if err := driver.Push(ctx, "q1", "j2", []byte("2"), time.Hour); err != nil {
			t.Fatalf("Push j2: %v", err)
		}
		if err := driver.Push(ctx, "q1", "j3", []byte("3"), 0); err != nil {
			t.Fatalf("Push j3: %v", err)
		}
		if err := driver.Push(ctx, "q2", "other", []byte("o"), 0); err != nil {
			t.Fatalf("Push other: %v", err)
		}
		first, err := driver.Reserve(ctx, []string{"q1"})
		if err != nil || first == nil || string(first.Payload()) != "0" {
			t.Fatalf("Reserve j0 = (%v, %v)", first, err)
		}

		keys := redisKeys("q1")
		sizes, err := driver.Sizes(ctx, "q1")
		if err != nil {
			t.Fatalf("Sizes: %v", err)
		}
		if sizes != (Sizes{Pending: 1, Delayed: 1, Reserved: 1}) || sizes.Total() != 3 {
			t.Fatalf("Sizes = %+v total=%d", sizes, sizes.Total())
		}

		setZScore(t, client, client.Key(keys.delayed), "j2", 0)
		sizes, err = driver.Sizes(ctx, "q1")
		if err != nil || sizes != (Sizes{Pending: 2, Delayed: 0, Reserved: 1}) {
			t.Fatalf("Sizes due delayed = (%+v, %v)", sizes, err)
		}
		setZScore(t, client, client.Key(keys.reserved), "j0", 0)
		sizes, err = driver.Sizes(ctx, "q1")
		if err != nil || sizes != (Sizes{Pending: 3, Delayed: 0, Reserved: 0}) {
			t.Fatalf("Sizes expired reserved = (%+v, %v)", sizes, err)
		}

		cleared, err := driver.Clear(ctx, "q1")
		if err != nil || cleared != 3 {
			t.Fatalf("Clear = (%d, %v), want (3, nil)", cleared, err)
		}
		if rawExists(t, client, keys.available, keys.delayed, keys.reserved, keys.payloads, keys.attempts) != 0 {
			t.Fatalf("Clear left keys behind")
		}
		if cleared, err := driver.Clear(ctx, "q1"); err != nil || cleared != 0 {
			t.Fatalf("second Clear = (%d, %v), want (0, nil)", cleared, err)
		}
		otherKeys := redisKeys("q2")
		if got := rawList(t, client, client.Key(otherKeys.available)); len(got) != 1 || got[0] != "other" {
			t.Fatalf("Clear affected other queue: %v", got)
		}
	})

	t.Run("nil client returns errors", func(t *testing.T) {
		driver := NewRedisDriver(nil)
		if err := driver.Push(ctx, "q", "id", []byte("p"), 0); err == nil {
			t.Fatal("Push with nil client succeeded")
		}
		if err := driver.PushBulk(ctx, "q", []PushItem{{ID: "id", Payload: []byte("p")}}); err == nil {
			t.Fatal("PushBulk with nil client succeeded")
		}
		if _, err := driver.Reserve(ctx, []string{"q"}); err == nil {
			t.Fatal("Reserve with nil client succeeded")
		}
		if _, err := driver.Clear(ctx, "q"); err == nil {
			t.Fatal("Clear with nil client succeeded")
		}
		if _, err := driver.Sizes(ctx, "q"); err == nil {
			t.Fatal("Sizes with nil client succeeded")
		}
	})
}

func TestRedisReserveExpiredLeaseBatch(t *testing.T) {
	ctx := context.Background()
	driver, client, _ := newRedisQueueTestDriver(t, "")
	queue := "emails"
	keys := redisKeys(queue)

	const total = 250
	for i := range total {
		id := fmt.Sprintf("job-%03d", i)
		if err := driver.Push(ctx, queue, id, []byte("payload-"+id), 0); err != nil {
			t.Fatalf("Push(%s): %v", id, err)
		}
	}
	for i := range total {
		reserved, err := driver.Reserve(ctx, []string{queue})
		if err != nil || reserved == nil {
			t.Fatalf("initial Reserve %d = %v, %v", i, reserved, err)
		}
	}
	if n := rawZCard(t, client, keys.reserved); n != total {
		t.Fatalf("reserved after leasing = %d, want %d", n, total)
	}

	members, err := client.Raw().ZRange(ctx, keys.reserved, 0, -1).Result()
	if err != nil {
		t.Fatalf("ZRange: %v", err)
	}
	expiredAt := time.Now().Add(-time.Minute).UnixMilli()
	for _, id := range members {
		setZScore(t, client, keys.reserved, id, float64(expiredAt))
	}

	first, err := driver.Reserve(ctx, []string{queue})
	if err != nil || first == nil {
		t.Fatalf("Reserve after expiry = %v, %v", first, err)
	}
	if got := rawZCard(t, client, keys.reserved); got != total-100+1 {
		t.Fatalf("reserved after first batch = %d, want %d (only 100 recycled)", got, total-100+1)
	}
	if got := len(rawList(t, client, keys.available)); got != 99 {
		t.Fatalf("available after first batch = %d, want 99", got)
	}

	seen := make(map[string]bool, total)
	record := func(reserved Reserved) {
		t.Helper()
		if reserved.Attempts() != 2 {
			t.Fatalf("attempts = %d, want 2", reserved.Attempts())
		}
		payload := string(reserved.Payload())
		if !strings.HasPrefix(payload, "payload-job-") {
			t.Fatalf("payload = %q", payload)
		}
		if seen[payload] {
			t.Fatalf("duplicate payload %q", payload)
		}
		seen[payload] = true
		if ok, err := reserved.Delete(ctx); err != nil || !ok {
			t.Fatalf("Delete: %v, %v", ok, err)
		}
	}
	record(first)
	for {
		reserved, err := driver.Reserve(ctx, []string{queue})
		if err != nil {
			t.Fatalf("Reserve: %v", err)
		}
		if reserved == nil {
			break
		}
		record(reserved)
	}
	if len(seen) != total {
		t.Fatalf("reserved %d distinct jobs, want %d", len(seen), total)
	}
	if n := rawZCard(t, client, keys.reserved); n != 0 {
		t.Fatalf("reserved left = %d, want 0", n)
	}
	if got := len(rawList(t, client, keys.available)); got != 0 {
		t.Fatalf("available left = %d, want 0", got)
	}
}

func TestDriverLease(t *testing.T) {
	ctx := context.Background()

	t.Run("redis renew extends lease and loses after expiry", func(t *testing.T) {
		driver, client, _ := newRedisQueueTestDriver(t, "")
		if err := driver.Push(ctx, "lease", "id-lease", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		reserved, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || reserved == nil || reserved.Attempts() != 1 {
			t.Fatalf("Reserve = (%v, %v)", reserved, err)
		}
		keys := redisKeys("lease")
		fullReserved := client.Key(keys.reserved)
		before := rawZScore(t, client, fullReserved, "id-lease")
		time.Sleep(2 * time.Millisecond)
		renewed, err := reserved.Renew(ctx)
		if err != nil || !renewed {
			t.Fatalf("Renew = (%v, %v), want true", renewed, err)
		}
		after := rawZScore(t, client, fullReserved, "id-lease")
		if after <= before {
			t.Fatalf("renew did not extend lease: before=%v after=%v", before, after)
		}

		setZScore(t, client, fullReserved, "id-lease", 0)
		if renewed, err := reserved.Renew(ctx); err != nil || renewed {
			t.Fatalf("Renew after expiry = (%v, %v), want false", renewed, err)
		}
		if deleted, err := reserved.Delete(ctx); err != nil || deleted {
			t.Fatalf("Delete after expiry = (%v, %v), want false", deleted, err)
		}
		if released, err := reserved.Release(ctx, 0); err != nil || released {
			t.Fatalf("Release after expiry = (%v, %v), want false", released, err)
		}
	})

	t.Run("redis expired lease reclaims with incremented attempts", func(t *testing.T) {
		driver, client, _ := newRedisQueueTestDriver(t, "")
		if err := driver.Push(ctx, "lease", "id-reclaim", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		first, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || first == nil || first.Attempts() != 1 {
			t.Fatalf("first Reserve = (%v, %v)", first, err)
		}
		keys := redisKeys("lease")
		setZScore(t, client, client.Key(keys.reserved), "id-reclaim", 0)

		second, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || second == nil {
			t.Fatalf("second Reserve = (%v, %v)", second, err)
		}
		if second.Attempts() != 2 || string(second.Payload()) != "payload" {
			t.Fatalf("second reserved attempts=%d payload=%q", second.Attempts(), second.Payload())
		}
		if deleted, err := first.Delete(ctx); err != nil || deleted {
			t.Fatalf("stale Delete = (%v, %v), want false", deleted, err)
		}
		if released, err := first.Release(ctx, 0); err != nil || released {
			t.Fatalf("stale Release = (%v, %v), want false", released, err)
		}
		if deleted, err := second.Delete(ctx); err != nil || !deleted {
			t.Fatalf("second Delete = (%v, %v), want true", deleted, err)
		}
		if left, err := driver.Reserve(ctx, []string{"lease"}); err != nil || left != nil {
			t.Fatalf("Reserve after Delete = (%v, %v), want nil", left, err)
		}
	})

	t.Run("redis release preserves attempts and delay", func(t *testing.T) {
		driver, client, _ := newRedisQueueTestDriver(t, "")
		if err := driver.Push(ctx, "lease", "id-release", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		first, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || first == nil || first.Attempts() != 1 {
			t.Fatalf("first Reserve = (%v, %v)", first, err)
		}
		if released, err := first.Release(ctx, 0); err != nil || !released {
			t.Fatalf("Release immediate = (%v, %v)", released, err)
		}
		second, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || second == nil || second.Attempts() != 2 {
			t.Fatalf("second Reserve = (%v, %v)", second, err)
		}
		if released, err := second.Release(ctx, time.Hour); err != nil || !released {
			t.Fatalf("Release delayed = (%v, %v)", released, err)
		}
		keys := redisKeys("lease")
		fullDelayed := client.Key(keys.delayed)
		if n := rawZCard(t, client, fullDelayed); n != 1 {
			t.Fatalf("delayed card = %d, want 1", n)
		}
		if score := rawZScore(t, client, fullDelayed, "id-release"); score <= float64(time.Now().UnixMilli()) {
			t.Fatalf("delayed score = %v, want future", score)
		}
		if available := rawList(t, client, client.Key(keys.available)); len(available) != 0 {
			t.Fatalf("available = %v, want empty", available)
		}
		setZScore(t, client, fullDelayed, "id-release", 0)
		third, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || third == nil || third.Attempts() != 3 {
			t.Fatalf("third Reserve = (%v, %v)", third, err)
		}
		if deleted, err := third.Delete(ctx); err != nil || !deleted {
			t.Fatalf("third Delete = (%v, %v)", deleted, err)
		}
		if size, err := driver.Sizes(ctx, "lease"); err != nil || size != (Sizes{}) {
			t.Fatalf("Sizes after delete = (%+v, %v), want zero", size, err)
		}
	})

	t.Run("redis concurrent reserve leases once", func(t *testing.T) {
		driver, _, _ := newRedisQueueTestDriver(t, "")
		if err := driver.Push(ctx, "lease", "id-once", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		const workers = 8
		results := make(chan Reserved, workers)
		errs := make(chan error, workers)
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				reserved, err := driver.Reserve(ctx, []string{"lease"})
				if err != nil {
					errs <- err
					return
				}
				results <- reserved
			}()
		}
		wg.Wait()
		close(results)
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent Reserve: %v", err)
		}
		var winners []Reserved
		for reserved := range results {
			if reserved != nil {
				winners = append(winners, reserved)
			}
		}
		if len(winners) != 1 {
			t.Fatalf("reserve winners = %d, want 1", len(winners))
		}
		if winners[0].Attempts() != 1 || string(winners[0].Payload()) != "payload" {
			t.Fatalf("winner attempts=%d payload=%q", winners[0].Attempts(), winners[0].Payload())
		}
		if deleted, err := winners[0].Delete(ctx); err != nil || !deleted {
			t.Fatalf("winner Delete = (%v, %v)", deleted, err)
		}
	})

	t.Run("redis prefix keeps queue keys together", func(t *testing.T) {
		driver, client, _ := newRedisQueueTestDriver(t, "app")
		if err := driver.Push(ctx, "lease", "id-pref", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		keys := redisKeys("lease")
		fullAvailable := client.Key(keys.available)
		if !strings.HasPrefix(fullAvailable, "app:queues:{lease}:") {
			t.Fatalf("prefixed key = %q", fullAvailable)
		}
		reserved, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || reserved == nil {
			t.Fatalf("Reserve prefixed = (%v, %v)", reserved, err)
		}
		if deleted, err := reserved.Delete(ctx); err != nil || !deleted {
			t.Fatalf("Delete prefixed = (%v, %v)", deleted, err)
		}
	})

	t.Run("database renew extends lease and loses after expiry", func(t *testing.T) {
		driver, db := newDatabaseQueueTestDriver(t, "")
		if err := driver.Push(ctx, "lease", "id-db-lease", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		reserved, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || reserved == nil || reserved.Attempts() != 1 {
			t.Fatalf("Reserve = (%v, %v)", reserved, err)
		}
		before := databaseReservedUntil(t, db, "queue_jobs", "id-db-lease")
		if !before.Valid {
			t.Fatal("reserved_until is NULL after Reserve")
		}
		time.Sleep(2 * time.Millisecond)
		if renewed, err := reserved.Renew(ctx); err != nil || !renewed {
			t.Fatalf("Renew = (%v, %v), want true", renewed, err)
		}
		after := databaseReservedUntil(t, db, "queue_jobs", "id-db-lease")
		if !after.Valid || after.Int64 <= before.Int64 {
			t.Fatalf("renew did not extend lease: before=%+v after=%+v", before, after)
		}

		setDatabaseReservedUntil(t, db, "queue_jobs", "id-db-lease", 0)
		if renewed, err := reserved.Renew(ctx); err != nil || renewed {
			t.Fatalf("Renew after expiry = (%v, %v), want false", renewed, err)
		}
		if deleted, err := reserved.Delete(ctx); err != nil || deleted {
			t.Fatalf("Delete after expiry = (%v, %v), want false", deleted, err)
		}
		if released, err := reserved.Release(ctx, 0); err != nil || released {
			t.Fatalf("Release after expiry = (%v, %v), want false", released, err)
		}
	})

	t.Run("database expired lease reclaims with incremented attempts", func(t *testing.T) {
		driver, db := newDatabaseQueueTestDriver(t, "")
		if err := driver.Push(ctx, "lease", "id-db-reclaim", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		first, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || first == nil || first.Attempts() != 1 {
			t.Fatalf("first Reserve = (%v, %v)", first, err)
		}
		setDatabaseReservedUntil(t, db, "queue_jobs", "id-db-reclaim", 0)

		second, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || second == nil || second.Attempts() != 2 || string(second.Payload()) != "payload" {
			t.Fatalf("second Reserve = (%v, %v)", second, err)
		}
		if deleted, err := first.Delete(ctx); err != nil || deleted {
			t.Fatalf("stale Delete = (%v, %v), want false", deleted, err)
		}
		if released, err := first.Release(ctx, 0); err != nil || released {
			t.Fatalf("stale Release = (%v, %v), want false", released, err)
		}
		if deleted, err := second.Delete(ctx); err != nil || !deleted {
			t.Fatalf("second Delete = (%v, %v), want true", deleted, err)
		}
		if left, err := driver.Reserve(ctx, []string{"lease"}); err != nil || left != nil {
			t.Fatalf("Reserve after Delete = (%v, %v), want nil", left, err)
		}
	})

	t.Run("database release preserves attempts and delay", func(t *testing.T) {
		driver, db := newDatabaseQueueTestDriver(t, "")
		if err := driver.Push(ctx, "lease", "id-db-release", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		first, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || first == nil || first.Attempts() != 1 {
			t.Fatalf("first Reserve = (%v, %v)", first, err)
		}
		if released, err := first.Release(ctx, 0); err != nil || !released {
			t.Fatalf("Release immediate = (%v, %v)", released, err)
		}
		second, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || second == nil || second.Attempts() != 2 {
			t.Fatalf("second Reserve = (%v, %v)", second, err)
		}
		if released, err := second.Release(ctx, time.Hour); err != nil || !released {
			t.Fatalf("Release delayed = (%v, %v)", released, err)
		}
		if got := databaseReservedUntil(t, db, "queue_jobs", "id-db-release"); got.Valid {
			t.Fatalf("reserved_until after release = %+v, want NULL", got)
		}
		var availableAt int64
		if err := db.Raw("SELECT available_at FROM queue_jobs WHERE id = ?", "id-db-release").Row().Scan(&availableAt); err != nil {
			t.Fatalf("scan available_at: %v", err)
		}
		if availableAt <= time.Now().UnixMilli() {
			t.Fatalf("available_at = %d, want future", availableAt)
		}
		setDatabaseAvailableAt(t, db, "queue_jobs", "id-db-release", 0)
		third, err := driver.Reserve(ctx, []string{"lease"})
		if err != nil || third == nil || third.Attempts() != 3 {
			t.Fatalf("third Reserve = (%v, %v)", third, err)
		}
		if deleted, err := third.Delete(ctx); err != nil || !deleted {
			t.Fatalf("third Delete = (%v, %v)", deleted, err)
		}
		if size, err := driver.Sizes(ctx, "lease"); err != nil || size != (Sizes{}) {
			t.Fatalf("Sizes after delete = (%+v, %v), want zero", size, err)
		}
	})
}
