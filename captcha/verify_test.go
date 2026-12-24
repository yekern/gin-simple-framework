package captcha

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/redis"
)

func imageAnswer(t *testing.T, c *cache.Cache, id string) string {
	t.Helper()
	ans, ok, err := cache.Get[string](context.Background(), c, imageKeyPrefix+id)
	if err != nil || !ok {
		t.Fatalf("image answer for %q not stored: ok=%v err=%v", id, ok, err)
	}
	return ans
}

func openRedisCache(t *testing.T) (*cache.Cache, *miniredis.Miniredis) {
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
	client, err := mgr.Client("default")
	if err != nil {
		t.Fatalf("redis.Client: %v", err)
	}
	return cache.New(cache.NewRedis(client), "", slog.New(slog.DiscardHandler)), mr
}

type pullFailStore struct {
	cache.Store
	err error
}

func (s pullFailStore) Pull(context.Context, string) ([]byte, bool, error) {
	return nil, false, s.err
}

type countingPullStore struct {
	cache.Store
	pulls atomic.Int32
}

func (s *countingPullStore) Pull(ctx context.Context, key string) ([]byte, bool, error) {
	s.pulls.Add(1)
	return s.Store.Pull(ctx, key)
}

func generateBehavior(t *testing.T, cp Captcha) (string, behaviorAnswer) {
	t.Helper()
	id, _, err := cp.Generate(context.Background())
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	c := cp.(*behaviorCaptcha).cache
	return id, mustBehaviorAnswer(t, c, id)
}

