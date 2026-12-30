# app 设计（应用骨架与装配）

> 状态：已实现｜日期：2026-12-24
> 装配归属（T84–T86 已实现）：装配实现收进框架 `app` 包（`github.com/yekern/gin-simple-framework/app`）；生成项目删除 `internal/application`，只保留 `Options` 清单与业务扩展；自定义扩展服务由 `Package` 实例持有并经闭包注入（不往 `App` 加字段、不提供服务定位器）
> 模块装配：核心模块始终装配；可选模块由 `Options.Modules` 显式声明（默认零值 = 不装配、不读取/校验对应 env），不再提供 `Database()/Redis()/Cache()/Queue()/Filesystem()` 构造函数；`Packages` 仅保留给开发者自定义扩展（见「显式模块装配」）
> 默认栈：SQLite + memory cache + database queue + local filesystem + 数据库 `refresh_tokens`（无 Redis 默认依赖）；默认迁移同时包含 `cache_entries`（切换 `CACHE_DRIVER=database` 即可用，无需另写迁移）
> 用法示例：`examples/app/`
> 关联文档：[config.md](config.md)、[logging.md](logging.md)、[web.md](web.md)、[routing.md](routing.md)、[database.md](database.md)、[redis.md](redis.md)、[cache.md](cache.md)、[queue.md](queue.md)、[schedule.md](schedule.md)、[auth.md](auth.md)、[filesystem.md](filesystem.md)、[console.md](console.md)、[validation.md](validation.md)、[i18n.md](i18n.md)、[apidoc.md](apidoc.md)、[websocket.md](websocket.md)

## 一句话

**一个二进制 + 一份 `Options` 装配 + console 子命令决定进程角色**（参考 laravel-go 的 `laravel.Options` / `laravel.Run`）：

- 所有角色都是同一个二进制的子命令：不带参数（默认 `serve`）、`serve`、`queue:work`、`schedule:run`、`schedule:work`、`db:*`、业务自定义命令；
- 装配只写在一处：框架 `app` 包的 `Options` + `New`（`github.com/yekern/gin-simple-framework/app`）。`main.go` 只填 `Options` 并调用 `app.Run`，不写装配流程；生成项目不拷贝 `internal/application`；核心模块（config/logging/i18n/validation/web/console/schedule）不依赖任何外部服务、始终装配；可选模块（Database/Redis/Cache/Queue/Filesystem/APIDoc/WebSocket）由 `Options.Modules` 显式启用，未启用时不读取也不校验对应 env、`App` 字段为 nil、不注册对应命令，**不配置任何模块即可启动只提供 API 的服务**；`Options.Packages` 仅用于自定义扩展；`auth`/JWT 不属于应用骨架，需要时由业务手动构造并注入；
- 每个子系统在 `Options` 里有一个明确的注册入口（`Modules`、`Routes`、`Jobs`、`Commands`、`Schedule`、`QueueEvents`、`Messages`、`Validation`、`Configure`），新增功能改 `Options` 或新增文件，不再往 `main` 里堆 `if`/`switch` 和连接初始化。

与 laravel-go 的差别：配置仍按模块通过 `config.Env` 读取（不设全局大 `Config`），路由/控制器仍是我们自己的 `routing.Engine`（gin 之上）+ `(any, error)` 处理器，不引入包注册表/依赖注入容器/scope 单例。

## 目录结构

```text
my-app/
├── cmd/
│   └── app/main.go             # 唯一入口：构造 Options → app.Run(ctx, os.Args[1:], opts)
├── internal/
│   ├── model/                  # gorm 模型（示例含 auth 的 AuthIdentifier/AuthPassword）
│   ├── repo/                   # 可选：应用层数据访问（gsf make repo 生成；不是框架包）
│   ├── service/                # 可选：跨 handler/command 复用的业务服务（gsf make service 生成）
│   ├── handler/                # HTTP 控制器（返回 (any, error) 的 DataHandlerFunc；不读 env）
│   ├── middleware/             # 可选：业务中间件（gsf make middleware 生成；web.WrapMiddleware 挂载）
│   └── routes/                 # 路由注册：Register(r *routing.Engine, a *app.App) error
├── commands/                   # 自定义 console 命令（一命令一文件 + commands.All(db)）
├── jobs/                       # 队列作业（一作业一文件 + jobs.All()）
├── tasks/                      # 可选：定时任务注册函数（gsf make task 生成；在 registerSchedule 中调用）
├── migrations/                 # 数据库迁移（一迁移一文件；init 里 database.Register）
├── factories/                  # 模型工厂（一模型一文件；gsf make factory 生成）
├── seeders/                    # 填充（一 seeder 一文件 + seeders.All()；gsf make seeder 生成）
├── lang/                       # i18n 消息（一语言一个 Go map 文件 + Messages()）
├── storage/                    # 运行期目录（logs/app/cache/sqlite），不提交 git
├── .env.example                # 配置键模板，提交 git；.env 不提交
└── go.mod
```

各目录写法沿用对应模块文档：

| 目录 | 约定 |
|---|---|
| `migrations/` | 每个文件 `init()` 调 `database.Register("YYYYMMDD_描述", 实例)`；`cmd/app/main.go` 空导入 `_ "module/migrations"` 一次；`./app db:migrate` 执行 |
| `factories/` | `XxxFactory` + `Definition(f *database.Faker)` + `NewXxxFactory()`；不导出共享全局变量 |
| `seeders/` | 每个 seeder 实现 `database.Seeder`；`seeders.All()` 列出顺序；`./app db:seed [name]` |
| `jobs/` | 每作业一个 struct + `Handle(ctx) error`（可选 `JobName`/`JobOptions`）；`jobs.All()` 传入 `Options.Jobs` |
| `commands/` | 每命令一个 struct + `Name/Description/Run`（可选 `Flags`）；`commands.All(db)` 返回列表，由 `Options.Commands` 注入依赖 |
| `lang/` | `lang.ZHCN` / `lang.EN` 等 `map[string]string`；`lang.Messages()` 返回 `map[string]map[string]string` |
| `internal/handler` | 只写 `(any, error)`；不拼响应封套、不手工 `c.JSON`（文件/流式响应例外） |
| `internal/repo` | 可选应用层数据访问（`gsf make repo` 生成）：包装 `*gorm.DB` 的薄结构；框架 `database` 包仍直接返回 `*gorm.DB`，复杂查询直接用 gorm |
| `internal/service` | 跨 handler/command 的业务逻辑（`gsf make service` 生成），依赖通过构造注入 |
| `internal/middleware` | 业务中间件 `func(c *web.Context)`（`gsf make middleware` 生成）；路由或组用 `web.WrapMiddleware(...)` 挂载 |
| `tasks/` | 定时任务注册函数（`gsf make task` 生成 `RegisterXxx(s *schedule.Schedule)`）；在 `Options.Schedule` / `registerSchedule` 中调用 |
| `internal/routes` | `Register(r *routing.Engine, a *app.App) error`，依赖从 `App` 取；可按需读取 `a.Env` 做 auth 等业务装配（如手动构造 JWT guard）；返回 error 中止启动 |
| `storage/` | `FILESYSTEM_ROOT`（默认 `storage/app`）、`LOG_FILE`（`storage/logs/app.log`）、`CACHE_FILE_PATH`（`storage/cache`）都放这里；加入 `.gitignore` |

## 运行方式（单二进制）

构建一次：`go build -o myapp ./cmd/app`。同一份 `.env` / 环境变量，不同角色靠子命令区分：

