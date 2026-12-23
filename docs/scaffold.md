# scaffold 设计（新项目脚手架）

> 状态：已实现｜日期：2026-12-23
> 实现：`cmd/gsf/`（CLI）与 `scaffold/`（生成器 + `_template/app` 内嵌模板）；样板 `examples/scaffold/` 已在 T54 删除
> CLI 改版：`cmd/gsf` 的 cobra 子命令改版评审中，见 [make.md](make.md)（T65–T67）
> 关联文档：[app.md](app.md)、[console.md](console.md)
> 确认方式：按默认决策确认（Q-01～Q-06 全部采用默认值）

## 一句话

新建项目通过 `gsf new <dir>` 从框架内置模板生成项目目录：`go install github.com/yekern/gin-simple-framework/cmd/gsf@latest` 安装后运行，或 `go run github.com/yekern/gin-simple-framework/cmd/gsf@latest new <dir>` 一次性运行；生成时重写 Go 模块路径与应用名、写入匹配框架版本的 `go.mod`。**不使用 `go get` 作为脚手架入口**——`go get` 只给已有模块加依赖，不能创建新模块或复制文件。

## 1. 背景与问题

- `examples/app` 是单二进制应用骨架（`cmd/app` + `internal/application` 装配 + 目录约定），新项目手工复制后要逐处改 import 路径、`APP_NAME`、`go.mod`、`go.sum`、`.gitignore`，容易漏改或带错版本。
- `go get` 无法初始化一个还不存在的项目：只写当前模块的 `go.mod`/`go.sum`，不创建目录和文件。
- 完整复制 `examples/app` 不能开箱运行：它启用全部 `Packages` 并手动接入 JWT 示例，缺 `.env`/`DB_DATABASE`/`JWT_SECRET` 或本机 Redis 时 `go run ./cmd/app --help` 初始化失败（样板已实测）。因此默认模板必须是最小可运行骨架。

## 2. 方案对比（已确认）

| 方案 | 做法 | 结论 |
|---|---|---|
| A. 脚手架 CLI（`go install`） | 仓库提供 `cmd/gsf`，安装后 `gsf new <dir>`；同一二进制也可 `go run ...@latest new <dir>` | **采用** |
| B. 用 `go get` 引入脚手架 | `go get github.com/yekern/gin-simple-framework/...` | 不采用：只加依赖，不创建项目文件 |
| C. `gonew` / 模板仓库 | 额外工具/网络依赖，只改模块路径，应用名/配置无法定制 | 不采用 |
| D. 手动复制 `examples/app` | `cp -r` 后手改路径 | 仅作兜底 |

要点：

- 模板用 `//go:embed` 编进 CLI 二进制；生成项目不依赖本机框架源码目录，除 `go mod tidy` 拉依赖外无需网络。
- 生成时统一改写模块路径与应用名；目标目录非空拒绝覆盖。
- 生成项目写入的框架版本与 CLI 版本一致（从 build info 取）；本地 `(devel)`/`+dirty` 构建不写版本，交给 `go mod tidy` 解析。
- `gsf` CLI 约定：用法错误退出码 2、普通错误退出码 1；CLI 入口改版（console → cobra，仅 `cmd/gsf`）见 [make.md](make.md)（评审中，待确认）。

## 3. 目标 / 非目标

**目标**

- 一条命令生成可编译、可直接启动的无外部依赖新项目；
- 生成时完成模块路径、应用名、`go.mod`、`.gitignore` 的改写；
- 默认模板在无 `.env`、无 MySQL/Redis 时可运行；
- 命令可被 `go install`、`go run @latest` 或本地 `go run ./cmd/gsf` 运行，行为一致。

**非目标**

- 不做交互式问答向导、模板市场、远程模板下载、多模板目录、`--demo` 选项；
- 不做热重载、项目升级/模板同步工具；`gsf make` 代码生成见 [make.md](make.md)（不改变本脚手架模板）；
- 不自动 `git init` / `git commit`；
- 不改框架运行库行为，不把 `internal/application` 移入框架包（它仍是新项目自己的骨架代码）。

## 4. 角色与权限

本地开发者使用；不涉及登录、权限码或租户。

## 5. 需求（已确认）

