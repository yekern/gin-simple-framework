# view 设计（html/template 视图引擎）

> 状态：已确认｜日期：2026-12-23
> 用法示例：`examples/view/main.go`、`examples/view/.env.example`、`examples/view/templates/`（目标用法，包实现后可编译）
> 包路径：`github.com/yekern/gin-simple-framework/view`
> 模块装配：不进入 `app` 装配（无 `App.View`）；业务手动 `view.New` 构造 `*Engine` 并注入 handler；模板目录/文件可来自本地磁盘或 `fs.FS`（`go:embed`）。
> 关联文档：[web.md](web.md)、[routing.md](routing.md)、[csrf.md](csrf.md)、[session.md](session.md)

## 一句话

`view` 是**可选的 `html/template` 视图引擎**：递归加载 `.html` 模板文件，按文件名映射点分视图名，支持 `{{template}}` 包含与 `{{block}}`/`{{define}}` 布局且**每个视图独立编译**（页面定义的 block 不会泄漏到其他页面），提供 `Render`（返回字节）和 `Write`/`WriteStatus`（直接写 HTML 响应）。不内置业务/请求辅助函数，模板只拿 handler 传入的数据；CSRF token、用户信息等作为页面数据字段传入。

## 怎么用

目录结构：

```text
resources/views/
├── layouts/
│   └── base.html     # 视图名 layouts.base
├── home.html         # 视图名 home
└── users/
    └── index.html    # 视图名 users.index
```

`layouts/base.html`：

```html
<!doctype html>
<html lang="zh-CN">
<head>
    <meta charset="utf-8">
    <title>{{.Title}}</title>
</head>
<body>
    <header><a href="/">示例站点</a></header>
    <main>{{block "content" .}}{{end}}</main>
</body>
</html>
```

`home.html`：

```html
{{template "layouts.base" .}}
{{define "content"}}
<h1>{{.Title}}</h1>
<p>{{.Message}}</p>
<ul>
    {{range .Items}}<li>{{.}}</li>{{end}}
</ul>
{{end}}
```

Go 代码：

```go
env := config.NewEnv(".env")
viewCfg := view.ConfigFromEnv(env) // VIEW_PATH，默认 resources/views
if err := env.Err(); err != nil {
    return err
}

views, err := view.New(viewCfg)
if err != nil {
    return err // 模板语法错误、视图名冲突、缺失引用等在启动时报错
}

func Home(c *web.Context) (any, error) {
    page := HomePage{
        Title:   "首页",
        Message: "欢迎",
        Items:   []string{"a", "b"},
        // CSRF token 等由 handler 从对应包取得后作为页面数据传入：
        // CSRFToken: csrf.Token(c),
    }
    if err := views.Write(c, "home", page); err != nil {
        return nil, err
    }
    return nil, nil // HTML 已直接写出，不再进入 Success 封套
}

// 渲染为字节：邮件、报表、测试等
html, err := views.Render("home", page)

// 自定义模板函数（在解析模板前注册）
views, err := view.New(view.Config{
    Root: "resources/views",
    Funcs: template.FuncMap{
        "upper": strings.ToUpper,
    },
})
```

使用 `go:embed` 时把文件系统传给 `FS`，`Root` 作为 FS 内的目录前缀：

```go
//go:embed templates
var templateFiles embed.FS

views, err := view.New(view.Config{FS: templateFiles, Root: "templates"})
```

完整示例见 `examples/view/main.go`、`examples/view/templates/`。

## 配置

| 配置键 | 默认 | 说明 |
|---|---|---|
| `VIEW_PATH` | `resources/views` | 模板根目录；空串归一为默认值。仅在 `view.ConfigFromEnv` 中读取（不进入 `app` 装配） |

```go
type Config struct {
    Root  string              // VIEW_PATH，默认 resources/views；FS 非 nil 时为 FS 内前缀（可为空）
    FS    fs.FS               // 可选；非 nil 时从该 FS 读取模板（go:embed 等），nil 时使用 os.DirFS(Root)
    Funcs template.FuncMap    // 可选；解析模板前注册的自定义函数
}

func ConfigFromEnv(env *config.Env) Config
```

- `ConfigFromEnv` 只读取 `VIEW_PATH`；`Funcs` 与 `FS` 是非环境字段，保持 nil。
- `New` 在启动时加载并编译全部模板：目录不存在/不可读、模板语法错误、视图名冲突、未解析的模板引用都返回错误；错误信息包含文件/视图名。
- 不提供热重载；修改模板后需重建 `Engine`（或重启进程）。`Engine` 构造后只读，可并发用于多个请求。

## 类型与 API

