package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/config"
)

var corsEnvKeys = []string{
	"CORS_ALLOWED_ORIGINS",
	"CORS_ALLOWED_METHODS",
	"CORS_ALLOWED_HEADERS",
	"CORS_EXPOSED_HEADERS",
	"CORS_ALLOW_CREDENTIALS",
	"CORS_MAX_AGE",
	"CORS_ALLOW_WILDCARD",
}

func corsTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	for _, key := range corsEnvKeys {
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

func serveCORS(t *testing.T, cfg CORSConfig, method, target string, headers map[string]string, h gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	mw, err := CORS(cfg)
	if err != nil {
		t.Fatalf("CORS: %v", err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(mw)
	if h != nil {
		r.Any("/test", h)
	}
	req := httptest.NewRequest(method, target, nil)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func headerHasValue(h http.Header, key, want string) bool {
	for _, value := range h.Values(key) {
		for _, part := range strings.Split(value, ",") {
			if strings.TrimSpace(part) == want {
				return true
			}
		}
	}
	return false
}

func assertNoCORSHeaders(t *testing.T, h http.Header) {
	t.Helper()
	for _, key := range []string{
		"Access-Control-Allow-Origin",
		"Access-Control-Allow-Methods",
		"Access-Control-Allow-Headers",
		"Access-Control-Allow-Credentials",
		"Access-Control-Expose-Headers",
		"Access-Control-Max-Age",
		"Vary",
	} {
		if got := h.Get(key); got != "" {
			t.Fatalf("unexpected %s=%q", key, got)
		}
	}
}

func TestCORSConfigFromEnvValidation(t *testing.T) {
	invalid := []struct {
		name string
		vals map[string]string
		key  string
	}{
		{
			name: "negative max age",
			vals: map[string]string{
				"CORS_ALLOWED_ORIGINS": "https://app.example.com",
				"CORS_MAX_AGE":         "-1s",
			},
			key: "CORS_MAX_AGE",
		},
		{
			name: "wildcard with credentials",
			vals: map[string]string{
				"CORS_ALLOWED_ORIGINS":   "*",
				"CORS_ALLOW_CREDENTIALS": "true",
			},
			key: "CORS_ALLOWED_ORIGINS",
		},
		{
			name: "explicit wildcard among origins with credentials",
			vals: map[string]string{
				"CORS_ALLOWED_ORIGINS":   "https://app.example.com,*",
				"CORS_ALLOW_CREDENTIALS": "true",
			},
			key: "CORS_ALLOWED_ORIGINS",
		},
		{
			name: "multiple wildcards",
			vals: map[string]string{
				"CORS_ALLOWED_ORIGINS": "https://*.*.example.com",
				"CORS_ALLOW_WILDCARD":  "true",
			},
			key: "CORS_ALLOWED_ORIGINS",
		},
		{
			name: "invalid origin scheme",
			vals: map[string]string{
				"CORS_ALLOWED_ORIGINS": "app.example.com",
			},
			key: "CORS_ALLOWED_ORIGINS",
		},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			env := corsTestEnv(t, tc.vals)
			cfg := CORSConfigFromEnv(env)
			err := env.Err()
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("env.Err = %v, want key %s", err, tc.key)
			}
			if cfg.Validate() == nil {
				t.Fatal("Validate should still reject the config")
			}
			if _, err := CORS(cfg); err == nil {
				t.Fatal("CORS should still reject the config")
			}
		})
	}

	valid := []struct {
		name string
		vals map[string]string
	}{
		{name: "disabled", vals: nil},
		{name: "explicit origin with credentials", vals: map[string]string{
			"CORS_ALLOWED_ORIGINS":   "https://app.example.com",
			"CORS_ALLOW_CREDENTIALS": "true",
			"CORS_MAX_AGE":           "0",
		}},
		{name: "wildcard without credentials", vals: map[string]string{
			"CORS_ALLOWED_ORIGINS": "*",
		}},
		{name: "wildcard pattern enabled", vals: map[string]string{
			"CORS_ALLOWED_ORIGINS": "https://*.example.com",
			"CORS_ALLOW_WILDCARD":  "true",
		}},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			env := corsTestEnv(t, tc.vals)
			cfg := CORSConfigFromEnv(env)
			if err := env.Err(); err != nil {
				t.Fatalf("env.Err = %v", err)
			}
			if err := cfg.Validate(); err != nil {
				t.Fatalf("Validate = %v", err)
			}
			if _, err := CORS(cfg); err != nil {
				t.Fatalf("CORS = %v", err)
			}
		})
	}
}

