// csrf 包用法示例：签名 Cookie 双提交保护、表单 token 与令牌轮换。
package main

import (
	"context"
	"html/template"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/csrf"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

type SubmitResp struct {
	Name string `json:"name"`
}

func showForm() web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		token := csrf.Token(c) // 安全请求由中间件确保存在
		form := `<!doctype html>
<html lang="zh-CN">
<body>
<form method="POST" action="/submit">
  <input type="hidden" name="_token" value="` + template.HTMLEscapeString(token) + `">
  <input name="name" value="demo">
  <button type="submit">提交</button>
</form>
</body>
</html>`
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(form))
		return nil, nil
	}
}

func submit(c *web.Context) (any, error) {
	// CSRF 中间件已校验 _token（或请求头），并恢复了表单请求体
	return SubmitResp{Name: c.PostForm("name")}, nil
}

func rotate(protector *csrf.Protector) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		if err := protector.Rotate(c); err != nil {
			return nil, err
		}
		return struct {
			Rotated bool `json:"rotated"`
		}{Rotated: true}, nil
	}
}

func main() {
	env := config.NewEnv(".env")
	webCfg := web.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	cookieCfg := cookie.ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		os.Exit(1)
	}

	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		os.Exit(1)
	}
	defer closeLog()
	slog.SetDefault(logger)
	appLog := logger.With("component", "app")

	jar, err := cookie.New(cookieCfg) // CSRF 需要 COOKIE_KEY 用于签名令牌 Cookie
	if err != nil {
		appLog.Error("Cookie 初始化失败", "err", err)
		os.Exit(1)
	}
	protector, err := csrf.New(jar, csrf.Options{})
	if err != nil {
		appLog.Error("CSRF 初始化失败", "err", err)
		os.Exit(1)
	}

	r, err := routing.New(webCfg)
	if err != nil {
		appLog.Error("HTTP 初始化失败", "err", err)
		os.Exit(1)
	}

	// 用命名中间件方便 Without("csrf") 排除 webhook 等路由
	r.UseNamed("csrf", web.WrapMiddleware(protector.Middleware()))
	r.GET("/form", showForm())
	r.POST("/submit", submit)
	r.POST("/rotate", rotate(protector))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := web.NewServer(r, webCfg.Server)
	if err := srv.Run(ctx); err != nil {
		appLog.Error("服务退出", "err", err)
		os.Exit(1)
	}
}
