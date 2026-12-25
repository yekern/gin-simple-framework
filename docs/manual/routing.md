# routing 使用手册

> 状态：已实现｜日期：2026-12-25
> 示例：`examples/routing/`
> 设计文档：[docs/routing.md](../routing.md)｜Web 封装：[docs/web.md](../web.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `routing.New(web.Config)` 创建路由引擎，按组组织前缀、名称前缀、中间件、约束与超时；
- 注册普通路由、资源路由（5 个 CRUD 动作）、`Match` 多方法路由与 `Handle` 原始 `http.Handler` 路由；
- 定义 `:param`/`*param` 参数约束、命名路由并用 `URL(name, params)` 生成地址；
- 给路由设置权限码（`.Code("users.view")`），由 `Routes()` 的 `RouteInfo.Code` 读取后交给业务权限中间件判定；
- 用 `UseNamed` + `Without` 排除个别路由的命名中间件；
- 统一处理 `40400`/`40500` 封套与全局/前缀 `Fallback`；
- 用 `Build()` 在启动前校验并注册到 gin，用 `Routes()` 输出路由元数据，或通过 `route:list` 命令查看；
- 用组级 `.Hidden()` 把整组及子组路由排除出 API 文档生成（路由仍正常服务）；
- 用 `.RequestOptional()` 声明可选 JSON 请求体、用 `.ResponseBinary()` 声明原始二进制响应文档（文件下载/导出）。

完整约束集合、Build 校验项与边界见 [docs/routing.md](../routing.md)，本页不重复维护契约。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 最小 `.env` 见 [`examples/routing/.env.example`](../../examples/routing/.env.example)（`APP_NAME` 与本地调试用 `APP_DEBUG`），其余配置按需覆盖。

```bash
cd examples/routing
cp .env.example .env
```

## 快速开始

```bash
cd examples/routing
cp .env.example .env
go build -o /tmp/gsf-routing-demo .
HTTP_PORT=18082 /tmp/gsf-routing-demo &
SERVER_PID=$!

curl -s "http://127.0.0.1:18082/api/v1/users/abc"
# 预期: {"code":40400,"msg":"资源不存在","data":null}

curl -s "http://127.0.0.1:18082/api/v1/ping"
# 预期: {"code":0,"msg":"success","data":{"pong":"ok"}}

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-routing-demo
```

## 功能：路由组、命名路由与 URL

组的前缀和名称前缀会累加到子路由：

```go
api := r.Group("/api/v1").Name("api.")
api.POST("/users", CreateUser).Name("users.store").Code("users.create").Timeout(2 * time.Second)
api.GET("/users/:id", GetUser).Where("id", routing.Number).Name("users.show").Code("users.view")

url, err := r.URL("api.users.show", map[string]string{"id": "42"})
// "/api/v1/users/42"
logger.Info("生成 URL", "name", "api.users.show", "url", url)
```

`URL` 对 `:param` 单段转义、`*param` 按 `/` 分段保留分隔符；未知名称或缺少必需参数返回 error，多余参数忽略。`URL` 可在 `Build` 前调用，Build 后结果一致。重复路由名会让 `Build` 返回错误。

权限码只设置与读取，不实现授权；业务中间件通过 `Routes()` 返回的 `RouteInfo.Code` 读取当前路由权限码并自行判定，完整语义见 [docs/routing.md](../routing.md)「路由权限码」。

示例启动日志会列出已注册路由：

```text
level=INFO msg=路由 methods=[GET] path=/api/v1/users/:id name=api.users.show code=users.view middleware=[]
level=INFO msg=生成 URL name=api.users.show url=/api/v1/users/42
```

## 功能：参数约束

约束在中间件链之后、业务 handler 之前执行；不匹配返回 `40400` 封套（HTTP 200），不执行 handler，也不进入自定义 `Fallback`：

```go
api.GET("/users/:id", GetUser).
	Where("id", routing.Number).
	Name("users.show")
```

预定义约束有 `Number`、`Alpha`、`AlphaNumeric`、`UUID`、`ULID`，也可以用 `routing.In(values...)` 与 `routing.Matches(expr)`；组级 `Where` 作用于该组内含对应参数的子路由，路由级 `Where` 覆盖同参数的组约束。请求 `/api/v1/users/abc` 返回：

```json
{"code":40400,"msg":"资源不存在","data":null}
```

`Where` 使用未在路由中声明的参数名、或 `Matches` 正则非法时，`Build()` 返回错误。

## 功能：资源路由

`Resource` 一次注册 5 个动作，自动拼接组前缀与名称前缀：

```go
api.Resource("articles", routing.Resource{
	Index:   ListArticles,  // GET    /articles       api.articles.index
	Store:   CreateArticle, // POST   /articles       api.articles.store
	Show:    GetArticle,    // GET    /articles/:id   api.articles.show
	Update:  UpdateArticle, // PUT/PATCH /articles/:id api.articles.update
	Destroy: DeleteArticle, // DELETE /articles/:id   api.articles.destroy
	// Parameter 默认 "id"；可改成 "article_id"
})
```

handler 为 nil 的动作跳过；空资源名或非法参数名在 `Build` 报错。示例中 `GET /api/v1/articles/1` 返回 `{"id":"1"}`（封套内）。

## 功能：Without 与鉴权组

把可排除的中间件用 `UseNamed` 注册，再在路由上用 `Without` 排除：

```go
auth := api.Group("/user").UseNamed("auth", web.WrapMiddleware(AuthMiddleware))
auth.GET("/profile", GetProfile).Name("user.profile")
auth.POST("/login", Login).Without("auth").Name("user.login")
```

- `GET /api/v1/user/profile` 未带 `Authorization` 返回 `code=40100`；带上任意 `Authorization` 头返回 `{"user_id":1001}`；
- `POST /api/v1/user/login` 跳过 `auth`，返回 `{"token":"demo-token"}`；
- 只排除继承链中的命名中间件；未命名中间件（`Use`/`Group(..., mw)`/路由 `.Middleware`）不能排除，未知名称忽略，空名/非法名/重名在 `Build` 报错。

## 功能：Fallback 与 404/405

未匹配路由默认返回 `40400` 封套；路径存在但方法不允许返回 `40500` 并带 `Allow` 响应头。可以注册全局或组前缀 fallback：

```go
r.Fallback(func(c *web.Context) (any, error) {
	return nil, web.NewBizError(40400, "接口不存在")
})
```

示例中 `GET /not-found` 返回 `{"code":40400,"msg":"接口不存在","data":null}`。组级 `Fallback` 按最长静态前缀匹配，执行该组继承的中间件链，剩余路径写入 `c.Param("fallback")`；fallback 前缀包含参数时 `Build` 报错。参数约束失败不走 fallback。

## 功能：Timeout、Match 与原始路由

- **Timeout**：路由 `.Timeout(2 * time.Second)` 或组 `.Timeout(d)`；路由设置覆盖最近祖先组；`d==0` 清除继承超时，`d<0` 在 `Build` 报错。超时且未写响应返回 `50400` 封套；Handler 需尊重 `c.Request.Context()`。
- **Match**：一次注册多个方法；方法空切片表示全部，重复与大小写不敏感去重：

  ```go
  api.Match([]string{http.MethodGet, http.MethodHead}, "/ping", func(c *web.Context) (any, error) {
  	return map[string]string{"pong": "ok"}, nil
  }).Name("ping")
  ```

  `GET /api/v1/ping` 返回 `{"code":0,"msg":"success","data":{"pong":"ok"}}`。

- **Handle 原始路由**：适合 metrics、webhook、pprof 等自行写响应的 `http.Handler`，不套 `{}` 封套：

  ```go
  api.Handle(http.MethodGet, "/metrics", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
  	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
  	_, _ = io.WriteString(w, "ok\n")
  }))
  ```

  `GET /api/v1/metrics` 返回纯文本 `ok`。

- **原生 gin 逃生口**：`r.Engine` 暴露底层 `*gin.Engine`（如 `r.Engine.Static`、`r.Engine.Handle`）；直接通过 `r.Engine` 注册的路由不进入命名路由/约束/`route:list`/`Without` 体系。

## 功能：Build 与 Routes

路由先收集到 `Engine`，`Build()` 时统一校验并注册回 gin：

```go
if err := r.Build(); err != nil {
	logger.Error("路由构建失败", "err", err)
	return
}
for _, ri := range r.Routes() {
	logger.Info("路由", "methods", ri.Methods, "path", ri.Path, "name", ri.Name, "code", ri.Code, "middleware", ri.Middleware)
}
```

- 重复方法+路径、重复路由名、非法约束、非法命名中间件、gin 参数冲突等在 `Build` 返回 error；
- `Build` 结果缓存，重复调用幂等；`Build` 后继续注册会被忽略并在下一次 `Build` 返回错误；
- `web.Server.Run`/`Serve` 会在监听前自动调用 `Build`；测试可显式 `r.Build()`；
- `r.Routes()` 返回注册顺序的路由元数据（Build 前后均可读），`route:list` 命令基于它输出。

## 功能：请求体与响应文档

```go
api.GET("/users/export", exportUsers).
	ResponseBinary("导出用户 CSV 文件", "text/csv") // 空串默认 application/octet-stream

api.POST("/users/search", searchUsers).
	RequestOptional(searchUsersRequest{}). // 可选 JSON 请求体
	Response("用户列表", listUsersResponse{})
```

- `.Request(model)` 必填 JSON 请求体；`.RequestOptional(model)` 可选（`RouteInfo.Docs.RequestOptional=true`）；`nil` 清除请求体；两者共用槽位，后调用覆盖；
- `.Response(description, body)` JSON 信封成功响应；`.ResponseBinary(description, mediaType)` 原始二进制响应（`RouteInfo.Docs.Response.MediaType`）；两者共用成功响应槽位，后调用覆盖（`.Response` 清除 `MediaType`）；
- 二进制端点 handler 直接写响应并返回 `(nil, nil)`；OpenAPI 生成语义见 [docs/apidoc.md](../apidoc.md)。

## 功能：组级文档隐藏

```go
internal := api.Group("/internal").Hidden()
internal.GET("/audit", auditLog) // 不进入 apidoc 生成的文档，运行时仍正常服务
```

`Hidden()` 返回派生组（原组不受影响，需在注册路由前调用），子组与子路由继承；`Routes()` 的 `RouteInfo.Docs.Hidden` 合并路由与祖先组的隐藏状态，`.Doc(RouteDocs{...})` 整体替换后仍隐藏。完整语义见 [docs/routing.md](../routing.md)。

## 常见问题

- **为什么 `/api/v1/users/abc` 的 HTTP 状态是 200 但说返回 404？** 框架统一用封套表达错误：HTTP 200、`code=40400`；路由未匹配与参数约束失败都如此。
- **405 与 404 怎么区分？** 路径存在但方法不允许是 `40500` 并带 `Allow`；路径不存在是 `40400`。
- **Fallback 为什么没有被约束失败触发？** 设计约定：约束失败按已匹配路由的 `40400` 处理，不进入自定义 Fallback。
- **`Handle` 路由为什么没有封套？** 它直接接收标准库 `http.Handler`，响应由 Handler 自己写；需要封套时用普通 `GET/POST/...`。
- **可以在 Build 后继续加路由吗？** 不支持；Build 后注册会被忽略并在下一次 Build 报错，请在启动阶段完成注册。
- **`Without` 为什么没生效？** 它只识别 `UseNamed` 注册的命名中间件；普通 `Use`/组中间件不可排除。
- **怎么使用原生 gin 的 `Static`/`Handle`？** 通过 `r.Engine.*` 访问；这些路由不参与命名路由与文档元数据。

## 相关链接

- 设计文档：[docs/routing.md](../routing.md)、[docs/web.md](../web.md)、[docs/console.md](../console.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/routing/](../../examples/routing/)、[examples/routing/main.go](../../examples/routing/main.go)、[examples/routing/.env.example](../../examples/routing/.env.example)
- 手册：[用户开发者使用手册](README.md)、[http.md](http.md)
