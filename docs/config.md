# config 设计（环境变量 / .env）

> 状态：已实现｜日期：2026-12-24
> 模块装配：核心模块始终装配；可选模块（Database/Redis/Cache/Queue/Filesystem/APIDoc/WebSocket）由 `app.Options.Modules` 显式启用，启用后才读取对应 env（未启用时不读取、不校验、残留键被忽略）；`Options.Packages` 仅用于自定义扩展；详见 [app.md](app.md)「显式模块装配（Options.Modules）」
> 用法示例：`examples/config/main.go`、`examples/config/.env.example`
> 包路径：`github.com/yekern/gin-simple-framework/config`

## 一句话

配置统一从环境变量读取，本地开发用 `.env` 兜底（真实环境变量优先）；`config.Env` 提供类型化取值、默认值、必填校验和错误聚合；`APP_*` 是全局应用配置（名称、环境、调试、时区），由 `config.AppFromEnv(env)` 统一读取并归一；组件各自提供 `ConfigFromEnv(env)`。不做动态配置、运行时覆盖、配置中心，也不在 config 里做敏感值脱敏。

## 怎么用

```go
env := config.NewEnv(".env") // 不传默认读 ".env"；文件不存在不算错误

// 组件先读自己的配置（key 在各自文档定义，如 HTTP_PORT、DB_*）
webCfg := web.ConfigFromEnv(env)

// 全局 APP_* 配置：所有子系统共用（不建全局单例）
app := config.AppFromEnv(env)
// app.Name / app.Env / app.Debug / app.Timezone / app.Locale / app.FallbackLocale
// APP_TIMEZONE 默认 Asia/Shanghai（PRC 归一）；APP_LOCALE 默认 zh-CN；APP_FALLBACK_LOCALE 默认 en

// 业务/新子系统也可以按前缀分组读取自己的配置
cacheEnv := env.Group("CACHE_")
cacheTTL := cacheEnv.Duration("TTL", 10*time.Minute) // 读 CACHE_TTL

// 业务自己的配置
port := env.Int("HTTP_PORT", 8080)
timeout := env.Duration("HTTP_SHUTDOWN_TIMEOUT", 10*time.Second)
limit := env.Int("RATE_LIMIT", 100)
debug := env.Bool("APP_DEBUG", false)
tags := env.List("APP_TAGS")     // 逗号分隔
apiKey := env.Require("API_KEY") // 必填业务配置示例，缺失记入 env.Err()

// 所有读取完成后统一检查一次
if err := env.Err(); err != nil {
    return err // 缺失/非法一次列全
}
```

`.env` 示例（只写启动必需和本部署要改的项；其余都有默认值，见各模块文档）：

```dotenv
APP_NAME=gin-simple-framework
APP_ENV=local
APP_DEBUG=false

# 示例代码里唯一 Require 的键（数据库不用 DSN，连接参数由 DB_* 传给 database.ConfigFromEnv）
API_KEY=change-me

# 可选覆盖示例（不写即用默认值）：
# APP_TIMEZONE=Asia/Shanghai / APP_LOCALE=zh-CN / APP_FALLBACK_LOCALE=en
# HTTP_PORT=8080 / HTTP_SHUTDOWN_TIMEOUT=10s
# RATE_LIMIT=100 / APP_TAGS=web,api / CACHE_TTL=10m
```

## 类型与 API

