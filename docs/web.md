# web 设计（gin 增强封装）

> 状态：已实现｜日期：2026-12-22
> 用法示例：`examples/http/main.go`、`examples/routing/main.go`
> 包路径：`github.com/yekern/gin-simple-framework/web`
> 关联文档：[routing.md](routing.md)、[validation.md](validation.md)、[i18n.md](i18n.md)

## 一句话

gin 只负责底层路由、参数提取、绑定和运行；`web` 包补四样东西：增强的 `Context`、`DataHandlerFunc` + `Wrap`、原生中间件兼容、把 `validation` / `i18n` 接进绑定错误分类与响应；外加一个负责监听/优雅停机的 `Server`。路由注册/Engine 封装拆到 `routing` 包（见 [routing.md](routing.md)），`web` 不 import `routing`。

## 类型与 API

### Context

```go
type Context struct {
    *gin.Context
    debug  bool         // WrapOptions.Debug；WrapMiddleware 创建时为 false
    logger *slog.Logger // WrapOptions.Logger；nil 时 slog.Default()
}

func (c *Context) Success(data any)
func (c *Context) Fail(err error)
func (c *Context) BindAndValid(req any) bool
func (c *Context) UserID() uint64
```

- 嵌入 `*gin.Context`：`Param`、`Query`、`Header`、`ShouldBindJSON`、`JSON`、`File`、`Set/Get`、`Abort/Next` 等原生方法直接可用。
- `Success(data)`：写 HTTP 200，JSON `{"code":0,"msg":"success","data":data}`。
- `Fail(err)`：写 HTTP 200，JSON `{"code":<业务码>,"msg":"<消息>","data":null}`；分类见“响应与错误”。错误分类命中 `context.DeadlineExceeded` → `50400`、`*http.MaxBytesError` → `41300`；日志用 `c.logger`（带 `request_id`，若有）写入，未知错误/5xx BizError `error`、4xx BizError `warn`，不回显原始错误到 release 响应。
- `BindAndValid(req)`：调用 gin `ShouldBind`（按 Content-Type 自动选 JSON/query/form）；失败时校验错误经 `validation.Translate` 映射为 42200、绑定格式错误映射为 40000，调 `Fail` 并返回 false；成功返回 true、不写响应。控制器也可以直接用 `ShouldBindJSON` 并 `return nil, err`，`Wrap` → `Fail` 走同一套分类与翻译（详情见 [validation.md](validation.md)）。
- `UserID()`：读 gin 上下文 `user_id`（认证中间件写入，uint64）；没有或类型不对返回 0。
- 请求结束后不能把 `*Context` 带到 goroutine 里继续用（gin 的池化生命周期）。

### BizError

```go
type BizError struct {
    Code  int
    Msg   string
    Cause error
}

func NewBizError(code int, msg string) *BizError
func (e *BizError) Error() string
func (e *BizError) Unwrap() error // 返回 Cause
```

业务错误用它返回（如 `web.NewBizError(10001, "用户名已存在")`）；普通 `errors.New` / 数据库错误等视为未知异常。

### Handler 与 Wrap

```go
type DataHandlerFunc func(c *Context) (any, error)

type WrapOptions struct {
    Debug  bool         // true 时 Fail 对未知错误可回显 err.Error()
    Logger *slog.Logger // nil 用 slog.Default()
}

func Wrap(h DataHandlerFunc) gin.HandlerFunc                       // 等价 WrapWith(h, WrapOptions{})
func WrapWith(h DataHandlerFunc, opts WrapOptions) gin.HandlerFunc // routing.New 用 {Debug: cfg.Debug, Logger: cfg.Logger}
```

`Wrap`/`WrapWith` 行为：

1. 构造 `ctx := &Context{Context: gc, debug: opts.Debug, logger: opts.Logger}`（logger 为 nil 用 `slog.Default()`），调用 `h(ctx)`。
2. 返回 error → `ctx.Fail(err)`，结束。
3. 返回 nil error 且 `gc.Writer.Written()` 为 false → `ctx.Success(data)`。
4. `h` 已经自己写过响应（`c.File` / `c.Redirect` / `c.JSON` 等）→ 不再写 Success；这种 handler 返回 `(nil, nil)`。

