# routing 设计（gin 路由增强）

> 状态：已实现｜日期：2026-12-25
> 用法示例：`examples/routing/main.go`、`examples/http/main.go`、`examples/app/internal/routes/routes.go`
> 包路径：`github.com/yekern/gin-simple-framework/routing`
> 关联文档：[web.md](web.md)、[console.md](console.md)、[validation.md](validation.md)

## 一句话

`routing` 是 gin 之上的路由封装层：gin 仍负责路由树匹配、参数提取和运行；`routing` 负责路由定义、作用域（前缀/名称/中间件/约束/超时）、命名路由与 URL、路由权限码、资源路由、统一 404/405/Fallback、`Without` 排除命名中间件，以及在 `Build()` 时校验并把最终中间件链注册回 gin。路由处理器统一用 `web.DataHandlerFunc`（`func(*web.Context) (any, error)`），响应封套由 `web.Wrap` 负责。

依赖方向固定为 `routing → web`：`routing` import `web`，`web` 不 import `routing`；`web.Server.Run` 通过 `interface{ Build() error }` 在监听前调用 Build，不做反向依赖。

## 创建 Engine

```go
type Engine struct {
    *gin.Engine // 原生 gin 逃生口：r.Static / r.Engine.Static / r.Engine.Handle ...
    root RouterGroup // 不嵌入，避免与 gin.Engine 的同名方法选择器冲突
}

func New(cfg web.Config) (*Engine, error)
```

`Engine` **显式声明并转发** `RouterGroup` 的路由方法，使 `r.Group/GET/POST/.../Use/UseNamed/Match/Handle/Resource/Fallback/Where/Timeout/Without/Name` 不产生歧义；同时显式覆写全部 gin 监听入口 `Run`/`RunTLS`/`RunUnix`/`RunFd`/`RunListener`/`RunQUIC`：先调用 `Build()`，失败直接返回错误且不监听，成功再委托 `gin.Engine`。`r.Static` 等其余只存在于 `*gin.Engine` 的方法照常提升。`Handle` 被本包的 raw `http.Handler` 版本占用，原生 gin 的 `Handle(method, path, ...HandlerFunc)` 用 `r.Engine.Handle(...)`。

原生 gin 方法（`r.Static`、`r.Engine.Static`/`r.Engine.Handle`/`r.Engine.GET` 等）注册的路由**不执行 routing 根/组中间件**（`r.Use`/`r.UseNamed`/`r.Group(..., mw)`/`Timeout`），只经过 gin 引擎级中间件（`New` 内置的 `web.Recovery` 与手动 `r.Engine.Use` 挂载的中间件）；需要认证/日志时请自行挂到 `r.Engine.Use`，或改用 routing 方法注册路由。

`routing.New(cfg web.Config)` 完成：

1. 校验 `cfg.TrustedProxies`；空时向 gin 传 `nil`（`SetTrustedProxies(nil)`，关闭代理信任；不能传非 nil 空切片）；
2. 校验 `cfg.Validator`：nil 时调 `validation.New()`（内置规则 + zh-CN），否则用传入实例；调用 `validation.InstallGin(validator)` 挂到 gin 的 `binding.Validator`（进程全局唯一），失败返回错误；
3. 根据 `cfg.Debug`（全局 `APP_DEBUG`）调用 `gin.SetMode`：`true → gin.DebugMode`，否则 `gin.ReleaseMode`；
4. `gin.New()` + 默认 `web.Recovery(cfg.Logger)`（`cfg.Logger == nil` 用 `slog.Default()`）；按上一步设置代理；
5. 路由方法把 `web.DataHandlerFunc` 用 `web.WrapWith(h, web.WrapOptions{Debug: cfg.Debug, Logger: cfg.Logger})` 适配为 `gin.HandlerFunc`；`NoRoute`/`NoMethod`/Fallback/约束失败也用同一 Debug/Logger（未知错误回显一致）。

`web.Config` 的字段（`Debug`/`Logger`/`Server`/`TrustedProxies`/`Validator`）见 [web.md](web.md)；`ServerConfig` 仍由 `web.NewServer` 使用。`*Engine` 实现 `http.Handler` 与 `Build() error`，可直接用于 `httptest`、`web.NewServer` 或标准库 `http.Server`。

## 类型与 API

匹配仍由 gin 路由树完成（路径参数 `:id`、`*path` 不变）；`routing` 在注册层记录路由定义、名称、作用域和中间件，`Build()` 时把最终中间件链注册回 gin。原写法 `r.GET("/users", CreateUser)` 不移除，只是开始返回 `*Route`。

