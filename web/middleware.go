package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/i18n"
	"github.com/yekern/gin-simple-framework/logging"
)

// MiddlewareFunc is a gin middleware written against *Context.
type MiddlewareFunc func(c *Context)

// WrapMiddleware adapts m to gin.HandlerFunc. The resulting Context has
// Debug=false and uses slog.Default() as its logger.
func WrapMiddleware(m MiddlewareFunc) gin.HandlerFunc {
	return func(gc *gin.Context) {
		if m == nil {
			return
		}
		m(&Context{Context: gc, debug: false, logger: slog.Default()})
	}
}

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func ginRequestID(c *gin.Context) string {
	if c == nil {
		return ""
	}
	value, ok := c.Get("request_id")
	if !ok {
		return ""
	}
	id, ok := value.(string)
	if !ok {
		return ""
	}
	return id
}

func generateRequestID() string {
	var b [16]byte
	// crypto/rand.Read never returns an error and always fills b.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Recovery recovers panics, logs them at error level with panic and stack,
// and writes a 50000 envelope when nothing has been written yet. If the
// response was already written, it only logs and aborts.
func Recovery(logger ...*slog.Logger) gin.HandlerFunc {
	var configured *slog.Logger
	if len(logger) > 0 {
		configured = logger[0]
	}
	return func(c *gin.Context) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			entry := configured
			if entry == nil {
				entry = slog.Default()
			}
			entry = entry.With("component", "http")
			if id := ginRequestID(c); id != "" {
				entry = entry.With("request_id", id)
			}
			ctx := context.Background()
			if c.Request != nil {
				ctx = c.Request.Context()
			}
			entry.ErrorContext(ctx, "panic recovered", "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
			if !c.Writer.Written() {
				c.JSON(http.StatusOK, responseEnvelope{Code: codeInternal, Msg: internalErrorMsg, Data: nil})
			}
			c.Abort()
		}()
		c.Next()
	}
}

// RequestID reuses a valid incoming X-Request-ID or generates a 16-byte hex
// id, writes it to the response header and gin context, and stores a logger
// carrying request_id in the request context.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader("X-Request-ID")
		if !requestIDPattern.MatchString(id) {
			id = generateRequestID()
		}
		c.Header("X-Request-ID", id)
		c.Set("request_id", id)
		if c.Request != nil {
			ctx := c.Request.Context()
			logger := logging.From(ctx).With("request_id", id)
			c.Request = c.Request.WithContext(logging.Into(ctx, logger))
		}
		c.Next()
	}
}

// AccessLog writes one access log entry after the request completes.
func AccessLog(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		entry := logger
		if entry == nil {
			entry = slog.Default()
		}
		entry = entry.With("component", "http")
		if id := ginRequestID(c); id != "" {
			entry = entry.With("request_id", id)
		}
		status := c.Writer.Status()
		attrs := []any{
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", status,
			"duration", time.Since(start),
			"client_ip", c.ClientIP(),
		}
		ctx := context.Background()
		if c.Request != nil {
			ctx = c.Request.Context()
		}
		switch {
		case status >= 500:
			entry.ErrorContext(ctx, "access", attrs...)
		case status >= 400:
			entry.WarnContext(ctx, "access", attrs...)
		default:
			entry.InfoContext(ctx, "access", attrs...)
		}
	}
}

// BodyLimit rejects request bodies larger than n bytes. A non-positive n
// disables the limit.
func BodyLimit(n int64) gin.HandlerFunc {
	if n <= 0 {
		return func(c *gin.Context) {
			c.Next()
		}
	}
	return func(c *gin.Context) {
		if c.Request.ContentLength > n {
			ctx := &Context{Context: c, logger: slog.Default()}
			ctx.Fail(NewBizError(codePayloadTooLarge, payloadTooLargeMsg))
			c.Abort()
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, n)
		c.Next()
	}
}

// Timeout bounds the request context with d. A non-positive d disables the
// timeout. It does not interrupt goroutines; handlers must respect the
// request context.
func Timeout(d time.Duration) gin.HandlerFunc {
	if d <= 0 {
		return func(c *gin.Context) {
			c.Next()
		}
	}
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), d)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return
		}
		if c.Writer.Written() {
			entry := slog.Default().With("component", "http")
			if id := ginRequestID(c); id != "" {
				entry = entry.With("request_id", id)
			}
			entry.WarnContext(ctx, "request timed out", "phase", "timeout")
			return
		}
		wrapped := &Context{Context: c, logger: slog.Default()}
		wrapped.Fail(NewBizError(codeTimeout, timeoutMsg))
	}
}

// Locale resolves Accept-Language with translator and stores the resulting
// locale in the request context. A nil translator is a no-op.
func Locale(translator *i18n.Translator) gin.HandlerFunc {
	if translator == nil {
		return func(c *gin.Context) {
			c.Next()
		}
	}
	return func(c *gin.Context) {
		if c.Request != nil {
			locale := translator.ResolveAcceptLanguage(c.GetHeader("Accept-Language"))
			c.Request = c.Request.WithContext(i18n.WithLocale(c.Request.Context(), locale))
		}
		c.Next()
	}
}