```go
type App struct {
    Name           string // APP_NAME，默认 "app"
    Env            string // APP_ENV，默认 "production"
    Debug          bool   // APP_DEBUG，默认 false
    Timezone       string // APP_TIMEZONE，默认 "Asia/Shanghai"；"PRC" 归一为 "Asia/Shanghai"；空回退默认
    Locale         string // APP_LOCALE，默认 "zh-CN"；空回退默认
    FallbackLocale string // APP_FALLBACK_LOCALE，默认 "en"；空回退默认
}

func AppFromEnv(env *Env) App // 全局应用配置；只读 APP_*，不做单例

func NewEnv(files ...string) *Env // 默认 ".env"；可传多个文件

func (e *Env) String(key, fallback string) string
func (e *Env) Bool(key string, fallback bool) bool
func (e *Env) Int(key string, fallback int) int
func (e *Env) Int64(key string, fallback int64) int64
func (e *Env) Float64(key string, fallback float64) float64
func (e *Env) Duration(key string, fallback time.Duration) time.Duration
func (e *Env) List(key string) []string // 逗号分隔，去空白、丢空项
func (e *Env) Require(key string) string // 缺失或为空：记入 Err()，返回 ""
func (e *Env) Has(key string) bool // key 是否存在（真实环境或 .env；显式空串也算存在）
func (e *Env) HasPrefix(prefix string) bool // 是否存在任意以 prefix 开头的 key
func (e *Env) AddError(key, reason string) // 组件补充校验失败时记入 Err()，错误只含键名与原因
func (e *Env) Group(prefix string) *Env // 返回带前缀的分组视图，错误仍汇总到根 Env
func (e *Env) Err() error // nil 表示无错误；否则汇总全部问题
```

## 配置分组与注入

配置按“子系统”分组，不建一个包含所有子系统配置的全局大结构体：

- **每个子系统自己定义配置结构体 + `ConfigFromEnv(env)`**，例如 `web.ConfigFromEnv(env) web.Config`、`database.ConfigFromEnv(env) database.Config`、`redis.ConfigFromEnv(env) redis.Config`（全部返回值类型）。这是该子系统的配置分组，也是注入单位；子系统只依赖自己需要的字段。
- **装配在 main 里完成**：先对各组件调用 `ConfigFromEnv(env)`，统一检查 `env.Err()`，再把各自的 Config 传给对应组件：

```go
env := config.NewEnv(".env")

webCfg := web.ConfigFromEnv(env)
dbCfg := database.ConfigFromEnv(env)
redisCfg := redis.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}

r, err := routing.New(webCfg)
dbMgr, err := database.Open(ctx, dbCfg, logger)
redisMgr, err := redis.Open(ctx, redisCfg, logger)
```

- **`Env.Group(prefix)` 只做 key 前缀作用域**，方便子系统内部按前缀读取 env，不引入新的配置对象：

```go
type Config struct {
    Port       int
    Shutdown   time.Duration
}

func ConfigFromEnv(env *config.Env) Config {
    e := env.Group("HTTP_")
    return Config{
        Port:     e.Int("PORT", 8080),
        Shutdown: e.Duration("SHUTDOWN_TIMEOUT", 10*time.Second),
    }
}
```

`Group("HTTP_")` 里 `e.Int("PORT", ...)` 读取 `HTTP_PORT`；`Group` 与原 `Env` 共享 `.env` 数据和错误汇总，分组里读到的错误仍出现在根 `env.Err()` 中，错误消息里的键名是完整 key（如 `HTTP_PORT`）；空 prefix 返回原视图；分组本身不改值、不复制 map。前缀按原样拼接（约定以 `_` 结尾，如 `HTTP_`、`DB_`）。

- **全局应用配置（`APP_*`）** 放在 `config.App` 里：`APP_NAME`（默认 `app`）、`APP_ENV`（默认 `production`）、`APP_DEBUG`（默认 `false`）、`APP_TIMEZONE`（默认 `Asia/Shanghai`，`PRC` 归一为 `Asia/Shanghai`）、`APP_LOCALE`（默认 `zh-CN`）、`APP_FALLBACK_LOCALE`（默认 `en`）。`config.AppFromEnv(env)` 是唯一读取/默认值/归一入口；各子系统的 `ConfigFromEnv` 读取自己需要的全局字段（logging/database 的 `Timezone` 读 `APP_TIMEZONE`；schedule 的 `Timezone`/`Environment` 读 `APP_TIMEZONE`/`APP_ENV`；cache 的默认前缀读 `APP_NAME`；console 读 `APP_NAME`；web/database/redis 的 `Debug` 读 `APP_DEBUG`）；**i18n/validation 没有 `ConfigFromEnv`**，由 main 把 `AppFromEnv(env).Locale/FallbackLocale` 传给 `i18n.New`，validation 通过 `WithTranslator`/`WithDefaultLocale` 接收，不建全局配置单例，也不把 APP_* 放进业务子系统自己的前缀下。
- 子系统配置仍按各自前缀（`HTTP_*`、`CORS_*`、`DB_*`、`REDIS_*`、`CACHE_*`、`QUEUE_*`、`SCHEDULE_*`、`FILESYSTEM_*`、`JWT_*`、`LOG_*`）分组；`APP_*` 是全局命名空间，其他模块不再重复定义时区/环境/调试别名；原裸 `TIMEZONE` 已改名为 `APP_TIMEZONE`，不再读取旧键。