`Engine` 显式转发下列 `RouterGroup` 方法（根组；`r.Engine.*` 保留 gin 原生方法）；`RouterGroup` 自身不嵌入 gin 的 `*RouterGroup`，只保存 prefix/名称前缀/中间件/约束/超时等作用域。
```go
type RouterGroup struct { /* prefix、namePrefix、scope（根→组中间件链）、without、wheres、timeout、engine */ }

// 建组：前缀 + 组中间件；可无限级联
func (g *RouterGroup) Group(path string, handlers ...gin.HandlerFunc) *RouterGroup
// 原样注册（返回 *Route，现有不接收返回值的写法仍兼容）
func (g *RouterGroup) GET(path string, h web.DataHandlerFunc) *Route
func (g *RouterGroup) POST(path string, h web.DataHandlerFunc) *Route
func (g *RouterGroup) PUT(path string, h web.DataHandlerFunc) *Route
func (g *RouterGroup) PATCH(path string, h web.DataHandlerFunc) *Route
func (g *RouterGroup) DELETE(path string, h web.DataHandlerFunc) *Route
func (g *RouterGroup) OPTIONS(path string, h web.DataHandlerFunc) *Route
func (g *RouterGroup) HEAD(path string, h web.DataHandlerFunc) *Route
func (g *RouterGroup) ANY(path string, h web.DataHandlerFunc) *Route
func (g *RouterGroup) Match(methods []string, path string, h web.DataHandlerFunc) *Route // methods 空 = 全部
func (g *RouterGroup) Handle(method, path string, h http.Handler) *Route            // 原始 http.Handler，method 空 = 全部

// 作用域（返回派生副本，不改原 group；需要接收返回值或链式继续调用）
func (g *RouterGroup) Name(prefix string) *RouterGroup    // 路由名统一加前缀，如 "api."
func (g *RouterGroup) Hidden() *RouterGroup                // 从 API 文档排除整组及子组/路由（派生组）
func (g *RouterGroup) Where(param string, c Constraint) *RouterGroup
func (g *RouterGroup) Timeout(d time.Duration) *RouterGroup
func (g *RouterGroup) Without(names ...string) *RouterGroup // 排除继承的命名中间件

// 中间件：Use 原地追加；UseNamed 给中间件起名，供 Without 排除
func (g *RouterGroup) Use(mw ...gin.HandlerFunc) *RouterGroup
func (g *RouterGroup) UseNamed(name string, mw ...gin.HandlerFunc) *RouterGroup

// 资源路由（见下）
func (g *RouterGroup) Resource(name string, r Resource)
// 组级 fallback（见下）
func (g *RouterGroup) Fallback(h web.DataHandlerFunc)

// 单条路由的链式配置
type Route struct { /* 方法、路径、名称、权限码、中间件、约束、超时、handler、docs */ }
func (r *Route) Name(name string) *Route
func (r *Route) Code(code string) *Route // 权限码：只保存并暴露，不实现授权；空串清除
func (r *Route) Middleware(mw ...gin.HandlerFunc) *Route // 路由级中间件，追加在组中间件之后
func (r *Route) Where(param string, c Constraint) *Route
func (r *Route) Timeout(d time.Duration) *Route
func (r *Route) Without(names ...string) *Route

// 文档元数据（只定义数据，不 import apidoc；生成器读取 Routes()）
func (r *Route) Summary(s string) *Route
func (r *Route) Description(s string) *Route
func (r *Route) Tags(tags ...string) *Route // 追加；去空白、忽略空串、按首次出现去重
func (r *Route) Deprecated() *Route
func (r *Route) Hidden() *Route
func (r *Route) Query(model any) *Route    // struct 零值；nil 清除
func (r *Route) Request(model any) *Route  // 必填 JSON 请求体；struct 零值；nil 清除并取消可选标记
func (r *Route) RequestOptional(model any) *Route // 可选 JSON 请求体；struct 零值；nil 清除请求体与可选标记
func (r *Route) Response(description string, body any) *Route // JSON 信封成功响应；仅一个成功响应槽位；后者覆盖并清除 MediaType
func (r *Route) ResponseBinary(description, mediaType string) *Route // 原始二进制成功响应；mediaType 空串默认 application/octet-stream
func (r *Route) Error(code int, description string) *Route    // 追加业务错误码
func (r *Route) Security(name string) *Route         // 要求安全方案
func (r *Route) SecurityOptional(name string) *Route // 可选安全方案（与 Security 共用槽位，最后调用生效）
func (r *Route) Doc(docs RouteDocs) *Route           // 整体替换（slice/Response 指针拷贝）

// Engine 方法（转发到 root RouterGroup，另有 gin 原生方法通过 e.Engine.* 访问）
func (e *Engine) Group(path string, handlers ...gin.HandlerFunc) *RouterGroup
func (e *Engine) GET/POST/PUT/PATCH/DELETE/OPTIONS/HEAD/ANY(path string, h web.DataHandlerFunc) *Route
func (e *Engine) Match(methods []string, path string, h web.DataHandlerFunc) *Route
func (e *Engine) Handle(method, path string, h http.Handler) *Route
func (e *Engine) Use(mw ...gin.HandlerFunc) *RouterGroup
func (e *Engine) UseNamed(name string, mw ...gin.HandlerFunc) *RouterGroup
func (e *Engine) Name(prefix string) *RouterGroup
func (e *Engine) Hidden() *RouterGroup
func (e *Engine) Where(param string, c Constraint) *RouterGroup
func (e *Engine) Timeout(d time.Duration) *RouterGroup
func (e *Engine) Without(names ...string) *RouterGroup
func (e *Engine) Resource(name string, r Resource)
func (e *Engine) Fallback(h web.DataHandlerFunc)

func (e *Engine) Build() error                                   // 校验并注册到 gin；结果缓存
func (e *Engine) URL(name string, params map[string]string) (string, error)
func (e *Engine) Routes() []RouteInfo                            // 注册顺序的路由元数据
```

