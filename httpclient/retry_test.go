package httpclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTimeout(t *testing.T) {
	t.Run("default and option normalization", func(t *testing.T) {
		cases := []struct {
			name string
			opts []Option
			want time.Duration
		}{
			{name: "default", want: 10 * time.Second},
			{name: "zero keeps default", opts: []Option{WithTimeout(0)}, want: 10 * time.Second},
			{name: "negative keeps default", opts: []Option{WithTimeout(-time.Second)}, want: 10 * time.Second},
			{name: "custom", opts: []Option{WithTimeout(2 * time.Second)}, want: 2 * time.Second},
			{name: "last option wins", opts: []Option{WithTimeout(2 * time.Second), WithTimeout(3 * time.Second)}, want: 3 * time.Second},
			{name: "non-positive last keeps default", opts: []Option{WithTimeout(2 * time.Second), WithTimeout(0)}, want: 10 * time.Second},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				c := newTestClient(t, tc.opts...)
				if c.timeout != tc.want {
					t.Fatalf("timeout = %v, want %v", c.timeout, tc.want)
				}
				if c.HTTPClient().Timeout != 0 {
					t.Fatalf("http.Client.Timeout = %v, want 0", c.HTTPClient().Timeout)
				}
			})
		}
	})

	slowServer := func(t *testing.T) *httptest.Server {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				w.WriteHeader(http.StatusGatewayTimeout)
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}

	t.Run("client timeout limits slow request", func(t *testing.T) {
		srv := slowServer(t)
		c := newTestClient(t, WithTimeout(80*time.Millisecond))
		rawURL := srv.URL + "/slow?token=top-secret"
		start := time.Now()
		err := c.Get(context.Background(), rawURL, nil)
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("expected timeout error")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
		if elapsed > 2*time.Second {
			t.Fatalf("elapsed = %v, want ~80ms", elapsed)
		}
		if strings.Contains(err.Error(), "top-secret") {
			t.Fatalf("error leaks query: %v", err)
		}
		var ue *url.Error
		if !errors.As(err, &ue) || ue.URL != srv.URL+"/slow" {
			t.Fatalf("*url.Error URL = %q, want %q", ueURL(ue), srv.URL+"/slow")
		}
	})

	t.Run("client timeout wins over longer caller deadline", func(t *testing.T) {
		srv := slowServer(t)
		c := newTestClient(t, WithTimeout(80*time.Millisecond))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		start := time.Now()
		err := c.Get(ctx, srv.URL, nil)
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("elapsed = %v, want ~80ms", elapsed)
		}
	})

	t.Run("caller shorter deadline preserved", func(t *testing.T) {
		srv := slowServer(t)
		c := newTestClient(t, WithTimeout(5*time.Second))
		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()
		start := time.Now()
		err := c.Get(ctx, srv.URL, nil)
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("elapsed = %v, want ~80ms", elapsed)
		}
	})

	t.Run("request do honors timeout", func(t *testing.T) {
		srv := slowServer(t)
		c := newTestClient(t, WithTimeout(80*time.Millisecond))
		start := time.Now()
		err := c.NewRequest(context.Background(), http.MethodGet, srv.URL).Do(nil)
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("elapsed = %v, want ~80ms", elapsed)
		}
	})

	t.Run("total timeout covers all retries", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithTimeout(120*time.Millisecond), WithRetry(5))
		start := time.Now()
		err := c.Get(context.Background(), srv.URL, nil)
		elapsed := time.Since(start)
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
		if hits.Load() != 1 {
			t.Fatalf("attempts = %d, want 1 (stopped by total timeout)", hits.Load())
		}
		if elapsed > 2*time.Second {
			t.Fatalf("elapsed = %v, want ~120ms", elapsed)
		}
	})

	t.Run("ctx cancel stops call immediately", func(t *testing.T) {
		started := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
		}))
		t.Cleanup(srv.Close)

		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			<-started
			cancel()
		}()
		c := newTestClient(t, WithTimeout(5*time.Second))
		start := time.Now()
		err := c.Get(ctx, srv.URL, nil)
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("elapsed = %v, want immediate cancel", elapsed)
		}
	})

	t.Run("nil ctx uses background", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithTimeout(80*time.Millisecond))
		var out struct {
			OK bool `json:"ok"`
		}
		if err := c.Get(nil, srv.URL, &out); err != nil {
			t.Fatalf("Get with nil ctx: %v", err)
		}
		if !out.OK {
			t.Fatalf("result = %+v, want ok", out)
		}
	})
}

