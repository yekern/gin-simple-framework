package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

func newTestClient(t *testing.T, opts ...Option) *Client {
	t.Helper()
	silent := WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))
	c := New(append([]Option{silent}, opts...)...)
	t.Cleanup(c.CloseIdleConnections)
	return c
}

func captureLogger(level slog.Level) (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level}))
	return logger, &buf
}

// unusedPort returns a local address that is no longer listening.
func unusedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return addr
}

type failingReadBody struct {
	err    error
	closed atomic.Bool
}

func (b *failingReadBody) Read([]byte) (int, error) { return 0, b.err }
func (b *failingReadBody) Close() error             { b.closed.Store(true); return nil }

func TestJSON(t *testing.T) {
	t.Run("get decodes json response", func(t *testing.T) {
		var gotMethod, gotBody string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			raw, _ := io.ReadAll(r.Body)
			gotBody = string(raw)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":1,"name":"alice"}`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		var out struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		}
		if err := c.Get(context.Background(), srv.URL+"/users/1", &out); err != nil {
			t.Fatalf("Get: %v", err)
		}
		if gotMethod != http.MethodGet {
			t.Fatalf("method = %q, want GET", gotMethod)
		}
		if gotBody != "" {
			t.Fatalf("GET body = %q, want empty", gotBody)
		}
		if out.ID != 1 || out.Name != "alice" {
			t.Fatalf("result = %+v, want {1 alice}", out)
		}
	})

	t.Run("methods encode json body", func(t *testing.T) {
		type payload struct {
			Name string `json:"name"`
		}
		type response struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		}
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch} {
			t.Run(strings.ToLower(method), func(t *testing.T) {
				var gotMethod, gotContentType, gotBody string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotMethod = r.Method
					gotContentType = r.Header.Get("Content-Type")
					raw, _ := io.ReadAll(r.Body)
					gotBody = string(raw)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"id":7,"name":"bob"}`))
				}))
				t.Cleanup(srv.Close)

				c := newTestClient(t)
				var out response
				var err error
				switch method {
				case http.MethodPost:
					err = c.Post(context.Background(), srv.URL+"/users", payload{Name: "alice"}, &out)
				case http.MethodPut:
					err = c.Put(context.Background(), srv.URL+"/users", payload{Name: "alice"}, &out)
				case http.MethodPatch:
					err = c.Patch(context.Background(), srv.URL+"/users", payload{Name: "alice"}, &out)
				}
				if err != nil {
					t.Fatalf("%s: %v", method, err)
				}
				if gotMethod != method {
					t.Fatalf("method = %q, want %s", gotMethod, method)
				}
				if gotContentType != "application/json" {
					t.Fatalf("Content-Type = %q, want application/json", gotContentType)
				}
				if gotBody != `{"name":"alice"}` {
					t.Fatalf("body = %q, want JSON payload", gotBody)
				}
				if out.ID != 7 || out.Name != "bob" {
					t.Fatalf("result = %+v", out)
				}
			})
		}
	})

	t.Run("delete sends no body and decodes result", func(t *testing.T) {
		var gotMethod, gotContentType, gotBody string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotContentType = r.Header.Get("Content-Type")
			raw, _ := io.ReadAll(r.Body)
			gotBody = string(raw)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"deleted":true}`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		var out struct {
			Deleted bool `json:"deleted"`
		}
		if err := c.Delete(context.Background(), srv.URL+"/users/1", &out); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if gotMethod != http.MethodDelete {
			t.Fatalf("method = %q, want DELETE", gotMethod)
		}
		if gotBody != "" {
			t.Fatalf("DELETE body = %q, want empty", gotBody)
		}
		if gotContentType != "" {
			t.Fatalf("DELETE Content-Type = %q, want empty", gotContentType)
		}
		if !out.Deleted {
			t.Fatalf("result = %+v, want deleted", out)
		}
	})

	t.Run("empty response succeeds without touching result", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			status int
			body   string
		}{
			{name: "empty body", status: http.StatusOK, body: ""},
			{name: "whitespace body", status: http.StatusOK, body: " \n\t "},
			{name: "no content", status: http.StatusNoContent, body: ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.status)
					if tc.body != "" {
						_, _ = w.Write([]byte(tc.body))
					}
				}))
				t.Cleanup(srv.Close)

				c := newTestClient(t)
				out := struct {
					ID   int    `json:"id"`
					Name string `json:"name"`
				}{ID: 9, Name: "keep"}
				if err := c.Get(context.Background(), srv.URL, &out); err != nil {
					t.Fatalf("Get: %v", err)
				}
				if out.ID != 9 || out.Name != "keep" {
					t.Fatalf("result modified: %+v", out)
				}
			})
		}
	})

	t.Run("nil result discards response body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>not json</html>`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		if err := c.Get(context.Background(), srv.URL, nil); err != nil {
			t.Fatalf("Get with nil result: %v", err)
		}
	})

	t.Run("non-2xx returns error with sanitized url and body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"not found"}`))
		}))
		t.Cleanup(srv.Close)

		rawURL := strings.Replace(srv.URL, "http://", "http://user:pass@", 1) + "/path?token=top-secret#frag"
		display := srv.URL + "/path"
		c := newTestClient(t)
		err := c.Get(context.Background(), rawURL, nil)
		var apiErr *Error
		if !errors.As(err, &apiErr) {
			t.Fatalf("error = %v (%T), want *Error", err, err)
		}
		if apiErr.Method != http.MethodGet {
			t.Fatalf("Method = %q, want GET", apiErr.Method)
		}
		if apiErr.URL != display {
			t.Fatalf("URL = %q, want %q", apiErr.URL, display)
		}
		if apiErr.StatusCode != http.StatusNotFound {
			t.Fatalf("StatusCode = %d, want 404", apiErr.StatusCode)
		}
		if apiErr.Status != "404 Not Found" {
			t.Fatalf("Status = %q, want %q", apiErr.Status, "404 Not Found")
		}
		if apiErr.Body != `{"message":"not found"}` {
			t.Fatalf("Body = %q", apiErr.Body)
		}
		wantMsg := fmt.Sprintf("httpclient: GET %s: 404 Not Found: {\"message\":\"not found\"}", display)
		if err.Error() != wantMsg {
			t.Fatalf("Error() = %q, want %q", err.Error(), wantMsg)
		}
		for _, secret := range []string{"user", "pass", "top-secret", "frag"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaks %q: %s", secret, err.Error())
			}
		}
	})

	t.Run("error body truncates at 512 runes", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
			want string
		}{
			{
				name: "long multibyte body",
				body: strings.Repeat("中", 600),
				want: strings.Repeat("中", 512) + "...",
			},
			{
				name: "exact boundary",
				body: strings.Repeat("a", 512),
				want: strings.Repeat("a", 512),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(tc.body))
				}))
				t.Cleanup(srv.Close)

				c := newTestClient(t)
				err := c.Get(context.Background(), srv.URL, nil)
				var apiErr *Error
				if !errors.As(err, &apiErr) {
					t.Fatalf("error = %v, want *Error", err)
				}
				if apiErr.Body != tc.want {
					t.Fatalf("Body len = %d runes, want %d runes", utf8.RuneCountInString(apiErr.Body), utf8.RuneCountInString(tc.want))
				}
				if !utf8.ValidString(apiErr.Body) {
					t.Fatalf("Body is not valid UTF-8")
				}
				if utf8.RuneCountInString(apiErr.Body) > 515 {
					t.Fatalf("Body runes = %d, want <= 515", utf8.RuneCountInString(apiErr.Body))
				}
			})
		}
	})

	t.Run("marshal failure wraps error", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
		}))
		t.Cleanup(srv.Close)

		display := srv.URL + "/users"
		c := newTestClient(t)
		err := c.Post(context.Background(), display+"?token=top-secret", make(chan int), nil)
		if err == nil {
			t.Fatal("expected marshal error")
		}
		var typeErr *json.UnsupportedTypeError
		if !errors.As(err, &typeErr) {
			t.Fatalf("error = %v, want wrapped *json.UnsupportedTypeError", err)
		}
		if !strings.Contains(err.Error(), http.MethodPost) || !strings.Contains(err.Error(), display) {
			t.Fatalf("error lacks method/display URL: %v", err)
		}
		if strings.Contains(err.Error(), "top-secret") {
			t.Fatalf("error leaks query: %v", err)
		}
		if hits.Load() != 0 {
			t.Fatalf("server called %d times, want 0", hits.Load())
		}
	})

	t.Run("decode failure wraps error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`not-json`))
		}))
		t.Cleanup(srv.Close)

		display := srv.URL + "/users"
		c := newTestClient(t)
		var out map[string]any
		err := c.Get(context.Background(), display+"?token=top-secret", &out)
		if err == nil {
			t.Fatal("expected decode error")
		}
		var syntaxErr *json.SyntaxError
		if !errors.As(err, &syntaxErr) {
			t.Fatalf("error = %v, want wrapped *json.SyntaxError", err)
		}
		if !strings.Contains(err.Error(), http.MethodGet) || !strings.Contains(err.Error(), display) {
			t.Fatalf("error lacks method/display URL: %v", err)
		}
		if strings.Contains(err.Error(), "top-secret") {
			t.Fatalf("error leaks query: %v", err)
		}
	})

	t.Run("response body read failure wraps error and closes body", func(t *testing.T) {
		errRead := errors.New("read failed")
		readErr := &url.Error{Op: "Read", URL: "http://example.test/x?token=top-secret", Err: errRead}
		body := &failingReadBody{err: readErr}
		logger, buf := captureLogger(slog.LevelDebug)
		c := newTestClient(t, WithLogger(logger))
		c.HTTPClient().Transport = retryRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     make(http.Header),
				Body:       body,
				Request:    r,
			}, nil
		})

		err := c.Get(context.Background(), "http://example.test/x", nil)
		if err == nil {
			t.Fatal("expected read error")
		}
		if !errors.Is(err, errRead) {
			t.Fatalf("error = %v, want wrapped read error", err)
		}
		if !strings.Contains(err.Error(), "httpclient: read GET http://example.test/x response") {
			t.Fatalf("error lacks method/display URL: %v", err)
		}
		if strings.Contains(err.Error(), "top-secret") {
			t.Fatalf("error leaks query: %v", err)
		}
		if !body.closed.Load() {
			t.Fatal("response body was not closed")
		}
		logs := buf.String()
		for _, want := range []string{"status=200", "err=", "url=http://example.test/x"} {
			if !strings.Contains(logs, want) {
				t.Fatalf("log missing %q:\n%s", want, logs)
			}
		}
		if strings.Contains(logs, "top-secret") {
			t.Fatalf("log leaks query:\n%s", logs)
		}
	})

	t.Run("invalid and relative urls rejected", func(t *testing.T) {
		c := newTestClient(t)
		for _, rawURL := range []string{"://bad", "/relative/path", "http://", "", "example.com/path"} {
			err := c.Get(context.Background(), rawURL, nil)
			if err == nil {
				t.Fatalf("Get(%q) = nil, want error", rawURL)
			}
			if !strings.Contains(err.Error(), http.MethodGet) || !strings.Contains(err.Error(), "<invalid-url>") {
				t.Fatalf("Get(%q) error = %v, want method and <invalid-url>", rawURL, err)
			}
		}
		err := c.Post(context.Background(), "/relative", map[string]string{"a": "b"}, nil)
		if err == nil || !strings.Contains(err.Error(), "<invalid-url>") {
			t.Fatalf("Post relative = %v, want invalid URL error", err)
		}
	})

	t.Run("transport error replaces url error url", func(t *testing.T) {
		addr := unusedPort(t)
		rawURL := "http://user:pass@" + addr + "/fail?token=top-secret#frag"
		c := newTestClient(t)
		err := c.Get(context.Background(), rawURL, nil)
		if err == nil {
			t.Fatal("expected transport error")
		}
		for _, secret := range []string{"user", "pass", "top-secret", "frag"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaks %q: %s", secret, err.Error())
			}
		}
		var ue *url.Error
		if !errors.As(err, &ue) {
			t.Fatalf("error = %v, want *url.Error in chain", err)
		}
		wantURL := "http://" + addr + "/fail"
		if ue.URL != wantURL {
			t.Fatalf("*url.Error.URL = %q, want %q", ue.URL, wantURL)
		}
	})

	t.Run("nil client returns error", func(t *testing.T) {
		var c *Client
		if err := c.Get(context.Background(), "http://example.com", nil); err == nil {
			t.Fatal("nil client Get returned nil error")
		}
		if err := c.Post(context.Background(), "http://example.com", nil, nil); err == nil {
			t.Fatal("nil client Post returned nil error")
		}
	})
}