```go
type RouteInfo struct {
    Methods    []string // 规范大写去重；ANY/Handle 空方法表示为 ["*"]；如 ["PUT","PATCH"]
    Path       string   // 完整路径，如 /api/v1/users/:id
    Name       string   // 完整路由名，可能为空
    Code       string   // 路由权限码（Route.Code 设置）；未设置时为空串
    Middleware []string // 最终生效的命名中间件名（已应用 Without 过滤，按执行顺序；未命名的不列出）
    Raw        bool     // 通过 Handle 注册的原始 http.Handler 路由
    Docs       RouteDocs // 路由链文档元数据（slice 与 Response 指针已拷贝；路由或祖先组 Hidden 时 Hidden=true）
}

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
```

- `Routes()` 返回的 `Docs` 是独立拷贝（`Tags`/`ErrorCodes` slice 与 `Response` 指针内容均复制），修改返回值不影响引擎；`Raw` 由 `Handle` 注册标记，用于文档生成器跳过原始路由。

#### 组级文档隐藏

- 组级 `Hidden()` 作用于该组及所有子组/路由：`Hidden()` 返回派生组（原组及其他派生组不受影响），需在注册路由前调用；`Routes()` 在副本上合并 `route.docs.Hidden || 祖先组 Hidden`，因此 `.Doc(RouteDocs{...})` 整体替换文档元数据后仍保持隐藏；只影响文档，路由注册、中间件与运行时响应不变。

#### 请求体与响应文档

- 请求体：`Request(model)` 为必填 JSON 请求体（`RouteDocs.RequestOptional=false`）；`RequestOptional(model)` 为可选 JSON 请求体（`RequestOptional=true`）；两者共用 `RouteDocs.Request`，后调用覆盖；`nil` 清除请求体，`Request` 总是清除可选标记。
- 响应：`Response(description, body)` 为 JSON 信封成功响应；`ResponseBinary(description, mediaType)` 为原始二进制响应（`RouteResponseDoc.MediaType`，空串默认 `application/octet-stream`，忽略 Body）；两者共用同一成功响应槽位，后调用覆盖，`Response` 清除 `MediaType`。
- `routing` 只定义数据，不 import `apidoc`；OpenAPI 生成行为见 [apidoc.md](apidoc.md)。

#### 注册、Build 与兼容

