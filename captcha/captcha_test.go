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

	"github.com/mojocn/base64Captcha"

	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/config"
)

var captchaEnvKeys = []string{
	"CAPTCHA_MODE",
	"CAPTCHA_TYPE",
	"CAPTCHA_LENGTH",
	"CAPTCHA_WIDTH",
	"CAPTCHA_HEIGHT",
	"CAPTCHA_NOISE_COUNT",
	"CAPTCHA_LINES",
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
			want.Width != 120 || want.Height != 40 || want.NoiseCount != 0 || want.Lines != "none" ||
			want.BehaviorType != "slide" || want.Tolerance != 5 || want.TTL != 120*time.Second {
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
			"CAPTCHA_NOISE_COUNT":   "3",
			"CAPTCHA_LINES":         " SINE ",
			"CAPTCHA_BEHAVIOR_TYPE": "DRAG",
			"CAPTCHA_TOLERANCE":     "8",
			"CAPTCHA_TTL":           "30s",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Mode != "behavior" || cfg.Type != "char" || cfg.Length != 6 ||
			cfg.Width != 200 || cfg.Height != 60 || cfg.NoiseCount != 3 || cfg.Lines != "sine" ||
			cfg.BehaviorType != "drag" || cfg.Tolerance != 8 || cfg.TTL != 30*time.Second {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})

	t.Run("empty enum uses default", func(t *testing.T) {
		env := captchaTestEnv(t, map[string]string{
			"CAPTCHA_MODE":          "",
			"CAPTCHA_TYPE":          "   ",
			"CAPTCHA_LINES":         "  ",
			"CAPTCHA_BEHAVIOR_TYPE": "",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Mode != "image" || cfg.Type != "digit" || cfg.Lines != "none" || cfg.BehaviorType != "slide" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})

	t.Run("invalid enums fall back", func(t *testing.T) {
		env := captchaTestEnv(t, map[string]string{
			"CAPTCHA_MODE":          "nope",
			"CAPTCHA_TYPE":          "nope",
			"CAPTCHA_LINES":         "nope",
			"CAPTCHA_BEHAVIOR_TYPE": "nope",
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		if err == nil {
			t.Fatal("expected env error")
		}
		for _, key := range []string{"CAPTCHA_MODE", "CAPTCHA_TYPE", "CAPTCHA_LINES", "CAPTCHA_BEHAVIOR_TYPE"} {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("error %q does not mention %s", err, key)
			}
		}
		if cfg.Mode != "image" || cfg.Type != "digit" || cfg.Lines != "none" || cfg.BehaviorType != "slide" {
			t.Fatalf("unexpected fallback config: %+v", cfg)
		}
	})

	t.Run("invalid typed values fall back", func(t *testing.T) {
		env := captchaTestEnv(t, map[string]string{
			"CAPTCHA_LENGTH":      "",
			"CAPTCHA_WIDTH":       "abc",
			"CAPTCHA_HEIGHT":      "0",
			"CAPTCHA_NOISE_COUNT": "-1",
			"CAPTCHA_TOLERANCE":   "-2",
			"CAPTCHA_TTL":         "0s",
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		if err == nil {
			t.Fatal("expected env error")
		}
		for _, key := range []string{"CAPTCHA_LENGTH", "CAPTCHA_WIDTH", "CAPTCHA_HEIGHT", "CAPTCHA_NOISE_COUNT", "CAPTCHA_TOLERANCE", "CAPTCHA_TTL"} {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("error %q does not mention %s", err, key)
			}
		}
		if cfg.Length != 4 || cfg.Width != 120 || cfg.Height != 40 || cfg.NoiseCount != 0 || cfg.Tolerance != 5 || cfg.TTL != 120*time.Second {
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
			{"negative noise count", Config{NoiseCount: -1}, "NoiseCount"},
			{"unknown lines", Config{Lines: "nope"}, "Lines"},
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
		if _, err := New(Config{Mode: " IMAGE ", Type: " Digit ", Lines: " ALL "}, newMemoryCache()); err != nil {
			t.Fatalf("New normalized config: %v", err)
		}
	})

	t.Run("noise count zero means off and is allowed", func(t *testing.T) {
		env := captchaTestEnv(t, map[string]string{"CAPTCHA_NOISE_COUNT": "0", "CAPTCHA_LINES": "none"})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.NoiseCount != 0 || cfg.Lines != "none" {
			t.Fatalf("unexpected config: %+v", cfg)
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

	t.Run("readable font and adjustable noise", func(t *testing.T) {
		digit, err := imageDriver(DefaultConfig())
		if err != nil {
			t.Fatalf("imageDriver(digit): %v", err)
		}
		ds, ok := digit.(*base64Captcha.DriverString)
		if !ok {
			t.Fatalf("digit driver = %T, want *base64Captcha.DriverString", digit)
		}
		if ds.Source != "0123456789" || ds.Length != 4 || ds.NoiseCount != 0 || ds.ShowLineOptions != 0 {
			t.Fatalf("digit driver = %+v", ds)
		}
		if len(ds.Fonts) != 1 || ds.Fonts[0] != "wqy-microhei.ttc" {
			t.Fatalf("digit fonts = %v", ds.Fonts)
		}

		char, err := imageDriver(Config{Type: "char", Width: 200, Height: 60, Length: 6, NoiseCount: 3, Lines: "sine"})
		if err != nil {
			t.Fatalf("imageDriver(char): %v", err)
		}
		cs := char.(*base64Captcha.DriverString)
		if cs.Width != 200 || cs.Height != 60 || cs.Length != 6 || cs.NoiseCount != 3 || cs.ShowLineOptions != base64Captcha.OptionShowSineLine {
			t.Fatalf("char driver = %+v", cs)
		}
		if cs.Source != base64Captcha.TxtNumbers+base64Captcha.TxtAlphabet {
			t.Fatalf("char source = %q", cs.Source)
		}

		math, err := imageDriver(Config{Type: "math", NoiseCount: 2, Lines: "all"})
		if err != nil {
			t.Fatalf("imageDriver(math): %v", err)
		}
		ms := math.(*base64Captcha.DriverMath)
		if ms.NoiseCount != 2 || ms.ShowLineOptions != base64Captcha.OptionShowHollowLine|base64Captcha.OptionShowSlimeLine|base64Captcha.OptionShowSineLine {
			t.Fatalf("math driver = %+v", ms)
		}
		if len(ms.Fonts) != 1 || ms.Fonts[0] != "wqy-microhei.ttc" {
			t.Fatalf("math fonts = %v", ms.Fonts)
		}

		for line, want := range map[string]int{
			"none":   0,
			"hollow": base64Captcha.OptionShowHollowLine,
			"slime":  base64Captcha.OptionShowSlimeLine,
			"sine":   base64Captcha.OptionShowSineLine,
			"all":    base64Captcha.OptionShowHollowLine | base64Captcha.OptionShowSlimeLine | base64Captcha.OptionShowSineLine,
		} {
			if got := showLineOptions(line); got != want {
				t.Fatalf("showLineOptions(%q) = %d, want %d", line, got, want)
			}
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
