package web

import (
	"log/slog"

	"github.com/gin-gonic/gin"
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
