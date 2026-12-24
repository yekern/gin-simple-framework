// web + routing 包用法示例：统一封套、校验、CORS、资源路由、命名中间件与全局 Fallback。
package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/i18n"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/validation"
	"github.com/yekern/gin-simple-framework/web"
)

type CreateUserReq struct {
	Username string `json:"username" binding:"required"`
	Mobile   string `json:"mobile" binding:"required,mobile"`
}

// 响应的业务数据用明确的 struct，不用 map；外层封套 {code,msg,data} 由 Wrap 统一包
type UserResp struct {
	UserID   uint64 `json:"user_id"`
	Username string `json:"username"`
}

type ProfileResp struct {
	UserID uint64 `json:"user_id"`
}

// 控制器只写：取参数 -> 做业务 -> 返回 (data, error)。
// 不写 c.JSON，不拼响应封套。
func CreateUser(c *web.Context) (any, error) {
	var req CreateUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err // Wrap 会调用 c.Fail，自动翻译绑定/校验错误
	}
	if req.Username == "admin" {
		return nil, web.NewBizError(10001, "用户名已存在")
	}
	return UserResp{
		UserID:   1001,
		Username: req.Username,
	}, nil
}

func ListUsers(c *web.Context) (any, error) {
	return []UserResp{{UserID: 1001, Username: "tom"}}, nil
}

func GetUser(c *web.Context) (any, error) {
	// 路径参数 /users/:id；routing 的 Where("id", routing.Number) 已保证是数字
	return UserResp{UserID: 1001, Username: "tom:" + c.Param("id")}, nil
}

func UpdateUser(c *web.Context) (any, error) {
	var req CreateUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err
	}
	return UserResp{UserID: 1001, Username: req.Username}, nil
}

func DeleteUser(c *web.Context) (any, error) {
	return nil, nil // 自动输出 {"code":0,"msg":"success","data":null}
}

func GetProfile(c *web.Context) (any, error) {
	return ProfileResp{UserID: c.UserID()}, nil
}

func Login(c *web.Context) (any, error) {
	return map[string]string{"token": "demo-token"}, nil
}

// 资源路由：一个 Resource 自动注册 Index/Store/Show/Update/Destroy 五个路由和名称。
func ListArticles(c *web.Context) (any, error) {
	return []string{"article-1"}, nil
}

func GetArticle(c *web.Context) (any, error) {
	return map[string]string{"id": c.Param("id")}, nil
}

func CreateArticle(c *web.Context) (any, error) {
	return map[string]string{"created": "true"}, nil
}

func UpdateArticle(c *web.Context) (any, error) {
	return map[string]string{"updated": c.Param("id")}, nil
}

func DeleteArticle(c *web.Context) (any, error) {
	return nil, nil
}

// 业务中间件：使用增强后的 *web.Context，用 WrapMiddleware 挂到路由组/命名中间件。
func AuthMiddleware(c *web.Context) {
	if c.GetHeader("Authorization") == "" {
		c.Fail(web.NewBizError(40100, "未登录"))
		c.Abort()
		return
	}
	c.Set("user_id", uint64(1001))
	c.Next()
}

func main() {
	env := config.NewEnv(".env") // 读环境变量与 .env；真实环境变量优先

	// 先从 env 读各组件的配置，再统一检查错误（缺失/非法一次列全，不含敏感值）
	appCfg := config.AppFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	cfg := web.ConfigFromEnv(env)
	corsCfg := web.CORSConfigFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		return
	}
	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		return
	}
	defer closeLog()
	slog.SetDefault(logger)
	cfg.Logger = logger
	cfg.Server.Logger = logger

	// i18n + validation：校验引擎挂到 gin binding.Validator（routing.New 负责 InstallGin）
	tr, err := i18n.New(appCfg.Locale, appCfg.FallbackLocale)
	if err != nil {
		logger.Error("翻译器初始化失败", "err", err)
		return
	}
	v, err := validation.New(
		validation.WithTranslator(tr),
		validation.WithDefaultLocale(appCfg.Locale),
	)
	if err != nil {
		logger.Error("校验器初始化失败", "err", err)
		return
	}
	cfg.Validator = v

	// routing.New(web.Config)：创建包装 gin 的 Engine（gin 模式/代理/validator/Recovery）
	r, err := routing.New(cfg)
	if err != nil {
		logger.Error("路由初始化失败", "err", err)
		return
	}

	// CORS：底层 gin-contrib/cors；CORS_ALLOWED_ORIGINS 为空时返回放行的 no-op
	corsMW, err := web.CORS(corsCfg)
	if err != nil {
		logger.Error("CORS 初始化失败", "err", err)
		return
	}

	// 全局中间件：请求 ID / 访问日志 → 跨域（预检 OPTIONS 在此直接响应）→ 按 Accept-Language 切换语言
	r.Use(web.RequestID(), web.AccessLog(logger), corsMW, web.Locale(tr))

	// 全局 fallback：没有匹配到任何路由时走统一封套（默认也会返回 40400）
	r.Fallback(func(c *web.Context) (any, error) {
		return nil, web.NewBizError(40400, "接口不存在: "+c.Param("fallback"))
	})

	api := r.Group("/api/v1").Name("api.")

	// 普通路由 + 链式配置：Name / Where / 路由级中间件
	api.POST("/users", CreateUser).Middleware(web.BodyLimit(1 << 20)).Name("users.store")
	api.GET("/users/:id", GetUser).Where("id", routing.Number).Name("users.show")
	api.PUT("/users/:id", UpdateUser).Where("id", routing.Number).Name("users.update")

	// 资源路由：自动生成 5 个 CRUD 路由（名称带当前组 Name 前缀 api.articles.*）
	api.Resource("articles", routing.Resource{
		Index:   ListArticles,
		Store:   CreateArticle,
		Show:    GetArticle,
		Update:  UpdateArticle,
		Destroy: DeleteArticle,
		// Parameter 默认 "id"；可改成 "article_id"
	})

	// 鉴权路由组：UseNamed 给 auth 中间件起名，组内个别路由可用 Without("auth") 跳过
	auth := api.Group("/user").UseNamed("auth", web.WrapMiddleware(AuthMiddleware))
	auth.GET("/profile", GetProfile).Middleware(web.Timeout(2 * time.Second)).Name("user.profile")
	auth.POST("/login", Login).Without("auth").Name("user.login") // 同组内跳过 auth，其余中间件保留

	// HTTP 服务器配置也从 env 读（HTTP_HOST 默认空 + HTTP_PORT 默认 8080 拼接成 ":8080"、HTTP_SHUTDOWN_TIMEOUT 默认 10s）
	// web.NewServer 是 http.Handler；Server.Run 监听前会自动调用 r.Build() 校验路由
	srv := web.NewServer(r, cfg.Server)
	if err := srv.Run(context.Background()); err != nil {
		logger.Error("服务启动失败", "err", err)
		return
	}
}
