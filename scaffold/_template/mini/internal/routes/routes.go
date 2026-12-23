package routes

import (
	"github.com/yekern/gin-simple-framework/app"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

// Register 注册 HTTP 路由；返回 error 会中止启动。
func Register(r *routing.Engine, _ *app.App) error {
	r.GET("/ping", func(c *web.Context) (any, error) {
		return map[string]string{"message": "pong"}, nil
	}).Name("ping")
	return nil
}
