# config 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/config/`
> 设计文档：[docs/config.md](../config.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 从真实环境变量与 `.env` 文件加载配置，真实环境变量优先，多文件按传入顺序覆盖；
- 用类型化方法读取字符串、布尔、整数、浮点、时长与逗号分隔列表，缺失时使用默认值；
- 用 `Require` 声明必填项，并用 `env.Err()` 一次汇总缺失与解析错误（错误只含键名与原因）；
- 用 `Group(prefix)` 按子系统前缀分组读取配置，错误仍汇总到根 `Env`；
- 用 `config.AppFromEnv(env)` 读取全局 `APP_*`（名称、环境、调试、时区、语言与回退语言）。

各配置键的完整定义与默认值以 [docs/config.md](../config.md) 与 [`configuration.md`](../configuration.md) 为准，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 示例只需要一个必填项 `API_KEY`，已写入 [`examples/config/.env.example`](../../examples/config/.env.example)；其余读取项都有默认值。

```bash
cd examples/config
cp .env.example .env
```

## 快速开始

```bash
cd examples/config
cp .env.example .env
go run .
rm .env
```

预期输出包含 `msg=配置已加载` 且无 `level=ERROR`，字段示例如下：

```text
time=... level=INFO msg=配置已加载 name=gin-simple-framework env=production debug=false timezone=Asia/Shanghai locale=zh-CN fallback_locale=en rate_limit=100 shutdown_timeout=10s cache_ttl=10m0s tags=[]
```

## 功能：加载 .env 与真实环境变量

`config.NewEnv(".env")` 读取 `.env` 文件作为本地兜底，文件不存在不算错误；真实环境变量优先级更高。需要叠加多个本地文件时显式传入：

```go
env := config.NewEnv(".env", ".env.local") // 后传覆盖先传
```

显式空串按“已设置”处理：字符串得到空串，类型化值解析失败则记入 `env.Err()` 并回退默认值。解析错误包含文件与行号；错误消息不拼接配置值。

## 功能：类型化读取与默认值

示例 [`examples/config/main.go`](../../examples/config/main.go) 中的读取方式：

```go
env := config.NewEnv(".env")
app := config.AppFromEnv(env)
webCfg := web.ConfigFromEnv(env)
logCfg := logging.ConfigFromEnv(env)

rateLimit := env.Int("RATE_LIMIT", 100)
tags := env.List("APP_TAGS")     // 逗号分隔，去空白、丢空项
apiKey := env.Require("API_KEY") // 必填；缺失或空串记入 env.Err()
timeout := env.Duration("HTTP_SHUTDOWN_TIMEOUT", 10*time.Second)
```

`String`、`Bool`、`Int`、`Int64`、`Float64`、`Duration`、`List`、`Require`、`Has`、`HasPrefix`、`AddError` 的行为见 [docs/config.md](../config.md)「类型与 API」。`Has`/`HasPrefix` 只检查键是否存在，不解析值、不产生 `env.Err()`。

## 功能：按前缀分组

子系统配置用 `env.Group("PREFIX_")` 读取，分组视图拼接前缀后查找键，共享根 `Env` 的数据与错误汇总：

```go
cacheEnv := env.Group("CACHE_")
cacheTTL := cacheEnv.Duration("TTL", 10*time.Minute) // 读 CACHE_TTL
```

分组不复制 map、不修改根 `Env`；分组里的错误仍出现在根 `env.Err()`，错误中的键名为完整键名（如 `CACHE_TTL`）。空 prefix 返回原视图。

## 功能：错误聚合与统一检查

所有组件先读取自己的配置，最后统一检查一次 `env.Err()`：

```go
if err := env.Err(); err != nil {
	slog.Error("配置错误", "err", err)
	return
}
```

缺失的 `Require` 项、非法布尔/数值/时长等会一次列出，消息只含键名与原因。组件也可调用 `env.AddError(key, reason)` 补充无法用类型化 getter 表达的校验失败。

## 功能：全局 APP_* 配置

全局应用配置统一由 `config.AppFromEnv(env)` 读取，不在 config 包建全局单例：

```go
app := config.AppFromEnv(env)
// app.Name、app.Env、app.Debug、app.Timezone、app.Locale、app.FallbackLocale
```

各子系统 `ConfigFromEnv` 读取自己需要的全局字段（如日志时区、调试开关），不重复定义别名键。`APP_DEBUG` 是唯一调试开关；`LOG_LEVEL` 独立控制日志最低级别。字段与默认值见 [docs/config.md](../config.md)。

## 功能：示例中的日志与配置接线

示例用项目 `logging` 组件输出加载结果：先读取 `logging.ConfigFromEnv(env)`，统一检查 `env.Err()` 后再 `logging.New(logCfg)`，并 `defer closeLog()`。配置错误发生在日志初始化前，用标准库 `slog.Error` 兜底输出。页面 `config.md` 与 `logging.md` 的示例代码保持一致。

## 常见问题

- **真实环境变量和 `.env` 谁优先？** 真实环境变量优先；多个 `.env` 文件后传入的覆盖先传入的。
- **不写某项会怎样？** 缺失键静默使用该组件 `ConfigFromEnv` 的默认值；不要为了“写全”把默认值抄进 `.env`。
- **显式留空会怎样？** 空串算已设置：字符串得到空串；数值/布尔/时长解析失败会记入 `env.Err()` 并回退默认值；`Require` 对空串记缺失错误。
- **为什么可选模块的残留 env 键没生效？** 框架 `app` 只为 `Options.Modules` 显式启用的模块读取并校验配置；独立调用组件的 `ConfigFromEnv` 时由调用方负责。见 [docs/app.md](../app.md)。
- **启动后修改环境变量会影响已有 `Env` 吗？** 不会；启动后修改环境变量不影响已经读取的值。
- **配置错误会泄露密码吗？** 框架错误只包含键名与原因，不包含配置值；日志中不要主动打印敏感值。

## 相关链接

- 设计文档：[docs/config.md](../config.md)、[docs/logging.md](../logging.md)、[docs/app.md](../app.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/config/](../../examples/config/)、[examples/config/main.go](../../examples/config/main.go)、[examples/config/.env.example](../../examples/config/.env.example)
- 手册：[用户开发者使用手册](README.md)、[logging.md](logging.md)