## 调试开关

**`APP_DEBUG` 是唯一的调试开关**（默认 `false`）。各组件通过 `config.AppFromEnv(env).Debug` 读取，不再定义各自的调试环境变量（不再有 `HTTP_MODE`、`DB_LOG_SQL_VALUES`、`DB_DEBUG` 等）：

| 组件 | `APP_DEBUG=false`（默认） | `APP_DEBUG=true` |
|---|---|---|
| `web` | gin `release` 模式；未知错误响应只给通用消息（日志保留真实错误） | gin `debug` 模式；未知错误响应可带 `err.Error()` |
| `database` | gorm 只记查询错误与慢 SQL，SQL 不展开参数值 | 所有 SQL 以 debug 级别记录，并展开参数值（SQL 参数可能含敏感数据，仅用于开发/排障） |
| `redis` | Hook 只记错误与慢命令，不记录参数 | 每条命令额外以 debug 级别记录（`command`/`key`/`duration`，仍不记录 value、密码、完整参数） |
| `logging` | 不受 `APP_DEBUG` 影响：最低级别由 `LOG_LEVEL` 独立配置（默认 `info`） | 同左 |

- `LOG_LEVEL` 是日志最低级别（默认 `info`），独立配置、不随 `APP_DEBUG` 改变；`APP_DEBUG=true` 产生的 debug 级调试日志（SQL 逐条、Redis 命令）只有 `LOG_LEVEL=debug` 时才会实际输出；
- `SlowThreshold`（database/redis）是性能阈值配置，不是调试开关；
- 安全行为不随 `APP_DEBUG` 放开：日志仍不打印密码/token/DSN；`auth` 不因调试模式输出 token。

## 最小化 `.env` 与可选覆盖

**原则：`.env` 只写“不写就无法启动”或“本部署需要与默认值不同”的配置，其余键都不写，需要时查模块文档按需覆盖。**

| 类别 | 写进 `.env` 的内容 | 例子 |
|---|---|---|
| 必需的密钥/标识 | 代码里 `Require` 且无默认值的项 | 使用 auth 时的 `JWT_SECRET`、MySQL/PostgreSQL 的 `DB_DATABASE`、S3 的 `FILESYSTEM_<NAME>_BUCKET` |
| 本部署与默认不同 | 生产主机/密码、不同端口、驱动、多连接声明、跨域域名 | `DB_DRIVER=postgres`、`DB_HOST`、`REDIS_CONNECTIONS=cache,queue`、`CORS_ALLOWED_ORIGINS` |
| 本地开发临时开关 | 需要改默认调试/环境时 | `APP_ENV=local`、`APP_DEBUG=true`、`DB_DRIVER=sqlite` |
| 其余所有项 | **不写**，用默认值；需要覆盖时才写 | 日志格式/切割、HTTP 超时、池大小、慢 SQL 阈值、重试次数、队列名、时区、语言、TTL 等 |

规则：

