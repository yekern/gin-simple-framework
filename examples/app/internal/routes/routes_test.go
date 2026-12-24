package routes

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yekern/gin-simple-framework/app"
	"github.com/yekern/gin-simple-framework/config"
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
		"LOG_CONSOLE":     "false",
		"LOG_FILE":        filepath.Join(t.TempDir(), "app.log"),
		"FILESYSTEM_ROOT": filepath.Join(t.TempDir(), "fs"),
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

func TestAuthOptional(t *testing.T) {
	ctx := context.Background()

	routesModules := app.Modules{Database: true, Cache: true, Queue: true, Filesystem: true}

	newFullEnv := func(t *testing.T, extra map[string]string) *config.Env {
		t.Helper()
		values := map[string]string{
			"APP_NAME":     "my-app",
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  filepath.Join(t.TempDir(), "app.sqlite"),
			"CACHE_DRIVER": "memory",
			"QUEUE_DRIVER": "database",
		}
		for key, value := range extra {
			values[key] = value
		}
		return routesTestEnv(t, values)
	}
	fullEnv := newFullEnv

	t.Run("routes fail at startup without database cache queue", func(t *testing.T) {
		_, err := app.New(ctx, app.Options{
			Env:    routesTestEnv(t, nil),
			Routes: Register,
		})
		if err == nil {
			t.Fatal("expected routes.Register to fail without DB/Queue config")
		}
		if !strings.Contains(err.Error(), "Database") || !strings.Contains(err.Error(), "Queue") {
			t.Fatalf("error = %v, want Database/Queue hint", err)
		}

		env := newFullEnv(t, nil)
		_, err = app.New(ctx, app.Options{
			Env:     env,
			Modules: app.Modules{Database: true, Queue: true},
			Routes:  Register,
		})
		if err == nil || !strings.Contains(err.Error(), "Cache") {
			t.Fatalf("error = %v, want Cache hint when only Database/Queue are enabled", err)
		}
	})

	t.Run("missing jwt secret fails routes startup", func(t *testing.T) {
		env := fullEnv(t, nil)
		_, err := app.New(ctx, app.Options{
			Env:     env,
			Modules: routesModules,
			Routes:  Register,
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
		_, err := app.New(ctx, app.Options{
			Env:     env,
			Modules: routesModules,
			Routes:  Register,
		})
		if err == nil {
			t.Fatal("expected short JWT_SECRET error")
		}
		if !strings.Contains(err.Error(), "auth 配置错误") ||
			!strings.Contains(err.Error(), "secret must be at least 32 bytes") {
			t.Fatalf("error = %v, want auth secret length error", err)
		}
	})

	t.Run("app does not require jwt without routes", func(t *testing.T) {
		env := fullEnv(t, nil)
		a, err := app.New(ctx, app.Options{Env: env})
		if err != nil {
			t.Fatalf("app.New without routes: %v", err)
		}
		if err := a.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("valid secret registers login and protected me routes", func(t *testing.T) {
		env := fullEnv(t, map[string]string{"JWT_SECRET": testAuthSecret})
		a, err := app.New(ctx, app.Options{
			Env:     env,
			Modules: routesModules,
			Routes:  Register,
		})
		if err != nil {
			t.Fatalf("app.New: %v", err)
		}
		defer func() {
			if err := a.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()

		if err := a.Engine.Build(); err != nil {
			t.Fatalf("Engine.Build: %v", err)
		}
		type routeKey struct{ method, path string }
		found := make(map[routeKey]bool)
		meHasAuth := false
		for _, route := range a.Engine.Routes() {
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
			t.Fatalf("/api/v1/me route does not use named auth middleware: %+v", a.Engine.Routes())
		}
	})
}
