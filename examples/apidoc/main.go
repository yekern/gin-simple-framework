// apidoc 包用法示例：在路由链上声明文档元数据，演示管理后台与 C 端两份文档：
// GET /openapi/admin.json、GET /openapi/app.json 与可左上角切换的 Scalar /docs。
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yekern/gin-simple-framework/apidoc"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

// listUsersQuery 是 GET /api/v1/users 的 query 参数模型。
type listUsersQuery struct {
	Page   int    `query:"page" binding:"min=1" doc:"页码，从 1 开始" example:"1"`
	Limit  int    `query:"limit" binding:"min=1,max=100" doc:"每页条数" example:"20"`
	Search string `query:"q" binding:"max=50" doc:"按名称搜索"`
}

// createUserRequest 是 POST /api/v1/users 的 JSON 请求体模型。
type createUserRequest struct {
	Name  string `json:"name" binding:"required,min=2,max=50" doc:"用户名" example:"Alice"`
	Email string `json:"email" binding:"required,email" doc:"邮箱" example:"alice@example.com"`
	Age   *int   `json:"age,omitempty" binding:"gte=0,lte=150" doc:"年龄" example:"28"`
}

type userResponse struct {
	ID        uint64    `json:"id" example:"1001"`
	Name      string    `json:"name" example:"Alice"`
	Email     string    `json:"email" example:"alice@example.com"`
	CreatedAt time.Time `json:"created_at"`
}

type listUsersResponse struct {
	Items []userResponse `json:"items"`
}

type searchUsersRequest struct {
	Keyword string `json:"keyword" doc:"可选关键字，不传则返回全部"`
}

func listUsers(c *web.Context) (any, error) {
	// 示例返回空列表；query 参数在业务中通过 c.Query 读取
	return listUsersResponse{Items: []userResponse{}}, nil
}

func health(c *web.Context) (any, error) {
	return map[string]string{"status": "ok"}, nil
}

func adminStats(c *web.Context) (any, error) {
	return map[string]int{"users": 0}, nil
}

func internalJobs(c *web.Context) (any, error) {
	return []string{}, nil
}

func exportUsers(c *web.Context) (any, error) {
	c.Header("Content-Disposition", `attachment; filename="users.csv"`)
	c.Data(http.StatusOK, "text/csv; charset=utf-8", []byte("id,name\n"))
	return nil, nil
}

func searchUsers(c *web.Context) (any, error) {
	return listUsersResponse{Items: []userResponse{}}, nil
}

func createUser(c *web.Context) (any, error) {
	var req createUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err
	}
	return userResponse{
		ID:        1001,
		Name:      req.Name,
		Email:     req.Email,
		CreatedAt: time.Now(),
	}, nil
}

func main() {
	env := config.NewEnv(".env")
	webCfg := web.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	docsCfg := apidoc.ConfigFromEnv(env)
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

	r, err := routing.New(webCfg)
	if err != nil {
		appLog.Error("HTTP 初始化失败", "err", err)
		os.Exit(1)
	}
	r.Use(web.RequestID())

	api := r.Name("api.").Group("/api/v1")

	// 文档元数据直接写在路由链上（唯一事实源）
	api.GET("/users", listUsers).
		Name("users.index").
		Summary("用户列表").
		Description("分页返回用户列表，可按名称搜索").
		Tags("users").
		Query(listUsersQuery{}).
		Response("用户列表", listUsersResponse{}).
		Security("bearerAuth").
		Error(42200, "参数校验失败")

	api.POST("/users", createUser).
		Name("users.store").
		Summary("创建用户").
		Tags("users").
		Request(createUserRequest{}).
		Response("创建成功", userResponse{}).
		Error(40000, "请求参数格式错误").
		Error(42200, "参数校验失败")

	// 二进制下载：ResponseBinary 声明非 JSON 信封的原始流响应
	api.GET("/users/export", exportUsers).
		Name("users.export").
		Summary("导出用户").
		Tags("users").
		ResponseBinary("导出用户 CSV 文件", "text/csv")

	// 可选 JSON 请求体：RequestOptional 生成 required:false 的 requestBody
	api.POST("/users/search", searchUsers).
		Name("users.search").
		Summary("搜索用户").
		Tags("users").
		RequestOptional(searchUsersRequest{}).
		Response("用户列表", listUsersResponse{})

	// 前缀白名单：IncludePrefixes 只保留 /api/v1 下的路由；/health 不进入文档
	r.GET("/health", health).
		Name("health").
		Summary("健康检查").
		Tags("system")

	// 前缀排除：C 端文档 ExcludePrefixes 跳过 /api/v1/admin 子树（管理后台文档仍包含）；路由仍正常服务
	admin := api.Group("/admin")
	admin.GET("/stats", adminStats).
		Name("admin.stats").
		Summary("管理统计").
		Tags("admin").
		Security("bearerAuth")

	// 分组排除：组级 Hidden() 作用于整组及子组（包括 .Doc 整体替换之后），
	// 路由仍正常服务，只是不进入文档
	internal := api.Group("/internal").Hidden()
	internal.GET("/jobs", internalJobs).
		Name("internal.jobs").
		Summary("内部任务").
		Tags("internal")

	// 多文档：管理后台与 C 端各自一份 OpenAPI，/docs 页面左上角切换；
	// 每份文档独立声明标题、安全方案与路由过滤。
	docsOpts := apidoc.Options{
		Docs: []apidoc.Doc{
			{
				Slug:            "admin",
				Title:           "管理后台 API",
				Version:         "1.0.0",
				Description:     "管理后台接口文档",
				IncludePrefixes: []string{"/api/v1/admin"},
				SecuritySchemes: map[string]apidoc.SecurityScheme{
					"bearerAuth": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
				},
			},
			{
				Slug:            "app",
				Title:           "C 端 API",
				Version:         "1.0.0",
				Description:     "C 端接口文档",
				IncludePrefixes: []string{"/api/v1"},
				ExcludePrefixes: []string{"/api/v1/admin"},
				SecuritySchemes: map[string]apidoc.SecurityScheme{
					"bearerAuth": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
				},
			},
		},
	}

	// CLI 导出：go run . docs:generate --doc admin
	//           go run . docs:generate --out /tmp/openapi   （目录，写 admin.json 与 app.json）
	// app 装配中 Options.Modules.APIDoc 非 nil 时会自动注册同一个命令。
	if len(os.Args) > 1 && os.Args[1] == "docs:generate" {
		cli := console.New("apidoc-demo", "1.0.0", logger)
		if err := cli.Register(apidoc.Command(r, docsOpts)); err != nil {
			appLog.Error("注册文档命令失败", "err", err)
			_ = closeLog()
			os.Exit(1)
		}
		code := cli.Run(context.Background(), os.Args[1:])
		_ = closeLog()
		os.Exit(code)
	}

	// 挂载 GET /openapi/admin.json、GET /openapi/app.json 与 Scalar 页面 GET /docs
	// （隐藏原始路由，不进入自身文档；仍按路由链执行全局/组/路由中间件）
	if err := apidoc.Mount(r, docsCfg, docsOpts); err != nil {
		appLog.Error("API 文档初始化失败", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := web.NewServer(r, webCfg.Server)
	if err := srv.Run(ctx); err != nil {
		appLog.Error("服务退出", "err", err)
		os.Exit(1)
	}
}
