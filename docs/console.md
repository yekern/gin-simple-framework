# console 设计（自定义命令行）

> 状态：已实现｜日期：2026-12-24
> 用法示例：`examples/console/main.go`、`examples/console/commands/`
> 包路径：`github.com/yekern/gin-simple-framework/console`（框架命令在 `console/commands`）
> 关联文档：[database.md](database.md)、[queue.md](queue.md)、[schedule.md](schedule.md)、[web.md](web.md)、[routing.md](routing.md)

## 一句话

命令 = 实现 `Command` 接口的 struct（一个命令一个 `.go` 文件）；在 `main` 里显式 `app.Register(...)` 到 `console.Application`，`app.Run(ctx, os.Args[1:])` 解析命令名、标准库 `flag` 和位置参数，执行后映射退出码。内置 `help` / `list` / `--version`；可选实现 `Flagged` 给命令定义 flag；`console/commands` 子包提供框架自带命令：`serve`、`route:list`、`db:migrate`、`db:migrate:rollback`、`db:migrate:status`、`db:seed`、`queue:work`、`schedule:run`、`schedule:work`。

## 怎么用

`examples/console/commands/greet.go`（一个命令一个文件）：

```go
type Greet struct {
	times int
	upper bool
}

func (c *Greet) Name() string        { return "greet" }
func (c *Greet) Description() string { return "打印问候语：greet [--times N] [--upper] [name]" }

// 可选：实现 Flagged 定义 flag（标准库 flag.FlagSet）
func (c *Greet) Flags(fs *flag.FlagSet) {
	fs.IntVar(&c.times, "times", 1, "重复次数")
	fs.BoolVar(&c.upper, "upper", false, "转成大写")
}

func (c *Greet) Run(ctx context.Context, cmd *console.Context) error {
	name := cmd.Arg(0)
	if name == "" {
		name = "world"
	}
	if cmd.NArg() > 1 {
		return console.Usagef("最多接收一个名字参数")
	}
	if c.times <= 0 {
		return console.Usagef("--times 必须大于 0")
	}
	msg := "Hello, " + name + "!"
	if c.upper {
		msg = strings.ToUpper(msg)
	}
	for i := 0; i < c.times; i++ {
		cmd.Line(msg)
	}
	logging.From(ctx).Info("greet", "name", name, "times", c.times)
	return nil
}
```

`examples/console/commands/commands.go`（注册列表，新增命令后加一行）：

```go
func All() []console.Command {
	return []console.Command{&Greet{}}
}
```

`examples/console/main.go`：

```go
env := config.NewEnv(".env")
logCfg := logging.ConfigFromEnv(env)
appCfg := config.AppFromEnv(env)
if err := env.Err(); err != nil {
	slog.Error("配置错误", "err", err)
	os.Exit(2)
}

logger, closeLog, err := logging.New(logCfg)
if err != nil {
	slog.Error("日志初始化失败", "err", err)
	os.Exit(1)
}
slog.SetDefault(logger)

// 由 main 统一处理 SIGINT/SIGTERM：ctx 取消后命令应尽快返回
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
defer stop()

app := console.New(appCfg.Name, version, logger)
if err := app.Register(commands.All()...); err != nil {
	logger.Error("注册命令失败", "err", err)
	_ = closeLog()
	os.Exit(1)
}

code := app.Run(ctx, os.Args[1:])
_ = closeLog()
os.Exit(code)
```

运行效果：

```text
$ app list
Usage: app <command> [flags] [args]

Commands:
  greet  打印问候语：greet [--times N] [--upper] [name]
  help   显示命令列表或某个命令帮助
  list   列出全部命令

Run 'app help <command>' for details.

$ app greet --times 2 --upper tom
HELLO, TOM!
HELLO, TOM!

$ app greet --times 0
error: --times 必须大于 0
Usage: app greet [flags] [args]
Flags:
  -times int
        重复次数 (default 1)
  -upper
        转成大写

$ app nope
error: unknown command "nope"
Usage: app <command> [flags] [args]
Run 'app list' to see available commands.
```