```go
type Config struct {
    Root  string
    FS    fs.FS
    Funcs template.FuncMap
}

func ConfigFromEnv(env *config.Env) Config

type Engine struct{ /* 编译后的视图集合（只读） */ }

func New(cfg Config) (*Engine, error)

// 渲染为 HTML 字节；失败返回 nil + error（不返回半截 HTML）
func (e *Engine) Render(name string, data any) ([]byte, error)

// 渲染并直接写 HTTP 响应：200 或指定 status，Content-Type: text/html; charset=utf-8
// 渲染失败时响应体不写入，返回 error 交给 handler / web.Fail 处理
func (e *Engine) Write(c *web.Context, name string, data any) error
func (e *Engine) WriteStatus(c *web.Context, status int, name string, data any) error

// 是否存在名为 name 的视图
func (e *Engine) Exists(name string) bool

var ErrNotFound = errors.New("view: template not found")
```

- 视图名：模板根目录下的 `.html` 文件；相对路径（用 `/` 分隔）去掉 `.html` 后把 `/` 变成 `.`：`users/index.html` → `users.index`，`layouts/base.html` → `layouts.base`，根目录 `home.html` → `home`。模板里引用同样使用点分名：`{{template "layouts.base" .}}`。
- 只收集 `.html` 文件；文件名/目录名中除扩展名外不允许出现 `.`（避免与点分视图名混淆）；冲突视图名（如 `a/b.html` 与 `a.b.html`）在 `New` 报错。
- `FS` 非 nil 时，`Root` 是 FS 内的目录前缀（`""`/`"."` 表示 FS 根）；`New` 在该子树内递归收集模板。`FS` 为 nil 时使用 `os.DirFS(Root)`，`Root` 为空时用 `resources/views`。
- `Funcs` 在解析所有模板前注册；函数返回 error 时渲染失败并返回该错误；`Funcs` 为 nil 时只使用 `html/template` 内置函数（`and/or/eq/len/index/printf/...`）。
- 不内置 `auth`/`session`/`csrf`/资源 URL 等模板 helper；需要业务函数通过 `Funcs` 注入，需要请求数据时由 handler 组装成页面结构体传入（例如 `CSRFToken: csrf.Token(c)`、`UserID: ...`）。

## 行为规则

- **独立编译与布局**：每个视图编译到自己的私有模板集合：从该视图文件出发，递归收集它 `{{template "name" .}}`（以及布局/局部模板内再次引用）到的模板文件，加入同一集合，最后加入该视图自身文件，使视图里的 `{{define "content"}}` 覆盖布局中的 `{{block "content" .}}{{end}}` 默认内容。布局/局部模板可用标准 `{{template "..." .}}`、`{{block "..." .}}`、`{{define "..."}}` 组合；**不同页面定义的 block 互不泄漏**（`users.index` 的 `content` 不会影响 `home`）。
- **缺失与递归引用**：静态解析后仍无法解析的 `{{template}}`/`{{block}}` 引用在 `New` 返回错误；循环依赖不导致死循环（按已访问集合处理），但模板运行时的递归渲染仍可能无限递归，由模板作者负责终止条件。
- **自动转义**：使用 `html/template` 的上下文自动转义（HTML 文本、属性、URL、JS、CSS）；不要用字符串拼接绕过。可信 HTML 必须以 `template.HTML` 类型作为数据传入；`view` 不做二次过滤或 HTML 清洗。
- **数据**：每个视图接收 handler 传入的单个 `data any`，模板中以 `.` 访问；使用显式 struct（推荐，字段编译期检查）或 map。`nil` 数据允许（模板可用 `{{if .}}` 判断）。
- **渲染原子性**：`Render` 与 `Write`/`WriteStatus` 先渲染到内存缓冲，成功后才写响应；模板执行中途出错时 `Render` 返回 `nil, err`，`Write*` 不写任何响应体并返回错误，handler 可直接 `return nil, err` 走 `web.Fail`。
- **视图不存在**：`Render`/`Write*` 返回包装 `ErrNotFound` 的错误；`Exists` 返回 false。
- **响应**：`Write` 使用 HTTP 200，`WriteStatus` 使用给定 status；`Content-Type` 固定 `text/html; charset=utf-8`；直接写响应，不输出 `{code,msg,data}` 封套。调用方 handler 写出后返回 `(nil, nil)`；不要与 `Write*` 之后再让 `web.Wrap` 写 Success 混用（`Write*` 本身已写响应）。
- **并发**：`Engine` 构造后只读；`html/template` 执行并发安全；`Funcs` 中的函数由调用方保证并发安全；`Render` 每次使用独立缓冲。
- **错误文本**：包含视图名与模板执行/解析错误上下文，不包含渲染数据内容（`html/template` 错误可能包含字段名/类型，不主动转储 data）。

## 文件布局

