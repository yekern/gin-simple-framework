# 快速开始 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/app/`、`examples/config/`
> 设计文档：[docs/scaffold.md](../scaffold.md)｜[docs/build.md](../build.md)｜[docs/app.md](../app.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 安装 `gsf` 命令行工具，创建完整版或最小版（`--mini`）项目；
- 用一条命令编译应用、交叉编译并在构建时注入版本号；
- 按统一约定运行 `examples/` 下的示例并判断是否成功；
- 用同一个二进制承载 HTTP 服务、队列 Worker、定时任务与数据库/业务命令。

## 运行前准备

- Go **1.27.3** 及以上；无需 CGO；默认配置不依赖 Redis、MySQL、PostgreSQL 等外部服务。
- 运行示例时进入示例目录，不要把仓库根目录当成工作目录：

```bash
cd examples/config
cp .env.example .env
go run .
rm .env
```

- 有 `.env.example` 的示例都按上面方式准备临时 `.env`；没有 `.env.example` 的示例直接在该目录运行。示例路径见 [`examples/config/`](../../examples/config/) 与 [`examples/app/`](../../examples/app/)。

## 快速开始

### 1. 安装或直接运行 `gsf`

```bash
go install github.com/yekern/gin-simple-framework/cmd/gsf@latest
```

也可以不安装，一次性从模块运行：

```bash
go run github.com/yekern/gin-simple-framework/cmd/gsf@latest new my-app
```

在本仓库源码内开发时，可以用 `go run ./cmd/gsf ...` 验证；本地源码生成项目的依赖接入方式见 [docs/scaffold.md](../scaffold.md)「本地与发布安装验证路径」。

### 2. 创建并启动新项目

```bash
gsf new my-app
cd my-app
cp .env.example .env
go run ./cmd/app
```

只需要最小可运行骨架时加 `--mini`：

```bash
gsf new --mini my-app
cd my-app
go run ./cmd/app
```

`gsf new` 的完整参数与生成文件计数见 [docs/scaffold.md](../scaffold.md)，生成的完整项目入口见 [`examples/app/cmd/app/main.go`](../../examples/app/cmd/app/main.go) 与 [docs/app.md](../app.md)。

### 3. 编译与注入版本

在项目根目录（或任意子目录）执行：

```bash
gsf build
gsf build --os linux --arch amd64
gsf build --target linux/amd64 --target windows/amd64
gsf build --version v1.2.3 -o dist/myapp
```

默认产物落在项目根的 `build/`，输出示例：

```text
build darwin/arm64: go build -ldflags "-X main.version=<版本>" -o build/myapp ./cmd/app
built build/myapp
```

产物运行 `--version` 可见注入后的版本。参数与产物命名规则见 [docs/build.md](../build.md)。

### 4. 运行仓库示例

以配置示例为例：

```bash
cd examples/config
cp .env.example .env
go run .
rm .env
```

预期看到 `配置已加载` 且退出码为 0。其他示例按 [手册总入口](README.md) 进入对应模块页；外部服务依赖与替代路径在各自页面标明。

## 功能：安装 gsf CLI

`gsf` 是基于 cobra 的项目工具，包含 `new`、`make`、`build` 三个子命令，另有 Cobra 自带的 `completion`/`help`。用法错误退出码为 2，运行错误退出码为 1，帮助与成功退出码为 0。

`gsf --help` 的主要输出：

```text
Available Commands:
  build       编译应用（纯 Go，支持版本注入与多目标）
  completion  Generate the autocompletion script for the specified shell
  help        Help about any command
  make        按项目约定生成单个文件
  new         从内置模板创建新项目
```

## 功能：创建新项目（gsf new）

命令形态：`gsf new [--module path] [--no-tidy] [--mini] <dir>`。

- 默认生成完整版项目（SQLite + memory cache + database queue + local filesystem，含 user/auth 示例、迁移、seeder、job、command 与语言文件）；`--mini` 生成最小可运行骨架。
- `--module` 缺省用目录名作为 Go 模块路径；`--no-tidy` 跳过生成后的 `go mod tidy`。
- 目标目录不存在或为空才写入；已存在且非空会报错，不覆盖已有文件。
- 成功输出 `created <dir> (<n> files)`，并给出下一步命令；完整版下一步包含 `cp .env.example .env`，`--mini` 不需要 `.env` 即可运行。

关键入口来自 [`examples/app/cmd/app/main.go`](../../examples/app/cmd/app/main.go)：`main.go` 只填写 `app.Options` 并调用 `app.Run`，模块装配由框架 `app` 包完成。

```go
os.Exit(app.Run(ctx, os.Args[1:], app.Options{
	Version:  version,
	Messages: lang.Messages(),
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
}))
```

## 功能：编译与版本注入（gsf build）

`gsf build` 固定设置 `CGO_ENABLED=0`，默认编译 `./cmd/app`；`--package` 可更换入口包，`--os`/`--arch` 指定单目标，`--target os/arch` 可重复指定多目标，`-o` 指定单目标输出路径，`--version` 注入应用版本（未指定时取 `git describe --tags --always --dirty`，失败回退 `dev`）。

完整版与最小版模板的入口都用可注入的 `var version`：

```go
var version = "1.0.0"

func main() {
	// ...
	os.Exit(app.Run(ctx, os.Args[1:], app.Options{Version: version, /* ... */}))
}
```

直接 `go build ./cmd/app` 不注入时保留源码默认版本；`gsf build --version v1.2.3` 注入后 `./myapp --version` 输出 `myapp v1.2.3`。详见 [docs/build.md](../build.md)。

## 功能：运行示例

示例统一约定：

1. 进入示例目录（`cd examples/<module>`）；
2. 有 `.env.example` 时先 `cp .env.example .env`，用后删除临时文件；
3. 运行 `go run .`（或示例页面给出的具体命令）；
4. 同时检查预期输出存在且没有异常 `level=ERROR`，不要只看退出码。

`examples/config/` 的最小验证：

```bash
cd examples/config
cp .env.example .env
go run .
rm .env
```

预期输出包含 `msg=配置已加载`，字段含 `name`、`env`、`debug`、`timezone`、`locale`、`fallback_locale`、`rate_limit`、`shutdown_timeout`、`cache_ttl`、`tags`。

## 功能：单二进制角色

同一份二进制与同一份 `.env`，通过子命令选择进程角色：

| 角色 | 命令 | 说明 |
|---|---|---|
| HTTP 服务 | `./myapp` 或 `./myapp serve` | 不带参数默认启动 HTTP 服务，收到 `SIGINT`/`SIGTERM` 优雅停机 |
| 队列 Worker | `./myapp queue:work --queue=high,default` | 支持 `--once`、`--tries`、`--timeout`、`--backoff`、`--sleep` |
| 定时任务（分钟级） | `./myapp schedule:run` | 由 crontab 每分钟第 0 秒启动一次进程 |
| 定时任务（秒级/本地） | `./myapp schedule:work` | 按整秒循环；秒级任务的长驻运行器，也可本地开发使用 |
| 数据库迁移 | `./myapp db:migrate`、`db:migrate:rollback`、`db:migrate:status` | 发布步骤执行，不随 HTTP 自动执行 |
| 数据填充 | `./myapp db:seed`、`./myapp db:seed users` | 按注册顺序或指定名称执行 |
| 业务命令 | `./myapp user:count` | `Options.Commands` 注册的自定义命令 |
| 路由列表 | `./myapp route:list` | 可选 `--path`/`--name`/`--method` |
| 帮助 / 版本 | `./myapp list`、`./myapp help db:seed`、`./myapp --version` | 由 `console` 提供 |

完整版示例在 [`examples/app/`](../../examples/app/)：默认启用 Database/Cache/Queue/Filesystem（SQLite + memory cache + database queue + local filesystem），不依赖 Redis；JWT 认证由业务路由手动构造注入，不在框架装配内。更多装配选项见 [docs/app.md](../app.md)。

## 常见问题

- **为什么 `go run ./examples/config` 行为不对？** 示例按当前目录读取 `.env` 与相对路径；必须进入示例目录运行，并按约定复制临时 `.env`。
- **`gsf new` 报目录非空？** 生成器不覆盖已有文件，也不提供 `--force`；换一个不存在或空目录。
- **本地源码用 `gsf new` 后 `go mod tidy` 失败？** 本地未发布版本需要按 [docs/scaffold.md](../scaffold.md) 用 `--no-tidy` 并在生成项目 `go.mod` 加本地 `replace`，再加入依赖。
- **完整版和 `--mini` 有什么区别？** 完整版带数据库/缓存/队列/文件系统示例与迁移、认证示例；`--mini` 只保留最小入口与路由，不配置外部模块。
- **`gsf --version` 与 `gsf build --version` 一样吗？** 不一样：前者输出 `gsf` 工具自身版本，后者是编译时注入应用的版本。
- **示例退出码为 0 就成功了吗？** 不是。示例在配置/启动失败时常记录 `level=ERROR` 后返回；必须检查预期输出且无异常 `level=ERROR`。

## 相关链接

- 设计文档：[docs/scaffold.md](../scaffold.md)、[docs/build.md](../build.md)、[docs/app.md](../app.md)、[docs/console.md](../console.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/app/](../../examples/app/)、[examples/config/](../../examples/config/)
- 手册：[用户开发者使用手册](README.md)