func TestInvalidURLSanitized(t *testing.T) {
	const rawURL = "http://[::1]bad?token=secret"

	check := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected invalid URL error")
		}
		if strings.Contains(err.Error(), "token=secret") || strings.Contains(err.Error(), "secret") {
			t.Fatalf("error leaks query token: %v", err)
		}
		var ue *url.Error
		if !errors.As(err, &ue) {
			t.Fatalf("error = %v, want *url.Error in chain", err)
		}
		if ue.URL != "http://[::1]bad" {
			t.Fatalf("*url.Error.URL = %q, want %q", ue.URL, "http://[::1]bad")
		}
		if !errors.Is(err, ue.Err) {
			t.Fatalf("errors.Is(err, *url.Error.Err) = false for %v", err)
		}
	}

	t.Run("Get", func(t *testing.T) {
		c := newTestClient(t)
		check(t, c.Get(context.Background(), rawURL, nil))
	})

	t.Run("Request.Do", func(t *testing.T) {
		c := newTestClient(t)
		check(t, c.NewRequest(context.Background(), http.MethodGet, rawURL).Do(nil))
	})

	t.Run("strips userinfo and fragment too", func(t *testing.T) {
		raw := "http://alice:topsecret@[::1]bad?token=secret#frag"
		check := func(t *testing.T, err error) {
			t.Helper()
			if err == nil {
				t.Fatal("expected invalid URL error")
			}
			for _, secret := range []string{"alice", "topsecret", "token=secret", "frag"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaks %q: %v", secret, err)
				}
			}
			var ue *url.Error
			if !errors.As(err, &ue) {
				t.Fatalf("error = %v, want *url.Error in chain", err)
			}
			if ue.URL != "http://[::1]bad" {
				t.Fatalf("*url.Error.URL = %q, want %q", ue.URL, "http://[::1]bad")
			}
		}
		c := newTestClient(t)
		check(t, c.Get(context.Background(), raw, nil))
		check(t, c.NewRequest(context.Background(), http.MethodGet, raw).Do(nil))
	})

	t.Run("strips userinfo in scheme-relative URL", func(t *testing.T) {
		raw := "//alice:topsecret@[::1]bad?token=secret#frag"
		check := func(t *testing.T, err error) {
			t.Helper()
			if err == nil {
				t.Fatal("expected invalid URL error")
			}
			for _, secret := range []string{"alice", "topsecret", "token=secret", "frag"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaks %q: %v", secret, err)
				}
			}
			var ue *url.Error
			if !errors.As(err, &ue) {
				t.Fatalf("error = %v, want *url.Error in chain", err)
			}
			if ue.URL != "//[::1]bad" {
				t.Fatalf("*url.Error.URL = %q, want %q", ue.URL, "//[::1]bad")
			}
		}
		c := newTestClient(t)
		check(t, c.Get(context.Background(), raw, nil))
		check(t, c.NewRequest(context.Background(), http.MethodGet, raw).Do(nil))
	})

	t.Run("strips userinfo after leading whitespace", func(t *testing.T) {
		raw := "\n//alice:topsecret@[::1]bad?token=secret#frag"
		err := newTestClient(t).Get(context.Background(), raw, nil)
		if err == nil {
			t.Fatal("expected invalid URL error")
		}
		for _, secret := range []string{"alice", "topsecret", "token=secret", "frag"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error leaks %q: %v", secret, err)
			}
		}
		var ue *url.Error
		if !errors.As(err, &ue) {
			t.Fatalf("error = %v, want *url.Error in chain", err)
		}
		if ue.URL != "//[::1]bad" {
			t.Fatalf("*url.Error.URL = %q, want %q", ue.URL, "//[::1]bad")
		}
	})
}

