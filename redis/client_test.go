package redis

import (
	"errors"
	"reflect"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
)

func openTestManager(t *testing.T, values map[string]string) (*Manager, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	host, port := splitRedisAddr(t, mr.Addr())
	envValues := map[string]string{
		"REDIS_HOST": host,
		"REDIS_PORT": strconv.Itoa(port),
	}
	for key, value := range values {
		envValues[key] = value
	}
	env := redisTestEnv(t, envValues)
	cfg := ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		t.Fatalf("env.Err = %v", err)
	}
	mgr, err := Open(t.Context(), cfg, nil)
	if err != nil {
		t.Fatalf("Open = %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr, mr
}

func openTestClient(t *testing.T, prefix string) (*Client, *miniredis.Miniredis, *Manager) {
	t.Helper()
	mgr, mr := openTestManager(t, map[string]string{"REDIS_PREFIX": prefix})
	return mgr.Default(), mr, mgr
}

func sortedStrings(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}

func TestPrefix(t *testing.T) {
	cases := []struct {
		name   string
		prefix string
		key    string
		want   string
	}{
		{"prefix adds colon", "app", "user:1", "app:user:1"},
		{"already prefixed still gets another layer", "app", "app:user:1", "app:app:user:1"},
		{"similar prefix is prepended", "app", "apple", "app:apple"},
		{"surrounding spaces and trailing colon trimmed", "  app : ", "user:1", "app:user:1"},
		{"multiple trailing colons trimmed", "app::", "user:1", "app:user:1"},
		{"empty prefix leaves key unchanged", "", "user:1", "user:1"},
		{"blank prefix leaves key unchanged", "   ", "user:1", "user:1"},
		{"colon-only prefix leaves key unchanged", "::", "user:1", "user:1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _, _ := openTestClient(t, tc.prefix)
			if got := client.Key(tc.key); got != tc.want {
				t.Fatalf("Key(%q) = %q, want %q", tc.key, got, tc.want)
			}
		})
	}

	t.Run("wrapper commands use prefix and Raw does not", func(t *testing.T) {
		client, mr, _ := openTestClient(t, "app")
		ctx := t.Context()

		if err := client.Set(ctx, "user:1", "tom", 0); err != nil {
			t.Fatalf("Set = %v", err)
		}
		if got, err := mr.Get("app:user:1"); err != nil || got != "tom" {
			t.Fatalf("mr.Get(app:user:1) = %q, %v", got, err)
		}

		if err := client.Raw().Set(ctx, "raw-key", "v", 0).Err(); err != nil {
			t.Fatalf("Raw Set = %v", err)
		}
		if got, err := mr.Get("raw-key"); err != nil || got != "v" {
			t.Fatalf("mr.Get(raw-key) = %q, %v", got, err)
		}
		if _, err := client.Get(ctx, "raw-key"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("wrapper Get(raw-key) error = %v, want ErrNotFound", err)
		}
		if got, err := client.Raw().Get(ctx, "raw-key").Result(); err != nil || got != "v" {
			t.Fatalf("Raw Get(raw-key) = %q, %v", got, err)
		}
	})

	t.Run("wrapped commands always layer prefix even when key looks prefixed", func(t *testing.T) {
		client, mr, _ := openTestClient(t, "app")
		ctx := t.Context()

		if err := client.Set(ctx, "app:user:1", "tom", 0); err != nil {
			t.Fatalf("Set = %v", err)
		}
		if got, err := mr.Get("app:app:user:1"); err != nil || got != "tom" {
			t.Fatalf("layered value = %q, %v", got, err)
		}
		if mr.Exists("app:user:1") {
			t.Fatal("single-layer key should not be written")
		}

		lock, err := client.Lock("app:lock", time.Minute)
		if err != nil {
			t.Fatalf("Lock = %v", err)
		}
		if lock.key != "app:app:lock" {
			t.Fatalf("lock key = %q, want app:app:lock", lock.key)
		}
		if ok, err := lock.Acquire(ctx); err != nil || !ok {
			t.Fatalf("Acquire = %v, %v", ok, err)
		}
		if !mr.Exists("app:app:lock") {
			t.Fatal("lock was not stored under layered key")
		}

		result, err := client.Eval(ctx, `return {KEYS[1]}`, []string{"app:eval"})
		if err != nil {
			t.Fatalf("Eval = %v", err)
		}
		if want := []any{"app:app:eval"}; !reflect.DeepEqual(result, want) {
			t.Fatalf("Eval result = %#v, want %#v", result, want)
		}

		script := NewScript(`return redis.call("SET", KEYS[1], ARGV[1])`)
		if result, err := client.RunScript(ctx, script, []string{"app:script"}, "v"); err != nil || result != "OK" {
			t.Fatalf("RunScript = %#v, %v", result, err)
		}
		if got, _ := mr.Get("app:app:script"); got != "v" {
			t.Fatalf("script value = %q, want v", got)
		}

		seedSingle := "app:user:single"
		seedLayered := "app:app:user:1"
		if err := mr.Set(seedSingle, "single"); err != nil {
			t.Fatalf("seed single: %v", err)
		}
		if err := mr.Set(seedLayered, "layered"); err != nil {
			t.Fatalf("seed layered: %v", err)
		}
		var scanned []string
		for key, err := range client.Scan(ctx, "app:user:*", 10) {
			if err != nil {
				t.Fatalf("Scan = %v", err)
			}
			scanned = append(scanned, key)
		}
		if want := []string{"app:user:1"}; !reflect.DeepEqual(scanned, want) {
			t.Fatalf("Scan result = %v, want %v", scanned, want)
		}
		if got, err := client.Get(ctx, scanned[0]); err != nil || got != "layered" {
			t.Fatalf("Get on scanned key = %q, %v", got, err)
		}
	})

	t.Run("each named connection uses its own prefix", func(t *testing.T) {
		mgr, mr := openTestManager(t, map[string]string{
			"REDIS_CONNECTIONS":    "cache,queue",
			"REDIS_CACHE_PREFIX":   "cache",
			"REDIS_QUEUE_PREFIX":   " queue: ",
			"REDIS_CACHE_PASSWORD": "",
		})
		cache, err := mgr.Client("cache")
		if err != nil {
			t.Fatalf("Client(cache) = %v", err)
		}
		queue, err := mgr.Client("queue")
		if err != nil {
			t.Fatalf("Client(queue) = %v", err)
		}
		ctx := t.Context()
		if err := cache.Set(ctx, "k", "c", 0); err != nil {
			t.Fatalf("cache Set = %v", err)
		}
		if err := queue.Set(ctx, "k", "q", 0); err != nil {
			t.Fatalf("queue Set = %v", err)
		}
		if got, _ := mr.Get("cache:k"); got != "c" {
			t.Fatalf("cache key = %q", got)
		}
		if got, _ := mr.Get("queue:k"); got != "q" {
			t.Fatalf("queue key = %q", got)
		}
	})
}

