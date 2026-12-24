# logging 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/logging/`
> 设计文档：[docs/logging.md](../logging.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 按配置创建标准库 `*slog.Logger`：console（stdout）与文件双输出，文本或 JSON 格式；
- 按日切割（`daily`）或单一文件（`single`），按保留天数清理过期日志，并按全局时区计算日期；
- 用 `logger.With` 给组件 logger 固定字段，用 `logging.Into`/`logging.From` 在请求或任务上下文传递 logger；
- 文件写入失败时回退 stderr，不 panic、不阻塞；关闭函数幂等。

配置键、默认值、格式细节与边界见 [docs/logging.md](../logging.md)；本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 无需必填配置；[`examples/logging/.env.example`](../../examples/logging/.env.example) 中的键全部被注释，只列出需要覆盖时的选项。

```bash
cd examples/logging
cp .env.example .env
```

默认会写 console 与按日切割的文件 `storage/logs/app-YYYY-MM-DD.log`（当前时区）。

## 快速开始

```bash
cd examples/logging
cp .env.example .env
go run .
rm .env
```

预期输出（时间按当前时区变化，无 `level=ERROR`）：

```text
time=... level=INFO msg=服务启动 component=http addr=:8080
time=... level=WARN msg=慢请求 component=http request_id=req-123 method=GET path=/api/v1/users latency=350ms
time=... level=WARN msg=查询失败 component=gorm sql="SELECT * FROM users WHERE id = ?" err="connection refused"
```

## 功能：初始化与输出目标

启动时只初始化一次 logger，保存并延迟关闭；之后业务代码不再设置输出：

```go
env := config.NewEnv(".env")
logCfg := logging.ConfigFromEnv(env)
if err := env.Err(); err != nil {
	slog.Error("配置错误", "err", err)
	return
}

logger, closeLog, err := logging.New(logCfg)
if err != nil {
	slog.Error("日志初始化失败", "err", err)
	return
}
defer closeLog()

slog.SetDefault(logger) // 可选：让直接用 slog 的代码与第三方库也写同一输出
```

`logging.New` 本身不改全局默认 logger；需要接管 `slog.Default()` 时由 `main` 调用 `slog.SetDefault(logger)`。console 与文件至少启用一个；`LOG_FILE` 显式设空串可关闭文件输出。

## 功能：文本与 JSON 格式、日志级别

- 文本格式：`time=... level=INFO msg=... key=value`，可读；
- JSON 格式：每行一个 JSON 对象，含 `time`、`level`、`msg` 与全部字段；
- 两种格式共用同一级别过滤，低于最低级别的记录不序列化。

在 [`examples/logging/.env.example`](../../examples/logging/.env.example) 中取消对应注释即可切换 `LOG_FORMAT=json`、`LOG_LEVEL=debug` 或关闭 console。`LOG_LEVEL` 是独立的最低日志级别，不随 `APP_DEBUG` 改变；`APP_DEBUG` 产生的 debug 日志只有 `LOG_LEVEL=debug` 时才会输出。

## 功能：按日切割与单一文件

`LOG_MODE=daily`（默认）把 `LOG_FILE` 按日期生成 `app-YYYY-MM-DD.log`，跨天自动切换文件，并在启动与跨天时按保留天数清理匹配命名模式的过期文件；目录中其他文件不动。`LOG_MODE=single` 始终追加同一个 `LOG_FILE`，不切割、不清理。

两种模式都会自动创建目录；日期与日志时间按全局 `APP_TIMEZONE` 计算。完整命名与保留规则见 [docs/logging.md](../logging.md)。

## 功能：组件 logger 与 context 传递

固定字段在组件创建时 `With` 一次；请求/任务级字段在每个入口 `With` 一次并放进 context：

```go
httpLog := logger.With("component", "http")
dbLog := logger.With("component", "gorm")

ctx := logging.Into(context.Background(), httpLog.With("request_id", "req-123"))

httpLog.Info("服务启动", "addr", ":8080")
logging.From(ctx).Warn("慢请求",
	"method", "GET",
	"path", "/api/v1/users",
	"latency", 350*time.Millisecond,
)
dbLog.Warn("查询失败",
	"sql", "SELECT * FROM users WHERE id = ?",
	"err", errors.New("connection refused"),
)
```

示例里的 `Warn` 演示失败重试的结构化字段；需要 error 级别时改用 `logger.Error(...)`。`logging.From(ctx)` 在 context 没有 logger 或 logger 为 nil 时回退 `slog.Default()`。

## 功能：关闭与写入失败

`closeLog()` 关闭文件句柄且幂等；关闭后继续写入会回退 stderr，不 panic。文件创建或写入失败（无权限、磁盘满）同样回退 stderr，错误提示限频且不递归写回文件，不影响请求处理。

## 常见问题

- **为什么改了 `APP_DEBUG=true` 还是看不到 debug 日志？** 日志最低级别由 `LOG_LEVEL` 独立控制；需要同时设 `LOG_LEVEL=debug`。
- **`daily` 和 `single` 的 `LOG_FILE` 含义一样吗？** 不一样：`daily` 下它是文件名前缀（生成 `app-YYYY-MM-DD.log`），`single` 下是完整路径；无扩展名时按 `name-YYYY-MM-DD` 规则追加日期。
- **日志文件目录不存在？** 自动创建；权限不足等失败会回退 stderr。
- **如何给请求日志加字段？** 在中间件或入口对 logger `With(...)` 后 `logging.Into(ctx, ...)`，业务里用 `logging.From(ctx)`；不要在每条日志里重复 `With` 固定字段。
- **会打印密码/token 吗？** 不会自动脱敏；敏感值由调用方避免传入日志，框架校验的错误消息也只含键名与原因。
- **如何写日志文件到别处？** 在 `.env` 覆盖 `LOG_FILE`；完整默认值见 [docs/logging.md](../logging.md)。

## 相关链接

- 设计文档：[docs/logging.md](../logging.md)、[docs/config.md](../config.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/logging/](../../examples/logging/)、[examples/logging/main.go](../../examples/logging/main.go)、[examples/logging/.env.example](../../examples/logging/.env.example)
- 手册：[用户开发者使用手册](README.md)、[config.md](config.md)
