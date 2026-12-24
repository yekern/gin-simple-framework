package captcha

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/config"
)

var captchaEnvKeys = []string{
	"CAPTCHA_MODE",
	"CAPTCHA_TYPE",
	"CAPTCHA_LENGTH",
	"CAPTCHA_WIDTH",
	"CAPTCHA_HEIGHT",
	"CAPTCHA_BEHAVIOR_TYPE",
	"CAPTCHA_TOLERANCE",
	"CAPTCHA_TTL",
}

func captchaTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	for _, key := range captchaEnvKeys {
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

func newMemoryCache() *cache.Cache {
	return cache.New(cache.NewMemory(), "", slog.New(slog.DiscardHandler))
}

func TestConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		env := captchaTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := DefaultConfig()
		if cfg != want {
			t.Fatalf("ConfigFromEnv = %+v, want %+v", cfg, want)
		}
		if want.Mode != "image" || want.Type != "digit" || want.Length != 4 ||
			want.Width != 120 || want.Height != 40 || want.BehaviorType != "slide" ||
			want.Tolerance != 5 || want.TTL != 120*time.Second {
			t.Fatalf("unexpected defaults: %+v", want)
		}
	})

	t.Run("all keys", func(t *testing.T) {
		env := captchaTestEnv(t, map[string]string{
			"CAPTCHA_MODE":          " Behavior ",
			"CAPTCHA_TYPE":          " CHAR ",
			"CAPTCHA_LENGTH":        "6",
			"CAPTCHA_WIDTH":         "200",
			"CAPTCHA_HEIGHT":        "60",
			"CAPTCHA_BEHAVIOR_TYPE": "DRAG",
			"CAPTCHA_TOLERANCE":     "8",
			"CAPTCHA_TTL":           "30s",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Mode != "behavior" || cfg.Type != "char" || cfg.Length != 6 ||
			cfg.Width != 200 || cfg.Height != 60 || cfg.BehaviorType != "drag" ||
			cfg.Tolerance != 8 || cfg.TTL != 30*time.Second {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})

	t.Run("empty enum uses default", func(t *testing.T) {
		env := captchaTestEnv(t, map[string]string{
			"CAPTCHA_MODE":          "",
			"CAPTCHA_TYPE":          "   ",
			"CAPTCHA_BEHAVIOR_TYPE": "",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Mode != "image" || cfg.Type != "digit" || cfg.BehaviorType != "slide" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})

	t.Run("invalid enums fall back", func(t *testing.T) {
		env := captchaTestEnv(t, map[string]string{
			"CAPTCHA_MODE":          "nope",
			"CAPTCHA_TYPE":          "nope",
			"CAPTCHA_BEHAVIOR_TYPE": "nope",
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		if err == nil {
			t.Fatal("expected env error")
		}
		for _, key := range []string{"CAPTCHA_MODE", "CAPTCHA_TYPE", "CAPTCHA_BEHAVIOR_TYPE"} {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("error %q does not mention %s", err, key)
			}
		}
		if cfg.Mode != "image" || cfg.Type != "digit" || cfg.BehaviorType != "slide" {
			t.Fatalf("unexpected fallback config: %+v", cfg)
		}
	})

	t.Run("invalid typed values fall back", func(t *testing.T) {
		env := captchaTestEnv(t, map[string]string{
			"CAPTCHA_LENGTH":    "",
			"CAPTCHA_WIDTH":     "abc",
			"CAPTCHA_HEIGHT":    "0",
			"CAPTCHA_TOLERANCE": "-2",
			"CAPTCHA_TTL":       "0s",
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		if err == nil {
			t.Fatal("expected env error")
		}
		for _, key := range []string{"CAPTCHA_LENGTH", "CAPTCHA_WIDTH", "CAPTCHA_HEIGHT", "CAPTCHA_TOLERANCE", "CAPTCHA_TTL"} {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("error %q does not mention %s", err, key)
			}
		}
		if cfg.Length != 4 || cfg.Width != 120 || cfg.Height != 40 || cfg.Tolerance != 5 || cfg.TTL != 120*time.Second {
			t.Fatalf("unexpected fallback config: %+v", cfg)
		}
	})

	t.Run("negative ttl env falls back", func(t *testing.T) {
		env := captchaTestEnv(t, map[string]string{"CAPTCHA_TTL": "-1s"})
		cfg := ConfigFromEnv(env)
		if env.Err() == nil {
			t.Fatal("expected env error")
		}
		if cfg.TTL != 120*time.Second {
			t.Fatalf("TTL = %s, want 120s", cfg.TTL)
		}
	})

	t.Run("new rejects nil cache", func(t *testing.T) {
		if _, err := New(Config{}, nil); err == nil {
			t.Fatal("nil cache should error")
		}
	})

	t.Run("new validates all fields", func(t *testing.T) {
		c := newMemoryCache()
		cases := []struct {
			name  string
			cfg   Config
			field string
		}{
			{"unknown mode", Config{Mode: "nope"}, "Mode"},
			{"unknown type", Config{Type: "nope"}, "Type"},
			{"unknown behavior type", Config{BehaviorType: "nope"}, "BehaviorType"},
			{"unused behavior type still validated", Config{Mode: "image", BehaviorType: "nope"}, "BehaviorType"},
			{"negative length", Config{Length: -1}, "Length"},
			{"negative width", Config{Width: -1}, "Width"},
			{"negative height", Config{Height: -1}, "Height"},
			{"negative tolerance", Config{Tolerance: -1}, "Tolerance"},
			{"negative ttl", Config{TTL: -time.Second}, "TTL"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := New(tc.cfg, c)
				if err == nil {
					t.Fatalf("expected error for %+v", tc.cfg)
				}
				if !strings.Contains(err.Error(), tc.field) {
					t.Fatalf("error %q does not mention %s", err, tc.field)
				}
			})
		}
	})

	t.Run("new zero config uses defaults", func(t *testing.T) {
		cp, err := New(Config{}, newMemoryCache())
		if err != nil {
			t.Fatalf("New(Config{}): %v", err)
		}
		img, ok := cp.(*imageCaptcha)
		if !ok {
			t.Fatalf("captcha type = %T, want *imageCaptcha", cp)
		}
		if img.ttl != 120*time.Second || img.driver == nil {
			t.Fatalf("unexpected normalized image captcha: ttl=%s driver=%T", img.ttl, img.driver)
		}
	})

	t.Run("new trims enum values", func(t *testing.T) {
		if _, err := New(Config{Mode: " IMAGE ", Type: " Digit "}, newMemoryCache()); err != nil {
			t.Fatalf("New normalized config: %v", err)
		}
	})
}

type putFailStore struct {
	cache.Store
	err error
}

func (s putFailStore) Put(context.Context, string, []byte, time.Duration) error {
	return s.err
}

func TestImage(t *testing.T) {
	ctx := context.Background()

	for _, typ := range []string{"digit", "char", "math", "audio"} {
		t.Run(typ, func(t *testing.T) {
			c := newMemoryCache()
			cp, err := New(Config{Type: typ}, c)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			id, p, err := cp.Generate(ctx)
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			if id == "" {
				t.Fatal("empty id")
			}
			if p.Mode != "image" {
				t.Fatalf("mode = %q, want image", p.Mode)
			}
			if !strings.HasPrefix(p.Image, "data:") || !strings.Contains(p.Image, ";base64,") {
				t.Fatalf("image payload is not a base64 data URI: %.80q", p.Image)
			}
			answer, ok, err := cache.Get[string](ctx, c, imageKeyPrefix+id)
			if err != nil || !ok {
				t.Fatalf("answer not stored at %s%s: ok=%v err=%v", imageKeyPrefix, id, ok, err)
			}
			if strings.TrimSpace(answer) == "" {
				t.Fatal("stored answer is empty")
			}
		})
	}

	t.Run("verify trims and ignores case", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(Config{Type: "char"}, c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		id, _, err := cp.Generate(ctx)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		answer, ok, err := cache.Get[string](ctx, c, imageKeyPrefix+id)
		if err != nil || !ok {
			t.Fatalf("answer not stored: ok=%v err=%v", ok, err)
		}
		if !cp.Verify(ctx, id, " "+strings.ToUpper(answer)+" ") {
			t.Fatalf("normalized answer rejected (%q)", answer)
		}
	})

	t.Run("verify rejects wrong and unknown", func(t *testing.T) {
		c := newMemoryCache()
		cp, err := New(Config{Type: "digit"}, c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		id, _, err := cp.Generate(ctx)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		answer, _, _ := cache.Get[string](ctx, c, imageKeyPrefix+id)
		if cp.Verify(ctx, id, answer+"x") {
			t.Fatal("wrong answer accepted")
		}
		if cp.Verify(ctx, "no-such-id", answer) {
			t.Fatal("unknown id accepted")
		}
		if cp.Verify(ctx, "", answer) {
			t.Fatal("empty id accepted")
		}
	})

	t.Run("answer comparison", func(t *testing.T) {
		if !answersMatch("AbC", " abc ") {
			t.Fatal("trimmed case-insensitive match rejected")
		}
		if answersMatch("abc", "") || answersMatch("", "abc") || answersMatch("", "") {
			t.Fatal("empty answer matched")
		}
	})

	t.Run("store error is wrapped", func(t *testing.T) {
		boom := errors.New("boom")
		c := cache.New(putFailStore{Store: cache.NewMemory(), err: boom}, "", slog.New(slog.DiscardHandler))
		cp, err := New(Config{Type: "digit"}, c)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		_, _, err = cp.Generate(ctx)
		if err == nil {
			t.Fatal("expected store error")
		}
		if !errors.Is(err, boom) {
			t.Fatalf("error %q does not wrap the store error", err)
		}
		if !strings.Contains(err.Error(), "captcha:") {
			t.Fatalf("error %q is not captcha-wrapped", err)
		}
	})
}
