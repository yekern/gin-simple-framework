package web

import (
	"log/slog"

	"github.com/gin-gonic/gin"
)

// DataHandlerFunc is a controller handler returning response data or an error.
type DataHandlerFunc func(c *Context) (any, error)

// WrapOptions configures how WrapWith reports failures.
type WrapOptions struct {
	Debug  bool         // true echoes unknown error text to the client
	Logger *slog.Logger // nil uses slog.Default()
}

// Wrap adapts h using default WrapOptions.
func Wrap(h DataHandlerFunc) gin.HandlerFunc {
	return WrapWith(h, WrapOptions{})
}

// WrapWith adapts h to gin.HandlerFunc: an error is written by Fail; otherwise
// Success is written unless h already wrote the response.
func WrapWith(h DataHandlerFunc, opts WrapOptions) gin.HandlerFunc {
	return func(gc *gin.Context) {
		logger := opts.Logger
		if logger == nil {
			logger = slog.Default()
		}
		ctx := &Context{Context: gc, debug: opts.Debug, logger: logger}
		data, err := h(ctx)
		if err != nil {
			ctx.Fail(err)
			return
		}
		if !gc.Writer.Written() {
			ctx.Success(data)
		}
	}
}
