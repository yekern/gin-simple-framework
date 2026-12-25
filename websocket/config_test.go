package websocket

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

var websocketEnvKeys = []string{
	"WEBSOCKET_ALLOWED_ORIGINS",
	"WEBSOCKET_READ_LIMIT",
	"WEBSOCKET_HANDSHAKE_TIMEOUT",
	"WEBSOCKET_WRITE_TIMEOUT",
	"WEBSOCKET_PING_INTERVAL",
	"WEBSOCKET_PONG_WAIT",
	"WEBSOCKET_SEND_BUFFER",
	"WEBSOCKET_SHUTDOWN_TIMEOUT",
}

func websocketTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	for _, key := range websocketEnvKeys {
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
		env := websocketTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.HandshakeTimeout != 10*time.Second || cfg.ReadLimit != 65536 ||
			cfg.WriteTimeout != 10*time.Second || cfg.PingInterval != 30*time.Second ||
			cfg.PongWait != 60*time.Second || cfg.SendBuffer != 64 ||
			cfg.ShutdownTimeout != 5*time.Second {
			t.Fatalf("unexpected defaults: %+v", cfg)
		}
		if len(cfg.AllowedOrigins) != 0 || len(cfg.Subprotocols) != 0 || cfg.CheckOrigin != nil {
			t.Fatalf("unexpected code-only defaults: %+v", cfg)
		}
		if cfg.Logger != slog.Default() {
			t.Fatalf("expected default logger")
		}
	})

	t.Run("zero config uses defaults", func(t *testing.T) {
		hub, err := New(Config{})
		if err != nil {
			t.Fatalf("New(Config{}): %v", err)
		}
		if hub.cfg.HandshakeTimeout != 10*time.Second || hub.cfg.ReadLimit != 65536 ||
			hub.cfg.WriteTimeout != 10*time.Second || hub.cfg.PingInterval != 30*time.Second ||
			hub.cfg.PongWait != 60*time.Second || hub.cfg.SendBuffer != 64 ||
			hub.cfg.ShutdownTimeout != 5*time.Second {
			t.Fatalf("unexpected normalized config: %+v", hub.cfg)
		}
		if hub.logger == nil || hub.logger != slog.Default() {
			t.Fatalf("expected default logger")
		}
	})

	t.Run("all keys", func(t *testing.T) {
		env := websocketTestEnv(t, map[string]string{
			"WEBSOCKET_ALLOWED_ORIGINS":   "https://Example.com, http://localhost:8080",
			"WEBSOCKET_READ_LIMIT":        "1024",
			"WEBSOCKET_HANDSHAKE_TIMEOUT": "5s",
			"WEBSOCKET_WRITE_TIMEOUT":     "3s",
			"WEBSOCKET_PING_INTERVAL":     "10s",
			"WEBSOCKET_PONG_WAIT":         "20s",
			"WEBSOCKET_SEND_BUFFER":       "8",
			"WEBSOCKET_SHUTDOWN_TIMEOUT":  "7s",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.ReadLimit != 1024 || cfg.HandshakeTimeout != 5*time.Second ||
			cfg.WriteTimeout != 3*time.Second || cfg.PingInterval != 10*time.Second ||
			cfg.PongWait != 20*time.Second || cfg.SendBuffer != 8 ||
			cfg.ShutdownTimeout != 7*time.Second {
			t.Fatalf("unexpected values: %+v", cfg)
		}
		if len(cfg.AllowedOrigins) != 2 || cfg.AllowedOrigins[0] != "https://Example.com" ||
			cfg.AllowedOrigins[1] != "http://localhost:8080" {
			t.Fatalf("unexpected origins: %q", cfg.AllowedOrigins)
		}
	})

	t.Run("invalid values fall back", func(t *testing.T) {
		env := websocketTestEnv(t, map[string]string{
			"WEBSOCKET_READ_LIMIT":        "0",
			"WEBSOCKET_HANDSHAKE_TIMEOUT": "0s",
			"WEBSOCKET_WRITE_TIMEOUT":     "-1s",
			"WEBSOCKET_PING_INTERVAL":     "bogus",
			"WEBSOCKET_PONG_WAIT":         "bogus",
			"WEBSOCKET_SEND_BUFFER":       "-3",
			"WEBSOCKET_SHUTDOWN_TIMEOUT":  "0s",
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		if err == nil {
			t.Fatal("expected env error")
		}
		for _, key := range []string{
			"WEBSOCKET_READ_LIMIT", "WEBSOCKET_HANDSHAKE_TIMEOUT",
			"WEBSOCKET_WRITE_TIMEOUT", "WEBSOCKET_PING_INTERVAL",
			"WEBSOCKET_PONG_WAIT", "WEBSOCKET_SEND_BUFFER",
			"WEBSOCKET_SHUTDOWN_TIMEOUT",
		} {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("error missing %s: %v", key, err)
			}
		}
		if cfg.ReadLimit != 65536 || cfg.HandshakeTimeout != 10*time.Second ||
			cfg.WriteTimeout != 10*time.Second || cfg.PingInterval != 30*time.Second ||
			cfg.PongWait != 60*time.Second || cfg.SendBuffer != 64 ||
			cfg.ShutdownTimeout != 5*time.Second {
			t.Fatalf("unexpected fallback config: %+v", cfg)
		}
	})

	t.Run("ping interval not less than pong wait", func(t *testing.T) {
		env := websocketTestEnv(t, map[string]string{
			"WEBSOCKET_PING_INTERVAL": "20s",
			"WEBSOCKET_PONG_WAIT":     "20s",
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		if err == nil {
			t.Fatal("expected env error")
		}
		if !strings.Contains(err.Error(), "WEBSOCKET_PING_INTERVAL") ||
			!strings.Contains(err.Error(), "WEBSOCKET_PONG_WAIT") {
			t.Fatalf("error should name both keys: %v", err)
		}
		if cfg.PingInterval != 30*time.Second || cfg.PongWait != 60*time.Second {
			t.Fatalf("expected both reset to defaults, got %v/%v", cfg.PingInterval, cfg.PongWait)
		}
	})

	t.Run("invalid origins dropped", func(t *testing.T) {
		env := websocketTestEnv(t, map[string]string{
			"WEBSOCKET_ALLOWED_ORIGINS": "https://good.example, *, ws://bad.example, ftp://bad.example, http://bad.example/path",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err == nil || !strings.Contains(err.Error(), "WEBSOCKET_ALLOWED_ORIGINS") {
			t.Fatalf("expected origin error, got %v", err)
		}
		if len(cfg.AllowedOrigins) != 1 || cfg.AllowedOrigins[0] != "https://good.example" {
			t.Fatalf("unexpected origins: %q", cfg.AllowedOrigins)
		}
	})

	t.Run("new rejects invalid fields", func(t *testing.T) {
		longer := defaultPongWait + time.Second
		cases := map[string]Config{
			"HandshakeTimeout": {HandshakeTimeout: -time.Second},
			"ReadLimit":        {ReadLimit: -1},
			"WriteTimeout":     {WriteTimeout: -time.Second},
			"PingInterval":     {PingInterval: -time.Second},
			"PongWait":         {PongWait: -time.Second},
			"SendBuffer":       {SendBuffer: -1},
			"ShutdownTimeout":  {ShutdownTimeout: -time.Second},
			"AllowedOrigins":   {AllowedOrigins: []string{"*"}},
		}
		for field, cfg := range cases {
			_, err := New(cfg)
			if err == nil {
				t.Fatalf("%s: expected error", field)
			}
			if !strings.Contains(err.Error(), field) {
				t.Fatalf("%s: error should name field: %v", field, err)
			}
		}

		_, err := New(Config{PingInterval: longer})
		if err == nil || !strings.Contains(err.Error(), "PingInterval") || !strings.Contains(err.Error(), "PongWait") {
			t.Fatalf("expected cross-field error naming both fields, got %v", err)
		}
	})

	t.Run("same origin default", func(t *testing.T) {
		hub, err := New(Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		newReq := func(origin string) *http.Request {
			req := httptest.NewRequest(http.MethodGet, "http://example.com/ws", nil)
			req.Host = "example.com"
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			return req
		}
		if !hub.checkOrigin(newReq("")) {
			t.Fatal("missing origin should be allowed")
		}
		if !hub.checkOrigin(newReq("http://example.com")) {
			t.Fatal("same host should be allowed")
		}
		if !hub.checkOrigin(newReq("https://EXAMPLE.com")) {
			t.Fatal("same host ignoring scheme and case should be allowed")
		}
		if hub.checkOrigin(newReq("http://example.com:80")) {
			t.Fatal("port mismatch should be rejected")
		}
		if hub.checkOrigin(newReq("http://evil.example")) {
			t.Fatal("foreign origin should be rejected")
		}
		if hub.checkOrigin(newReq("null")) {
			t.Fatal("null origin should be rejected")
		}
	})

	t.Run("allowed origins exact match", func(t *testing.T) {
		hub, err := New(Config{AllowedOrigins: []string{"https://App.Example.com", "http://localhost:3000"}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		newReq := func(origin string) *http.Request {
			req := httptest.NewRequest(http.MethodGet, "http://localhost/ws", nil)
			req.Host = "localhost"
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			return req
		}
		if !hub.checkOrigin(newReq("")) {
			t.Fatal("missing origin should still be allowed")
		}
		if !hub.checkOrigin(newReq("https://app.example.com")) {
			t.Fatal("scheme+host match should be case-insensitive")
		}
		if !hub.checkOrigin(newReq("http://localhost:3000")) {
			t.Fatal("port match should be allowed")
		}
		if hub.checkOrigin(newReq("http://app.example.com")) {
			t.Fatal("scheme mismatch should be rejected")
		}
		if hub.checkOrigin(newReq("https://app.example.com:8443")) {
			t.Fatal("port mismatch should be rejected")
		}
	})

	t.Run("check origin overrides", func(t *testing.T) {
		called := 0
		hub, err := New(Config{
			AllowedOrigins: []string{"https://allowed.example"},
			CheckOrigin: func(r *http.Request) bool {
				called++
				return r.Header.Get("X-Allow") == "yes"
			},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "http://example.com/ws", nil)
		req.Header.Set("Origin", "https://other.example")
		if hub.checkOrigin(req) {
			t.Fatal("custom CheckOrigin should reject")
		}
		req.Header.Set("X-Allow", "yes")
		if !hub.checkOrigin(req) {
			t.Fatal("custom CheckOrigin should accept")
		}
		if called != 2 {
			t.Fatalf("CheckOrigin called %d times, want 2", called)
		}
	})
}
