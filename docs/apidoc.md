# apidoc 设计（OpenAPI 3.0 文档 + Scalar UI）

> 状态：已实现｜日期：2026-12-25
> 多文档（见下文「多文档」）已按默认决策实现（阶段 41，T206–T209，2026-12-25）；单文档（`Options.Docs` 为空）行为保持不变
> 用法示例：`examples/apidoc/main.go`、`examples/apidoc/.env.example`
> 包路径：`github.com/yekern/gin-simple-framework/apidoc`；路由元数据在 `routing`；CLI 命令由 `apidoc.Command` 提供（不进入 `console/commands`；`app.Options.Modules.APIDoc` 非 nil 时由 `app` 自动注册）
> 第三方依赖：无（仅标准库）；文档 UI 使用固定版本 Scalar standalone bundle（默认 CDN，可配站内路径）
> 模块装配：`app.Options.Modules.APIDoc` 非 nil 时进入 `app` 装配（`App.APIDoc` 非 nil）：`app.New` 读取 `API_DOCS_*`（缺失取默认）、在 `opts.Routes` 之后调用 `apidoc.Mount(r, cfg, opts)` 并自动注册 `docs:generate`；文档信息/安全方案经同一 `*apidoc.Options` 传入。未启用时不读取、不挂载、不注册命令（仅配置 `API_DOCS_*` 不会启用）；非 `app` 项目或需自定义挂载位置时仍可手动 `apidoc.Mount` + `apidoc.Command`。示例见 `examples/apidoc/`。
> 关联文档：[routing.md](routing.md)、[web.md](web.md)、[validation.md](validation.md)、[console.md](console.md)、[app.md](app.md)、[configuration.md](configuration.md)

## 一句话

`apidoc` 是**可选的 OpenAPI 3.0.3 文档包**：路由链上的文档元数据（`routing.Route` 的 `.Summary/.Tags/.Query/.Request/.RequestOptional/.Response/.ResponseBinary/.Error/...`）是唯一事实源，DTO struct 通过反射生成 JSON Schema（复用 `json`/`query`/`form`/`binding`/`doc`/`example` tag），输出标准 OpenAPI 3.0.3 JSON；支持单文档与多文档（`Options.Docs`，多份 spec + Scalar 左上角切换，见「多文档」）；运行时可选挂载 `/openapi.json` 与 Scalar UI `/docs`（多文档时挂载 `/openapi/<slug>.json` 与带 `sources` 切换的 `/docs`），CLI 用 `docs:generate` 导出文件；`app.Options.Modules.APIDoc` 非 nil 时由 `app` 装配（读取 `API_DOCS_*`、挂载端点并注册命令）。不解析注释注解、不引入第三方 OpenAPI 库、不支持 YAML。

## 怎么用

### 1. 在路由链上声明文档元数据

```go
type listUsersQuery struct {
    Page   int    `query:"page" binding:"min=1" doc:"页码，从 1 开始" example:"1"`
    Limit  int    `query:"limit" binding:"min=1,max=100" doc:"每页条数" example:"20"`
    Search string `query:"q" binding:"max=50" doc:"按名称搜索"`
}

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

| 方法 | 作用 | 备注 |
|---|---|---|
| `.Summary(s)` / `.Description(s)` | operation 摘要/详细说明 | |
| `.Tags(tags...)` | OpenAPI tags | 可多次调用（追加）；去空白、忽略空串并按首次出现去重；未设置默认 `default` |
| `.Deprecated()` | 标记接口废弃 | JSON `deprecated:true` |
| `.Hidden()` | 从文档排除 | 与 `Raw` 路由、ANY 路由一起被生成器跳过；也可在组上 `.Hidden()` 整组排除 |
| `.Query(model)` | query 参数模型（struct 零值） | 字段名 `query` > `form` > `json` > Go 字段名；`binding` 推导 required 与约束；`nil` 清除 query 元数据 |
| `.Request(model)` | JSON 请求体模型（struct 零值） | 生成 `application/json`，`required:true`；`nil` 清除请求体元数据；与 `.RequestOptional` 共用槽位，调用后取消可选标记 |
| `.RequestOptional(model)` | 可选 JSON 请求体模型（struct 零值） | 生成 `application/json`，`required:false`（JSON 中省略 `required`）；`nil` 清除请求体元数据与可选标记 |
| `.Response(description, body)` | JSON 信封成功响应文档 | `body` 为响应 `data` 的 DTO 零值；`body` 为 nil 时 `data` 为通用空 schema；多次调用后者覆盖（仅一个 200 成功响应）；会清除同槽位的二进制媒体类型 |
| `.ResponseBinary(description, mediaType)` | 原始二进制/文件成功响应文档 | 生成 `200` 响应，`content[mediaType].schema` 为 `{"type":"string","format":"binary"}`（无 JSON 信封）；`mediaType` 去空白，空串默认 `application/octet-stream`；与 `.Response` 共用成功响应槽位，后调用覆盖前者；description 为空时默认 `"OK"` |
| `.Error(code, description)` | 业务错误码说明 | 可多次调用；生成 `x-error-codes: [{"code":40000,"description":"..."}]`，`description` 去空白、为空时省略；`code` 必须为正整数 |
| `.Security(name)` | 要求安全方案 | 生成 `security: [{"<name>": []}]`；`name` 必须在 `apidoc.Options.SecuritySchemes` 中定义 |
| `.SecurityOptional(name)` | 可选安全方案 | 生成 `security: [{"<name>": []}, {}]`（允许匿名）；与 `.Security` 共用同一槽位，同一路由多次调用最后一次生效 |
| `.Doc(routing.RouteDocs{...})` | 批量设置文档元数据 | 整体替换此前设置的文档元数据（slice/`Response` 拷贝） |

`routing` 只定义与 OpenAPI 无关的数据结构 `RouteDocs`/`RouteResponseDoc`/`RouteErrorDoc`（不 import `apidoc`）；`RouteInfo` 增加 `Raw bool` 与 `Docs RouteDocs`。生成器读取 `Engine.Routes()`。

### 2. 在 `app` 装配中启用（Options.Modules.APIDoc）

`app.Options.Modules.APIDoc` 非 nil 即启用 apidoc：`app.New` 读取 `API_DOCS_*`（缺失键取默认值；非空非法值在 `env.Err()` 启动报错），在 `opts.Routes(r, a)` 之后自动挂载文档端点（全局中间件已生效）并注册 `docs:generate`，`App.APIDoc` 指向解析后的 `Config`。`Modules.APIDoc == nil` 时不读取、不挂载、不注册命令（残留 `API_DOCS_*` 键被忽略），`App.APIDoc` 为 nil。

```go
os.Exit(app.Run(ctx, os.Args[1:], app.Options{
    Routes: func(r *routing.Engine, a *app.App) error {
        // 业务路由与链式文档元数据
        return nil
    },
    Modules: app.Modules{
        // 非 nil 即启用；&apidoc.Options{} 使用默认文档配置
        APIDoc: &apidoc.Options{
            Title:   "My API",
            Version: "1.0.0",
            SecuritySchemes: map[string]apidoc.SecurityScheme{ /* ... */ },
        },
    },
}))
```

- 启用后不要再在 `Options.Commands` 手动注册 `apidoc.Command`（同名命令 `docs:generate` 重复注册会启动失败）。
- `API_DOCS_*` 键本身不启用 apidoc：不设置 `Modules.APIDoc` 时即使配置了 `API_DOCS_*` 也不会挂载或注册命令。
- 需要自定义挂载位置/中间件时保持 `Modules.APIDoc == nil`，改用下面的手动挂载。

### 3. 手动挂载运行时端点（可选，非 app 项目或自定义装配）

```go
docsCfg := apidoc.ConfigFromEnv(env) // API_DOCS_PATH / API_DOCS_SPEC_PATH / API_DOCS_UI / API_DOCS_SCALAR_JS_URL
...
if err := apidoc.Mount(r, docsCfg, apidoc.Options{
    Title:       "示例 API",
    Version:     "1.0.0",
    Description: "gin-simple-framework apidoc 用法示例",
}); err != nil {
    return err
}
```

- `GET <API_DOCS_SPEC_PATH>`（默认 `/openapi.json`）：OpenAPI 3.0.3 JSON（`application/json; charset=utf-8`）。
- `GET <API_DOCS_PATH>`（默认 `/docs`）：Scalar 页面（`text/html; charset=utf-8`），仅 `API_DOCS_UI=scalar` 时注册。
- 两个端点注册为**隐藏原始路由**（`r.Handle(...).Hidden()`）：直接写 HTTP 响应（不经过 `web.Wrap` 的 `{code,msg,data}` 封套）；路由按注册时已生效的全局/组中间件执行（若在 `Mount` 前挂了认证/会话，文档端点同样受其约束；`Mount` 不返回路由句柄，需要放行时改由中间件自身规则或挂载方式控制）；原始路由与隐藏路由都不会出现在自身生成的文档中。
- 必须在 `Build()` 之前挂载；文档在首次请求时惰性生成并缓存（首次请求发生在 Build 之后，因此包含全部 Build 前注册的路由），生成失败记录 error 日志并返回 HTTP 500 纯文本（不泄漏内部细节）。
- Scalar 页面标题使用解析后的 `Options.Title`（空则 `API`），与文档 `info.title` 一致。
- `Mount` 不检查 `APP_ENV`：是否在生产暴露由业务决定（`app` 装配仅在设置 `Modules.APIDoc` 时挂载，生产可不设置或用手动挂载加中间件保护）。

### 4. 路由过滤（IncludePrefixes / ExcludePrefixes、组级 Hidden）

```go
docsOpts := apidoc.Options{
    Title:           "示例 API",
    Version:         "1.0.0",
    IncludePrefixes: []string{"/api/v1"},        // 只生成命中前缀的路由
    ExcludePrefixes: []string{"/api/v1/admin"},  // 再排除命中的路由（优先于 Include）
}

