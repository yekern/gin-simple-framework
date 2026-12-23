# logging 设计（log/slog + 按日切割）

> 状态：已实现｜日期：2026-12-22
> 用法示例：`examples/logging/main.go`
> 包路径：`github.com/yekern/gin-simple-framework/logging`

## 一句话

直接用标准库 `*slog.Logger`，不自创 Logger 接口。`logging` 包只做两件事：按配置生成 logger（console + 文件：按日切割或单一日志模式），以及把请求/任务级 logger 放进 `context`；gin / gorm / redis / cache / queue / schedule / filesystem / console 都拿同一个 `*slog.Logger`，通过 `component` 字段区分来源；`auth` 不内置日志，错误由返回值暴露。

## 怎么用

```go
env := config.NewEnv(".env")
logCfg := logging.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}

logger, closeLog, err := logging.New(logCfg)
if err != nil {
    return err // 非法 level/format/mode/retention、无任何输出；直接构造 Config 时还包括非法 timezone
}
defer closeLog()

// 组件 logger：带 component 字段
httpLog := logger.With("component", "http")
dbLog := logger.With("component", "gorm")

// 请求级 logger 放 context（web 中间件里做）
ctx := logging.Into(context.Background(), httpLog.With("request_id", "req-123"))
logging.From(ctx).Warn("慢请求", "method", "GET", "path", "/api/v1/users", "duration", 350*time.Millisecond)

logger.Error("查询失败", "component", "gorm", "sql", "SELECT ...", "err", err)
```

`New` 不改全局默认 logger；想接住第三方库的 `slog.Default()` 输出，在 main 里自行 `slog.SetDefault(logger)`。

### 初始化一次，使用时不再设置

1. **启动时一次**：main 里 `logging.ConfigFromEnv` + `logging.New` 只做一次；保存 `logger`，`defer closeLog()`。可选 `slog.SetDefault(logger)`，让直接调用 `slog.Info` 或使用 `slog.Default()` 的库也写入同一输出（测试里不要设全局）。
2. **组件创建时一次**：构造组件时把 logger 传进去，例如 `web.NewServer(r, web.ServerConfig{Logger: logger})`、`database.Open(ctx, cfg, logger.With("component", "gorm"))`、`redis.Open(ctx, cfg, logger.With("component", "redis"))`。`component` 等固定字段在这里 `With` 一次，由组件内部保存，业务不用重复写。
3. **请求/任务入口一次**：web 中间件、queue worker、scheduler 触发时，每个请求/任务创建一次子 logger（如 `logger.With("request_id", id)`）并用 `logging.Into(ctx, ...)` 放进 context；业务处理里用 `logging.From(ctx)` 取出来直接写。
4. **写日志时**：只用 `logger.Info("msg", "key", value)` 或 `logging.From(ctx).Info(...)`，不再设置输出、路径、格式、级别，也不每条日志 `With`。

如果不需要 `request_id` 等请求级字段，可以完全不用 `Into/From`，直接用启动时得到的 `logger`（或组件的 logger）。

## 类型与 API

```go
type Config struct {
    Level         string // debug | info | warn | error，对应 LOG_LEVEL；默认 info
    Format        string // text | json，对应 LOG_FORMAT
    Console       bool   // 是否输出到 stdout，对应 LOG_CONSOLE
    Mode          string // daily | single，对应 LOG_MODE；默认 daily
    File          string // 日志文件路径，对应 LOG_FILE；空串关闭文件输出
    RetentionDays int    // 保留天数，对应 LOG_RETENTION_DAYS；0 不清理
    Timezone      string // 全局时区，对应 APP_TIMEZONE（由 config.AppFromEnv 读取）；默认 Asia/Shanghai，PRC 视为别名
}

func ConfigFromEnv(env *config.Env) Config

func New(cfg Config) (*slog.Logger, func() error, error) // 返回 logger、关闭函数、错误
func Into(ctx context.Context, logger *slog.Logger) context.Context
func From(ctx context.Context) *slog.Logger // 没有时回退 slog.Default()
```

`ConfigFromEnv` 读取的键与默认值：