func TestStrings(t *testing.T) {
	client, mr, _ := openTestClient(t, "app")
	ctx := t.Context()

	t.Run("Get missing returns ErrNotFound", func(t *testing.T) {
		_, err := client.Get(ctx, "missing")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get error = %v, want ErrNotFound", err)
		}
	})

	t.Run("Set Get TTL Persist Expire", func(t *testing.T) {
		if err := client.Set(ctx, "k", "v", time.Minute); err != nil {
			t.Fatalf("Set = %v", err)
		}
		if got, err := client.Get(ctx, "k"); err != nil || got != "v" {
			t.Fatalf("Get = %q, %v", got, err)
		}
		if got, err := mr.Get("app:k"); err != nil || got != "v" {
			t.Fatalf("prefixed storage = %q, %v", got, err)
		}
		ttl, err := client.TTL(ctx, "k")
		if err != nil || ttl <= 0 || ttl > time.Minute {
			t.Fatalf("TTL = %v, %v", ttl, err)
		}
		if ok, err := client.Expire(ctx, "k", 2*time.Minute); err != nil || !ok {
			t.Fatalf("Expire = %v, %v", ok, err)
		}
		if ttl, err := client.TTL(ctx, "k"); err != nil || ttl <= time.Minute {
			t.Fatalf("TTL after Expire = %v, %v", ttl, err)
		}
		if ok, err := client.Persist(ctx, "k"); err != nil || !ok {
			t.Fatalf("Persist = %v, %v", ok, err)
		}
		if ttl, err := client.TTL(ctx, "k"); err != nil || ttl != time.Duration(-1) {
			t.Fatalf("TTL after Persist = %v, %v, want -1", ttl, err)
		}
	})

	t.Run("TTL special values", func(t *testing.T) {
		ttl, err := client.TTL(ctx, "missing-ttl")
		if err != nil || ttl != time.Duration(-2) {
			t.Fatalf("missing TTL = %v, %v, want -2", ttl, err)
		}
		if err := client.Set(ctx, "no-expiry", "v", 0); err != nil {
			t.Fatalf("Set = %v", err)
		}
		if ttl, err := client.TTL(ctx, "no-expiry"); err != nil || ttl != time.Duration(-1) {
			t.Fatalf("no-expiry TTL = %v, %v, want -1", ttl, err)
		}
		if err := client.Set(ctx, "negative-ttl", "v", -time.Second); err != nil {
			t.Fatalf("Set negative ttl = %v", err)
		}
		if ttl, err := client.TTL(ctx, "negative-ttl"); err != nil || ttl != time.Duration(-1) {
			t.Fatalf("negative ttl result = %v, %v, want no expiry", ttl, err)
		}
		if ok, err := client.Expire(ctx, "missing-expire", time.Second); err != nil || ok {
			t.Fatalf("Expire missing = %v, %v", ok, err)
		}
		if ok, err := client.Persist(ctx, "missing-persist"); err != nil || ok {
			t.Fatalf("Persist missing = %v, %v", ok, err)
		}
	})

	t.Run("SetNX", func(t *testing.T) {
		ok, err := client.SetNX(ctx, "nx", "a", time.Minute)
		if err != nil || !ok {
			t.Fatalf("first SetNX = %v, %v", ok, err)
		}
		ok, err = client.SetNX(ctx, "nx", "b", 0)
		if err != nil || ok {
			t.Fatalf("second SetNX = %v, %v", ok, err)
		}
		if got, err := client.Get(ctx, "nx"); err != nil || got != "a" {
			t.Fatalf("Get(nx) = %q, %v", got, err)
		}
		if ttl, err := client.TTL(ctx, "nx"); err != nil || ttl <= 0 {
			t.Fatalf("TTL(nx) = %v, %v", ttl, err)
		}
		ok, err = client.SetNX(ctx, "nx0", "v", 0)
		if err != nil || !ok {
			t.Fatalf("SetNX no ttl = %v, %v", ok, err)
		}
		if ttl, _ := client.TTL(ctx, "nx0"); ttl != time.Duration(-1) {
			t.Fatalf("SetNX no ttl TTL = %v", ttl)
		}
	})

	t.Run("GetDel", func(t *testing.T) {
		if err := client.Set(ctx, "gd", "v", 0); err != nil {
			t.Fatalf("Set = %v", err)
		}
		got, err := client.GetDel(ctx, "gd")
		if err != nil || got != "v" {
			t.Fatalf("GetDel = %q, %v", got, err)
		}
		if _, err := client.GetDel(ctx, "gd"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("second GetDel error = %v, want ErrNotFound", err)
		}
	})

	t.Run("MSet MGet Delete Exists", func(t *testing.T) {
		if err := client.MSet(ctx, map[string]any{"k1": "v1", "k2": "v2"}); err != nil {
			t.Fatalf("MSet = %v", err)
		}
		if got, _ := mr.Get("app:k1"); got != "v1" {
			t.Fatalf("prefixed k1 = %q", got)
		}
		values, err := client.MGet(ctx, "k1", "missing", "k2")
		if err != nil {
			t.Fatalf("MGet = %v", err)
		}
		want := []any{"v1", nil, "v2"}
		if !reflect.DeepEqual(values, want) {
			t.Fatalf("MGet = %#v, want %#v", values, want)
		}
		if ok, err := client.Exists(ctx, "k1"); err != nil || !ok {
			t.Fatalf("Exists k1 = %v, %v", ok, err)
		}
		if ok, err := client.Exists(ctx, "k2-missing"); err != nil || ok {
			t.Fatalf("Exists missing = %v, %v", ok, err)
		}
		deleted, err := client.Delete(ctx, "k1", "k2", "missing")
		if err != nil || deleted != 2 {
			t.Fatalf("Delete = %d, %v", deleted, err)
		}
		if ok, _ := client.Exists(ctx, "k1"); ok {
			t.Fatal("k1 still exists")
		}
		if ok, _ := client.Exists(ctx, "k2"); ok {
			t.Fatal("k2 still exists")
		}
	})

	t.Run("IncrBy and IncrByFloat", func(t *testing.T) {
		n, err := client.IncrBy(ctx, "counter", 5)
		if err != nil || n != 5 {
			t.Fatalf("IncrBy = %d, %v", n, err)
		}
		n, err = client.IncrBy(ctx, "counter", -2)
		if err != nil || n != 3 {
			t.Fatalf("IncrBy negative = %d, %v", n, err)
		}
		f, err := client.IncrByFloat(ctx, "float", 1.5)
		if err != nil || f != 1.5 {
			t.Fatalf("IncrByFloat = %v, %v", f, err)
		}
		f, err = client.IncrByFloat(ctx, "float", 0.25)
		if err != nil || f != 1.75 {
			t.Fatalf("IncrByFloat second = %v, %v", f, err)
		}
		if got, _ := mr.Get("app:counter"); got != "3" {
			t.Fatalf("prefixed counter = %q", got)
		}
	})
}