| 角色 / 用途 | 命令 | 说明 |
|---|---|---|
| HTTP 服务 | `./myapp` 或 `./myapp serve` | 无参数默认 `serve`；监听 `HTTP_HOST` + `HTTP_PORT`（默认 `:8080`），收到 `SIGINT/SIGTERM` 后优雅停机；可水平扩容 |
| 队列 worker | `./myapp queue:work --queue=high,default` | 支持 `--once`、`--tries`、`--timeout`、`--backoff`、`--sleep`；可启动多个进程；HTTP 进程只 `Dispatch` 不消费 |
| 定时任务（生产，分钟级） | crontab：`* * * * * cd /srv/myapp && ./myapp schedule:run >> /dev/null 2>&1` | 每分钟一次进程（需在秒 0 内完成时间采样，启动延迟跨过第 0 秒会跳过该分钟）；多实例依赖 `schedule` 的 Redis 抢锁 |
| 定时任务（生产，秒级） | `./myapp schedule:work` | 长驻进程按整秒循环，单 tick 任务失败记录日志后继续；多实例依赖 `schedule` 的 Redis 抢锁（或使用支持秒字段的外部 cron 每秒调用 `schedule:run`） |
| 定时任务（本地） | `./myapp schedule:work` | 按整秒循环 |
| 数据库迁移 | `./myapp db:migrate`、`db:migrate:rollback`、`db:migrate:status` | 发布步骤执行一次（单实例），不随 HTTP 自动执行 |
| 数据填充 | `./myapp db:seed`、`./myapp db:seed users` | 全部按 `seeders.All()` 顺序，或只跑指定 `Name()` |
| 自定义命令 | `./myapp user:count` | `Options.Commands` 注册的命令 |
| 路由列表 | `./myapp route:list`（可选 `--path`/`--name`/`--method`） | 由 `console/commands.RouteList` 提供；触发 `Engine.Build()`，路由冲突在此时报错 |
| 帮助 / 版本 | `./myapp list`、`./myapp help db:seed`、`./myapp --version` | 由 `console` 提供 |

部署：**一个二进制、一份镜像**，不同 Deployment/容器用不同 command 启动即可（web=`./myapp`，worker=`./myapp queue:work ...`，分钟级定时任务=`./myapp schedule:run`，秒级定时任务=`./myapp schedule:work`）；迁移和种子不放进 HTTP 启动流程；worker / schedule 各自独立伸缩。不需要为每种角色编译不同二进制。

## 装配：框架 `app` 包（`Options` + `App`）

> 装配实现在框架 `app/`（`app.go`、`modules.go`、`packages.go`），生成项目不包含装配代码；项目只填 `Options` 与业务扩展。

### `cmd/app/main.go`（只填 Options）

```go
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/yekern/gin-simple-framework/app"
	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/examples/app/commands"
	"github.com/yekern/gin-simple-framework/examples/app/internal/routes"
	"github.com/yekern/gin-simple-framework/examples/app/jobs"
	"github.com/yekern/gin-simple-framework/examples/app/lang"
	_ "github.com/yekern/gin-simple-framework/examples/app/migrations" // init 注册迁移
	"github.com/yekern/gin-simple-framework/examples/app/seeders"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/schedule"
)

const version = "1.0.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Run 内部 defer 关闭资源后再返回，os.Exit 不会跳过清理
	os.Exit(app.Run(ctx, os.Args[1:], app.Options{
		Version:  version,
		Messages: lang.Messages(),
		// 核心模块始终装配；可选模块通过 Options.Modules 显式启用，启用后读取对应 env 配置。
		// 本示例启用 Database/Cache/Queue/Filesystem（SQLite + memory cache + database queue + local filesystem）；
		// 不需要的模块保持零值即可（不读取、不校验对应 env），如简单 API 只填 Routes。
		// 需要 Redis 缓存/队列时需要同时启用 Modules.Redis 并把驱动切到 redis。
		// 认证（JWT）不在框架装配里：需要时由业务在 routes.Register 里手动构造并注入。
		Modules: app.Modules{
			Database:   true,
			Cache:      true,
			Queue:      true,
			Filesystem: true,
		},
		Routes:   routes.Register,
		Jobs:     jobs.All(),
		Seeders:  seeders.All(),
		Schedule: registerSchedule,
		Commands: func(a *app.App) []console.Command {
			if a.DB == nil {
				return nil
			}
			return commands.All(a.DB.Default())
		},
		QueueEvents: registerQueueEvents,
	}))
}
```

`registerSchedule` / `registerQueueEvents` 是普通的 Go 函数，各几行：

```go
func registerSchedule(s *schedule.Schedule, _ *app.App) {
	s.Call("heartbeat", func(ctx context.Context) error {
		logging.From(ctx).Info("心跳")
		return nil
	}).EverySecond()
}

func registerQueueEvents(q *queue.Queue) *queue.Queue {
	return q.OnFailure(func(ctx context.Context, e queue.JobFailed) {
		logging.From(ctx).Warn("队列任务失败",
			"job", e.Job, "id", e.ID, "queue", e.Queue,
			"attempt", e.Attempt, "max_attempts", e.MaxAttempts, "err", e.Err)
	})
}
```

`main.go` 不因接入模块而变长：`config`/`logging`/`database`/`redis`/`cache`/`filesystem`/`queue`/`schedule`/`web`/`console` 的初始化都在框架 `app.New` 里固定一次；`auth` 不在骨架内，需要时由业务路由手动构造注入；业务侧只需要在 Options 对应字段挂注册项。

### `Options` 与 `App`

框架 `app/` 包（`app/app.go`、`app/modules.go`、`app/packages.go`）：

```go
// Package 是自定义扩展包的装配接口。New 按 Options.Packages 列表顺序：
// 第一阶段调用每个包的 Configure(env)（在内置模块配置读取之后、统一 env.Err() 之前），
// 内置模块装配完成后第二阶段按列表顺序执行 Init(ctx, app)。
type Package interface {
	Name() string
	Configure(env *config.Env)
	Init(ctx context.Context, a *App) error
}

// 可选接口：自定义扩展包通过它向 console 注册自己的命令。
type CommandPackage interface {
	Commands(a *App) []console.Command
}

// 清理：自定义包在 Init 中打开资源后用 a.OnClose(fn) 登记关闭函数；
// 自定义服务可保存在 Package 实例上供业务注入，关闭仍走 OnClose。
func (a *App) OnClose(fn func() error) // App.Close 与 New 失败路径按登记逆序调用

// 内置模块不再提供构造函数（Database()/Redis()/Cache()/Queue()/Filesystem() 已删除）：
// 可选模块由 Options.Modules 显式声明，启用后才读取对应 env；详见「显式模块装配」。

// 注意：没有 Auth() Package。auth/JWT 是可选独立包，不进入应用骨架：
// 需要认证的项目在业务代码（routes/服务）里手动构造 auth.JWT[U]、Validate 并注入；
// 没有用户概念的系统不 import auth，也不需要 JWT_* 配置。

// Modules 显式声明要装配的可选模块；零值 = 全部不装配。
type Modules struct {
	Database   bool               // 读取 DB_*
	Redis      bool               // 读取 REDIS_*
	Cache      bool               // 读取 CACHE_*（默认 memory）
	Queue      bool               // 读取 QUEUE_*（默认驱动 redis，需要 Redis）
	Filesystem bool               // 读取 FILESYSTEM_*（默认 local）
	APIDoc     *apidoc.Options    // 非 nil 启用：读取 API_DOCS_*，携带文档信息/安全方案
	WebSocket  *websocket.Options // 非 nil 启用：读取 WEBSOCKET_*，携带代码字段
}

type Options struct {
	Version string
	Env     *config.Env // 为空时从 ".env" + 进程环境读取；测试可注入
	// Packages 是自定义扩展包；内置模块装配由 Modules 声明。
	Packages []Package

	Messages   map[string]map[string]string // locale → map，如 {"zh-CN": lang.ZHCN, "en": lang.EN}
	Validation func(v *validation.Validator) error // 注册自定义规则/消息（可选）

	// Modules 显式声明要装配的可选模块；零值 = 全部不装配。
	Modules Modules

	Routes      func(r *routing.Engine, a *App) error    // 路由与中间件（routing 包）；返回 error 启动失败
	Schedule    func(s *schedule.Schedule, a *App)       // 定时任务定义（不需要外部依赖）
	QueueEvents func(q *queue.Queue) *queue.Queue        // 队列成功/失败/重试/死信回调（需启用 Modules.Queue）
	Jobs        []any                                    // 队列作业类型（需启用 Modules.Queue）
	Seeders     []database.Seeder                        // 数据填充器（需启用 Modules.Database）
	Commands    func(a *App) []console.Command           // 业务自定义命令
	Configure   func(a *App) error                       // 全部装配完成后的最后调整/校验
}

type App struct {
	Env        *config.Env
	Config     config.App
	Logger     *slog.Logger
	Translator *i18n.Translator
	Validator  *validation.Validator

	DB         *database.Manager   // Modules.Database 为 true 时非 nil
	Redis      *redis.Manager      // Modules.Redis 为 true 时非 nil
	Cache      *cache.Cache        // Modules.Cache 为 true 时非 nil（默认 memory）
	Queue      *queue.Queue        // Modules.Queue 为 true 时非 nil
	Filesystem *filesystem.Manager // Modules.Filesystem 为 true 时非 nil（默认 local）
	Schedule   *schedule.Schedule  // 核心模块，始终可用（Locker/Queue 视启用情况为 nil 或实例）
	APIDoc     *apidoc.Config      // Modules.APIDoc 非 nil 时非 nil（已挂载文档端点并注册 docs:generate）
	WebSocket  *websocket.Hub      // Modules.WebSocket 非 nil 时非 nil（关闭应用时自动关闭）

	Engine  *routing.Engine
	Server  *web.Server
	Console *console.Application

	// 内部：按初始化顺序登记的关闭函数 closers
}
```
`app/app.go` / `app/modules.go` / `app/packages.go` 是框架代码，不是项目骨架。`App` 字段由框架固定，项目不能往 `App` 加字段；自定义扩展服务挂在自己的 `Package` 实例上，经闭包注入路由/命令（见下）。`app` 包只依赖框架模块，基础模块不依赖 `app`。

