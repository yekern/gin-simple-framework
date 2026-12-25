# httpclient 设计（轻量出站 HTTP 客户端）

> 状态：已实现｜日期：2026-12-24
> 用法示例：`examples/httpclient/main.go`（无 `.env.example`，直接在示例目录 `go run .`）
> 包路径：`github.com/yekern/gin-simple-framework/httpclient`
> 底层依赖：标准库 `net/http`（不新增第三方依赖）
> 模块装配：不进入 `app` 装配；不读取任何 `.env` / 环境变量键；业务 `httpclient.New(...)` 构造并注入
> 关联文档：[logging.md](logging.md)、[configuration.md](configuration.md)、[manual.md](manual.md)
> 确认与实现：2026-12-24 用户按默认决策确认 Q-01～Q-04（见文末「默认决策（已确认）」）；阶段 34（T166–T169）已实现并归档，验收结果见「验收」。

## 一句话

`httpclient` 是**轻量的出站 HTTP 便利客户端**：封装标准库 `net/http` 的样板代码，业务调用第三方 API 时直接 `Get`/`Post`/`Put`/`Patch`/`Delete` 收发 JSON，或用小 `Request` 构建器设置请求头、query 与自定义 body；提供默认 10s 超时、可选幂等重试、非 2xx `*Error`（状态码 + 截断响应体）和 debug 日志。**不读 `.env` 配置、不做域名白名单/SSRF 防护/自定义重定向策略**（沿用标准库 `net/http` 默认行为），也不做熔断、限流、缓存、OAuth 签名或流式下载 API。

## 怎么用

```go
// 零配置即可用：默认超时 10s、不重试、日志用 slog.Default()
client := httpclient.New()

// 需要时用代码选项调整
client = httpclient.New(
    httpclient.WithTimeout(5*time.Second),
    httpclient.WithRetry(2), // 仅幂等 GET/HEAD/PUT/DELETE 重试
    httpclient.WithLogger(logger),
)
defer client.CloseIdleConnections()

ctx := context.Background()

// 1) JSON 便捷方法：body 自动编码 JSON，2xx 响应自动解码到 result
var user struct {
    ID   int    `json:"id"`
    Name string `json:"name"`
}
if err := client.Get(ctx, "https://api.example.com/users/1", &user); err != nil {
    return err
}
var created struct {
    ID int `json:"id"`
}
if err := client.Post(ctx, "https://api.example.com/users", map[string]any{"name": "alice"}, &created); err != nil {
    return err
}

// 2) 自定义请求头/query/body：小 Request 构建器
var full user
err := client.NewRequest(ctx, http.MethodGet, "https://api.example.com/users/1").
    Header("Authorization", "Bearer "+token).
    Query("detail", "full").
    Do(&full)
if err != nil {
    return err
}

// 3) 非 2xx：返回 *httpclient.Error（URL 去掉 userinfo/query/fragment，Body 保留前 512 rune，截断时追加 "..."）
var apiErr *httpclient.Error
if err := client.Get(ctx, "https://api.example.com/missing?token=secret", nil); errors.As(err, &apiErr) {
    _ = apiErr.StatusCode // 404
    _ = apiErr.URL        // https://api.example.com/missing
    _ = apiErr.Body       // 截断后的响应体摘要
}
```

完整可运行示例见 `examples/httpclient/main.go`（示例启动本地 `127.0.0.1` 模拟服务，不访问外部网络，不需要 `.env`）。

## 配置（仅代码选项，已确认）

**不读取环境变量，不提供 `ConfigFromEnv` / `HTTP_CLIENT_*` 键，示例目录没有 `.env.example`。** 默认零值即用；三个可选代码选项：

| 选项 | 默认 | 说明 |
|---|---|---|
| `WithTimeout(d time.Duration)` | `10s` | 单次调用（含重试）总超时；`d <= 0` 保持默认；调用方 ctx 已有更短 deadline 时保留更短者 |
| `WithRetry(n int)` | `0`（不重试） | 重试次数；`n <= 0` 等价 0；仅幂等 `GET`/`HEAD`/`PUT`/`DELETE` 自动重试；`POST`/`PATCH` 不重试 |
| `WithLogger(logger *slog.Logger)` | `slog.Default()` | debug 日志出口；nil 回退 `slog.Default()` |

