package policy

import (
	"context"
	"errors"

	"github.com/yekern/gin-simple-framework/auth"
	"github.com/yekern/gin-simple-framework/web"
)

// CodeForbidden is the web business code for denied authorization.
const CodeForbidden = 40300

// ResourceFunc loads the resource to authorize for the current request. It may
// store the loaded value on c for the handler to reuse. Returning a typed nil
// pointer (e.g. (*Post)(nil)) denotes an action without an instance.
type ResourceFunc func(c *web.Context) (any, error)

// Require authenticates via auth.User[U], loads the resource with load (when
// non-nil), and authorizes action through g. Missing authentication returns
// 40100; load errors pass through c.Fail; denial or missing policy returns
// 40300. Any failure aborts the chain.
func Require[U any](g *Gate[U], action string, load ResourceFunc) web.MiddlewareFunc {
	return func(c *web.Context) {
		if c == nil || c.Context == nil {
			return
		}
		user := auth.User[U](c)
		if user == nil {
			c.Fail(web.NewBizError(auth.CodeUnauthenticated, "未登录或登录已过期"))
			c.Abort()
			return
		}
		var resource any
		if load != nil {
			loaded, err := load(c)
			if err != nil {
				c.Fail(err)
				c.Abort()
				return
			}
			resource = loaded
		}
		ctx := context.Background()
		if c.Request != nil {
			ctx = c.Request.Context()
		}
		if err := g.Authorize(ctx, user, action, resource); err != nil {
			if errors.Is(err, ErrDenied) || errors.Is(err, ErrNoPolicy) {
				c.Fail(web.NewBizError(CodeForbidden, "无权限执行此操作"))
			} else {
				c.Fail(err)
			}
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireType authorizes action with the zero value of R, for actions without
// a resource instance (for example RequireType[*Post](g, "create")). The user
// type U is inferred from g.
func RequireType[R, U any](g *Gate[U], action string) web.MiddlewareFunc {
	return Require(g, action, func(*web.Context) (any, error) {
		var zero R
		return zero, nil
	})
}
