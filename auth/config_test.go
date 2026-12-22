package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

func authTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()

	type savedValue struct {
		value string
		set   bool
	}
	keys := make(map[string]struct{})
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "APP_") || strings.HasPrefix(key, "JWT_") {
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

const validAuthSecret = "0123456789abcdef0123456789abcdef"

func TestConfig(t *testing.T) {
	t.Run("defaults and missing secret", func(t *testing.T) {
		env := authTestEnv(t, nil)
		cfg := JWTConfigFromEnv(env, "user")
		if cfg.Name != "user" {
			t.Fatalf("Name = %q, want user", cfg.Name)
		}
		if cfg.Secret != "" {
			t.Fatalf("Secret = %q, want empty", cfg.Secret)
		}
		if cfg.Issuer != "app" {
			t.Fatalf("Issuer = %q, want APP_NAME default app", cfg.Issuer)
		}
		if cfg.TTL != 2*time.Hour {
			t.Fatalf("TTL = %s, want 2h", cfg.TTL)
		}
		if cfg.RefreshTTL != 168*time.Hour {
			t.Fatalf("RefreshTTL = %s, want 168h", cfg.RefreshTTL)
		}
		assertErrorContains(t, env.Err(), "JWT_SECRET")

		env = authTestEnv(t, nil)
		cfg = JWTConfigFromEnv(env, "   ")
		if cfg.Name != "default" {
			t.Fatalf("default guard name = %q, want default", cfg.Name)
		}
		assertErrorContains(t, env.Err(), "JWT_SECRET")
	})

	t.Run("global values and issuer fallback", func(t *testing.T) {
		env := authTestEnv(t, map[string]string{
			"JWT_SECRET":      validAuthSecret,
			"JWT_TTL":         "30m",
			"JWT_REFRESH_TTL": "24h",
			"JWT_ISSUER":      "my-issuer",
			"APP_NAME":        "my-app",
		})
		cfg := JWTConfigFromEnv(env, "user")
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Name != "user" || cfg.Secret != validAuthSecret || cfg.Issuer != "my-issuer" ||
			cfg.TTL != 30*time.Minute || cfg.RefreshTTL != 24*time.Hour {
			t.Fatalf("cfg = %+v", cfg)
		}

		env = authTestEnv(t, map[string]string{
			"JWT_SECRET": validAuthSecret,
			"APP_NAME":   "my-app",
		})
		cfg = JWTConfigFromEnv(env, "user")
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Issuer != "my-app" {
			t.Fatalf("Issuer = %q, want my-app", cfg.Issuer)
		}

		env = authTestEnv(t, map[string]string{
			"JWT_SECRET": validAuthSecret,
			"APP_NAME":   "",
		})
		cfg = JWTConfigFromEnv(env, "user")
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Issuer != "gin-simple-framework" {
			t.Fatalf("Issuer = %q, want gin-simple-framework", cfg.Issuer)
		}

		env = authTestEnv(t, map[string]string{
			"JWT_SECRET": validAuthSecret,
			"APP_NAME":   "my-app",
			"JWT_ISSUER": "",
		})
		cfg = JWTConfigFromEnv(env, "user")
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Issuer != "my-app" {
			t.Fatalf("Issuer = %q, want APP_NAME my-app", cfg.Issuer)
		}
	})

	t.Run("guard overrides and isolation", func(t *testing.T) {
		userSecret := "user-secret-0123456789abcdef012345"
		env := authTestEnv(t, map[string]string{
			"JWT_SECRET":             validAuthSecret,
			"JWT_TTL":                "30m",
			"JWT_REFRESH_TTL":        "24h",
			"JWT_ISSUER":             "global-issuer",
			"JWT_USER_SECRET":        userSecret,
			"JWT_USER_TTL":           "15m",
			"JWT_USER_REFRESH_TTL":   "48h",
			"JWT_USER_ISSUER":        "user-issuer",
			"JWT_ADMIN_TTL":          "1h",
			"APP_NAME":               "my-app",
			"JWT_ADMIN_SECRET_EMPTY": "",
		})
		userCfg := JWTConfigFromEnv(env, " User ")
		adminCfg := JWTConfigFromEnv(env, "admin")
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if userCfg.Name != "user" || userCfg.Secret != userSecret || userCfg.Issuer != "user-issuer" ||
			userCfg.TTL != 15*time.Minute || userCfg.RefreshTTL != 48*time.Hour {
			t.Fatalf("userCfg = %+v", userCfg)
		}
		if adminCfg.Name != "admin" || adminCfg.Secret != validAuthSecret || adminCfg.Issuer != "global-issuer" ||
			adminCfg.TTL != time.Hour || adminCfg.RefreshTTL != 24*time.Hour {
			t.Fatalf("adminCfg = %+v", adminCfg)
		}
	})

	t.Run("guard secret fallback and independent secret", func(t *testing.T) {
		env := authTestEnv(t, map[string]string{
			"JWT_ADMIN_SECRET": "admin-secret-0123456789abcdef01234",
			"APP_NAME":         "my-app",
		})
		cfg := JWTConfigFromEnv(env, "admin")
		if err := env.Err(); err != nil {
			t.Fatalf("independent secret recorded error: %v", err)
		}
		if cfg.Secret != "admin-secret-0123456789abcdef01234" {
			t.Fatalf("Secret = %q", cfg.Secret)
		}

		env = authTestEnv(t, map[string]string{
			"JWT_SECRET":      validAuthSecret,
			"JWT_USER_SECRET": "",
			"APP_NAME":        "my-app",
		})
		cfg = JWTConfigFromEnv(env, "user")
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Secret != validAuthSecret {
			t.Fatalf("Secret = %q, want global secret", cfg.Secret)
		}

		env = authTestEnv(t, map[string]string{
			"JWT_USER_SECRET": "",
			"APP_NAME":        "my-app",
		})
		cfg = JWTConfigFromEnv(env, "user")
		if cfg.Secret != "" {
			t.Fatalf("Secret = %q, want empty", cfg.Secret)
		}
		assertErrorContains(t, env.Err(), "JWT_SECRET")
	})

	t.Run("default guard reads JWT_DEFAULT overrides", func(t *testing.T) {
		defaultSecret := "default-secret-0123456789abcdef0123"
		env := authTestEnv(t, map[string]string{
			"JWT_DEFAULT_SECRET": "default-secret-0123456789abcdef0123",
			"JWT_DEFAULT_TTL":    "10m",
			"JWT_DEFAULT_ISSUER": "default-issuer",
			"APP_NAME":           "my-app",
		})
		cfg := JWTConfigFromEnv(env, "  ")
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Name != "default" || cfg.Secret != defaultSecret || cfg.TTL != 10*time.Minute ||
			cfg.Issuer != "default-issuer" {
			t.Fatalf("cfg = %+v", cfg)
		}
	})

	t.Run("invalid and negative durations are recorded and fall back", func(t *testing.T) {
		env := authTestEnv(t, map[string]string{
			"JWT_SECRET":           validAuthSecret,
			"JWT_TTL":              "soon",
			"JWT_REFRESH_TTL":      "-2h",
			"JWT_USER_TTL":         "-5m",
			"JWT_USER_REFRESH_TTL": "later",
			"APP_NAME":             "my-app",
		})
		cfg := JWTConfigFromEnv(env, "user")
		assertErrorContains(t, env.Err(), "JWT_TTL", "JWT_REFRESH_TTL", "JWT_USER_TTL", "JWT_USER_REFRESH_TTL")
		if cfg.TTL != 2*time.Hour {
			t.Fatalf("TTL = %s, want fallback 2h", cfg.TTL)
		}
		if cfg.RefreshTTL != 168*time.Hour {
			t.Fatalf("RefreshTTL = %s, want fallback 168h", cfg.RefreshTTL)
		}
		if strings.Contains(env.Err().Error(), validAuthSecret) {
			t.Fatal("env.Err leaked secret value")
		}

		env = authTestEnv(t, map[string]string{
			"JWT_SECRET":   validAuthSecret,
			"JWT_TTL":      "30m",
			"JWT_USER_TTL": "oops",
			"APP_NAME":     "my-app",
		})
		cfg = JWTConfigFromEnv(env, "user")
		assertErrorContains(t, env.Err(), "JWT_USER_TTL")
		if cfg.TTL != 30*time.Minute {
			t.Fatalf("TTL = %s, want inherited 30m", cfg.TTL)
		}
	})

	t.Run("invalid guard name is normalized and left for Validate", func(t *testing.T) {
		env := authTestEnv(t, map[string]string{
			"JWT_SECRET": validAuthSecret,
			"APP_NAME":   "my-app",
		})
		cfg := JWTConfigFromEnv(env, " Bad-Name ")
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Name != "bad-name" {
			t.Fatalf("Name = %q, want bad-name", cfg.Name)
		}
	})
}
