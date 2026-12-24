# app 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/app/`
> 设计文档：[docs/app.md](../app.md)｜[docs/scaffold.md](../scaffold.md)｜[docs/config.md](../config.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用框架 `app` 包提供唯一组合层：`main` 只填写一次 `app.Options` 并调用 `app.Run`，不再写装配代码；
- 一个二进制通过 console 子命令承担 HTTP 服务、队列 Worker、定时任务、迁移/填充与业务命令等角色；
- 可选模块由 `Options.Modules` 显式启用（Database/Redis/Cache/Queue/Filesystem/APIDoc/WebSocket），未启用时不读取对应 env、字段为 nil、不注册对应命令；
- 业务通过 `Routes`/`Jobs`/`Seeders`/`Commands`/`Schedule`/`QueueEvents`/`Messages`/`Validation` 注入注册项；自定义外部扩展通过 `Options.Packages`（`Package`/`CommandPackage`）；
- `auth`/JWT 不属于应用骨架：需要时在业务路由中手动构造 Guard、`Validate()` 并注入路由组；
- 统一关闭栈：`New` 失败路径与 `Run` 返回时逆序关闭已打开资源。

完整 `Options`/`App` 字段、装配顺序与边界见 [docs/app.md](../app.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上，无需 CGO（SQLite 纯 Go 驱动）；默认栈不需要 Redis。
- 最小 `.env` 见 [`examples/app/.env.example`](../../examples/app/.env.example)（SQLite + memory cache + database queue + local filesystem；`JWT_SECRET` 仅因示例路由手动接入 auth 才需要）。
- 示例启用 `Database`/`Cache`/`Queue`/`Filesystem`；不需要这些模块的简单 API 保持 `Modules` 零值即可。

```bash
cd examples/app
cp .env.example .env
```

## 快速开始

示例自带业务链路与单二进制 E2E 测试，先运行完整示例测试：

```bash
go test -count=1 -v ./examples/app ./examples/app/internal/routes -run '^Test'
```

预期各测试 `PASS`（`TestHTTPFlow`、`TestDBCommands`、`TestSimpleAPIHelp`、`TestMinimalConfig`、`TestSingleBinaryRoles`、`TestDefaultCommands`、`TestScheduleCommands`、`TestShutdown`、`TestAuthOptional`），无外部服务依赖。

单二进制角色命令（同一份二进制/同一份 `.env`，构建后执行）：

```text
./myapp                       # 默认 serve（等同 ./myapp serve）
./myapp serve                 # HTTP 服务
./myapp queue:work --once     # 队列 Worker
./myapp schedule:run          # 当前分钟到期任务
./myapp db:migrate            # 数据库迁移
./myapp db:seed [name]        # 数据填充
./myapp user:count            # 业务自定义命令
./myapp route:list            # 路由列表
```

## 功能：Options 装配

示例入口 [`examples/app/cmd/app/main.go`](../../examples/app/cmd/app/main.go) 只填写 `Options`：

```go
var version = "1.0.0" // 由 gsf build -ldflags "-X main.version=..." 注入

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(app.Run(ctx, os.Args[1:], app.Options{
		Version:  version,
		Messages: lang.Messages(),
		Modules: app.Modules{
			Database:   true,
			Cache:      true,
			Queue:      true,
			Filesystem: true,
		},
		Routes:      routes.Register,
		Jobs:        jobs.All(),
		Seeders:     seeders.All(),
		QueueEvents: registerQueueEvents,
		Schedule:    registerSchedule,
		Commands: func(a *app.App) []console.Command {
			if a.DB == nil {
				return nil
			}
			return commands.All(a.DB.Default())
		},
	}))
}
```

- `Options` 字段：`Version`、`Env`（测试可注入 `*config.Env`）、`Packages`、`Messages`、`Validation`、`Modules`、`Routes`、`Schedule`、`QueueEvents`、`Jobs`、`Seeders`、`Commands`、`Configure`；
- `app.Run` 内部用 `defer app.Close()` 逆序关闭资源；`main` 用 `os.Exit` 不会跳过清理；空参数默认映射为 `serve`；
- 新增一个 job/command/seeder/schedule：在对应 `Options` 字段追加列表项或注册函数，不改 `main` 装配流程。

## 功能：显式模块装配（Options.Modules）

| 模块 | 启用方式 | 未启用时 |
|---|---|---|
| Database | `Modules.Database: true` | `App.DB == nil`；不读 `DB_*`；不注册 `db:*` |
| Redis | `Modules.Redis: true` | `App.Redis == nil`；不读 `REDIS_*` |
| Cache | `Modules.Cache: true` | `App.Cache == nil`；不读 `CACHE_*`（默认 memory） |
| Queue | `Modules.Queue: true` | `App.Queue == nil`；不读 `QUEUE_*`；不注册 `queue:work` |
| Filesystem | `Modules.Filesystem: true` | `App.Filesystem == nil`；不读 `FILESYSTEM_*`（默认 local） |
| APIDoc | `Modules.APIDoc: &apidoc.Options{...}` | `App.APIDoc == nil`；不读 `API_DOCS_*`；不挂载端点、不注册 `docs:generate` |
| WebSocket | `Modules.WebSocket: &websocket.Options{...}` | `App.WebSocket == nil`；不读 `WEBSOCKET_*` |

- 依赖不隐式启用：`Cache`/`Queue` 选 `redis` 驱动要求 `Modules.Redis`，选 `database` 驱动要求 `Modules.Database`；`Seeders` 非空要求 `Modules.Database`；`Jobs`/`QueueEvents` 非空要求 `Modules.Queue`；否则启动失败并关闭已开资源；
- 未启用模块的残留 env 键被忽略；已启用模块的非法配置/缺必填项在启动时一次报错；
- MySQL/PostgreSQL 与 Redis 连接保持惰性（首次查询/命令报错）；SQLite 在 `Open` 时由驱动初始化；启用模块后 `--help`/`list` 只要求配置合法；
- 简单 API 可保持 `Modules` 零值：只读 `APP_*`/`LOG_*`/`HTTP_*`/`CORS_*`，`App.DB/Redis/Cache/Queue/Filesystem` 全为 nil，`--help` 只列 `serve`/`route:list`/`schedule:run`/`schedule:work`。

## 功能：路由与 JWT 手动接入

示例 [`examples/app/internal/routes/routes.go`](../../examples/app/internal/routes/routes.go) 的 `Register(r *routing.Engine, a *app.App) error` 演示可选认证接线：

```go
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
```

- 框架 `app` 包不读取 `JWT_*`、不 import `auth`、不要求 `JWT_SECRET`；`Options.Routes` 返回 error 可中止启动并触发资源清理；
- 没有用户概念的系统删除 routes 中的 auth 相关代码与 `JWT_SECRET` 配置即可；
- 示例中 `/api/v1/auth/login` 校验邮箱密码后 `IssuePair`（refresh token 存数据库 `refresh_tokens` 表），`/api/v1/me` 挂 Guard 中间件；数据库迁移见 [`examples/app/migrations/`](../../examples/app/migrations/)。

## 功能：自定义扩展（Packages）

`Options.Packages` 保留给第三方/业务自定义扩展，不用于内置模块：

```go
// Package 开启内置模块之外的外部子系统（如 mail、httpclient 包装）
type Package interface {
	Name() string
	Configure(env *config.Env)
	Init(ctx context.Context, a *App) error
}
// 可选：通过 CommandPackage 注册命令
type CommandPackage interface {
	Commands(a *App) []console.Command
}
```

- `Configure(env)` 在内置模块配置读取之后、统一 `env.Err()` 之前执行；自定义驱动（如 cache/queue/filesystem 的 `RegisterDriver`）必须在这里注册，才能被内置模块装配选中；
- 内置模块装配完成后按 `Options.Packages` 列表顺序执行 `Init(ctx, a)`，此时可访问 `a.DB`/`a.Cache` 等；资源用 `a.OnClose(fn)` 登记关闭；
- 自定义服务保存在 `Package` 实例上，经闭包注入 `Routes`/`Commands`；不往 `App` 加字段、不使用服务定位器/DI 容器；`nil`/无名/重名包在 `New` 报错。

## 功能：单二进制角色

同一份二进制与同一份 `.env`，通过子命令选择进程角色：

| 角色 | 命令 | 说明 |
|---|---|---|
| HTTP 服务 | `./myapp` 或 `./myapp serve` | 不带参数默认 `serve`，收到 `SIGINT`/`SIGTERM` 优雅停机 |
| 队列 Worker | `./myapp queue:work --queue=high,default` | 支持 `--once`、`--tries`、`--timeout`、`--backoff`、`--sleep` |
| 定时任务（生产） | `./myapp schedule:run` | 由系统 cron 每分钟执行一次 |
| 定时任务（本地） | `./myapp schedule:work` | 按分钟循环，仅开发使用 |
| 数据库命令 | `./myapp db:migrate`、`db:migrate:rollback`、`db:migrate:status`、`db:seed [name]` | 随 `Modules.Database` 启用注册 |
| 业务命令 | `./myapp user:count` | `Options.Commands` 注册的自定义命令 |
| 路由列表 | `./myapp route:list` | 支持 `--path`/`--name`/`--method` |
| API 文档命令 | `./myapp docs:generate` | 仅 `Modules.APIDoc` 非 nil 时注册 |
| 帮助 / 版本 | `./myapp --help`、`./myapp --version` | 由 `console` 提供 |

- 默认一个进程只运行一个角色：HTTP 进程只派发队列任务、不启动 Worker；worker 与调度器独立伸缩；迁移/填充在发布步骤执行，不随 HTTP 自动执行；
- `serve`/`route:list`/`schedule:run`/`schedule:work` 始终注册；`db:*`、`queue:work`、`docs:generate` 按模块启用条件注册；
- 生命周期：`main` 创建 `signal.NotifyContext` 交给 `app.Run`；`Run` 结束后按关闭栈逆序关闭 DB/Redis/文件系统/Hub/日志；库与业务代码不 `os.Exit`。

## 功能：测试方式

- handler/routes：用 `app.New(ctx, app.Options{...})` 构造 `*app.App`（可注入 `Options.Env` 和临时 SQLite + memory cache），用 `httptest.NewRecorder`/`httptest.NewServer(app.Engine)` 断言，不启动真实监听端口；
- 命令：`app.Console.SetIO(in, out, err)` + `app.Console.Execute(ctx, []string{...})` 断言输出与错误映射；
- 真实进程：`examples/app/e2e_test.go` 编译并执行真实二进制，覆盖 `TestSingleBinaryRoles`、`TestDefaultCommands`、`TestScheduleCommands`、`TestShutdown`；`app_test.go` 覆盖 `TestHTTPFlow`、`TestDBCommands`、`TestSimpleAPIHelp`、`TestMinimalConfig`；路由测试覆盖 `TestAuthOptional`；
- 调 `app.New` 不修改全局 `slog.Default`，`app.Run` 才设置；测试结束后 `defer app.Close()`。

## 常见问题

- **为什么 `App.Cache`/`App.Filesystem` 是 nil？** `Options.Modules` 显式装配后，未启用的可选模块（包括 Cache/Filesystem）全为 nil；需要时在 `Modules` 中显式启用，依赖不会自动带上。
- **配置了 `QUEUE_DRIVER=database` 为什么启动失败？** `Modules.Queue` 启用后还必须同时启用 `Modules.Database`（依赖不隐式启用）；`Cache`/`Queue` 选 `redis` 同理需要 `Modules.Redis`。
- **只配置 `API_DOCS_*` 为什么没有文档？** 需要设置 `Modules.APIDoc`（非 nil）；仅配置 env 不会启用；启用后不要再手动注册 `docs:generate`。
- **`JWT_SECRET` 是框架必需的吗？** 不是；只有示例路由手动接入 auth 才读取 `JWT_*`，框架 `app` 包不读；无用户系统可删除 routes 中的 auth 代码与配置。
- **自定义服务怎么加字段到 `App`？** 不能也不建议；用 `Package` 实例保存服务，经闭包注入 `Routes`/`Commands`，清理用 `a.OnClose`。
- **HTTP 启动会自动迁移/启动 Worker 吗？** 不会；`serve` 只启动 HTTP，迁移/Worker/调度由各自子命令或外部 cron 负责。
- **支持同时在一个进程启动全部角色吗？** 不做“全模式一次启动”；需要本地同时运行可起多个进程或用进程管理器。
- **如何新增业务代码？** 加 `internal/handler/xyz.go` 在 `routes.Register` 注册路由；加 job 并加入 `jobs.All()`；加 seeder 并加入 `seeders.All()`；加迁移文件（`init` 注册）；加命令并加入 `commands.All()`；框架装配无需修改。

## 相关链接

- 设计文档：[docs/app.md](../app.md)、[docs/scaffold.md](../scaffold.md)、[docs/console.md](../console.md)、[docs/config.md](../config.md)、[docs/auth.md](../auth.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/app/](../../examples/app/)、[examples/app/cmd/app/main.go](../../examples/app/cmd/app/main.go)、[examples/app/internal/routes/routes.go](../../examples/app/internal/routes/routes.go)、[examples/app/.env.example](../../examples/app/.env.example)、[examples/app/app_test.go](../../examples/app/app_test.go)、[examples/app/e2e_test.go](../../examples/app/e2e_test.go)
- 手册：[用户开发者使用手册](README.md)、[getting-started.md](getting-started.md)、[console.md](console.md)、[make.md](make.md)