func ueURL(ue *url.Error) string {
	if ue == nil {
		return ""
	}
	return ue.URL
}

type retryRoundTripFunc func(*http.Request) (*http.Response, error)

func (f retryRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type retryTrackingBody struct {
	io.Reader
	closed atomic.Bool
}

func (b *retryTrackingBody) Close() error {
	b.closed.Store(true)
	return nil
}

type retryTimeoutError struct{}

func (retryTimeoutError) Error() string   { return "i/o timeout" }
func (retryTimeoutError) Timeout() bool   { return true }
func (retryTimeoutError) Temporary() bool { return true }

func retryTestResponse(r *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}
}

func TestRetry(t *testing.T) {
	t.Run("option normalization", func(t *testing.T) {
		cases := []struct {
			name string
			opts []Option
			want int
		}{
			{name: "default", want: 0},
			{name: "negative is zero", opts: []Option{WithRetry(-3)}, want: 0},
			{name: "positive", opts: []Option{WithRetry(2)}, want: 2},
			{name: "last non-positive resets", opts: []Option{WithRetry(2), WithRetry(-1)}, want: 0},
			{name: "last option wins", opts: []Option{WithRetry(2), WithRetry(3)}, want: 3},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if c := New(tc.opts...); c.retry != tc.want {
					t.Fatalf("retry = %d, want %d", c.retry, tc.want)
				}
			})
		}
	})

	t.Run("backoff schedule", func(t *testing.T) {
		cases := []struct {
			retry int
			want  time.Duration
		}{
			{retry: 1, want: 200 * time.Millisecond},
			{retry: 2, want: 400 * time.Millisecond},
			{retry: 3, want: 800 * time.Millisecond},
			{retry: 4, want: 1600 * time.Millisecond},
			{retry: 5, want: 2 * time.Second},
			{retry: 6, want: 2 * time.Second},
			{retry: 20, want: 2 * time.Second},
		}
		for _, tc := range cases {
			if got := retryDelay(tc.retry); got != tc.want {
				t.Fatalf("retryDelay(%d) = %v, want %v", tc.retry, got, tc.want)
			}
		}
	})

	t.Run("retries idempotent methods", func(t *testing.T) {
		calls := []struct {
			name string
			call func(*Client, string) error
		}{
			{name: "GET", call: func(c *Client, u string) error {
				var out map[string]any
				return c.Get(context.Background(), u, &out)
			}},
			{name: "HEAD", call: func(c *Client, u string) error {
				return c.NewRequest(context.Background(), http.MethodHead, u).Do(nil)
			}},
			{name: "PUT", call: func(c *Client, u string) error {
				var out map[string]any
				return c.Put(context.Background(), u, map[string]string{"name": "alice"}, &out)
			}},
			{name: "DELETE", call: func(c *Client, u string) error {
				var out map[string]any
				return c.Delete(context.Background(), u, &out)
			}},
		}
		for _, tc := range calls {
			t.Run(tc.name, func(t *testing.T) {
				var hits atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if hits.Add(1) == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					if r.Method == http.MethodHead {
						w.WriteHeader(http.StatusOK)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"ok":true}`))
				}))
				t.Cleanup(srv.Close)

				c := newTestClient(t, WithRetry(1))
				if err := tc.call(c, srv.URL+"/x"); err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				if hits.Load() != 2 {
					t.Fatalf("attempts = %d, want 2", hits.Load())
				}
			})
		}
	})

	t.Run("retries retryable statuses", func(t *testing.T) {
		for _, status := range []int{
			http.StatusRequestTimeout,
			http.StatusTooManyRequests,
			http.StatusInternalServerError,
			http.StatusServiceUnavailable,
		} {
			t.Run(strconv.Itoa(status), func(t *testing.T) {
				var hits atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if hits.Add(1) == 1 {
						w.WriteHeader(status)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"ok":true}`))
				}))
				t.Cleanup(srv.Close)

				c := newTestClient(t, WithRetry(1))
				var out map[string]any
				if err := c.Get(context.Background(), srv.URL, &out); err != nil {
					t.Fatalf("Get: %v", err)
				}
				if hits.Load() != 2 {
					t.Fatalf("attempts = %d, want 2", hits.Load())
				}
			})
		}
	})

	t.Run("does not retry other 4xx", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(2))
		err := c.Get(context.Background(), srv.URL, nil)
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
			t.Fatalf("error = %v, want 404 *Error", err)
		}
		if hits.Load() != 1 {
			t.Fatalf("attempts = %d, want 1", hits.Load())
		}
	})

	t.Run("does not retry post or patch", func(t *testing.T) {
		for _, method := range []string{http.MethodPost, http.MethodPatch} {
			t.Run(strings.ToLower(method), func(t *testing.T) {
				var hits atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					w.WriteHeader(http.StatusServiceUnavailable)
				}))
				t.Cleanup(srv.Close)

				c := newTestClient(t, WithRetry(2))
				var err error
				if method == http.MethodPost {
					err = c.Post(context.Background(), srv.URL, map[string]string{"a": "b"}, nil)
				} else {
					err = c.Patch(context.Background(), srv.URL, map[string]string{"a": "b"}, nil)
				}
				var apiErr *Error
				if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable {
					t.Fatalf("error = %v, want 503 *Error", err)
				}
				if hits.Load() != 1 {
					t.Fatalf("attempts = %d, want 1", hits.Load())
				}
			})
		}
	})

	t.Run("does not retry lowercase custom methods", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(2))
		err := c.NewRequest(context.Background(), "get", srv.URL).Do(nil)
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("error = %v, want 503 *Error", err)
		}
		if hits.Load() != 1 {
			t.Fatalf("attempts = %d, want 1 for nonstandard method", hits.Load())
		}
	})

	t.Run("does not retry redirect policy errors", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			http.Redirect(w, r, "/next", http.StatusFound)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(2))
		c.HTTPClient().CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return errors.New("redirects disabled")
		}
		start := time.Now()
		err := c.Get(context.Background(), srv.URL, nil)
		if err == nil {
			t.Fatal("expected redirect policy error")
		}
		if hits.Load() != 1 {
			t.Fatalf("attempts = %d, want 1", hits.Load())
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("elapsed = %v, want no retry backoff", elapsed)
		}
	})

	t.Run("retries with http.NoBody", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(1))
		err := c.NewRequest(context.Background(), http.MethodPut, srv.URL).
			Body(http.NoBody).
			Do(nil)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		if hits.Load() != 2 {
			t.Fatalf("attempts = %d, want 2", hits.Load())
		}
	})

	t.Run("retry disabled by default and non-positive", func(t *testing.T) {
		cases := []struct {
			name string
			opts []Option
		}{
			{name: "no option"},
			{name: "zero", opts: []Option{WithRetry(0)}},
			{name: "negative", opts: []Option{WithRetry(-1)}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var hits atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hits.Add(1)
					w.WriteHeader(http.StatusServiceUnavailable)
				}))
				t.Cleanup(srv.Close)

				c := newTestClient(t, tc.opts...)
				err := c.Get(context.Background(), srv.URL, nil)
				var apiErr *Error
				if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable {
					t.Fatalf("error = %v, want 503 *Error", err)
				}
				if hits.Load() != 1 {
					t.Fatalf("attempts = %d, want 1", hits.Load())
				}
			})
		}
	})

	t.Run("retries until success up to limit", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) <= 2 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(2))
		start := time.Now()
		var out map[string]any
		if err := c.Get(context.Background(), srv.URL, &out); err != nil {
			t.Fatalf("Get: %v", err)
		}
		if hits.Load() != 3 {
			t.Fatalf("attempts = %d, want 3", hits.Load())
		}
		if elapsed := time.Since(start); elapsed < 550*time.Millisecond {
			t.Fatalf("elapsed = %v, want >= 200ms+400ms backoff", elapsed)
		}
	})

	t.Run("stops after retry limit", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(2))
		start := time.Now()
		err := c.Get(context.Background(), srv.URL, nil)
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("error = %v, want 503 *Error", err)
		}
		if hits.Load() != 3 {
			t.Fatalf("attempts = %d, want 3", hits.Load())
		}
		if elapsed := time.Since(start); elapsed < 550*time.Millisecond {
			t.Fatalf("elapsed = %v, want >= 200ms+400ms backoff", elapsed)
		}
	})

	t.Run("replays json body", func(t *testing.T) {
		var mu sync.Mutex
		var bodies []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies = append(bodies, string(raw))
			attempt := len(bodies)
			mu.Unlock()
			if attempt == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(1))
		var out map[string]any
		if err := c.Put(context.Background(), srv.URL, map[string]string{"name": "alice"}, &out); err != nil {
			t.Fatalf("Put: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) != 2 {
			t.Fatalf("attempts = %d, want 2", len(bodies))
		}
		if bodies[0] != bodies[1] || bodies[0] != `{"name":"alice"}` {
			t.Fatalf("bodies = %q, want replayed JSON", bodies)
		}
	})

	t.Run("replays bytes and strings reader bodies", func(t *testing.T) {
		cases := []struct {
			name string
			open func() io.Reader
		}{
			{name: "bytes_reader", open: func() io.Reader { return bytes.NewReader([]byte("replay-me")) }},
			{name: "bytes_buffer", open: func() io.Reader { return bytes.NewBufferString("replay-me") }},
			{name: "strings_reader", open: func() io.Reader { return strings.NewReader("replay-me") }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var mu sync.Mutex
				var bodies []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, _ := io.ReadAll(r.Body)
					mu.Lock()
					bodies = append(bodies, string(raw))
					attempt := len(bodies)
					mu.Unlock()
					if attempt == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					w.WriteHeader(http.StatusOK)
				}))
				t.Cleanup(srv.Close)

				c := newTestClient(t, WithRetry(1))
				err := c.NewRequest(context.Background(), http.MethodPut, srv.URL).
					Body(tc.open()).
					Do(nil)
				if err != nil {
					t.Fatalf("Do: %v", err)
				}
				mu.Lock()
				defer mu.Unlock()
				if len(bodies) != 2 {
					t.Fatalf("attempts = %d, want 2", len(bodies))
				}
				if bodies[0] != "replay-me" || bodies[1] != "replay-me" {
					t.Fatalf("bodies = %q, want replay-me twice", bodies)
				}
			})
		}
	})

	t.Run("does not retry non-replayable stream body", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			_, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(2))
		err := c.NewRequest(context.Background(), http.MethodPut, srv.URL).
			Body(io.LimitReader(strings.NewReader("stream-body"), 11)).
			Do(nil)
		var apiErr *Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("error = %v, want 503 *Error", err)
		}
		if hits.Load() != 1 {
			t.Fatalf("attempts = %d, want 1 for non-replayable body", hits.Load())
		}
	})

	t.Run("retries generic transport errors", func(t *testing.T) {
		var attempts atomic.Int32
		c := newTestClient(t, WithRetry(1))
		c.HTTPClient().Transport = retryRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if attempts.Add(1) == 1 {
				return nil, errors.New("dial tcp: connection reset")
			}
			return retryTestResponse(r, http.StatusOK, `{"ok":true}`), nil
		})

		var out map[string]any
		if err := c.Get(context.Background(), "http://example.test/x", &out); err != nil {
			t.Fatalf("Get: %v", err)
		}
		if attempts.Load() != 2 {
			t.Fatalf("attempts = %d, want 2", attempts.Load())
		}
	})

	t.Run("does not retry context or timeout errors", func(t *testing.T) {
		cases := []struct {
			name   string
			transp error
			is     error
		}{
			{name: "context canceled", transp: context.Canceled, is: context.Canceled},
			{name: "context deadline exceeded", transp: context.DeadlineExceeded, is: context.DeadlineExceeded},
			{name: "timeout error", transp: retryTimeoutError{}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var attempts atomic.Int32
				c := newTestClient(t, WithRetry(2))
				c.HTTPClient().Transport = retryRoundTripFunc(func(r *http.Request) (*http.Response, error) {
					attempts.Add(1)
					return nil, tc.transp
				})

				err := c.Get(context.Background(), "http://example.test/x", nil)
				if err == nil {
					t.Fatal("expected transport error")
				}
				if tc.is != nil && !errors.Is(err, tc.is) {
					t.Fatalf("error = %v, want %v", err, tc.is)
				}
				if tc.is == nil {
					var netErr net.Error
					if !errors.As(err, &netErr) || !netErr.Timeout() {
						t.Fatalf("error = %v, want timeout net.Error", err)
					}
				}
				if attempts.Load() != 1 {
					t.Fatalf("attempts = %d, want 1", attempts.Load())
				}
			})
		}
	})

	t.Run("replays body on transport error retry", func(t *testing.T) {
		var attempts atomic.Int32
		var mu sync.Mutex
		var bodies []string
		c := newTestClient(t, WithRetry(1))
		c.HTTPClient().Transport = retryRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(r.Body)
			_ = r.Body.Close()
			mu.Lock()
			bodies = append(bodies, string(raw))
			mu.Unlock()
			if attempts.Add(1) == 1 {
				return nil, errors.New("connection reset")
			}
			return retryTestResponse(r, http.StatusOK, `{"ok":true}`), nil
		})

		err := c.NewRequest(context.Background(), http.MethodPut, "http://example.test/x").
			Body(bytes.NewReader([]byte("replay-after-error"))).
			Do(nil)
		if err != nil {
			t.Fatalf("Do: %v", err)
		}
		if attempts.Load() != 2 {
			t.Fatalf("attempts = %d, want 2", attempts.Load())
		}
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) != 2 || bodies[0] != "replay-after-error" || bodies[1] != "replay-after-error" {
			t.Fatalf("bodies = %q, want replay-after-error twice", bodies)
		}
	})

	t.Run("max int retry still sends request", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(math.MaxInt))
		var out map[string]any
		if err := c.Get(context.Background(), srv.URL, &out); err != nil {
			t.Fatalf("Get: %v", err)
		}
		if hits.Load() != 2 {
			t.Fatalf("attempts = %d, want 2", hits.Load())
		}
	})

	t.Run("closes response body before retry", func(t *testing.T) {
		var attempts atomic.Int32
		var closedBeforeRetry atomic.Bool
		firstBody := &retryTrackingBody{Reader: strings.NewReader("busy")}
		c := newTestClient(t, WithRetry(1))
		c.HTTPClient().Transport = retryRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch attempts.Add(1) {
			case 1:
				return &http.Response{
					StatusCode: http.StatusServiceUnavailable,
					Status:     "503 Service Unavailable",
					Header:     make(http.Header),
					Body:       firstBody,
					Request:    r,
				}, nil
			default:
				closedBeforeRetry.Store(firstBody.closed.Load())
				return retryTestResponse(r, http.StatusOK, `{"ok":true}`), nil
			}
		})

		var out map[string]any
		if err := c.Get(context.Background(), "http://example.test/x", &out); err != nil {
			t.Fatalf("Get: %v", err)
		}
		if attempts.Load() != 2 {
			t.Fatalf("attempts = %d, want 2", attempts.Load())
		}
		if !closedBeforeRetry.Load() {
			t.Fatal("previous response body was not closed before retry")
		}
	})

	t.Run("logs each attempt", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		t.Cleanup(srv.Close)

		logger, buf := captureLogger(slog.LevelDebug)
		c := newTestClient(t, WithLogger(logger), WithRetry(1))
		var out map[string]any
		if err := c.Get(context.Background(), srv.URL, &out); err != nil {
			t.Fatalf("Get: %v", err)
		}
		logs := buf.String()
		for _, want := range []string{"attempt=1", "status=503", "attempt=2", "status=200"} {
			if !strings.Contains(logs, want) {
				t.Fatalf("log missing %q:\n%s", want, logs)
			}
		}
		if got := strings.Count(logs, `msg="httpclient request"`); got != 2 {
			t.Fatalf("request log count = %d, want 2:\n%s", got, logs)
		}
	})

	t.Run("ctx cancellation stops retry", func(t *testing.T) {
		var hits atomic.Int32
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			cancel()
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(3))
		start := time.Now()
		err := c.Get(ctx, srv.URL, nil)
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
		if hits.Load() != 1 {
			t.Fatalf("attempts = %d, want 1", hits.Load())
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("elapsed = %v, want immediate stop", elapsed)
		}
	})
}

