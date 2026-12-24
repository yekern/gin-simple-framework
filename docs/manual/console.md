# console 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/console/`
> 设计文档：[docs/console.md](../console.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `console.New(...)` 创建 `Application`，显式注册命令（一个命令一个 `.go` 文件，实现 `Command` 接口）；
- 命令可选实现 `Flagged` 定义标准库 flag，通过 `Console.Context` 读取位置参数、输入输出并 `Line`/`Table` 写结果；
- 内置 `help`/`list`/`--version` 与统一退出码映射：普通错误 1、用法错误 2、取消 130、`Exit`/`Exitf` 自定义；
- `console/commands` 子包提供框架自带命令（`serve`、`route:list`、`db:*`、`queue:work`、`schedule:run`、`schedule:work`）；
- 单二进制应用骨架由框架 `app` 包按 `Options.Modules` 固定/条件注册这些命令与业务命令。

`console` 没有专用环境变量；应用名取 `APP_NAME`，版本由代码传入，日志复用 `logging.New` 创建的 logger。完整接口、退出码与帮助格式见 [docs/console.md](../console.md)。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 最小 `.env` 见 [`examples/console/.env.example`](../../examples/console/.env.example)（仅 `APP_NAME`；其余走默认日志配置）。

```bash
cd examples/console
cp .env.example .env
```

## 快速开始

```bash
cd examples/console
cp .env.example .env
go run . list
# 预期 Commands 列出 greet、help、list

go run . greet Alice
# 预期首行: Hello, Alice!

go run . greet --times 2 --upper tom
# 预期两行: HELLO, TOM!

rm .env
```

预期输出摘要（命令日志由 `logging` 输出到 console）：

```text
Usage: gin-simple-framework <command> [flags] [args]

Commands:
  greet  打印问候语：greet [--times N] [--upper] [name]
  help   显示命令列表或某个命令帮助
  list   列出全部命令

Run 'gin-simple-framework help <command>' for details.

Hello, Alice!
time=... level=INFO msg=greet component=console command=greet name=Alice times=1
```

## 功能：命令定义与注册

示例 [`examples/console/commands/greet.go`](../../examples/console/commands/greet.go) 是一个完整命令：

```go
type Greet struct {
	times int
	upper bool
}

func (c *Greet) Name() string { return "greet" }

func (c *Greet) Description() string {
	return "打印问候语：greet [--times N] [--upper] [name]"
}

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
	for range c.times {
		cmd.Line(msg)
	}
	logging.From(ctx).Info("greet", "name", name, "times", c.times)
	return nil
}
```

在 `commands.All()` 中登记命令类型，并在 `main` 显式注册：

```go
func All() []console.Command {
	return []console.Command{&Greet{}}
}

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

- 命令名必须匹配 `[a-z][a-z0-9:_-]*`，不能为空、不能重复、不能是保留字 `help`/`list`；`Register` 先校验整批，任一非法则一个都不加入；
- 不通过 `init` 自动注册、不反射发现；新增命令 = 新文件 + `commands.All()` 加一行（带依赖的命令在 `main` 构造后加入）；
- 命令内用 `logging.From(ctx)` 写日志，logger 自动带 `component=console` 与 `command=<name>`。

## 功能：参数、flag 与退出码

- 实现 `Flagged` 时在 `Run` 前解析本命令的 flag；flag 需写在位置参数之前（标准库 `flag` 行为）；
- `cmd.Args()`/`cmd.NArg()`/`cmd.Arg(i)` 获取剩余位置参数；`cmd.Stdin()/Stdout()/Stderr()` 访问 IO；`cmd.Line`/`Linef`/`Table` 写 stdout，`cmd.Error`/`Errorf` 写 stderr；
- 用法错误用 `console.Usagef(...)`（或返回 `*console.UsageError`）：`Run` 打印 `error: ...` 与命令用法，退出码 2；普通错误退出码 1，只打印 `error: <err>`；命令失败直接 `return err`，不要同时 `c.Errorf`，避免重复打印；
- `console.Exit(code)` / `console.Exitf(code, ...)` 以指定退出码退出（后者带错误信息）；`ctx` 取消且命令返回可被 `errors.Is(err, context.Canceled)` 识别的错误时退出码 130 且不打印；
- 内置：无参数或 `-h`/`--help` 打印帮助并退出 0；`--version` 输出 `<name> <version>`；`list` 打印命令列表；`help [command]` 查看命令帮助；未知命令退出 2；
- `Table(headers, rows)` 做简单左对齐输出（列间两个空格，无边框/颜色），适合命令结果展示；`Run` 不 recover panic。

## 功能：框架自带命令

`console/commands` 子包按需注册（`console` 包不自动注册任何框架命令；单二进制应用由框架 `app` 注册核心命令并按 `Options.Modules` 追加）：

| 构造函数 | 命令名 | 说明 |
|---|---|---|
| `consolecommands.HTTPServe(srv)` | `serve` | 启动 HTTP 服务并优雅停机 |
| `consolecommands.RouteList(engine)` | `route:list` | 输出路由表，支持 `--path`/`--name`/`--method` |
| `consolecommands.DBMigrate` / `DBRollback` / `DBMigrateStatus` / `DBSeed` | `db:migrate`、`db:migrate:rollback`、`db:migrate:status`、`db:seed [name]` | 迁移与填充 |
| `consolecommands.QueueWork(q, ...)` | `queue:work` | 队列 Worker；`--queue`、`--once`、`--tries`、`--timeout`、`--backoff`、`--sleep` |
| `consolecommands.ScheduleRun` / `ScheduleWork` | `schedule:run`、`schedule:work` | 当前分钟到期任务 / 本地循环 |

示例 [`examples/console/main.go`](../../examples/console/main.go) 的注释列出了手动注册这些命令的调用方式；单二进制应用 [`examples/app/`](../../examples/app/) 通过 `app.Options` 自动完成这些注册（`serve`/`route:list`/`schedule:run`/`schedule:work` 始终注册；`db:*`/`queue:work`/`docs:generate` 随模块启用注册）。完整命令行为见 [docs/console.md](../console.md)。

## 常见问题

- **为什么新加的命令没出现在 `list` 里？** 命令必须显式 `app.Register`；把类型加入 `commands.All()` 或直接在 `main` 注册。
- **需要 `CONSOLE_*` 配置吗？** 不需要；`console` 无专属环境变量，应用名取 `APP_NAME`，版本由代码传入，日志配置沿用 `logging`。
- **flag 写在名字后面为什么没生效？** 标准库 `flag` 在第一个位置参数处停止解析；请写成 `app greet --times 2 tom`。
- **命令返回错误后为什么输出两次？** `Run` 会统一打印一次 `error: ...`；命令内不要同时 `c.Errorf` 再返回 error。
- **命令 panic 会被捕获吗？** 不会；`console` 不做 recover，需要自定义退出时可使用 `Exit`/`Exitf` 或由上层处理。
- **单二进制应用里命令从哪来？** 框架 `app` 包统一注册核心命令、按 `Options.Modules` 条件注册内置命令，再注册 `Options.Commands(a)` 返回的业务命令；`console` 示例演示的是独立使用 `console.Application` 的方式。
- **`Table` 会处理宽字符对齐/颜色吗？** 不会；它只做简单左对齐，复杂输出请自行格式化到 stdout。

## 相关链接

- 设计文档：[docs/console.md](../console.md)、[docs/app.md](../app.md)、[docs/logging.md](../logging.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/console/](../../examples/console/)、[examples/console/main.go](../../examples/console/main.go)、[examples/console/commands/greet.go](../../examples/console/commands/greet.go)、[examples/console/.env.example](../../examples/console/.env.example)
- 手册：[用户开发者使用手册](README.md)、[app.md](app.md)
