// Package httpclient is a lightweight outbound HTTP client built on net/http.
// It offers JSON helpers, a small request builder, default timeouts, optional
// idempotent retries, non-2xx errors and debug logging. It does not read
// environment configuration and is not assembled into app.
package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultTimeout    = 10 * time.Second
	retryBaseDelay    = 200 * time.Millisecond
	retryMaxDelay     = 2 * time.Second
	maxErrorBodyRunes = 512
	invalidURLDisplay = "<invalid-url>"
)

// Error is returned for non-2xx HTTP responses. URL has userinfo, query and
// fragment removed; Body holds at most the first 512 runes plus "..." when
// truncated.
type Error struct {
	Method     string
	URL        string
	StatusCode int
	Status     string
	Body       string
}

// Error implements error.
func (e *Error) Error() string {
	return fmt.Sprintf("httpclient: %s %s: %s: %s", e.Method, e.URL, e.Status, e.Body)
}

// Client is a lightweight outbound HTTP client. It is read-only after
// construction and safe for concurrent use; per-call state lives in the call.
type Client struct {
	http    *http.Client
	logger  *slog.Logger
	timeout time.Duration
	retry   int
}

// Option configures a Client constructed by New.
type Option func(*Client)

// WithLogger sets the logger used for debug request logs. A nil logger falls
// back to slog.Default().
func WithLogger(logger *slog.Logger) Option {
	return func(c *Client) {
		c.logger = logger
	}
}

// WithTimeout sets the total timeout for one call, covering all retry
// attempts. A non-positive duration keeps the default (10s); a shorter
// deadline already present on the caller's context is preserved.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) {
		c.timeout = d
	}
}

// WithRetry sets how many times idempotent requests (GET, HEAD, PUT, DELETE)
// are retried after a retryable transport error or a 408/429/5xx response.
// Non-positive values disable retries; POST and PATCH are never retried.
func WithRetry(n int) Option {
	return func(c *Client) {
		c.retry = n
	}
}

// New builds a Client with the given options applied in order. A nil logger
// falls back to slog.Default(); a non-positive timeout keeps the default; New
// starts no goroutines and opens no connections.
func New(opts ...Option) *Client {
	c := &Client{http: &http.Client{}, timeout: defaultTimeout}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if c.timeout <= 0 {
		c.timeout = defaultTimeout
	}
	if c.retry < 0 {
		c.retry = 0
	}
	if c.logger == nil {
		c.logger = slog.Default()
	}
	return c
}

// HTTPClient returns the underlying *http.Client for advanced use such as
// streaming downloads, response header access or a custom transport.
func (c *Client) HTTPClient() *http.Client {
	if c == nil {
		return nil
	}
	return c.http
}

// CloseIdleConnections closes idle keep-alive connections. It is safe on a
// nil Client and idempotent.
func (c *Client) CloseIdleConnections() {
	if c == nil || c.http == nil {
		return
	}
	c.http.CloseIdleConnections()
}

// Get performs a GET request and decodes a 2xx JSON response into result.
// When result is nil the response body is discarded.
func (c *Client) Get(ctx context.Context, rawURL string, result any) error {
	return c.doJSON(ctx, http.MethodGet, rawURL, nil, result)
}

// Post performs a JSON POST request and decodes a 2xx JSON response into
// result. When result is nil the response body is discarded.
func (c *Client) Post(ctx context.Context, rawURL string, body, result any) error {
	return c.doJSON(ctx, http.MethodPost, rawURL, body, result)
}

// Put performs a JSON PUT request and decodes a 2xx JSON response into result.
// When result is nil the response body is discarded.
func (c *Client) Put(ctx context.Context, rawURL string, body, result any) error {
	return c.doJSON(ctx, http.MethodPut, rawURL, body, result)
}

// Patch performs a JSON PATCH request and decodes a 2xx JSON response into
// result. When result is nil the response body is discarded.
func (c *Client) Patch(ctx context.Context, rawURL string, body, result any) error {
	return c.doJSON(ctx, http.MethodPatch, rawURL, body, result)
}

