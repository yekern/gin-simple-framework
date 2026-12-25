# apidoc 使用手册

> 状态：已实现｜日期：2026-12-25
> 示例：`examples/apidoc/`
> 设计文档：[docs/apidoc.md](../apidoc.md)｜路由：[docs/routing.md](../routing.md)｜装配：[docs/app.md](../app.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 在路由链上声明文档元数据（摘要、说明、标签、Query/Request/RequestOptional/Response/ResponseBinary/错误码等），路由定义即文档唯一事实源；
- 通过反射 DTO 的 `json`/`query`/`form`/`binding`/`doc`/`example` tag 生成 JSON Schema；
- 生成 OpenAPI 3.0.3 JSON（成功响应默认使用 `{code,msg,data}` 封套，`.ResponseBinary` 声明的原始二进制响应除外；业务错误码写入 `x-error-codes`）；
- 运行时挂载 OpenAPI JSON 端点与 Scalar UI 页面；
- 多文档：在 `apidoc.Options.Docs` 声明多份文档（如管理后台与 C 端），每份独立标题/过滤/安全方案，运行时挂载 `/openapi/<slug>.json` 并在同一 `/docs` 页 Scalar 左上角切换；
- 用 `docs:generate` 命令把文档导出到 stdout 或文件（多文档支持 `--doc <slug>` 与 `--out <dir>` 目录导出）；在 `app` 装配中由 `Options.Modules.APIDoc` 自动挂载并注册命令；
- 按路径前缀排除或只生成指定前缀（`Options.IncludePrefixes`/`ExcludePrefixes`），或用组级 `.Hidden()` 整组排除出文档（路由仍正常服务）。

完整 Schema 规则、operationId 与配置校验见 [docs/apidoc.md](../apidoc.md)，本页不重复维护默认值表。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 最小 `.env` 见 [`examples/apidoc/.env.example`](../../examples/apidoc/.env.example)（HTTP 服务 + API 文档配置）；Scalar JS 默认从固定版本 CDN 加载，离线环境可通过 `API_DOCS_SCALAR_JS_URL` 改为站内路径，键说明见 [docs/apidoc.md](../apidoc.md)。

```bash
cd examples/apidoc
cp .env.example .env
```

## 快速开始

启动示例服务并验证文档端点：

```bash
cd examples/apidoc
cp .env.example .env
go build -o /tmp/gsf-apidoc-demo .
HTTP_PORT=18083 /tmp/gsf-apidoc-demo &
SERVER_PID=$!

curl -s "http://127.0.0.1:18083/openapi/admin.json" | head -n 5
# 预期前几行包含:
# {
#   "openapi": "3.0.3",
#   "info": {
#     "title": "管理后台 API",

curl -s "http://127.0.0.1:18083/openapi/app.json" | head -n 5
# 预期 info.title 为 "C 端 API"

curl -s -o /dev/null -w '%{http_code} %{content_type}\n' "http://127.0.0.1:18083/docs"
# 预期: 200 text/html; charset=utf-8（Scalar 左上角可在管理后台 API 与 C 端 API 间切换）

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-apidoc-demo
```

## 功能：在路由链上声明文档元数据

示例 [`examples/apidoc/main.go`](../../examples/apidoc/main.go) 直接在路由链上声明元数据：

```go
api := r.Name("api.").Group("/api/v1")

api.GET("/users", listUsers).
	Name("users.index").
	Summary("用户列表").
	Description("分页返回用户列表，可按名称搜索").
	Tags("users").
	Query(listUsersQuery{}).
	Response("用户列表", listUsersResponse{}).
	Error(42200, "参数校验失败")

api.POST("/users", createUser).
	Name("users.store").
	Summary("创建用户").
	Tags("users").
	Request(createUserRequest{}).
	Response("创建成功", userResponse{}).
	Error(40000, "请求参数格式错误").
	Error(42200, "参数校验失败")
```

请求/响应 DTO 用字段 tag 描述：

```go
type createUserRequest struct {
	Name  string `json:"name" binding:"required,min=2,max=50" doc:"用户名" example:"Alice"`
	Email string `json:"email" binding:"required,email" doc:"邮箱" example:"alice@example.com"`
	Age   *int   `json:"age,omitempty" binding:"gte=0,lte=150" doc:"年龄" example:"28"`
}
```

- Query 参数字段名优先级 `query` > `form` > `json` > Go 字段名；`binding:"required"` 决定 required，`min/max/len/gte/lte/gt/lt/oneof/email/url/uuid` 等映射到 schema 约束；
- 其它链式文档方法：`.Deprecated()`、`.Hidden()`、`.Security(name)`、`.SecurityOptional(name)`、`.Doc(routing.RouteDocs{...})`；安全方案需在 `apidoc.Options.SecuritySchemes`（多文档在所属 `Doc.SecuritySchemes`）定义；
- `.Hidden()`、`Handle` 原始路由与 ANY 路由不会出现在生成的文档中；成功响应默认使用统一封套 schema（`.ResponseBinary` 声明的原始二进制响应除外），失败用 `ErrorEnvelope` 组件，业务错误码写入 `x-error-codes`。

## 功能：二进制响应与可选请求体

导出/下载端点用 `.ResponseBinary` 声明原始流响应；可选 JSON 请求体（如忽略请求体的 logout）用 `.RequestOptional`：

```go
type searchUsersRequest struct {
	Keyword string `json:"keyword" doc:"可选关键字，不传则返回全部"`
}

api.GET("/users/export", exportUsers).
	Summary("导出用户").
	ResponseBinary("导出用户 CSV 文件", "text/csv") // mediaType 为空默认 application/octet-stream

api.POST("/users/search", searchUsers).
	Summary("搜索用户").
	RequestOptional(searchUsersRequest{}). // requestBody.required=false
	Response("用户列表", listUsersResponse{})
```

- `.ResponseBinary(description, mediaType)` 生成 `200` 的 `content[mediaType].schema = {"type":"string","format":"binary"}`，不套 JSON 信封，也不为 `Body` 生成 DTO schema；
- 导出/下载端点的 handler 直接写响应并返回 `(nil, nil)`（示例用 `c.Header` + `c.Data` 写 CSV）；`r.Handle` 注册的原始 `http.Handler` 路由仍会被文档整体跳过；
- `.RequestOptional(model)` 生成 `application/json` 且 `required:false`（JSON 中省略 `required`）；`.Request(model)` 仍为必填，并会清除可选标记；传 `nil` 清除请求体；
- `.Response`/`.ResponseBinary` 共用成功响应槽位，后调用覆盖前者（`.Response` 清除媒体类型）；`.Request`/`.RequestOptional` 同理；
- 完整语义与 `.Doc(RouteDocs{...})` 字段（`RequestOptional`、`Response.MediaType`）见 [docs/apidoc.md](../apidoc.md)「响应与封套」和 [docs/routing.md](../routing.md)「请求体与响应文档」。

## 功能：按分组或前缀过滤文档

单文档模式在 `apidoc.Options` 上配置过滤；多文档模式在每份 `apidoc.Doc` 上配置同名字段：

```go
docsOpts := apidoc.Options{
	Title:           "示例 API",
	Version:         "1.0.0",
	IncludePrefixes: []string{"/api/v1"},        // 白名单：只生成命中前缀的路由
	ExcludePrefixes: []string{"/api/v1/admin"},  // 排除：优先于 Include
}

internal := api.Group("/internal").Hidden() // 整组及子组不进入文档，路由仍正常服务
```

- 示例（多文档配置见下节）中 `GET /health` 未被任一份文档的 `IncludePrefixes` 命中、`GET /api/v1/admin/stats` 只进入管理后台文档（C 端 `ExcludePrefixes` 排除 `/api/v1/admin`）、`GET /api/v1/internal/jobs` 被组级 `Hidden()` 排除；这些路由运行时仍可访问；
- 前缀按路径段边界匹配：`/api/v1/admin` 不匹配 `/api/v1/administrator`；前缀只允许静态路径，含 `:`/`*` 会在生成时报错；
- `Mount` 与 `docs:generate` 共用 `apidoc.Options`，过滤规则同时生效；完整语义见 [docs/apidoc.md](../apidoc.md)「路由过滤」与 [docs/routing.md](../routing.md) 的组级 `Hidden()`。

## 功能：多文档（管理后台与 C 端）

`Options.Docs` 非空即进入多文档模式：同一路由表按每份 `Doc` 的过滤、信息与安全方案分别生成 OpenAPI，`/docs` 页面用 `sources` 在左上角切换：

```go
docsOpts := apidoc.Options{
	Docs: []apidoc.Doc{
		{
			Slug:            "admin",
			Title:           "管理后台 API",
			Version:         "1.0.0",
			IncludePrefixes: []string{"/api/v1/admin"},
			SecuritySchemes: map[string]apidoc.SecurityScheme{
				"bearerAuth": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
			},
		},
		{
			Slug:            "app",
			Title:           "C 端 API",
			Version:         "1.0.0",
			IncludePrefixes: []string{"/api/v1"},
			ExcludePrefixes: []string{"/api/v1/admin"},
			SecuritySchemes: map[string]apidoc.SecurityScheme{
				"bearerAuth": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
			},
		},
	},
}
```

- `Slug` 必填唯一且以小写字母开头（`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`）；`Title` 空默认 `Slug`、`Version` 空默认 `dev`；`Docs` 顺序即 Scalar 切换顺序，第一份为默认文档；单文档顶层字段与 `Docs` 混用会报错；
- spec 路径由 `API_DOCS_SPEC_PATH`（默认 `/openapi.json`）推导：去尾 `/`、去 `.json` 后追加 `/<slug>.json`，即 `/openapi/admin.json`、`/openapi/app.json`；与 `API_DOCS_PATH`（默认 `/docs`）冲突在 `Mount` 报错；
- 每份文档独立 info、过滤、安全方案与 operationId 命名空间；路由可重叠（公共接口可同时进入两份文档），空文档允许；安全方案需在所属 `Doc.SecuritySchemes` 定义；
- `/docs` 页面使用 `data-configuration` 的 `sources`，无需自定义 JS；`API_DOCS_UI=none` 只注册各份 spec；单文档模式仍使用 `<API_DOCS_SPEC_PATH>`（默认 `/openapi.json`）与 `data-url` 页面；
- 每份 spec 独立懒生成缓存；单份生成失败返回 500 并记录带 `doc=<slug>` 的 error 日志，不影响其他文档；完整语义见 [docs/apidoc.md](../apidoc.md)「多文档」。

## 功能：挂载运行时文档端点

以单文档为例（多文档传 `Options{Docs: ...}`，`Mount` 自动挂载每份 spec 与切换页）：

```go
docsCfg := apidoc.ConfigFromEnv(env) // API_DOCS_*
docsOpts := apidoc.Options{
	Title:       "示例 API",
	Version:     "1.0.0",
	Description: "gin-simple-framework apidoc 用法示例",
}
if err := apidoc.Mount(r, docsCfg, docsOpts); err != nil {
	return
}
```

- `GET <API_DOCS_SPEC_PATH>`（默认 `/openapi.json`）或每份文档推导出的 `GET <基路径>/<slug>.json`（默认 `/openapi/<slug>.json`）返回 `application/json; charset=utf-8` 的 OpenAPI 3.0.3 文档；
- `GET <API_DOCS_PATH>`（默认 `/docs`）在 `API_DOCS_UI=scalar`（默认）时返回 `text/html; charset=utf-8` 的 Scalar 页面；设为 `none` 只注册 JSON 端点；
- 两个端点注册为隐藏原始路由，不经过 `web.Wrap` 封套，也不出现在自身生成的文档中；`Mount` 之前已挂的全局中间件会对它们生效；
- 必须在 `Build()` 之前挂载；文档在首次请求时惰性生成并缓存，生成失败返回 500 并记录 error 日志。

`app` 装配方式：`app.Options.Modules.APIDoc != nil` 时由 `app.New` 读取 `API_DOCS_*`、在 `Routes` 之后自动挂载并注册 `docs:generate`；仅配置 `API_DOCS_*` 不会启用，启用后不要再手动注册同名命令。详见 [docs/apidoc.md](../apidoc.md) 与 [docs/app.md](../app.md)。

## 功能：docs:generate 导出

示例在命令行带 `docs:generate` 时注册并运行 `apidoc.Command`（`app` 装配下由框架自动注册）：

```go
if len(os.Args) > 1 && os.Args[1] == "docs:generate" {
	cli := console.New("apidoc-demo", "1.0.0", logger)
	if err := cli.Register(apidoc.Command(r, docsOpts)); err != nil {
		return
	}
	os.Exit(cli.Run(context.Background(), os.Args[1:]))
}
```

示例中的 `.env` 打开了 `APP_DEBUG=true`，gin 在 debug 模式会向 stdout 打印路由调试信息；生成脚本需要纯 JSON 时用环境变量关闭调试或写入文件：

```bash
cd examples/apidoc
cp .env.example .env

APP_DEBUG=false go run . docs:generate --doc admin | head -n 4
# 预期:
# {
#   "openapi": "3.0.3",
#   "info": {
#     "title": "管理后台 API",

go run . docs:generate --doc app --out /tmp/app.json
python3 -c "import json; d=json.load(open('/tmp/app.json')); print(d['openapi'], d['info']['title'])"
# 预期: 3.0.3 C 端 API

go run . docs:generate --out /tmp/openapi
ls /tmp/openapi
# 预期: admin.json app.json

rm -rf .env /tmp/app.json /tmp/openapi
```

`docs:generate` 单文档模式保持 `--out <file>`（自动创建父目录，默认写 stdout）；多文档模式用 `--doc <slug>` 选择单份（stdout 或 `--out <file>`），不带 `--doc` 时 `--out` 必须是目录并写出 `<slug>.json`（先全部生成再写，失败不产生部分文件）；`--format` 仍仅支持 `json`；执行前先调用 `r.Build()` 校验路由。

## 常见问题

- **`docs:generate` 的 stdout 混入了 GIN-debug 日志？** 示例 `.env` 的 `APP_DEBUG=true` 会让 gin 在 debug 模式打印路由信息；脚本中用 `APP_DEBUG=false` 或改用 `--out` 写入文件获取纯 JSON。
- **`/docs` 页面打不开或样式缺失？** Scalar 脚本默认从 CDN 加载；内网/离线环境把同一 pinned bundle 放到静态目录并配置 `API_DOCS_SCALAR_JS_URL` 为站内路径。
- **文档里出现 `Handle` 路由或文档端点自己吗？** 不会；原始 `Handle`、`.Hidden()`、ANY 路由与文档端点本身都会被跳过。
- **为什么某组/某前缀的接口没出现在文档里？** 检查 `apidoc.Options`（或每份 `apidoc.Doc`）的 `IncludePrefixes`/`ExcludePrefixes` 与路由/组上的 `.Hidden()`；被过滤的路由仍正常提供 HTTP 服务。
- **多文档如何切换和导出？** 运行时访问 `API_DOCS_PATH`（默认 `/docs`），Scalar 左上角下拉框按 `Docs` 顺序列出各文档；导出用 `docs:generate --doc <slug>`，或不带 `--doc` 时 `docs:generate --out <dir>` 写 `<slug>.json`。
- **只配置了 `API_DOCS_*` 为什么没有生效？** 在 `app` 装配中必须显式启用 `Options.Modules.APIDoc`；单独使用 `apidoc.Mount` 时由业务自己挂载。
- **启用 `Modules.APIDoc` 后重复注册命令启动失败？** 该模式已自动注册 `docs:generate`，不要再通过 `Options.Commands` 手动注册。
- **自定义 `binding` 规则会生成到文档吗？** 未列出的规则（包括 `mobile`/`id_card` 与业务自定义规则）会被忽略且不报错；不支持的 Go 类型会让生成返回错误。
- **为什么生成的响应没有 4xx/5xx？** 当前框架所有业务响应都是 HTTP 200 封套；业务错误码在 `x-error-codes` 中声明，失败封套为 `ErrorEnvelope`。

## 相关链接

- 设计文档：[docs/apidoc.md](../apidoc.md)、[docs/routing.md](../routing.md)、[docs/app.md](../app.md)、[docs/console.md](../console.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/apidoc/](../../examples/apidoc/)、[examples/apidoc/main.go](../../examples/apidoc/main.go)、[examples/apidoc/.env.example](../../examples/apidoc/.env.example)
- 手册：[用户开发者使用手册](README.md)、[routing.md](routing.md)、[http.md](http.md)