internal := api.Group("/internal").Hidden() // 整组及子组不进入文档，运行时路由正常服务
```

- 过滤配置写在 `apidoc.Options`（代码配置，不读环境变量；经 `Options.Modules.APIDoc` 传入后对运行时 `Mount` 与 CLI `docs:generate` 同时生效）。
- 前缀规范化：去首尾空白、自动补齐前导 `/`、去尾部 `/`；空项忽略；`/` 匹配全部；含 `:` 或 `*` 的前缀在 `Generate` 返回错误（只允许静态路径）。
- 匹配按路径段边界且大小写敏感：`/api/v1/admin` 匹配 `/api/v1/admin` 与 `/api/v1/admin/stats`，不匹配 `/api/v1/administrator`。
- `IncludePrefixes` 非空时只保留命中至少一个前缀的路由；`ExcludePrefixes` 最后排除（Exclude 优先）；两者都为空或只含空项时不过滤。
- 过滤在 operationId 预留与 DTO/元数据校验之前执行：被排除的路由不占 operationId，也不因其非法 Query/Request 元数据让生成失败；且不会进入 tags/schemas。
- 组级 `RouterGroup.Hidden()` / `Engine.Hidden()` 返回派生组（不修改原组，需在注册路由前调用），作用于该组及所有子组/路由；通过 `RouteInfo.Docs.Hidden` 暴露，`.Doc(RouteDocs{...})` 整体替换文档元数据后仍保持隐藏；运行时路由与服务不受影响。
- 不支持按“分组身份”筛选（同一路径前缀下不同分组分别排除）；按分组排除请给组加 `Hidden()`，按前缀筛选用 `IncludePrefixes`/`ExcludePrefixes`。

### 5. CLI 导出（可选）

```go
// Modules.APIDoc 非 nil 的 app 装配会自动注册，无需再手动添加；
// 非 app 装配或未启用 Modules.APIDoc 时手动注册：
Commands: func(a *app.App) []console.Command {
    return []console.Command{
        apidoc.Command(a.Engine, apidoc.Options{
            Title:   a.Config.Name + " API",
            Version: opts.Version,
        }),
    }
},
```

```bash
./app docs:generate --out docs/openapi.json   # 写入文件（自动创建父目录）
./app docs:generate                           # 输出到 stdout
./app docs:generate --format yaml             # 报错：仅支持 json
```

`apidoc.Command` 返回名为 `docs:generate` 的 `console.Command`；执行时先调用 `engine.Build()` 校验路由，再用与运行时相同的 `Generate` + `MarshalJSON`。

完整示例见 `examples/apidoc/main.go`、`examples/apidoc/.env.example`。

## 多文档

> 状态：已实现｜日期：2026-12-25
> 确认与实现：2026-12-25 按默认决策确认 Q-12～Q-17，并按 [`tasks.md`](tasks.md) 阶段 41（T206–T209）实现完成。

### 背景与问题

一个应用常同时提供多个 API 面：如管理后台 `/api/admin` 与 C 端 `/api/app`。当前 `apidoc` 只能产出一份文档：

- `apidoc.Options` 只有一组 `Title/Version/IncludePrefixes/ExcludePrefixes/SecuritySchemes`，`Generate` 一次只返回一个 `*Document`；
- `Mount` 只注册一个 `Config.SpecPath` 与一个引用它的 Scalar 页面（`data-url`）；
- `docs:generate` 只导出一份 JSON。

把两个 API 面放进同一份 OpenAPI，调用方会看到无关接口，版本、安全方案与 `operationId` 命名空间也被迫共享；按 API 面拆成两个服务又违背单二进制部署模型。路由侧过滤能力（`IncludePrefixes`/`ExcludePrefixes`、组级 `Hidden()`）已经具备，缺的是多文档声明、多份 spec 端点、Scalar 切换页与 CLI 多文件导出。

### Scalar 多文档能力（已核实）

固定版本 `@scalar/api-reference@1.88.2` 的 standalone bundle 已内置多文档：配置 `sources: [{url, title, slug, default?}]` 后在页面左上角渲染文档切换下拉框；HTML 集成读取 `<script id="api-reference" data-configuration="...">` 中的 JSON，与现有 `data-url` 并列支持。因此无需升级 bundle、无需自定义 JS：

```html
<script id="api-reference" data-configuration='{"sources":[
  {"url":"/openapi/admin.json","title":"管理后台 API","slug":"admin"},
  {"url":"/openapi/app.json","title":"C 端 API","slug":"app"}
]}'></script>
```

### 方案对比

| 方案 | 做法 | 结论 |
|---|---|---|
| A. 多份 spec + 单个 Scalar 页（`sources`） | `Options.Docs` 声明每份文档及其过滤/信息/安全方案；每份生成独立 spec，同一 `/docs` 页面用 `sources` 列出全部文档 | **采用**：一个入口完成切换；复用现有 `Generate`、路由过滤与隐藏原始路由机制 |
| B. 每个 API 面各 `Mount` 一次 | 每份文档独立 spec 与独立 Scalar 页 | 不采用：没有统一入口，CLI 与配置需要重复多份 |
| C. 单份 spec 用 tag 区分 | 仍生成一份文件 | 不采用：不满足“两份文档”，版本/安全方案/导出仍耦合 |

### 设计

#### 类型与用法

```go
type Options struct {
    // 单文档模式（Docs 为空时生效，字段与现有完全一致）
    Title           string
    Version         string
    Description     string
    BaseURL         string
    IncludePrefixes []string
    ExcludePrefixes []string
    SecuritySchemes map[string]SecurityScheme
    // 多文档模式：非空时启用，以上单文档字段必须全部为零值
    Docs            []Doc
}