| 配置键 | 字段 | 默认 | 说明 |
|---|---|---|---|
| `LOG_LEVEL` | `Level` | `info` | `debug`/`info`/`warn`/`error`，大小写不敏感；日志最低级别，独立于 `APP_DEBUG` |
| `LOG_FORMAT` | `Format` | `text` | `text` 或 `json` |
| `LOG_CONSOLE` | `Console` | `true` | 输出到 stdout |
| `LOG_MODE` | `Mode` | `daily` | `daily` 按日切割；`single` 单一日志文件 |
| `LOG_FILE` | `File` | `storage/logs/app.log` | daily 模式下为文件名前缀，single 模式下为完整路径；设空串关闭文件输出 |
| `LOG_RETENTION_DAYS` | `RetentionDays` | `14` | 0 表示不清理；负数 `New` 报错 |
| `APP_TIMEZONE` | `Timezone` | `Asia/Shanghai` | 全局 APP 配置（与 database/schedule 共用）；`PRC` 归一为 `Asia/Shanghai`；`ConfigFromEnv` 经 `config.AppFromEnv` 读取，非法时区记入 `env.Err()` 并回退默认；直接构造的 `Config` 非法时区由 `New` 报错 |

## 行为规则

### 输出与格式

- 启用的输出：console（stdout）+ 文件；两者共用 `Format` 和级别过滤。至少启用一个，否则 `New` 返回错误。
- 输出格式：
  - `text`：`time=2026-12-22T09:49:00.123+08:00 level=INFO msg=服务启动 component=http addr=:8080`，可读；
  - `json`：每行一个 JSON 对象，含 `time`（同格式字符串）、`level`、`msg` 及所有 attrs，可被 `encoding/json` 解析。
- `time` 字段为 RFC3339 带毫秒和时区偏移，按配置时区输出；每条日志一行；error 以错误文本输出。
- 级别过滤在 handler 层：低于 `Level` 的记录不写、不序列化。
- `LOG_LEVEL` 是日志最低级别（默认 `info`），独立于全局 `APP_DEBUG`；`APP_DEBUG` 不改变日志级别。组件在 `APP_DEBUG=true` 下产生的 debug 级日志（SQL、Redis 命令）只有 `LOG_LEVEL=debug` 时才会输出。

### 日志模式

| `LOG_MODE` | 实际文件 | 切割 | 过期清理 |
|---|---|---|---|
| `daily`（默认） | `storage/logs/app-YYYY-MM-DD.log`（`LOG_FILE` 去掉扩展名后加 `-日期` 再拼回扩展名） | 跨天自动切到新日期文件 | 启动与跨天时按 `RetentionDays` 清理 |
| `single` | `storage/logs/app.log`（`LOG_FILE` 原样路径） | 不切割，一直追加到同一文件 | 不清理（`RetentionDays` 忽略） |

- `LOG_MODE` 只接受 `daily` / `single`（大小写不敏感），其他值 `New` 返回错误；`Mode` 为空视为 `daily`。
- `single` 模式下文件以追加方式打开，跨午夜不切文件；文件轮转/截断由外部工具或运维处理。
- 两种模式都自动创建目录；并发安全（多次写入不交错、不丢行）；文件失败回退 stderr 的规则相同。

### 按日切割与清理（daily 模式）

- `File: "storage/logs/app.log"` 实际写成 `storage/logs/app-YYYY-MM-DD.log`（日期按配置时区；无扩展名时规则：`name` → `name-YYYY-MM-DD`）。
- `New` 时创建目录与当天文件；每次写入检查当前日期，跨天后写完当前记录再切到新日期文件；运行中不需要重启、不需要外部 logrotate。
- 并发安全：多 goroutine 写入不交错、不丢行；跨天瞬间的记录归属旧日期或新日期之一，不写进错误文件。
- 保留清理：`New` 启动时和跨天切文件时清理同一目录下符合本输出命名模式（`app-*-YYYY-MM-DD.log`）且日期早于 `今天 - RetentionDays` 的文件；目录中其他文件不动；删除失败不影响进程和日志写入。`RetentionDays == 0` 不清理。
- 文件创建/写入失败（目录无权限、磁盘满）：回退写 stderr，进程不 panic、不阻塞请求；同一条错误限频记录到 stderr（不递归写回文件）。