`WrapMiddleware` 创建的 `*Context` 不携带 Debug（默认 false），logger 用 `slog.Default()`；中间件应返回 `BizError` 表达业务错误，未知错误不向客户端回显原文。

### 配置（web.Config）

```go
type Config struct {
    Debug          bool                  // 全局 APP_DEBUG；默认 false
    Logger         *slog.Logger          // 可选（非 env）；nil 时用 slog.Default()
    Server         ServerConfig          // 传给 web.NewServer
    TrustedProxies []string              // 空 = 不信任代理；HTTP_TRUSTED_PROXIES，逗号分隔
    BodyLimit      int64                 // HTTP_BODY_LIMIT，默认 1048576；0 禁用，负值记错回退默认
    Validator      *validation.Validator // 可选（非 env）；nil 时 routing.New 创建默认 validator（内置规则 + zh-CN）
}

func ConfigFromEnv(env *config.Env) Config // Debug 读 config.AppFromEnv(env).Debug；TrustedProxies 读 HTTP_TRUSTED_PROXIES；BodyLimit 读 HTTP_BODY_LIMIT；Server 段读 HTTP_*（不含代理）
```

- `web.Config` 是 web 协议栈的配置分组：`web.NewServer` 用 `Server` 段；`routing.New(cfg)` 用 `Debug`/`Logger`/`TrustedProxies`/`Validator` 创建 Engine（见 [routing.md](routing.md)）；`app.New` 把 `BodyLimit` 挂到默认根中间件链。`ServerConfigFromEnv(env)` 只读 `ServerConfig` 字段（Addr/超时），不读 `HTTP_TRUSTED_PROXIES` 和 `APP_DEBUG`。
- 不再有 `HTTP_MODE`；调试行为只由全局 `APP_DEBUG`（`Debug`）控制：`false` 时未知错误响应只返回通用消息、gin 为 `ReleaseMode`；`true` 时未知错误响应可带 `err.Error()`、gin 为 `DebugMode`。日志级别由 `LOG_LEVEL` 独立控制，与 `APP_DEBUG` 无关；SQL/Redis 调试也读同一个 `APP_DEBUG`，见 [config.md](config.md)「调试开关」。

### 路由在 routing 包

`web` 不提供路由注册/Engine；路由能力（`Engine`、`RouterGroup`、`Route`、参数约束、资源路由、命名路由/URL、Fallback、404/405、`Without`、`Build`）拆到独立包 `routing`，依赖方向 `routing → web`。用法示例：

```go
cfg := web.ConfigFromEnv(env)
cfg.Validator = v
r, err := routing.New(cfg)

api := r.Group("/api/v1").Name("api.")
api.GET("/users/:id", GetUser).Where("id", routing.Number).Name("users.show")
srv := web.NewServer(r, cfg.Server)
```

### 中间件

```go
// 1) 原生/第三方 gin 中间件：直接 Use / Group
r.Use(rateLimit) // 任意 gin.HandlerFunc
api.Group("/user", rateLimit)

// 2) 写增强 Context 的中间件：用 WrapMiddleware 转一下
type MiddlewareFunc func(c *Context)

func WrapMiddleware(m MiddlewareFunc) gin.HandlerFunc
```

业务中间件写法：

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

- `WrapMiddleware` 把 `*gin.Context` 包成 `*Context` 传给 `m`，与原生中间件共享同一个 gin 上下文。
- 对外中间件签名保持 `gin.HandlerFunc`，第三方 gin 中间件直接可用。路由组需要排除个别路由的中间件时用 `routing.RouterGroup.UseNamed(name, mw...)` 注册，再用路由/组的 `Without(name)` 排除（见 [routing.md](routing.md)）。
- `CORS` 不自己实现，薄封装第三方 `github.com/gin-contrib/cors` + 环境变量配置/校验，见下节。
- `Locale(translator *i18n.Translator) gin.HandlerFunc`：读请求 `Accept-Language`，用 `translator.ResolveAcceptLanguage` 得到 locale，`i18n.WithLocale` 写进 `c.Request.Context()`；可选挂载，不挂时使用 validator 默认 locale。`translator` 为 nil 时什么都不做，不发错误。