- **默认值由各组件的 `ConfigFromEnv` 负责**：缺失的键回退到默认值；不要为了“写全”把整张配置表复制进 `.env`；
- **完整配置表只维护在模块文档里**（单一事实源），`.env.example` 保持最小并用注释指向对应文档；改默认值/新增 key 只改模块文档和 `ConfigFromEnv` 两处，不在示例中重复维护；
- **模块文档索引**：全局 `APP_*` 见本文件；`LOG_*` 见 [logging.md](logging.md)；`HTTP_*`/`CORS_*` 见 [web.md](web.md)；`DB_*` 见 [database.md](database.md)；`REDIS_*` 见 [redis.md](redis.md)；`CACHE_*` 见 [cache.md](cache.md)；`QUEUE_*` 见 [queue.md](queue.md)；`FILESYSTEM_*` 见 [filesystem.md](filesystem.md)；`JWT_*` 见 [auth.md](auth.md)；`SCHEDULE_*` 见 [schedule.md](schedule.md)；路由本身没有 env 配置；
- **按 `Options.Modules` 显式装配**：env 键本身不再启用模块；`app.New` 只为 `Options.Modules` 启用的模块读取/校验对应配置（未启用模块的残留 `DB_*`/`REDIS_*`/`CACHE_*`/`QUEUE_*`/`FILESYSTEM_*`/`API_DOCS_*`/`WEBSOCKET_*` 键被忽略）；详见 [app.md](app.md)「显式模块装配（Options.Modules）」；
- **`Has` / `HasPrefix`**：只检查已合并环境（真实环境 + `.env`）中的 key 是否存在，不解析值、不记录 `env.Err()`；`Group(prefix)` 视图上调用时实际检查完整前缀（分组前缀 + 参数）；显式空串算存在；`HasPrefix` 不再用于 `app` 的模块启用判定；
- **空串与缺失不同**：缺失用默认值；显式空串按“已设置”处理（见上节行为规则），不要把可选覆盖写成空值；
- `.env` 不提交 git；`.env.example` 提交且保持最小；真实密码/密钥由部署环境（K8s Secret、systemd EnvironmentFile、平台变量）注入；
- 对本地零外部依赖的 API：`.env` 可以只有 `APP_NAME`/`APP_DEBUG`，甚至完全不写（全部走默认值：`:8080`、console+daily 日志、memory 等）。

## 行为规则

- **优先级**：真实环境变量 > 后传入的 `.env` 文件 > 先传入的 `.env` 文件。文件不存在忽略；解析错误记录 `文件:行号`。
- **`.env` 语法**：使用 `github.com/joho/godotenv` 解析（空行、`#` 注释、`export ` 前缀、单双引号、常见转义）。
- **分组**：`Group(prefix)` 返回新视图，所有读取在拼接 `prefix + key` 后查找；错误共享并汇总到根 `Env.Err()`；不修改原 `Env`。
- **类型解析**：`Duration` 用 `time.ParseDuration`（如 `10s`、`2m`）；`Bool`、`Int`/`Int64`、`Float64` 用标准解析。解析失败不 panic、不退出：记入 `env.Err()`，返回 fallback（`Require` 返回 `""`）。
- **`List`**：按逗号拆分，`strings.TrimSpace` 后去掉空项；未设置返回空切片。
- **`Require`**：缺失或值为空串记错，返回 `""`。错误只含键名和原因，不含值。
- **`AddError`**：组件对无法用类型化 getter 表达的校验失败（如负 Duration）调用 `AddError(key, reason)`，记入同一个错误汇总并遵循前缀视图；错误同样只含键名和原因，不含值。
- **`Err()`**：聚合所有问题；同一问题重复检查不重复累积；可通过 `errors.Is/As` 判断或直接打印。
- **key 命名**：大写蛇形；全局应用配置统一用 `APP_*`（`APP_NAME`、`APP_ENV`、`APP_DEBUG`、`APP_TIMEZONE`、`APP_LOCALE`、`APP_FALLBACK_LOCALE`）；子系统用自己前缀（`HTTP_*`、`CORS_*`、`DB_*`、`REDIS_*`、`CACHE_*`、`QUEUE_*`、`SCHEDULE_*`、`FILESYSTEM_*`、`JWT_*`、`LOG_*`）。不再使用裸 `TIMEZONE`，也不再使用 `HTTP_MODE`、`DB_LOG_SQL_VALUES` 等分散的调试开关。
- **组件读取**：每个组件提供 `XxxConfigFromEnv(env *config.Env) XxxConfig`，内部用上面的类型化方法读 key、填默认值，不使用结构体 tag 反射。调用顺序：先调用所有 `FromEnv`，最后统一检查 `env.Err()`。
- **环境变量为空**：已设置但值为空串按“已设置”处理；`String` 返回空串；数值/布尔/Duration 解析失败（含空串）记入 `env.Err()` 并返回 fallback（不同于未设置时静默用 fallback）；`Require` 对空串记缺失错误并返回 `""`。
- **错误消息**：只包含键名与原因（文件解析错误带文件与行号），不把配置值拼进错误。