`New(ctx, opts)` 的装配顺序固定（任一步失败都会关闭已打开资源并返回错误）：

1. `config.NewEnv(".env")`（或 `opts.Env`）→ 读核心配置（`APP_*`/`LOG_*`/`HTTP_*`/`CORS_*`/`SCHEDULE_*`）与**仅为 `Options.Modules` 启用模块**读取的配置（未启用的模块不读取也不校验，残留键被忽略）；若 `CORS_*` 语义校验失败（`CORSConfigFromEnv` 已把带键名的错误写入 `env.Err()`），在调用 `Options.Packages` 与装配内置模块之前直接返回配置错误；否则校验自定义 `opts.Packages`（nil/无名/重名报错）→ **for 循环**每个自定义包 `m.Configure(env)` → 统一检查一次 `env.Err()`；
2. `logging.New` → 得到 logger；不在 `New` 里改全局 `slog.Default`（测试友好）；`Run` 在成功创建 `app` 后调用 `slog.SetDefault(app.Logger)`；
3. `i18n.New` + `opts.Messages` → `validation.New(WithTranslator, WithDefaultLocale)` + `opts.Validation` → 赋给 `webCfg.Validator`、`webCfg.Logger = logger`、`webCfg.Server.Logger = logger`；
4. 校验依赖（不隐式启用模块）：`Seeders` 非空要求 `Modules.Database`；`Jobs`/`QueueEvents` 非空要求 `Modules.Queue`；缓存/队列选择 `redis` 驱动要求 `Modules.Redis`；选择 `database` 驱动要求 `Modules.Database`；否则返回错误并关闭已开资源；
5. 按固定顺序装配已启用模块：Database → Redis → Cache → Queue → Filesystem → WebSocket（`Modules.WebSocket` 非 nil 时 `websocket.New` 并赋给 `a.WebSocket`；不登记进 `OnClose`，由关闭逻辑最先关闭，见下）；打开的资源用 `a.OnClose` 登记关闭；mysql/postgres 与 Redis 不在 `Open` 建立连接，SQLite 仍由驱动在 `database.Open` 初始化；任一模块失败即按已登记关闭栈逆序清理并返回错误（同样先关 Hub）；
6. **for 循环**按列表顺序执行自定义包 `m.Init(ctx, app)`（此时内置模块已装配，可访问 `a.DB`/`a.Cache` 等）；失败按关闭栈逆序清理；
7. `schedule.New`（全局 `APP_TIMEZONE`/`APP_ENV`；`a.Redis != nil` 才装 Locker，`a.Queue` 可为 nil）→ `opts.Schedule` → `Check`；无外部依赖也能工作（仅限制使用 Locker/Job 任务）；
8. `routing.New(webCfg)`（gin 模式/代理/validator/Recovery/logger）→ `web.CORS(corsCfg)` 构造跨域中间件（独立调用仍校验；`app` 装配下非法 CORS 已在步骤 1 失败）→ 全局中间件 `RequestID`/`AccessLog`/`CORS`/`Locale`/`BodyLimit(webCfg.BodyLimit)`（默认 1 MiB，`HTTP_BODY_LIMIT=0` 禁用，负值/非法值启动失败）→ `web.NewServer`（`HTTP_READ_TIMEOUT` 默认 30s 写入 `http.Server.ReadTimeout`；四个 `HTTP_*_TIMEOUT` 的 `0`/负值启动失败）→ `opts.Routes(r, a)`（返回 error 则启动失败，例如业务手动构造的 auth guard 校验失败）→ `Modules.APIDoc != nil` 时：`apidoc.Mount(r, cfg, opts.Modules.APIDoc)`（`cfg.Logger = logger`，失败启动报错）并赋 `a.APIDoc`；
9. `console.New` → 注册核心命令（`HTTPServe`、`RouteList(a.Engine)`、`ScheduleRun`、`ScheduleWork`）→ 按已启用模块注册内置命令（`a.DB != nil` 时 `db:*`，`a.Queue != nil` 时 `queue:work`，`Modules.APIDoc != nil` 时 `docs:generate`）→ **for 循环**调用实现 `CommandPackage` 的自定义包 `Commands(a)` → 再注册 `opts.Commands(a)` → 最后执行 `opts.Configure(a)`（可选）。

```go
func Run(ctx context.Context, args []string, opts Options) int {
	app, err := New(ctx, opts)
	if err != nil {
		slog.Error("应用初始化失败", "err", err)
		return 1
	}
	slog.SetDefault(app.Logger) // 只在真正运行时设置全局默认;测试调 New 不污染
	defer func() {
		if err := app.Close(); err != nil {
			app.Logger.Error("关闭资源失败", "err", err)
		}
	}()

	if len(args) == 0 {
		args = []string{"serve"} // 单二进制默认角色
	}
	return app.Console.Run(ctx, args)
}
```

- `app.Run(ctx, args, opts)` 供 `main` 用（创建成功后 `slog.SetDefault(app.Logger)`）；测试/嵌入时用 `app.New(ctx, opts)` 拿 `*App`，不修改全局默认 logger，再 `defer app.Close()`；
- 空参数默认 `serve` 由应用层映射，不改 `console` 的「无默认命令」规则；
- 返回值是 console 的退出码（0 成功 / 1 普通错误 / 2 用法错误 / 130 context 取消 / `ExitError` 自定义）；启动装配失败返回 1；
- `App.Close()` 先关闭 `App.WebSocket`（若已装配；`Hub.Close` 等待在途 handler ≤ `WEBSOCKET_SHUTDOWN_TIMEOUT`），再逆序调用通过 `a.OnClose` 登记的清理函数与 logger 的关闭函数，用 `errors.Join` 汇总；`New` 失败路径按同一顺序回滚（先关 Hub，再逆序关闭已登记关闭栈）；幂等：重复 `Close` 不重跑已清空的 closers（Hub.Close 幂等）；未启用可选模块时 `Close` 只关闭 logger。

### 显式模块装配（Options.Modules）

核心模块始终装配；可选模块由 `Options.Modules` 显式声明（默认零值 = 不装配、不读取也不校验对应 env、`App` 字段为 nil、不注册对应命令）。启用后读取对应 env 配置：缺失键取默认值，非空非法值记入 `env.Err()` 或缺失必填项导致启动失败。`Packages` 只保留给开发者自定义扩展。

**启用判定与未配置语义**

