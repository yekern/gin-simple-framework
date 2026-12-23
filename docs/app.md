# app 设计（应用骨架与装配）

> 状态：已实现｜日期：2026-12-23
> 评审中：内置模块改为「配置即启用」，去掉 `Database()/Redis()/Cache()/Queue()/Filesystem()` 开关；`Packages` 仅保留给开发者自定义扩展（见「配置即启用（评审中）」及相关验收/默认值说明，确认后再实现并回填）
> 默认栈：SQLite + memory cache + database queue + local filesystem + 数据库 `refresh_tokens`（无 Redis 默认依赖）；默认迁移同时包含 `cache_entries`（切换 `CACHE_DRIVER=database` 即可用，无需另写迁移）
> 用法示例：`examples/app/`
> 关联文档：[config.md](config.md)、[logging.md](logging.md)、[web.md](web.md)、[routing.md](routing.md)、[database.md](database.md)、[redis.md](redis.md)、[cache.md](cache.md)、[queue.md](queue.md)、[schedule.md](schedule.md)、[auth.md](auth.md)、[filesystem.md](filesystem.md)、[console.md](console.md)、[validation.md](validation.md)、[i18n.md](i18n.md)

## 一句话

**一个二进制 + 一份 `Options` 装配 + console 子命令决定进程角色**（参考 laravel-go 的 `laravel.Options` / `laravel.Run`）：

- 所有角色都是同一个二进制的子命令：不带参数（默认 `serve`）、`serve`、`queue:work`、`schedule:run`、`schedule:work`、`db:*`、业务自定义命令；
- 装配只写在一处：`internal/application` 的 `Options` + `New`。`main.go` 只填 `Options` 并调用 `application.Run`，不写装配流程；核心模块（config/logging/i18n/validation/web/console/schedule）不依赖任何外部服务，外部模块（database/redis/cache/queue/filesystem）放在 `Options.Packages` 列表里、由 `New` 用 for 循环按顺序初始化，**不配置 MySQL/Redis 也能启动只提供 API 的服务**；`auth`/JWT 不属于应用骨架，需要时由业务手动构造并注入；
- 每个子系统在 `Options` 里有一个明确的注册入口（`Routes`、`Jobs`、`Commands`、`Schedule`、`QueueEvents`、`Messages`、`Validation`、`Configure`），新增功能改 `Options` 或新增文件，不再往 `main` 里堆 `if`/`switch` 和连接初始化。

与 laravel-go 的差别：配置仍按模块通过 `config.Env` 读取（不设全局大 `Config`），路由/控制器仍是我们自己的 `routing.Engine`（gin 之上）+ `(any, error)` 处理器，不引入包注册表/依赖注入容器/scope 单例。

## 目录结构

```text
my-app/
├── cmd/
│   └── app/main.go             # 唯一入口：构造 Options → application.Run(ctx, os.Args[1:], opts)
├── internal/
│   ├── application/
│   │   ├── app.go              # Options、App、New、Run、Close（唯一装配点）
│   │   └── packages.go         # 内置 Package：Database/Redis/Cache/Queue/Filesystem
│   ├── model/                  # gorm 模型（示例含 auth 的 AuthIdentifier/AuthPassword）
│   ├── repo/                   # 可选：应用层数据访问（gsf make repo 生成；不是框架包）
│   ├── service/                # 可选：跨 handler/command 复用的业务服务（gsf make service 生成）
│   ├── handler/                # HTTP 控制器（返回 (any, error) 的 DataHandlerFunc；不读 env）
│   ├── middleware/             # 可选：业务中间件（gsf make middleware 生成；web.WrapMiddleware 挂载）
│   └── routes/                 # 路由注册：Register(r *routing.Engine, a *application.App) error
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
| `internal/routes` | `Register(r *routing.Engine, a *application.App) error`，依赖从 `App` 取；可按需读取 `a.Env` 做 auth 等业务装配（如手动构造 JWT guard）；返回 error 中止启动 |
| `storage/` | `FILESYSTEM_ROOT`（默认 `storage/app`）、`LOG_FILE`（`storage/logs/app.log`）、`CACHE_FILE_PATH`（`storage/cache`）都放这里；加入 `.gitignore` |

## 运行方式（单二进制）

构建一次：`go build -o myapp ./cmd/app`。同一份 `.env` / 环境变量，不同角色靠子命令区分：

| 角色 / 用途 | 命令 | 说明 |
|---|---|---|
| HTTP 服务 | `./myapp` 或 `./myapp serve` | 无参数默认 `serve`；监听 `HTTP_HOST` + `HTTP_PORT`（默认 `:8080`），收到 `SIGINT/SIGTERM` 后优雅停机；可水平扩容 |
| 队列 worker | `./myapp queue:work --queue=high,default` | 支持 `--once`、`--tries`、`--timeout`、`--backoff`、`--sleep`；可启动多个进程；HTTP 进程只 `Dispatch` 不消费 |
| 定时任务（生产） | crontab：`* * * * * cd /srv/myapp && ./myapp schedule:run >> /dev/null 2>&1` | 每分钟一次进程；多实例依赖 `schedule` 的 Redis 抢锁 |
| 定时任务（本地） | `./myapp schedule:work` | 按分钟循环，仅开发用 |
| 数据库迁移 | `./myapp db:migrate`、`db:migrate:rollback`、`db:migrate:status` | 发布步骤执行一次（单实例），不随 HTTP 自动执行 |
| 数据填充 | `./myapp db:seed`、`./myapp db:seed users` | 全部按 `seeders.All()` 顺序，或只跑指定 `Name()` |
| 自定义命令 | `./myapp user:count` | `Options.Commands` 注册的命令 |
| 路由列表 | `./myapp route:list`（可选 `--path`/`--name`/`--method`） | 由 `console/commands.RouteList` 提供；触发 `Engine.Build()`，路由冲突在此时报错 |
| 帮助 / 版本 | `./myapp list`、`./myapp help db:seed`、`./myapp --version` | 由 `console` 提供 |

部署：**一个二进制、一份镜像**，不同 Deployment/容器用不同 command 启动即可（web=`./myapp`，worker=`./myapp queue:work ...`，cron=`./myapp schedule:run`）；迁移和种子不放进 HTTP 启动流程；worker / schedule 各自独立伸缩。不需要为每种角色编译不同二进制。

## 装配：`Options` + `internal/application`

### `cmd/app/main.go`（只填 Options）

```go
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/examples/app/commands"
	"github.com/yekern/gin-simple-framework/examples/app/internal/application"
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
	os.Exit(application.Run(ctx, os.Args[1:], application.Options{
		Version:  version,
		Messages: lang.Messages(),
		// 完整应用按顺序列出要启用的模块；简单 API 不填 Packages 即可只启动 web。
		// 默认 SQLite + memory cache + database queue，不需要 Redis；
		// 需要 Redis 缓存/队列/调度锁时再把 application.Redis() 加入列表并切换对应驱动。
		// 认证（JWT）不在框架装配里：需要时由业务在 routes.Register 里手动构造并注入。
		Packages: []application.Package{
			application.Database(),
			application.Cache(),
			application.Queue(),
			application.Filesystem(),
		},
		Routes:   routes.Register,
		Jobs:     jobs.All(),
		Seeders:  seeders.All(),
		Schedule: registerSchedule,
		Commands: func(a *application.App) []console.Command {
			return commands.All(a.DB.Default())
		},
		QueueEvents: registerQueueEvents,
	}))
}
```

`registerSchedule` / `registerQueueEvents` 是普通的 Go 函数，各几行：

```go
func registerSchedule(s *schedule.Schedule, _ *application.App) {
	s.Call("heartbeat", func(ctx context.Context) error {
		logging.From(ctx).Info("心跳")
		return nil
	}).EveryMinute()
}