### context 传递（可选）

- 只在需要请求/任务级字段时使用：中间件/worker 每个请求 `With("request_id", ...)` 一次再 `Into`；业务里 `From(ctx)` 直接取。
- `Into(ctx, logger)` 把 logger 放进 context；`From(ctx)` 取出；没有时返回 `slog.Default()`；logger 为 nil 时用 `slog.Default()`。
- 约定字段：HTTP 中间件放 `request_id`，queue 放 `job`/`id`/`attempt`/`queue`，schedule 放 `task`；这些字段由调用方 `logger.With(...)` 添加，logging 包不预置全局字段。

### 各组件统一接入

`logging` 包不 import 各组件；有日志的组件各自用 `*slog.Logger` 实现适配器或直接记录，日志都写进同一个 `New` 出来的 logger；`auth` 不内置日志，`console` 只把带字段的 logger 放进 context：

| 组件 | 日志位置 | 约定字段 | 适配器所在 |
|---|---|---|---|
| gin/web | `AccessLog`、`Recovery` 中间件 | `component=http`、`request_id`、`method`、`path`、`status`、`duration`、`client_ip`（panic 另带 `panic`、`stack`） | `web` 包 |
| gorm | gorm 的 `logger.Interface` 实现 | `component=gorm`、`connection`、`sql`、`rows`、`duration`、`err`（错误时） | `database` 包 |
| go-redis | go-redis `Hook` | `component=redis`、`connection`、`command`、`key`（如有）、`duration`、`err`（错误时） | `redis` 包 |
| cache | `Cache` 错误日志 | `component=cache`、`op`、`key`、`err` | `cache` 包 |
| queue | worker / driver 日志 | `component=queue`、`job`、`id`、`attempt`、`queue`（回调 panic 另带 `phase`、`event`） | `queue` 包 |
| schedule | 任务开始/结束/跳过/panic | `component=schedule`、`task`、`duration`、`reason`（跳过）、`phase`/`err`（钩子） | `schedule` 包 |
| filesystem | `Disk` 操作错误 | `component=filesystem`、`disk`、`op`、`path`、`err` | `filesystem` 包 |
| auth | 无内置日志 | —（错误由返回值暴露；不记录 token/密码） | — |
| console | 仅将带字段的 logger 放入 context（`logging.Into`）；不记录错误、不 recover panic；错误与用法写 stderr，命令结果由命令写 stdout | `component=console`、`command` | `console` 包 |

- SQL/Redis 的详细调试日志（SQL 逐条记录与参数值、Redis 逐条命令）由全局 `APP_DEBUG` 统一控制（见 [config.md](config.md)「调试开关」）；是否输出受 `LOG_LEVEL` 过滤（默认 `info` 看不到 debug 级日志）；慢阈值属于 `database`/`redis` 各自配置；默认不记录 SQL 参数值。
- 敏感信息（密码、token、密钥、DSN 密码、请求/响应 body、文件内容）由组件适配器和调用方避免传入；`logging` 不做自动脱敏。

## 文件布局

```text
logging/
├── config.go    // Config、ConfigFromEnv、时区/级别校验
├── logging.go   // New、Into、From、格式化与多输出
├── writer.go    // 文件 writer：single 单一文件 / daily 按日切割与过期清理
└── *_test.go
```

示例：`examples/logging/main.go`、`examples/logging/.env.example`。

## 边界与不做