内置中间件（全部原生 `gin.HandlerFunc`，按需 `r.Use`/`UseNamed`；`Recovery` 由 `routing.New` 默认安装）：

| 中间件 | 签名/默认 | 行为 |
|---|---|---|
| `Recovery(logger ...*slog.Logger)` | logger 省略用 `slog.Default()`；`routing.New` 传 `cfg.Logger` | recover panic；记 `error` 日志（`component=http`、`request_id`、`panic`、`stack`）；未写响应时输出 `50000` 封套，已写则只记录并 Abort；不退出进程 |
| `RequestID()` | 无参数 | 读请求 `X-Request-ID`（合法：1–128 位 `[A-Za-z0-9._-]`）否则随机 16 字节 hex 生成；写回响应头 `X-Request-ID`、gin key `request_id`，并用 `logging.Into` 把带 `request_id` 的 logger 放进 `c.Request.Context()`（已有 logger 优先，否则 `slog.Default()`） |
| `AccessLog(logger *slog.Logger)` | logger nil 用 `slog.Default()` | `c.Next()` 后写一条访问日志：`component=http`、`request_id`、`method`、`path`、`status`、`duration`、`client_ip`；status≥500 用 `error`，≥400 用 `warn`，其余 `info` |
| `BodyLimit(n int64)` | `n<=0` 不限制 | 已知 `Content-Length > n` 立即 `Fail(BizError{Code:41300,"请求体过大"})` 并 Abort；否则把 body 包成 `http.MaxBytesReader`，读取超限时 `Fail` 分类为 `41300`；不吞掉正常 body |
| `Timeout(d time.Duration)` | `d<=0` 不限制 | 用 `context.WithTimeout` 替换 `c.Request` 的 ctx 后 `c.Next()`；handler 返回后若 `ctx.Err()==context.DeadlineExceeded` 且未写响应 → `Fail(BizError{Code:50400,"请求超时"})`；已写响应则记 warn（`phase=timeout`）不改写；不强制杀 goroutine，handler 必须尊重 `ctx`；`Fail` 收到 `context.DeadlineExceeded` 也映射 `50400` |

### CORS 跨域中间件

跨域直接用 gin 社区的 `github.com/gin-contrib/cors`，`web` 只包一层：从 env 读配置、校验、映射成 `cors.Config`，返回 `gin.HandlerFunc`，不重写预检/来源匹配逻辑。也可以不经过 `web.CORS`，直接把 `cors.New(...)` 传给 `r.Use`（原生 `gin.HandlerFunc` 兼容）。

```go
type CORSConfig struct {
    AllowedOrigins   []string      // CORS_ALLOWED_ORIGINS，逗号分隔；"*" = 允许所有来源；默认空 = 不启用 CORS
    AllowedMethods   []string      // CORS_ALLOWED_METHODS；默认 GET,POST,PUT,PATCH,DELETE,OPTIONS,HEAD
    AllowedHeaders   []string      // CORS_ALLOWED_HEADERS；默认 Origin,Content-Type,Accept,Authorization,X-Request-ID
    ExposedHeaders   []string      // CORS_EXPOSED_HEADERS；默认空
    AllowCredentials bool          // CORS_ALLOW_CREDENTIALS；默认 false
    MaxAge           time.Duration // CORS_MAX_AGE；默认 12h
    AllowWildcard    bool          // CORS_ALLOW_WILDCARD；默认 false，允许 https://*.example.com 这类模式
    AllowOriginFunc  func(origin string) bool // 代码自定义来源校验（env 无法配置）；非 nil 时优先于 AllowedOrigins
}

func CORSConfigFromEnv(env *config.Env) CORSConfig // 读 CORS_* 组，缺省填默认值；解析错误与语义错误（负 MaxAge、*+credentials、开启 CORS_ALLOW_WILDCARD 时多通配、非法来源）记入 env.Err()（键名可定位），非法值保留供 Validate/CORS 拒绝
func (c CORSConfig) Validate() error             // 校验冲突/非法值
func CORS(cfg CORSConfig) (gin.HandlerFunc, error) // 校验并映射到 cors.New(cors.Config{...})
```

