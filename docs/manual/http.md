# http 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/http/`
> 设计文档：[docs/web.md](../web.md)｜路由：[docs/routing.md](../routing.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `func(*web.Context) (any, error)` 写控制器，由 `web.Wrap` 统一输出 `{"code","msg","data"}` 封套；
- 复用 gin 绑定，把校验错误映射为 `42200`、JSON/类型/空 body 格式错误映射为 `40000`、业务 `BizError` 原样使用、其它错误映射为 `50000`；
- 通过 `validation.Validator` 与 `i18n.Translator` 接入 `binding` 标签校验和 `Accept-Language` 多语言错误消息；
- 挂载 gin 原生中间件、项目内置中间件（`RequestID`/`AccessLog`/`BodyLimit`/`Timeout`/`Recovery`）、`web.Locale(tr)`、CORS 与业务中间件（`web.WrapMiddleware`）；
- 用 `routing.Engine` 组织资源路由、命名中间件与 `Without` 排除、`Fallback`、`40400`/`40500` 封套；
- 用 `web.NewServer` 监听 `HTTP_*` 配置并优雅停机。

完整配置键、默认值与边界见 [docs/web.md](../web.md) 和 [`configuration.md`](../configuration.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 示例最小 `.env` 已包含在 [`examples/http/.env.example`](../../examples/http/.env.example)（`APP_NAME` 与本地调试用 `APP_DEBUG`）；其余键按需覆盖，完整说明见 [docs/web.md](../web.md)。

```bash
cd examples/http
cp .env.example .env
```

## 快速开始

```bash
cd examples/http
cp .env.example .env
go build -o /tmp/gsf-http-demo .
HTTP_PORT=18081 /tmp/gsf-http-demo &
SERVER_PID=$!

curl -s -X POST "http://127.0.0.1:18081/api/v1/users" \
  -H 'Content-Type: application/json' \
  -d '{"username":"tom","mobile":"123"}'
# 预期: {"code":42200,"msg":"mobile: 手机号格式不正确","data":null}

curl -s "http://127.0.0.1:18081/api/v1/articles/1"
# 预期: {"code":0,"msg":"success","data":{"id":"1"}}

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-http-demo
```

## 功能：统一封套与控制器

控制器只取参数、做业务、返回 `(data, error)`，不手写 `c.JSON`、不拼封套：

```go
func CreateUser(c *web.Context) (any, error) {
	var req CreateUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err // Wrap 会调用 c.Fail，自动翻译绑定/校验错误
	}
	if req.Username == "admin" {
		return nil, web.NewBizError(10001, "用户名已存在")
	}
	return UserResp{UserID: 1001, Username: req.Username}, nil
}
```

成功返回 `{"code":0,"msg":"success","data":...}`；返回 `error` 时 `Fail` 按错误类型分类：

- `*web.BizError` 原样使用其 `Code`/`Msg`（如 `10001`）；
- 校验错误 → `42200`（消息为翻译后的 `字段: 说明`）；绑定格式错误 → `40000`；
- `context.DeadlineExceeded` → `50400`；`*http.MaxBytesError` → `41300`；
- 其它错误 → `50000`，`APP_DEBUG=false` 时只返回通用消息，日志保留真实错误。

封套响应 HTTP 状态恒为 200（CORS 预检 204/403 与自行写响应的 raw 路由、文件/流式端点除外）。需要直接写响应时返回 `(nil, nil)`，`Wrap` 不会追加成功封套。

## 功能：参数校验与多语言

结构体与 gin 绑定共用 `binding` 标签；`i18n.Translator` 与 `validation.Validator` 在启动时注入 `web.Config.Validator`：

```go
type CreateUserReq struct {
	Username string `json:"username" binding:"required"`
	Mobile   string `json:"mobile" binding:"required,mobile"`
}

v, err := validation.New(
	validation.WithTranslator(tr),
	validation.WithDefaultLocale(appCfg.Locale),
)
cfg.Validator = v
r, err := routing.New(cfg)
r.Use(web.Locale(tr)) // 按 Accept-Language 切换校验语言（可选）
```

`ShouldBindJSON` 失败后直接 `return nil, err` 即可；控制器也可用 `c.BindAndValid(&req)` 让 `Fail` 先写响应并返回 false。校验规则与消息覆盖见 [validation.md](validation.md) 与 [docs/validation.md](../validation.md)。

## 功能：中间件

全局中间件按注册顺序执行；示例挂载请求 ID、访问日志、CORS 与 Locale：

```go
r.Use(web.RequestID(), web.AccessLog(logger), corsMW, web.Locale(tr))
```

内置中间件：

- `web.Recovery(logger)`：`routing.New` 默认已安装，panic 时记录 `error` 日志并返回 `50000`；
- `web.RequestID()`：读取/生成 `X-Request-ID`，写回响应头并把带 `request_id` 的 logger 放进请求 context；
- `web.AccessLog(logger)`：请求结束后记录 `component=http`、`request_id`、`method`、`path`、`status`、`duration`、`client_ip`；
- `web.BodyLimit(n)`：请求体超过 `n` 字节时返回 `41300`；
- `web.Timeout(d)`：为请求设置截止时间，超时且未写响应时返回 `50400`。

路由级中间件直接写在路由链上：

```go
api.POST("/users", CreateUser).
	Middleware(web.BodyLimit(1 << 20)).
	Name("users.store")

auth.GET("/profile", GetProfile).
	Middleware(web.Timeout(2 * time.Second)).
	Name("user.profile")
```

业务中间件使用增强的 `*web.Context`，通过 `web.WrapMiddleware` 转成原生 `gin.HandlerFunc`：

```go
func AuthMiddleware(c *web.Context) {
	if c.GetHeader("Authorization") == "" {
		c.Fail(web.NewBizError(40100, "未登录"))
		c.Abort()
		return
	}
	c.Set("user_id", uint64(1001))
	c.Next()
}
```

第三方 gin 中间件本身就是 `gin.HandlerFunc`，可以直接 `r.Use` 或挂到路由组；原生 gin 方法仍可通过 `r.Engine.*` 使用。

## 功能：CORS

CORS 配置来自 `CORS_*`（默认 `CORS_ALLOWED_ORIGINS` 为空即关闭，返回放行的 no-op 中间件）：

```go
corsCfg := web.CORSConfigFromEnv(env)
corsMW, err := web.CORS(corsCfg)
if err != nil {
	return
}
r.Use(web.RequestID(), web.AccessLog(logger), corsMW, web.Locale(tr))
```

启用后预检 `OPTIONS` 由中间件直接响应，不进入业务路由。示例中可用环境变量覆盖启用：

```bash
cd examples/http
cp .env.example .env
go build -o /tmp/gsf-http-demo .
CORS_ALLOWED_ORIGINS=http://example.com HTTP_PORT=18081 /tmp/gsf-http-demo &
SERVER_PID=$!
curl -s -i -X OPTIONS "http://127.0.0.1:18081/api/v1/users" \
  -H 'Origin: http://example.com' \
  -H 'Access-Control-Request-Method: POST' | head -n 8
# 预期含 HTTP/1.1 204 No Content 与 Access-Control-Allow-Origin: http://example.com
kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-http-demo
```

`AllowedOrigins` 含 `*` 与 `AllowCredentials=true` 是非法配置；通配子域需显式开启 `CORS_ALLOW_WILDCARD`；详细规则见 [docs/web.md](../web.md)。

## 功能：资源路由

`api.Resource("articles", routing.Resource{...})` 自动注册 5 个动作：`Index`/`Store`/`Show`/`Update`/`Destroy`；`Update` 同时注册 PUT 与 PATCH，名称为 `<组名前缀>articles.index` 等：

```go
api.Resource("articles", routing.Resource{
	Index:   ListArticles,
	Store:   CreateArticle,
	Show:    GetArticle,
	Update:  UpdateArticle,
	Destroy: DeleteArticle,
	// Parameter 默认 "id"；可改成 "article_id"
})
```

请求 `GET /api/v1/articles/1` 返回 `{"code":0,"msg":"success","data":{"id":"1"}}`。资源路由细节与命名规则见 [routing.md](routing.md)。

## 功能：Without 与 Fallback

用 `UseNamed` 给中间件起名后，可在组或路由上用 `Without` 排除：

```go
auth := api.Group("/user").UseNamed("auth", web.WrapMiddleware(AuthMiddleware))
auth.GET("/profile", GetProfile).Middleware(web.Timeout(2 * time.Second)).Name("user.profile")
auth.POST("/login", Login).Without("auth").Name("user.login")
```

- 未带 `Authorization` 访问 `/api/v1/user/profile` 返回 `{"code":40100,"msg":"未登录","data":null}`；
- 带任意 `Authorization` 头返回 `{"code":0,"msg":"success","data":{"user_id":1001}}`；
- `POST /api/v1/user/login` 跳过 `auth`，返回 `{"code":0,"msg":"success","data":{"token":"demo-token"}}`。

未匹配路由走 `Fallback`（默认返回 `40400` 封套）：

```go
r.Fallback(func(c *web.Context) (any, error) {
	return nil, web.NewBizError(40400, "接口不存在: "+c.Param("fallback"))
})
```

`GET /not-found` 返回 `{"code":40400,"msg":"接口不存在: not-found","data":null}`。参数约束失败（如 `/api/v1/users/abc`）直接返回默认 `40400`，不进入自定义 `Fallback`。

## 功能：HTTP 服务器与优雅停机

服务器配置也从 env 读取（`HTTP_HOST`/`HTTP_PORT`/超时等，完整键见 [docs/web.md](../web.md)）：

```go
srv := web.NewServer(r, cfg.Server)
if err := srv.Run(context.Background()); err != nil {
	logger.Error("服务启动失败", "err", err)
	return
}
```

`Run` 监听前自动调用 `r.Build()` 校验路由；收到 `SIGINT`/`SIGTERM` 后停止接收新请求并等待在途请求（默认等待 `HTTP_SHUTDOWN_TIMEOUT`）。测试可直接用 `httptest` 或 `srv.Serve(ctx, ln)`。详见 [docs/web.md](../web.md)。

## 常见问题

- **为什么响应 HTTP 状态都是 200？** 业务成功/失败通过封套 `code` 区分；例外是 CORS 预检、raw 路由与自行写响应的文件/流式端点。
- **校验失败返回什么？** `code=42200`，`msg` 按当前 locale 拼接所有字段错误；非法 JSON、空 body、类型错误返回 `code=40000`。
- **`ShouldBindJSON` 与 `BindAndValid` 怎么选？** 两者走同一套分类；`ShouldBindJSON` 需要控制器 `return nil, err`，`BindAndValid` 已写响应并返回 false。
- **CORS 默认开启吗？** 默认关闭（`CORS_ALLOWED_ORIGINS` 为空）；`*` 与 `CORS_ALLOW_CREDENTIALS=true` 不能同时使用。
- **`Without` 能排除普通中间件吗？** 不能；只排除通过 `UseNamed` 注册的命名中间件；未知名称会被忽略。
- **`*web.Context` 能放到 goroutine 里吗？** 不能；它复用 gin 的池化上下文，请求结束后不可继续使用。
- **超时后 Handler 会被强制终止吗？** 不会；Handler 必须尊重 `c.Request.Context()`，已写响应后超时只记日志不改写。

## 相关链接

- 设计文档：[docs/web.md](../web.md)、[docs/routing.md](../routing.md)、[docs/validation.md](../validation.md)、[docs/i18n.md](../i18n.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/http/](../../examples/http/)、[examples/http/main.go](../../examples/http/main.go)、[examples/http/.env.example](../../examples/http/.env.example)
- 手册：[用户开发者使用手册](README.md)、[routing.md](routing.md)、[validation.md](validation.md)
