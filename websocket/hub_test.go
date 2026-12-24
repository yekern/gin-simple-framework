package websocket

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	gorilla "github.com/gorilla/websocket"

	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func captureLogger(t *testing.T) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return logger, &buf
}

func parseLogEntries(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var entries []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		entries = append(entries, entry)
	}
	return entries
}

func newWSTestServer(t *testing.T, register func(*routing.Engine)) *httptest.Server {
	t.Helper()
	oldDefault := slog.Default()
	slog.SetDefault(discardLogger())
	t.Cleanup(func() { slog.SetDefault(oldDefault) })

	gin.SetMode(gin.TestMode)
	engine, err := routing.New(web.Config{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("routing.New: %v", err)
	}
	register(engine)
	if err := engine.Build(); err != nil {
		t.Fatalf("engine.Build: %v", err)
	}
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

func wsURL(srv *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + path
}

func dialWSTest(srv *httptest.Server, path string, header http.Header) (*gorilla.Conn, *http.Response, error) {
	dialer := gorilla.Dialer{HandshakeTimeout: 3 * time.Second}
	return dialer.Dial(wsURL(srv, path), header)
}

func readCloseError(t *testing.T, conn *gorilla.Conn) *gorilla.CloseError {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	_, _, err := conn.ReadMessage()
	var closeErr *gorilla.CloseError
	if !errors.As(err, &closeErr) {
		t.Fatalf("expected close error, got %v", err)
	}
	return closeErr
}

type upgradeResult struct {
	data any
	err  error
}

func TestUpgrade(t *testing.T) {
	t.Run("upgrade succeeds and handler returns nil nil", func(t *testing.T) {
		logger := discardLogger()
		hub, err := New(Config{Logger: logger})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		wrapped := hub.Handler(func(c *web.Context, conn *Conn) error {
			return nil
		})
		results := make(chan upgradeResult, 1)
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", func(c *web.Context) (any, error) {
				data, err := wrapped(c)
				results <- upgradeResult{data: data, err: err}
				return data, err
			})
		})

		conn, resp, err := dialWSTest(srv, "/ws", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("status = %d, want 101", resp.StatusCode)
		}
		closeErr := readCloseError(t, conn)
		if closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
		result := <-results
		if result.data != nil || result.err != nil {
			t.Fatalf("handler result = (%v, %v), want (nil, nil)", result.data, result.err)
		}
	})

	t.Run("nil handler errors before upgrade", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(nil))
		})

		resp, err := http.Get(srv.URL + "/ws")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if resp.StatusCode == http.StatusSwitchingProtocols {
			t.Fatal("nil handler must not upgrade")
		}
		if got := resp.Header.Get("Content-Type"); !strings.Contains(got, "application/json") {
			t.Fatalf("Content-Type = %q, want JSON envelope", got)
		}
		var envelope struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatalf("decode envelope %q: %v", body, err)
		}
		if envelope.Code == 0 {
			t.Fatalf("expected failure envelope, got %s", body)
		}
	})

	t.Run("handshake failures are plaintext 4xx", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		called := false
		handle := hub.Handler(func(c *web.Context, conn *Conn) error {
			called = true
			return nil
		})
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", handle)
			engine.POST("/ws", handle)
		})

		t.Run("missing upgrade headers", func(t *testing.T) {
			resp, err := http.Get(srv.URL + "/ws")
			if err != nil {
				t.Fatalf("GET: %v", err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Fatalf("Content-Type = %q, want text/plain", ct)
			}
			if strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
				t.Fatalf("handshake failure must not be a JSON envelope: %q", body)
			}
		})

		t.Run("non GET method", func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, srv.URL+"/ws", nil)
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Sec-WebSocket-Version", "13")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("POST: %v", err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Fatalf("Content-Type = %q, want text/plain", ct)
			}
			if strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
				t.Fatalf("handshake failure must not be a JSON envelope: %q", body)
			}
		})

		t.Run("origin rejected", func(t *testing.T) {
			headers := http.Header{"Origin": {"http://evil.example"}}
			conn, resp, err := dialWSTest(srv, "/ws", headers)
			if err == nil {
				conn.Close()
				t.Fatal("expected origin rejection")
			}
			if resp == nil {
				t.Fatalf("expected HTTP response, got %v", err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Fatalf("Content-Type = %q, want text/plain", ct)
			}
			if strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
				t.Fatalf("origin rejection must not be a JSON envelope: %q", body)
			}
			if called {
				t.Fatal("handler must not run when origin is rejected")
			}
		})
	})

	t.Run("allowed origins accepted", func(t *testing.T) {
		hub, err := New(Config{
			Logger:         discardLogger(),
			AllowedOrigins: []string{"https://app.example"},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			engine.GET("/ws", hub.Handler(func(c *web.Context, conn *Conn) error { return nil }))
		})
		conn, resp, err := dialWSTest(srv, "/ws", http.Header{"Origin": {"https://app.example"}})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer conn.Close()
		if resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("status = %d, want 101", resp.StatusCode)
		}
		if closeErr := readCloseError(t, conn); closeErr.Code != CloseNormal {
			t.Fatalf("close code = %d, want 1000", closeErr.Code)
		}
	})

	t.Run("upstream auth failure does not upgrade", func(t *testing.T) {
		hub, err := New(Config{Logger: discardLogger()})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		called := false
		srv := newWSTestServer(t, func(engine *routing.Engine) {
			group := engine.Group("/ws", gin.HandlerFunc(func(gc *gin.Context) {
				gc.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
					"code": 40100,
					"msg":  "unauthorized",
					"data": nil,
				})
			}))
			group.GET("/echo", hub.Handler(func(c *web.Context, conn *Conn) error {
				called = true
				return nil
			}))
		})

		conn, resp, err := dialWSTest(srv, "/ws/echo", nil)
		if err == nil {
			conn.Close()
			t.Fatal("expected dial failure")
		}
		if resp == nil {
			t.Fatalf("expected HTTP response, got %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", resp.StatusCode)
		}
		body, _ := io.ReadAll(resp.Body)
		if !strings.Contains(string(body), `"code":40100`) {
			t.Fatalf("expected JSON failure envelope, got %q", body)
		}
		if called {
			t.Fatal("handler must not run when upstream auth fails")
		}
	})
}
