package routes

import (
	"errors"
	"fmt"

	"github.com/yekern/gin-simple-framework/auth"
	"github.com/yekern/gin-simple-framework/examples/app/internal/application"
	"github.com/yekern/gin-simple-framework/examples/app/internal/handler"
	"github.com/yekern/gin-simple-framework/examples/app/internal/model"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
	"gorm.io/gorm"
)

// Register 由 application.Options.Routes 调用；依赖从 App 取，main 不再逐个传。
//
// 认证（JWT）不是应用骨架的一部分：这里只在业务需要用户路由时手动构造 guard、
// 校验并注入路由组；不需要用户/认证的项目可以删除本文件里的 auth 相关代码和 import
// （示例的 handler/model 也含用户演示代码，可按需一并删除）。
func Register(r *routing.Engine, a *application.App) error {
	if a.DB == nil || a.Cache == nil || a.Queue == nil {
		return errors.New("示例的用户路由需要启用 Database/Cache/Queue Package")
	}
	h := handler.New(a.DB.Default(), a.Cache, a.Queue, a.Filesystem, a.Translator)

	api := r.Group("/api/v1").Name("api.")

	// 公开路由
	api.POST("/users", h.CreateUser).Name("users.store")
	api.GET("/users/:id", h.GetUser).Where("id", routing.Number).Name("users.show")

	// 可选：本示例演示用户认证。系统没有用户概念时，整段删除即可（不需要 JWT_SECRET，也不引入 auth）。
	if a.Redis == nil {
		return errors.New("示例的 /me 路由使用 JWT refresh token，需要启用 Redis Package；不用用户认证时请删除该路由")
	}
	jwtCfg := auth.JWTConfigFromEnv(a.Env, "user")
	if err := a.Env.Err(); err != nil {
		return fmt.Errorf("auth 配置错误: %w", err)
	}
	guard := auth.JWT[model.User]{
		Name:         "user",
		Secret:       jwtCfg.Secret,
		Issuer:       jwtCfg.Issuer,
		TTL:          jwtCfg.TTL,
		RefreshTTL:   jwtCfg.RefreshTTL,
		RefreshStore: auth.NewRedisRefreshStore(a.Redis.Default()),
		Provider:     auth.GORMProvider[model.User]{DB: a.DB.Default()},
	}
	if err := guard.Validate(); err != nil {
		return fmt.Errorf("auth 配置错误: %w", err)
	}

	// 登录：校验邮箱密码后签发 access + refresh token。
	api.POST("/auth/login", func(c *web.Context) (any, error) {
		var req struct {
			Email    string `json:"email" binding:"required,email"`
			Password string `json:"password" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			return nil, err
		}
		ctx := c.Request.Context()
		var u model.User
		if err := a.DB.Default().WithContext(ctx).Where("email = ?", req.Email).First(&u).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, web.NewBizError(40100, "邮箱或密码错误")
			}
			return nil, err
		}
		if err := auth.CheckPassword(u, req.Password); err != nil {
			return nil, web.NewBizError(40100, "邮箱或密码错误")
		}
		pair, err := guard.IssuePair(ctx, &u)
		if err != nil {
			return nil, err
		}
		return pair, nil
	}).Name("auth.login")

	me := api.Group("/me").UseNamed("auth", web.WrapMiddleware(guard.Middleware()))
	me.GET("", h.Me).Name("me")
	return nil
}