- **FR-01 安装与运行**：仓库提供 `cmd/gsf`；`go install github.com/yekern/gin-simple-framework/cmd/gsf@latest` 后运行 `gsf`；也支持 `go run github.com/yekern/gin-simple-framework/cmd/gsf@latest new ...`；同一实现。
- **FR-02 命令形态**：`gsf new [--module <path>] [--no-tidy] <dir>`；缺目录或多于一个位置参数返回用法错误（退出码 2）；`--module` 为空时用目录 basename；`--no-tidy` 跳过 `go mod tidy`。
- **FR-03 目录安全**：目标目录不存在则创建；存在且为空可用；存在且非空或目标是文件时返回错误（非零），不覆盖任何已有文件。
- **FR-04 模板改写**：模板内模块前缀 `github.com/yekern/gin-simple-framework/examples/app` 替换为 `--module`；`.env.example` 的 `APP_NAME=my-app` 改为目录名；写入 `go.mod` 与 `.gitignore`。
- **FR-05 框架版本**：安装版 CLI 写入 `require github.com/yekern/gin-simple-framework <version>`（与 CLI 版本一致）；`(devel)`/`+dirty` 构建不写 `require`，交给 `go mod tidy` 解析。
- **FR-06 依赖整理**：默认执行 `go mod tidy`；失败返回错误并保留已生成文件；`--no-tidy` 不执行。
- **FR-07 输出**：成功输出 `created <dir> (<n> files)` 与下一步命令 `cd <dir> && go run ./cmd/app`；错误由 `gsf` CLI 入口统一输出 `error: ...`，命令不重复打印（入口实现见 [make.md](make.md) 的 CLI 改版）。
- **FR-08 开箱可运行**：生成的项目无 `.env`、不启动 MySQL/Redis 时，`go run ./cmd/app --help` 成功、`serve` 可响应 `GET /ping`。

## 6. 设计

### 6.1 最小模板（已确认）

`scaffold/_template/app/`（`_` 前缀使 Go 工具忽略该目录；`//go:embed all:_template/app` 内嵌）：

```text
_template/app/
├── .env.example                 # APP_NAME/APP_ENV/APP_DEBUG，其余默认值
├── .gitignore                   # .env、storage/、SQLite、构建产物
├── cmd/app/main.go              # 单入口：Options{Version, Routes}，Packages 为空
├── internal/application/
│   ├── app.go                   # Options/Package/App/New/Run/Close（来自 examples/app）
│   └── packages.go              # 内置 Package：Database/Redis/Cache/Queue/Filesystem
└── internal/routes/routes.go    # Register + GET /ping → {"message":"pong"}
```

- 不含 `examples/app` 的 user/auth/JWT/migrations/seeders/jobs/factories/lang/commands 演示代码；
- 模板内本地包 import 保留前缀 `github.com/yekern/gin-simple-framework/examples/app`，由生成器替换；
- 新项目默认 `Packages` 为空：只读 `APP_*`/`LOG_*`/`HTTP_*`/`CORS_*`/`SCHEDULE_*`，不读 `DB_*`/`REDIS_*`/`JWT_*`、不连接外部服务；启用模块时在 `cmd/app/main.go` 的 `Packages` 加一行；
- `examples/app` 保留完整示例，不搬动；两者共享 `internal/application`，由 `scaffold/e2e_test.go` 的 `TestGeneratedProject` 断言模板 `internal/application/{app,packages}.go` 与 `examples/app/internal/application` 对应文件字节一致。

### 6.2 生成器包 `scaffold`

```go
type Options struct {
	Dir              string // 目标目录；不存在或空目录
	Module           string // 模块路径；空 = 目录名
	AppName          string // .env.example 的 APP_NAME；空 = 目录名
	FrameworkVersion string // 写入 require 的版本；空 = 不写
	Tidy             bool   // 生成后执行 go mod tidy
}

type Result struct {
	Dir   string
	Files []string // 相对目标目录的生成文件列表
}

func Generate(ctx context.Context, opts Options) (*Result, error)
```

- 目标目录检查：不存在 → `MkdirAll`；存在是文件 → error；存在且非空 → error；空目录 → 直接写入；
- 默认模块路径与应用名取目标目录绝对路径的 basename（目标目录为 `.` 时取当前目录名）；
- 按 `fs.WalkDir` 顺序复制模板：目录 `0755`、文件 `0644`；所有文件内容做模块前缀替换；`.env.example` 做 `APP_NAME=my-app` → `APP_NAME=<AppName>`；
- `go.mod`：`module <Module>`、`go 1.27.3`；`FrameworkVersion != ""` 时追加 `require github.com/yekern/gin-simple-framework <FrameworkVersion>`；
- `Tidy == true` 时运行 `go mod tidy`（`cmd.Dir = 目标目录`），失败返回含输出摘要的错误，已生成文件保留；
- 生成失败中途错误直接返回（不清理半成品，目录非空可被用户检查；目标目录检查在写入前完成）；
- 不做 Go 模块路径合法性校验（由 `go mod tidy`/`go build` 报错）；
- 每次调用只读模板 `embed.FS`，可并发调用不同目录。

### 6.3 CLI `cmd/gsf`（CLI 改版目标，评审中）

> 当前实现仍是 `console.Application` + `gsf new` / `gsf make:*`；T66 完成后替换为以下 cobra 结构，命令细节与待确认项见 [make.md](make.md)。