- 选项只影响新建的 `Client`，同一选项多次传入时以最后一次为准。
- 不提供 `skip_verify` / 自定义 CA / 代理开关：需要非常规 transport/TLS 时用 `client.HTTPClient()` 自定义（风险由调用方承担）。
- 重试退避固定：第 n 次重试等待 `min(200ms * 2^(n-1), 2s)`，期间响应 ctx 取消；不提供独立的退避配置键。

```go
type Option func(*Client)

func WithTimeout(d time.Duration) Option
func WithRetry(n int) Option
func WithLogger(logger *slog.Logger) Option

func New(opts ...Option) *Client
```

## 类型与 API（已确认）

```go
package httpclient

// Error 是 HTTP 非 2xx 响应错误。
type Error struct {
    Method     string // 请求方法
    URL        string // 去掉 userinfo/query/fragment 的 URL
    StatusCode int    // HTTP 状态码
    Status     string // 如 "404 Not Found"
    Body       string // 响应体摘要（保留前 512 rune；截断时追加 "..."，总长最多 515 rune）
}

func (e *Error) Error() string

type Client struct{ /* 底层 *http.Client、超时/重试配置、*slog.Logger */ }

func New(opts ...Option) *Client

// JSON 便捷方法：body 编码为 JSON（Content-Type: application/json），
// 2xx 响应体解码到 result；result 为 nil 时丢弃响应体。
func (c *Client) Get(ctx context.Context, rawURL string, result any) error
func (c *Client) Post(ctx context.Context, rawURL string, body, result any) error
func (c *Client) Put(ctx context.Context, rawURL string, body, result any) error
func (c *Client) Patch(ctx context.Context, rawURL string, body, result any) error
func (c *Client) Delete(ctx context.Context, rawURL string, result any) error

// NewRequest 返回可链式设置请求头/query/body 的单次请求构建器。
func (c *Client) NewRequest(ctx context.Context, method, rawURL string) *Request

type Request struct{ /* 单次请求构建状态，不可跨 goroutine 共享 */ }

func (r *Request) Header(key, value string) *Request // Set 语义（覆盖同名头）
func (r *Request) Query(key, value string) *Request  // 追加 query 参数
func (r *Request) JSON(body any) *Request            // JSON 编码并设置 Content-Type: application/json
func (r *Request) Body(body io.Reader) *Request      // 原始请求体；Content-Type 由调用方通过 Header 设置
func (r *Request) Do(result any) error               // 发送并解码响应

// HTTPClient 返回底层 *http.Client（读取响应头/流式下载/自定义 transport 等高级用法）。
func (c *Client) HTTPClient() *http.Client

// CloseIdleConnections 释放空闲 keep-alive 连接。
func (c *Client) CloseIdleConnections()
```

## 行为规则（已确认）

### 超时与重试

- **超时**：每次调用（`Get`/`Post`/`Put`/`Patch`/`Delete` 与 `Request.Do`）以 `Timeout`（默认 10s）为整次调用总超时，覆盖全部重试尝试；调用方 ctx 已有更短 deadline 时保留更短者；ctx 为 nil 时按 `context.Background()`。`HTTPClient()` 直接返回的底层客户端不额外注入超时（由调用方自行控制）。
- **重试范围**：`WithRetry(n)` 且 `n > 0` 时，只有幂等方法 `GET`/`HEAD`/`PUT`/`DELETE` 自动重试；`POST`/`PATCH` 不重试。可重试条件：传输/拨号错误（`context.Canceled`、`context.DeadlineExceeded` 与超时错误除外）；响应状态 `408`、`429`、`>=500`。其他 4xx 不重试。
- **退避**：第 n 次重试等待 `min(200ms * 2^(n-1), 2s)`，等待期间 ctx 取消立即返回；每次重试前关闭上一次响应体以复用连接。
- **请求体重放**：仅当请求体可重放（标准库 `Request.GetBody != nil`）时参与重试。JSON 便捷方法与 `Request.JSON` 用 `bytes.Reader`（`bytes.NewReader`）构造请求体，天然可重放；`Request.Body(io.Reader)` 传入 `bytes.Buffer`/`bytes.Reader`/`strings.Reader` 时标准库也会设置 `GetBody`，其他流式 reader 只发送一次、不重试（不会缓冲或部分重发）。
- 最多总尝试次数 `1 + n`；`WithRetry(0)`（默认）始终单次发送。