type Doc struct {
    Slug            string                    // 必填、唯一；^[a-z][a-z0-9]*(-[a-z0-9]+)*$；用于 spec 路径、Scalar slug、CLI --doc
    Title           string                    // 空默认 Slug（下拉框可区分）
    Version         string                    // 空默认 dev
    Description     string
    BaseURL         string
    IncludePrefixes []string                  // 与单文档相同的过滤语义
    ExcludePrefixes []string
    SecuritySchemes map[string]SecurityScheme
}
```

```go
Modules: app.Modules{
    APIDoc: &apidoc.Options{
        Docs: []apidoc.Doc{
            {
                Slug: "admin", Title: "管理后台 API", Version: "1.0.0",
                IncludePrefixes: []string{"/api/admin"},
                SecuritySchemes: map[string]apidoc.SecurityScheme{
                    "bearerAuth": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
                },
            },
            {
                Slug: "app", Title: "C 端 API", Version: "1.0.0",
                IncludePrefixes: []string{"/api/app"},
                SecuritySchemes: map[string]apidoc.SecurityScheme{
                    "bearerAuth": {Type: "http", Scheme: "bearer", BearerFormat: "JWT"},
                },
            },
        },
    },
},
```

- 每份文档独立生成：`info`、`servers`、`IncludePrefixes`/`ExcludePrefixes`、`SecuritySchemes`、tags/schemas、`operationId` 命名空间互不共享；安全方案必须在所属 `Doc.SecuritySchemes` 中定义。
- 文档间路由可以重叠（如公共登录接口同时出现在两份文档中），`operationId` 只要求文档内唯一；某份文档没有任何匹配路由时仍生成有效空文档（与单文档一致）。
- `apidoc.Options` 由 `openapi.Options` 的类型别名改为 `apidoc` 包自有 struct（字段不变 + 新增 `Docs`），`internal/openapi.Options` 保持单文档生成器配置；对外 `apidoc.Options{...}` 字面量写法不变。
- `Generate(routes, opts)` 只服务于单文档：`opts.Docs` 非空时返回错误；多文档由 `Mount`、`Command` 内部逐份调用同一生成逻辑。

#### 模式判定与校验

- `len(Options.Docs) == 0`：单文档模式，行为、路径与 Scalar 页面（`data-url`）与现有完全一致。
- `len(Options.Docs) > 0`：多文档模式（即使只有一项也按多文档处理，后续追加文档不会改变已有 spec 路径）。
- 多文档模式下 `Options` 的单文档字段（`Title/Version/Description/BaseURL/IncludePrefixes/ExcludePrefixes/SecuritySchemes`）任一非空值（非空字符串，或 `len>0` 的切片/map）报错，提示改到每份 `Doc` 中配置；不做顶层默认值合并。
- `Doc.Slug` 必填且唯一，必须以小写字母开头（避免纯数字 slug 在 Scalar `sources` 对象 key 排序中被打乱顺序），只含小写字母、数字、连字符，不能以连字符结尾或连续；空、非法、重复在 `Mount`/`Command` 启动时报错。
- `Doc.Title` 空取 `Slug`，`Doc.Version` 空取 `dev`；`Description` 去空白、`BaseURL` 去尾部 `/` 与单文档一致。
- 不新增环境变量：`API_DOCS_*` 四键仍由 `Config` 管理；路径冲突校验（见下）在 `Mount` 时执行。

#### spec 路径推导

多文档模式下每份文档的 spec 路径由解析后的 `Config.SpecPath`（`API_DOCS_SPEC_PATH`，默认 `/openapi.json`）推导：去尾部 `/`、去小写 `.json` 后缀，再追加 `/<slug>.json`：

| `API_DOCS_SPEC_PATH` | `slug` | spec 路径 |
|---|---|---|
| `/openapi.json` | `admin` | `/openapi/admin.json` |
| `/openapi/` | `admin` | `/openapi/admin.json` |
| `/docs/openapi.json` | `app` | `/docs/openapi/app.json` |
| `/` | `admin` | `/admin.json` |

- 不提供每文档路径覆盖；需要改变根路径时改 `API_DOCS_SPEC_PATH`。
- 每份推导出的 spec 路径必须与 `Config.Path`（`API_DOCS_PATH`，默认 `/docs`）不同、且文档间互不相同；冲突在 `Mount` 报错（`ConfigFromEnv`/`resolveConfig` 的 `Path != SpecPath` 校验保持不变）。

#### 运行时挂载与 Scalar 切换

- `Mount` 在多文档模式为每份文档注册一个隐藏原始 GET 路由（各自的 spec 路径）；每份独立 `sync.Once` 懒生成与缓存，生成失败只让该 spec 返回 500 纯文本并在 error 日志中带 `component=apidoc` 与 `doc=<slug>`，不影响其他文档。
- `UI=scalar` 时在 `Config.Path` 只注册一个 Scalar 页面：使用 `data-configuration` 输出 `{"sources":[{"url":"<spec 路径>","title":"<解析后 Title>","slug":"<Slug>"}, ...]}`，顺序与 `Docs` 一致，第一份为 Scalar 默认文档；页面 `<title>` 使用 `API Documentation`（`data-configuration` 是 JSON 属性，无法提供 JS 函数 `setPageTitle`，标签标题在会话内保持该值）。
- `UI=none` 时只注册全部文档的 spec 路由，不注册 UI。
- 隐藏原始路由、`Mount` 前已生效的全局/组中间件继承、`Build` 前挂载、文档端点不出现在任何自身 spec 中的约定全部不变。
- 单文档模式仍使用 `data-url` 与解析后的 `Options.Title`（空则 `API`）。

新增公开渲染函数（`ScalarHTML` 签名不变）：

```go
type ScalarSource struct {
    URL   string // 必填
    Title string
    Slug  string
}

// ScalarSourcesHTML 用 data-configuration 渲染多文档 Scalar 页面。
func ScalarSourcesHTML(sources []ScalarSource, scalarJSURL, title string) ([]byte, error)
```

- `sources` 为空或任一项 `URL` 为空报错；空 `title` 回退 `API Documentation`；空 `scalarJSURL` 报错（与 `ScalarHTML` 一致）。
- JSON 经 `html/template` 在 HTML 属性上下文转义（标题含 `<`、`"`、`&` 不破坏页面与 JSON）；测试按浏览器解码属性值后做 JSON 解析，校验来源顺序与字段。
- 页面仍从 `API_DOCS_SCALAR_JS_URL` 加载固定版本 bundle，不引入自定义 JS。

#### CLI `docs:generate`

| 场景 | 行为 |
|---|---|
| 单文档模式 | 现有行为不变：默认写 stdout，`--out <file>` 写文件并自动建父目录；传 `--doc` 报错 |
| 多文档 + `--doc <slug>` | 生成指定文档：默认写 stdout，`--out <file>` 写文件；未知 slug 报错 |
| 多文档无 `--doc` | 必须提供 `--out <dir>`：每份文档写入 `<dir>/<slug>.json`（自动建目录）；缺 `--out` 报错 |
| `--format` | 仍只支持 `json`，其他值报错 |