```dotenv
CORS_ALLOWED_ORIGINS=https://app.example.com,https://admin.example.com
CORS_ALLOWED_METHODS=GET,POST,PUT,PATCH,DELETE,OPTIONS,HEAD
CORS_ALLOWED_HEADERS=Origin,Content-Type,Accept,Authorization,X-Request-ID
CORS_EXPOSED_HEADERS=X-Request-ID
CORS_ALLOW_CREDENTIALS=true
CORS_MAX_AGE=12h
CORS_ALLOW_WILDCARD=false
```

```go
corsCfg := web.CORSConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}
corsMW, err := web.CORS(corsCfg)
if err != nil {
    return err
}
// 挂在全局，且要在 404/405 之前生效；预检 OPTIONS 不进入业务路由
r.Use(web.RequestID(), web.AccessLog(logger), corsMW, web.Locale(tr))
```

规则：

- `CORS_ALLOWED_ORIGINS` 为空且 `AllowOriginFunc == nil`：**CORS 关闭**，`web.CORS` 返回放行的 no-op 中间件（不写任何 CORS 响应头；同源请求不受影响；跨域预检不会由 CORS 处理，按未匹配路由走 404/405）；
- 启用后预检 `OPTIONS` 由 `gin-contrib/cors` 直接响应（不进入统一封套和业务 handler）：合法来源返回 `204` 并带 `Access-Control-Allow-*` 头，不允许的来源预检返回 `403`；普通响应按来源补 CORS 头并带 `Vary: Origin`；
- `AllowedOrigins` 含 `"*"`：允许所有来源（映射为 `AllowAllOrigins`）；此时 `AllowCredentials=true` 是非法配置，`Validate`/`CORS` 返回 error（浏览器不允许 `*` + 凭证）；
- `AllowCredentials=true` 时必须列明确来源（不能用 `"*"`）；`AllowOriginFunc` 非 nil 时优先于 `AllowedOrigins`，可自行做白名单判断；
- `AllowWildcard=true` 才启用子域通配（如 `https://*.example.com`），默认 false 避免误放开；对 `https` 等显式协议/端口逐项比较；
- `CORS_ALLOWED_METHODS`/`CORS_ALLOWED_HEADERS`/`CORS_EXPOSED_HEADERS` 逗号分隔、去空白、丢空项；方法统一转大写；`CORS_MAX_AGE` 用 `time.ParseDuration`，负数 `Validate` 报错，0 表示不缓存预检；
- `CORSConfigFromEnv` 把解析错误与语义错误（负 `MaxAge`、`*`+credentials、开启 `CORS_ALLOW_WILDCARD` 时的多个通配、非法来源）记入 `env.Err()`（键名 `CORS_MAX_AGE`/`CORS_ALLOWED_ORIGINS`），同时保留非法值供 `Validate`/`CORS` 拒绝；`Validate`/`CORS` 对直接构造配置的校验不变；`CORS` 校验失败返回 error，不 panic；启动装配阶段失败直接退出（`app.New` 在 `Options.Packages.Configure` 与内置模块装配前失败）；
- 中间件处理失败（来源不允许）时不要套业务封套；它是协议层响应，与静态/流式响应同类例外；
- 建议全局挂载且放在 `RequestID`/`AccessLog` 之后、路由业务处理之前；如需只对部分路由开放，可用 `api := r.Group("/api/v1").UseNamed("cors", corsMW)` 在需要的组上挂载（可被单条路由 `Without("cors")` 排除）；
- 依赖固定在 `go.mod`；不自己实现 origin 解析、预检、`Vary` 等逻辑。

### 校验与多语言（validation / i18n）

校验规则、自定义规则、错误翻译和消息文件独立成两个包，web 只负责把错误映射成响应码：

- [validation.md](validation.md)：`validation.New(...)`（`binding` tag、`mobile`/`id_card`、`Register` 自定义规则、`Validate`/`Errors`、`InstallGin`、`Translate`），错误结构 `*validation.Errors`，消息按 `Field: Message` 用 `; ` 拼接；
- [i18n.md](i18n.md)：`i18n.Translator`（`Add`/`AddMap`/`Translate`/`ResolveAcceptLanguage`、context locale），`APP_LOCALE`/`APP_FALLBACK_LOCALE`。

