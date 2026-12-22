package routes

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/examples/app/internal/application"
)

const testAuthSecret = "test-jwt-secret-must-be-at-least-32-bytes"

func clearRoutesEnv(t *testing.T) {
	t.Helper()
	prefixes := []string{
		"APP_", "LOG_", "HTTP_", "CORS_", "SCHEDULE_",
		"DB_", "REDIS_", "CACHE_", "QUEUE_", "FILESYSTEM_", "JWT_",
	}
	matches := func(key string) bool {
		for _, prefix := range prefixes {
			if strings.HasPrefix(key, prefix) {
				return true
			}
		}
		return false
	}
	type savedVar struct{ key, value string }
	var saved []savedVar
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if ok && matches(key) {
			saved = append(saved, savedVar{key: key, value: value})
			_ = os.Unsetenv(key)
		}
	}
	t.Cleanup(func() {
		for _, item := range os.Environ() {
			key, _, ok := strings.Cut(item, "=")
			if ok && matches(key) {
				_ = os.Unsetenv(key)
			}
		}
		for _, item := range saved {
			_ = os.Setenv(item.key, item.value)
		}
	})
}

func routesTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	clearRoutesEnv(t)
	base := map[string]string{
		"LOG_CONSOLE": "false",
		"LOG_FILE":    filepath.Join(t.TempDir(), "app.log"),
	}
	for key, value := range values {
		base[key] = value
	}
	for key, value := range base {
		if err := os.Setenv(key, value); err != nil {
			t.Fatalf("setenv %s: %v", key, err)
		}
	}
	return config.NewEnv(filepath.Join(t.TempDir(), ".env"))
}

func startRoutesRedis(t *testing.T) (string, string) {
	t.Helper()
	mr := miniredis.RunT(t)
	host, portText, err := net.SplitHostPort(mr.Addr())
	if err != nil {
		t.Fatalf("split miniredis addr: %v", err)
	}
	if _, err := strconv.Atoi(portText); err != nil {
		t.Fatalf("parse miniredis port: %v", err)
	}
	return host, portText
}

func fullPackages() []application.Package {
	return []application.Package{
		application.Database(),
		application.Redis(),
		application.Cache(),
		application.Queue(),
	}
}

func TestAuthOptional(t *testing.T) {
	ctx := context.Background()

	fullEnv := func(t *testing.T, extra map[string]string) *config.Env {
		t.Helper()
		host, port := startRoutesRedis(t)
		values := map[string]string{
			"APP_NAME":     "my-app",
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  filepath.Join(t.TempDir(), "app.sqlite"),
			"REDIS_HOST":   host,
			"REDIS_PORT":   port,
			"CACHE_DRIVER": "memory",
			"QUEUE_DRIVER": "redis",
		}
		for key, value := range extra {
			values[key] = value
		}
		return routesTestEnv(t, values)
	}

	t.Run("routes fail at startup without database cache queue", func(t *testing.T) {
		_, err := application.New(ctx, application.Options{
			Env:    routesTestEnv(t, nil),
			Routes: Register,
		})
		if err == nil {
			t.Fatal("expected routes.Register to fail without external packages")
		}
		if !strings.Contains(err.Error(), "Database/Cache/Queue") {
			t.Fatalf("error = %v, want Database/Cache/Queue hint", err)
		}
	})

	t.Run("routes fail at startup without redis", func(t *testing.T) {
		env := routesTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  filepath.Join(t.TempDir(), "app.sqlite"),
			"CACHE_DRIVER": "memory",
			"QUEUE_DRIVER": "database",
		})
		_, err := application.New(ctx, application.Options{
			Env: env,
			Packages: []application.Package{
				application.Database(),
				application.Cache(),
				application.Queue(),
			},
			Routes: Register,
		})
		if err == nil {
			t.Fatal("expected routes.Register to fail without redis")
		}
		if !strings.Contains(err.Error(), "Redis Package") {
			t.Fatalf("error = %v, want Redis Package hint", err)
		}
	})

	t.Run("missing jwt secret fails routes startup", func(t *testing.T) {
		env := fullEnv(t, nil)
		_, err := application.New(ctx, application.Options{
			Env:      env,
			Packages: fullPackages(),
			Routes:   Register,
		})
		if err == nil {
			t.Fatal("expected missing JWT_SECRET error")
		}
		if !strings.Contains(err.Error(), "JWT_SECRET") {
			t.Fatalf("error = %v, want JWT_SECRET", err)
		}
	})

	t.Run("short jwt secret fails routes startup", func(t *testing.T) {
		env := fullEnv(t, map[string]string{"JWT_SECRET": "too-short"})
		_, err := application.New(ctx, application.Options{
			Env:      env,
			Packages: fullPackages(),
			Routes:   Register,
		})
		if err == nil {
			t.Fatal("expected short JWT_SECRET error")
		}
		if !strings.Contains(err.Error(), "auth 配置错误") ||
			!strings.Contains(err.Error(), "secret must be at least 32 bytes") {
			t.Fatalf("error = %v, want auth secret length error", err)
		}
	})

	t.Run("application does not require jwt without routes", func(t *testing.T) {
		env := fullEnv(t, nil)
		app, err := application.New(ctx, application.Options{
			Env:      env,
			Packages: fullPackages(),
		})
		if err != nil {
			t.Fatalf("application.New without routes: %v", err)
		}
		if err := app.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("valid secret registers login and protected me routes", func(t *testing.T) {
		env := fullEnv(t, map[string]string{"JWT_SECRET": testAuthSecret})
		app, err := application.New(ctx, application.Options{
			Env:      env,
			Packages: fullPackages(),
			Routes:   Register,
		})
		if err != nil {
			t.Fatalf("application.New: %v", err)
		}
		defer func() {
			if err := app.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()

		if err := app.Engine.Build(); err != nil {
			t.Fatalf("Engine.Build: %v", err)
		}
		type routeKey struct{ method, path string }
		found := make(map[routeKey]bool)
		meHasAuth := false
		for _, route := range app.Engine.Routes() {
			for _, method := range route.Methods {
				found[routeKey{method: method, path: route.Path}] = true
			}
			if route.Path == "/api/v1/me" {
				for _, mw := range route.Middleware {
					if mw == "auth" {
						meHasAuth = true
					}
				}
			}
		}
		for _, key := range []routeKey{
			{method: "POST", path: "/api/v1/users"},
			{method: "GET", path: "/api/v1/users/:id"},
			{method: "POST", path: "/api/v1/auth/login"},
			{method: "GET", path: "/api/v1/me"},
		} {
			if !found[key] {
				t.Fatalf("route %s %s was not registered", key.method, key.path)
			}
		}
		if !meHasAuth {
			t.Fatalf("/api/v1/me route does not use named auth middleware: %+v", app.Engine.Routes())
		}
	})
}