- 不带 `--doc` 时先完成全部文档的生成与 JSON 编码再写文件：任一份生成失败不会留下部分输出文件。
- 执行前仍先调用 `engine.Build()`，错误透传。
- `app.Options.Modules.APIDoc` 传入多文档 `Options` 时由 `app` 自动挂载全部 spec 与切换页并注册同一个 `docs:generate`，`app` 无需新增字段或生产代码改动。

### 边界与不做（本节）

- 不做版本化 spec 管理（`/v1`、`/v2` 并存）；多文档按 API 面拆分，每份文档的 `info.version` 仍可各自设置。
- 不做每文档独立 Scalar UI 路径、独立主题/`customCss` 或自定义前端切换器。
- 不按 tag/分组身份自动发现文档：每份 `Doc` 仍用 `IncludePrefixes`/`ExcludePrefixes` + 组级 `Hidden()` 显式划分；不新增按分组标签/身份筛选。
- 不新增环境变量、不修改 scaffold 模板、不升级 Scalar bundle、不新增第三方依赖。
- 不提供每文档 spec 路径覆盖。

### 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 多文档选项与生成 | `Docs` 为空保持单文档；非空即多文档；单文档字段与 `Docs` 混用报错；Slug 空/非法/重复报错；Title 默认 Slug、Version 默认 `dev`；每份文档独立过滤、info、安全方案与 operationId；重叠路由允许；空文档有效；`Generate` 遇到 `Docs` 报错 | `go test -count=1 -v ./apidoc -run '^(TestMultiDocOptions\|TestMultiDocGenerate)$'` |
| 多文档挂载与 Scalar 切换 | 按规则推导并注册每份 spec；各 spec 返回对应文档且不出现在自身 spec；同一 `/docs` 输出 `data-configuration` 的 `sources`（顺序、title、slug、url）；`UI=none` 只注册 spec；`Config.Path` 与推导路径冲突在 `Mount` 报错；单份生成失败只影响该 spec 并记录带 `doc` 的 error 日志；中间件继承与懒缓存不变；`ScalarHTML` 行为不变 | `go test -count=1 -v ./apidoc -run '^(TestScalarSourcesHTML\|TestMultiDocMount)$'` |
| 多文档 CLI 与 app 装配 | `--doc` 选择单份（stdout/文件）；无 `--doc` 时 `--out` 为目录写 `<slug>.json`；缺 `--out`、未知 slug、单文档传 `--doc` 报错；生成失败不产生部分文件；`Modules.APIDoc` 多文档选项挂载全部 spec 与切换页并注册 `docs:generate` | `go test -count=1 -v ./apidoc -run '^TestDocsGenerate'`；`go test -count=1 -v ./app -run '^TestAPIDocAssembly$'` |
| 示例构建 | `examples/apidoc` 演示管理后台与 C 端两份文档及切换页，可编译 | `go build -o /dev/null ./examples/apidoc` |

实现验收（2026-12-25）：上述测试（含单文档回归）与示例构建实际运行全部通过，详见 CHANGELOG 1.34.0。

### 多文档默认决策（已确认）

| ID | 默认决策 |
|---|---|
| Q-12 | 多文档 API 形状：`Options.Docs []Doc`（`Doc` 扁平字段）；`len(Docs)==0` 为单文档、非空即多文档；单文档顶层字段与 `Docs` 混用报错；`apidoc.Options` 改为包自有 struct（对外字面量不变） |
| Q-13 | 标识与顺序：`Slug` 必填唯一且必须以小写字母开头（小写字母/数字/连字符；纯数字会被 Scalar 的对象 key 排序重排，必须拒绝）；`Title` 空默认 `Slug`、`Version` 空默认 `dev`；`Docs` 顺序即 Scalar 顺序与 CLI 顺序，第一份为默认文档；只有一份 `Doc` 也按多文档处理；允许空文档与文档间路由重叠 |
| Q-14 | spec 路径：由 `Config.SpecPath` 去尾部 `/`、去 `.json` 后缀后追加 `/<slug>.json`；不提供每文档覆盖；与 `Config.Path` 或彼此冲突在 `Mount` 报错；不新增环境变量 |
| Q-15 | Scalar：多文档使用 `data-configuration` 的 `sources`（`url`/`title`/`slug`），不升级 1.88.2、不写自定义 JS；页面 `<title>` 固定 `API Documentation`；新增 `ScalarSource` 与 `ScalarSourcesHTML`，`ScalarHTML` 与单文档 `data-url` 页面不变 |
| Q-16 | CLI：新增 `--doc <slug>`；多文档无 `--doc` 时 `--out` 视为目录写 `<slug>.json`；先全部生成再写；单文档行为不变；`--doc` 仅多文档有效；未知 slug/缺 `--out` 报错 |
| Q-17 | 运行时与错误：每份 spec 独立懒生成缓存；单份失败返回 500 并记带 `doc=<slug>` 的 error 日志，不影响其他文档；`UI=none` 注册全部 spec；`Generate` 对多文档 Options 报错；`app` 装配不新增字段/生产改动 |

## 配置（已确认）

`Config` 零值字段取默认值；`ConfigFromEnv` 读取下列 `API_DOCS_*` 键：空串按默认值（不记错），非空非法值记入 `env.Err()` 并回退默认值。四个键无论 `UI` 取值都校验（`UI=none` 也校验路径与 `SCALAR_JS_URL`）。在 `app` 装配中仅当 `Options.Modules.APIDoc != nil` 时调用 `ConfigFromEnv`（缺失键取默认值；仅配置 `API_DOCS_*` 不启用）。`Mount` 对直接构造的 `Config` 做同一套校验（空串/零值取默认，非空非法值返回含字段名的错误）。文档信息（Title/Version/Description/BaseURL/IncludePrefixes/ExcludePrefixes）与安全方案定义通过 `Options` 代码传入（`app` 装配经 `Options.Modules.APIDoc`），不读环境变量。`Logger` 为代码字段，不读环境变量，nil 用 `slog.Default()`（`app` 装配使用应用 logger）。

| 配置键 | 默认 | 说明 |
|---|---|---|
| `API_DOCS_PATH` | `/docs` | Scalar UI 路径；必须以 `/` 开头、不含空白、且不等于 `SPEC_PATH`（`UI=none` 时仍校验） |
| `API_DOCS_SPEC_PATH` | `/openapi.json` | OpenAPI JSON 路径；单文档模式为精确路径，多文档模式（`Docs` 非空）作为推导基路径（去尾 `/`、去 `.json` 后追加 `/<slug>.json`）；必须以 `/` 开头、不含空白 |
| `API_DOCS_UI` | `scalar` | `scalar` \| `none`；`none` 只注册 JSON 端点 |
| `API_DOCS_SCALAR_JS_URL` | 固定版本 CDN（见下） | Scalar standalone 脚本地址；解析后必须非空，且为站内路径（以 `/` 开头、非 `//`、不含 `\` 与空白）或绝对 `http(s)://` URL（host 非空）；`UI=none` 时仍校验 |

```go
const DefaultScalarJSURL = "https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.88.2/dist/browser/standalone.js"

type Config struct {
    Path        string        // API_DOCS_PATH，默认 /docs
    SpecPath    string        // API_DOCS_SPEC_PATH，默认 /openapi.json
    UI          string        // API_DOCS_UI，默认 scalar
    ScalarJSURL string        // API_DOCS_SCALAR_JS_URL，默认 DefaultScalarJSURL
    Logger      *slog.Logger  // 仅代码字段，不读环境变量；nil 用 slog.Default()；记录文档生成失败
}

func DefaultConfig() Config
func ConfigFromEnv(env *config.Env) Config
```