func TestVerify(t *testing.T) {
	ctx := context.Background()

	t.Run("image trims and ignores case", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(Config{Type: "char"}, c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		id, _, err := cp.Generate(ctx)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		answer := imageAnswer(t, c, id)
		if !cp.Verify(ctx, id, "  "+strings.ToUpper(answer)+"\t") {
			t.Fatalf("normalized answer rejected (%q)", answer)
		}
		if cp.Verify(ctx, id, answer) {
			t.Fatal("replayed image challenge accepted")
		}
	})

	t.Run("image empty answer fails and consumes", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(Config{Type: "digit"}, c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		id, _, err := cp.Generate(ctx)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		answer := imageAnswer(t, c, id)
		if cp.Verify(ctx, id, "   ") {
			t.Fatal("whitespace answer accepted")
		}
		if cp.Verify(ctx, id, answer) {
			t.Fatal("challenge was not consumed by the empty attempt")
		}
	})

	t.Run("slide accepts bare x and x,y within tolerance", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(behaviorConfig("slide"), c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		id, ans := generateBehavior(t, cp)
		if !cp.Verify(ctx, id, strconv.Itoa(ans.X)) {
			t.Fatalf("bare-x slide answer rejected (target %d,%d)", ans.X, ans.Y)
		}
		if cp.Verify(ctx, id, strconv.Itoa(ans.X)) {
			t.Fatal("replayed slide challenge accepted")
		}

		id, ans = generateBehavior(t, cp)
		if !cp.Verify(ctx, id, fmt.Sprintf("%d,%d", ans.X+3, ans.Y-2)) {
			t.Fatalf("within-tolerance slide answer rejected (target %d,%d)", ans.X, ans.Y)
		}

		id, ans = generateBehavior(t, cp)
		if cp.Verify(ctx, id, fmt.Sprintf("%d,%d", ans.X+6, ans.Y)) {
			t.Fatal("slide x outside tolerance accepted")
		}

		id, ans = generateBehavior(t, cp)
		if cp.Verify(ctx, id, fmt.Sprintf("%d,%d", ans.X, ans.Y+6)) {
			t.Fatal("slide y outside tolerance accepted")
		}
	})

	t.Run("drag requires both coordinates", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(behaviorConfig("drag"), c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		id, ans := generateBehavior(t, cp)
		if cp.Verify(ctx, id, strconv.Itoa(ans.X)) {
			t.Fatal("bare-x answer accepted for drag")
		}

		id, ans = generateBehavior(t, cp)
		if !cp.Verify(ctx, id, fmt.Sprintf("%d,%d", ans.X-4, ans.Y+4)) {
			t.Fatalf("within-tolerance drag answer rejected (target %d,%d)", ans.X, ans.Y)
		}

		id, ans = generateBehavior(t, cp)
		if cp.Verify(ctx, id, fmt.Sprintf("%d,%d", ans.X+6, ans.Y)) {
			t.Fatal("drag x outside tolerance accepted")
		}

		id, ans = generateBehavior(t, cp)
		if cp.Verify(ctx, id, fmt.Sprintf("%d,", ans.X)) {
			t.Fatal("malformed drag answer accepted")
		}
	})

	t.Run("click order, count and range", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(behaviorConfig("click"), c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		id, ans := generateBehavior(t, cp)
		if len(ans.Dots) == 0 {
			t.Fatal("click answer has no dots")
		}
		correct := correctBehaviorAnswer("click", ans)
		if !cp.Verify(ctx, id, correct) {
			t.Fatalf("ordered click answer rejected (%q)", correct)
		}

		// Missing coordinates: count must match the target count.
		id, ans = generateBehavior(t, cp)
		parts := strings.Split(correctBehaviorAnswer("click", ans), ",")
		if len(parts) >= 2 {
			if cp.Verify(ctx, id, strings.Join(parts[:len(parts)-2], ",")) {
				t.Fatal("click answer with missing coordinates accepted")
			}
		}

		// Out-of-range first point.
		id, ans = generateBehavior(t, cp)
		parts = strings.Split(correctBehaviorAnswer("click", ans), ",")
		x, _ := strconv.Atoi(parts[0])
		y, _ := strconv.Atoi(parts[1])
		parts[0], parts[1] = strconv.Itoa(x+1000), strconv.Itoa(y+1000)
		if cp.Verify(ctx, id, strings.Join(parts, ",")) {
			t.Fatal("click answer outside target area accepted")
		}

		// Non-numeric coordinates.
		id, _ = generateBehavior(t, cp)
		if cp.Verify(ctx, id, "a,b") {
			t.Fatal("malformed click answer accepted")
		}

		// Order is positional: swapping two targets must fail. Use
		// deterministic dots so the assertion cannot flake on random layout.
		ordered := []behaviorDot{
			{X: 10, Y: 10, Width: 20, Height: 20},
			{X: 100, Y: 100, Width: 20, Height: 20},
		}
		if !verifyClick(ordered, "20,20,110,110", 5) {
			t.Fatal("ordered synthetic click answer rejected")
		}
		if verifyClick(ordered, "110,110,20,20", 5) {
			t.Fatal("reordered click answer accepted")
		}
	})

	t.Run("rotate angle within tolerance", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(behaviorConfig("rotate"), c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		id, ans := generateBehavior(t, cp)
		if !cp.Verify(ctx, id, strconv.Itoa(360-ans.Angle)) {
			t.Fatalf("exact rotation rejected (target angle %d)", ans.Angle)
		}

		id, ans = generateBehavior(t, cp)
		if !cp.Verify(ctx, id, strconv.Itoa(360-ans.Angle+3)) {
			t.Fatalf("within-tolerance rotation rejected (target angle %d)", ans.Angle)
		}

		id, ans = generateBehavior(t, cp)
		if cp.Verify(ctx, id, strconv.Itoa(360-ans.Angle+6)) {
			t.Fatal("rotation outside tolerance accepted")
		}

		id, _ = generateBehavior(t, cp)
		if cp.Verify(ctx, id, "not-an-angle") {
			t.Fatal("malformed rotation accepted")
		}
	})

	t.Run("unknown and malformed attempts fail and consume", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(behaviorConfig("slide"), c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		if cp.Verify(ctx, "no-such-id", "1,2") {
			t.Fatal("unknown id accepted")
		}
		if cp.Verify(ctx, "", "1,2") {
			t.Fatal("empty id accepted")
		}

		id, ans := generateBehavior(t, cp)
		if cp.Verify(ctx, id, "not-a-coordinate") {
			t.Fatal("malformed answer accepted")
		}
		if cp.Verify(ctx, id, fmt.Sprintf("%d,%d", ans.X, ans.Y)) {
			t.Fatal("challenge was not consumed by malformed answer")
		}

		id, ans = generateBehavior(t, cp)
		if cp.Verify(ctx, id, "") {
			t.Fatal("empty answer accepted")
		}
		if cp.Verify(ctx, id, fmt.Sprintf("%d,%d", ans.X, ans.Y)) {
			t.Fatal("challenge was not consumed by empty answer")
		}
	})

	t.Run("cache pull error is treated as a miss", func(t *testing.T) {
		boom := errors.New("boom")
		configs := []Config{
			{Type: "digit"},
			behaviorConfig("slide"),
		}
		for _, cfg := range configs {
			c := cache.New(pullFailStore{Store: cache.NewMemory(), err: boom}, "", slog.New(slog.DiscardHandler))
			cp, err := New(cfg, c)
			if err != nil {
				t.Fatalf("New(%s): %v", cfg.Mode, err)
			}
			id, _, err := cp.Generate(ctx)
			if err != nil {
				t.Fatalf("Generate(%s): %v", cfg.Mode, err)
			}
			if cp.Verify(ctx, id, "anything") {
				t.Fatalf("%s verify accepted answer despite pull error", cfg.Mode)
			}
		}
	})

	t.Run("empty id does not touch cache", func(t *testing.T) {
		configs := []Config{
			{Type: "digit"},
			behaviorConfig("slide"),
		}
		for _, cfg := range configs {
			store := &countingPullStore{Store: cache.NewMemory()}
			c := cache.New(store, "", slog.New(slog.DiscardHandler))
			cp, err := New(cfg, c)
			if err != nil {
				t.Fatalf("New(%s): %v", cfg.Mode, err)
			}
			if cp.Verify(ctx, "", "anything") {
				t.Fatalf("%s empty id accepted", cfg.Mode)
			}
			if store.pulls.Load() != 0 {
				t.Fatalf("%s Verify called Pull %d times for empty id, want 0", cfg.Mode, store.pulls.Load())
			}
		}
	})
}