接入框架自带命令（`console` 包本身只内置 `help`/`list`/`--version`,不自动注册任何业务或框架命令;以下在 `main` 顶层 import 后由调用方显式注册;单二进制应用骨架由框架 `app` 包的 `app.New` 固定注册 `serve`/`route:list`/`schedule:run`/`schedule:work` 并按 `Options.Modules` 启用情况追加 `db:*`/`queue:work`/`docs:generate`):

```go
// 文件顶部 import:
// consolecommands "github.com/yekern/gin-simple-framework/console/commands"

if err := app.Register(
	commands.All()...,
	consolecommands.HTTPServe(srv),
	consolecommands.RouteList(engine),
	consolecommands.DBMigrate(dbMgr.Default()),
	consolecommands.DBRollback(dbMgr.Default()),
	consolecommands.DBMigrateStatus(dbMgr.Default()),
	consolecommands.DBSeed(dbMgr.Default(), seeders.All()...),
	consolecommands.QueueWork(q, "high", "default"),
	consolecommands.ScheduleRun(s),
	consolecommands.ScheduleWork(s),
); err != nil {
	return err
}
```

## 配置

console 没有自己的 `CONSOLE_*` 环境变量：

- 应用名 `Name`：`config.AppFromEnv(env).Name`（`APP_NAME`，默认 `app`）；
- 版本 `Version`：代码里传入（默认 `dev`）；
- `Logger`：复用 `logging.New` 创建的 `*slog.Logger`（可空，空用 `slog.Default()`）；
- 输入输出默认 `os.Stdin` / `os.Stdout` / `os.Stderr`，测试时用 `SetIO` 替换。

退出码：

| 情况 | 退出码 | 输出 |
|---|---|---|
| 命令返回 `nil`；`help`/`list`/`--version`/`-h` | `0` | 正常输出 |
| 命令返回普通 error | `1` | `error: <err>` 到 stderr |
| 用法错误（未知命令、flag 解析失败、命令返回 `Usagef`/`*UsageError`） | `2` | `error: <msg>` + 用法到 stderr |
| `console.Exit(code)` / `*ExitError` | `code` | `Err` 非空时打印到 stderr |
| `ctx` 被取消（含信号触发）且命令返回 `context.Canceled`（可被 `errors.Is` 识别） | `130` | 不打印 |

`main` 负责 `signal.NotifyContext(SIGINT, SIGTERM)`，命令收到取消后的 `ctx` 应尽快返回（通常返回 `ctx.Err()` 或包装它）。`Run` 返回 `int`，由 `main` 调 `os.Exit`。

## 类型与 API

```go
// 命令：一个 struct 实现三个方法；一个命令一个文件
type Command interface {
	Name() string        // 如 greet、db:seed、queue:work；唯一
	Description() string // 列表和帮助里的一行说明
	Run(ctx context.Context, c *Context) error
}

// 可选接口：定义本命令的 flag（标准库 flag；绑定到命令 struct 字段）
type Flagged interface {
	Flags(fs *flag.FlagSet)
}

// 命令运行上下文：参数 + 输入输出
type Context struct { /* args、in/out/err */ }
func (c *Context) Args() []string        // flag 之后的位置参数
func (c *Context) NArg() int             // 位置参数个数
func (c *Context) Arg(i int) string      // 第 i 个位置参数，越界返回 ""
func (c *Context) Stdin() io.Reader
func (c *Context) Stdout() io.Writer
func (c *Context) Stderr() io.Writer
func (c *Context) Line(args ...any)        // 写 stdout，自动换行（fmt.Fprintln）
func (c *Context) Linef(format string, args ...any) // 写 stdout，自动换行
func (c *Context) Error(args ...any)       // 写 stderr，自动换行
func (c *Context) Errorf(format string, args ...any) // 写 stderr，自动换行
func (c *Context) Table(headers []string, rows [][]string) // 对齐表格写 stdout

// 应用：持有命令表与 IO；一个进程通常只执行一个命令
type Application struct { /* name、version、logger、commands、in/out/err */ }

func New(name, version string, logger *slog.Logger) *Application // name 空→"app"；version 空→"dev"；logger 空→slog.Default()
func (a *Application) Register(commands ...Command) error         // 显式注册；校验后一次性加入
func (a *Application) SetIO(in io.Reader, out, err io.Writer)    // nil 用 os 默认值
func (a *Application) Execute(ctx context.Context, args []string) error // 核心执行，返回 error（测试用）
func (a *Application) Run(ctx context.Context, args []string) int       // 调用 Execute，打印错误并映射退出码

// 退出码错误
type ExitError struct {
	Code int
	Err  error
}
func (e *ExitError) Error() string
func (e *ExitError) Unwrap() error
func Exit(code int) error                       // 直接以 code 退出（不打印）
func Exitf(code int, format string, args ...any) error // 以 code 退出并打印格式化消息

// 用法错误（退出码 2，Run 会附带命令用法）
type UsageError struct { /* Command、Msg */ }
func (e *UsageError) Error() string
func Usagef(format string, args ...any) error

// 内置 help/list/--version 由 Application 直接处理，不需要 Command 实现
```