| 模块 | 启用方式 | 未启用时 | 启用后依赖/失败 |
|---|---|---|---|
| `database` | `Modules.Database: true` | `App.DB == nil`；不读取 `DB_*`；不注册 `db:*` | 读取 `DB_*`（无 `DB_*` 时无可打开连接 → 启动报错）；非法/缺必填项（如 mysql/postgres 缺 `DB_DATABASE`）启动报错；`Seeders` 非空要求启用 |
| `redis` | `Modules.Redis: true` | `App.Redis == nil`；不读取 `REDIS_*` | 读取 `REDIS_*`（无键时用默认 standalone 配置）；配置非法启动报错 |
| `cache` | `Modules.Cache: true` | `App.Cache == nil`；不读取 `CACHE_*` | 默认 memory 无需外部依赖；`CACHE_DRIVER=redis` 要求 `Modules.Redis`；`CACHE_DRIVER=database` 要求 `Modules.Database`；否则启动报错（不隐式启用） |
| `queue` | `Modules.Queue: true` | `App.Queue == nil`；不读取 `QUEUE_*`；不注册 `queue:work` | 未设 `QUEUE_DRIVER` 时默认 `redis`，要求 `Modules.Redis`；选择 `database` 驱动要求 `Modules.Database`；`Jobs`/`QueueEvents` 非空要求启用；否则启动报错 |
| `filesystem` | `Modules.Filesystem: true` | `App.Filesystem == nil`；不读取 `FILESYSTEM_*` | 默认 local 磁盘 `storage/app`；`FILESYSTEM_*` 配置非法或 driver 依赖缺失时启动报错 |
| `apidoc` | `Modules.APIDoc: &apidoc.Options{...}`（非 nil） | `App.APIDoc == nil`；不读取 `API_DOCS_*`；不挂载文档端点；不注册 `docs:generate` | 读取 `API_DOCS_*`（缺失取默认）；非法路径/UI/JS URL 在 `env.Err()` 启动报错；`Options` 携带文档信息/安全方案 |
| `websocket` | `Modules.WebSocket: &websocket.Options{...}`（非 nil） | `App.WebSocket == nil`；不读取 `WEBSOCKET_*` | 读取 `WEBSOCKET_*`（缺失取默认）；非法值启动报错；`Options` 提供代码字段 `Subprotocols`/`CheckOrigin`/`Logger`；`App.WebSocket` 在 `Close` 时最先关闭（先于 `Options.Packages`/`Configure` 登记资源与 DB/Redis/Filesystem） |

- 未启用的模块字段全为 `nil`（含 `Cache`/`Filesystem`）；`Schedule` 始终可用，调度锁/队列派发仅在对应模块非 nil 时启用。
- 配置读取随启用走：未启用的模块不校验、不打开、不产生 `env.Err()`（残留 env 键被忽略）；已启用模块的非法键仍在启动时一次报错。mysql/postgres 与 Redis 连接仍为惰性（首次使用报错）；SQLite 仍由驱动在 `Open` 初始化。
- 命令注册随模块启用走：`db:*` 仅在 `App.DB != nil` 时注册，`queue:work` 仅在 `App.Queue != nil` 时注册，`docs:generate` 仅在 `Modules.APIDoc != nil` 时注册；`serve`/`route:list`/`schedule:run`/`schedule:work` 始终注册。
- 简单 API（`Modules` 零值）不读取任何外部模块配置；`App.DB`/`Redis`/`Cache`/`Queue`/`Filesystem` 为 nil，`--help` 只列核心命令。

**装配顺序**

1. 读取核心配置与**仅为 `Options.Modules` 启用模块**读取的配置；`CORS_*` 语义错误（`CORSConfigFromEnv` 写入 `env.Err()`）在此直接失败，不调用 `Options.Packages` 也不装配内置模块；否则校验自定义 `Options.Packages` 列表（nil/无名/重名返回错误），调用每个自定义包的 `m.Configure(env)`；统一检查一次 `env.Err()`；
2. 初始化 logger、i18n、validation；
3. 校验依赖（不隐式启用）：`Seeders` 要求 `Modules.Database`，`Jobs`/`QueueEvents` 要求 `Modules.Queue`，缓存/队列 `redis` 驱动要求 `Modules.Redis`，`database` 驱动要求 `Modules.Database`；
4. 按固定顺序装配已启用模块：Database → Redis → Cache → Queue → Filesystem → WebSocket（`a.WebSocket` 由关闭逻辑最先关闭）；失败时先关闭 Hub，再按已打开资源逆序关闭；
5. 按 `Options.Packages` 列表顺序执行自定义包 `m.Init(ctx, app)`（此时内置模块已装配，可访问 `a.DB`/`a.Cache` 等）；失败按关闭栈逆序清理；
6. 装配 schedule、routing、console（核心命令 + 条件内置命令 + 自定义 `CommandPackage` 命令 + `Options.Commands`）；routing 阶段在 `Options.Routes` 之后按 `Modules.APIDoc != nil` 挂载 apidoc 端点并注册 `docs:generate`；
7. 执行 `Options.Configure(a)`。

**自定义扩展入口（保留 `Packages`）**

- 内置模块构造函数 `Database()`、`Redis()`、`Cache()`、`Queue()`、`Filesystem()` 已删除（`app` 包不提供）；启用方式统一为 `Options.Modules`；
- `Options.Packages []Package` 保留给第三方/业务扩展：实现 `Name()`、`Configure(env)`、`Init(ctx, a)`，可选实现 `CommandPackage`；
- 自定义包 `Configure` 在统一 `env.Err()` 前执行（`CORS_*` 语义错误除外：非法 CORS 在 `Configure`/`Init` 与内置模块装配之前即失败，不创建模块资源）；`Init` 在内置模块之后按列表顺序执行，可用 `a.OnClose` 登记清理；自定义包之间的初始化顺序仍按列表顺序；
- 为内置 cache/queue/filesystem 注册自定义驱动时，必须在**内置模块装配前**完成注册：在扩展包的 `init()` 或 `Package.Configure(env)` 中调用对应 `RegisterDriver`；`Package.Init` 执行时内置模块已装配，不能再影响驱动选择；
- 不提供 DI 容器、反射自动发现或隐式模块启用。

### 不需要外部服务的简单 API

- `Modules` 保持零值即可：只读 `APP_*`/`LOG_*`/`HTTP_*`/`CORS_*` 配置（CORS 默认关闭），不连接 MySQL/Redis，也不要求配置 `DB_*`/`REDIS_*`/`QUEUE_*`/`JWT_*`：

```go
os.Exit(app.Run(ctx, os.Args[1:], app.Options{
	Version: "1.0.0",
	Routes: func(r *routing.Engine, _ *app.App) error {
		r.GET("/ping", func(c *web.Context) (any, error) {
			return map[string]string{"message": "pong"}, nil
		})
		return nil
	},
}))
```

```dotenv
APP_NAME=simple-api
APP_DEBUG=true
HTTP_PORT=8080
```

`./app` 即可启动；此时 `./app --help` 只列 `serve`、`route:list`、`schedule:run`、`schedule:work`，没有 `db:*`/`queue:work` 命令，`App.DB`/`Redis`/`Cache`/`Queue`/`Filesystem` 全为 nil。日志默认仍写 `storage/logs` 并输出 console（没有外部依赖）。

启用某个可选模块在 `Options.Modules` 中显式声明：`Database: true` 启用 Database（读 `DB_*`），`Redis: true` 启用 Redis（读 `REDIS_*`），`Cache: true` 启用 Cache（读 `CACHE_*`，默认 memory），`Queue: true` 启用 Queue（读 `QUEUE_*`），`Filesystem: true` 启用 Filesystem（读 `FILESYSTEM_*`，默认 local），`APIDoc`/`WebSocket` 非 nil 启用对应模块。依赖不隐式启用：Cache/Queue 选 `redis` 驱动必须同时启用 `Modules.Redis`，选 `database` 必须同时启用 `Modules.Database`，否则启动失败并关闭已打开资源。**认证（JWT）不在框架装配里**：没有用户概念的系统不用引入，需要时在业务路由/服务里手动构造 guard。

### 路由如何接入

`examples/app/internal/routes/routes.go`（业务手动接入 JWT 的示例；完整代码还包含 `POST /api/v1/auth/login` 校验邮箱密码并 `IssuePair`，以及对应的 `demo@example.com / secret123` 种子账号）：

