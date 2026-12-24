# httpclient 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/httpclient/`
> 设计文档：[docs/httpclient.md](../httpclient.md)｜配置参考：[configuration.md](../configuration.md)｜日志：[docs/logging.md](../logging.md)

## 能做什么

- 用轻量客户端调用第三方 HTTP API：`Get`/`Post`/`Put`/`Patch`/`Delete` 自动收发 JSON；
- 用 `NewRequest` 构建器设置自定义请求头、query 参数、JSON 或原始请求体；
- 默认 10s 总超时，可通过 `WithTimeout` 调整；可选幂等重试（`WithRetry`，默认不重试）；
- 非 2xx 返回 `*httpclient.Error`（状态码、脱敏 URL、截断的响应体摘要），并可用 `errors.As` 判断；
- 以 debug 级别记录每次尝试的方法、脱敏 URL、状态码、耗时与重试次数，不记录请求头/请求体/响应体；
- 不读取 `.env` 或任何环境变量，不提供 `ConfigFromEnv`，也不进入 `app.Options.Modules` 装配。

配置仅通过代码选项传入；超时、重试范围与边界规则见 [docs/httpclient.md](../httpclient.md)。

## 运行前准备

- Go 1.27.3 及以上，无需外部网络与外部服务。
- 示例自带本地 `127.0.0.1` 模拟服务，**没有 `.env.example`**，直接运行即可：

```bash
cd examples/httpclient
```

## 快速开始

```bash
cd examples/httpclient
go run .
```

预期输出（时间戳与本地端口会变化；无 `level=ERROR`，且不出现请求里的 `top-secret`）：

```text
... INFO GET 成功 component=httpclient-demo id=1 name=alice
... INFO POST 成功 component=httpclient-demo id=2 name=bob
... INFO 自定义请求成功 component=httpclient-demo name=alice-full
... INFO 重试后成功 component=httpclient-demo name=retried
... WARN 非 2xx 响应 component=httpclient-demo status=404 url=http://127.0.0.1:<port>/missing body="{\"message\":\"not found\"}"
... INFO 示例完成 component=httpclient-demo
```

## 功能：构造与选项

零配置即可用：默认超时 10s、不重试、日志用 `slog.Default()`。示例用代码选项开启日志与幂等重试：

```go
client := httpclient.New(
	httpclient.WithLogger(logger),
	httpclient.WithRetry(2),
)
defer client.CloseIdleConnections()
```

`WithTimeout(d)` 设置单次调用（含全部重试）的总超时；`WithLogger(nil)` 回退 `slog.Default()`；同一选项多次传入以最后一次为准。需要自定义 transport/TLS 时用 `client.HTTPClient()` 逃逸口；客户端构造后可并发复用，`CloseIdleConnections` 幂等。

## 功能：JSON 便捷方法

```go
var got user
if err := client.Get(ctx, baseURL+"/users/1", &got); err != nil {
	return
}

var created user
if err := client.Post(ctx, baseURL+"/users", map[string]string{"name": "bob"}, &created); err != nil {
	return
}
```

- `body != nil` 时自动 `json.Marshal` 并设置 `Content-Type: application/json`；`Get`/`Delete` 没有请求体；
- 2xx 响应自动解码到 `result`，`result == nil` 丢弃响应体，空响应体视为成功；
- 响应非 2xx 返回 `*httpclient.Error`；序列化/解码失败返回包装错误（包含 method 与脱敏 URL）；
- `Put`/`Patch`/`Delete` 签名与 `Post`/`Get` 对应；完整签名见 [docs/httpclient.md](../httpclient.md)。

## 功能：Request 构建器

需要自定义请求头或 query 时使用单次请求构建器：

```go
var full user
err := client.NewRequest(ctx, http.MethodGet, baseURL+"/users/1").
	Header("X-Api-Key", "demo-key").
	Query("detail", "full").
	Do(&full)
if err != nil {
	return
}
logger.Info("自定义请求成功", "name", full.Name)
```

