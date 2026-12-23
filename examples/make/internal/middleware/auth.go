package middleware

import "github.com/yekern/gin-simple-framework/web"

// Auth 是业务中间件；在路由或路由组上用 web.WrapMiddleware(middleware.Auth) 挂载。
func Auth(c *web.Context) {
	c.Next()
}