func TestCollections(t *testing.T) {
	client, mr, _ := openTestClient(t, "app")
	ctx := t.Context()

	t.Run("Hash", func(t *testing.T) {
		if _, err := client.HGet(ctx, "user:1", "name"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("HGet missing key error = %v", err)
		}
		if err := client.HSet(ctx, "user:1", map[string]any{"name": "tom", "age": 18}); err != nil {
			t.Fatalf("HSet = %v", err)
		}
		if got, err := client.HGet(ctx, "user:1", "name"); err != nil || got != "tom" {
			t.Fatalf("HGet = %q, %v", got, err)
		}
		if _, err := client.HGet(ctx, "user:1", "missing"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("HGet missing field error = %v", err)
		}
		values, err := client.HMGet(ctx, "user:1", "name", "missing", "age")
		if err != nil {
			t.Fatalf("HMGet = %v", err)
		}
		if want := []any{"tom", nil, "18"}; !reflect.DeepEqual(values, want) {
			t.Fatalf("HMGet = %#v, want %#v", values, want)
		}
		all, err := client.HGetAll(ctx, "user:1")
		if err != nil {
			t.Fatalf("HGetAll = %v", err)
		}
		if want := map[string]string{"name": "tom", "age": "18"}; !reflect.DeepEqual(all, want) {
			t.Fatalf("HGetAll = %#v, want %#v", all, want)
		}
		if ok, err := client.HExists(ctx, "user:1", "name"); err != nil || !ok {
			t.Fatalf("HExists = %v, %v", ok, err)
		}
		if ok, err := client.HExists(ctx, "user:1", "missing"); err != nil || ok {
			t.Fatalf("HExists missing = %v, %v", ok, err)
		}
		age, err := client.HIncrBy(ctx, "user:1", "age", 2)
		if err != nil || age != 20 {
			t.Fatalf("HIncrBy = %d, %v", age, err)
		}
		deleted, err := client.HDel(ctx, "user:1", "age", "missing")
		if err != nil || deleted != 1 {
			t.Fatalf("HDel = %d, %v", deleted, err)
		}
		if ok, _ := client.HExists(ctx, "user:1", "age"); ok {
			t.Fatal("age still exists")
		}
		if !mr.Exists("app:user:1") {
			t.Fatal("hash key is not prefixed")
		}
	})

	t.Run("Set", func(t *testing.T) {
		n, err := client.SAdd(ctx, "tags", "a", "b", "c")
		if err != nil || n != 3 {
			t.Fatalf("SAdd = %d, %v", n, err)
		}
		if n, err := client.SAdd(ctx, "tags", "a"); err != nil || n != 0 {
			t.Fatalf("SAdd duplicate = %d, %v", n, err)
		}
		if ok, err := client.SIsMember(ctx, "tags", "a"); err != nil || !ok {
			t.Fatalf("SIsMember a = %v, %v", ok, err)
		}
		if ok, err := client.SIsMember(ctx, "tags", "z"); err != nil || ok {
			t.Fatalf("SIsMember z = %v, %v", ok, err)
		}
		if card, err := client.SCard(ctx, "tags"); err != nil || card != 3 {
			t.Fatalf("SCard = %d, %v", card, err)
		}
		members, err := client.SMembers(ctx, "tags")
		if err != nil {
			t.Fatalf("SMembers = %v", err)
		}
		if got, want := sortedStrings(members), []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("SMembers = %v, want %v", got, want)
		}
		removed, err := client.SRem(ctx, "tags", "b", "z")
		if err != nil || removed != 1 {
			t.Fatalf("SRem = %d, %v", removed, err)
		}
		if card, _ := client.SCard(ctx, "tags"); card != 2 {
			t.Fatalf("SCard after SRem = %d", card)
		}
	})

	t.Run("ZSet", func(t *testing.T) {
		added, err := client.ZAdd(ctx, "rank",
			goredis.Z{Score: 1, Member: "a"},
			goredis.Z{Score: 2, Member: "b"},
			goredis.Z{Score: 3, Member: "c"},
		)
		if err != nil || added != 3 {
			t.Fatalf("ZAdd = %d, %v", added, err)
		}
		if score, ok, err := client.ZScore(ctx, "rank", "b"); err != nil || !ok || score != 2 {
			t.Fatalf("ZScore b = %v, %v, %v", score, ok, err)
		}
		if score, ok, err := client.ZScore(ctx, "rank", "missing"); err != nil || ok || score != 0 {
			t.Fatalf("ZScore missing member = %v, %v, %v", score, ok, err)
		}
		if score, ok, err := client.ZScore(ctx, "missing-rank", "a"); err != nil || ok || score != 0 {
			t.Fatalf("ZScore missing key = %v, %v, %v", score, ok, err)
		}
		score, err := client.ZIncrBy(ctx, "rank", 1.5, "a")
		if err != nil || score != 2.5 {
			t.Fatalf("ZIncrBy = %v, %v", score, err)
		}
		if score, ok, err := client.ZScore(ctx, "rank", "a"); err != nil || !ok || score != 2.5 {
			t.Fatalf("ZScore a = %v, %v, %v", score, ok, err)
		}
		members, err := client.ZRangeByScore(ctx, "rank", "2", "3")
		if err != nil {
			t.Fatalf("ZRangeByScore = %v", err)
		}
		if want := []string{"b", "a", "c"}; !reflect.DeepEqual(members, want) {
			t.Fatalf("ZRangeByScore = %v, want %v", members, want)
		}
		withScores, err := client.ZRangeByScoreWithScores(ctx, "rank", "-inf", "+inf")
		if err != nil {
			t.Fatalf("ZRangeByScoreWithScores = %v", err)
		}
		want := []goredis.Z{{Score: 2, Member: "b"}, {Score: 2.5, Member: "a"}, {Score: 3, Member: "c"}}
		if len(withScores) != len(want) {
			t.Fatalf("ZRangeByScoreWithScores = %#v", withScores)
		}
		for i := range want {
			if withScores[i] != want[i] {
				t.Fatalf("withScores[%d] = %#v, want %#v", i, withScores[i], want[i])
			}
		}
		if card, err := client.ZCard(ctx, "rank"); err != nil || card != 3 {
			t.Fatalf("ZCard = %d, %v", card, err)
		}
		removed, err := client.ZRem(ctx, "rank", "b", "missing")
		if err != nil || removed != 1 {
			t.Fatalf("ZRem = %d, %v", removed, err)
		}
		if card, _ := client.ZCard(ctx, "rank"); card != 2 {
			t.Fatalf("ZCard after ZRem = %d", card)
		}
		if !mr.Exists("app:rank") {
			t.Fatal("zset key is not prefixed")
		}
	})

	t.Run("List", func(t *testing.T) {
		pushed, err := client.LPush(ctx, "list", "a", "b")
		if err != nil || pushed != 2 {
			t.Fatalf("LPush = %d, %v", pushed, err)
		}
		pushed, err = client.RPush(ctx, "list", "c")
		if err != nil || pushed != 3 {
			t.Fatalf("RPush = %d, %v", pushed, err)
		}
		if n, err := client.LLen(ctx, "list"); err != nil || n != 3 {
			t.Fatalf("LLen = %d, %v", n, err)
		}
		if !mr.Exists("app:list") {
			t.Fatal("list key is not prefixed")
		}
		items, err := client.LRange(ctx, "list", 0, -1)
		if err != nil {
			t.Fatalf("LRange = %v", err)
		}
		if want := []string{"b", "a", "c"}; !reflect.DeepEqual(items, want) {
			t.Fatalf("LRange = %v, want %v", items, want)
		}
		if got, err := client.LIndex(ctx, "list", 1); err != nil || got != "a" {
			t.Fatalf("LIndex = %q, %v", got, err)
		}
		if _, err := client.LIndex(ctx, "list", 99); !errors.Is(err, ErrNotFound) {
			t.Fatalf("LIndex out of range error = %v", err)
		}
		if err := client.LTrim(ctx, "list", 0, 1); err != nil {
			t.Fatalf("LTrim = %v", err)
		}
		if items, _ := client.LRange(ctx, "list", 0, -1); !reflect.DeepEqual(items, []string{"b", "a"}) {
			t.Fatalf("LRange after LTrim = %v", items)
		}
		if got, err := client.LPop(ctx, "list"); err != nil || got != "b" {
			t.Fatalf("LPop = %q, %v", got, err)
		}
		if got, err := client.RPop(ctx, "list"); err != nil || got != "a" {
			t.Fatalf("RPop = %q, %v", got, err)
		}
		if n, _ := client.LLen(ctx, "list"); n != 0 {
			t.Fatalf("LLen after pops = %d", n)
		}
		if _, err := client.LPop(ctx, "missing-list"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("LPop missing error = %v", err)
		}
		if _, err := client.RPop(ctx, "missing-list"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("RPop missing error = %v", err)
		}
	})
}

