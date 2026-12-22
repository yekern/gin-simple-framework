// 这是 routing 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前框架各包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

type CreateUserReq struct {
	Username string `json:"username" binding:"required"`
	Mobile   string `json:"mobile" binding:"required,mobile"`
}

type UserResp struct {
	UserID   uint64 `json:"user_id"`
	Username string `json:"username"`
}

type ProfileResp struct {
	UserID uint64 `json:"user_id"`
}

func CreateUser(c *web.Context) (any, error) {
	var req CreateUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err // Wrap 自动翻译绑定/校验错误
	}
	if req.Username == "admin" {
		return nil, web.NewBizError(10001, "用户名已存在")
	}
	return UserResp{UserID: 1001, Username: req.Username}, nil
}

func GetUser(c *web.Context) (any, error) {
	// Where("id", routing.Number) 已保证是数字
	return UserResp{UserID: 1001, Username: "tom:" + c.Param("id")}, nil
}

func GetProfile(c *web.Context) (any, error) {
	return ProfileResp{UserID: c.UserID()}, nil
}

func Login(c *web.Context) (any, error) {
	return map[string]string{"token": "demo-token"}, nil
}

// Resource 的 5 个 CRUD 动作。
func ListArticles(c *web.Context) (any, error)  { return []string{"article-1"}, nil }
func GetArticle(c *web.Context) (any, error)    { return map[string]string{"id": c.Param("id")}, nil }
func CreateArticle(c *web.Context) (any, error) { return map[string]string{"created": "true"}, nil }
func UpdateArticle(c *web.Context) (any, error) {
	return map[string]string{"updated": c.Param("id")}, nil
}
func DeleteArticle(c *web.Context) (any, error) { return nil, nil }

// 业务中间件：用 web.WrapMiddleware 挂到组上，并可通过 UseNamed/Without 排除。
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
	env := config.NewEnv(".env")
	cfg := web.ConfigFromEnv(env) // APP_DEBUG、HTTP_*、HTTP_TRUSTED_PROXIES
	corsCfg := web.CORSConfigFromEnv(env)
	if err := env.Err(); err != nil {
		log.Fatal(err)
	}

	// routing.New(web.Config)：创建包装 gin 的 Engine
	r, err := routing.New(cfg)
	if err != nil {
		log.Fatal(err)
	}

	// CORS：底层 gin-contrib/cors；CORS_ALLOWED_ORIGINS 为空时返回放行的 no-op
	corsMW, err := web.CORS(corsCfg)
	if err != nil {
		log.Fatal(err)
	}

	// 全局中间件（原始 gin.HandlerFunc 直接可用；预检 OPTIONS 由 corsMW 处理）
	r.Use(web.RequestID(), corsMW)

	// 全局 fallback：没有匹配路由时走统一封套（默认也会返回 40400）
	r.Fallback(func(c *web.Context) (any, error) {
		return nil, web.NewBizError(40400, "接口不存在")
	})

	// 组作用域：Name 前缀、组中间件
	api := r.Group("/api/v1").Name("api.")

	// 链式配置：Name / Where / Timeout
	api.POST("/users", CreateUser).Name("users.store").Timeout(2 * time.Second)
	api.GET("/users/:id", GetUser).Where("id", routing.Number).Name("users.show")

	// 资源路由：自动生成 5 个 CRUD 路由，名称带组前缀 api.articles.*
	api.Resource("articles", routing.Resource{
		Index:   ListArticles,
		Store:   CreateArticle,
		Show:    GetArticle,
		Update:  UpdateArticle,
		Destroy: DeleteArticle,
		// Parameter 默认 "id"；可改成 "article_id"
	})

	// 鉴权组：UseNamed 给中间件起名，组内 login 用 Without("auth") 跳过认证
	auth := api.Group("/user").UseNamed("auth", web.WrapMiddleware(AuthMiddleware))
	auth.GET("/profile", GetProfile).Name("user.profile")
	auth.POST("/login", Login).Without("auth").Name("user.login")

	// Match：一次注册多个方法；Handle：接入标准库 http.Handler（不套封套）
	api.Match([]string{http.MethodGet, http.MethodHead}, "/ping", func(c *web.Context) (any, error) {
		return map[string]string{"pong": "ok"}, nil
	}).Name("ping")
	api.Handle(http.MethodGet, "/metrics", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	}))

	// 命名路由生成 URL
	url, err := r.URL("api.users.show", map[string]string{"id": "42"})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("api.users.show -> %s", url) // /api/v1/users/42

	// 启动前校验并注册到 gin；Server.Run 也会自动调用 Build
	if err := r.Build(); err != nil {
		log.Fatal(err)
	}
	for _, ri := range r.Routes() {
		log.Printf("%v %s name=%q middleware=%v", ri.Methods, ri.Path, ri.Name, ri.Middleware)
	}

	srv := web.NewServer(r, cfg.Server)
	if err := srv.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