生产/内网可下载同一 pinned bundle 到生成的静态目录（如 `public/scalar/standalone.js`），把 `API_DOCS_SCALAR_JS_URL` 配成站内路径；框架不在仓库内嵌约 4.9MB JS。

## 类型与 API

```go
package apidoc

const OpenAPIVersion = "3.0.3"

type Options struct {
    Title           string                    // 默认 "API"（单文档模式）
    Version         string                    // 默认 "dev"
    Description     string
    BaseURL         string                    // 非空时生成 servers:[{url: BaseURL}]
    IncludePrefixes []string                  // 只生成命中这些静态路径前缀的路由；空=不限制
    ExcludePrefixes []string                  // 排除命中这些静态路径前缀的路由；优先于 IncludePrefixes
    SecuritySchemes map[string]SecurityScheme // 被 .Security/.SecurityOptional 引用的方案定义
    Docs            []Doc                     // 非空时为多文档模式；以上单文档字段必须为空
}

type Doc struct {
    Slug            string                    // 必填唯一；^[a-z][a-z0-9]*(-[a-z0-9]+)*$；用于 spec 路径、Scalar slug、CLI --doc
    Title           string                    // 默认 Slug
    Version         string                    // 默认 dev
    Description     string
    BaseURL         string
    IncludePrefixes []string
    ExcludePrefixes []string
    SecuritySchemes map[string]SecurityScheme
}

type ScalarSource struct {
    URL   string // 必填
    Title string
    Slug  string
}

type SecurityScheme struct {
    Type         string // http | apiKey
    Scheme       string // http：bearer | basic
    BearerFormat string // http bearer：如 JWT
    In           string // apiKey：header | query | cookie
    Name         string // apiKey：参数名
    Description  string
}

// OpenAPI 3.0.3 文档结构（与 axon 同：强类型 struct，字段顺序与键稳定）
type Document struct { /* openapi, info, servers, tags, paths, components */ }
type Info struct { /* title, version, description */ }
type Server struct { /* url, description */ }
type Tag struct { /* name, description */ }
type Operation struct { /* operationId, summary, description, tags, deprecated, parameters, requestBody, responses, security, x-error-codes */ }
type Parameter struct { /* name, in, description, required, schema */ }
type RequestBody struct { /* required, content */ }
type MediaType struct { /* schema */ }
type Response struct { /* description, content */ }
type Components struct { /* schemas, securitySchemes */ }

// Generate 从路由元数据生成单文档：Raw、Hidden 与方法为 "*"（ANY/Handle 空方法）的路由跳过；
// Options.Docs 非空（多文档）时返回错误，多文档由 Mount/Command 逐份生成。
func Generate(routes []routing.RouteInfo, opts Options) (*Document, error)

// MarshalJSON 输出带缩进、末尾换行的 JSON。
func MarshalJSON(doc *Document) ([]byte, error)

// Mount 校验 Config 并注册隐藏原始路由：单文档注册 Config.SpecPath 与 data-url 页面；
// 多文档为每份 Doc 注册推导 spec 路径与一个 data-configuration 切换页；nil 引擎返回错误。
func Mount(r *routing.Engine, cfg Config, opts Options) error

// Command 返回 docs:generate 命令（--out、--doc、--format json）；nil 引擎在运行时报错。
func Command(r *routing.Engine, opts Options) console.Command

// ScalarHTML 用 html/template 渲染单文档 Scalar 页面；JS URL 为空返回错误。
func ScalarHTML(specPath, scalarJSURL, title string) ([]byte, error)

// ScalarSourcesHTML 用 data-configuration 的 sources 渲染多文档 Scalar 页面
// （声明顺序第一份为默认）；空 sources/空 URL/空 JS URL 报错。
func ScalarSourcesHTML(sources []ScalarSource, scalarJSURL, title string) ([]byte, error)
```

路由元数据类型（`routing` 包）：

```go
type RouteDocs struct {
    Summary          string
    Description      string
    Tags             []string
    Deprecated       bool
    Hidden           bool
    Query            any
    Request          any
    RequestOptional  bool // Request 为可选 JSON 请求体；零值=false（必填）
    Response         *RouteResponseDoc
    ErrorCodes       []RouteErrorDoc
    Security         string
    SecurityOptional bool
}

type RouteResponseDoc struct {
    Description string
    Body        any
    MediaType   string // 非空时声明原始二进制响应（忽略 Body）；仅由 ResponseBinary 或 Doc 设置
}

type RouteErrorDoc struct {
    Code        int
    Description string
}

type RouteInfo struct {
    Methods    []string // 规范大写去重；ANY/Handle 空方法表示为 ["*"]
    Path       string   // Gin 风格完整路径，如 /api/v1/users/:id
    Name       string   // 完整路由名，可能为空
    Middleware []string // 最终生效的命名中间件名
    Raw        bool     // 通过 Handle 注册的原始 http.Handler 路由
    Docs       RouteDocs // 路由链文档元数据（slice 已拷贝）
}
```

## 响应与封套（适配当前框架）

当前 `web` 封套是：成功与失败都返回 **HTTP 200**，`{"code":0,"msg":"success","data":...}`，失败为 `{"code":<非0>,"msg":"...","data":null}`；业务错误码见 [web.md](web.md)（40000/41300/42200/50400/50000 与 `BizError` 自定义码）。因此文档不生成 4xx/5xx 状态响应，而是：

- 每个 operation 只有一个 `200` 响应；默认 `description: "OK"`，`schema` 为成功封套（`.ResponseBinary` 声明的二进制响应除外）：
  ```json
  {
    "type": "object",
    "properties": {
      "code": {"type": "integer", "enum": [0]},
      "msg": {"type": "string"},
      "data": {}
    },
    "required": ["code", "msg", "data"]
  }
  ```
  `.Response(desc, body)` 的 `body` 反射为 `data`；未声明 `body` 时 `data` 为 `{}`（任意类型）。
- `.ResponseBinary(desc, mediaType)` 生成原始二进制响应：`content` 只有 `mediaType` 一个键，`schema` 固定为 `{"type":"string","format":"binary"}`，不生成成功封套、也不为 `RouteResponseDoc.Body` 注册 DTO schema；`RouteResponseDoc.MediaType` 非空时优先于 `Body`。文件下载/导出等直接写响应的路由用 routing 方法注册（handler 返回 `(nil, nil)`）；`r.Handle` 原始路由仍整体跳过。
- 请求体：`.Request(model)` 生成 `required:true` 的 `application/json`；`.RequestOptional(model)` 生成 `required:false`（`required` 在 JSON 中省略）；`nil` 清除请求体；`.Request` 清除可选标记。也可通过 `.Doc(RouteDocs{Request: model, RequestOptional: true})` 批量设置。
- 失败封套固定为组件 `ErrorEnvelope`（始终注册到 `components.schemas`）：
  ```json
  {
    "type": "object",
    "properties": {
      "code": {"type": "integer", "description": "业务错误码，非 0"},
      "msg": {"type": "string"},
      "data": {"nullable": true, "description": "恒为 null"}
    },
    "required": ["code", "msg", "data"]
  }
  ```
- 业务错误码写在 operation 的扩展字段 `x-error-codes`（由 `.Error(code, description)` 按声明顺序生成；`description` 去空白，为空时省略该字段）；`code <= 0` 报错。
- 不内置分页/游标组件（当前框架没有统一分页封套）。