```go
func Register(r *routing.Engine, a *app.App) error {
	if a.DB == nil || a.Queue == nil || a.Cache == nil {
		return errors.New("示例的用户路由需要启用 Database、Cache 与 Queue（Options.Modules.Database/Cache/Queue = true）")
	}
	h := handler.New(a.DB.Default(), a.Cache, a.Queue, a.Filesystem, a.Translator)

	api := r.Group("/api/v1").Name("api.")
	api.POST("/users", h.CreateUser).Name("users.store")
	api.GET("/users/:id", h.GetUser).Where("id", routing.Number).Name("users.show")

	// 认证是可选的：只有本示例的 /me 路由需要用户概念，所以在这里手动构造 guard 并注入。
	// 没有用户概念的系统整段删除 routes 里的 auth 代码即可(不需要 JWT_* 配置);handler/model 里的用户示例同样可按需删除。
	jwtCfg := auth.JWTConfigFromEnv(a.Env, "user")
	if err := a.Env.Err(); err != nil {
		return fmt.Errorf("auth 配置错误: %w", err)
	}
	guard := auth.JWT[model.User]{
		Name:         "user",
		Secret:       jwtCfg.Secret,
		Issuer:       jwtCfg.Issuer,
		TTL:          jwtCfg.TTL,
		RefreshTTL:   jwtCfg.RefreshTTL,
		RefreshStore: auth.NewDatabaseRefreshStore(a.DB.Default()),
		Provider:     auth.GORMProvider[model.User]{DB: a.DB.Default()},
	}
	if err := guard.Validate(); err != nil {
		return fmt.Errorf("auth 配置错误: %w", err)
	}
	me := api.Group("/me").UseNamed("auth", web.WrapMiddleware(guard.Middleware()))
	me.GET("", h.Me).Name("me")
	return nil
}
```

- 控制器依赖通过 `Handler` 构造注入，不读 env、不建连接、不建 logger；
- 新增业务模块（如订单）：加 `internal/handler/order.go`，在 `routes.Register` 加几行路由；需要队列任务就加 `jobs/*.go` 并加到 `jobs.All()`；需要迁移就加 `migrations/*.go`（`init` 注册）；需要命令就加 `commands/*.go` 并加到 `commands.All`；
- 需要新的外部子系统（如 mail、httpclient）时：实现 `Package`（`Name()`、`Configure(env)` 读配置、`Init(ctx, a)` 构造服务并存到包实例上），可选实现 `CommandPackage`（提供命令）；资源清理在 `Init` 中调用 `a.OnClose(fn)` 登记；把包实例放进 `Options.Packages`，在 `main` 里用闭包把服务注入路由/命令：

```go
mailer := &mail.Package{}
opts := app.Options{
	Packages: []app.Package{mailer},
	Routes: func(r *routing.Engine, a *app.App) error {
		return routes.Register(r, a, mailer.Mailer) // Init 已在内置模块之后执行
	},
}
```

`App` 字段由框架固定，不往 `App` 加字段、不引入服务定位器；`New` 内置流程不需要改（自定义驱动在 `Configure` 中 `RegisterDriver`）。

## 配置

所有角色共用 `.env` / 环境变量；`.env` 保持**最小**：只写启动必需和本部署覆盖项，其余全部用默认值。完整配置键、默认值和校验见各模块文档（见下表），不要把所有可选项复制进 `.env`。

最小 `.env`（与 `examples/app/.env.example` 一致）：

```dotenv
APP_NAME=my-app
APP_ENV=local
APP_DEBUG=true
DB_DRIVER=sqlite
QUEUE_DRIVER=database
CACHE_DRIVER=memory
JWT_SECRET=change-me-to-a-long-random-secret-at-least-32-bytes
```

说明：示例在 `Options.Modules` 中启用 Database/Cache/Queue/Filesystem，`.env` 提供 SQLite + memory cache + database queue + local filesystem 的配置，不需要 Redis；SQLite 文件默认 `storage/database.sqlite`，SQLite 使用纯 Go 驱动（`modernc.org/sqlite`，无需 CGO）。需要 Redis 缓存/队列/调度锁时启用 `Modules.Redis` 并把 `CACHE_DRIVER`/`QUEUE_DRIVER` 切到 `redis`。`JWT_SECRET` 只因为示例的 `/me` 路由手动接入了 auth 才需要——不用用户认证的项目可删掉该路由和 `JWT_SECRET`，应用骨架本身不读取 `JWT_*`。其它配置都有默认值，需要时再查询文档覆盖。

| 配置域 | 文档 |
|---|---|
| 全局 `APP_*`、`Env` 读取规则 | [config.md](config.md) |
| `LOG_*` | [logging.md](logging.md) |
| `HTTP_*`、`CORS_*` | [web.md](web.md)、[routing.md](routing.md) |
| `DB_*` | [database.md](database.md) |
| `REDIS_*` | [redis.md](redis.md) |
| `CACHE_*` | [cache.md](cache.md) |
| `QUEUE_*` | [queue.md](queue.md) |
| `FILESYSTEM_*` | [filesystem.md](filesystem.md) |
| `API_DOCS_*` | [apidoc.md](apidoc.md) |
| `WEBSOCKET_*` | [websocket.md](websocket.md) |
| `JWT_*` | [auth.md](auth.md) |
| `SCHEDULE_*` | [schedule.md](schedule.md) |

规则：

- 真实环境变量优先于 `.env`；`.env` 不提交，`.env.example` 提交且保持最小（只列必需/常改项，可选覆盖以注释指向文档）；
- 必需项只有未设就无法启动的：如 MySQL/PostgreSQL 的 `DB_DATABASE`；`JWT_SECRET` 只在业务手动接入 auth 时由业务代码 `Require`（应用骨架不读）；其它键缺失都用默认值；
- 覆盖项只在需要改变默认值时添加：如 `REDIS_CONNECTIONS`/DB 划分、`REDIS_PASSWORD`、`CORS_ALLOWED_ORIGINS`、`HTTP_HOST`/`HTTP_PORT`、`LOG_LEVEL`、驱动切换、多数据源/多磁盘/多 Redis 连接等；
- 调试开关只有全局 `APP_DEBUG`：web 的 gin 模式/错误回显、database 的 SQL 详细日志与参数值、redis 的命令调试日志都由它派生；`LOG_LEVEL` 是独立的日志最低级别（默认 `info`），不随 `APP_DEBUG` 改变；不再有 `HTTP_MODE`、`DB_LOG_SQL_VALUES`；
- 配置读取随 `Options.Modules` 启用：未启用的模块不读取也不校验对应键（残留 `DB_*`/`REDIS_*`/`CACHE_*`/`QUEUE_*`/`FILESYSTEM_*`/`API_DOCS_*`/`WEBSOCKET_*` 被忽略）；已启用模块的非法值/缺失必填项在启动时一次报错；`JWT_*` 仅在业务代码手动接入 auth 时读取；`CORS_*` 属核心 web 配置，非法值/语义冲突（负 `MaxAge`、`*`+credentials、非法来源、开启 `CORS_ALLOW_WILDCARD` 时的多通配）由 `CORSConfigFromEnv` 记入 `env.Err()`（键名可定位），`app.New` 在 `Options.Packages.Configure`/`Init` 与内置模块装配之前失败；
- 简单 API 只保留核心配置（`APP_*`、`LOG_*`、`HTTP_*`、`CORS_*`、`SCHEDULE_*`），甚至可以完全不写 `.env`（全部走默认值）；`Modules` 保持零值，不读取 `DB_*`/`REDIS_*`/`QUEUE_*` 等外部模块键；
- `Options.Env` 可注入自定义 `*config.Env`（测试用）；配置结构本身仍由各模块 `ConfigFromEnv` 提供。

## 生命周期、启动顺序与错误处理

