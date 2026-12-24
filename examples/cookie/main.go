// cookie 包用法示例：普通/签名/加密 Cookie 与安全默认属性。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/cookie"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

type ThemeReq struct {
	Theme string `json:"theme" binding:"required"`
}

type ThemeResp struct {
	Theme string `json:"theme"`
}

type LoginReq struct {
	UserID string `json:"user_id" binding:"required"`
}

type ProfileResp struct {
	UserID string `json:"user_id"`
}

type themeHandler struct {
	jar *cookie.Jar
}

// GET /theme：读取普通 Cookie；不存在时使用默认主题
func (h themeHandler) get(c *web.Context) (any, error) {
	theme, err := h.jar.Get(c, "theme")
	if errors.Is(err, http.ErrNoCookie) {
		theme = "light"
	} else if err != nil {
		return nil, err
	}
	return ThemeResp{Theme: theme}, nil
}

// POST /theme：写普通 Cookie；前端需要读取主题，因此单独关闭 HttpOnly
func (h themeHandler) update(c *web.Context) (any, error) {
	var req ThemeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err
	}
	ck := h.jar.Plain("theme", req.Theme, 30*24*time.Hour)
	ck.HttpOnly = false
	h.jar.Set(c, ck)
	return ThemeResp{Theme: req.Theme}, nil
}

type authHandler struct {
	jar *cookie.Jar
}

// POST /api/login：uid 用签名 Cookie（可见但不可篡改），refresh token 用加密 Cookie
func (h authHandler) login(c *web.Context) (any, error) {
	var req LoginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err
	}

	uid, err := h.jar.Signed("uid", req.UserID, 7*24*time.Hour)
	if err != nil {
		return nil, err
	}
	h.jar.Set(c, uid)

	token, err := h.jar.Encrypted("refresh_token", "demo-refresh-token", 7*24*time.Hour)
	if err != nil {
		return nil, err
	}
	token.Path = "/api" // 只随 API 路径发送
	h.jar.Set(c, token)

	return ProfileResp{UserID: req.UserID}, nil
}

// GET /api/refresh：读取加密 Cookie；篡改/过期/换密钥都按未登录处理
func (h authHandler) refresh(c *web.Context) (any, error) {
	token, err := h.jar.GetEncrypted(c, "refresh_token")
	if err != nil {
		if errors.Is(err, http.ErrNoCookie) ||
			errors.Is(err, cookie.ErrInvalid) ||
			errors.Is(err, cookie.ErrExpired) {
			return nil, web.NewBizError(40100, "请先登录")
		}
		return nil, err
	}
	return struct {
		RefreshToken string `json:"refresh_token"`
	}{RefreshToken: token}, nil
}

// GET /api/profile：读取签名 Cookie；缺失/篡改/过期都按未登录处理
func (h authHandler) profile(c *web.Context) (any, error) {
	uid, err := h.jar.GetSigned(c, "uid")
	if err != nil {
		if errors.Is(err, http.ErrNoCookie) ||
			errors.Is(err, cookie.ErrInvalid) ||
			errors.Is(err, cookie.ErrExpired) {
			return nil, web.NewBizError(40100, "请先登录")
		}
		return nil, err
	}
	return ProfileResp{UserID: uid}, nil
}

// POST /api/logout：删除 Cookie；Path 与设置时保持一致
func (h authHandler) logout(c *web.Context) (any, error) {
	h.jar.Delete(c, "uid")

	refresh := h.jar.Forget("refresh_token")
	refresh.Path = "/api"
	h.jar.Set(c, refresh)

	return struct{}{}, nil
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

	jar, err := cookie.New(cookieCfg)
	if err != nil {
		appLog.Error("Cookie 初始化失败", "err", err)
		os.Exit(1)
	}

	r, err := routing.New(webCfg)
	if err != nil {
		appLog.Error("HTTP 初始化失败", "err", err)
		os.Exit(1)
	}

	theme := themeHandler{jar: jar}
	r.GET("/theme", theme.get)
	r.POST("/theme", theme.update)

	auth := authHandler{jar: jar}
	api := r.Group("/api")
	api.POST("/login", auth.login)
	api.GET("/profile", auth.profile)
	api.GET("/refresh", auth.refresh)
	api.POST("/logout", auth.logout)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := web.NewServer(r, webCfg.Server)
	if err := srv.Run(ctx); err != nil {
		appLog.Error("服务退出", "err", err)
		os.Exit(1)
	}
}