- 不做自定义 Logger 接口、包装 `slog.Logger` 的类型；业务和组件直接传 `*slog.Logger`。
- 不做异步写入队列、日志压缩、按大小切割、远程采集/ELK（本期只按日切割 + 过期清理）。
- 不做按 `component` 覆盖级别（统一一个 `LOG_LEVEL`；需要时后续再加）。
- 不做自动脱敏；敏感值由调用方不传。
- 写入失败不重试、不阻塞；回退 stderr。`closeLog` 关闭文件句柄；关闭后写入同样回退 stderr，不 panic。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 配置与校验 | `ConfigFromEnv` 读取各键与默认值：`LOG_LEVEL` 默认 `info`，不随 `APP_DEBUG` 变化；`APP_TIMEZONE` 非法时经 `config.AppFromEnv` 记入 `env.Err()`；直接构造 `Config` 时非法 mode/level/format/timezone、负数 retention、console+file 同时关闭由 `New` 返回错误 | `go test ./logging -run TestConfig` |
| 文本与 JSON 输出 | text/json 均可读/可解析；每条一行；含 time/level/msg/attrs；level 过滤生效 | `go test ./logging -run TestFormat` |
| 日志模式 | 默认 `LOG_MODE=daily`；`LOG_MODE=single` 写精确路径 `app.log`、跨天不切割、不清理旧文件；非法 mode 时 `New` 返回错误 | `go test ./logging -run TestMode` |
| 按日切割 | 注入时钟跨午夜：先生成 `app-2026-12-22.log`，跨天后写 `app-2026-12-23.log`，两文件内容归属正确；不真实等待 | `go test ./logging -run TestDailyRotate` |
| 文件名规则 | daily 模式 `storage/logs/app.log` → `app-YYYY-MM-DD.log`；无扩展名路径同样正确；目录不存在自动创建 | `go test ./logging -run TestFileNaming` |
| 过期清理 | 临时目录预置过期日志、未过期日志、无关文件：只删除过期且匹配命名模式的日志；`RetentionDays=0` 不清理 | `go test ./logging -run TestRetention` |
| 时区 | `APP_TIMEZONE=PRC` 等价 `Asia/Shanghai`；日志时间偏移与跨天日期按全局 APP 时区计算 | `go test ./logging -run TestTimezone` |
| 并发写入 | 多 goroutine 同时写：行完整无交错、不丢行；`go test -race ./logging` 通过 | `go test -race ./logging` |
| 写入失败回退 | 文件目录不可写时写 stderr、不 panic、不阻塞；错误提示限频 | `go test ./logging -run TestFallback` |
| context | `Into`/`From` 往返；无 logger 回退 `slog.Default()`；nil logger 退出安全 | `go test ./logging -run TestContext` |
| 关闭 | 调用 close 后文件句柄关闭且幂等；后续写入不 panic | `go test ./logging -run TestClose` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 日志库 | 标准库 `log/slog`，返回 `*slog.Logger` |
| 日志模式 | `LOG_MODE=daily`（默认，按日切割）/ `single`（单一日志文件，不切割不清理） |
| 输出 | console（stdout）+ 文件，默认 text；JSON 可配；两者共用同一格式 |
| 文件路径 | daily：`LOG_FILE`（默认 `storage/logs/app.log`）→ `app-YYYY-MM-DD.log`；single：`LOG_FILE` 原样；空串关闭文件 |
| 保留清理 | daily 模式 `LOG_RETENTION_DAYS=14`；启动与跨天清理；0 关闭；single 模式不清理 |
| 时区 | 全局 `APP_TIMEZONE=Asia/Shanghai`，`PRC` 别名；影响日志时间与跨天日期；不再读取裸 `TIMEZONE` |
| 写入方式 | 同步写；不逐条 fsync；关闭时关闭文件 |
| 文件失败 | 回退 stderr，不 panic、不阻塞，错误限频 |
| 日志级别 | `LOG_LEVEL` 是日志最低级别（默认 `info`），独立配置，不随 `APP_DEBUG` 改变；`APP_DEBUG=true` 的 debug 级日志需 `LOG_LEVEL=debug` 才输出 |
| gorm 适配 | 放 `database` 包；SQL 调试与参数值跟随全局 `APP_DEBUG`（database 的 `Config.Debug`），输出仍受 `LOG_LEVEL` 过滤；`SlowThreshold` 在 database 配置 |
| redis 适配 | 放 `redis` 包；命令调试日志跟随全局 `APP_DEBUG`（redis 的 `Config.Debug`），输出仍受 `LOG_LEVEL` 过滤；`SlowThreshold` 在 redis 配置 |
| 本期不做 | 异步写入、压缩、按大小切割、按组件级别覆盖、自动脱敏、远程采集 |
