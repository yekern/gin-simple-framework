package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

var serverEnvKeys = []string{
	"APP_NAME",
	"APP_ENV",
	"APP_DEBUG",
	"APP_TIMEZONE",
	"APP_LOCALE",
	"APP_FALLBACK_LOCALE",
	"HTTP_HOST",
	"HTTP_PORT",
	"HTTP_READ_HEADER_TIMEOUT",
	"HTTP_READ_TIMEOUT",
	"HTTP_IDLE_TIMEOUT",
	"HTTP_SHUTDOWN_TIMEOUT",
	"HTTP_BODY_LIMIT",
	"HTTP_TRUSTED_PROXIES",
}

func serverTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	for _, key := range serverEnvKeys {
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

func testHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
		},
	}
}

func waitServerError(t *testing.T, ch <-chan error, timeout time.Duration) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(timeout):
		t.Fatal("timed out waiting for server to finish")
		return nil
	}
}

type buildableTestHandler struct {
	buildErr error
	served   atomic.Bool
	body     string
}

func (h *buildableTestHandler) Build() error {
	return h.buildErr
}

func (h *buildableTestHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.served.Store(true)
	if h.body != "" {
		_, _ = io.WriteString(w, h.body)
	}
}

func TestServerTimeoutSemantics(t *testing.T) {
	defaults := ServerConfig{
		Addr:              ":8080",
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ShutdownTimeout:   10 * time.Second,
	}
	keys := []string{
		"HTTP_READ_HEADER_TIMEOUT",
		"HTTP_READ_TIMEOUT",
		"HTTP_IDLE_TIMEOUT",
		"HTTP_SHUTDOWN_TIMEOUT",
	}
	for _, key := range keys {
		for _, raw := range []string{"0s", "-5s", "bad"} {
			t.Run(key+"/"+raw, func(t *testing.T) {
				env := serverTestEnv(t, map[string]string{
					"HTTP_HOST": "127.0.0.1",
					"HTTP_PORT": "9003",
					key:         raw,
				})
				want := defaults
				want.Addr = "127.0.0.1:9003"
				if got := ServerConfigFromEnv(env); got != want {
					t.Fatalf("ServerConfigFromEnv = %+v, want %+v", got, want)
				}
				err := env.Err()
				if err == nil || !strings.Contains(err.Error(), key) {
					t.Fatalf("env.Err = %v, want error for %s", err, key)
				}
				if raw == "0s" || strings.HasPrefix(raw, "-") {
					if !strings.Contains(err.Error(), "must be positive") {
						t.Fatalf("env.Err = %v, want must be positive", err)
					}
				}
			})
		}
	}
	t.Run("all zero or negative keys", func(t *testing.T) {
		env := serverTestEnv(t, map[string]string{
			"HTTP_READ_HEADER_TIMEOUT": "0s",
			"HTTP_READ_TIMEOUT":        "-1s",
			"HTTP_IDLE_TIMEOUT":        "0",
			"HTTP_SHUTDOWN_TIMEOUT":    "-1ms",
		})
		if got := ServerConfigFromEnv(env); got != defaults {
			t.Fatalf("ServerConfigFromEnv = %+v, want %+v", got, defaults)
		}
		err := env.Err()
		if err == nil {
			t.Fatal("env.Err should record non-positive timeouts")
		}
		for _, key := range keys {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("env.Err %q missing key %s", err, key)
			}
		}
		if !strings.Contains(err.Error(), "must be positive") {
			t.Fatalf("env.Err %q missing must be positive", err)
		}
	})
	t.Run("NewServer writes timeouts as given", func(t *testing.T) {
		explicit := NewServer(http.NotFoundHandler(), ServerConfig{
			ReadHeaderTimeout: time.Second,
			ReadTimeout:       2 * time.Second,
			IdleTimeout:       3 * time.Second,
			ShutdownTimeout:   4 * time.Second,
		})
		if explicit.ReadHeaderTimeout != time.Second ||
			explicit.ReadTimeout != 2*time.Second ||
			explicit.IdleTimeout != 3*time.Second ||
			explicit.cfg.ShutdownTimeout != 4*time.Second {
			t.Fatalf("explicit timeouts = %+v cfg=%+v", explicit.Server, explicit.cfg)
		}
		zero := NewServer(http.NotFoundHandler(), ServerConfig{})
		if zero.Addr != ":8080" ||
			zero.ReadHeaderTimeout != 0 ||
			zero.ReadTimeout != 0 ||
			zero.IdleTimeout != 0 ||
			zero.cfg.ShutdownTimeout != 0 {
			t.Fatalf("zero timeouts must not be replaced: %+v cfg=%+v", zero.Server, zero.cfg)
		}
	})
}

func TestServerReadTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	started := make(chan struct{})
	readErrCh := make(chan error, 1)
	logger, _ := newJSONLogger()
	srv := NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		_, err := io.ReadAll(r.Body)
		readErrCh <- err
	}), ServerConfig{
		ReadTimeout:     100 * time.Millisecond,
		ShutdownTimeout: time.Second,
		Logger:          logger,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx, ln) }()

	conn, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	start := time.Now()
	_, err = fmt.Fprintf(conn, "POST /slow HTTP/1.1\r\nHost: %s\r\nContent-Length: 100\r\n\r\n", ln.Addr().String())
	if err != nil {
		t.Fatalf("write headers: %v", err)
	}

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}
	select {
	case bodyErr := <-readErrCh:
		if bodyErr == nil {
			t.Fatal("slow request body read succeeded despite ReadTimeout")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("slow request body bounded after %s, want < 1s", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("slow request body was not bounded by ReadTimeout")
	}

	_ = conn.Close()
	cancel()
	if err := waitServerError(t, serveErr, 2*time.Second); err != nil {
		t.Fatalf("Serve: %v", err)
	}
}

func TestServer(t *testing.T) {
	t.Run("ConfigFromEnv defaults", func(t *testing.T) {
		env := serverTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Debug || cfg.Logger != nil || cfg.Validator != nil || len(cfg.TrustedProxies) != 0 {
			t.Fatalf("unexpected config fields: %+v", cfg)
		}
		if cfg.BodyLimit != 1048576 {
			t.Fatalf("BodyLimit = %d, want 1048576", cfg.BodyLimit)
		}
		wantServer := ServerConfig{
			Addr:              ":8080",
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       2 * time.Minute,
			ShutdownTimeout:   10 * time.Second,
		}
		if cfg.Server != wantServer {
			t.Fatalf("Server = %+v, want %+v", cfg.Server, wantServer)
		}

		env2 := serverTestEnv(t, nil)
		if got := ServerConfigFromEnv(env2); got != wantServer {
			t.Fatalf("ServerConfigFromEnv = %+v, want %+v", got, wantServer)
		}
		if err := env2.Err(); err != nil {
			t.Fatalf("env2.Err = %v", err)
		}
	})

	t.Run("ConfigFromEnv reads APP_DEBUG, proxies and server settings", func(t *testing.T) {
		env := serverTestEnv(t, map[string]string{
			"APP_DEBUG":                "true",
			"HTTP_HOST":                "127.0.0.1",
			"HTTP_PORT":                "9090",
			"HTTP_READ_HEADER_TIMEOUT": "5s",
			"HTTP_READ_TIMEOUT":        "7s",
			"HTTP_IDLE_TIMEOUT":        "30s",
			"HTTP_SHUTDOWN_TIMEOUT":    "15s",
			"HTTP_BODY_LIMIT":          "2048",
			"HTTP_TRUSTED_PROXIES":     " 10.0.0.0/8, ,127.0.0.1/32 ",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if !cfg.Debug {
			t.Fatal("Debug should be true")
		}
		if !slices.Equal(cfg.TrustedProxies, []string{"10.0.0.0/8", "127.0.0.1/32"}) {
			t.Fatalf("TrustedProxies = %v", cfg.TrustedProxies)
		}
		if cfg.BodyLimit != 2048 {
			t.Fatalf("BodyLimit = %d, want 2048", cfg.BodyLimit)
		}
		wantServer := ServerConfig{
			Addr:              "127.0.0.1:9090",
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       7 * time.Second,
			IdleTimeout:       30 * time.Second,
			ShutdownTimeout:   15 * time.Second,
		}
		if cfg.Server != wantServer {
			t.Fatalf("Server = %+v, want %+v", cfg.Server, wantServer)
		}
		if got := ServerConfigFromEnv(env); got != wantServer {
			t.Fatalf("ServerConfigFromEnv = %+v, want %+v", got, wantServer)
		}
	})

	t.Run("ServerConfigFromEnv ignores APP_DEBUG and proxies", func(t *testing.T) {
		env := serverTestEnv(t, map[string]string{
			"APP_DEBUG":            "not-a-bool",
			"HTTP_HOST":            "127.0.0.1",
			"HTTP_PORT":            "9001",
			"HTTP_TRUSTED_PROXIES": "10.0.0.1",
		})
		cfg := ServerConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("ServerConfigFromEnv should not read APP_DEBUG: %v", err)
		}
		if cfg.Addr != "127.0.0.1:9001" ||
			cfg.ReadHeaderTimeout != 10*time.Second ||
			cfg.ReadTimeout != 30*time.Second ||
			cfg.IdleTimeout != 2*time.Minute ||
			cfg.ShutdownTimeout != 10*time.Second {
			t.Fatalf("ServerConfigFromEnv = %+v", cfg)
		}
	})

	t.Run("ConfigFromEnv records invalid values with fallbacks", func(t *testing.T) {
		env := serverTestEnv(t, map[string]string{
			"APP_DEBUG":                "maybe",
			"HTTP_HOST":                "127.0.0.1",
			"HTTP_PORT":                "9002",
			"HTTP_READ_HEADER_TIMEOUT": "soon",
			"HTTP_READ_TIMEOUT":        "later",
			"HTTP_IDLE_TIMEOUT":        "bad",
			"HTTP_SHUTDOWN_TIMEOUT":    "nope",
			"HTTP_BODY_LIMIT":          "many",
		})
		cfg := ConfigFromEnv(env)
		err := env.Err()
		if err == nil {
			t.Fatal("env.Err should record invalid values")
		}
		wantServer := ServerConfig{
			Addr:              "127.0.0.1:9002",
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       2 * time.Minute,
			ShutdownTimeout:   10 * time.Second,
		}
		if cfg.Debug || cfg.Server != wantServer || cfg.BodyLimit != 1048576 {
			t.Fatalf("fallback config = %+v", cfg)
		}
		for _, key := range []string{"APP_DEBUG", "HTTP_READ_HEADER_TIMEOUT", "HTTP_READ_TIMEOUT", "HTTP_IDLE_TIMEOUT", "HTTP_SHUTDOWN_TIMEOUT", "HTTP_BODY_LIMIT"} {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("env.Err %q missing key %s", err, key)
			}
		}
	})

	t.Run("host and port assembly", func(t *testing.T) {
		env := serverTestEnv(t, map[string]string{"HTTP_HOST": "::1", "HTTP_PORT": "9090"})
		cfg := ServerConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Addr != "[::1]:9090" {
			t.Fatalf("Addr = %q, want [::1]:9090", cfg.Addr)
		}
		for _, port := range []string{"-1", "70000", "abc"} {
			bad := serverTestEnv(t, map[string]string{"HTTP_PORT": port})
			got := ServerConfigFromEnv(bad)
			if got.Addr != ":8080" {
				t.Errorf("HTTP_PORT=%s Addr = %q, want :8080 fallback", port, got.Addr)
			}
			err := bad.Err()
			if err == nil || !strings.Contains(err.Error(), "HTTP_PORT") {
				t.Errorf("HTTP_PORT=%s env.Err = %v, want HTTP_PORT error", port, err)
			}
		}
	})

	t.Run("NewServer configures http.Server", func(t *testing.T) {
		handler := http.NewServeMux()
		logger, _ := newJSONLogger()
		cfg := ServerConfig{
			Addr:              "127.0.0.1:9999",
			ReadHeaderTimeout: 3 * time.Second,
			ReadTimeout:       6 * time.Second,
			IdleTimeout:       4 * time.Second,
			ShutdownTimeout:   5 * time.Second,
			Logger:            logger,
		}
		srv := NewServer(handler, cfg)
		if srv.Server == nil {
			t.Fatal("embedded http.Server is nil")
		}
		if srv.Handler != handler {
			t.Fatal("handler not attached")
		}
		if srv.Addr != "127.0.0.1:9999" ||
			srv.ReadHeaderTimeout != 3*time.Second ||
			srv.ReadTimeout != 6*time.Second ||
			srv.IdleTimeout != 4*time.Second ||
			srv.WriteTimeout != 0 {
			t.Fatalf("http.Server fields = %+v", srv.Server)
		}
		if srv.cfg.ShutdownTimeout != 5*time.Second {
			t.Fatalf("ShutdownTimeout = %s, want 5s", srv.cfg.ShutdownTimeout)
		}
		if srv.logger == nil {
			t.Fatal("logger is nil")
		}
	})

	t.Run("Run returns listen error when port is occupied", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()
		logger, _ := newJSONLogger()
		srv := NewServer(http.NotFoundHandler(), ServerConfig{
			Addr:            ln.Addr().String(),
			ShutdownTimeout: time.Second,
			Logger:          logger,
		})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Run(ctx); err == nil {
			t.Fatal("Run should fail when the address is occupied")
		}
	})

	t.Run("Serve serves requests and stops on ctx cancellation", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		logger, buf := newJSONLogger()
		srv := NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "ok")
		}), ServerConfig{ShutdownTimeout: time.Second, Logger: logger})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		errCh := make(chan error, 1)
		go func() { errCh <- srv.Serve(ctx, ln) }()

		client := testHTTPClient()
		resp, err := client.Get("http://" + ln.Addr().String() + "/test")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil || resp.StatusCode != http.StatusOK || string(body) != "ok" {
			t.Fatalf("response = %d %q err=%v", resp.StatusCode, body, readErr)
		}
		client.CloseIdleConnections()
		cancel()
		if err := waitServerError(t, errCh, 2*time.Second); err != nil {
			t.Fatalf("Serve: %v", err)
		}

		logs := parseLogs(t, buf)
		var sawListening, sawStopped bool
		for _, entry := range logs {
			if entry["component"] != "http" {
				t.Fatalf("log missing component=http: %v", entry)
			}
			if entry["msg"] == "http server listening" {
				sawListening = true
			}
			if entry["msg"] == "http server stopped" {
				sawStopped = true
			}
		}
		if !sawListening || !sawStopped {
			t.Fatalf("logs = %s", buf.String())
		}
	})

	t.Run("Serve waits for in-flight requests before shutdown", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		started := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseRequest := func() {
			releaseOnce.Do(func() { close(release) })
		}
		t.Cleanup(releaseRequest)

		logger, _ := newJSONLogger()
		srv := NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release
			_, _ = io.WriteString(w, "done")
		}), ServerConfig{ShutdownTimeout: 2 * time.Second, Logger: logger})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		serveErr := make(chan error, 1)
		go func() { serveErr <- srv.Serve(ctx, ln) }()

		client := testHTTPClient()
		type result struct {
			status int
			body   string
			err    error
		}
		resCh := make(chan result, 1)
		go func() {
			resp, err := client.Get("http://" + ln.Addr().String() + "/test")
			if err != nil {
				resCh <- result{err: err}
				return
			}
			defer resp.Body.Close()
			b, readErr := io.ReadAll(resp.Body)
			if readErr != nil {
				resCh <- result{err: readErr}
				return
			}
			resCh <- result{status: resp.StatusCode, body: string(b)}
		}()

		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("in-flight request did not start")
		}
		cancel()
		select {
		case err := <-serveErr:
			t.Fatalf("Serve returned before in-flight request completed: %v", err)
		case <-time.After(50 * time.Millisecond):
		}
		releaseRequest()
		select {
		case res := <-resCh:
			if res.err != nil || res.status != http.StatusOK || res.body != "done" {
				t.Fatalf("in-flight response = %+v", res)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("in-flight request did not complete")
		}
		if err := waitServerError(t, serveErr, 2*time.Second); err != nil {
			t.Fatalf("Serve: %v", err)
		}
	})

	t.Run("Serve forces close after shutdown timeout", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		started := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseRequest := func() {
			releaseOnce.Do(func() { close(release) })
		}
		t.Cleanup(releaseRequest)

		logger, buf := newJSONLogger()
		srv := NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release
		}), ServerConfig{ShutdownTimeout: 30 * time.Millisecond, Logger: logger})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		serveErr := make(chan error, 1)
		go func() { serveErr <- srv.Serve(ctx, ln) }()

		client := testHTTPClient()
		reqDone := make(chan struct{})
		go func() {
			defer close(reqDone)
			resp, err := client.Get("http://" + ln.Addr().String() + "/test")
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
		}()

		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("request did not start")
		}
		cancel()
		err = waitServerError(t, serveErr, 2*time.Second)
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Serve error = %v, want DeadlineExceeded", err)
		}
		select {
		case <-reqDone:
		case <-time.After(2 * time.Second):
			t.Fatal("client request did not finish after forced close")
		}
		releaseRequest()

		var sawTimeout bool
		for _, entry := range parseLogs(t, buf) {
			if entry["level"] == "ERROR" && entry["component"] == "http" {
				sawTimeout = true
			}
		}
		if !sawTimeout {
			t.Fatalf("missing shutdown timeout log: %s", buf.String())
		}
	})

	t.Run("Serve returns Build error without serving", func(t *testing.T) {
		buildErr := errors.New("build failed")
		handler := &buildableTestHandler{buildErr: buildErr}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		logger, _ := newJSONLogger()
		srv := NewServer(handler, ServerConfig{ShutdownTimeout: time.Second, Logger: logger})
		if err := srv.Serve(context.Background(), ln); !errors.Is(err, buildErr) {
			t.Fatalf("Serve error = %v, want %v", err, buildErr)
		}
		if handler.served.Load() {
			t.Fatal("handler should not be served when Build fails")
		}
		if tcpLn, ok := ln.(*net.TCPListener); ok {
			_ = tcpLn.SetDeadline(time.Now())
		}
		_, acceptErr := ln.Accept()
		if acceptErr == nil || !errors.Is(acceptErr, net.ErrClosed) {
			t.Fatalf("listener should be closed after build failure: %v", acceptErr)
		}
	})

	t.Run("Serve calls Build and serves when it succeeds", func(t *testing.T) {
		handler := &buildableTestHandler{body: "built"}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		logger, _ := newJSONLogger()
		srv := NewServer(handler, ServerConfig{ShutdownTimeout: time.Second, Logger: logger})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		errCh := make(chan error, 1)
		go func() { errCh <- srv.Serve(ctx, ln) }()

		client := testHTTPClient()
		resp, err := client.Get("http://" + ln.Addr().String() + "/test")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil || resp.StatusCode != http.StatusOK || string(body) != "built" {
			t.Fatalf("response = %d %q err=%v", resp.StatusCode, body, readErr)
		}
		if !handler.served.Load() {
			t.Fatal("handler was not served")
		}
		client.CloseIdleConnections()
		cancel()
		if err := waitServerError(t, errCh, 2*time.Second); err != nil {
			t.Fatalf("Serve: %v", err)
		}
	})

	t.Run("Shutdown forwards to http.Server", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		logger, _ := newJSONLogger()
		srv := NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "ok")
		}), ServerConfig{ShutdownTimeout: time.Second, Logger: logger})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		errCh := make(chan error, 1)
		go func() { errCh <- srv.Serve(ctx, ln) }()

		client := testHTTPClient()
		resp, err := client.Get("http://" + ln.Addr().String() + "/test")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		client.CloseIdleConnections()

		if err := srv.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
		if err := waitServerError(t, errCh, 2*time.Second); err != nil {
			t.Fatalf("Serve: %v", err)
		}
	})

	t.Run("Run serves and stops on context cancellation", func(t *testing.T) {
		probe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen probe: %v", err)
		}
		addr := probe.Addr().String()
		_ = probe.Close()

		logger, _ := newJSONLogger()
		srv := NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "run-ok")
		}), ServerConfig{Addr: addr, ShutdownTimeout: time.Second, Logger: logger})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		errCh := make(chan error, 1)
		go func() { errCh <- srv.Run(ctx) }()

		client := testHTTPClient()
		deadline := time.Now().Add(2 * time.Second)
		for {
			resp, getErr := client.Get("http://" + addr + "/test")
			if getErr == nil {
				body, readErr := io.ReadAll(resp.Body)
				resp.Body.Close()
				if readErr != nil || resp.StatusCode != http.StatusOK || string(body) != "run-ok" {
					t.Fatalf("response = %d %q err=%v", resp.StatusCode, body, readErr)
				}
				break
			}
			select {
			case err := <-errCh:
				t.Fatalf("Run exited before serving: %v", err)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("Run did not start serving: %v", getErr)
			}
			time.Sleep(10 * time.Millisecond)
		}
		client.CloseIdleConnections()
		cancel()
		if err := waitServerError(t, errCh, 2*time.Second); err != nil {
			t.Fatalf("Run: %v", err)
		}
	})
}