`Header` 为覆盖语义；`Query` 追加参数并保留原 query；`JSON(body)` 与 `Body(io.Reader)` 互斥、后调用者生效，`Body` 不自动设置 `Content-Type`。构建器是单次调用对象，不能跨 goroutine 共享。

## 功能：幂等重试

示例开启 `WithRetry(2)`，模拟服务第一次对 `/flaky` 返回 503、之后返回 200：

```go
var flakyUser user
if err := client.Get(ctx, baseURL+"/flaky", &flakyUser); err != nil {
	return
}
logger.Info("重试后成功", "name", flakyUser.Name)
```

只有幂等方法 `GET`/`HEAD`/`PUT`/`DELETE` 会自动重试；`POST`/`PATCH` 不重试。可重试条件为传输错误（取消/超时除外）与状态码 `408`、`429`、`>=500`；退避为 `min(200ms * 2^(n-1), 2s)`，期间 ctx 取消立即返回。JSON 请求体天然可重放；`Body(io.Reader)` 仅在标准库能生成 `GetBody` 时重试。

## 功能：非 2xx 错误与 URL 脱敏

```go
var missing user
err = client.Get(ctx, baseURL+"/missing?token=top-secret", &missing)
var apiErr *httpclient.Error
if errors.As(err, &apiErr) {
	logger.Warn("非 2xx 响应",
		"status", apiErr.StatusCode,
		"url", apiErr.URL,
		"body", apiErr.Body,
	)
}
```

`*httpclient.Error` 包含 `Method`、`URL`、`StatusCode`、`Status` 与 `Body`：

- `URL` 去掉 userinfo、query 与 fragment，只保留 `scheme://host/path`，避免 token 进入日志/错误文本；
- `Body` 保留前 512 rune，发生截断时追加 `...`（最多 515 rune）；
- `Error()` 格式为 `httpclient: <METHOD> <URL>: <STATUS>: <BODY>`；
- 传输错误的日志与错误文本同样使用脱敏 URL，并保留 `errors.Is/As` 链。

示例请求带 `?token=top-secret`，输出只显示 `http://127.0.0.1:<port>/missing`，不出现 `top-secret`。

## 功能：debug 日志

每次尝试结束以 debug 级记录一条 `httpclient request`：`method`、脱敏 `url`、`status`（传输错误为 0）、`duration`、`attempt`（从 1 开始）与失败时的 `err`。不记录请求头、请求体、响应头、响应体。debug 日志默认不显示；示例的 `logger` 来自 `logging.From(ctx)`（回退 `slog.Default()`），接入项目 `logging` 后可用 `LOG_LEVEL=debug` 控制。

## 常见问题

- **为什么找不到 `.env.example` / 环境变量配置？** `httpclient` 按设计不读 `.env`、不提供 `ConfigFromEnv`；选项只在 `httpclient.New(...)` 传入。
- **默认会重试吗？** 不会；必须显式 `WithRetry(n)`，且只对幂等方法与 408/429/5xx/可重试传输错误生效。
- **超时是每次重试各算一次吗？** 不是；`WithTimeout` 是包含全部重试的总超时；调用方 ctx 已有更短 deadline 时保留更短者。
- **有 SSRF 防护/域名白名单吗？** 没有；沿用标准库 `net/http` 默认行为，只调用可信第三方 API；高级需求通过 `HTTPClient()` 自定义。
- **能限制响应体大小或流式下载吗？** 不能；响应体会完整读入内存供 JSON 解码；流式/大文件场景用 `HTTPClient()` 自行处理。
- **会自动传 `X-Request-ID` 吗？** 不会；需要时用 `Request.Header("X-Request-ID", id)`。
- **nil 客户端/构建器会 panic 吗？** 不会；`Client` 与 `Request` 的 nil 安全行为见 [docs/httpclient.md](../httpclient.md)。

## 相关链接

- 设计文档：[docs/httpclient.md](../httpclient.md)、[docs/logging.md](../logging.md)、[docs/configuration.md](../configuration.md)
- 示例：[examples/httpclient/](../../examples/httpclient/)、[examples/httpclient/main.go](../../examples/httpclient/main.go)
- 手册：[用户开发者使用手册](README.md)、[logging.md](logging.md)