func seedScanKeys(t *testing.T, mr *miniredis.Miniredis) {
	t.Helper()
	for _, key := range []string{
		"app:user:1", "app:user:2", "app:user:3",
		"app:order:1", "other:key", "appx:user:9",
	} {
		if err := mr.Set(key, "v"); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
}

func TestScan(t *testing.T) {
	t.Run("relative match returns stripped keys usable by wrapper methods", func(t *testing.T) {
		client, mr, _ := openTestClient(t, "app")
		seedScanKeys(t, mr)
		ctx := t.Context()

		var keys []string
		for key, err := range client.Scan(ctx, "user:*", 1) {
			if err != nil {
				t.Fatalf("Scan error = %v", err)
			}
			keys = append(keys, key)
		}
		got := sortedStrings(keys)
		want := []string{"user:1", "user:2", "user:3"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Scan(user:*) = %v, want %v", got, want)
		}

		value, err := client.Get(ctx, got[0])
		if err != nil || value != "v" {
			t.Fatalf("Get on scanned key = %q, %v", value, err)
		}
		deleted, err := client.Delete(ctx, got...)
		if err != nil || deleted != 3 {
			t.Fatalf("Delete scanned keys = %d, %v", deleted, err)
		}
		for _, key := range want {
			if mr.Exists("app:" + key) {
				t.Fatalf("scanned key %q still exists after Delete", key)
			}
		}
	})

	t.Run("empty match and default count scan all keys under prefix", func(t *testing.T) {
		client, mr, _ := openTestClient(t, "app")
		seedScanKeys(t, mr)
		ctx := t.Context()

		var keys []string
		for key, err := range client.Scan(ctx, "", 0) {
			if err != nil {
				t.Fatalf("Scan error = %v", err)
			}
			keys = append(keys, key)
		}
		got := sortedStrings(keys)
		want := []string{"order:1", "user:1", "user:2", "user:3"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Scan(\"\", 0) = %v, want %v", got, want)
		}
	})

	t.Run("early break stops iteration", func(t *testing.T) {
		client, mr, _ := openTestClient(t, "app")
		seedScanKeys(t, mr)
		var got []string
		for key, err := range client.Scan(t.Context(), "user:*", 1) {
			if err != nil {
				t.Fatalf("Scan error = %v", err)
			}
			got = append(got, key)
			break
		}
		if len(got) != 1 {
			t.Fatalf("early break collected %d keys, want 1", len(got))
		}
	})

	t.Run("errors are reported through err item", func(t *testing.T) {
		client, mr, mgr := openTestClient(t, "app")
		seedScanKeys(t, mr)
		if err := mgr.Close(); err != nil {
			t.Fatalf("Close = %v", err)
		}
		var scanErr error
		for _, err := range client.Scan(t.Context(), "user:*", 10) {
			if err != nil {
				scanErr = err
			}
		}
		if scanErr == nil {
			t.Fatal("Scan on closed client returned no error")
		}
	})
}

type jsonProfile struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

func TestJSON(t *testing.T) {
	client, mr, _ := openTestClient(t, "app")
	ctx := t.Context()

	t.Run("round trip with ttl", func(t *testing.T) {
		profile := jsonProfile{Name: "tom", Age: 18}
		if err := SetJSON(ctx, client, "user:1:profile", profile, time.Minute); err != nil {
			t.Fatalf("SetJSON = %v", err)
		}
		if raw, err := mr.Get("app:user:1:profile"); err != nil || raw != `{"name":"tom","age":18}` {
			t.Fatalf("stored JSON = %q, %v", raw, err)
		}
		got, ok, err := GetJSON[jsonProfile](ctx, client, "user:1:profile")
		if err != nil || !ok {
			t.Fatalf("GetJSON = %v, %v, %v", got, ok, err)
		}
		if got != profile {
			t.Fatalf("GetJSON = %+v, want %+v", got, profile)
		}
		ttl, err := client.TTL(ctx, "user:1:profile")
		if err != nil || ttl <= 0 || ttl > time.Minute {
			t.Fatalf("TTL = %v, %v", ttl, err)
		}
	})

	t.Run("missing key returns zero value and ok false", func(t *testing.T) {
		got, ok, err := GetJSON[jsonProfile](ctx, client, "missing-profile")
		if err != nil || ok || got != (jsonProfile{}) {
			t.Fatalf("GetJSON missing = %+v, %v, %v", got, ok, err)
		}
	})

	t.Run("ttl <= 0 does not expire", func(t *testing.T) {
		if err := SetJSON(ctx, client, "forever", jsonProfile{Name: "x"}, 0); err != nil {
			t.Fatalf("SetJSON = %v", err)
		}
		if ttl, err := client.TTL(ctx, "forever"); err != nil || ttl != time.Duration(-1) {
			t.Fatalf("TTL = %v, %v, want -1", ttl, err)
		}
	})

	t.Run("bad JSON returns parse error", func(t *testing.T) {
		if err := client.Set(ctx, "bad-json", "{not-json", 0); err != nil {
			t.Fatalf("Set = %v", err)
		}
		got, ok, err := GetJSON[jsonProfile](ctx, client, "bad-json")
		if err == nil || ok || got != (jsonProfile{}) {
			t.Fatalf("GetJSON bad = %+v, %v, %v", got, ok, err)
		}
	})

	t.Run("unmarshalable value is not written", func(t *testing.T) {
		err := SetJSON(ctx, client, "bad-value", map[string]any{"ch": make(chan int)}, 0)
		if err == nil {
			t.Fatal("SetJSON chan returned nil error")
		}
		exists, err := client.Exists(ctx, "bad-value")
		if err != nil || exists {
			t.Fatalf("Exists after failed SetJSON = %v, %v", exists, err)
		}
		if mr.Exists("app:bad-value") {
			t.Fatal("failed SetJSON wrote to Redis")
		}
	})
}