### 请求与响应

- URL 必须是绝对地址（含 scheme 与 host）；非法或相对 `rawURL` 返回错误（展示 URL 为 `<invalid-url>`；`url.Parse` 失败时错误链中的 `*url.Error.URL` 也做文本脱敏，移除 userinfo、query 与 fragment，保留 `errors.Is/As` 识别原始 `*url.Error` 与其 `Err`）；`ctx` 为 nil 时按 `context.Background()` 处理；`nil` Client/`nil` Request 的发送调用返回错误（不 panic、不发请求，构建器行为见「并发、TLS 与生命周期」）。
- JSON 便捷方法：`body != nil` 时 `json.Marshal` 并以 `Content-Type: application/json` 发送（`Get`/`Delete` 无请求体）；`result == nil` 时丢弃响应体；2xx 空响应体视为成功（不修改 `result`）；非空则 `json.Unmarshal` 到 `result`，序列化/解码失败返回包装错误（含 method 与展示 URL）。
- `Request` 构建器：`Header` 为 Set 语义（同名覆盖）；`Query` 追加参数（保留 URL 原有 query）；`JSON` 与 `Body` 互斥，后调用者生效；`Body` 不自动设置 `Content-Type`；未设置任何 body 时不发送请求体。
- 非 2xx：返回 `*Error`（`Method`、展示 `URL`、`StatusCode`、`Status`、截断 `Body`）；`Body` 为 UTF-8 安全摘要：保留前 512 rune，发生截断时追加 `...`（总长最多 515 rune）；`Error()` 格式 `httpclient: <METHOD> <URL>: <STATUS>: <BODY>`。
- 响应体不设大小上限，完整读入内存（供 JSON 解码）；需要流式/大文件下载时用 `HTTPClient()` 自行处理。
- 展示 URL（用于 `Error.URL`、错误文本与日志）：解析失败返回 `<invalid-url>`；成功则去掉 userinfo、query 与 fragment，只保留 `scheme://host/path`，避免把 URL 中的 token/query 带进日志；底层 `*url.Error` 中的 URL 在返回错误前同样替换为展示 URL（保留 `errors.Is/As` 链）；`url.Parse` 本身失败时无法构造 `*url.URL`，`*url.Error.URL` 以文本方式移除 userinfo、query 与 fragment（如 `http://[::1]bad?token=secret` → `http://[::1]bad`），不把原始 query 带进错误。

### 日志

- 每次尝试结束在 debug 级记录一条 `httpclient request`：`method`、展示 `url`、`status`（传输错误为 0）、`duration`、`attempt`（从 1 开始）、`err`（仅失败时，已替换展示 URL）。不记录请求头、请求体、响应头、响应体。
- `logger` 为 nil 时回退 `slog.Default()`；默认不主动创建 logger、不设置全局 slog。

### 并发、TLS 与生命周期

- `Client` 构造后只读，可并发调用；每次调用的请求状态独立。`Request` 构建器是单次调用对象，不可跨 goroutine 共享。
- 底层 `http.Client` 使用标准库默认 transport 行为：默认 TLS 证书校验与最低版本、跟随重定向（标准库默认策略）、读取 `HTTP_PROXY`/`HTTPS_PROXY` 环境代理。不做 SafeURL、域名白名单、私网/元数据 IP 阻断或自定义重定向策略。
- `nil` Client 安全：`Get/Post/Put/Patch/Delete` 返回非 nil 错误；`NewRequest` 返回非 nil 的空构建器（携带错误状态：`Header`/`Query`/`JSON`/`Body` 为 no-op 并返回自身，`Do` 返回错误）；`HTTPClient()` 返回 nil；`CloseIdleConnections()` 无操作。`nil` Request 的 `Header`/`Query`/`JSON`/`Body` 为 no-op 并返回自身，`Do` 返回错误。
- `CloseIdleConnections` 幂等；`New` 不启动 goroutine、不建立连接。

## 实现来源（复用 axon-framework 评估）

参考实现：`/Users/maple/Code/axon-framework/httpclient/client.go`。按“业务内调用第三方 API”的定位裁剪：