`Table` 简单对齐：先用 `utf8.RuneCountInString` 把每个 `headers[i]` 与对应列数据按 `rows` 计算出的最大宽度补齐(左对齐、右侧空格),列间两个空格,表头行 + 数据行输出到 stdout(表头后无分隔线);`rows` 的列多于 `headers` 时忽略多余列,少于时按空串补齐;不做边框和颜色。`Flags:` 下无 flag 输出 `无`;帮助末尾提示 `-h/--help` 的固定一行。

## 框架自带命令（`console/commands` 子包）

构造函数返回 `console.Command`，在 `main` 里按需注册；不自动注册。命令内部只调用对应模块的公开 API，不直接写 SQL / 操作驱动。

| 构造函数 | 命令名 | 行为 / flags |
|---|---|---|
| `HTTPServe(srv *web.Server)` | `serve` | 调 `srv.Run(ctx)` 启动 HTTP 服务（监听、信号、优雅停机都在 `web.Server` 内）；无 flags；`ctx` 取消且优雅停机完成返回 nil |
| `RouteList(r *routing.Engine)` | `route:list` | 调 `r.Build()`（失败返回 error）后读取 `r.Routes()`，用 `Table` 输出 `METHOD / PATH / NAME / MIDDLEWARE`；`METHOD` 用 `,` 连接（ANY/空方法显示 `*`），空 `NAME`/`MIDDLEWARE` 显示 `-`；flags：`--path=text`（路径子串）、`--name=text`（名称子串）、`--method=GET`（方法精确匹配，大小写不敏感，内部转大写）；无匹配输出表头空表并返回 nil |
| `DBMigrate(db *gorm.DB)` | `db:migrate` | 调 `database.Migrate(ctx, db)`；成功 stdout 固定输出 `migrate: ok\n` |
| `DBRollback(db *gorm.DB)` | `db:migrate:rollback` | 调 `database.Rollback(ctx, db)`（回滚最后一批）；成功 stdout 固定输出 `rollback: ok\n` |
| `DBMigrateStatus(db *gorm.DB)` | `db:migrate:status` | 调 `database.MigrateStatus(ctx, db)`，用 `Table` 输出列 `ID / STATUS / BATCH / APPLIED_AT`；已执行为 `STATUS=applied`、`BATCH=<n>`、`APPLIED_AT=RFC3339`；未执行为 `STATUS=pending`、`BATCH=-`、`APPLIED_AT=-` |
| `DBSeed(db *gorm.DB, seeders ...database.Seeder)` | `db:seed [name]` | 无位置参数：`database.Seed(ctx, db, seeders...)` 全部执行，成功 stdout 输出 `seed: ok (<len(seeders)>)\n`；一个参数：按 `Name()` 找到 seeder 只执行它（成功 `seed: ok (1)\n`，找不到返回 error）；多于一个参数：`Usagef` |
| `QueueWork(q *queue.Queue, defaultQueues ...string)` | `queue:work` | flags：`--queue=high,default`（逗号分隔且去空项；不传用 `defaultQueues`，再空用 `q.Worker()` 默认队列）、`--once`（`Worker.Work(ctx)` 最多一个；stdout 固定输出 `processed=<true|false> id=<ID或-> job=<Job或-> queue=<Queue或-> attempts=<N> outcome=<Outcome或-> err=<Err.Error()或->\n`，Work 的 error 非 nil 时命令返回 error；Processed=false 时仍返回 nil）、`--tries=N`（`MaxAttempts`，0 继承）、`--timeout=30s`、`--backoff=10s`、`--sleep=1s`；覆盖的数值必须 >0（0 继承），负数/非法 duration 返回用法错误；非 once 时调 `Worker.Run(ctx)` |
| `ScheduleRun(s *schedule.Schedule)` | `schedule:run` | 调 `s.Check()` 后 `s.Run(ctx)`，执行当前秒到期任务；错误原样返回 |
| `ScheduleWork(s *schedule.Schedule)` | `schedule:work` | 按整秒循环：对齐到每个整秒执行一次 `s.Run(ctx)`，直到 `ctx` 取消；单 tick 的任务/钩子错误记录日志后继续下一整秒（启动 `Check` 失败直接退出）；秒级任务的长驻运行器（多实例防重由 schedule 模块 Locker 负责），分钟级任务也可用外部 cron + `schedule:run` |