- `GET/POST/...` 先把 `*Route` 记录到 Engine 的路由表，**不立即写入 gin**；`Engine.Build()` 冻结路由表、校验、把每条路由的完整 handler 链（中间件 + 路由 Timeout + `web.WrapWith(h, ...)`）注册到 gin。
- **Build 一次性语义**：第一次 `Build()` 执行校验和注册并缓存结果；之后的无参 `Build()` 返回同一个缓存结果（幂等）。`Build()` 之后 `Routes()` 不包含新路由；若在 Build 后继续注册路由，该次注册被忽略并记入 `lateErr`，**后续再调用 `Build()` 返回 `errors.Join(缓存错误, lateErr...)`**（不会重新注册）；`ServeHTTP` 惰性 Build 失败时返回 `50000`。
- `web.Server.Run` 在 `net.Listen` 之前自动调用 `Build`，错误直接返回、不开始监听；`web.Server.Serve` 同样先 Build（见 web.md）；测试建议显式 `if err := r.Build(); err != nil { t.Fatal(err) }`。
- 兼容：`*Engine` 嵌入 `*gin.Engine`；`r.Run`/`r.RunTLS`/`r.RunUnix`/`r.RunFd`/`r.RunListener`/`r.RunQUIC` 显式覆写，监听前自动 `Build()`（失败或存在 `lateErr` 时直接返回错误、不监听）；`r.Static`、`r.Engine.*`（如 `r.Engine.Static`、`r.Engine.Handle`、`r.Engine.GET`）等原生 gin 方法仍可用；直接走原生 gin 注册的路由不进入名称/约束/`route:list`/`Without`/文档体系，且**不执行 routing 根/组中间件**（`r.Use`/`r.UseNamed`/`r.Group(..., mw)`/`Timeout` 只对 routing 注册的路由生效；原生路由只经过 gin 引擎级中间件，需要认证/日志时自行挂 `r.Engine.Use` 或改用 routing 方法）。`Group(path, mw...)`、`Use(...)` 的现有写法不变。
- `Group(path, mw...)` 与 `Use`/`UseNamed` 把中间件加到当前组（`Use` 原地生效）；`Name`/`Where`/`Timeout`/`Without` 返回派生组，不影响原组的路径/名称/约束/超时/排除配置。**中间件在 `Build()` 时按最终根/组状态解析**：根 `Use`/`UseNamed` 始终应用于所有 routing 路由与 fallback（即使在路由/组/fallback 注册之后、`Build()` 之前才调用）；同组后续 `Use`/`UseNamed` 对已注册路由生效（含其派生组与子组路由）；路径、名称、约束、超时、排除列表仍保持注册时快照。`Use`/`UseNamed` 必须在 `Build()` 之前调用（Build 后再加中间件不会进入已注册路由链）。
- 中间件执行顺序：根 `Use`/`UseNamed`（注册顺序）→ 各级组 `Group`/`Use`/`UseNamed` → 路由 `.Middleware` → **有效 Timeout 中间件** → 参数约束检查 → 业务 handler；`Without` 先过滤掉继承的命名中间件，其余顺序不变。自定义 fallback 执行同一根 → 组继承链（`Build` 前最终状态，应用其 `Without` 过滤；根中间件只执行一次，不跳过、不重复），不执行路由级中间件；默认 404/405 执行根链。`Timeout` 取覆盖规则：路由 `.Timeout(d)`（d>0）> 最近的已设置超时的祖先组 `.Timeout(d)`；`d==0` 清除该路由的继承超时；`d<0` 在 `Build` 报错。
- 路由注册不立即写 gin 的一个直接结果：通配符冲突等由 `Build` 统一报 error（内部 recover gin 的 panic 并带路由信息），不在运行期 panic。校验项：
  - 同方法同路径重复注册；
  - 非空路由名重复；
  - 路由级 `.Where` 的 param 不在该路由的 `:param`/`*param` 中；`Matches` 正则非法（组级 `Where` 只作用于包含该参数的路由，缺少该参数的子路由忽略该组约束，不报错）；
  - `UseNamed`/`Without` 的 name 为空、格式非法（约定 `[a-z0-9][a-z0-9._-]*`）或同一最终路由链出现重名；
  - gin 自身注册 panic（如参数冲突、静态/通配冲突）转换为 error；
  - 路由 handler 为 nil（`handler == nil && rawHandler == nil`，含 `GET(..., nil)` 与 `Handle(..., nil)`）；
  - `Route.Timeout`/组 `Timeout` 为负。
- `Handle(method, path, h)` 的 raw handler 仍经过组/路由中间件和参数约束，但不套 `Wrap` 封套，响应由 `http.Handler` 自己写（适合 metrics、webhook、pprof）；`Match` 的 methods 去重并大小写不敏感。

#### 命名路由与 URL

```go
api := r.Group("/api/v1").Name("api.")
api.GET("/users/:id", GetUser).Name("users.show") // 完整名称 api.users.show

url, err := r.URL("api.users.show", map[string]string{"id": "7"})
// "/api/v1/users/7"
```

- 组 `Name(prefix)` 累加前缀；路由 `.Name(name)` 拼接当前组前缀，空名不设置名称；
- `URL(name, params)`：`:param` 用 `url.PathEscape` 替换（单段）；`*param` 按 `/` 分段转义并保留分隔符；未知路由名、缺少必需参数返回 error；多余参数忽略；**可在 Build 前调用**（基于已收集的路由解析）；同名路由返回 error（与 Build 一致），Build 后结果相同；
- `Routes()` 返回注册顺序的 `RouteInfo`（Build 前后均可读取已收集的路由，不含 Build 后注册被忽略的路由），供 `route:list` 和调试使用；`RouteInfo.Middleware` 按调用时的当前根/组中间件状态计算（`Build` 时注册使用的链以 `Build` 前最终状态为准）；`consolecommands.RouteList(r)` 是内置命令 `route:list`（见 [console.md](console.md)）。

#### 路由权限码