- `cmd/gsf/main.go`：`signal.NotifyContext(SIGINT, SIGTERM)` → cobra root `ExecuteContext(ctx)`；设置 `Version`（输出 `gsf <version>`）与 `SilenceUsage`/`SilenceErrors`，由入口统一输出错误并映射退出码（用法 2 / 运行 1）；
- `cmd/gsf/new.go`：`new` 子命令，恰好 1 个位置参数；`--module`（string）、`--no-tidy`（bool），pflag 允许 flag 写在位置参数前后；
  - 调用 `scaffold.Generate`；成功输出 `created %s (%d files)` 与 `next: cd %s && go run ./cmd/app`；
  - 框架版本：`debug.ReadBuildInfo()` 的 `Main.Version`；为空、`(devel)` 或含 `+dirty` 时传空字符串；`--version` 用同一版本（`dev` 缺省）；
- `cmd/gsf/make.go` / `cmd/gsf/make_migration.go`：`make` 父命令与 11 个生成器子命令，调用 `scaffold.Make`；`migration` 的 `--create`/`--table` 互斥；参数/flag 校验与错误分类见 [make.md](make.md) 的 CLI 设计；
- `cmd/gsf/errors.go`：`usageError` 与运行错误分类；`cmd/gsf/project.go`：向上查找 `go.mod`。

### 6.4 文件布局（CLI 改版后，计划）

```text
cmd/gsf/
├── main.go
├── errors.go
├── project.go
├── new.go
├── make.go
├── make_migration.go
├── new_test.go
└── make_test.go
scaffold/
├── scaffold.go
├── scaffold_test.go
├── e2e_test.go
└── _template/app/...
```

生成器与模板已在 T53 迁入 `scaffold/scaffold.go` 与 `scaffold/_template/app`；样板 `main.go` 在 T54 提升为 `cmd/gsf/`，样板目录 `examples/scaffold/` 已删除。`make` 生成器的 `scaffold/make*.go` 拆分见 [make.md](make.md)。

## 7. 默认值（已确认）

| 项 | 默认 |
|---|---|
| 命令/二进制名 | `gsf` |
| 安装方式 | `go install github.com/yekern/gin-simple-framework/cmd/gsf@latest` 或 `go run ...@latest`；不用 `go get` |
| 默认模板 | 最小可运行骨架（`cmd/app`、`internal/application`、`internal/routes` ping、`.env.example`、`.gitignore`、`go.mod`），`Packages` 为空 |
| 模板位置 | 脚手架包内 `scaffold/_template/app`，`//go:embed` 内嵌 |
| `--module` 缺省 | 目标目录 basename |
| `APP_NAME` | 目标目录 basename |
| 框架版本 | CLI build info 版本；`(devel)`/`+dirty` 不写 require，由 tidy 解析 |
| `go mod tidy` | 默认执行；`--no-tidy` 跳过；失败保留文件 |
| 目录覆盖 | 目标目录不存在或为空才生成，不提供 `--force` |
| `examples/app` | 保留完整示例；`docs/app.md` 的「不做项目生成器」改为指向本文件 |

## 8. 验收

| 场景 | 预期 | 验证 |
|---|---|---|
| 生成成功 | 临时目录生成 7 个文件（`.env.example`、`.gitignore`、`go.mod`、`cmd/app/main.go`、`internal/application/{app,packages}.go`、`internal/routes/routes.go`）；Go 文件无旧模块前缀；`APP_NAME=<目录名>`；`go.mod` 含 module、go 1.27.3 与（传入版本时）framework require | `go test -count=1 -v ./scaffold -run '^(TestGenerate|TestTemplate)$'` |
| 目录安全与默认值 | 缺 dir/非空目录/文件目标报错且不写入；空目录可用；`--module` 缺省=目录名；tidy 失败保留文件 | `go test -count=1 -v ./scaffold -run '^TestGenerateErrors$'` |
| CLI 行为 | `gsf --help`/`gsf new --help` 正常（cobra 格式）；缺参/多参退出码 2；成功输出 created 与 next；`--no-tidy` 生效；`--version` 输出 `gsf <version>`；错误 stderr 以 `error: ` 开头；`gsf list` 按未知命令退出 2（CLI 改版后） | `go test -count=1 -v ./cmd/gsf -run '^(TestNewCommand|TestNewErrors|TestVersion)$'` |
| 生成项目可编译运行 | 生成项目加本地 `replace` 后 `go mod tidy`、`go build ./cmd/app` 成功；`./app --help` 成功（无 `.env`/Redis 依赖）；`./app serve` 响应 `GET /ping` 并优雅退出 | `go test -count=1 -v ./scaffold -run '^TestGeneratedProject$'` |
| 并发生成 | 并发调用不同目录互不干扰，`-race` 通过 | `go test -race -count=1 ./scaffold -run '^TestGenerate$'` |
| 构建与文档 | `go build ./cmd/gsf` 通过；`docs/app.md` 边界更新、`docs/README.md`、`CHANGELOG.md`、本文档状态 `已实现` | T55 验收命令（见 `tasks.md`） |

## 9. 开发任务

任务拆分与状态见 [`tasks.md`](tasks.md)：T53（`scaffold` 生成器与最小模板）、T54（`cmd/gsf` CLI 并删除样板）、T55（生成项目 E2E、文档与收尾）。