## 文件布局

```text
config/
├── env.go       // Env、类型化取值、Require、List、Group、Err
└── *_test.go
```

示例：`examples/config/main.go`、`examples/config/.env.example`。

## 边界与不做

- 不做动态配置、JSON 文件轮询、热更新、运行时覆盖层、配置中心、YAML/TOML、写入 `.env`。
- 不做 `Secret` 类型/自动脱敏，也不做日志过滤；敏感值由使用方自行避免打印（需要时在 logging 模块设计里处理）。
- 不在 `config` 包里定义把所有子系统拼在一起的全局大配置结构体；只有 `config.App` 这个全局 `APP_*` 小结构体（名称/环境/调试/时区）；其余配置分组属于各子系统，`config` 只提供 `Env` 和 `Group` 前缀视图。
- 不做结构体 tag 反射绑定；配置读取集中在各组件 `ConfigFromEnv` / 业务启动代码。
- 不做环境分层文件自动合并（如 `.env.local` 自动叠加）；需要多文件时显式传 `NewEnv(".env", ".env.local")`。
- 启动后修改环境变量不会影响已读取的值；测试用 `t.Setenv` 后调用 `NewEnv()` 即可。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 优先级 | 真实环境变量覆盖 `.env`；后传文件覆盖先传文件；多文件顺序正确 | `go test ./config -run TestEnvPrecedence` |
| 类型读取与默认值 | String/Bool/Int/Int64/Float64/Duration 正确解析；未设置返回 fallback；空串按已设置处理 | `go test ./config -run TestEnvTypes` |
| 错误聚合 | 多个非法值与 `Require` 缺失一次出现在 `Err()`；消息只含键名不含值；重复调用不重复累积 | `go test ./config -run TestEnvErrors` |
| `.env` 文件 | 文件不存在忽略；格式错误报文件与行号；注释/引号/export 正常；List 拆分去空 | `go test ./config -run TestEnvFile` |
| Group 分组 | `env.Group("HTTP_").Int("PORT", ...)` 读 `HTTP_PORT`；未设置回退默认；非法值在根 `env.Err()` 中体现且键名为完整 key；空 prefix 等价根 Env；分组不修改根 Env | `go test ./config -run TestGroup` |
| 全局 App 配置 | `AppFromEnv` 读 `APP_NAME`/`APP_ENV`/`APP_DEBUG`/`APP_TIMEZONE`/`APP_LOCALE`/`APP_FALLBACK_LOCALE` 与默认值；`APP_TIMEZONE=PRC` 归一为 `Asia/Shanghai`、空回退默认；`APP_ENV`/`APP_LOCALE`/`APP_FALLBACK_LOCALE` 为空回退默认；各子系统 `ConfigFromEnv` 用同一值和默认 | `go test ./config -run TestApp` |
| 调试开关 | `APP_DEBUG` 为唯一调试开关：web/database/redis 的 `Config.Debug` 取自 `config.AppFromEnv(env).Debug`；`LOG_LEVEL` 独立控制日志最低级别（默认 `info`），不随 `APP_DEBUG` 改变；不再读取 `HTTP_MODE`、`DB_LOG_SQL_VALUES` | `go test -count=1 -v ./web -run '^TestServer$'`；`go test -count=1 -v ./database ./redis -run '^TestConfigSingle$'`；`go test -count=1 -v ./logging -run '^TestConfig$'`；`go test -count=1 -v ./routing -run '^TestConfigDebug$'` |
| 最小化配置 | 各示例的 `.env.example` 只包含启动必需/本部署差异项，其余键注释或省略并指向模块文档；模块文档的配置表列出完整键与默认值；`app` 只为 `Options.Modules` 启用的模块读取/校验对应键（未启用时不读取也不校验，残留键被忽略）；空环境变量下各 `ConfigFromEnv` 仅对真正的 `Require` 项报错 | `go test -count=1 -v ./examples/app ./examples/app/internal/routes -run '^(TestMinimalConfig\|TestAuthOptional)$'`；`go test -count=1 -v ./app -run '^TestModulesAssembly$'`；`go test -count=1 -v ./logging ./cache ./queue ./schedule ./filesystem ./auth -run '^TestConfig$'`；`go test -count=1 -v ./database ./redis -run '^TestConfigSingle$'`；`go test -count=1 -v ./web -run '^(TestServer\|TestCORS)$'`；`go test -count=1 -v ./config -run '^TestApp$'` |
| 组件配置 | 组件 `ConfigFromEnv(env)` 读取默认值与非法值；非法值在 `env.Err()` 中体现（解析/语义错误） | `go test -count=1 -v ./logging ./cache ./queue ./schedule ./filesystem ./auth -run '^TestConfig$'`；`go test -count=1 -v ./database ./redis -run '^TestConfigSingle$'`；`go test -count=1 -v ./web -run '^(TestServer\|TestCORS)$'` |