```text
view/
├── config.go    // Config、ConfigFromEnv
├── view.go      // Engine、New、Render/Write/WriteStatus/Exists、ErrNotFound
├── compile.go   // 文件扫描、视图名映射、引用闭包、私有模板集合编译
└── *_test.go
```

示例：`examples/view/main.go`、`examples/view/.env.example`、`examples/view/templates/layouts/base.html`、`examples/view/templates/home.html`。

## 边界与不做

- 不进入 `app` 装配，不提供 `App.View`；不绑定特定路由/响应对象，业务在 handler 里调用 `Write` 或把 `Render` 结果用于邮件/报表。
- 不造新模板语法：只使用标准 `html/template`；不实现 Laravel 风格的点路径表达式、组件、插槽、组件属性合并、Vite/asset/route/auth/session/csrf 内置 helper。
- 不提供 `text/template`/纯文本渲染、Markdown 渲染、HTML 清洗/白名单；需要可信 HTML 时由业务转换并传 `template.HTML`。
- 不做模板热重载/文件监听；生产与开发都在 `New` 时加载，修改后重启/重建。
- 不自动注入请求上下文；所有请求相关数据由 handler 显式传入，避免 `view` 依赖 `session`/`csrf`/`auth` 等可选包。
- 不处理静态资源托管、缓存头/ETag、压缩、流式渲染（先完整渲染再写）。
- 不限制模板大小/数量；不缓存渲染结果（缓存属 `cache` 包）。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 配置与构造 | `ConfigFromEnv` 读取 `VIEW_PATH`（默认 `resources/views`，显式空串归一默认）；`New` 在目录不存在、文件语法错误、视图名冲突、缺失模板引用时返回含文件/视图名的错误；`FS` 模式按 `Root` 前缀加载 `go:embed` 模板；`Funcs` 在解析前注册 | `go test -count=1 -v ./view -run '^TestNew$'` |
| 渲染与转义 | `Render` 输出正确 HTML；HTML/属性/URL/JS/文本自动转义；`template.HTML` 原样输出；struct 与 map 数据、`nil` 数据、循环/条件/内置函数；自定义 `Funcs` 正常调用且函数返回错误时渲染失败 | `go test -count=1 -v ./view -run '^TestRender$'` |
| 布局与独立编译 | 布局 `{{block "content"}}` 默认内容与页面 `{{define "content"}}` 覆盖正确；多个页面定义同名 block 互不泄漏；嵌套包含部分模板；缺失引用与循环引用处理；`Exists` 正确 | `go test -count=1 -v ./view -run '^TestLayouts$'` |
| HTTP 写出 | `Write` 写 200 + `text/html; charset=utf-8`；`WriteStatus` 写指定状态码；渲染失败时不写响应体并返回错误；视图不存在返回 `ErrNotFound`；handler 直接写响应后返回 `(nil,nil)` 不再输出封套 | `go test -count=1 -v ./view -run '^TestWrite$'` |
| 错误与并发 | 渲染错误文本含视图名/模板错误且不转储数据值；并发 `Render`/`Write`（`go test -race ./view`）通过 | `go test -count=1 -v ./view -run '^TestErrors$'`；`go test -race -count=1 ./view -run '^TestRender$'` |
| 示例构建 | `examples/view/main.go` 可编译并能渲染模板目录（包实现后） | `go build -o /dev/null ./examples/view` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-06 全部采用默认值）。

| ID | 默认决策 |
|---|---|
| Q-01 | 包名 `view`（避免与标准库 `template` 冲突），基于 `html/template`；不进入 `app` 装配，业务手动 `view.New` 注入 handler |
| Q-02 | 模板命名：`.html` 递归收集，相对路径去扩展名后 `/`→`.`（`users/index.html` → `users.index`）；只支持 `.html`，文件名段不含额外 `.`，冲突在 `New` 报错；不热重载 |
| Q-03 | 每个视图独立编译其模板引用闭包，布局用标准 `{{template}}`/`{{block}}`/`{{define}}`，页面 block 互不泄漏；缺失引用在 `New` 报错 |
| Q-04 | API：`view.New(Config) (*Engine, error)`、`Engine.Render(name, data)` 返回字节、`Write`/`WriteStatus` 直接写 HTML 响应、`Exists`、`ErrNotFound`；渲染到缓冲后一次写出，错误时不写半截响应 |
| Q-05 | 配置 `VIEW_PATH=resources/views`（仅 `ConfigFromEnv` 读取）；`Config.FS` 支持 `go:embed`（`Root` 为 FS 内前缀）；不引入其他 `VIEW_*` 键 |
| Q-06 | 不内置业务/请求模板函数（csrf/session/auth/route/asset 等），只接受 `Config.Funcs`；CSRF token 等作为页面数据传入；不做 `text/template`、Markdown、HTML 清洗、静态资源或热重载 |
