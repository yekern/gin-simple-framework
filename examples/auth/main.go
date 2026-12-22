// auth 用法示例：手动注入多个 JWT Guard、Provider 与 Redis RefreshStore。
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/yekern/gin-simple-framework/auth"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/redis"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

type UserProfileResp struct {
	UserID uint64 `json:"user_id"`
	Email  string `json:"email"`
}

type AdminProfileResp struct {
	UserID   uint64 `json:"user_id"`
	Username string `json:"username"`
}

func loginUser(store *userStore, guard auth.JWT[User]) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		var req struct {
			Email    string `json:"email" binding:"required,email"`
			Password string `json:"password" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			return nil, err
		}
		u, err := store.FindByLogin(c.Request.Context(), req.Email)
		if err != nil || auth.CheckPassword(u, req.Password) != nil {
			return nil, web.NewBizError(40100, "邮箱或密码错误")
		}
		pair, err := guard.IssuePair(c.Request.Context(), u) // access + refresh（refresh 只存哈希）
		if err != nil {
			return nil, err
		}
		return pair, nil
	}
}

func loginAdmin(store *adminStore, guard auth.JWT[Admin]) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		var req struct {
			Username string `json:"username" binding:"required"`
			Password string `json:"password" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			return nil, err
		}
		a, err := store.FindByLogin(c.Request.Context(), req.Username)
		if err != nil || auth.CheckPassword(a, req.Password) != nil {
			return nil, web.NewBizError(40100, "用户名或密码错误")
		}
		pair, err := guard.IssuePair(c.Request.Context(), a)
		if err != nil {
			return nil, err
		}
		return pair, nil
	}
}

func refreshHandler[U auth.Authenticatable](guard auth.JWT[U]) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		var req struct {
			RefreshToken string `json:"refresh_token" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			return nil, err
		}
		pair, err := guard.Refresh(c.Request.Context(), req.RefreshToken) // 旧 refresh 一次性消费并轮换
		if err != nil {
			return nil, web.NewBizError(40100, "登录已过期，请重新登录")
		}
		return pair, nil
	}
}

func logoutHandler[U auth.Authenticatable](guard auth.JWT[U]) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		var req struct {
			RefreshToken string `json:"refresh_token"`
		}
		if err := c.ShouldBindJSON(&req); err == nil {
			_ = guard.Revoke(c.Request.Context(), req.RefreshToken) // 幂等撤销 refresh token
		}
		return struct{}{}, nil
	}
}

func main() {
	env := config.NewEnv(".env")
	webCfg := web.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	redisCfg := redis.ConfigFromEnv(env)

	// 多 Guards：公共 JWT_SECRET 即可；admin 可用 JWT_ADMIN_SECRET/JWT_ADMIN_TTL 单独覆盖
	userJWT := auth.JWTConfigFromEnv(env, "user")
	adminJWT := auth.JWTConfigFromEnv(env, "admin")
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// refresh token 存储：Redis（哈希后存 auth:refresh:<guard>:<hash>，TTL=RefreshTTL）
	redisMgr, err := redis.Open(ctx, redisCfg, logger)
	if err != nil {
		appLog.Error("Redis 连接失败", "err", err)
		os.Exit(1)
	}
	defer redisMgr.Close()

	rdb, err := redisMgr.Client("default")
	if err != nil {
		appLog.Error("Redis 连接获取失败", "err", err)
		os.Exit(1)
	}
	refreshStore := auth.NewRedisRefreshStore(rdb)

	users, err := newUserStore()
	if err != nil {
		appLog.Error("初始化用户失败", "err", err)
		os.Exit(1)
	}
	admins, err := newAdminStore()
	if err != nil {
		appLog.Error("初始化管理员失败", "err", err)
		os.Exit(1)
	}

	userGuard := auth.JWT[User]{
		Name:         "user",
		Secret:       userJWT.Secret,
		Issuer:       userJWT.Issuer,
		TTL:          userJWT.TTL,
		RefreshTTL:   userJWT.RefreshTTL,
		RefreshStore: refreshStore,
		Provider:     users,
	}
	adminGuard := auth.JWT[Admin]{
		Name:         "admin",
		Secret:       adminJWT.Secret,
		Issuer:       adminJWT.Issuer,
		TTL:          adminJWT.TTL,
		RefreshTTL:   adminJWT.RefreshTTL,
		RefreshStore: refreshStore, // 可共用；refresh key 带 guard 名隔离
		Provider:     admins,
	}

	if err := userGuard.Validate(); err != nil {
		appLog.Error("user guard 配置错误", "err", err)
		os.Exit(1)
	}
	if err := adminGuard.Validate(); err != nil {
		appLog.Error("admin guard 配置错误", "err", err)
		os.Exit(1)
	}

	r, err := routing.New(webCfg)
	if err != nil {
		appLog.Error("HTTP 初始化失败", "err", err)
		os.Exit(1)
	}

	api := r.Group("/api/v1")
	api.POST("/login", loginUser(users, userGuard))
	api.POST("/refresh", refreshHandler(userGuard))
	api.POST("/logout", logoutHandler(userGuard))
	api.POST("/admin/login", loginAdmin(admins, adminGuard))
	api.POST("/admin/refresh", refreshHandler(adminGuard))
	api.POST("/admin/logout", logoutHandler(adminGuard))

	// 前台用户路由组：userGuard 中间件；控制器用 auth.User[User](c) 取当前用户
	userGroup := api.Group("/user", web.WrapMiddleware(userGuard.Middleware()))
	userGroup.GET("/profile", func(c *web.Context) (any, error) {
		u := auth.User[User](c)
		if u == nil {
			return nil, web.NewBizError(40100, "未登录")
		}
		return UserProfileResp{UserID: u.ID, Email: u.Email}, nil
	})

	// 后台管理员路由组：adminGuard 中间件；user 的 token 无法通过这里
	adminGroup := api.Group("/admin", web.WrapMiddleware(adminGuard.Middleware()))
	adminGroup.GET("/profile", func(c *web.Context) (any, error) {
		a := auth.User[Admin](c)
		if a == nil {
			return nil, web.NewBizError(40100, "未登录")
		}
		return AdminProfileResp{UserID: a.ID, Username: a.Username}, nil
	})

	srv := web.NewServer(r, webCfg.Server)
	if err := srv.Run(ctx); err != nil {
		appLog.Error("服务退出", "err", err)
		os.Exit(1)
	}
}