1. `main` 创建 `signal.NotifyContext(SIGINT, SIGTERM)`，交给 `app.Run`；
2. `Run` 调 `New`：配置错误、包顺序/重复/缺依赖、迁移外的初始化错误都返回并退出 1；mysql/postgres 与 Redis 连接失败不算启动错误，在首次实际使用时返回（SQLite 驱动初始化例外见 [database.md](database.md)）；错误不含密码/DSN/token；
3. 除 WebSocket Hub 外，`New` 内打开的每个资源都登记 `closer`；Hub 不登记进 `OnClose`，由关闭逻辑最先关闭。失败路径先关闭 WebSocket Hub（等待在途 handler），再按已登记关闭栈逆序关闭；成功后由 `Run` 的 `defer app.Close()` 同样先关 Hub 再逆序关闭；
4. `serve`：`consolecommands.HTTPServe` 调 `web.Server.Run(ctx)`，收到信号/ctx 取消后停止接收新请求、等待在途请求（≤ `HTTP_SHUTDOWN_TIMEOUT`），返回后 `Run` 先关闭 WebSocket Hub（等待在途 handler ≤ `WEBSOCKET_SHUTDOWN_TIMEOUT`），再关闭已启用的 DB/Redis/文件系统与日志；
5. `queue:work`：`QueueWork` 调 `Worker.Run(ctx)`，ctx 取消后不再领取新任务；在途 job 使用与 worker 取消解耦的上下文（保留自身 timeout）完成并 settle 后退出，settle 不受取消影响；
6. `schedule:run` / `schedule:work`：`ScheduleRun` 执行当前秒到期任务，任务失败返回非 0；`ScheduleWork` 按整秒循环执行到期任务，单 tick 任务/钩子错误记录日志后继续下一整秒，`Check` 失败或 ctx 取消退出；
7. 命令退出码统一由 `console.Run` 映射；库和业务代码不 `os.Exit`，只有 `main` 退出；
8. 日志 `component`：`http`、`gorm`、`redis`、`cache`、`queue`、`schedule`、`filesystem`、`console`；全部写同一个 logger 输出（`auth` 不内置日志；console 只把 logger 放入 context，不记录错误/不 recover panic）。

## 测试方式

- handler/routes：用框架 `app.New(ctx, app.Options{Routes: ..., ...})` 构造 `*app.App`（简单路由零外部依赖；需要 DB/Cache 时同时启用 `Modules.Database`/`Modules.Cache` 并配置 `DB_*`/`CACHE_*` 环境变量，如 sqlite 内存/临时库（纯 Go 驱动，无需 CGO）+ memory cache、`Options.Env` 注入测试 env），用 `httptest.NewRecorder` 或 `httptest.NewServer(app.Engine)`，不调用 `serve`；
- 命令：`app.Console.SetIO(in, out, err)` + `app.Console.Execute(ctx, []string{...})`，断言输出和错误映射；DB 命令用临时 sqlite；
- `app.Run`：测 `--help`/`list`/`db:seed` 等返回码；不启动真实端口（HTTP 测试用 `httptest.NewServer(app.Engine)`，需要真实监听时自行 `net.Listen("tcp","127.0.0.1:0")` 后交给 `web.NewServer(...).Serve(ctx, ln)`）；测试调 `app.New` 不会修改全局 `slog.Default`；框架装配测试位于 `app/` 包（`app_test.go`）；
- 队列/定时任务：miniredis 或 database 驱动 + 短间隔；`schedule.RunAt` 指定时间；
- 迁移：`database.Migrate`/`Rollback`/`MigrateStatus` 用临时 sqlite 验证幂等与顺序。

## 文件布局

```text
docs/app.md                        # 本设计
app/                               # 框架：应用装配包
├── app.go                         # Options、App、New、Run、Close、OnClose、按 Options.Modules 装配
├── modules.go                     # Modules：可选模块声明（Database/Redis/Cache/Queue/Filesystem/APIDoc/WebSocket）
├── packages.go                    # Package / CommandPackage 接口
└── app_test.go                    # 装配与扩展测试（原 examples/app/internal/application 测试迁入）
examples/app/
├── .env.example
├── cmd/app/main.go                # 唯一入口：填 Options → app.Run
├── internal/
│   ├── model/user.go
│   ├── handler/user.go
│   └── routes/routes.go           # Register(r, a *app.App)
├── commands/
│   ├── user_count.go
│   └── commands.go
├── jobs/
│   ├── send_welcome_email.go
│   └── jobs.go
├── migrations/
│   ├── 20261222_create_users.go
│   ├── 20261222_create_refresh_tokens.go
│   ├── 20261222_create_queue_jobs.go
│   └── 20261223_create_cache_entries.go
├── factories/
│   └── user_factory.go
├── seeders/
│   ├── user_seeder.go
│   └── seeders.go
└── lang/
    ├── zh_cn.go
    ├── en.go
    └── messages.go
```

## 边界与不做

- 不提供通用 DI 容器/服务提供者/自动扫描/反射注册/全局单例；框架 `app` 包是显式的 composition root，`Options` 是唯一的装配清单；
- 装配归框架 `app` 包：基础模块之间互不依赖，`app` 是唯一的组合层（模块不 import `app`）；生成项目不复制 `internal/application`，也不保留兼容 shim；自定义服务挂 `Package` 实例、经闭包注入，不往 `App` 加字段；确需自定义装配可自行包装 `app.New`/`app.Run`；
- 不做单二进制“全模式一次启动”：默认一个进程一个角色（`serve` / `queue:work` / `schedule:run` / `schedule:work`）；worker 和调度不随 HTTP 启动（需要本地同时跑可起多个进程或用进程管理器）；
- 可选模块按 `Options.Modules` 显式启用：未启用时不读对应配置、不连接、不注册相关内置命令、`App` 字段为 nil（`Modules` 零值时 `Cache`/`Filesystem` 也为 nil）；核心与 `Modules` 零值时 `./app --help`/`list` 无需外部服务；已启用模块只在 `New` 做配置/装配校验（配置错误、驱动依赖缺失等），mysql/postgres 与 Redis 不建立外部连接，因此启用这些模块时 `--help`/`list` 只要求配置合法，不要求服务可达；连接不可达/认证失败在首次实际使用时报错（SQLite 仍由驱动在 `database.Open` 初始化，见 [database.md](database.md)）；
- 热重载不在本骨架范围；新项目脚手架见 [scaffold.md](scaffold.md)（默认完整版模板 = 本示例的非测试文件 + `.gitignore`，`--mini` 为最小可运行骨架），业务文件用 `gsf make <kind>` 生成（见 [make.md](make.md)）；两者都不改变本骨架与 `Options` 装配；
- 不内置 Dockerfile/docker-compose/systemd/K8s 清单、CI 配置、部署脚本；文档只给同一镜像不同 command 的部署方式；
- 不在 HTTP 服务启动时自动迁移/填充/启动 worker/调度器；
- 不在日志/错误里输出密码、DSN、token；`JWT_SECRET` 由部署方提供。

## 验收