func TestOneTime(t *testing.T) {
	ctx := context.Background()

	t.Run("image", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(Config{Type: "digit"}, c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		id, _, err := cp.Generate(ctx)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		answer := imageAnswer(t, c, id)
		if !cp.Verify(ctx, id, answer) {
			t.Fatal("first verify failed")
		}
		if cp.Verify(ctx, id, answer) {
			t.Fatal("replayed challenge accepted")
		}

		id, _, err = cp.Generate(ctx)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		answer = imageAnswer(t, c, id)
		if cp.Verify(ctx, id, "wrong-answer") {
			t.Fatal("wrong answer accepted")
		}
		if cp.Verify(ctx, id, answer) {
			t.Fatal("challenge was not consumed by wrong attempt")
		}
	})

	t.Run("behavior", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(behaviorConfig("slide"), c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		id, ans := generateBehavior(t, cp)
		answer := fmt.Sprintf("%d,%d", ans.X, ans.Y)
		if !cp.Verify(ctx, id, answer) {
			t.Fatal("first verify failed")
		}
		if cp.Verify(ctx, id, answer) {
			t.Fatal("replayed challenge accepted")
		}

		id, ans = generateBehavior(t, cp)
		if cp.Verify(ctx, id, fmt.Sprintf("%d,%d", ans.X+1000, ans.Y+1000)) {
			t.Fatal("wrong answer accepted")
		}
		if cp.Verify(ctx, id, fmt.Sprintf("%d,%d", ans.X, ans.Y)) {
			t.Fatal("challenge was not consumed by wrong attempt")
		}
	})
}

func TestTTL(t *testing.T) {
	ctx := context.Background()
	c, mr := openRedisCache(t)

	t.Run("image expires", func(t *testing.T) {
		cp, err := New(Config{Type: "digit", TTL: 2 * time.Second}, c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		id, _, err := cp.Generate(ctx)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		answer := imageAnswer(t, c, id)
		key := imageKeyPrefix + id
		if !mr.Exists(key) {
			t.Fatalf("key %q not stored", key)
		}
		mr.FastForward(3 * time.Second)
		if mr.Exists(key) {
			t.Fatalf("key %q did not expire", key)
		}
		if cp.Verify(ctx, id, answer) {
			t.Fatal("expired image challenge accepted")
		}
	})

	t.Run("behavior expires", func(t *testing.T) {
		cp, err := New(Config{Mode: "behavior", BehaviorType: "slide", TTL: 2 * time.Second}, c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		id, ans := generateBehavior(t, cp)
		key := behaviorKeyPrefix + id
		if !mr.Exists(key) {
			t.Fatalf("key %q not stored", key)
		}
		mr.FastForward(3 * time.Second)
		if mr.Exists(key) {
			t.Fatalf("key %q did not expire", key)
		}
		if cp.Verify(ctx, id, correctBehaviorAnswer("slide", ans)) {
			t.Fatal("expired behavior challenge accepted")
		}
	})
}

func TestAtomic(t *testing.T) {
	ctx := context.Background()

	backends := map[string]func(t *testing.T) *cache.Cache{
		"memory": func(t *testing.T) *cache.Cache { return newMemoryCache() },
		"redis": func(t *testing.T) *cache.Cache {
			c, _ := openRedisCache(t)
			return c
		},
	}

	cases := []struct {
		name  string
		cfg   Config
		value func(t *testing.T, cp Captcha, c *cache.Cache, id string) string
	}{
		{
			name: "image",
			cfg:  Config{Type: "digit"},
			value: func(t *testing.T, _ Captcha, c *cache.Cache, id string) string {
				return imageAnswer(t, c, id)
			},
		},
		{
			name: "behavior",
			cfg:  behaviorConfig("slide"),
			value: func(t *testing.T, cp Captcha, _ *cache.Cache, id string) string {
				return correctBehaviorAnswer("slide", mustBehaviorAnswer(t, cp.(*behaviorCaptcha).cache, id))
			},
		},
	}

	for backend, mk := range backends {
		for _, tc := range cases {
			t.Run(backend+"/"+tc.name, func(t *testing.T) {
				c := mk(t)
				cp, err := New(tc.cfg, c)
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				id, _, err := cp.Generate(ctx)
				if err != nil {
					t.Fatalf("Generate: %v", err)
				}
				answer := tc.value(t, cp, c, id)

				const n = 16
				var wins atomic.Int32
				var wg sync.WaitGroup
				start := make(chan struct{})
				for range n {
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-start
						if cp.Verify(ctx, id, answer) {
							wins.Add(1)
						}
					}()
				}
				close(start)
				wg.Wait()
				if wins.Load() != 1 {
					t.Fatalf("concurrent verify winners = %d, want 1", wins.Load())
				}
			})
		}
	}
}
