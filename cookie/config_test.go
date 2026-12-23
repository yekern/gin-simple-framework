package cookie

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yekern/gin-simple-framework/config"
)

var cookieEnvKeys = []string{
	"COOKIE_KEY",
	"COOKIE_PREVIOUS_KEYS",
	"COOKIE_PATH",
	"COOKIE_DOMAIN",
	"COOKIE_SECURE",
	"COOKIE_HTTP_ONLY",
	"COOKIE_SAMESITE",
}

func cookieTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	for _, key := range cookieEnvKeys {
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

func TestConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		env := cookieTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Path != "/" || cfg.Domain != "" || cfg.Secure || !cfg.HttpOnly ||
			cfg.SameSite != http.SameSiteLaxMode || len(cfg.Keys) != 0 {
			t.Fatalf("unexpected defaults: %+v", cfg)
		}
	})

	t.Run("all keys", func(t *testing.T) {
		key := strings.Repeat("k", 32)
		old1 := strings.Repeat("a", 32)
		old2 := strings.Repeat("b", 32)
		env := cookieTestEnv(t, map[string]string{
			"COOKIE_KEY":           key,
			"COOKIE_PREVIOUS_KEYS": old1 + ", " + old2,
			"COOKIE_PATH":          "/app",
			"COOKIE_DOMAIN":        "example.com",
			"COOKIE_SECURE":        "true",
			"COOKIE_HTTP_ONLY":     "false",
			"COOKIE_SAMESITE":      "None",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Path != "/app" || cfg.Domain != "example.com" || !cfg.Secure || cfg.HttpOnly {
			t.Fatalf("unexpected attributes: %+v", cfg)
		}
		if cfg.SameSite != http.SameSiteNoneMode {
			t.Fatalf("got SameSite %v", cfg.SameSite)
		}
		if len(cfg.Keys) != 3 || cfg.Keys[0] != key || cfg.Keys[1] != old1 || cfg.Keys[2] != old2 {
			t.Fatalf("unexpected keys: %q", cfg.Keys)
		}
	})

	t.Run("same site parsing", func(t *testing.T) {
		cases := map[string]http.SameSite{
			"":         http.SameSiteLaxMode,
			"lax":      http.SameSiteLaxMode,
			"STRICT":   http.SameSiteStrictMode,
			"Strict":   http.SameSiteStrictMode,
			"nOnE":     http.SameSiteNoneMode,
			"invalid!": http.SameSiteDefaultMode,
		}
		for raw, want := range cases {
			env := cookieTestEnv(t, map[string]string{"COOKIE_SAMESITE": raw})
			cfg := ConfigFromEnv(env)
			if raw == "invalid!" {
				err := env.Err()
				if err == nil || !strings.Contains(err.Error(), "COOKIE_SAMESITE") {
					t.Fatalf("invalid value %q: got error %v", raw, err)
				}
				if strings.Contains(err.Error(), raw) {
					t.Fatalf("error leaks value: %v", err)
				}
				if cfg.SameSite != http.SameSiteLaxMode {
					t.Fatalf("invalid value should fall back to Lax, got %v", cfg.SameSite)
				}
				continue
			}
			if err := env.Err(); err != nil {
				t.Fatalf("value %q: unexpected error: %v", raw, err)
			}
			if cfg.SameSite != want {
				t.Fatalf("value %q: got %v, want %v", raw, cfg.SameSite, want)
			}
		}
	})

	t.Run("explicit empty path", func(t *testing.T) {
		env := cookieTestEnv(t, map[string]string{"COOKIE_PATH": ""})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.Path != "/" {
			t.Fatalf("got path %q", cfg.Path)
		}
	})

	t.Run("previous keys without current key", func(t *testing.T) {
		env := cookieTestEnv(t, map[string]string{
			"COOKIE_PREVIOUS_KEYS": strings.Repeat("a", 32),
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		if err == nil || !strings.Contains(err.Error(), "COOKIE_PREVIOUS_KEYS") {
			t.Fatalf("expected COOKIE_PREVIOUS_KEYS error, got %v", err)
		}
		if len(cfg.Keys) != 0 {
			t.Fatalf("previous keys should be ignored, got %q", cfg.Keys)
		}
	})
}

func TestNew(t *testing.T) {
	t.Run("default config", func(t *testing.T) {
		cfg := DefaultConfig()
		if cfg.Path != "/" || cfg.Domain != "" || cfg.Secure || !cfg.HttpOnly ||
			cfg.SameSite != http.SameSiteLaxMode || len(cfg.Keys) != 0 {
			t.Fatalf("unexpected defaults: %+v", cfg)
		}
		if _, err := New(cfg); err != nil {
			t.Fatalf("New(DefaultConfig()): %v", err)
		}
	})

	t.Run("fills empty path and same site", func(t *testing.T) {
		jar, err := New(Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		ck := jar.Plain("name", "value", 0)
		if ck.Path != "/" || ck.SameSite != http.SameSiteLaxMode {
			t.Fatalf("got path %q samesite %v", ck.Path, ck.SameSite)
		}
		if ck.HttpOnly {
			t.Fatalf("HttpOnly should stay as configured (false)")
		}
	})

	t.Run("invalid same site", func(t *testing.T) {
		if _, err := New(Config{SameSite: http.SameSite(99)}); err == nil {
			t.Fatal("expected error")
		}
	})

	t.Run("same site none requires secure", func(t *testing.T) {
		if _, err := New(Config{SameSite: http.SameSiteNoneMode}); err == nil {
			t.Fatal("expected error")
		}
		if _, err := New(Config{SameSite: http.SameSiteNoneMode, Secure: true}); err != nil {
			t.Fatalf("secure SameSite=None should succeed: %v", err)
		}
	})

	t.Run("key length", func(t *testing.T) {
		secret := strings.Repeat("s", 31)
		_, err := New(Config{Keys: []string{secret}})
		if err == nil {
			t.Fatal("expected short key error")
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks key: %v", err)
		}

		valid := strings.Repeat("s", 32)
		if _, err := New(Config{Keys: []string{valid}}); err != nil {
			t.Fatalf("32-byte key should succeed: %v", err)
		}

		_, err = New(Config{Keys: []string{valid, "short"}})
		if err == nil {
			t.Fatal("expected second key length error")
		}
		if strings.Contains(err.Error(), "short") {
			t.Fatalf("error leaks key: %v", err)
		}
	})

	t.Run("keys are copied", func(t *testing.T) {
		keys := []string{strings.Repeat("s", 32)}
		jar, err := New(Config{Keys: keys})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		keys[0] = "mutated"
		if jar.cfg.Keys[0] == "mutated" {
			t.Fatal("Jar should own a copy of Keys")
		}
	})
}