```go
api.POST("/users", CreateUser).Name("users.store").Code("users.create")
api.GET("/users/:id", GetUser).Name("users.show").Code("users.view")

// 业务侧读取：Routes() 暴露每条路由的权限码
for _, ri := range r.Routes() {
    logger.Info("路由", "method", ri.Methods, "path", ri.Path, "code", ri.Code)
}
```

- 路由 `.Code(code)` 可链式调用并设置权限码；空串清除已设置的权限码；未设置时 `RouteInfo.Code` 为空串；
- `Code` 原样保存，不拼接当前组 `Name` 前缀，组也不提供 `Code` 前缀；
- 不做格式校验、不要求唯一（多条路由可共用一个权限码），`Build` 不因 `Code` 报错；`Routes()` 在 Build 前后返回一致的 `Code`；
- `routing` 只保存并暴露权限码，不实现权限判定或授权：业务自己的中间件读取 `RouteInfo.Code` 后按业务权限模型校验（认证由 `auth` 包提供，资源级授权由 `policy` 包提供）。

#### 参数约束

```go
type Constraint func(value string) bool

var Number, Alpha, AlphaNumeric, UUID, ULID Constraint // 预定义约束
func In(values ...string) Constraint
func Matches(expr string) Constraint // regexp.MatchString；非法正则 Build 报错

r.GET("/users/:id", GetUser).Where("id", routing.Number)
files := r.Group("/files").Where("name", routing.Matches(`[a-z0-9._-]+`))
```

- 组约束作用于该组及其子组的全部路由；路由 `.Where` 覆盖同参数的组约束；
- 约束检查在中间件链之后、进入业务 handler 之前；不匹配时按 404 处理（默认 `40400` 封套，不执行 handler），不返回 422；
- `*param` 约束接收去掉前导 `/` 的剩余路径（`/files/*path` 匹配 `/files/a/b` 时传入 `a/b`），`:param` 保持 gin 参数值；
- `Where` 只允许 `:param`/`*param` 声明的参数名，否则 `Build` 报错；不支持的约束仅靠 handler 自行校验。

#### 资源路由

```go
api.Resource("users", routing.Resource{
    Index:   ListUsers,  // GET    /users      名称 <prefix>users.index
    Store:   CreateUser, // POST   /users      名称 <prefix>users.store
    Show:    GetUser,    // GET    /users/:id  名称 <prefix>users.show
    Update:  UpdateUser, // PUT/PATCH /users/:id 名称 <prefix>users.update
    Destroy: DeleteUser, // DELETE /users/:id  名称 <prefix>users.destroy
})
```

```go
type Resource struct {
    Index, Store, Show, Update, Destroy web.DataHandlerFunc
    Parameter string // 成员路径参数名，默认 "id"
}
```

- handler 为 nil 的动作跳过；`Update` 同时注册 PUT 和 PATCH（一个 `*Route`，Methods 为 `["PUT","PATCH"]`）；
- 路径和名称自动拼当前组的前缀/名称前缀；参数名取 `Resource.Parameter`（默认 `id`）；
- 空资源名（去除首尾 `/` 后为空）或非法参数名（非 `[A-Za-z_][A-Za-z0-9_]*`）在 `Build` 报错；
- 本期不做 `Create`/`Edit`（表单页）、`Singleton`、`Only/Except`。

#### 404 / 405 / Fallback

`Build` 启用 gin 的 `HandleMethodNotAllowed`，并安装统一的 `NoRoute` / `NoMethod`：

| 场景 | HTTP 状态 | 响应 | 说明 |
|---|---|---|---|
| 路径没有匹配路由 | 200（封套约定） | `{"code":40400,"msg":"资源不存在","data":null}` | 有自定义 fallback 时执行 fallback |
| 路径存在但方法不允许 | 200（封套约定） | `{"code":40500,"msg":"请求方法不允许","data":null}` | 响应头带 `Allow`（该路径允许的方法）；不走 fallback |

```go
r.Fallback(func(c *web.Context) (any, error) { // 全局 fallback
    return nil, web.NewBizError(40400, "接口不存在")
})
api := r.Group("/api/v1")
api.Fallback(func(c *web.Context) (any, error) { // 前缀 fallback：只处理 /api/v1 下未匹配的请求
    return nil, web.NewBizError(40400, "接口不存在: "+c.Param("fallback"))
})
```