// Delete performs a DELETE request and decodes a 2xx JSON response into
// result. When result is nil the response body is discarded.
func (c *Client) Delete(ctx context.Context, rawURL string, result any) error {
	return c.doJSON(ctx, http.MethodDelete, rawURL, nil, result)
}

// sendSpec carries one outbound request through the shared send path.
type sendSpec struct {
	method string
	rawURL string
	header http.Header
	body   io.Reader
	result any
}

func (c *Client) doJSON(ctx context.Context, method, rawURL string, body, result any) error {
	if c == nil {
		return errors.New("httpclient: nil client")
	}
	header := make(http.Header)
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("httpclient: marshal %s %s request body: %w", method, safeURL(rawURL), err)
		}
		header.Set("Content-Type", "application/json")
		reader = bytes.NewReader(data)
	}
	return c.send(ctx, sendSpec{
		method: method,
		rawURL: rawURL,
		header: header,
		body:   reader,
		result: result,
	})
}

func (c *Client) send(ctx context.Context, spec sendSpec) error {
	if c == nil || c.http == nil {
		return errors.New("httpclient: nil client")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	method := spec.method
	if method == "" {
		method = http.MethodGet
	}
	display, err := parseURL(spec.rawURL)
	if err != nil {
		return fmt.Errorf("httpclient: %s %s: invalid URL: %w", method, invalidURLDisplay, err)
	}
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, spec.rawURL, spec.body)
	if err != nil {
		return fmt.Errorf("httpclient: %s %s: %w", method, display, err)
	}
	for key, values := range spec.header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}

	maxAttempts := 1
	if c.retry > 0 && idempotentMethod(method) {
		maxAttempts = c.retry
		if maxAttempts < math.MaxInt {
			maxAttempts++
		}
	}
	getBody := req.GetBody
	replayable := req.Body == nil || req.Body == http.NoBody || getBody != nil

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 && getBody != nil {
			body, err := getBody()
			if err != nil {
				return fmt.Errorf("httpclient: %s %s: replay request body: %w", method, display, err)
			}
			req.Body = body
		}

		start := time.Now()
		resp, err := c.http.Do(req)
		if err != nil {
			clean := sanitizeError(err)
			c.logAttempt(method, display, 0, time.Since(start), attempt, clean)
			if attempt < maxAttempts && resp == nil && replayable && retryableTransportError(err) {
				if waitErr := waitRetry(ctx, attempt); waitErr != nil {
					return fmt.Errorf("httpclient: %s %s: %w", method, display, waitErr)
				}
				continue
			}
			return fmt.Errorf("httpclient: %s %s: %w", method, display, clean)
		}

		raw, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		duration := time.Since(start)
		if readErr != nil {
			clean := sanitizeError(readErr)
			c.logAttempt(method, display, resp.StatusCode, duration, attempt, clean)
			return fmt.Errorf("httpclient: read %s %s response: %w", method, display, clean)
		}
		c.logAttempt(method, display, resp.StatusCode, duration, attempt, nil)

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			if attempt < maxAttempts && replayable && retryableStatus(resp.StatusCode) {
				if waitErr := waitRetry(ctx, attempt); waitErr != nil {
					return fmt.Errorf("httpclient: %s %s: %w", method, display, waitErr)
				}
				continue
			}
			return &Error{
				Method:     method,
				URL:        display,
				StatusCode: resp.StatusCode,
				Status:     resp.Status,
				Body:       bodySnippet(raw),
			}
		}
		if spec.result == nil {
			return nil
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			return nil
		}
		if err := json.Unmarshal(raw, spec.result); err != nil {
			return fmt.Errorf("httpclient: decode %s %s response: %w", method, display, err)
		}
		return nil
	}
	return fmt.Errorf("httpclient: %s %s: retries exhausted", method, display)
}

func (c *Client) logAttempt(method, displayURL string, status int, duration time.Duration, attempt int, err error) {
	logger := c.logger
	if logger == nil {
		logger = slog.Default()
	}
	attrs := []any{
		slog.String("method", method),
		slog.String("url", displayURL),
		slog.Int("status", status),
		slog.Duration("duration", duration),
		slog.Int("attempt", attempt),
	}
	if err != nil {
		attrs = append(attrs, slog.Any("err", err))
	}
	logger.Debug("httpclient request", attrs...)
}