## Schema 推导（DTO 反射）

复用 axon `apidoc/internal/schema` 的字段收集/递归/重名消歧逻辑，唯一 tag 适配：校验规则读 **`binding`**（当前仓库 `validation` 约定），不读 `validate`。

| 类型/tag | OpenAPI schema |
|---|---|
| `string` / `bool` / int / uint / float | `type:string` / `boolean` / `integer`（int32/int64）/ `number`（float/double）；uint 带 `minimum:0` |
| `time.Time` / `[]byte` | `string` + `format:date-time` / `format:byte`（base64） |
| `encoding.TextMarshaler` | `string` |
| `json.RawMessage` / `jsontext.Value` | 任意 JSON（空 schema，不限定类型）；指针另加 `nullable:true`；DTO 的 `example` tag 按 JSON 解析（非法 JSON 时保留原字符串，数字按字面量保留，`null` 输出为 `example: null`）；query 参数保持原字符串示例 |
| `[]T` / `[N]T` / `map[string]T` | `array` + `items` / `object` + `additionalProperties` |
| 命名 struct | `$ref: #/components/schemas/<Type>`；递归/自引用安全终止；重名追加包名/序号；匿名 struct 内联 |
| 指针 | `nullable:true`（`$ref` 用 `allOf` 包裹） |
| `json:"-"` | 忽略字段 |
| 匿名嵌入 struct | 提升字段（按 encoding/json 规则消歧） |
| `doc:"..."` / `example:"..."` | `description` / `example` |
| `binding:"required"` | schema `required` 数组包含该字段 |
| `min`/`max`/`len` | string：minLength/maxLength；number：minimum/maximum；array：minItems/maxItems；object：minProperties/maxProperties |
| `gte`/`lte`/`gt`/`lt` | 数字边界或字符串长度边界（`gt`/`lt` 用 exclusiveMinimum/exclusiveMaximum） |
| `oneof="a b c"` | `enum`（按类型转换值） |
| `email` / `url` / `uuid` | `format: email` / `uri` / `uuid` |
| `alpha` / `alphanum` / `numeric` | 常用 pattern |

- Query 参数：反射 `.Query(model)` struct（或指向 struct 的指针）；字段名优先级 `query` > `form` > `json` > Go 字段名；`binding:"required"` 决定参数 required；非 struct 模型报错。
- 未列出的规则（含 `validation` 的 `mobile`/`id_card` 及业务自定义规则）忽略不报错。
- 不支持的 Go 类型（chan/func/complex 等）返回包含字段路径的错误；非字符串 key 的 map 报错；递归的命名 slice/array/map/pointer 类型（如 `type Tree []Tree`）返回包含类型名的 `recursive type` 错误，命名 struct 递归通过 `$ref` 安全终止。
- 未导出的匿名非 struct 字段按 `encoding/json` 规则跳过（仅提升未导出匿名 struct 类型的导出字段）。
- 标准组件名 `ErrorEnvelope` 保留；业务 DTO 同名时自动改名，不覆盖标准组件。

## 操作、路径与 ID

- **路径参数**：Gin 路径 `/users/:id`、`/files/*rest` 转为 `/users/{id}`、`/files/{rest}`，声明为 required 的 `string` path 参数（位于 query 参数之前）。
- **operationId**：
  - 单方法路由且 `.Name` 非空：`Name`；
  - 多方法路由（如 Resource update 的 `PUT`+`PATCH`）且 `.Name` 非空：`<Name>_<method>`（小写）；
  - 未命名：`<method>_<sanitizedPath>`（非字母数字转 `_`、去首尾 `_`、数字开头加 `_`），冲突时追加 `_2`、`_3`…；
  - 显式名称与已用 operationId 冲突报错；显式名称预留给未命名路由避让。
- **跳过规则**：`RouteInfo.Raw`、`Docs.Hidden`（含路由 `.Hidden()` 与组级 `Hidden()`）、`Methods` 为 `["*"]` 的路由不生成 operation；前缀过滤在更早阶段跳过；重复的 `method+path` 报错（仅对通过过滤的路由）。
- **tags**：`.Tags` 追加时去空白、忽略空串并按首次出现去重；收集所有使用到的 tag 排序写入 `document.tags`；operation 未声明时用 `["default"]`。
- **security**：`.Security(name)` 生成 `[{name: []}]`；`.SecurityOptional(name)` 生成 `[{name: []}, {}]`；引用的方案必须存在于 `Options.SecuritySchemes` 且定义合法（http 需 `Scheme`；apiKey 需 `In` 为 header/query/cookie 且 `Name` 非空），只输出被引用的方案。
- **默认值**：`Options.Title` 为空用 `"API"`（Scalar 页面标题同为该解析值）；`Version` 为空用 `"dev"`；`BaseURL` 去尾部 `/`；`Info.Description` 去空白；`IncludePrefixes`/`ExcludePrefixes` 为空或只含空项时不过滤。
- JSON 输出由强类型 struct + `encoding/json` 生成，map 键自动排序，稳定可复现；`MarshalJSON` 追加末尾换行。

## 实现来源（复用 axon-framework 评估）

参考实现：`/Users/maple/Code/axon-framework/apidoc/`、`docs/architecture/api-docs.md`、`bootstrap/internal/routerwire/apidocs.go`、`bootstrap/internal/cli/apidocs.go`。

| axon 部分 | 结论 | 本仓库适配 |
|---|---|---|
| `apidoc/internal/schema/schema.go` 反射器（类型映射、嵌入消歧、递归、重名、query 解析、`doc`/`example`、校验规则映射） | 基本可直接复用 | `validate` tag → `binding` tag；模块路径；其余逻辑与测试用例思路保留 |
| `apidoc/scalar.go` | 可直接复用 | 包名/错误前缀一致（`apidoc:`）；单文档 `data-url` 模板与转义行为不变；多文档新增 `ScalarSource`/`ScalarSourcesHTML`（`data-configuration` 的 `sources`） |
| `apidoc/internal/openapi/openapi.go` 的 OpenAPI 类型、JSON 序列化、path 转换、tags、operationId 冲突处理、`MarshalJSON` | 结构复用，生成逻辑需改写 | 输入改为 `routing.RouteInfo`（`Methods []string` 多方法、`Raw`/`Docs`）；删除 auth/guard/perm/CSRF 自动推导；响应改为当前 HTTP 200 封套 + `x-error-codes`（去掉 4xx/401/403 自动补全、`Pagination`/`CursorPagination`）；删除 `router.Auth*` 依赖 |
| `apidoc/apidoc.go` facade（Options、Generate、MarshalJSON） | 部分复用 | `Options` 改为包自有 struct 并增加 `SecuritySchemes`/`Docs`；`OpenAPIVersion` 保持 `3.0.3`；多文档编排在 `apidoc/multi.go` |
| axon `router.RouteDocs` 的 `Auth/AuthOptional/Guard/Perm/NoCSRF` 与 `RouteInfo.{Raw,Upgrade,Auth,...}` | 不直接复用 | 本仓库认证/CSRF 是手动中间件、无路由级 guard 概念；改为显式 `.Security/.SecurityOptional` + `Options.SecuritySchemes`；`RouteInfo` 只增 `Raw`/`Docs`；websocket 升级路由无 `Upgrade` 标记，需显式 `.Hidden()` |
| `bootstrap/internal/routerwire/apidocs.go`、`bootstrap/internal/cli/apidocs.go`、TOML `[api_docs]` | 不直接复用 | 改为 `apidoc.Mount` + `apidoc.Command`（`docs:generate`）+ `API_DOCS_*` env（cobra/zap/Application 启动链不适用）；不自动按 `APP_ENV` 拒绝 |
| `docs/architecture/api-docs.md`、`docs/manual/api-docs.md` | 参考 | 文档结构与示例流程参考，契约按本仓库封套与路由模型重写 |