`HTTPServe` 让单二进制应用可以用 `./app serve` 或直接 `./app`（应用层把空参数映射为 `serve`）启动 HTTP，不再需要单独的 HTTP 入口二进制；`serve` 仍是普通命令，不改变 console 的解析规则。`RouteList` 只读 `routing.Engine` 元数据，不启动监听；`r.Build()` 的参数约束/冲突错误会原样作为命令错误返回（退出码 1）。`DBSeed` 的单独执行不自动跑依赖 seeder（与 database.md 一致）；`QueueWork` 的 `--queue` 列表顺序即优先级；`schedule:run` 的命令输出保持安静（执行日志由 schedule 模块写 logger，任务本身输出按 schedule 模块行为）；`schedule:work` 按整秒循环执行到期的 `schedule` 任务（单 tick 任务失败记录 error 日志并继续下一整秒，`Check` 失败或 `ctx` 取消退出），用于秒级任务或本地调试。

可选命令 `apidoc.Command(r *routing.Engine, opts apidoc.Options)` 提供 `docs:generate`，实现位于 `apidoc` 包而非 `console/commands`：`app.Options.Modules.APIDoc` 非 nil 的 `app` 装配会自动注册该命令（同一 `apidoc.Options` 定制信息），无需手动添加；非 `app` 装配或未启用 `Modules.APIDoc` 时由业务在 `app.Options.Commands` 或 `main` 中显式注册。执行时先调 `r.Build()`（失败原样返回），再用 `apidoc.MarshalJSON` 输出 OpenAPI 3.0.3 JSON：单文档经 `apidoc.Generate`；多文档（`Options.Docs` 非空）逐份生成，带 `--doc` 只输出该份。flags：`--out=path`（单文档或带 `--doc` 时为文件路径并自动创建父目录；多文档不带 `--doc` 时为目录，先全部生成后写 `<dir>/<slug>.json`，失败不产生部分文件；不传时默认 stdout）、`--doc=slug`（仅多文档，选择单份）、`--format=json`（仅支持 json，其他值报错）；nil 引擎报错。详见 [apidoc.md](apidoc.md)。

## 行为规则

### 注册