Web 内部分类规则（`Fail` / `BindAndValid`）：

- `validation.Translate(ctx, err)` 成功 → 校验错误，`BizError{Code: 42200, Msg: errors.Error()}`；消息语言取 `c.Request.Context()` 里的 locale（`web.Locale` 中间件设置；没有则 validator 默认 locale）；
- 非法 JSON、类型不匹配、空 body（`EOF` / `json.SyntaxError` / `json.UnmarshalTypeError` 等）→ `BizError{Code: 40000, Msg: "请求参数格式错误"}`；
- `*BizError` 原样使用；其它 error 走未知异常（50000，`APP_DEBUG=true` 时带原文、false 只回通用消息，日志保留 cause）；
- `validation.Translate` 返回 false 且不是绑定格式错误时，按未知错误处理，不会被误判成校验错误。

`routing.New(cfg)` 已负责 `validation.InstallGin`（`web.Config.Validator`），控制器只需要：

```go
type CreateUserReq struct {
    Username string `json:"username" binding:"required"`
    Mobile   string `json:"mobile" binding:"required,mobile"`
}

func CreateUser(c *web.Context) (any, error) {
    var req CreateUserReq
    if err := c.ShouldBindJSON(&req); err != nil {
        return nil, err // Fail：校验错误 42200（按请求 locale 翻译） / 格式错误 40000
    }
    return UserResp{UserID: 1001, Username: req.Username}, nil
}
```

旧入口 `web.InitValidator`、`web.RegisterValidation`、`web.TranslateValidError` 已删除，迁移到 `validation` 包（`validation.New` / `Register` / `InstallGin` / `Translate`），不留别名。

### 响应与错误

成功：

```json
{"code":0,"msg":"success","data":{"user_id":1001,"username":"tom"}}
```

失败（封套响应 HTTP 状态恒为 200；例外：CORS 预检由中间件直接返回 204/403、raw `Handle`、文件下载/流式响应由处理器自行写状态）：

```json
{"code":42200,"msg":"mobile: 手机号格式不正确","data":null}
{"code":10001,"msg":"用户名已存在","data":null}
{"code":50000,"msg":"系统内部错误","data":null}
```

`Fail(err)` 分类顺序：

1. `*http.MaxBytesError`（`errors.As`）→ `41300`（请求体过大）；`errors.Is(err, context.DeadlineExceeded)` → `50400`（请求超时）；
2. 校验错误 → `validation.Translate` 命中，`42200`（消息为翻译后的 `字段: 说明`，用 `; ` 连接）；绑定格式错误（非法 JSON、类型不匹配、空 body 等）→ `40000`；
3. `errors.As(err, &*BizError)` → 用它的 `Code`/`Msg`；
4. 其他错误 → `50000`：`Config.Debug`（`APP_DEBUG`）为 false 时返回通用消息，为 true 时可带 `err.Error()`；日志保留真实错误与 `request_id`。

- 写响应前检查 `c.Writer.Written()`：已写出则只记 warn，不重复写。
- 默认业务码：`0` 成功、`40000` 请求格式错误、`41300` 请求体过大、`42200` 校验失败、`40100` 未认证（约定）、`50400` 超时、`50000` 内部错误；路由相关 `40400`/`40500` 见 [routing.md](routing.md)；业务自定义从 `10000` 起（如 `10001`）。
- 未知错误文案由 `Config.Debug`（全局 `APP_DEBUG`）决定：true 可带 `err.Error()`，false 只返回通用消息；`Fail` 日志级别固定：未知错误/5xx `error`，4xx `warn`。

### Server

```go
type ServerConfig struct {
    Addr              string        // 由 HTTP_HOST + HTTP_PORT 拼接，默认 ":8080"
    ReadHeaderTimeout time.Duration // 读请求头超时，默认 10s
    ReadTimeout       time.Duration // 读完整请求（含请求体）超时，默认 30s
    IdleTimeout       time.Duration // keep-alive 空闲超时，默认 2m
    ShutdownTimeout   time.Duration // 优雅停机等待上限，默认 10s
    Logger            *slog.Logger  // 默认 slog.Default()
}

func ServerConfigFromEnv(env *config.Env) ServerConfig

type Server struct {
    *http.Server
}

func NewServer(handler http.Handler, cfg ServerConfig) *Server
func (s *Server) Run(ctx context.Context) error               // 监听 s.cfg.Addr + 信号处理 + Serve
func (s *Server) Serve(ctx context.Context, ln net.Listener) error // 使用已创建 listener（测试可传 127.0.0.1:0）
func (s *Server) Shutdown(ctx context.Context) error
```