| 场景 | 预期 | 验证 |
|---|---|---|
| 单二进制角色 | `go build -o app ./cmd/app` 后，`./app` / `./app serve` 启动 HTTP；`./app queue:work --once` 消费一个任务；`./app schedule:run` 执行当前秒到期任务；`./app db:migrate` 建表；`./app user:count` 输出记录数；以上均来自同一个二进制 | `go test ./examples/app -run '^(TestSingleBinaryRoles\|TestScheduleCommands)$'`（逐子命令断言输出/退出码） |
| 默认命令 | 不带参数等同 `serve`；`./app --help`、`./app list`、`./app help db:seed`、`./app --version` 正常；未知命令退出 2 | `go test ./examples/app -run TestDefaultCommands` |
| Options 装配 | `main.go` 只声明 Options；框架 `app.New` 一次完成 logger/i18n/validation/schedule/web/console 核心装配，并按 `Options.Modules` 显式装配启用的 db/redis/cache/queue/filesystem/apidoc/websocket；新增一个 job/command/seeder/schedule 只需加列表项或 Options 字段，不改 `main` 流程 | `go test ./app -run TestOptionsWiring` |
| 无外部依赖的简单 API | `Modules` 零值时只提供 `APP_*`/`LOG_*`/`HTTP_*` 配置即可启动 `serve` 并响应 `/ping`；不读 `DB_*`/`REDIS_*`/`QUEUE_*`/`JWT_*`，不连接任何外部服务；`App.DB/Redis/Cache/Queue/Filesystem` 全为 nil；`--help` 列出 `serve`/`route:list`/`schedule:run`/`schedule:work`，不含 `db:*`/`queue:work`/`docs:generate` 命令 | `go test ./examples/app -run TestSimpleAPIHelp` / 不设 DB/Redis/QUEUE 环境变量集成测试 |
| 模块列表循环 | `Packages` 中有 nil/无名/重名时 `New` 返回错误；所有自定义包先 `Configure` 再统一 `env.Err()`，内置模块装配后按列表顺序 `Init`；实现 `CommandPackage` 的模块命令自动注册，未列出的模块不注册 | `go test ./app -run TestPackages` |
| 启用但不连接 | 启用 `Modules.Database`/`Modules.Redis` 且 `DB_*`（mysql/postgres 指向关闭端口）与 `REDIS_*`（指向关闭端口）配置合法时，`app.New` 成功、`--help`/`list` 成功，不建立网络连接；首次实际查询/Redis 命令返回连接错误；配置错误/驱动依赖缺失仍在启动失败并关闭已初始化模块；SQLite 保持驱动初始化例外，不纳入本断言 | `go test -count=1 -v ./app -run '^TestLazyConnections$'`；`go test -count=1 -v ./examples/app -run '^TestSimpleAPIHelp$'` |
| 认证可选 | 框架 `app` 包不读 `JWT_*`、不要求 `JWT_SECRET`、不 import `auth`；示例 `/me` 与 `/auth/login` 只在 `routes.go` 手动构造 guard 并 `Validate`（`handler`/`model` 保留用户示例并按需删除）；失败经 `Routes` error 让启动失败并关闭已打开资源 | `go test ./examples/app/internal/routes -run TestAuthOptional` |
| 配置错误早失败 | 已配置模块 + 业务代码：缺 `DB_DATABASE`、非法 `APP_DEBUG` 等在启动时一次报错并退出非零；示例手动接入 auth 时 `JWT_SECRET` 过短也由 routes 返回错误；错误不含密码/DSN/token；已打开资源在失败路径关闭 | `go test ./app -run TestConfigErrors` |
| CORS 前置校验 | `CORS_*` 语义错误（负 `MaxAge`、`*`+credentials、非法来源）由 `CORSConfigFromEnv` 记入 `env.Err` 并带键名；`app.New` 在 `Options.Packages.Configure`/`Init` 与内置模块装配之前失败，错误含键名、不调用 Configure/Init、不创建模块资源（SQLite 文件未生成） | `go test -count=1 -v ./app -run '^TestAppCORSValidationBeforeModules$'`；`go test -count=1 -v ./web -run '^TestCORSConfigFromEnvValidation$'` |
| HTTP 链路 | 种子用户登录 `POST /api/v1/auth/login` 返回 access+refresh token（refresh 存 `refresh_tokens`）；带 access token 请求 `GET /api/v1/me` 返回当前用户；`POST /api/v1/users` 校验、入库、派发欢迎邮件；`GET /api/v1/users/:id`（id 必须为数字，否则 40400）走 cache；缺 DB/Queue 配置时 routes 返回启动错误而非请求期 panic | `go test ./examples/app -run TestHTTPFlow`（临时 SQLite + memory cache + database queue，无 Redis，断言 token/JSON/状态码） |
| 默认 HTTP 防护 | 默认根链挂 `web.BodyLimit`（1 MiB，`0` 禁用，负值/非法值启动失败）；`HTTP_READ_TIMEOUT` 默认 30s 写入 `http.Server.ReadTimeout`；四个超时键 `0`/负值启动失败并报键名；超限请求体返回 41300 且不进入 handler | `go test ./app -run TestDefaultHTTPProtection`、`go test ./web -run '^(TestServerReadTimeout|TestServerTimeoutSemantics|TestBodyLimitConfig)$'` |
| 优雅停机 | `SIGINT/SIGTERM` 后不再接新请求、等待在途请求（≤ `HTTP_SHUTDOWN_TIMEOUT`）、返回后先关闭 WebSocket Hub（等待在途 handler），再关闭 DB/Redis/文件系统/日志 | `go test ./web -run TestServer`、`go test ./examples/app -run TestShutdown`、`go test ./app -run TestCloseWebSocketBeforePackages` |
| 数据库迁移/填充 | `./app db:migrate` 建表并记录 `schema_migrations`；重复执行无副作用；`./app db:seed` 全部执行；`./app db:seed users` 只跑一个；`./app db:migrate:status` 输出状态表 | `go test ./database -run TestSchemaMigration`、`go test ./examples/app -run TestDBCommands`（sqlite 临时库） |
| 队列 worker | `./app queue:work --once` 消费一个任务并打印结果；`./app queue:work --queue=high,default` 阻塞消费；`SendWelcomeEmail.Handle` 被调用；`QueueEvents` 注册的回调触发；ctx 取消后不再领取新任务，在途 job 按自身 timeout 完成并 settle 后退出；传了 `Jobs`/`QueueEvents` 但未启用 `Modules.Queue`、传了 `Seeders` 但未启用 `Modules.Database` 时 `New` 报错 | `go test ./queue -run '^(TestWorker\|TestWorkerGracefulShutdown)$'`、`go test ./app -run '^(TestModulesAssembly\|TestPackages)$'` |
| 定时任务 | `./app schedule:run` 执行当前秒到期任务；`./app schedule:work` 按整秒循环、单 tick 任务错误记录后继续、取消后退出；多实例共享同一 Redis Locker 时同一任务同一秒只执行一次 | `go test ./schedule -run TestSecondClaim`、`go test ./console/commands -run TestSchedule`、`go test ./examples/app -run TestScheduleCommands` |
| 资源关闭 | 命令返回/停机后 WebSocket Hub（等待在途 handler）、DB、Redis、文件系统、日志文件均关闭；`Close` 先关 Hub 再逆序关闭 Packages/Configure 登记资源与 DB/Redis/Filesystem；`New` 失败路径同序且无泄漏；`Close` 幂等；`os.Exit` 不跳过 `Run` 内的关闭 | `go test ./app -run '^(TestClose\|TestCloseWebSocketBeforePackages)$'` |
| 最小化配置 | `examples/app/.env.example` 只包含 `APP_NAME`/`APP_ENV`/`APP_DEBUG`/`DB_DRIVER`/`QUEUE_DRIVER`/`CACHE_DRIVER`/`JWT_SECRET` 等最小项，其余配置默认值生效；文档索引可查全部可选键；示例在最小 `.env`（SQLite，无 Redis）下可启动 | `go test ./examples/app -run TestMinimalConfig` |

### 验收（显式模块装配）

| 场景 | 预期 | 验证 |
|---|---|---|
| 默认禁用 | `Modules` 零值时 `app.New` 成功；`App.DB`/`Redis`/`Cache`/`Queue`/`Filesystem`/`APIDoc`/`WebSocket` 全为 nil；残留模块 env 键（含非法值）被忽略；`--help`/`list` 不含 `db:*`/`queue:work`/`docs:generate` | `go test -count=1 -v ./app -run '^TestModulesAssembly$'`；`go test -count=1 -v ./examples/app -run '^TestSimpleAPIHelp$'` |
| 显式启用与依赖 | `Modules.Database` 启用读 `DB_*` 并注册 `db:*`（无 `DB_*` 启动失败）；`Modules.Redis`/`Cache`/`Filesystem` 无配置可用默认值；`Modules.Queue` 默认 redis 驱动要求 `Modules.Redis`、database 驱动要求 `Modules.Database`；`CACHE_DRIVER=redis`/`database` 同样要求显式启用依赖（不隐式启用）；`Modules.WebSocket` 非 nil 构建 Hub 并在 `Close` 最先关闭、非法 `WEBSOCKET_*` 启动报错；`Modules.APIDoc` 非 nil 按默认或 `API_DOCS_*` 挂载端点并注册 `docs:generate`；缺依赖/非法字段启动失败并关闭已开资源 | `go test -count=1 -v ./app -run '^(TestModulesAssembly|TestAPIDocAssembly)$'` |
| 自定义扩展入口 | `Options.Packages` 中的自定义包 `Configure` 先于 `env.Err()`、`Init` 在内置模块之后按顺序执行且可读取 `a.DB`/`a.Cache`；`Configure` 中 `RegisterDriver` 注册的自定义 cache/queue/filesystem 驱动可被环境驱动名选中（`Init` 注册过晚不生效）；`CommandPackage` 命令注册；nil/无名/重名包报错；服务保存在 Package 实例上、经闭包注入 Routes/Commands（`App` 字段固定）；`app` 包不提供内置构造器 | `go test -count=1 -v ./app -run '^(TestCustomPackages|TestPackages)$'` |
| 惰性连接保持 | mysql/postgres/Redis 指向关闭端口时启动与 `--help`/`list` 成功，首次查询/命令失败；SQLite 仍由驱动在 `Open` 初始化；配置错误早失败且错误不含密码/DSN/token | `go test -count=1 -v ./app -run '^(TestLazyConnections|TestConfigErrors)$'` |