- 命令必须显式注册（`app.Register(...)` 或 `New` 后调用），不通过 `init` 自动注册、不反射发现；新增命令 = 新增一个 `.go` 文件 + 在 `commands.All()` 加一行；
- `Register` 先校验整批命令，有任何一个非法则一个都不加入：nil、空名、名字不符合 `[a-z][a-z0-9:_-]*`、名字与已注册命令重复、名字为内置保留字（`help`、`list`）都返回 error；`Description` 可为空；
- 驱动和命令都按名字小写精确匹配（不做大小写折叠）；
- 内置 `help`、`list` 以及全局 `-h`/`--help`/`--version`/`-version` 由 `Application` 处理；
- 命令实例通常由 `main` 注入依赖后注册；`Application` 不做并发执行保证（顺序调用 `Execute` 安全，但命令的 flag 字段会被本次解析重置；不要并发 `Execute` 同一个命令实例）。

### 解析

- `args` 为空、或第一个参数是 `-h`/`--help`/`-help`：打印应用帮助（命令列表），返回 nil（退出码 0）；
- `--version` / `-version`：打印 `<name> <version>`，返回 nil；
- `list`：打印帮助列表，返回 nil；
- `help [command]`：不带参数打印帮助列表；带一个命令名打印该命令的帮助；未知命令返回 `UsageError`；超过一个参数返回 `UsageError`；
- `<command> ...`：未知命令返回 `UsageError`（退出码 2），stderr 提示 `unknown command "x"` 并提示 `list`；
- 找到命令后创建独立 `flag.FlagSet`（`ContinueOnError`，输出丢弃）；若命令实现 `Flagged` 先调用 `Flags(fs)` 注册 flag，再 `fs.Parse(rest)`：
  - flag 必须写在位置参数之前（标准库 `flag` 行为：遇到第一个非 flag 参数停止解析）；
  - 解析失败：返回 `UsageError`（消息为解析错误，退出码 2，打印该命令用法）；
  - `-h` / `-help` / `--help` 未由命令自定义时：打印该命令用法，返回 nil（退出码 0）；
  - 解析成功后，`c.Args()` 为剩余位置参数（`fs.Args()`）；
- 帮助输出格式：应用帮助为 `Usage: <name> <command> [flags] [args]` + 按名字排序的 `Commands:` 列表；命令帮助为 `Usage: <name> <command> [flags] [args]` + 描述 + `Flags:`（`fs.PrintDefaults()`，命令未实现 `Flagged` 时显示 `无`）；所有命令默认可用 `-h`/`--help` 查看帮助（在 Flags 末尾提示）；
- 不提供默认命令：不带参数运行时打印帮助并退出 0，不执行任何命令。

### 执行与日志

- 执行前把命令名放进 logger：`logging.Into(ctx, logger.With("component", "console", "command", cmd.Name()))`，命令内用 `logging.From(ctx)` 写统一日志（console 不自己创建日志输出，复用传入 `*slog.Logger`）；
- 命令返回值决定退出码和输出（见上表）；`Execute` 返回原始 error（包装成 `UsageError` 时带命令名）；`Run` 负责向 stderr 打印一次错误（避免命令自己打印后又被 `Run` 重复打印：命令失败直接 `return err`，不要同时 `c.Errorf`）；
- 命令用 `c.Line` / `c.Linef` / `c.Table` 写 stdout，用 `c.Error` / `c.Errorf` 写 stderr；返回错误后 `Run` 统一写 stderr；
- 取消：`ctx` 被取消不强制杀进程；命令自行响应 `ctx.Done()` 并返回（通常 `return ctx.Err()`）；`Run` 看到 `errors.Is(err, context.Canceled)` 返回 130 且不再打印；`context.DeadlineExceeded` 按普通错误（退出码 1）；
- 不 recover panic：panic 直接暴露堆栈（由运行时输出）；需要自定义退出的命令返回 `Exitf`/`Exit`；
- `Table` 按 `utf8.RuneCountInString` 的 rune 数左对齐、列间两个空格，不做颜色，也不处理 CJK 等宽字符的终端显示宽度，仅用于简单文本表格。

## 文件布局