- `ConfigFromEnv` 读取：`Debug` 来自 `config.AppFromEnv(env).Debug`（`APP_DEBUG`，默认 false）；`TrustedProxies` 读 `HTTP_TRUSTED_PROXIES`；`BodyLimit` 读 `HTTP_BODY_LIMIT`（默认 1048576 字节，`0` 禁用，负值/非法值记录到 `env.Err()` 并回退默认）；`Server` 段读 `HTTP_HOST`（默认空，表示所有网卡）与 `HTTP_PORT`（默认 8080，范围 0–65535，用 `net.JoinHostPort` 拼成 `ServerConfig.Addr`，如 `:8080` 或 `127.0.0.1:9090`）、`HTTP_READ_HEADER_TIMEOUT`（10s）、`HTTP_READ_TIMEOUT`（30s）、`HTTP_IDLE_TIMEOUT`（2m）、`HTTP_SHUTDOWN_TIMEOUT`（10s）；缺省用默认值，非法端口或时长记录到 `env.Err()` 并回退默认；四个超时键的 `0` 或负值同样记录 `must be positive` 到 `env.Err()` 并回退默认。`cfg.Server` 可直接传给 `NewServer`；`ServerConfigFromEnv(env)` 只读 server 段（不读代理/调试）。
- `NewServer(handler, cfg)` 把 `ReadHeaderTimeout`/`ReadTimeout`/`IdleTimeout` 原样写入 `http.Server`，`ShutdownTimeout` 原样存入 `Server.cfg`；仅 `Addr` 为空时回退 `:8080`、`Logger` 为 nil 时用 `slog.Default()`，不再把显式 `0` 超时静默替换为默认（`http.Server` 的 `0` 表示该超时不启用；`ShutdownTimeout=0` 表示停机立即强制关闭）。需要默认值请用 `ServerConfigFromEnv`。
- `ReadTimeout` 约束读取完整请求（请求头 + 请求体）的时长，填补慢速请求体不受 `ReadHeaderTimeout` 约束的缺口；`HTTP_READ_TIMEOUT` 默认 30s。
- `Run(ctx)`：先 `net.Listen`（端口占用等错误直接返回）→ `Serve(ctx, ln)`；`Serve` 在开始监听前检查 handler 是否实现 `interface{ Build() error }`（如 `*routing.Engine`），返回错误则不监听、不调用 Serve；然后注册 `SIGINT/SIGTERM`（只有 `Run` 注册；`Serve` 仅响应 ctx）→ 服务；收到取消后停止接收新请求，最多等 `ShutdownTimeout` 让在途请求结束；超时则强制 `Close` 并返回错误；全部正常结束返回 nil；日志带 `component=http`。测试用 `Serve(ctx, ln)` 可安全用 `ctx` 取消并获取 `ln.Addr()`，不需要发进程信号。
- `Shutdown(ctx)` 直接转发底层 `http.Server.Shutdown`；`Server.Server` 字段可访问标准库 `*http.Server`。
- 不设置默认 `WriteTimeout`（`http.Server` 默认 `0` = 不启用；上传/流式响应可能较长）；`ServerConfig` 没有 `WriteTimeout` 字段，需要时通过嵌入的 `*http.Server` 设置（如 `srv.Server.WriteTimeout = 30 * time.Second`）。
- 不在库里调用 `os.Exit`。

## 文件布局

```text
web/
├── config.go      // Config、ConfigFromEnv、HTTP_* 环境变量、代理
├── context.go     // Context、Success/Fail、UserID、BindAndValid
├── error.go       // BizError、业务码、错误分类（validation.Translate → 42200；绑定格式错误 → 40000）
├── handler.go     // DataHandlerFunc、Wrap、WrapWith/WrapOptions
├── middleware.go  // MiddlewareFunc、WrapMiddleware、内置中间件、Locale(tr)
├── cors.go        // CORSConfig、CORSConfigFromEnv、Validate、CORS（薄封装 gin-contrib/cors）
├── server.go      // Server、ServerConfig、ServerConfigFromEnv
└── *_test.go
```