- 默认没有自定义 fallback 时使用上表默认响应；fallback 走 `web.WrapWith`（同一 `cfg.Debug`/`cfg.Logger`，统一成功/错误封套），可用 `Fail`/`BizError`，也可直接写响应；
- 组级 fallback 前缀取最长匹配；组 fallback 执行该组最终的继承中间件链（根 → 各级组 `Use`/`UseNamed`，按 `Build` 前最终状态解析并应用该组 `Without` 过滤；根中间件只执行一次，不跳过、不重复），不执行路由级中间件；未匹配部分去掉前导 `/` 写到 `c.Param("fallback")`（无则为空串）；前缀 fallback 不影响其它前缀的 404；fallback 前缀必须是静态路径，包含 `:param`/`*param` 时 `Build` 报错；
- 参数约束失败直接返回 `40400` 默认封套，**不进入自定义 Fallback**，也不执行 handler；约束失败作为正常已匹配路由处理（中间件已运行）；
- 404/405 与普通响应一样经过全局中间件（`RequestID`、`AccessLog`），日志 `component=http`、业务码/状态；`OPTIONS` 预检由 CORS 中间件处理，不在这两个 handler 内特殊处理。

#### Without：排除命名中间件

`Without` 需要按名字识别中间件（gin 中间件是函数值，无法可靠比较），所以配合 `UseNamed` 使用：

```go
api := r.Group("/api/v1").UseNamed("auth", web.WrapMiddleware(userGuard.Middleware()))
api.GET("/users", ListUsers)                        // 执行 auth
api.POST("/login", Login).Without("auth")            // 跳过 auth，其余中间件保留
api.GET("/health", Health).Without("auth")           // 同上
```

- `UseNamed(name, mw...)` 把中间件以名字加入当前组的作用域（等价于命名版的 `Use`）；`Without(names...)` 在组上作用于整组及子组，在路由上只作用于该路由；
- 只排除**继承链中**（根、各级组、当前路由注册的）名字匹配的中间件；按注册顺序保留其余中间件；
- 未命名中间件（`Use`、`Group(path, mw...)`、路由 `.Middleware`）不能通过 `Without` 排除；需要可排除就用 `UseNamed` 注册；
- 名字不存在时忽略（不报错）；名为空/格式非法、或同一条路由继承链出现重名则在 `Build` 报错；`Without` 返回派生值（组上需接收返回值，路由上可链式）；
- `UseNamed` 只能在根/组上调用（不提供 `Route.UseNamed`）；路由只提供 `.Middleware(...)` 追加未命名中间件。


## 文件布局

```text
routing/
├── engine.go      // Engine（嵌入 *gin.Engine + root RouterGroup）、显式转发方法、New、Build、URL、Routes、NoRoute/NoMethod/Fallback
├── group.go       // RouterGroup（Group/Use/UseNamed/Name/Hidden/Where/Timeout/Without/Resource/Match/Handle）
├── route.go       // Route（Name/Code/Middleware/Where/Timeout/Without）
├── docs.go        // RouteDocs/RouteResponseDoc/RouteErrorDoc 与 Route 链式文档方法
├── constraint.go  // Constraint、Number/Alpha/AlphaNumeric/UUID/ULID/In/Matches
├── resource.go    // Resource、资源路由
└── *_test.go
```

## 边界与不做