### 验收（框架 app 装配改版，T84–T86 已实现）

| 场景 | 预期 | 验证 |
|---|---|---|
| 框架装配包 | 装配实现与装配测试位于框架 `app/` 包；`examples/app/internal/application` 删除 | `go test -count=1 -v ./app -run '^(TestOptionsWiring\|TestModulesAssembly\|TestAPIDocAssembly\|TestPackages\|TestCustomPackages\|TestClose\|TestLazyConnections\|TestConfigErrors)$'` |
| 示例切换 | `examples/app` 引用框架 `app` 包（`cmd/app/main.go`、`routes.go`、测试）；路由签名为 `*app.App`；示例测试与构建通过 | `go test -count=1 -v ./examples/app/...`；`go build ./examples/app/...` |
| 生成项目简化 | 完整版生成 21 个文件（19 共享 + `.gitignore` + `go.mod`）、`--mini` 生成 5 个文件（4 内嵌 + `go.mod`）；生成项目不含 `internal/application`；`cmd/app/main.go` 调用框架 `app.Run` | `go test -count=1 -v ./scaffold -run '^(TestGenerate\|TestTemplate\|TestGeneratedProject\|TestMakeGeneratedProject)$'`；`go test -count=1 -v ./cmd/gsf -run '^(TestNewCommand\|TestNewErrors\|TestVersion)$'` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 入口 | **单个二进制** `cmd/app`；所有角色是 console 子命令：无参数默认 `serve`，另有 `serve`、`queue:work`、`schedule:run`、`schedule:work`、`db:*`、业务命令 |
| 装配模式 | 框架 `app` 包（`github.com/yekern/gin-simple-framework/app`）：`Options` 结构体（Modules / Packages / Routes / Jobs / Seeders / Commands / Schedule / QueueEvents / Messages / Validation / Configure）+ `New` 统一装配 + `Run` 执行子命令；`main` 只填 Options；生成项目不包含装配代码；可选模块由 `Options.Modules` 显式启用，`Packages` 仅用于自定义扩展 |
| 外部依赖 | 默认零外部依赖：核心 config/logging/i18n/validation/web/console/schedule 始终可用；可选模块 Database/Redis/Cache/Queue/Filesystem/APIDoc/WebSocket 仅在 `Options.Modules` 显式启用时读取对应 env 并装配，未启用时不读配置、不连接、`App` 字段为 nil、不注册对应内置命令；自定义扩展经 `Options.Packages []Package` 先 `Configure` 再于内置模块之后 `Init` |
| 认证 | `auth` 是可选独立包，不进入应用骨架/Packages/App 字段；需要时在业务 routes/服务里手动构造 `auth.JWT[U]`、`Validate` 并注入（示例 routes.Register）；`Options.Routes` 返回 error 让校验失败能中止启动；无用户系统不引入、不配置 `JWT_*` |
| 模块顺序 | 已启用模块固定顺序 Database → Redis → Cache → Queue → Filesystem → WebSocket；依赖不隐式启用（Cache/Queue 选 `redis` 要求 `Modules.Redis`，选 `database` 要求 `Modules.Database`）；`Options.Packages` 自定义包按列表顺序 `Configure`（先于 `env.Err()`）与 `Init`（内置模块之后），`New` 校验 nil/无名/重名 |
| 与 laravel-go 对齐 | 采用 `Options + Run` 和内置命令切换角色；不搬其容器/scope/包注册表 |
| 新增模块的扩展点 | 业务注册项加到 Options 对应字段；自定义扩展实现 `Package`/`CommandPackage` 放进 `Options.Packages`；服务保存在 Package 实例并经闭包注入 Routes/Commands（不往 App 加字段、不提供服务定位器/DI）；不把装配散落到多个 main |
| 配置读取 | `New` 只为 `Options.Modules` 启用的模块读取配置并统一检查 `env.Err()`；未启用模块不读取也不校验（残留键被忽略）；已启用模块缺失键取默认值、非法值/缺失必填项启动失败；`CORS_*` 语义错误在 `Options.Packages.Configure`/`Init` 与模块装配之前失败；不再保留 `cmd/server` 独立入口和精简装配 |
| 调试开关 | 只有全局 `APP_DEBUG`：web（gin 模式/错误回显）、database（SQL 逐条+参数值）、redis（逐条命令 debug）由它派生；`LOG_LEVEL` 独立控制日志最低级别（默认 `info`）；无 `HTTP_MODE`/`DB_LOG_SQL_VALUES` |
| 命令注册 | `New` 固定注册 `serve`/`route:list`/`schedule:run`/`schedule:work`；`db:*` 仅在 `Modules.Database` 启用时注册，`queue:work` 仅在 `Modules.Queue` 启用时注册，`docs:generate` 仅在 `Modules.APIDoc` 非 nil 时注册；再注册自定义 `CommandPackage` 命令与 `Options.Commands(a)` 业务命令 |
| 生命周期 | `main` 只 `os.Exit(app.Run(...))`；`Run` 内 `defer app.Close()` 先关闭 WebSocket Hub 再逆序关闭资源；`New` 失败路径同序关闭已打开资源 |
| 启动依赖 | 启动只校验配置与装配；mysql/postgres 与 Redis 不可达/认证失败在首次使用时暴露；SQLite 仍由驱动在 `Open` 初始化；未启用的可选模块不装配；`Modules` 零值时可启动并正常 `serve`/`list`/`--help` |
| 扩展模块 | 新增外部子系统 = 实现 `Package`（Name/Configure/Init）+ 可选 `CommandPackage`，放进 `Options.Packages`；服务保存于 Package 实例并经闭包注入 Routes/Commands；Init 用 `a.OnClose` 登记清理；自定义驱动在 `Configure` 中 `RegisterDriver` 才能被内置模块装配选中；不改 `New` 内置流程 |
| 测试方式 | 使用 `app.New` 时不改全局 logger；框架装配测试位于 `app/` 包；HTTP 测试用 `httptest`；真实监听测试用 `web.Server.Serve` + 随机端口；时间相关用注入的 Now/固定时间 |
| 目录约定 | `cmd/app/`、`internal/{model,repo,service,handler,middleware,routes}`、`commands/`、`jobs/`、`tasks/`、`migrations/`、`factories/`、`seeders/`、`lang/`、`storage/`；框架 `app/` 包含装配实现与测试 |
| 依赖方向 | `cmd/app` → 框架 `app` 包 + 业务包；`internal/routes` 可读 `*app.App`；基础模块互不依赖且不依赖 `app`（`app` 是唯一组合层）；handler 不读 env，路由按需读注入的 `a.Env`（如手动装配 auth） |
| 不做 | DI 容器、自动发现/反射、热重载、单进程同时跑全部角色、Docker/K8s 清单；不做按请求惰性连接外部服务（mysql/postgres 与 Redis 由驱动在首次查询/命令时连接，SQLite 在 `Open` 初始化）；不把装配复制进生成项目、不保留 `internal/application` 兼容 shim；脚手架见 [scaffold.md](scaffold.md)、代码生成见 [make.md](make.md) |