路由相关文件（`engine.go`/`group.go`/`route.go`/`constraint.go`/`resource.go`）在 `routing` 包，见 [routing.md](routing.md)。

示例应用：`examples/http/main.go`。

## 边界与不做

- 边界：客户端断开时 ctx 取消；响应已写后出错只记日志；`Context` 不跨 goroutine；不重写 gin 路由/会话生命周期；路由增强（命名/约束/资源/404/405/Fallback/Without/Build）在 `routing` 包，见 [routing.md](routing.md)。
- 本期不做：OpenAPI 生成、模板渲染、GraphQL、网关；资源级授权（`Policy`/`Gate`、`Require`/`RequireType` 中间件）由可选独立包 [`policy`](policy.md) 提供（依赖 `web` 与 `auth`）；认证由 [`auth`](auth.md) 包提供。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 成功封套与 Wrap | `Wrap` 返回 `(data,nil)` 自动 `{"code":0,"msg":"success","data":...}`；返回 error 自动 Fail；已写响应不重复写；`(nil,nil)` 未写响应输出 `data:null` | `go test ./web -run TestWrap` |
| BizError / 未知错误 / 映射 | 命中 BizError 用其 code/msg；`errors.New` 走 50000；release 不泄漏原文；`context.DeadlineExceeded` → 50400；`*http.MaxBytesError` → 41300；日志带 cause/request_id，5xx error、4xx warn | `go test ./web -run TestFail` |
| 绑定成功/失败 | `ShouldBindJSON` 合法成功；校验失败 42200 + validator 翻译消息 + json 字段名；非法 JSON/空 body/类型错误 40000；`BindAndValid` 返回 false 且只写一次响应；非校验错误不误判 42200 | `go test ./web -run TestValidation` |
| Locale 中间件 | `web.Locale(tr)` 按 `Accept-Language` 设置请求 locale，校验错误按该语言输出；无 header 用默认；中间件缺失时用 validator 默认 locale；`tr==nil` 不报错 | `go test ./web -run TestLocale` |
| Context 兼容 | 嵌入的 `Param/Query/Header/File/JSON` 等 gin 方法直接可用；`WrapWith(Debug)` 控制原文回显；`WrapMiddleware` 默认 Debug=false | `go test ./web -run TestContext` |
| Recovery/RequestID/AccessLog | Recovery 捕获 panic 写 error 日志（panic/stack）并返回 50000，已写响应不改写；RequestID 复用合法请求头/非法或缺失生成、回写响应头、context 带 request_id；AccessLog 输出字段与 4xx/5xx 级别正确 | `go test ./web -run TestMiddleware` |
| BodyLimit/Timeout | `BodyLimit(n)` 对 Content-Length 超限立即 41300、未知长度读取超限经 MaxBytesError 映射 41300；`Timeout(d)` 的 ctx 截止且未写响应→50400、已写不改写、handler 返回 DeadlineExceeded→50400；`d<=0` no-op | `go test ./web -run TestLimitTimeout` |
| BodyLimit 配置 | `HTTP_BODY_LIMIT` 默认 1048576；`0` 禁用；正数生效；负值/非法值记入 `env.Err()` 并回退默认 | `go test ./web -run TestBodyLimitConfig` |
| CORS | `CORSConfigFromEnv` 读取 CORS_* 与默认值，非法 bool/duration 与语义错误（负 MaxAge、`*`+credentials、开启 `CORS_ALLOW_WILDCARD` 时多通配、非法来源）进 `env.Err()`（键名可定位），非法值保留供 `Validate`/`CORS` 拒绝；`CORS` 校验 `*`+credentials、负 MaxAge 返回 error；允许来源预检 204 带 CORS 头、不允许预检 403；普通请求带 `Vary: Origin`；`*` 允许所有来源（credentials 时拒绝）；`AllowOriginFunc` 优先；`AllowWildcard` 模式生效；AllowedOrigins 空返回 no-op（无 CORS 头）；CORS 挂在全局时不拦截普通请求，错误响应不被改写 | `go test ./web -run '^(TestCORS\|TestCORSConfigFromEnvValidation)$'` |
| CORS 配置校验 | 负 `MaxAge` 记 `CORS_MAX_AGE`；`*`+credentials、开启 `CORS_ALLOW_WILDCARD` 时的多通配、非法来源记 `CORS_ALLOWED_ORIGINS`；非法值保留导致 `Validate`/`CORS` 仍失败；关闭/合法配置（显式来源+credentials、`*` 无 credentials、通配模式）不记错 | `go test -count=1 -v ./web -run '^TestCORSConfigFromEnvValidation$'` |
| Server 与停机 | `Run` 端口占用返回错误；`Serve(ctx, ln)` 使用 `127.0.0.1:0` 可测取消后等待在途请求、超时返回错误；handler 实现 `Build() error` 且失败时不监听；`httptest` 直接测 Engine | `go test ./web -run TestServer` |
| Server 读超时 | `ReadTimeout` 写入 `http.Server`，只发请求头的慢速请求体在超时后读取失败并返回，不再无限等待 | `go test ./web -run TestServerReadTimeout` |
| 超时配置语义 | 四个 `HTTP_*_TIMEOUT` 缺省用默认值；`0`/负值/非法值记 `env.Err()` 并回退默认（`0`/负值错误含 `must be positive`）；`NewServer` 原样写入显式超时（含 `0`）不静默替换 | `go test ./web -run TestServerTimeoutSemantics` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 业务码数字 | 0 成功、40000 格式、41300 请求体过大、42200 校验、40100 未认证、50400 超时、50000 内部；路由相关 40400/40500 见 [routing.md](routing.md)；业务码自定义从 10000 起 |
| 校验语言 | 由 `validation` + `i18n` 负责：默认 `APP_LOCALE=zh-CN`，回退 `APP_FALLBACK_LOCALE=en`；web 提供 `web.Locale(tr)` 中间件按 `Accept-Language` 切换 |
| 校验失败消息 | `msg` = `validation.Errors.Error()`：所有字段错误（`字段: 说明` 用 `; ` 连接），`data=null`；规则与消息见 [validation.md](validation.md) |
| 未知错误文案 | 由 `APP_DEBUG`（`Config.Debug`）决定：true 可带原文，false 通用消息；日志始终保留真实错误 |
| 默认开关 | 只有 `APP_DEBUG`：默认 false → gin ReleaseMode；本地开发设 `APP_DEBUG=true` → gin DebugMode；不再有 `HTTP_MODE`/test 模式 |
| 可信代理 | `HTTP_TRUSTED_PROXIES` 默认空（不信任代理），与 gin `SetTrustedProxies` 对应 |
| HTTP 配置键 | `HTTP_HOST`、`HTTP_PORT`、`HTTP_READ_HEADER_TIMEOUT`（10s）、`HTTP_READ_TIMEOUT`（30s）、`HTTP_IDLE_TIMEOUT`（2m）、`HTTP_SHUTDOWN_TIMEOUT`（10s）、`HTTP_BODY_LIMIT`（1048576 字节，`0` 禁用）、`HTTP_TRUSTED_PROXIES`（监听地址由 `HTTP_HOST` + `HTTP_PORT` 拼接，不再使用 `HTTP_ADDR`；调试读全局 `APP_DEBUG`，无 `HTTP_MODE`；四个超时键 `0`/负值记错回退默认） |
| CORS | 第三方 `github.com/gin-contrib/cors` 实现，`web.CORS(CORSConfig)` 薄封装并返回 `(gin.HandlerFunc, error)`；配置键 `CORS_ALLOWED_ORIGINS`（默认空=关闭）、`CORS_ALLOWED_METHODS`、`CORS_ALLOWED_HEADERS`、`CORS_EXPOSED_HEADERS`、`CORS_ALLOW_CREDENTIALS`、`CORS_MAX_AGE`、`CORS_ALLOW_WILDCARD`；`CORSConfigFromEnv` 将解析错误与语义错误记入 `env.Err()`（键名可定位），`Validate`/`CORS` 校验冲突；不自定义实现 CORS 协议 |