func TestConcurrent(t *testing.T) {
	t.Run("concurrent get with retry", func(t *testing.T) {
		var mu sync.Mutex
		counts := make(map[string]int)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.URL.Query().Get("id")
			mu.Lock()
			counts[id]++
			n := counts[id]
			mu.Unlock()
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":%q}`, id)
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t, WithRetry(1))
		const goroutines = 12
		var wg sync.WaitGroup
		errs := make(chan error, goroutines)
		for i := range goroutines {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				id := strconv.Itoa(i)
				var out struct {
					ID string `json:"id"`
				}
				if err := c.Get(context.Background(), srv.URL+"/item?id="+id+"&token=secret", &out); err != nil {
					errs <- fmt.Errorf("id %s: %w", id, err)
					return
				}
				if out.ID != id {
					errs <- fmt.Errorf("id %s: got %q", id, out.ID)
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}

		mu.Lock()
		defer mu.Unlock()
		if len(counts) != goroutines {
			t.Fatalf("distinct ids = %d, want %d", len(counts), goroutines)
		}
		for id, n := range counts {
			if n != 2 {
				t.Fatalf("id %s attempts = %d, want 2", id, n)
			}
		}
	})

	t.Run("concurrent request builders are independent", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"header":%q,"query":%q}`, r.Header.Get("X-Req-ID"), r.URL.Query().Get("q"))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		const goroutines = 16
		var wg sync.WaitGroup
		errs := make(chan error, goroutines)
		for i := range goroutines {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				id := strconv.Itoa(i)
				var out struct {
					Header string `json:"header"`
					Query  string `json:"query"`
				}
				err := c.NewRequest(context.Background(), http.MethodGet, srv.URL+"/echo").
					Header("X-Req-ID", id).
					Query("q", "q-"+id).
					Do(&out)
				if err != nil {
					errs <- fmt.Errorf("id %s: %w", id, err)
					return
				}
				if out.Header != id || out.Query != "q-"+id {
					errs <- fmt.Errorf("id %s: got header=%q query=%q", id, out.Header, out.Query)
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
	})

	t.Run("nil client is safe", func(t *testing.T) {
		var c *Client
		ctx := context.Background()
		cases := []struct {
			name string
			err  error
		}{
			{name: "get", err: c.Get(ctx, "http://example.com", nil)},
			{name: "post", err: c.Post(ctx, "http://example.com", nil, nil)},
			{name: "put", err: c.Put(ctx, "http://example.com", nil, nil)},
			{name: "patch", err: c.Patch(ctx, "http://example.com", nil, nil)},
			{name: "delete", err: c.Delete(ctx, "http://example.com", nil)},
		}
		for _, tc := range cases {
			if tc.err == nil {
				t.Fatalf("nil client %s returned nil error", tc.name)
			}
		}
		if c.HTTPClient() != nil {
			t.Fatal("nil client HTTPClient() should return nil")
		}
		req := c.NewRequest(ctx, http.MethodGet, "http://example.com")
		if req == nil {
			t.Fatal("nil client NewRequest() should return non-nil builder")
		}
		if req.Header("X", "1") != req ||
			req.Query("q", "1") != req ||
			req.JSON(map[string]string{"a": "b"}) != req ||
			req.Body(strings.NewReader("x")) != req {
			t.Fatal("nil client builder chain should return the same builder")
		}
		if err := req.Do(nil); err == nil {
			t.Fatal("nil client builder Do returned nil error")
		}
		c.CloseIdleConnections()
		c.CloseIdleConnections()
	})

	t.Run("nil request is safe", func(t *testing.T) {
		var r *Request
		if r.Header("X", "1") != nil ||
			r.Query("q", "1") != nil ||
			r.JSON(map[string]string{"a": "b"}) != nil ||
			r.Body(strings.NewReader("x")) != nil {
			t.Fatal("nil Request chain should be no-op and return nil")
		}
		if err := r.Do(nil); err == nil {
			t.Fatal("nil Request Do returned nil error")
		}
	})

	t.Run("close idle connections is idempotent", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}))
		t.Cleanup(srv.Close)

		c := newTestClient(t)
		var out map[string]any
		if err := c.Get(context.Background(), srv.URL, &out); err != nil {
			t.Fatalf("Get: %v", err)
		}
		c.CloseIdleConnections()
		c.CloseIdleConnections()
		if c.HTTPClient() == nil {
			t.Fatal("HTTPClient() returned nil")
		}
	})
}