func TestCORS(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("CORSConfigFromEnv defaults", func(t *testing.T) {
		env := corsTestEnv(t, nil)
		cfg := CORSConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if len(cfg.AllowedOrigins) != 0 || len(cfg.ExposedHeaders) != 0 {
			t.Fatalf("unexpected lists: origins=%v exposed=%v", cfg.AllowedOrigins, cfg.ExposedHeaders)
		}
		wantMethods := []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"}
		if !slices.Equal(cfg.AllowedMethods, wantMethods) {
			t.Fatalf("AllowedMethods = %v, want %v", cfg.AllowedMethods, wantMethods)
		}
		wantHeaders := []string{"Origin", "Content-Type", "Accept", "Authorization", "X-Request-ID"}
		if !slices.Equal(cfg.AllowedHeaders, wantHeaders) {
			t.Fatalf("AllowedHeaders = %v, want %v", cfg.AllowedHeaders, wantHeaders)
		}
		if cfg.AllowCredentials || cfg.AllowWildcard || cfg.AllowOriginFunc != nil {
			t.Fatalf("unexpected switches: %+v", cfg)
		}
		if cfg.MaxAge != 12*time.Hour {
			t.Fatalf("MaxAge = %s, want 12h", cfg.MaxAge)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("default config Validate = %v", err)
		}
	})

	t.Run("CORSConfigFromEnv reads and normalizes values", func(t *testing.T) {
		env := corsTestEnv(t, map[string]string{
			"CORS_ALLOWED_ORIGINS":   " https://app.example.com , ,https://admin.example.com ",
			"CORS_ALLOWED_METHODS":   " get , post ,, patch ",
			"CORS_ALLOWED_HEADERS":   " content-type , , X-Custom ",
			"CORS_EXPOSED_HEADERS":   " X-Request-ID , , X-Trace ",
			"CORS_ALLOW_CREDENTIALS": "true",
			"CORS_MAX_AGE":           "30m",
			"CORS_ALLOW_WILDCARD":    "true",
		})
		cfg := CORSConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if !slices.Equal(cfg.AllowedOrigins, []string{"https://app.example.com", "https://admin.example.com"}) {
			t.Fatalf("AllowedOrigins = %v", cfg.AllowedOrigins)
		}
		if !slices.Equal(cfg.AllowedMethods, []string{"GET", "POST", "PATCH"}) {
			t.Fatalf("AllowedMethods = %v", cfg.AllowedMethods)
		}
		if !slices.Equal(cfg.AllowedHeaders, []string{"content-type", "X-Custom"}) {
			t.Fatalf("AllowedHeaders = %v", cfg.AllowedHeaders)
		}
		if !slices.Equal(cfg.ExposedHeaders, []string{"X-Request-ID", "X-Trace"}) {
			t.Fatalf("ExposedHeaders = %v", cfg.ExposedHeaders)
		}
		if !cfg.AllowCredentials || !cfg.AllowWildcard || cfg.MaxAge != 30*time.Minute {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})

	t.Run("CORSConfigFromEnv records invalid bool and duration", func(t *testing.T) {
		env := corsTestEnv(t, map[string]string{
			"CORS_ALLOW_CREDENTIALS": "maybe",
			"CORS_ALLOW_WILDCARD":    "nope",
			"CORS_MAX_AGE":           "soon",
		})
		cfg := CORSConfigFromEnv(env)
		err := env.Err()
		if err == nil {
			t.Fatal("env.Err should record invalid bool/duration")
		}
		for _, key := range []string{"CORS_ALLOW_CREDENTIALS", "CORS_ALLOW_WILDCARD", "CORS_MAX_AGE"} {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("env.Err %q missing key %s", err, key)
			}
		}
		if cfg.AllowCredentials || cfg.AllowWildcard || cfg.MaxAge != 12*time.Hour {
			t.Fatalf("fallbacks not applied: %+v", cfg)
		}
	})

	t.Run("CORSConfigFromEnv records negative MaxAge and keeps Validate rejection", func(t *testing.T) {
		env := corsTestEnv(t, map[string]string{
			"CORS_ALLOWED_ORIGINS": "https://app.example.com",
			"CORS_MAX_AGE":         "-1m",
		})
		cfg := CORSConfigFromEnv(env)
		err := env.Err()
		if err == nil || !strings.Contains(err.Error(), "CORS_MAX_AGE") {
			t.Fatalf("env.Err = %v, want CORS_MAX_AGE", err)
		}
		if cfg.MaxAge != -time.Minute {
			t.Fatalf("MaxAge = %s, want -1m", cfg.MaxAge)
		}
		if cfg.Validate() == nil {
			t.Fatal("Validate should reject negative MaxAge")
		}
		if _, err := CORS(cfg); err == nil {
			t.Fatal("CORS should reject negative MaxAge")
		}
	})

	t.Run("Validate conflicts and invalid configs", func(t *testing.T) {
		invalid := []struct {
			name string
			cfg  CORSConfig
		}{
			{"wildcard with credentials", CORSConfig{AllowedOrigins: []string{"*"}, AllowCredentials: true}},
			{"explicit wildcard with credentials", CORSConfig{AllowedOrigins: []string{"https://app.example.com", "*"}, AllowCredentials: true}},
			{"negative max age", CORSConfig{AllowedOrigins: []string{"https://app.example.com"}, MaxAge: -time.Second}},
			{"invalid origin", CORSConfig{AllowedOrigins: []string{"app.example.com"}}},
			{"multiple wildcards", CORSConfig{AllowedOrigins: []string{"https://*.*.example.com"}, AllowWildcard: true}},
		}
		for _, tc := range invalid {
			t.Run(tc.name, func(t *testing.T) {
				if err := tc.cfg.Validate(); err == nil {
					t.Fatal("Validate should fail")
				}
				if _, err := CORS(tc.cfg); err == nil {
					t.Fatal("CORS should return error instead of panicking")
				}
			})
		}

		valid := []struct {
			name string
			cfg  CORSConfig
		}{
			{"disabled", CORSConfig{}},
			{"explicit origin with credentials", CORSConfig{AllowedOrigins: []string{"https://app.example.com"}, AllowCredentials: true}},
			{"wildcard without credentials", CORSConfig{AllowedOrigins: []string{"*"}}},
			{"wildcard pattern enabled", CORSConfig{AllowedOrigins: []string{"https://*.example.com"}, AllowWildcard: true}},
			{"origin func", CORSConfig{AllowOriginFunc: func(string) bool { return true }}},
		}
		for _, tc := range valid {
			t.Run(tc.name, func(t *testing.T) {
				if err := tc.cfg.Validate(); err != nil {
					t.Fatalf("Validate = %v", err)
				}
				if _, err := CORS(tc.cfg); err != nil {
					t.Fatalf("CORS = %v", err)
				}
			})
		}
	})

	t.Run("preflight and normal requests for explicit origin", func(t *testing.T) {
		origin := "https://app.example.com"
		cfg := CORSConfig{
			AllowedOrigins:   []string{origin},
			AllowCredentials: true,
			ExposedHeaders:   []string{"X-Request-ID"},
			MaxAge:           10 * time.Minute,
		}

		t.Run("allowed preflight returns 204", func(t *testing.T) {
			called := false
			w := serveCORS(t, cfg, http.MethodOptions, "/test", map[string]string{
				"Origin":                         origin,
				"Access-Control-Request-Method":  "POST",
				"Access-Control-Request-Headers": "Content-Type, Authorization",
			}, func(c *gin.Context) {
				called = true
				c.String(http.StatusOK, "handler")
			})
			if w.Code != http.StatusNoContent || called || w.Body.Len() != 0 {
				t.Fatalf("status=%d called=%v body=%q", w.Code, called, w.Body.String())
			}
			h := w.Header()
			if h.Get("Access-Control-Allow-Origin") != origin {
				t.Fatalf("Allow-Origin = %q", h.Get("Access-Control-Allow-Origin"))
			}
			if h.Get("Access-Control-Allow-Credentials") != "true" {
				t.Fatalf("Allow-Credentials = %q", h.Get("Access-Control-Allow-Credentials"))
			}
			if got := h.Get("Access-Control-Allow-Methods"); got != "GET,POST,PUT,PATCH,DELETE,OPTIONS,HEAD" {
				t.Fatalf("Allow-Methods = %q", got)
			}
			if !headerHasValue(h, "Access-Control-Allow-Headers", "Authorization") ||
				!headerHasValue(h, "Access-Control-Allow-Headers", "Content-Type") {
				t.Fatalf("Allow-Headers = %v", h.Values("Access-Control-Allow-Headers"))
			}
			if h.Get("Access-Control-Max-Age") != "600" {
				t.Fatalf("Max-Age = %q", h.Get("Access-Control-Max-Age"))
			}
			if !headerHasValue(h, "Vary", "Origin") {
				t.Fatalf("Vary = %v", h.Values("Vary"))
			}
		})

		t.Run("denied preflight returns 403 without envelope", func(t *testing.T) {
			called := false
			w := serveCORS(t, cfg, http.MethodOptions, "/test", map[string]string{
				"Origin":                        "https://evil.example.com",
				"Access-Control-Request-Method": "POST",
			}, func(c *gin.Context) {
				called = true
				c.String(http.StatusOK, "handler")
			})
			if w.Code != http.StatusForbidden || called {
				t.Fatalf("status=%d called=%v", w.Code, called)
			}
			if strings.Contains(w.Body.String(), `"code"`) {
				t.Fatalf("protocol response should not be enveloped: %q", w.Body.String())
			}
			if w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("Allow-Origin should be absent")
			}
		})

		t.Run("allowed normal request adds headers", func(t *testing.T) {
			called := false
			w := serveCORS(t, cfg, http.MethodGet, "/test", map[string]string{"Origin": origin},
				func(c *gin.Context) {
					called = true
					c.String(http.StatusOK, "ok")
				})
			if w.Code != http.StatusOK || !called || w.Body.String() != "ok" {
				t.Fatalf("status=%d called=%v body=%q", w.Code, called, w.Body.String())
			}
			h := w.Header()
			if h.Get("Access-Control-Allow-Origin") != origin || h.Get("Access-Control-Allow-Credentials") != "true" {
				t.Fatalf("CORS headers = %v", h)
			}
			if !headerHasValue(h, "Access-Control-Expose-Headers", "X-Request-Id") {
				t.Fatalf("Expose-Headers = %v", h.Values("Access-Control-Expose-Headers"))
			}
			if !headerHasValue(h, "Vary", "Origin") {
				t.Fatalf("Vary = %v", h.Values("Vary"))
			}
		})

		t.Run("denied normal request returns 403 without handler", func(t *testing.T) {
			called := false
			w := serveCORS(t, cfg, http.MethodGet, "/test", map[string]string{"Origin": "https://evil.example.com"},
				func(c *gin.Context) {
					called = true
					c.String(http.StatusOK, "ok")
				})
			if w.Code != http.StatusForbidden || called {
				t.Fatalf("status=%d called=%v", w.Code, called)
			}
			if strings.Contains(w.Body.String(), `"code"`) {
				t.Fatalf("protocol response should not be enveloped: %q", w.Body.String())
			}
		})

		t.Run("request without Origin is untouched", func(t *testing.T) {
			called := false
			w := serveCORS(t, cfg, http.MethodGet, "/test", nil, func(c *gin.Context) {
				called = true
				c.String(http.StatusOK, "ok")
			})
			if w.Code != http.StatusOK || !called || w.Body.String() != "ok" {
				t.Fatalf("status=%d called=%v body=%q", w.Code, called, w.Body.String())
			}
			assertNoCORSHeaders(t, w.Header())
		})

		t.Run("MaxAge zero omits preflight cache header", func(t *testing.T) {
			zero := cfg
			zero.MaxAge = 0
			w := serveCORS(t, zero, http.MethodOptions, "/test", map[string]string{
				"Origin":                        origin,
				"Access-Control-Request-Method": "GET",
			}, nil)
			if w.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want 204", w.Code)
			}
			if got := w.Header().Get("Access-Control-Max-Age"); got != "" {
				t.Fatalf("Max-Age = %q, want absent", got)
			}
		})

		t.Run("programmatic methods and headers are normalized", func(t *testing.T) {
			normalized := CORSConfig{
				AllowedOrigins: []string{origin},
				AllowedMethods: []string{" get ", "", "PoSt"},
				AllowedHeaders: []string{" content-type ", "", "X-Token"},
			}
			w := serveCORS(t, normalized, http.MethodOptions, "/test", map[string]string{
				"Origin":                        origin,
				"Access-Control-Request-Method": "POST",
			}, nil)
			if w.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want 204", w.Code)
			}
			if got := w.Header().Get("Access-Control-Allow-Methods"); got != "GET,POST" {
				t.Fatalf("Allow-Methods = %q", got)
			}
			if got := w.Header().Get("Access-Control-Allow-Headers"); got != "Content-Type,X-Token" {
				t.Fatalf("Allow-Headers = %q", got)
			}
		})
	})

	t.Run("wildcard origins allow all when credentials are off", func(t *testing.T) {
		cfg := CORSConfig{AllowedOrigins: []string{"*"}}
		called := false
		w := serveCORS(t, cfg, http.MethodGet, "/test", map[string]string{"Origin": "https://anything.example.com"},
			func(c *gin.Context) {
				called = true
				c.String(http.StatusOK, "ok")
			})
		if w.Code != http.StatusOK || !called {
			t.Fatalf("status=%d called=%v", w.Code, called)
		}
		if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Fatalf("Allow-Origin = %q, want *", got)
		}

		called = false
		w = serveCORS(t, cfg, http.MethodOptions, "/test", map[string]string{
			"Origin":                        "https://anything.example.com",
			"Access-Control-Request-Method": "GET",
		}, func(c *gin.Context) { called = true })
		if w.Code != http.StatusNoContent || called {
			t.Fatalf("preflight status=%d called=%v", w.Code, called)
		}
		if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Fatalf("preflight Allow-Origin = %q, want *", got)
		}
	})

	t.Run("AllowOriginFunc takes precedence over AllowedOrigins", func(t *testing.T) {
		cfg := CORSConfig{
			AllowedOrigins:  []string{"https://ignored.example.com"},
			AllowOriginFunc: func(origin string) bool { return origin == "https://allowed.example.com" },
		}
		w := serveCORS(t, cfg, http.MethodGet, "/test", map[string]string{"Origin": "https://allowed.example.com"},
			func(c *gin.Context) { c.String(http.StatusOK, "ok") })
		if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "https://allowed.example.com" {
			t.Fatalf("allowed: status=%d headers=%v", w.Code, w.Header())
		}
		w = serveCORS(t, cfg, http.MethodGet, "/test", map[string]string{"Origin": "https://ignored.example.com"},
			func(c *gin.Context) { c.String(http.StatusOK, "ok") })
		if w.Code != http.StatusForbidden {
			t.Fatalf("ignored origin status = %d, want 403", w.Code)
		}
	})

	t.Run("AllowWildcard controls subdomain matching", func(t *testing.T) {
		cfg := CORSConfig{AllowedOrigins: []string{"https://*.example.com"}, AllowWildcard: true}
		allowed := serveCORS(t, cfg, http.MethodOptions, "/test", map[string]string{
			"Origin":                        "https://api.example.com",
			"Access-Control-Request-Method": "GET",
		}, nil)
		if allowed.Code != http.StatusNoContent ||
			allowed.Header().Get("Access-Control-Allow-Origin") != "https://api.example.com" {
			t.Fatalf("wildcard preflight: status=%d headers=%v", allowed.Code, allowed.Header())
		}
		for _, origin := range []string{"https://api.other.com", "http://api.example.com"} {
			w := serveCORS(t, cfg, http.MethodOptions, "/test", map[string]string{
				"Origin":                        origin,
				"Access-Control-Request-Method": "GET",
			}, nil)
			if w.Code != http.StatusForbidden {
				t.Fatalf("origin %s: status=%d, want 403", origin, w.Code)
			}
		}

		cfg.AllowWildcard = false
		disabled := serveCORS(t, cfg, http.MethodOptions, "/test", map[string]string{
			"Origin":                        "https://api.example.com",
			"Access-Control-Request-Method": "GET",
		}, nil)
		if disabled.Code != http.StatusForbidden {
			t.Fatalf("wildcard disabled: status=%d, want 403", disabled.Code)
		}
	})

	t.Run("disabled CORS is a no-op", func(t *testing.T) {
		mw, err := CORS(CORSConfig{})
		if err != nil {
			t.Fatalf("CORS: %v", err)
		}
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.Use(mw)
		called := false
		r.GET("/test", func(c *gin.Context) {
			called = true
			c.String(http.StatusOK, "ok")
		})

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Origin", "https://app.example.com")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK || !called || w.Body.String() != "ok" {
			t.Fatalf("normal request: status=%d called=%v body=%q", w.Code, called, w.Body.String())
		}
		assertNoCORSHeaders(t, w.Header())

		called = false
		req = httptest.NewRequest(http.MethodOptions, "/test", nil)
		req.Header.Set("Origin", "https://app.example.com")
		req.Header.Set("Access-Control-Request-Method", "GET")
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("preflight status = %d, want 404/405", w.Code)
		}
		if called {
			t.Fatal("handler should not be called for unmatched OPTIONS")
		}
		assertNoCORSHeaders(t, w.Header())
	})

	t.Run("global CORS does not rewrite normal error responses", func(t *testing.T) {
		const origin = "https://app.example.com"
		mw, err := CORS(CORSConfig{AllowedOrigins: []string{origin}})
		if err != nil {
			t.Fatalf("CORS: %v", err)
		}
		logger, _ := newJSONLogger()
		gin.SetMode(gin.TestMode)
		r := gin.New()
		r.Use(mw)
		r.GET("/test", WrapWith(func(c *Context) (any, error) {
			return nil, NewBizError(40000, "bad")
		}, WrapOptions{Logger: logger}))

		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		if env.Code != 40000 || env.Msg != "bad" {
			t.Fatalf("envelope rewritten: %+v", env)
		}
		if w.Header().Get("Access-Control-Allow-Origin") != origin {
			t.Fatalf("Allow-Origin = %q", w.Header().Get("Access-Control-Allow-Origin"))
		}
	})
}