无新增第三方依赖；`apidoc` 只依赖 `routing`、`config`、`console` 与标准库（内部 `internal/schema`、`internal/openapi` 不反向 import `apidoc`；`console` 不 import `apidoc`）。命令放在 `apidoc` 自身而非 `console/commands`，避免 `app` 通过 `console/commands` 传递依赖可选包。

## 文件布局

```text
routing/docs.go            // RouteDocs/RouteResponseDoc/RouteErrorDoc 与 Route 链式文档方法
routing/route.go           // Route 增加 docs 字段
routing/engine.go          // RouteInfo 增加 Raw/Docs；Routes() 返回拷贝
app/app.go / app/modules.go // Modules.APIDoc 非 nil 启用：读取 API_DOCS_*、自动 Mount 与 docs:generate、App.APIDoc
apidoc/
├── apidoc.go              // 常量、Options 类型、SecurityScheme、OpenAPI 类型别名、Generate、MarshalJSON
├── multi.go               // Doc 类型、多文档校验/解析（Slug/Title/默认值）、逐份生成
├── config.go              // Config、DefaultConfig、ConfigFromEnv、路径/UI/JS URL 校验、docSpecPath
├── mount.go               // Mount（单/多文档）、隐藏原始路由、每份 spec 懒生成缓存、错误日志/500
├── scalar.go              // ScalarHTML、ScalarSource、ScalarSourcesHTML
├── command.go             // Command(r, opts)：docs:generate（--out / --doc / --format；多文档目录导出）
├── internal/schema/schema.go     // DTO 反射 → JSON Schema
├── internal/openapi/openapi.go   // OpenAPI 结构、operation/response/security 生成、MarshalJSON
└── *_test.go
```

示例：`examples/apidoc/main.go`、`examples/apidoc/.env.example`。文档同步：实现阶段更新 [routing.md](routing.md)（`RouteInfo`/Route 链式方法）、[console.md](console.md)（`docs:generate`）、[configuration.md](configuration.md)（`API_DOCS_*`）与 [README.md](../docs/README.md) 索引。

## 边界与不做

- `app.Options.Modules.APIDoc` 非 nil 时进入 `app` 装配（`App.APIDoc` 非 nil，读取 `API_DOCS_*`、自动挂载端点并注册 `docs:generate`）；未启用时不自动挂载端点、不注册命令（仅配置 `API_DOCS_*` 不启用）；不修改 scaffold 模板（如需让新项目默认接入另立项）。
- 不解析注释注解（无 swag/go-swagger），不维护第二份路由定义；不做 YAML 输出（`--format` 仅 `json`）。
- 不自动推导认证/权限/CSRF（本仓库中间件不携带路由级元数据）；需要标注时显式 `.Security`/`.SecurityOptional` 并在 `Options.SecuritySchemes` 定义方案。
- 不生成 header/cookie 参数、多 content-type 请求体或文件上传 schema；query 只支持 struct 反射。
- 不内置 Scalar JS 资源（默认 pinned CDN；可配站内路径）；不提供静态 HTML 导出（`docs:generate` 只输出 JSON）。
- 不自动识别文件下载/流式/WebSocket 路由：文件下载/导出用 `.ResponseBinary(desc, mediaType)` 显式声明，其余不想生成的用 `.Hidden()`；`r.Handle` 原始路由自动跳过。
- 不做 `APP_ENV=production` 自动拒绝；生产环境是否暴露由业务控制。
- 不做版本化 spec 管理；按 API 面拆分见「多文档」；不支持按分组标签/身份筛选（同前缀不同分组需分别用组级 `Hidden()`）；前缀过滤不读环境变量。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 配置与构造 | `DefaultConfig` 默认值；`ConfigFromEnv` 读取 4 个 `API_DOCS_*` 键：空串取默认，非空非法 UI/路径/JS URL 记 `env.Err()` 回退；无论 `UI` 取值都校验全部键；`Mount` 拒绝 nil 引擎、非法路径（不以 `/` 开头/含空白）、`PATH==SPEC_PATH`、未知 UI、非法 `ScalarJSURL`（`//`、反斜杠、空白、非 http(s)；空串取默认值） | `go test -count=1 -v ./apidoc -run '^(TestConfig|TestMount)$'` |
| 路由文档元数据 | `routing.Route` 链式 `.Summary/.Description/.Tags/.Deprecated/.Hidden/.Query/.Request/.RequestOptional/.Response/.ResponseBinary/.Error/.Security/.SecurityOptional/.Doc` 可链式；`RequestOptional` 设置可选标记、`Request` 清除、`nil` 清除请求体；`ResponseBinary` 设置 `MediaType`（空串默认 `application/octet-stream`）、`Response` 清除 `MediaType`；`Routes()` 暴露 `Docs` 与 `Raw`（`Handle` 路由）；返回的 `Docs` 拷贝 slice、`Response` 指针与 `ErrorCodes`，改返回值不影响引擎；`.Security`/`.SecurityOptional` 互相覆盖（最后调用生效） | `go test -count=1 -v ./routing -run '^TestRouteDocs$'` |
| 文档生成 | info/servers/tags/paths/components 正确；path 参数转换；query 参数与 required；requestBody `application/json`；成功封套 `data` 引用 DTO；`ErrorEnvelope` 组件；`x-error-codes` 顺序与空描述省略；`.Security`/`.SecurityOptional` 生效、scheme 定义（只输出被引用方案）；`.Query(nil)`/`.Request(nil)` 清除元数据；`.Tags` 去空白/去重；Raw/Hidden/ANY 路由跳过；重复 `method+path`、重复显式 operationId、未知 scheme、`Error(<=0)` 报错；空路由生成有效文档 | `go test -count=1 -v ./apidoc -run '^(TestGenerate|TestOperationID)$'` |
| 二进制响应与可选请求体 | `RouteResponseDoc.MediaType` 非空时 200 响应只有该媒体类型，schema 为 `{"type":"string","format":"binary"}`、不生成信封与 Body schema；媒体类型去空白；description 为空默认 `"OK"`；`RequestOptional` 生成 `requestBody` 且 `required` 为 false/JSON 省略，`Request` 必填 `required:true`；`RequestOptional` 且 `Request` 为 nil 不生成 `requestBody` | `go test -count=1 -v ./apidoc -run '^TestGenerateBinaryAndOptionalRequest$'` |
| 路由过滤 | 无过滤生成全部；`IncludePrefixes` 仅保留命中前缀；`ExcludePrefixes` 排除精确路径与子路径但不误伤相似前缀（`/admin` vs `/administrator`）；Exclude 优先于 Include；`/` 根前缀全保留/全排除；空白项忽略且空白列表不过滤；前缀去空白/补前导 `/`/去尾 `/`；被过滤路由不占 operationId、不校验元数据且不进入 tags/schemas；含 `:`/`*` 前缀报错；`Mount`/`docs:generate` 共用 `Options` | `go test -count=1 -v ./apidoc -run '^TestGenerateRouteFilters$'` |
| Schema 推导 | 基本类型/指针/时间/`[]byte`/slice/array/map/TextMarshaler；嵌入字段提升与消歧；匿名 struct 内联；命名 struct 递归 `$ref`、递归命名 slice/array/map/pointer 报错；未导出匿名非 struct 字段跳过；重名消歧；`json:"-"`；`doc`/`example`；`binding` 规则映射（required/min/max/len/gte/lte/gt/lt/oneof/email/url/uuid/alpha/alphanum/numeric）；query tag 优先级；保留名 `ErrorEnvelope` 不被覆盖；非法 query 模型与不支持类型报错 | `go test -count=1 -v ./apidoc/internal/schema -run '^TestSchema$'` |
| operationId | 命名单方法用 Name；多方法 `Name_method`；未命名 `method_sanitizedPath`；碰撞追加 `_2`；显式名预留避让未命名；重复显式名报错 | `go test -count=1 -v ./apidoc -run '^TestOperationID$'` |
| Scalar 页面 | `ScalarHTML` 输出 `api-reference` + `data-url` + JS script；默认 spec 路径 `/openapi.json`；标题/URL 经 `html/template` 转义；空标题回退 `API Documentation`；空 JS URL 报错 | `go test -count=1 -v ./apidoc -run '^TestScalarHTML$'` |
| 运行时挂载 | `Mount` 注册隐藏原始路由：`/openapi.json` 返回 `application/json; charset=utf-8` 且为有效文档、`/docs` 返回 `text/html; charset=utf-8` 且引用 spec、页面标题与 `Options.Title` 一致（空则 `API`）；`UI=none` 不注册 UI 路由；文档接口不出现在自身 spec；路由仍经过 `Mount` 前已注册的全局中间件；首次请求懒生成并缓存，重复请求返回同一份文档；生成失败返回 500 并记录 error 日志 | `go test -count=1 -v ./apidoc -run '^TestMount$'` |
| app 装配 | `Modules.APIDoc == nil` 时 `App.APIDoc == nil`、不挂载端点、不注册 `docs:generate`（配置 `API_DOCS_*` 含非法值也被忽略）；`Modules.APIDoc = &apidoc.Options{}` 时使用默认配置挂载 `/openapi.json` 与 `/docs`（全局中间件生效、文档端点不出现在自身 spec）、`App.APIDoc` 非 nil 并注册 `docs:generate`；`API_DOCS_PATH`/`API_DOCS_SPEC_PATH` 定制路径、`Options` 的 Title/Version 同时作用于运行时 spec、Scalar 页面与 CLI 输出；`UI=none` 只注册 spec；启用后非法 `API_DOCS_*` 值启动报错 | `go test -count=1 -v ./app -run '^TestAPIDocAssembly$'` |
| CLI 命令 | `apidoc.Command(r, opts)` 名为 `docs:generate`；`--out` 写文件并自动创建父目录；默认写 stdout；`--format` 非 json 报错；nil 引擎报错；`engine.Build()` 错误透传 | `go test -count=1 -v ./apidoc -run '^TestDocsGenerate$'` |
| 示例构建 | `examples/apidoc/main.go` 可编译 | `go build -o /dev/null ./examples/apidoc` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-11 全部采用默认值）。

