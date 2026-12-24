package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRequest(t *testing.T) {
	t.Run("header set overrides", func(t *testing.T) {
		var got http.Header
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = r.Header.Clone()
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		err := c.NewRequest(context.Background(), http.MethodGet, srv.URL).
			Header("X-Test", "one").
			Header("X-Test", "two").
			Header("X-Other", "value").
			Do(nil)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		if values := got.Values("X-Test"); len(values) != 1 || values[0] != "two" {
			t.Fatalf("X-Test = %v, want [two]", values)
		}
		if got.Get("X-Other") != "value" {
			t.Fatalf("X-Other = %q, want value", got.Get("X-Other"))
		}
	})

	t.Run("query appends and preserves original query", func(t *testing.T) {
		var gotQuery url.Values
		var gotRawQuery string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotRawQuery = r.URL.RawQuery
			gotQuery = r.URL.Query()
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		err := c.NewRequest(context.Background(), http.MethodGet, srv.URL+"/search?b=2&a=1").
			Query("tag", "x").
			Query("tag", "y").
			Query("q", "hello world").
			Do(nil)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		if !strings.HasPrefix(gotRawQuery, "b=2&a=1&") {
			t.Fatalf("raw query = %q, want original query preserved", gotRawQuery)
		}
		if gotQuery.Get("a") != "1" || gotQuery.Get("b") != "2" {
			t.Fatalf("original query lost: %v", gotQuery)
		}
		if tags := gotQuery["tag"]; len(tags) != 2 || tags[0] != "x" || tags[1] != "y" {
			t.Fatalf("tag = %v, want [x y]", tags)
		}
		if gotQuery.Get("q") != "hello world" {
			t.Fatalf("q = %q, want %q", gotQuery.Get("q"), "hello world")
		}
	})

	t.Run("json encodes body and sets content type", func(t *testing.T) {
		var gotMethod, gotContentType, gotBody string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotContentType = r.Header.Get("Content-Type")
			raw, _ := io.ReadAll(r.Body)
			gotBody = string(raw)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":5,"name":"carol"}`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		var out struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		}
		err := c.NewRequest(context.Background(), http.MethodPost, srv.URL+"/users").
			Header("Content-Type", "text/plain").
			JSON(struct {
				Name string `json:"name"`
			}{Name: "carol"}).
			Do(&out)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		if gotMethod != http.MethodPost {
			t.Fatalf("method = %q, want POST", gotMethod)
		}
		if gotContentType != "application/json" {
			t.Fatalf("Content-Type = %q, want application/json", gotContentType)
		}
		if gotBody != `{"name":"carol"}` {
			t.Fatalf("body = %q", gotBody)
		}
		if out.ID != 5 || out.Name != "carol" {
			t.Fatalf("result = %+v", out)
		}
	})

	t.Run("body does not set content type", func(t *testing.T) {
		var gotContentType, gotBody string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotContentType = r.Header.Get("Content-Type")
			raw, _ := io.ReadAll(r.Body)
			gotBody = string(raw)
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		if err := c.NewRequest(context.Background(), http.MethodPost, srv.URL).
			Body(strings.NewReader("raw-body")).
			Do(nil); err != nil {
			t.Fatalf("Do: %v", err)
		}
		if gotBody != "raw-body" {
			t.Fatalf("body = %q, want raw-body", gotBody)
		}
		if gotContentType != "" {
			t.Fatalf("Content-Type = %q, want empty", gotContentType)
		}

		if err := c.NewRequest(context.Background(), http.MethodPost, srv.URL).
			Body(strings.NewReader("plain")).
			Header("Content-Type", "text/plain").
			Do(nil); err != nil {
			t.Fatalf("Do with header: %v", err)
		}
		if gotBody != "plain" || gotContentType != "text/plain" {
			t.Fatalf("body/Content-Type = %q/%q, want plain/text/plain", gotBody, gotContentType)
		}
	})

	t.Run("later body call wins", func(t *testing.T) {
		var gotContentType, gotBody string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotContentType = r.Header.Get("Content-Type")
			raw, _ := io.ReadAll(r.Body)
			gotBody = string(raw)
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		ctx := context.Background()

		if err := c.NewRequest(ctx, http.MethodPost, srv.URL).
			JSON(map[string]string{"a": "b"}).
			Body(strings.NewReader("raw-wins")).
			Do(nil); err != nil {
			t.Fatalf("JSON then Body: %v", err)
		}
		if gotBody != "raw-wins" {
			t.Fatalf("JSON then Body body = %q, want raw-wins", gotBody)
		}
		if gotContentType != "" {
			t.Fatalf("JSON then Body Content-Type = %q, want empty", gotContentType)
		}

		if err := c.NewRequest(ctx, http.MethodPost, srv.URL).
			Body(strings.NewReader("raw")).
			JSON(map[string]string{"a": "b"}).
			Do(nil); err != nil {
			t.Fatalf("Body then JSON: %v", err)
		}
		if gotBody != `{"a":"b"}` {
			t.Fatalf("Body then JSON body = %q", gotBody)
		}
		if gotContentType != "application/json" {
			t.Fatalf("Body then JSON Content-Type = %q, want application/json", gotContentType)
		}

		if err := c.NewRequest(ctx, http.MethodPost, srv.URL).
			JSON(map[string]string{"a": "1"}).
			JSON(map[string]string{"a": "2"}).
			Do(nil); err != nil {
			t.Fatalf("JSON then JSON: %v", err)
		}
		if gotBody != `{"a":"2"}` {
			t.Fatalf("JSON then JSON body = %q, want last JSON", gotBody)
		}

		if err := c.NewRequest(ctx, http.MethodPost, srv.URL).
			JSON(map[string]string{"a": "b"}).
			Header("Content-Type", "application/vnd.test+json").
			Body(strings.NewReader("raw-explicit")).
			Do(nil); err != nil {
			t.Fatalf("JSON then header then Body: %v", err)
		}
		if gotBody != "raw-explicit" || gotContentType != "application/vnd.test+json" {
			t.Fatalf("body/Content-Type = %q/%q, want raw-explicit/application/vnd.test+json", gotBody, gotContentType)
		}
	})

	t.Run("non-2xx returns error with sanitized url", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"bad"}`))
		}))
		t.Cleanup(srv.Close)

		display := srv.URL + "/submit"
		c := newTestClient(t)
		err := c.NewRequest(context.Background(), http.MethodPost, display).
			Query("token", "top-secret").
			JSON(map[string]string{"name": "alice"}).
			Do(nil)
		var apiErr *Error
		if !errors.As(err, &apiErr) {
			t.Fatalf("error = %v, want *Error", err)
		}
		if apiErr.Method != http.MethodPost || apiErr.URL != display {
			t.Fatalf("Method/URL = %q/%q, want POST/%q", apiErr.Method, apiErr.URL, display)
		}
		if apiErr.StatusCode != http.StatusUnprocessableEntity || apiErr.Status != "422 Unprocessable Entity" {
			t.Fatalf("StatusCode/Status = %d/%q", apiErr.StatusCode, apiErr.Status)
		}
		if apiErr.Body != `{"error":"bad"}` {
			t.Fatalf("Body = %q", apiErr.Body)
		}
		if strings.Contains(err.Error(), "top-secret") {
			t.Fatalf("error leaks query: %v", err)
		}
	})

	t.Run("debug logging omits headers query and bodies", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"secret":"response-body-secret"}`))
		}))
		t.Cleanup(srv.Close)

		logger, buf := captureLogger(slog.LevelDebug)
		c := newTestClient(t, WithLogger(logger))
		display := srv.URL + "/log"
		err := c.NewRequest(context.Background(), http.MethodPost, display).
			Header("Authorization", "Bearer header-secret").
			Header("X-Api-Key", "key-secret").
			Query("token", "query-secret").
			JSON(map[string]string{"password": "body-secret"}).
			Do(nil)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}

		logs := buf.String()
		for _, want := range []string{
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
		for _, secret := range []string{
			"header-secret", "key-secret", "query-secret", "body-secret", "response-body-secret",
		} {
			if strings.Contains(logs, secret) {
				t.Fatalf("log leaks %q:\n%s", secret, logs)
			}
		}
	})

	t.Run("json marshal failure wraps error", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
		}))
		t.Cleanup(srv.Close)

		display := srv.URL + "/users"
		c := newTestClient(t)
		err := c.NewRequest(context.Background(), http.MethodPost, display).
			Query("token", "top-secret").
			JSON(make(chan int)).
			Do(nil)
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
		err := c.NewRequest(context.Background(), http.MethodGet, display).
			Query("token", "top-secret").
			Do(&out)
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

	t.Run("invalid and relative urls rejected", func(t *testing.T) {
		c := newTestClient(t)
		for _, rawURL := range []string{"://bad", "/relative/path", "http://", "", "example.com/path"} {
			err := c.NewRequest(context.Background(), http.MethodGet, rawURL).
				Header("X-Test", "1").
				Query("q", "1").
				Do(nil)
			if err == nil {
				t.Fatalf("Do(%q) = nil, want error", rawURL)
			}
			if !strings.Contains(err.Error(), http.MethodGet) || !strings.Contains(err.Error(), "<invalid-url>") {
				t.Fatalf("Do(%q) error = %v, want method and <invalid-url>", rawURL, err)
			}
		}
	})

	t.Run("nil ctx uses background", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		var out map[string]any
		if err := c.NewRequest(nil, http.MethodGet, srv.URL).Do(&out); err != nil {
			t.Fatalf("Do with nil ctx: %v", err)
		}
	})

	t.Run("nil request chain is no-op and do errors", func(t *testing.T) {
		var req *Request
		if req.Header("X-Test", "1") != nil {
			t.Fatal("nil Request Header should return nil")
		}
		if req.Query("q", "1") != nil {
			t.Fatal("nil Request Query should return nil")
		}
		if req.JSON(map[string]string{"a": "b"}) != nil {
			t.Fatal("nil Request JSON should return nil")
		}
		if req.Body(strings.NewReader("x")) != nil {
			t.Fatal("nil Request Body should return nil")
		}
		if err := req.Do(nil); err == nil {
			t.Fatal("nil Request Do returned nil error")
		}
	})

	t.Run("nil client new request chain is no-op and do errors", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
		}))
		t.Cleanup(srv.Close)

		var c *Client
		req := c.NewRequest(context.Background(), http.MethodGet, srv.URL)
		if req == nil {
			t.Fatal("nil Client NewRequest returned nil")
		}
		if req.Header("X-Test", "1") != req {
			t.Fatal("Header should return the same builder")
		}
		if req.Query("q", "1") != req {
			t.Fatal("Query should return the same builder")
		}
		if req.JSON(map[string]string{"a": "b"}) != req {
			t.Fatal("JSON should return the same builder")
		}
		if req.Body(strings.NewReader("x")) != req {
			t.Fatal("Body should return the same builder")
		}
		err := req.Do(nil)
		if err == nil || !strings.Contains(err.Error(), "nil client") {
			t.Fatalf("Do error = %v, want nil client error", err)
		}
		if hits.Load() != 0 {
			t.Fatalf("server called %d times, want 0", hits.Load())
		}
	})
}