```text
console/
├── console.go  // Application、Command、Flagged、New/Register/SetIO/Execute/Run、内置 help/list/--version
├── context.go  // Context：Args/Arg/NArg、Stdin/Stdout/Stderr、Line/Linef/Error/Errorf/Table
├── errors.go   // ExitError/Exit/Exitf、UsageError/Usagef
└── *_test.go

console/commands/
├── serve.go     // HTTPServe
├── route.go     // RouteList
├── db.go        // DBMigrate、DBRollback、DBMigrateStatus、DBSeed
├── queue.go     // QueueWork
└── schedule.go  // ScheduleRun、ScheduleWork
```

示例：`examples/console/main.go`、`examples/console/commands/greet.go`、`examples/console/commands/commands.go`、`examples/console/.env.example`。

## 边界与不做

- 不做交互式提问/确认、选择菜单、进度条、ANSI 颜色/样式、Markdown 渲染（v1 纯文本；需要时命令自己用 `Stdout/Stdin` 做）；
- 不做命令自动发现、反射注册、全局命令注册表、依赖注入容器；命令依赖由 `main` 构造后传入；
- 不做 flag 简写别名、子命令嵌套（用 `模块:动作` 命名，如 `db:migrate:status`）、flag 自动从 env 读取、shell 自动补全；
- `serve` 命令只转发 `web.Server.Run`，不内建第二个 HTTP 服务器，也不处理端口/flags 以外的服务器配置（配置来自 `HTTP_*` 环境变量）；默认命令由应用层把空参数映射为 `serve`，console 自身仍不提供默认命令；
- console 不读取 `.env`、不创建 logger；由 `main` 先调用 `config.NewEnv` / `logging.New` 再构造 `Application`；
- `schedule:work` 自身只负责按整秒循环调用 `Schedule.Run`：单 tick 错误只记录日志并继续下一整秒，启动 `Check` 失败或 `ctx` 取消退出；不做独立去重（同一秒多实例防重由 `schedule` 模块的 `Locker` 抢占负责）；不提供 cron 安装/守护进程管理；
- 不给所有模块自动生成命令；`console/commands` 只提供上表所列命令，其他模块命令由业务按 `Command` 接口自行编写；
- 不提供 i18n、不解析 shell 引号（参数由操作系统传入，`os.Args` 原样使用）。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 注册校验 | `Register` 接受合法命令；nil、空名、非法名（大写/空格/非法字符）、重复名、保留名 `help`/`list` 返回 error 且整批不加入；`New` 默认 name/version/logger | `go test ./console -run TestRegister` |
| 帮助与列表 | 空参数、`-h`/`--help`、`help`、`list` 打印应用帮助（命令按名字排序，含说明）并返回 nil；`--version` 打印 `<name> <version>`；`help <cmd>` 打印命令帮助（含描述、flags 默认值）；未知命令/`help 不存在` 返回 `UsageError`（退出码 2）；未知命令不执行任何命令 | `go test ./console -run TestHelp` |
| Flag 与参数 | 实现 `Flagged` 的命令能解析 `-times 2 --upper`；未定义 flag 的 `-h/--help` 打印命令用法并退出 0；未知 flag/非法值返回 `UsageError`；flag 在位置参数之后不被解析（标准库行为，按位置参数传入）；`Args/Arg/NArg` 正确；重复 `Execute` 时 flag 重置默认值 | `go test ./console -run TestFlags` |
| 输出与错误 | `Line/Linef/Error/Errorf` 写对应流；`Table` 对齐且补空/忽略多余列；命令返回普通 error → `Run` 退出 1 并打印一次 `error: ...`；`ExitError` 退出码原样返回（`Err` 非空时打印）；`Usagef` 退出 2 并打印命令用法；`context.Canceled` 退出 130 不打印 | `go test ./console -run TestRun` |
| Context 与日志 | 命令 `ctx` 带 `component=console`、`command=<name>` logger；`logging.From(ctx)` 可用；`SetIO` 后所有输出/帮助/错误写到自定义 buffer；命令不调用 logger 时也能正常输出 | `go test ./console -run TestContext` |
| 自定义命令 | 示例 `greet`（`examples/console/commands/greet.go` 的目标用法）：默认名、`--times`、`--upper`、多余参数 `Usagef`、`--times 0` `Usagef`，输出与退出码正确 | `go test ./console -run TestCommandExample` |
| `console/commands` 数据库命令 | `DBMigrate`/`DBRollback`/`DBMigrateStatus` 调用 database 对应函数并输出状态表；`DBSeed` 无参数跑全部、带名字只跑匹配项、未知名字报错、多于一个参数 `Usagef` | `go test ./console/commands -run TestDB` |
| `console/commands` 队列/定时命令 | `QueueWork` flags 映射 `WorkerOptions`（`--queue`、`--tries`、`--timeout`、`--backoff`、`--sleep`），`--once` 调 `Work` 一次并输出结果；`ScheduleRun` 调 `Check`+`Run`；`ScheduleWork` 按整秒循环，单 tick 任务错误记录日志后继续下一整秒，`Check` 失败或 `ctx` 取消后退出 | `go test ./console/commands -run TestQueue`、`TestSchedule` |
| `console/commands` serve | `HTTPServe(srv)` 调 `srv.Run(ctx)`；`ctx` 取消后优雅停机返回 nil；`web.Server` 的监听/信号/停机行为已在 web 包测试覆盖 | `go test ./console/commands -run TestServe` |
| `console/commands` 输出格式 | DBMigrate 成功输出 `migrate: ok`；DBRollback `rollback: ok`；DBSeed 输出 `seed: ok (<N>)`；DBMigrateStatus 表头 `ID STATUS BATCH APPLIED_AT`，pending `pending - -`、applied 为 RFC3339；QueueWork --once 单行 `processed=... id=... job=... queue=... attempts=... outcome=... err=...`；RouteList 表头 `METHOD PATH NAME MIDDLEWARE`，ANY `*`、空值 `-`，过滤规则一致；Table 左对齐两空格分隔 | `go test ./console/commands -run "Test(DB|Queue|RouteList|Table)"` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 包名/子包 | `console` + `console/commands`；文档 `docs/console.md` |
| 命令模型 | `Command{Name, Description, Run}`；可选 `Flagged{Flags(*flag.FlagSet)}`；一个命令一个文件；`commands.All()` 显式列表 |
| 注册 | `Application.Register` 显式注册；不自动发现；保留名 `help`/`list`；名字 `[a-z][a-z0-9:_-]*` |
| flag | 标准库 `flag`；写在位置参数前；`-h`/`--help` 查看用法；不自定义简写 |
| 内置入口 | `help`、`list`、`--version`；无参数打印帮助退出 0；无默认命令 |
| 签名 | `New(name, version, logger)`；`Execute(ctx, args) error`；`Run(ctx, args) int` |
| 退出码 | 0 成功；1 普通错误；2 用法错误（未知命令/flag/Usagef）；130 仅当命令返回 error 满足 `errors.Is(err, context.Canceled)`（`Run` 不按 `ctx.Err()` 推断；`serve`/`queue:work`/`schedule:work` 收到 SIGINT/SIGTERM 后正常返回时退出 0）；`ExitError` 自定义 |
| 日志 | 复用传入 `*slog.Logger`，命令 `ctx` 里 `component=console`、`command=<name>`；命令内 `logging.From(ctx)` |
| 输出 | `Line/Linef/Error/Errorf/Table`；纯文本无颜色/交互/进度条 |
| 框架命令 | `console/commands` 提供 `serve`、`route:list`、`db:migrate`、`db:migrate:rollback`、`db:migrate:status`、`db:seed`、`queue:work`、`schedule:run`、`schedule:work`，按需注册 |
| serve | `HTTPServe(srv *web.Server)` 调 `srv.Run(ctx)`，无 flags；单二进制应用用 `serve` 作为默认命令 |
| 信号处理 | `main` 用 `signal.NotifyContext`；`Run` 把 `context.Canceled` 映射为 130 |
| 配置 | 无 `CONSOLE_*` env；name 来自 `config.AppFromEnv`，version 代码传入 |
