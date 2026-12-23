// session 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 session 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/session"
	"github.com/yekern/gin-simple-framework/web"
)

type LoginReq struct {
	UserID string `json:"user_id" binding:"required"`
}

type MeResp struct {
	UserID string `json:"user_id"`
	Notice string `json:"notice,omitempty"`
}

func login(c *web.Context) (any, error) {
	var req LoginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err
	}

	s := session.From(c)
	if s == nil {
		return nil, web.NewBizError(50000, "未启用会话中间件")
	}

	s.Regenerate() // 登录后更换 Session ID，防会话固定
	if err := s.Put("user_id", req.UserID); err != nil {
		return nil, err
	}
	if err := s.Flash("notice", "欢迎回来"); err != nil { // 下一次请求可读，随后自动过期
		return nil, err
	}
	return MeResp{UserID: req.UserID}, nil
}

func me(c *web.Context) (any, error) {
	s := session.From(c)
	userID, ok := session.Value[string](s, "user_id")
	if !ok {
		return nil, web.NewBizError(40100, "未登录")
	}

	notice, _ := session.Value[string](s, "notice") // Flash：本请求读取后在下一次保存时清理
	return MeResp{UserID: userID, Notice: notice}, nil
}

func logout(c *web.Context) (any, error) {
	if s := session.From(c); s != nil {
		s.Destroy() // 清空数据、删除服务端记录并让浏览器 Cookie 立即过期
	}
	return struct{}{}, nil
}

func main() {
	env := config.NewEnv(".env")
	webCfg := web.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	cookieCfg := cookie.ConfigFromEnv(env)
	sessCfg := session.ConfigFromEnv(env)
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

	jar, err := cookie.New(cookieCfg)
	if err != nil {
		appLog.Error("Cookie 初始化失败", "err", err)
		os.Exit(1)
	}

	// 示例使用 memory 驱动（无外部依赖）；生产可切 database/redis，并传入对应 Manager
	sess, err := session.Open(sessCfg, session.Dependencies{
		Cookie: jar,
		Logger: logger,
	})
	if err != nil {
		appLog.Error("Session 初始化失败", "err", err)
		os.Exit(1)
	}

	r, err := routing.New(webCfg)
	if err != nil {
		appLog.Error("HTTP 初始化失败", "err", err)
		os.Exit(1)
	}
	r.Use(web.WrapMiddleware(sess.Middleware()))

	r.POST("/login", login)
	r.GET("/me", me)
	r.POST("/logout", logout)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := web.NewServer(r, webCfg.Server)
	if err := srv.Run(ctx); err != nil {
		appLog.Error("服务退出", "err", err)
		os.Exit(1)
	}
}
