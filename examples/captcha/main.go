// captcha 包用法示例：获取验证码挑战，登录时一次性校验。
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/captcha"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

// captchaResponse 是 GET /api/captcha 的响应数据（由 web 封套包裹）。
type captchaResponse struct {
	ID      string          `json:"id"`
	Payload captcha.Payload `json:"payload"`
}

// loginRequest 登录请求：携带验证码 id 与客户端答案。
type loginRequest struct {
	Username      string `json:"username" binding:"required"`
	Password      string `json:"password" binding:"required"`
	CaptchaID     string `json:"captcha_id" binding:"required"`
	CaptchaAnswer string `json:"captcha_answer" binding:"required"`
}

type loginResponse struct {
	Token string `json:"token"`
}

func main() {
	env := config.NewEnv(".env")
	webCfg := web.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	cacheCfg := cache.ConfigFromEnv(env)
	capCfg := captcha.ConfigFromEnv(env)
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

	// 验证码存储复用 cache：示例默认 memory；切到 redis/database 需在 Dependencies 注入对应管理器
	c, err := cache.Open(cacheCfg, cache.Dependencies{Env: env, Logger: logger})
	if err != nil {
		appLog.Error("缓存初始化失败", "err", err)
		os.Exit(1)
	}

	cp, err := captcha.New(capCfg, c)
	if err != nil {
		appLog.Error("验证码初始化失败", "err", err)
		os.Exit(1)
	}

	r, err := routing.New(webCfg)
	if err != nil {
		appLog.Error("HTTP 初始化失败", "err", err)
		os.Exit(1)
	}
	r.Use(web.RequestID())

	// 下发挑战：id + 图片/音频/行为验证码 data URI
	r.GET("/api/captcha", func(ctx *web.Context) (any, error) {
		id, payload, err := cp.Generate(ctx.Request.Context())
		if err != nil {
			return nil, err
		}
		return captchaResponse{ID: id, Payload: payload}, nil
	})

	// 登录校验：验证码一次性使用，失败或过期需重新获取
	r.POST("/api/login", func(ctx *web.Context) (any, error) {
		var req loginRequest
		if err := ctx.ShouldBindJSON(&req); err != nil {
			return nil, err
		}
		if !cp.Verify(ctx.Request.Context(), req.CaptchaID, req.CaptchaAnswer) {
			return nil, web.NewBizError(40001, "验证码错误或已过期")
		}
		return loginResponse{Token: "demo-token"}, nil
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := web.NewServer(r, webCfg.Server)
	if err := srv.Run(ctx); err != nil {
		appLog.Error("服务退出", "err", err)
		os.Exit(1)
	}
}