| axon 部分 | 结论 | 本仓库适配 |
|---|---|---|
| JSON 便捷方法（`Get`/`Post`/`Put`/`Delete`）、非 2xx `*Error`（状态码 + 截断 body）、debug 日志、幂等重试与退避规则 | 规则复用 | 保留简化版：标准库 `net/http` 实现，默认 `Retry=0`，退避固定 200ms 起、2s 上限；日志改 `*slog.Logger` |
| `safeurl.go`（scheme/host 白名单、私网与云元数据阻断、DNS 钉扎、重定向策略、禁环境代理） | 不复用 | 业务只访问已知第三方 API，不需要 SSRF 防护；沿用标准库默认行为 |
| `request_state.go`（resty 请求体缓冲/multipart 快照） | 不复用 | 不引入 resty；重放依赖标准库 `GetBody`，`Body(io.Reader)` 不可重放时不重试 |
| `config.HttpClientConfig` + `ConfigFromEnv` + `app_httpclient.go` | 不复用 | 不读 `.env`、不进入 `app` 装配；只保留 `WithTimeout`/`WithRetry`/`WithLogger` 代码选项 |
| `R(ctx)` resty 逃逸口 | 改写为项目原生 | `NewRequest(ctx, method, url).Header/Query/JSON/Body/Do` 小构建器；高级场景用 `HTTPClient()`；不暴露第三方类型 |
| 测试（`client`/`safeurl`/`regression`/`request_state`） | 场景按需复用 | 只保留便利方法/构建器/重试/超时/日志/并发用例；不再保留 SafeURL/SkipVerify/请求体重放边界用例 |

依赖变化：**无新增第三方依赖**；不修改 `logging` 与 `web`。

## 文件布局

```text
httpclient/
├── client.go     // Option/Client/New、Get/Post/Put/Patch/Delete、Error、重试/超时/日志/展示 URL
├── request.go    // Request 构建器：NewRequest、Header/Query/JSON/Body/Do
└── *_test.go     // JSON/Request/重试/超时/日志/并发
```

示例：`examples/httpclient/main.go`（无 `.env.example`，直接运行）。

## 边界与不做

