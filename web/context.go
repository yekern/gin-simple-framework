// Package web wraps gin with an enhanced Context, unified response envelopes,
// handler wrapping, middleware helpers, and HTTP server management.
package web

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Context embeds *gin.Context and adds the unified response envelope, error
// classification, binding shortcut, and current-user accessors.
type Context struct {
	*gin.Context
	debug  bool
	logger *slog.Logger
}

type responseEnvelope struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data any    `json:"data"`
}

// Success writes HTTP 200 with {"code":0,"msg":"success","data":data}.
func (c *Context) Success(data any) {
	c.JSON(http.StatusOK, responseEnvelope{Code: codeSuccess, Msg: successMsg, Data: data})
}

// Fail classifies err and writes HTTP 200 with
// {"code":<code>,"msg":"<msg>","data":null}. If a response was already
// written, it logs a warning and leaves the response untouched.
func (c *Context) Fail(err error) {
	if c == nil || c.Context == nil {
		return
	}
	ctx := context.Background()
	if c.Request != nil {
		ctx = c.Request.Context()
	}
	f := classifyFailure(ctx, err, c.debug)

	logger := c.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With("component", "http")
	if value, ok := c.Get("request_id"); ok {
		if requestID, ok := value.(string); ok && requestID != "" {
			logger = logger.With("request_id", requestID)
		}
	}
	attrs := []any{"code", f.code}
	if f.logError != nil {
		attrs = append(attrs, "error", f.logError.Error())
	}
	if c.Writer.Written() {
		logger.Warn("response already written", attrs...)
		return
	}

	logger.Log(ctx, f.logLevel, "request failed", attrs...)
	c.JSON(http.StatusOK, responseEnvelope{Code: f.code, Msg: f.msg, Data: nil})
}

// BindAndValid binds req with gin's ShouldBind (JSON/query/form by
// Content-Type) and runs validation. On failure it writes the classified
// failure envelope via Fail and returns false; on success it writes nothing
// and returns true.
func (c *Context) BindAndValid(req any) bool {
	if err := c.ShouldBind(req); err != nil {
		c.Fail(err)
		return false
	}
	return true
}

// UserID returns the uint64 user_id stored in the gin context by the
// authentication middleware, or 0 when absent or of another type.
func (c *Context) UserID() uint64 {
	if c == nil || c.Context == nil {
		return 0
	}
	value, ok := c.Get("user_id")
	if !ok {
		return 0
	}
	id, ok := value.(uint64)
	if !ok {
		return 0
	}
	return id
}