| ID | 默认决策 |
|---|---|
| Q-01 | 独立 `apidoc` 包 + `routing` 文档元数据；OpenAPI 3.0.3 强类型 struct 自研生成，不引入第三方 OpenAPI 库、不解析注释（非 swag）；JSON 为唯一 canonical 输出 |
| Q-02 | 元数据挂在路由链上（唯一事实源）：`.Summary/.Description/.Tags/.Deprecated/.Hidden/.Query/.Request/.RequestOptional/.Response(description, body)/.ResponseBinary(description, mediaType)/.Error(code, description)/.Security(name)/.SecurityOptional(name)/.Doc(RouteDocs)`；`RouteInfo` 增加 `Raw`/`Docs` |
| Q-03 | 响应适配当前封套：每个 operation 只有 HTTP 200；成功封套 `{code:0,msg,data:<DTO>}`（`.ResponseBinary` 声明时改为单媒体类型 `{type:string,format:binary}` 原始响应）；失败封套组件 `ErrorEnvelope`；业务错误码用 `x-error-codes`（`.Error` 声明）；不生成 4xx/5xx 状态响应、不内置分页/游标组件 |
| Q-04 | Schema 反射复用 axon 思路；tag 为 `json`/`query`/`form`/`binding`/`doc`/`example`；映射 required、min/max/len/gte/lte/gt/lt/oneof、email/url/uuid、alpha/alphanum/numeric；未知规则（含 `mobile`/`id_card`）忽略不报错 |
| Q-05 | operationId：单方法命名用 `Name`，多方法用 `Name_<method>`，未命名 `method_sanitizedPath` 且冲突追加 `_2...`；重复 `method+path`/重复显式名/未知安全方案报错；`Raw`、`Hidden`、方法 `*` 路由跳过 |
| Q-06 | Security 显式声明：`Options.SecuritySchemes` 定义（http bearer/basic、apiKey header/query/cookie），`.Security`/`.SecurityOptional` 引用；不自动推导认证/权限/CSRF；不自动识别 WebSocket/流式路由 |
| Q-07 | 运行时 `apidoc.Mount(r, cfg, opts)` 注册隐藏原始路由 `API_DOCS_SPEC_PATH` 与（`UI=scalar` 时）`API_DOCS_PATH`；不经过 `web` 封套但保留 `Mount` 时已注册的全局中间件（`Mount` 后追加的中间件不影响文档端点）；首次请求懒生成并缓存；Scalar 页面标题取解析后的 `Options.Title`（空则 `API`）；生成失败记 error 日志并返回 500；不按 `APP_ENV=production` 自动拒绝；`API_DOCS_UI=none` 只注册 JSON |
| Q-08 | CLI：`apidoc.Command(r, opts)`（在 `apidoc` 包内，不放入 `console/commands`），命令名 `docs:generate`，`--out`（自动建目录）与 `--format json`；`app.Options.Modules.APIDoc` 非 nil 时由 `app` 自动注册；非 `app` 装配通过 `app.Options.Commands` 或不使用 `app` 时手动注册 |
| Q-09 | `app.Options.Modules.APIDoc` 非 nil 时进入 `app` 装配（显式装配；仅配置 `API_DOCS_*` 不启用）；不修改 scaffold 模板；无新增第三方依赖；不内置 Scalar JS（固定版本 CDN 默认，可配站内路径）；不做 YAML/静态 HTML 导出、header/cookie 参数、多版本 spec 管理 |
| Q-10 | 路由过滤：`Options.IncludePrefixes`/`ExcludePrefixes` 按静态路径前缀做段边界匹配；规范化去空白、补前导 `/`、去尾 `/`；空项忽略；`/` 表示全部；Exclude 优先于 Include；含 `:`/`*` 报错；过滤在 operationId 预留与元数据校验前；配置只经 `Options`（不读 env）；组级排除用 `routing.RouterGroup.Hidden()`（派生组、子组继承、`.Doc` 不清除），不做分组标签/身份筛选 |
| Q-11 | 非信封响应与请求体：`ResponseBinary(description, mediaType)` 写 `RouteResponseDoc.MediaType`（空串默认 `application/octet-stream`），生成单媒体类型 `{"type":"string","format":"binary"}` 200 响应、忽略 Body；`.Response` 与 `.ResponseBinary` 共用槽位后者覆盖；`RequestOptional(model)` 写 `RouteDocs.RequestOptional` 生成 `required:false`；`.Request` 清除可选标记；不校验媒体类型格式、不生成 `Content-Disposition` 响应头、不支持多成功响应 |