func TestLogging(t *testing.T) {
	t.Run("success logs debug record without secrets", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"token":"response-body-secret"}`))
		}))
		t.Cleanup(srv.Close)

		logger, buf := captureLogger(slog.LevelDebug)
		c := newTestClient(t, WithLogger(logger))
		rawURL := strings.Replace(srv.URL, "http://", "http://loguser:logpass@", 1) + "/submit?token=query-secret#logfrag"
		display := srv.URL + "/submit"
		if err := c.Post(context.Background(), rawURL, map[string]string{"password": "request-body-secret"}, nil); err != nil {
			t.Fatalf("Post: %v", err)
		}

		logs := buf.String()
		for _, want := range []string{
			"level=DEBUG",
			`msg="httpclient request"`,
			"method=POST",
			"url=" + display,
			"status=200",
			"duration=",
			"attempt=1",
		} {
			if !strings.Contains(logs, want) {
				t.Fatalf("log missing %q:\n%s", want, logs)
			}
		}
		if strings.Contains(logs, "err=") {
			t.Fatalf("success log should not include err:\n%s", logs)
		}
		for _, secret := range []string{
			"loguser", "logpass", "query-secret", "logfrag",
			"request-body-secret", "response-body-secret",
		} {
			if strings.Contains(logs, secret) {
				t.Fatalf("log leaks %q:\n%s", secret, logs)
			}
		}
	})

	t.Run("transport failure logs status 0 and sanitized err", func(t *testing.T) {
		addr := unusedPort(t)
		logger, buf := captureLogger(slog.LevelDebug)
		c := newTestClient(t, WithLogger(logger))
		rawURL := "http://loguser:logpass@" + addr + "/fail?token=query-secret#logfrag"
		if err := c.Get(context.Background(), rawURL, nil); err == nil {
			t.Fatal("expected transport error")
		}

		logs := buf.String()
		display := "http://" + addr + "/fail"
		for _, want := range []string{
			`msg="httpclient request"`,
			"method=GET",
			"url=" + display,
			"status=0",
			"duration=",
			"attempt=1",
			"err=",
		} {
			if !strings.Contains(logs, want) {
				t.Fatalf("log missing %q:\n%s", want, logs)
			}
		}
		for _, secret := range []string{"loguser", "logpass", "query-secret", "logfrag"} {
			if strings.Contains(logs, secret) {
				t.Fatalf("log leaks %q:\n%s", secret, logs)
			}
		}
	})

	t.Run("non-2xx logs status and omits response body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`response-body-secret`))
		}))
		t.Cleanup(srv.Close)

		logger, buf := captureLogger(slog.LevelDebug)
		c := newTestClient(t, WithLogger(logger))
		display := srv.URL + "/busy"
		err := c.Get(context.Background(), display+"?token=query-secret", nil)
		var apiErr *Error
		if !errors.As(err, &apiErr) {
			t.Fatalf("error = %v, want *Error", err)
		}

		logs := buf.String()
		for _, want := range []string{
			`msg="httpclient request"`,
			"method=GET",
			"url=" + display,
			"status=503",
			"duration=",
			"attempt=1",
		} {
			if !strings.Contains(logs, want) {
				t.Fatalf("log missing %q:\n%s", want, logs)
			}
		}
		if strings.Contains(logs, "err=") {
			t.Fatalf("non-2xx log should not include err:\n%s", logs)
		}
		for _, secret := range []string{"response-body-secret", "query-secret"} {
			if strings.Contains(logs, secret) {
				t.Fatalf("log leaks %q:\n%s", secret, logs)
			}
		}
	})

	t.Run("nil logger falls back to default", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		t.Cleanup(srv.Close)

		old := slog.Default()
		t.Cleanup(func() { slog.SetDefault(old) })
		defLogger, buf := captureLogger(slog.LevelDebug)
		slog.SetDefault(defLogger)

		for _, tc := range []struct {
			name string
			c    *Client
		}{
			{name: "default option", c: New()},
			{name: "with nil logger", c: New(WithLogger(nil))},
		} {
			t.Cleanup(tc.c.CloseIdleConnections)
			t.Run(tc.name, func(t *testing.T) {
				buf.Reset()
				if err := tc.c.Get(context.Background(), srv.URL, nil); err != nil {
					t.Fatalf("Get: %v", err)
				}
				if !strings.Contains(buf.String(), `msg="httpclient request"`) {
					t.Fatalf("slog.Default() did not receive debug log:\n%s", buf.String())
				}
			})
		}

		// New must not replace the global default logger.
		buf.Reset()
		customLogger, customBuf := captureLogger(slog.LevelDebug)
		c := newTestClient(t, WithLogger(customLogger))
		if err := c.Get(context.Background(), srv.URL, nil); err != nil {
			t.Fatalf("Get: %v", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("global default logger received log from custom logger:\n%s", buf.String())
		}
		if !strings.Contains(customBuf.String(), `msg="httpclient request"`) {
			t.Fatalf("custom logger did not receive log:\n%s", customBuf.String())
		}
	})

	t.Run("info level logger drops debug records", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		t.Cleanup(srv.Close)

		logger, buf := captureLogger(slog.LevelInfo)
		c := newTestClient(t, WithLogger(logger))
		if err := c.Get(context.Background(), srv.URL, nil); err != nil {
			t.Fatalf("Get: %v", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("info logger recorded debug log:\n%s", buf.String())
		}
	})
}