> 实测（2026-12-25，T186 收尾）：`go test -count=1 -v ./config -run '^(TestEnvPrecedence|TestEnvTypes|TestEnvErrors|TestEnvFile|TestGroup|TestApp|TestEnvHas)$'` 全部 PASS；全量 `go test -count=1 ./...` 通过（含上述组件配置默认值与 `TestMinimalConfig`/`TestModulesAssembly` 用例），细节见最终验收记录。

### 验收（显式模块装配）

| 场景 | 预期 | 测试 |
|---|---|---|
| Has / HasPrefix | `Has` 判断精确 key 存在（真实环境或 `.env`，显式空串为 true）；`HasPrefix` 判断任意前缀 key 存在；`Group` 视图叠加前缀；只检查存在性，不解析值、不产生 `env.Err()`；两者不参与 `app` 模块启用 | `go test ./config -run '^TestEnvHas$'` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| `.env` 解析 | `github.com/joho/godotenv`（`Read` 读取为 map，不改进程环境）；真实环境变量优先；`.env` 缺失忽略 |
| 多文件 | `NewEnv(".env", ".env.local")` 后传覆盖先传 |
| key 前缀 | 全局用 `APP_*`（`APP_NAME`/`APP_ENV`/`APP_DEBUG`/`APP_TIMEZONE`/`APP_LOCALE`/`APP_FALLBACK_LOCALE`）；子系统用组件前缀（如 `HTTP_PORT`、`DB_*`、`QUEUE_*`）；不再使用裸 `TIMEZONE` |
| 全局应用配置 | `config.App{Name, Env, Debug, Timezone, Locale, FallbackLocale}` + `AppFromEnv(env)`；默认 `APP_NAME=app`、`APP_ENV=production`、`APP_DEBUG=false`、`APP_TIMEZONE=Asia/Shanghai`（`PRC` 归一）、`APP_LOCALE=zh-CN`、`APP_FALLBACK_LOCALE=en`；无全局单例 |
| 调试开关 | 只有 `APP_DEBUG` 一个调试开关；各组件 `Debug` 字段由它派生；不再有 `HTTP_MODE`、`DB_LOG_SQL_VALUES` 等独立调试 key；`LOG_LEVEL` 是独立的最低日志级别（默认 `info`），与 `APP_DEBUG` 无关 |
| `.env` 最小化 | `.env`/`.env.example` 只写必需项和覆盖项；其余全部用默认值；完整 key 与默认值仅在各模块文档配置表中维护；`.env.example` 用注释指向文档 |
| 类型解析 | 缺失键静默用 fallback；显式空串/非法值记入 `env.Err()` 并返回 fallback；`Require` 空串缺失记错返回 `""`；`List` 丢空项（见各模块对空列表的约定） |
| 空串行为 | 视为已设置；类型解析失败记错并返回 fallback |
| Secret 脱敏 | 不做；由使用方/日志模块处理 |
| 配置分组 | 各子系统自带 `Config` + `ConfigFromEnv(env)` 作为注入单位；`Env.Group(prefix)` 提供前缀视图；不做全局大 Config |
| 不做 | 动态配置、运行时覆盖、配置中心、YAML/TOML、tag 反射 |