- 路由仍由 gin 路由树匹配、参数提取；不重写匹配算法；路径参数语法保持 gin 的 `:id` / `*path`。
- `Build` 之前可注册路由；Build 后注册被忽略并记入 `lateErr`（下一次 Build 返回 error），成功结果缓存，重复 Build 返回同一结果。`web.Server.Run`/`Serve` 与 `Engine.Run`/`RunTLS`/`RunUnix`/`RunFd`/`RunListener`/`RunQUIC` 在监听前自动调用 `Build`（失败或 `lateErr` 直接返回错误、不监听），`Engine.ServeHTTP` 首次请求时惰性 Build（失败记日志并返回 50000 封套）；测试建议显式 `r.Build()`。
- 原生 gin 方法仍可通过 `r.Engine.*` 调用（`Static`/`Handle`/`GET` 等），`r.Static` 提升自 `*gin.Engine`；这些原生路由不进入名称/约束/`route:list`/`Without` 体系，且不执行 routing 根/组中间件（逃生口；需认证/日志请自行 `r.Engine.Use` 或改用 routing 方法）。
- 不做：`Domain` 多域名、可选路径参数（`{page?}`）、`Singleton`、`Create`/`Edit` 表单路由、`Redirect` 快捷方法、路由缓存、OpenAPI 生成；只提供权限码的设置与读取（`Route.Code` / `RouteInfo.Code`），权限判定/授权由业务中间件实现，认证由 `auth` 包提供、资源级授权由 `policy` 包提供。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 正常路由与 Wrap | `GET/POST` 等经 `routing.Engine` 注册；handler 返回 `(data,nil)` 自动成功、error 自动失败、已写响应不重复写；`Match` 多方法/空方法=全部；`Handle(http.Handler)` 不套封套 | `go test ./routing -run TestRouteWrap` |
| Engine 转发与原生入口 | `r.GET/Group/Use/UseNamed/...` 可用且无歧义；`r.Static`、`r.Engine.Static/Run/Handle` 原生 gin 可用；`Handle` 是 raw http.Handler 版本，不套封套；`r.Run/RunTLS/RunUnix/RunFd/RunListener/RunQUIC` 为显式方法 | `go test ./routing -run TestEngineMethods` |
| 监听入口 | `r.Run/RunTLS/RunUnix/RunFd/RunListener/RunQUIC` 先 `Build()` 再委托 gin：成功时路由已注册进 gin 并尝试监听（无效地址返回监听错误）；Build 失败或存在 `lateErr` 时直接返回该错误、不监听 | `go test ./routing -run TestEngineRunBuildsRoutes` |
| Route 链式配置 | `r.GET(...).Name(...).Middleware(...).Where(...).Timeout(...).Without(...)` 可链式；旧写法（不接收返回值）兼容；`Route.Middleware` 追加在组中间件之后；Build 后注册被忽略且下一次 Build 返回 error；`Timeout(0)` 清除继承超时、负数 Build 报错 | `go test ./routing -run TestRouteChain` |
| 命名路由与 URL | 组 `Name("api.")` + 路由 `.Name("users.show")` → `api.users.show`；Build 前/后 `URL` 行为一致；替换 `:id`/`*path` 并正确转义；未知名称、缺参、重名返回 error；`Routes()` 返回 Methods(升序去重；ANY=`["*"]`)/Path/Name/有效 Middleware | `go test ./routing -run TestNamedRoutes` |
| 路由权限码 | `.Code(code)` 可链式并写入 `RouteInfo.Code`；空串清除、未设置为空串；不拼组 `Name` 前缀、多条路由可共用；Build 不因 Code 报错；Build 前后 `Routes()` 一致 | `go test ./routing -run TestRouteCode` |
| 参数约束 | 组约束作用于含该参数的子路由（不含该参数的路由忽略）；路由覆盖同参数；Number/Alpha/AlphaNumeric/UUID/ULID/In/Matches 生效；不匹配返回 40400、不进 handler、不触发 Fallback；路由 Where 未声明参数/非法 `Matches` 在 Build 报错 | `go test ./routing -run TestConstraints` |
| 资源路由 | `Resource` 生成 5 个动作的路径/方法/名称（Update 同时 PUT/PATCH），nil 跳过；组前缀/名称前缀生效；`Parameter` 默认 id 可覆盖；非法参数名/空资源名 Build 报错 | `go test ./routing -run TestResource` |
| 404/405/Fallback | 无匹配返回 `40400` 封套；方法不允许返回 `40500` 封套并带正确 `Allow`；全局/前缀 fallback 生效；前缀 fallback 执行组中间件链与 Debug 回显、最长前缀优先、fallback 参数为剩余路径；404/405 经全局中间件 | `go test ./routing -run TestNotFound` |
| Without 命名中间件 | `UseNamed("auth", mw)` 加组中间件；组 `Without("auth")` 全组排除；路由 `Without("auth")` 只跳过该路由；其余中间件顺序不变；无名中间件不可排除；空名/非法名/重复名 Build 报错；未知名字忽略 | `go test ./routing -run TestWithout` |
| 中间件注册顺序 | 根 `Use`/`UseNamed` 在路由或 fallback 注册后、`Build` 前调用仍对其生效；同组后续 `Use`/`UseNamed` 对已注册路由（含派生组与子组路由）生效；自定义 fallback 执行根+组最终链且根中间件只执行一次（路径/名称/约束/超时快照由 `TestRouteChain`/`TestConstraints`/`TestTimeout` 覆盖） | `go test ./routing -run TestMiddlewareRegistrationOrder` |
| 超时 | 组 Timeout 与路由覆盖（路由 > 最近组）；handler 等 ctx 返回 DeadlineExceeded → 50400；handler 超过 deadline 且未写响应 → Timeout 中间件补 50400；已写响应不改写；`Timeout(0)` 无超时 | `go test ./routing -run TestTimeout` |
| Build 校验与启动 | 重复方法+路径、重复路由名、非法约束、gin 参数冲突等在 Build 返回 error；`web.Server.Run/Serve` 与 `Engine.Run` 等监听入口在监听前调用 Build、失败不监听；`Engine.ServeHTTP` 惰性 Build 失败返回 50000 | `go test ./routing -run TestBuild`；`go test ./routing -run TestEngineRunBuildsRoutes` |
| 路由文档元数据 | `Route` 链式文档方法可链式并写入 `RouteInfo.Docs`；`Tags` 去空白/去空/去重；`Query(nil)`/`Request(nil)`/`RequestOptional(nil)` 清除；`RequestOptional` 设置可选标记、`Request` 清除；`ResponseBinary` 设置 `MediaType`（空串默认 `application/octet-stream`）、`Response` 清除 `MediaType` 并覆盖后者；`Security`/`SecurityOptional` 共用槽位；`Doc` 整体替换并拷贝输入；`Routes()` 返回隔离拷贝；`Handle` 路由 `Raw=true` | `go test ./routing -run TestRouteDocs` |
| 组级文档隐藏 | `RouterGroup.Hidden()`/`Engine.Hidden()` 返回派生组；整组及子组路由 `RouteInfo.Docs.Hidden=true`；`.Doc` 整体替换后仍隐藏；原组不受影响；仅影响文档不影响路由运行 | `go test ./routing -run TestGroupHidden` |
| 配置与调试 | `New(cfg)` 校验代理；空代理传 `nil` 给 gin（XFF 不改变 ClientIP）；`cfg.Validator` nil/传入实例均被 InstallGin；`cfg.Debug` 映射 gin Debug/Release 并影响未知错误回显；`cfg.Logger` 进入 Recovery/404/405/Wrap 日志；`ConfigFromEnv` 在 `web` 包 | `go test ./routing -run TestConfigDebug` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 路径参数语法 | gin 原生 `:id`、`*path`（不做可选参数） |
| 注册方式 | 先收集进 Engine 路由表，`Build()` 时统一校验并注册到 gin；旧注册写法兼容（返回 `*Route`，可忽略） |
| 路由名称 | 组 `Name(prefix)` 累加 + 路由 `.Name(name)`；非空名称必须唯一；空名不设置 |
| 路由权限码 | 路由 `.Code(code)` 原样保存并由 `Routes()` 的 `RouteInfo.Code` 暴露；空串清除；不拼组前缀、不校验格式、不要求唯一；不实现权限判定 |
| 文档隐藏 | 路由 `.Hidden()` 与组级 `Hidden()` 均通过 `RouteInfo.Docs.Hidden` 暴露；组级为派生组且子组继承；`.Doc` 整体替换不清除组隐藏；只影响文档 |
| 请求体与响应文档 | `.Request(model)` 必填 JSON 请求体；`.RequestOptional(model)` 可选（`RouteDocs.RequestOptional=true`）；`nil` 清除；`.Response(description, body)` JSON 信封响应；`.ResponseBinary(description, mediaType)` 原始二进制响应（`RouteResponseDoc.MediaType`，空串默认 `application/octet-stream`）；两对共用槽位，后调用覆盖；不 import `apidoc` |
| 约束不匹配 | `40400` 封套（HTTP 200），不进入 handler；约束在中间件链之后检查 |
| 资源路由 | `Resource{Index, Store, Show, Update, Destroy}` 5 个动作；`Update` PUT/PATCH；`Parameter` 默认 `id` |
| 404/405 | 统一封套：`40400` 路由不存在、`40500` 方法不允许并带 `Allow`；默认无 fallback 时使用内置响应 |
| Fallback | 全局 `r.Fallback(h)` 与前缀 `group.Fallback(h)`；最长前缀优先；剩余路径放 `c.Param("fallback")`；执行 `Build` 前最终根+组中间件链（根只一次） |
| 中间件解析 | `Use`/`UseNamed` 必须在 `Build` 前；中间件在 `Build` 时按最终根 → 组状态解析（根始终生效、同组后续 `Use`/`UseNamed` 对已注册路由生效）；路径/名称/约束/超时/排除列表按注册时快照 |
| Without | 只排除 `UseNamed` 注册的命名中间件；`Use`/`Group(..., mw)`/路由 `.Middleware` 不可排除；未知名字忽略；非法/重名 Build 报错 |
| 超时 | 路由/组 `Timeout(d)`：d>0 设置，d==0 清除继承，d<0 Build 报错；路由 > 最近组；在最内层用 `context.WithTimeout`；超时未写响应 `50400` 封套，已写不改写，不杀 goroutine |
| 404/405 与 Fallback | 默认 `40400`/`40500` 封套（HTTP 200，405 带 Allow）；参数约束失败不触发自定义 Fallback；组 fallback 执行最终根+组继承中间件链（根一次） |
| Build | 一次性校验注册并缓存结果；Build 后注册记 lateErr、下一次 Build 返回 joined error；`Server.Run/Serve` 与 `Engine` 监听入口自动调用、`ServeHTTP` 惰性调用；冲突/校验错误统一 error |
| 原生 gin 路由 | `r.Static`/`r.Engine.*` 为逃生口：不执行 routing 根/组中间件（仅 gin 引擎级中间件），不进入名称/约束/`route:list`/`Without` 体系；需认证/日志时自行 `r.Engine.Use` 或改用 routing 方法 |
| 不做 | Domain 多域名、可选参数、Singleton、Create/Edit 表单路由、Redirect 快捷方法、权限码判定/授权、Route 缓存 |