func registerQueueEvents(q *queue.Queue) *queue.Queue {
	return q.OnFailure(func(ctx context.Context, e queue.JobFailed) {
		logging.From(ctx).Warn("队列任务失败",
			"job", e.Job, "id", e.ID, "queue", e.Queue,
			"attempt", e.Attempt, "max_attempts", e.MaxAttempts, "err", e.Err)
	})
}
```

`main.go` 不因接入模块而变长：`config`/`logging`/`database`/`redis`/`cache`/`filesystem`/`queue`/`schedule`/`web`/`console` 的初始化都在 `New` 里固定一次；`auth` 不在骨架内，需要时由业务路由手动构造注入；业务侧只需要在 Options 对应字段挂注册项。

### `Options` 与 `App`

`examples/app/internal/application/app.go`：

```go
// Package 是可启用的外部子系统。New 按 Options.Packages 列表顺序 for 循环：
// 第一阶段对每个模块 Configure(env) 读配置（统一检查 env.Err），第二阶段 Init(ctx, app) 初始化。
type Package interface {
	Name() string
	Configure(env *config.Env)
	Init(ctx context.Context, a *App) error
}

// 可选接口：模块向 console 注册内置命令（如 db:*、queue:work）。
type CommandPackage interface {
	Commands(a *App) []console.Command
}

// 清理：模块在 Init 中打开资源后用 a.OnClose(fn) 登记关闭函数；不要依赖 Package 实例保存运行期状态
// （同一个 Package 实例可被顺序传给多次 New，状态放实例字段会串 App）。
func (a *App) OnClose(fn func() error) // App.Close 与 New 失败路径按登记逆序调用

// 内置模块构造函数，在 main 里按顺序放进 Options.Packages：
func Database() Package   // 读取 DB_*，Open 并赋值 a.DB；OnClose(mgr.Close)；提供 db:migrate/db:migrate:rollback/db:migrate:status/db:seed
func Redis() Package      // 读取 REDIS_*，Open 并赋值 a.Redis；OnClose(mgr.Close)
func Cache() Package      // 读取 CACHE_*，cache.Open(cfg, cache.Dependencies{Env: env, Redis: a.Redis, DB: a.DB, Logger: logger}) 并赋值 a.Cache
func Queue() Package      // 读取 QUEUE_*，queue.Open 并赋值 a.Queue；提供 queue:work
func Filesystem() Package // 读取 FILESYSTEM_*，Open 并赋值 a.Filesystem；OnClose(fs.Close)

// 注意：没有 Auth() Package。auth/JWT 是可选独立包，不进入应用骨架：
// 需要认证的项目在业务代码（routes/服务）里手动构造 auth.JWT[U]、Validate 并注入；
// 没有用户概念的系统不 import auth，也不需要 JWT_* 配置。

type Options struct {
	Version string
	Env     *config.Env // 为空时从 ".env" + 进程环境读取；测试可注入
	// Packages 按列表顺序初始化的外部子系统；为空 = 只启动核心，不读 DB_*/REDIS_* 等配置、不连接。
	Packages []Package

	Messages   map[string]map[string]string // locale → map，如 {"zh-CN": lang.ZHCN, "en": lang.EN}
	Validation func(v *validation.Validator) error // 注册自定义规则/消息（可选）

	Routes      func(r *routing.Engine, a *App) error    // 路由与中间件（routing 包）；返回 error 启动失败
	Schedule    func(s *schedule.Schedule, a *App)       // 定时任务定义（不需要外部依赖）
	QueueEvents func(q *queue.Queue) *queue.Queue        // 队列成功/失败/重试/死信回调（需启用 Queue）
	Jobs        []any                                    // 队列作业类型（需启用 Queue）
	Seeders     []database.Seeder                        // 数据填充器（需启用 Database）
	Commands    func(a *App) []console.Command           // 业务自定义命令
	Configure   func(a *App) error                       // 全部装配完成后的最后调整/校验
}

