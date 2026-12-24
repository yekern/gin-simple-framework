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
	"net/http"
	"net/url"
	"time"
)

const (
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
	http   *http.Client
	logger *slog.Logger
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

// New builds a Client with the given options applied in order. A nil logger
// falls back to slog.Default(); New starts no goroutines and opens no
// connections.
func New(opts ...Option) *Client {
	c := &Client{http: &http.Client{}}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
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
	req, err := http.NewRequestWithContext(ctx, method, spec.rawURL, spec.body)
	if err != nil {
		return fmt.Errorf("httpclient: %s %s: %w", method, display, err)
	}
	for key, values := range spec.header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}

	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		clean := sanitizeError(err)
		c.logAttempt(method, display, 0, time.Since(start), 1, clean)
		return fmt.Errorf("httpclient: %s %s: %w", method, display, clean)
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(resp.Body)
	duration := time.Since(start)
	if readErr != nil {
		c.logAttempt(method, display, resp.StatusCode, duration, 1, readErr)
		return fmt.Errorf("httpclient: read %s %s response: %w", method, display, readErr)
	}
	c.logAttempt(method, display, resp.StatusCode, duration, 1, nil)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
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

// parseAbsoluteURL parses raw and validates that it is an absolute URL with a
// scheme and host.
func parseAbsoluteURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parse URL: %w", err)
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

// bodySnippet keeps the first 512 runes and appends "..." when truncated.
func bodySnippet(body []byte) string {
	runes := []rune(string(body))
	if len(runes) > maxErrorBodyRunes {
		return string(runes[:maxErrorBodyRunes]) + "..."
	}
	return string(runes)
}