// idempotentMethod reports whether method may be retried automatically.
// Method tokens are case-sensitive, so only the standard uppercase methods
// qualify.
func idempotentMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete:
		return true
	default:
		return false
	}
}

// retryableStatus reports whether an HTTP status warrants a retry.
func retryableStatus(status int) bool {
	return status == http.StatusRequestTimeout ||
		status == http.StatusTooManyRequests ||
		status >= http.StatusInternalServerError
}

// retryableTransportError reports whether a transport error warrants a retry.
// Context cancellation, deadlines and timeout errors are never retried.
func retryableTransportError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return false
	}
	return true
}

// retryDelay returns the backoff before the given retry (1-based):
// min(200ms * 2^(retry-1), 2s).
func retryDelay(retry int) time.Duration {
	if retry < 1 {
		retry = 1
	}
	delay := retryBaseDelay
	for i := 1; i < retry && delay < retryMaxDelay; i++ {
		delay *= 2
	}
	if delay > retryMaxDelay {
		delay = retryMaxDelay
	}
	return delay
}

// waitRetry waits for the backoff before retry, returning early if ctx ends.
func waitRetry(ctx context.Context, retry int) error {
	timer := time.NewTimer(retryDelay(retry))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// parseAbsoluteURL parses raw and validates that it is an absolute URL with a
// scheme and host.
func parseAbsoluteURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parse URL: %w", sanitizeParseError(err, raw))
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, errors.New("URL must be absolute with scheme and host")
	}
	return u, nil
}

// parseURL validates that raw is an absolute URL with a scheme and host and
// returns its display form.
func parseURL(raw string) (string, error) {
	u, err := parseAbsoluteURL(raw)
	if err != nil {
		return invalidURLDisplay, err
	}
	return displayURL(u), nil
}

// safeURL returns the display form of raw, or "<invalid-url>" when raw is not
// an absolute URL.
func safeURL(raw string) string {
	display, err := parseURL(raw)
	if err != nil {
		return invalidURLDisplay
	}
	return display
}

// displayURL strips userinfo, query and fragment so tokens never reach logs
// or errors.
func displayURL(u *url.URL) string {
	clone := *u
	clone.User = nil
	clone.RawQuery = ""
	clone.ForceQuery = false
	clone.Fragment = ""
	clone.RawFragment = ""
	return clone.String()
}

// sanitizeError replaces the raw URL embedded in net/http *url.Error values
// with its display form while preserving the errors.Is/As chain.
func sanitizeError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue != nil {
		clone := *ue
		clone.URL = safeURL(ue.URL)
		if ue.Err != nil {
			clone.Err = sanitizeError(ue.Err)
		}
		return &clone
	}
	return err
}

// sanitizeParseError replaces the raw URL on a url.Parse *url.Error with its
// redacted text form before a *url.URL can be built, so query, userinfo and
// fragment never appear in the returned error while errors.Is/As still reach
// the original *url.Error and its Err.
func sanitizeParseError(err error, raw string) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue != nil {
		clone := *ue
		clone.URL = redactRawURL(raw)
		if ue.Err != nil {
			clone.Err = sanitizeError(ue.Err)
		}
		return &clone
	}
	return err
}

// redactRawURL textually removes query, fragment and userinfo from a raw URL
// string that failed url.Parse.
func redactRawURL(raw string) string {
	s := raw
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimLeftFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f })
	var prefix, rest string
	if strings.HasPrefix(s, "//") {
		prefix, rest = "//", s[2:]
	} else if i := strings.Index(s, "://"); i >= 0 {
		prefix, rest = s[:i+3], s[i+3:]
	} else {
		return s
	}
	authority, tail := rest, ""
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		authority, tail = rest[:j], rest[j:]
	}
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		authority = authority[at+1:]
	}
	return prefix + authority + tail
}

// bodySnippet keeps the first 512 runes and appends "..." when truncated.
func bodySnippet(body []byte) string {
	runes := []rune(string(body))
	if len(runes) > maxErrorBodyRunes {
		return string(runes[:maxErrorBodyRunes]) + "..."
	}
	return string(runes)
}