type App struct {
	Env        *config.Env
	Config     config.App
	Logger     *slog.Logger
	Translator *i18n.Translator
	Validator  *validation.Validator

	DB         *database.Manager   // Database() 启用后非 nil
	Redis      *redis.Manager      // Redis() 启用后非 nil
	Cache      *cache.Cache        // Cache() 启用后非 nil
	Queue      *queue.Queue        // Queue() 启用后非 nil
	Filesystem *filesystem.Manager // Filesystem() 启用后非 nil
	Schedule   *schedule.Schedule  // 核心模块，始终可用（Locker/Queue 视启用情况为 nil 或实例）

	Engine  *routing.Engine
	Server  *web.Server
	Console *console.Application

	// 内部（不在公共文档示意中展开）：jobs/seeders/queueEvents 注册项、closers 关闭栈
}
```
`app.go` / `packages.go` 是 `examples/app/internal/application` 中的文件，不是框架包。

`New(ctx, opts)` 的装配顺序固定（任一步失败都会关闭已打开资源并返回错误）：

1. `config.NewEnv(".env")`（或 `opts.Env`）→ 读核心配置（`APP_*`/`LOG_*`/`HTTP_*`/`CORS_*`/`SCHEDULE_*`）→ 校验 `opts.Packages`（nil/无名/重名报错）与注册项依赖（`Seeders` 非空要求含 `database` 包、`Jobs`/`QueueEvents` 非空要求含 `queue` 包，否则报错）→ **for 循环**每个模块 `m.Configure(env)` 读自己的配置（`DB_*`/`REDIS_*`/`CACHE_*`/`QUEUE_*`/`FILESYSTEM_*`；auth 的 `JWT_*` 由业务在用到的 routes/服务里读取）→ 统一检查一次 `env.Err()`；
2. `logging.New` → 得到 logger;不在 `New` 里改全局 `slog.Default`(测试友好);`Run` 在成功创建 `app` 后调用 `slog.SetDefault(app.Logger)`;
3. `i18n.New` + `opts.Messages` → `validation.New(WithTranslator, WithDefaultLocale)` + `opts.Validation` → 赋给 `webCfg.Validator`、`webCfg.Logger = logger`;
4. **for 循环**按列表顺序执行 `m.Init(ctx, app)`；模块打开资源后自行用 `a.OnClose(fn)` 登记关闭函数（如 DB/Redis/FS 的 `Close`），不要依赖 Package 实例字段保存运行期状态；模块内部完成配置校验/句柄构造、赋值和可选处理（Database→`a.DB`、Redis→`a.Redis`、Cache→`a.Cache`、Queue→`a.Queue`（含 `QueueEvents`）、Filesystem→`a.Filesystem`）；mysql/postgres 与 Redis 不在 `Init` 建立连接，SQLite 仍由驱动在 `database.Open` 初始化；任一模块失败即按已登记关闭栈逆序清理并返回错误；
5. `schedule.New`（全局 `APP_TIMEZONE`/`APP_ENV`；`a.Redis != nil` 才装 Locker，`a.Queue` 可为 nil）→ `opts.Schedule` → `Check`；无外部依赖也能工作（仅限制使用 Locker/Job 任务）；
6. `routing.New(webCfg)`（gin 模式/代理/validator/Recovery/logger）→ `web.CORS(corsCfg)` 校验并构造跨域中间件 → 全局中间件 `RequestID`/`AccessLog`/`CORS`/`Locale` → `web.NewServer` → `opts.Routes(r, a)`（返回 error 则启动失败，例如业务手动构造的 auth guard 校验失败）；
7. `console.New` → 注册核心命令（`HTTPServe`、`RouteList(a.Engine)`、`ScheduleRun`、`ScheduleWork`）→ **for 循环**调用实现 `CommandPackage` 的模块的 `Commands(a)`（Database 提供 `db:*`，Queue 提供 `queue:work`）→ 再注册 `opts.Commands(a)`；
8. `opts.Configure(a)`（可选）。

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

- `application.Run(ctx, args, opts)` 供 `main` 用（创建成功后 `slog.SetDefault(app.Logger)`）；测试/嵌入时用 `application.New(ctx, opts)` 拿 `*App`，不修改全局默认 logger，再 `defer app.Close()`；
- 空参数默认 `serve` 由应用层映射，不改 `console` 的「无默认命令」规则；
- 返回值是 console 的退出码（0 成功 / 1 普通错误 / 2 用法错误 / 130 context 取消 / `ExitError` 自定义）；启动装配失败返回 1；
- `App.Close()` 逆序调用通过 `a.OnClose` 登记的清理函数与 logger 的关闭函数，用 `errors.Join` 汇总；`New` 失败路径同样按已登记关闭栈逆序关闭；未启用外部模块时 `Close` 只关闭 logger。

### 配置即启用（评审中）

> 本节替代上方涉及内置 `Packages` 开关的示例与说明；确认并实现后清理旧文字。

目标：内置模块不再由 `Options.Packages` 开关启用，改为按配置自动装配；`Packages` 只保留给开发者自定义扩展。

**启用判定与未配置语义**

| 模块 | 何时装配 | 未配置时 | 配置了但依赖缺失 |
|---|---|---|---|
| `database` | 出现任意 `DB_*` 环境变量键 | `App.DB == nil`；不注册 `db:*`；`database.ConfigFromEnv` 返回无连接且不产生 `env.Err()` | 配置了但非法/缺必填项（如 mysql/postgres 缺 `DB_DATABASE`）启动报错；`Seeders` 非空但 DB 未配置启动报错 |
| `redis` | 出现任意 `REDIS_*` 键，或 cache 驱动为 `redis`，或已启用 queue 的驱动为 `redis` | `App.Redis == nil` | `CACHE_DRIVER=redis` 或 `QUEUE_DRIVER=redis` 会自动启用 Redis（未设 `REDIS_*` 时用默认配置）；配置非法启动报错 |
| `cache` | 始终装配（默认 `CACHE_DRIVER=memory`） | 使用 memory，无需外部依赖 | `CACHE_DRIVER=database` 需要 database 已配置；`redis` 需要 Redis（会自动启用）；否则启动报错 |
| `queue` | 出现任意 `QUEUE_*` 键 | `App.Queue == nil`；不注册 `queue:work` | `QUEUE_DRIVER=database` 需要 database 已配置；`redis` 自动启用 Redis；`Jobs`/`QueueEvents` 非空但 queue 未配置启动报错；`QUEUE_*` 未设 `QUEUE_DRIVER` 时沿用默认 `redis` |
| `filesystem` | 始终装配（默认 local 磁盘 `storage/app`） | 使用本地默认磁盘，无需外部依赖 | `FILESYSTEM_*` 配置非法或 driver 依赖缺失时启动报错 |

- 未配置的 `DB`/`Redis`/`Queue` 为 `nil`；`Cache`/`Filesystem` 始终非 nil，`Schedule` 始终可用，调度锁/队列派发仅在对应模块非 nil 时启用。
- 配置读取随判定走：未配置的 DB/Queue 不校验、不打开、不产生 `env.Err()`；已配置模块的非法键仍在启动时一次报错。mysql/postgres 与 Redis 连接仍为惰性（首次使用报错）；SQLite 仍由驱动在 `Open` 初始化。
- 命令注册随配置走：`db:*` 仅在 database 已配置时注册，`queue:work` 仅在 queue 已启用时注册；`serve`/`route:list`/`schedule:run`/`schedule:work` 始终注册。
- 简单 API（没有 `DB_*`/`REDIS_*`/`QUEUE_*` 配置）只使用 memory cache 与 local filesystem；`App.DB`/`Redis`/`Queue` 为 nil，`--help` 只列核心命令。

**装配顺序**

1. 读取核心配置与内置模块配置；校验自定义 `Options.Packages` 列表（nil/无名/重名返回错误），调用每个自定义包的 `m.Configure(env)`；统一检查一次 `env.Err()`；
2. 初始化 logger、i18n、validation；
3. 校验注册项依赖：`Seeders` 需要 database 已配置，`Jobs`/`QueueEvents` 需要 queue 已启用；
4. 按固定顺序装配内置模块：Database（已配置时）→ Redis（需要时）→ Cache（始终）→ Queue（已配置时）→ Filesystem（始终）；失败按已打开资源逆序关闭；
5. 按 `Options.Packages` 列表顺序执行自定义包 `m.Init(ctx, app)`（此时内置模块已装配，可访问 `a.DB`/`a.Cache` 等）；失败按关闭栈逆序清理；
6. 装配 schedule、routing、console（核心命令 + 条件内置命令 + 自定义 `CommandPackage` 命令 + `Options.Commands`）；
7. 执行 `Options.Configure(a)`。

**自定义扩展入口（保留 `Packages`）**

- 删除内置模块构造函数 `application.Database()`、`Redis()`、`Cache()`、`Queue()`、`Filesystem()`；
- `Options.Packages []Package` 保留给第三方/业务扩展：实现 `Name()`、`Configure(env)`、`Init(ctx, a)`，可选实现 `CommandPackage`；
- 自定义包 `Configure` 在统一 `env.Err()` 前执行；`Init` 在内置模块之后按列表顺序执行，可用 `a.OnClose` 登记清理；自定义包之间的初始化顺序仍按列表顺序；
- 为内置 cache/queue/filesystem 注册自定义驱动时，必须在**内置模块装配前**完成注册：在扩展包的 `init()` 或 `Package.Configure(env)` 中调用对应 `RegisterDriver`；`Package.Init` 执行时内置模块已装配，不能再影响驱动选择；
- 不提供 DI 容器、反射自动发现或内置模块开关。

### 不需要外部服务的简单 API

- `Packages` 留空（不写这个字段）即可，只读 `APP_*`/`LOG_*`/`HTTP_*`/`CORS_*` 配置（CORS 默认关闭），不连接 MySQL/Redis，也不要求配置 `DB_*`/`REDIS_*`/`JWT_*`：

```go
os.Exit(application.Run(ctx, os.Args[1:], application.Options{
	Version: "1.0.0",
	Routes: func(r *routing.Engine, _ *application.App) error {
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

`./app` 即可启动；此时 `./app --help` 只列 `serve`、`route:list`、`schedule:run`、`schedule:work`，没有 `db:*`/`queue:work` 命令，`App.DB`/`Redis`/`Cache`/`Queue`/`Filesystem` 均为 nil。日志默认仍写 `storage/logs` 并输出 console（没有外部依赖）。

启用某个外部模块时才需要它的配置：例如只列 `Cache()` 且 `CACHE_DRIVER=memory` 时不需要 Redis/数据库；`Cache()` 用 redis 驱动时把 `Redis()` 排在它前面，用 database 驱动时把 `Database()` 排在它前面；`Queue()` 用 database/redis 驱动时把 `Database()`/`Redis()` 排在前面。依赖不足或顺序不对时模块 `Init` 返回错误，启动失败并关闭已打开资源。**认证（JWT）不在 Packages 里**：没有用户概念的系统不用引入，需要时在业务路由/服务里手动构造 guard。

### 路由如何接入

`examples/app/internal/routes/routes.go`（业务手动接入 JWT 的示例；完整代码还包含 `POST /api/v1/auth/login` 校验邮箱密码并 `IssuePair`，以及对应的 `demo@example.com / secret123` 种子账号）：

```go
func Register(r *routing.Engine, a *application.App) error {
	if a.DB == nil || a.Cache == nil || a.Queue == nil {
		return errors.New("示例用户路由需要启用 Database/Cache/Queue Package")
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
- 需要新的外部子系统（如 mail、httpclient）时：实现 `Package`（`Name()`、`Configure(env)` 读配置、`Init(ctx, a)` 构造并挂到 `App` 字段），可选实现 `CommandPackage`（提供命令）；资源清理在 `Init` 中调用 `a.OnClose(fn)` 登记，在 `application` 里加构造函数，然后在 `main` 的 `Options.Packages` 加一行；`New` 里的两个 for 循环不需要改。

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

说明：示例默认启用 Database/Cache/Queue/Filesystem，使用 SQLite + memory cache + database queue + local filesystem，不需要 Redis；SQLite 文件默认 `storage/database.sqlite`，SQLite 使用纯 Go 驱动（`modernc.org/sqlite`，无需 CGO）。需要 Redis 缓存/队列/调度锁时显式把 `application.Redis()` 加入 `Packages` 并切换对应驱动。`JWT_SECRET` 只因为示例的 `/me` 路由手动接入了 auth 才需要——不用用户认证的项目可删掉该路由和 `JWT_SECRET`，应用骨架本身不读取 `JWT_*`。其它配置都有默认值，需要时再查询文档覆盖。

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
| `JWT_*` | [auth.md](auth.md) |
| `SCHEDULE_*` | [schedule.md](schedule.md) |

规则：

- 真实环境变量优先于 `.env`；`.env` 不提交，`.env.example` 提交且保持最小（只列必需/常改项，可选覆盖以注释指向文档）；
- 必需项只有未设就无法启动的：如 MySQL/PostgreSQL 的 `DB_DATABASE`；`JWT_SECRET` 只在业务手动接入 auth 时由业务代码 `Require`（应用骨架不读）；其它键缺失都用默认值；
- 覆盖项只在需要改变默认值时添加：如 `REDIS_CONNECTIONS`/DB 划分、`REDIS_PASSWORD`、`CORS_ALLOWED_ORIGINS`、`HTTP_HOST`/`HTTP_PORT`、`LOG_LEVEL`、驱动切换、多数据源/多磁盘/多 Redis 连接等；
- 调试开关只有全局 `APP_DEBUG`：web 的 gin 模式/错误回显、database 的 SQL 详细日志与参数值、redis 的命令调试日志都由它派生；`LOG_LEVEL` 是独立的日志最低级别（默认 `info`），不随 `APP_DEBUG` 改变；不再有 `HTTP_MODE`、`DB_LOG_SQL_VALUES`；
- 只读取已启用模块的配置：未启用 Database/Redis 时不读 `DB_*`/`REDIS_*`，这些键留在 `.env` 里也不会报错；`JWT_*` 仅在业务代码手动接入 auth 时读取；已启用模块的必需项缺失会阻止启动；`CORS_*` 属核心 web 配置，非法值在 `env.Err()` 中体现；
- 简单 API 只保留核心配置（`APP_*`、`LOG_*`、`HTTP_*`、`CORS_*`、`SCHEDULE_*`），甚至可以完全不写 `.env`（全部走默认值）；不需要的模块不要放到 `Packages`；
- `Options.Env` 可注入自定义 `*config.Env`（测试用）；配置结构本身仍由各模块 `ConfigFromEnv` 提供。

## 生命周期、启动顺序与错误处理

1. `main` 创建 `signal.NotifyContext(SIGINT, SIGTERM)`，交给 `application.Run`；
2. `Run` 调 `New`：配置错误、包顺序/重复/缺依赖、迁移外的初始化错误都返回并退出 1；mysql/postgres 与 Redis 连接失败不算启动错误，在首次实际使用时返回（SQLite 驱动初始化例外见 [database.md](database.md)）；错误不含密码/DSN/token；
3. `New` 内打开的每个资源都登记 `closer`，失败路径按逆序关闭；成功后由 `Run` 的 `defer app.Close()` 关闭；
4. `serve`：`consolecommands.HTTPServe` 调 `web.Server.Run(ctx)`，收到信号/ctx 取消后停止接收新请求、等待在途请求（≤ `HTTP_SHUTDOWN_TIMEOUT`），返回后 `Run` 关闭已启用的 DB/Redis/文件系统与日志；
5. `queue:work`：`QueueWork` 调 `Worker.Run(ctx)`，ctx 取消后处理完当前任务退出；
6. `schedule:run` / `schedule:work`：`ScheduleRun`/`ScheduleWork` 执行当前分钟到期任务，ctx 取消退出；
7. 命令退出码统一由 `console.Run` 映射；库和业务代码不 `os.Exit`，只有 `main` 退出；
8. 日志 `component`：`http`、`gorm`、`redis`、`cache`、`queue`、`schedule`、`console`、`app`；全部写同一个 logger 输出。

## 测试方式

- handler/routes：用 `application.New(ctx, Options{Routes: ..., ...})` 构造 `App`（简单路由零外部依赖；需要 DB 时在 `Packages` 加 `application.Database()` 并用 sqlite 内存/临时库（纯 Go 驱动，无需 CGO）、cache 用 memory、`Options.Env` 注入测试 env），用 `httptest.NewRecorder` 或 `httptest.NewServer(app.Engine)`，不调用 `serve`；
- 命令：`app.Console.SetIO(in, out, err)` + `app.Console.Execute(ctx, []string{...})`，断言输出和错误映射；DB 命令用临时 sqlite；
- `application.Run`：测 `--help`/`list`/`db:seed` 等返回码；不启动真实端口（HTTP 测试用 `httptest.NewServer(app.Engine)`，需要真实监听时自行 `net.Listen("tcp","127.0.0.1:0")` 后交给 `web.NewServer(...).Serve(ctx, ln)`）；测试调 `New` 不会修改全局 `slog.Default`；
- 队列/定时任务：miniredis 或 database 驱动 + 短间隔；`schedule.RunAt` 指定时间；
- 迁移：`database.Migrate`/`Rollback`/`MigrateStatus` 用临时 sqlite 验证幂等与顺序。

## 文件布局

```text
docs/app.md                        # 本设计
examples/app/
├── .env.example
├── cmd/app/main.go                # 唯一入口：填 Options → application.Run
├── internal/
│   ├── application/app.go         # Options、App、New、Run、Close
│   ├── model/user.go
│   ├── handler/user.go
│   └── routes/routes.go           # Register(r, a *application.App)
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

- 不提供通用 DI 容器/服务提供者/自动扫描/反射注册/全局单例；`internal/application` 是显式的 composition root，Options 是唯一的装配清单；
- 不把框架模块绑死在 app 包：`internal/application` 属于应用骨架代码（每个项目可改）；框架包之间互不依赖，应用层负责组装；
- 不做单二进制“全模式一次启动”：默认一个进程一个角色（`serve` / `queue:work` / `schedule:run`）；worker 和调度不随 HTTP 启动（需要本地同时跑可起多个进程或用进程管理器）；
- 外部模块按 `Packages` 显式启用：未启用时不读对应配置、不连接、不注册相关内置命令；核心与未启用外部模块时 `./app --help`/`list` 无需外部服务；已启用模块只在 `New` 做配置/装配校验（配置错误、顺序/重复/缺依赖等），mysql/postgres 与 Redis 不建立外部连接，因此启用这些模块时 `--help`/`list` 只要求配置合法，不要求服务可达；连接不可达/认证失败在首次实际使用时报错（SQLite 仍由驱动在 `database.Open` 初始化，见 [database.md](database.md)）；
- 热重载不在本骨架范围；新项目脚手架见 [scaffold.md](scaffold.md)（默认完整版模板 = 本示例的非测试文件 + `.gitignore`，`--mini` 为最小可运行骨架），业务文件用 `gsf make <kind>` 生成（见 [make.md](make.md)）；两者都不改变本骨架与 `Options` 装配；
- 不内置 Dockerfile/docker-compose/systemd/K8s 清单、CI 配置、部署脚本；文档只给同一镜像不同 command 的部署方式；
- 不在 HTTP 服务启动时自动迁移/填充/启动 worker/调度器；
- 不在日志/错误里输出密码、DSN、token；`JWT_SECRET` 由部署方提供。

## 验收

| 场景 | 预期 | 验证 |
|---|---|---|
| 单二进制角色 | `go build -o app ./cmd/app` 后，`./app` / `./app serve` 启动 HTTP；`./app queue:work --once` 消费一个任务；`./app schedule:run` 执行当前分钟到期任务；`./app db:migrate` 建表；`./app user:count` 输出记录数；以上均来自同一个二进制 | `go test ./examples/app -run TestSingleBinaryRoles`（逐子命令断言输出/退出码） |
| 默认命令 | 不带参数等同 `serve`；`./app --help`、`./app list`、`./app help db:seed`、`./app --version` 正常；未知命令退出 2 | `go test ./examples/app -run TestDefaultCommands` |
| Options 装配 | `main.go` 只声明 Options；`New` 一次完成 logger/i18n/validation/schedule/web/console 核心装配，并按 `Packages` 初始化 db/redis/cache/filesystem/queue；新增一个 job/command/seeder/schedule 只需加列表项或 Options 字段，不改 `main` 流程 | `go test ./examples/app/internal/application -run TestOptionsWiring` |
| 无外部依赖的简单 API | `Packages` 为空时只提供 `APP_*`/`LOG_*`/`HTTP_*` 配置即可启动 `serve` 并响应 `/ping`；不读 `DB_*`/`REDIS_*`/`JWT_*`，不连接任何外部服务；`App.DB/Redis/Cache/Queue/Filesystem` 为 nil；`--help` 列出 `serve`/`route:list`/`schedule:run`/`schedule:work`，不含 `db:*`/`queue:work` 命令 | `go test ./examples/app -run TestSimpleAPIHelp` / 不设 DB/Redis 环境变量集成测试 |
| 模块列表循环 | `Packages` 中有 nil/无名/重名时 `New` 返回错误；所有模块先 `Configure` 再统一 `env.Err()`，再按列表顺序 `Init`；顺序依赖（Cache(redis) 在 Redis 后、Queue 在 Database/Redis 后）错误时启动失败并关闭已初始化模块；实现 `CommandPackage` 的模块命令自动注册，未列出的模块不注册 | `go test ./examples/app/internal/application -run TestPackages` |
| Packages 启用但不连接 | `Packages` 含 `Database()`（mysql/postgres 配置指向关闭端口）与 `Redis()`（指向关闭端口），均使用合法配置时，`application.New` 成功、`--help`/`list` 成功，不建立网络连接；首次实际查询/Redis 命令返回连接错误；配置错误/顺序错误/重复模块仍在启动失败并关闭已初始化模块；SQLite 保持驱动初始化例外，不纳入本断言 | `go test -count=1 -v ./examples/app/internal/application -run '^TestLazyConnections$'`；`go test -count=1 -v ./examples/app -run '^TestSimpleAPIHelp$'` |
| 认证可选 | `internal/application` 不读 `JWT_*`、不要求 `JWT_SECRET`、不 import `auth`；示例 `/me` 与 `/auth/login` 只在 `routes.go` 手动构造 guard 并 `Validate`（`handler`/`model` 保留用户示例并按需删除）；失败经 `Routes` error 让启动失败并关闭已打开资源 | `go test ./examples/app/internal/routes -run TestAuthOptional` |
| 配置错误早失败 | 仅已启用模块 + 业务代码：缺 `DB_DATABASE`、非法 `APP_DEBUG` 等在启动时一次报错并退出非零；示例手动接入 auth 时 `JWT_SECRET` 过短也由 routes 返回错误；错误不含密码/DSN/token；已打开资源在失败路径关闭 | `go test ./examples/app/internal/application -run TestConfigErrors` |
| HTTP 链路 | 种子用户登录 `POST /api/v1/auth/login` 返回 access+refresh token（refresh 存 `refresh_tokens`）；带 access token 请求 `GET /api/v1/me` 返回当前用户；`POST /api/v1/users` 校验、入库、派发欢迎邮件；`GET /api/v1/users/:id`（id 必须为数字，否则 40400）走 cache；仅启用部分 Packages 时 routes 返回启动错误而非请求期 panic | `go test ./examples/app -run TestHTTPFlow`（临时 SQLite + memory cache + database queue，无 Redis，断言 token/JSON/状态码） |
| 优雅停机 | `SIGINT/SIGTERM` 后不再接新请求、等待在途请求（≤ `HTTP_SHUTDOWN_TIMEOUT`）、返回后关闭 DB/Redis/日志 | `go test ./web -run TestServer`、`go test ./examples/app -run TestShutdown` |
| 数据库迁移/填充 | `./app db:migrate` 建表并记录 `schema_migrations`；重复执行无副作用；`./app db:seed` 全部执行；`./app db:seed users` 只跑一个；`./app db:migrate:status` 输出状态表 | `go test ./database -run TestSchemaMigration`、`go test ./examples/app -run TestDBCommands`（sqlite 临时库） |
| 队列 worker | `./app queue:work --once` 消费一个任务并打印结果；`./app queue:work --queue=high,default` 阻塞消费；`SendWelcomeEmail.Handle` 被调用；`QueueEvents` 注册的回调触发；传了 `Jobs`/`QueueEvents` 但未启用 Queue、传了 `Seeders` 但未启用 Database 时 `New` 报错 | `go test ./queue -run TestWorker`、`go test ./examples/app/internal/application -run TestOptionsRequiresPackage`（miniredis） |
| 定时任务 | `./app schedule:run` 执行到期任务；`./app schedule:work` 按分钟循环且取消后退出；多实例共享同一 Redis Locker 时同一任务同一分钟只执行一次 | `go test ./schedule -run TestMinuteClaim`、`go test ./examples/app -run TestScheduleCommands` |
| 资源关闭 | 命令返回/停机后 DB、Redis、文件系统、日志文件均关闭；`New` 失败路径无泄漏；`os.Exit` 不跳过 `Run` 内的关闭 | `go test ./examples/app/internal/application -run TestClose` |
| 最小化配置 | `examples/app/.env.example` 只包含 `APP_NAME`/`APP_ENV`/`APP_DEBUG`/`DB_DRIVER`/`QUEUE_DRIVER`/`CACHE_DRIVER`/`JWT_SECRET` 等最小项，其余配置默认值生效；文档索引可查全部可选键；示例在最小 `.env`（SQLite，无 Redis）下可启动 | `go test ./examples/app -run TestMinimalConfig` |

### 验收（评审中：配置即启用）

> 实现后替换上方涉及 `Packages` 内置开关、`App.Cache/Filesystem` 为 nil 的断言。

| 场景 | 预期 | 验证 |
|---|---|---|
| 配置驱动装配 | 无 `DB_*`/`REDIS_*`/`QUEUE_*` 配置时，`application.New` 成功；`App.DB`/`Redis`/`Queue` 为 nil，`App.Cache`（memory）与 `App.Filesystem`（local）非 nil；`--help`/`list` 不含 `db:*`/`queue:work` | `go test -count=1 -v ./examples/app/internal/application -run '^TestConfigDrivenAssembly$'`；`go test -count=1 -v ./examples/app -run '^TestSimpleAPIHelp$'` |
| 依赖自动解析 | 配 `DB_*` 后 `App.DB` 非 nil 且注册 `db:*`；`CACHE_DRIVER=database` 缺 DB 配置启动失败；`CACHE_DRIVER=redis` 自动启用 Redis；`QUEUE_DRIVER=database` 缺 DB 启动失败；`QUEUE_*` 配置后 `App.Queue` 非 nil 且注册 `queue:work`；配置了非法 DB 字段启动失败；缺 `QUEUE_*` 但传 `Jobs`/`QueueEvents` 或 `Seeders` 缺 DB 时启动失败 | `go test -count=1 -v ./examples/app/internal/application -run '^TestConfigDrivenAssembly$'` |
| 自定义扩展入口 | `Options.Packages` 中的自定义包 `Configure` 先于 `env.Err()`、`Init` 在内置模块之后按顺序执行且可读取 `a.DB`/`a.Cache`；`Configure` 中 `RegisterDriver` 注册的自定义 cache/queue/filesystem 驱动可被环境驱动名选中（`Init` 注册过晚不生效）；`CommandPackage` 命令注册；nil/无名/重名包报错；`Packages` 不再接受内置构造器（旧 `application.Database()` 等已删除） | `go test -count=1 -v ./examples/app/internal/application -run '^(TestCustomPackages|TestPackages)$'` |
| 惰性连接保持 | mysql/postgres/Redis 指向关闭端口时启动与 `--help`/`list` 成功，首次查询/命令失败；SQLite 仍由驱动在 `Open` 初始化；配置错误早失败且错误不含密码/DSN/token | `go test -count=1 -v ./examples/app/internal/application -run '^(TestLazyConnections|TestConfigErrors)$'` |

## 默认值（已确认）

> 评审中：本表「装配模式」「外部依赖」「模块顺序」「配置读取」「启动依赖」「扩展模块」「不做」中关于 `Packages` 内置开关的说明将由「配置即启用（评审中）」取代：内置模块按配置自动装配，`Packages` 仅用于自定义扩展；确认后回填。

| 项 | 默认 |
|---|---|
| 入口 | **单个二进制** `cmd/app`；所有角色是 console 子命令：无参数默认 `serve`，另有 `serve`、`queue:work`、`schedule:run`、`schedule:work`、`db:*`、业务命令 |
| 装配模式 | `internal/application`：`Options` 结构体（Packages / Routes / Jobs / Seeders / Commands / Schedule / QueueEvents / Messages / Validation / Configure）+ `New` 统一装配 + `Run` 执行子命令；`main` 只填 Options |
| 外部依赖 | 默认零外部依赖：核心 config/logging/i18n/validation/web/console/schedule 始终可用；Database/Redis/Cache/Queue/Filesystem 由 `Options.Packages []Package` 显式列出（为空全部关闭），`New` 用 for 循环先 `Configure` 再 `Init`；未启用模块不读配置、不连接、不注册对应内置命令 |
| 认证 | `auth` 是可选独立包，不进入应用骨架/Packages/App 字段；需要时在业务 routes/服务里手动构造 `auth.JWT[U]`、`Validate` 并注入（示例 routes.Register）；`Options.Routes` 返回 error 让校验失败能中止启动；无用户系统不引入、不配置 `JWT_*` |
| 模块顺序 | `Packages` 列表顺序即初始化顺序，依赖方必须排在后面（Database/Redis 在 Cache(redis)/Queue 前）；顺序不足由模块 Init 返回错误；`New` 校验 nil/无名/重名 |
| 与 laravel-go 对齐 | 采用 `Options + Run` 和内置命令切换角色；不搬其容器/scope/包注册表 |
| 新增模块的扩展点 | 业务注册项加到 Options 对应字段；基础设施模块在 `New` 里加装配段和 App 字段；不把装配散落到多个 main |
| 配置读取 | `New` 只读取已启用模块的配置并统一检查 `env.Err()`；未启用模块的 env key 被忽略且不报错；不再保留 `cmd/server` 独立入口和精简装配 |
| 调试开关 | 只有全局 `APP_DEBUG`：web（gin 模式/错误回显）、database（SQL 逐条+参数值）、redis（逐条命令 debug）由它派生；`LOG_LEVEL` 独立控制日志最低级别（默认 `info`）；无 `HTTP_MODE`/`DB_LOG_SQL_VALUES` |
| 命令注册 | `New` 固定注册 `serve`/`route:list`/`schedule:run`/`schedule:work`；`db:*` 仅在 Database 启用时注册，`queue:work` 仅在 Queue 启用时注册；再注册 `Options.Commands(a)` 业务命令 |
| 生命周期 | `main` 只 `os.Exit(application.Run(...))`；`Run` 内 `defer app.Close()` 逆序关闭资源；`New` 失败路径也关闭已打开资源 |
| 启动依赖 | 启动只校验配置与装配；mysql/postgres 与 Redis 不可达/认证失败在首次使用时暴露；SQLite 仍由驱动在 `Open` 初始化；未启用模块不初始化；零外部依赖时可启动并正常 `serve`/`list`/`--help` |
| 扩展模块 | 新增外部子系统 = 实现 `Package`（Name/Configure/Init）+ 可选 `CommandPackage` + 构造函数 + 在 `Options.Packages` 加一行；Init 用 `a.OnClose` 登记清理；不改 `New` 的循环；同一 Package 实例顺序复用两次 New 互不干扰 |
| 测试方式 | 使用 `application.New` 时不改全局 logger；HTTP 测试用 `httptest`；真实监听测试用 `web.Server.Serve` + 随机端口；时间相关用注入的 Now/固定时间 |
| 目录约定 | `cmd/app/`、`internal/{application,model,repo,service,handler,middleware,routes}`、`commands/`、`jobs/`、`tasks/`、`migrations/`、`factories/`、`seeders/`、`lang/`、`storage/` |
| 依赖方向 | `cmd/app` → `internal/application` → 框架包；`internal/routes` 可读 `*application.App`；框架包不依赖应用代码；handler 不读 env，路由按需读注入的 `a.Env`（如手动装配 auth） |
| 不做 | DI 容器、自动发现/反射、热重载、单进程同时跑全部角色、Docker/K8s 清单；不做按请求惰性连接外部服务（mysql/postgres 与 Redis 由驱动在首次查询/命令时连接，SQLite 在 `Open` 初始化）；脚手架见 [scaffold.md](scaffold.md)、代码生成见 [make.md](make.md) |