- **不做 SafeURL/SSRF 防护**：无域名白名单、无 scheme 限制、无私网/回环/云元数据 IP 阻断、无 DNS 钉扎、无自定义重定向策略；不做 `skip_verify` 配置（标准库默认校验）。业务需要时通过 `HTTPClient()` 自定义 transport/TLS。
- **不读 `.env` / 环境变量**：不提供 `ConfigFromEnv`，不加 `HTTP_CLIENT_*` 键，不进入 `app.Options.Modules`。
- 不自动传播 `X-Request-ID`：需要时用 `Request.Header("X-Request-ID", id)`；不修改 `logging`/`web`。
- 不做响应体大小上限；不提供流式/大文件上传下载专用 API（`HTTPClient()` 或 `Request.Body` + 标准库）。
- 不返回 2xx 的响应头/状态码元数据：需要时用 `HTTPClient()`；非 2xx 可通过 `*Error.StatusCode` 判断。
- 不做 `POST`/`PATCH` 自动重试或显式重试开关、不解析 `Retry-After`；不做熔断、限流、缓存、OAuth/签名、服务发现、OTel 埋点、多客户端管理器或全局单例。
- 不做表单/multipart 专用便捷方法：用 `Request.Body` 传入标准库构造的 body 并设置 `Content-Type`。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| JSON 便捷方法 | GET/POST/PUT/PATCH/DELETE：请求自动 JSON 编码 + `Content-Type: application/json`、2xx 自动解码、空响应成功、`result=nil` 丢弃响应体；非 2xx 返回 `*httpclient.Error`（Method/展示 URL/StatusCode/Status/Body 保留前 512 rune、截断追加 `...`）；JSON 序列化/解码失败返回包装错误 | `go test -count=1 -v ./httpclient -run '^TestJSON$'` |
| 请求构建器 | `NewRequest` + `Header`（覆盖同名头）/`Query`（追加并保留原 query）/`JSON`/`Body`（互斥，后者生效）/`Do`；`Body` 不自动设置 `Content-Type`；`nil` Client `NewRequest` 返回非 nil 空构建器（链式方法 no-op、`Do` 返回错误）；`nil` Request 链式方法 no-op、`Do` 返回错误；非法/相对 URL 返回错误 | `go test -count=1 -v ./httpclient -run '^TestRequest$'` |
| 非法 URL 脱敏 | `Get` 与 `Request.Do` 传 `http://[::1]bad?token=secret` 返回错误不含 `token=secret`；`errors.As` 仍识别 `*url.Error` 且其 `URL` 已移除 query（`http://[::1]bad`），`errors.Is(err, ue.Err)` 成立；带 userinfo/fragment 时同样不泄露 | `go test -count=1 -v ./httpclient -run '^TestInvalidURLSanitized$'` |
| 重试 | `WithRetry(n)>0` 时 GET/HEAD/PUT/DELETE 对 408/429/5xx 与可重试传输错误按退避重试至 n 次；POST/PATCH 不重试；`WithRetry(0)` 单次；JSON body 可重放；不可重放 `Body(io.Reader)` 只发送一次；ctx 取消/超时停止；退避上限 2s | `go test -count=1 -v ./httpclient -run '^TestRetry$'` |
| 超时 | 默认 10s；`WithTimeout` 总超时覆盖全部重试；调用方更短 deadline 保留；`WithTimeout(<=0)` 保持默认；ctx 取消立即返回；`nil` ctx 按 Background | `go test -count=1 -v ./httpclient -run '^TestTimeout$'` |
| 日志 | 每次尝试 debug 记录 method/展示 URL/status/duration/attempt，失败带脱敏 err；不记录请求头/请求体/响应体；query、userinfo、fragment 不出现在日志与错误中；`WithLogger(nil)` 回退 `slog.Default()` | `go test -count=1 -v ./httpclient -run '^TestLogging$'` |
| 并发与 nil 安全 | 多 goroutine 并发 Get（含重试）无竞态、结果正确；`CloseIdleConnections` 幂等；nil Client 便捷方法返回非 nil 错误、`NewRequest` 返回非 nil 空构建器且链式 no-op、`Do` 返回错误、`HTTPClient()` 返回 nil；nil Request 链式 no-op、`Do` 返回错误 | `go test -race -count=1 -v ./httpclient -run '^TestConcurrent$'` |
| 示例构建与运行 | `examples/httpclient` 可编译；`(cd examples/httpclient && go run .)` 输出含 `GET 成功`、`POST 成功`、`自定义请求成功`、`重试后成功`、`非 2xx 响应`、`示例完成`，出现脱敏 URL（不含 `?token=`）且不出现 `top-secret`、无 `level=ERROR` | `go build -o /dev/null ./examples/httpclient`；`(cd examples/httpclient && go run .)` |

> 实测（2026-12-24，T169 收尾）：`go test -count=1 -v ./httpclient -run '^(TestJSON|TestRequest|TestRetry|TestTimeout|TestLogging)$'` 与 `go test -race -count=1 -v ./httpclient -run '^TestConcurrent$'` 全部 PASS（无外部依赖、无 SKIP）；`go build -o /dev/null ./examples/httpclient` 与 `(cd examples/httpclient && go run .)` 通过：输出含 `GET 成功`、`POST 成功`、`自定义请求成功`、`重试后成功`、`非 2xx 响应`、`示例完成`，非 2xx 日志 URL 为 `http://127.0.0.1:<port>/missing`（已脱敏、不含 `?token=`），输出不含 `top-secret` 与 `level=ERROR`；`go vet ./httpclient ./examples/httpclient`、`gofmt` 与 §6 文档链接检查均通过。

## 默认决策（已确认）

2026-12-24 用户按默认决策确认 Q-01～Q-04。

| 编号 | 决策（已确认） |
|---|---|
| Q-01 | 默认不重试（`WithRetry` 显式开启，仅幂等 GET/HEAD/PUT/DELETE；退避固定 200ms 起、2s 上限；POST/PATCH 不重试） |
| Q-02 | 轻量 `Request` 构建器：`NewRequest(ctx, method, url).Header(...).Query(...).JSON(...).Body(...).Do(&result)`；不暴露第三方类型 |
| Q-03 | 不读 `.env`、不提供 `ConfigFromEnv`；只用代码选项 `WithTimeout`/`WithRetry`/`WithLogger`；不自动传播 request-id |
| Q-04 | 追加阶段 34（httpclient，T166–T169）并先于阶段 33 执行；同步更新 `docs/manual.md` 与 `docs/tasks.md` 阶段 33：27 个示例、31 份设计文档，新增 `docs/manual/httpclient.md` 并加入覆盖检查 |
