# scaffold 设计（新项目脚手架）

> 状态：已实现｜日期：2026-12-24
> 装配归属（T84–T86 已实现）：装配实现归框架 `app` 包；模板删除 `internal/application/{app,packages}.go`，只保留 `Options` 清单与业务扩展接口；完整版模板 = `examples/app` 的 19 个非测试文件 + `.gitignore`（共 20 个内嵌文件，生成 21 个文件）；`--mini` 为 4 个内嵌文件（生成 5 个文件）；完整版在 `Options.Modules` 显式启用 Database/Cache/Queue/Filesystem 并按 `.env.example` 配置 SQLite/database queue；mini 的 `Modules` 为零值，`App.DB/Redis/Cache/Queue/Filesystem` 均为 nil（详见 [app.md](app.md)「显式模块装配（Options.Modules）」）
> 已实现基线：T53–T55（最小模板 + console CLI）
> 已实现改版：默认完整版 + `--mini`（T68–T70，Q-11～Q-15 已确认；2026-12-23 按 T65–T67 cobra CLI 与 T71–T72 SQLite 默认栈重新评估后落地）
> CLI 改版已实现：cobra CLI（T65–T67，见 [make.md](make.md) 的 Q-07～Q-10）
> 实现：`cmd/gsf/`（CLI）与 `scaffold/`（生成器 + `_template/{app,mini}` 内嵌模板）；样板 `examples/scaffold/` 已在 T54 删除
> 关联文档：[app.md](app.md)、[console.md](console.md)、[build.md](build.md)
> 确认方式：基线按默认决策确认（Q-01～Q-06）；模板模式改版按默认值确认 Q-11～Q-15（A 方案、`--mini` 唯一开关、排在 cobra CLI 与认证 SQLite 改版之后）；框架 `app` 装配改版决策 Q-16～Q-18 已确认（T84–T86 已实现，模板与示例已切换）

## 一句话

新建项目通过 `gsf new <dir>` 从框架内置模板生成项目目录：`go install github.com/yekern/gin-simple-framework/cmd/gsf@latest` 安装后运行，或 `go run github.com/yekern/gin-simple-framework/cmd/gsf@latest new <dir>` 一次性运行；生成时重写 Go 模块路径与应用名、写入匹配框架版本的 `go.mod`。**不使用 `go get` 作为脚手架入口**——`go get` 只给已有模块加依赖，不能创建新模块或复制文件。

## 1. 背景与问题

- `examples/app` 是单二进制应用骨架（`cmd/app` + 框架 `app` 包装配 + 目录约定），新项目手工复制后要逐处改 import 路径、`APP_NAME`、`go.mod`、`go.sum`、`.gitignore`，容易漏改或带错版本。
- `go get` 无法初始化一个还不存在的项目：只写当前模块的 `go.mod`/`go.sum`，不创建目录和文件。
- 完整复制 `examples/app` 不能开箱运行：它在 `Options.Modules` 显式启用 Database/Cache/Queue/Filesystem，并通过 `.env.example` 提供 SQLite + memory cache + database queue + local filesystem 配置（Redis 可选）且手动接入 JWT 示例，缺 `.env`（或 `JWT_SECRET` 等最小配置）时 `go run ./cmd/app --help` 初始化失败；`.env.example` 即最小配置。
- 上线前检查：模板 `.env.example` 默认 `APP_ENV=local`、`APP_DEBUG=true` 便于本地调试；部署前把 `.env` 改为 `APP_ENV=production`、`APP_DEBUG=false`，关闭 gin 错误详情与 GORM SQL/Redis debug 输出（本地调试默认保留不改）。
- 新需求（已实现，T68–T70）：默认 `gsf new` 改为完整版（复制 `examples/app` 的非测试文件，直接获得迁移/填充/队列/认证等完整能力），只有显式 `--mini` 才生成最小可运行骨架；T65–T67（cobra CLI）与 T71–T72（SQLite 默认栈）先行落地，T68 双模板、T69 `new --mini`、T70 文档收尾均已完成。
- 配套认证改版（T71–T72 已完成，见 [auth.md](auth.md)）：`auth` 内置数据库 RefreshStore（表 `refresh_tokens`），`examples/app` 默认栈已切换为 SQLite + memory cache + database queue + local filesystem（Redis 可选、不默认启用）；完整版模板同步该默认栈，默认验收不需要 Redis/miniredis。
- 缓存数据库驱动（已完成，见 [cache.md](cache.md)）：`cache` 新增内置 `database` 驱动与 `cache_entries` 迁移辅助；`examples/app` 与完整版模板增加 `20261223_create_cache_entries.go` 默认迁移（T74 时完整版模板为 21 个非测试文件 / 22 个内嵌文件 / 生成 23 个文件；T84–T85 删除 `internal/application` 后见 §6.1），默认 `CACHE_DRIVER=memory` 不变。
- 框架装配改版（T84–T86 已完成）：装配实现移入框架 `app` 包，生成项目删除 `internal/application` 并只保留 `Options` 清单与业务扩展；完整版生成 21 个文件、`--mini` 生成 5 个文件；详见 [app.md](app.md)「装配：框架 `app` 包」与本文 Q-16～Q-18。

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
- 生成项目写入的框架版本与 CLI 版本一致（从 build info 取）；空版本、`(devel)` 或含 `+dirty` 的构建不写 `require`，交给 `go mod tidy` 解析。注意这只是过滤规则而非“本地构建一定不写版本”：从本地源码或分支/commit 以模块版本方式安装时可能得到 pseudo-version 并写入 `go.mod`；本地源码验证推荐 `--no-tidy` + 生成项目内本地 `replace`（见 §6.3），已发布模块则用 `go install github.com/yekern/gin-simple-framework/cmd/gsf@latest`。该版本策略暂不改动，留待后续版本评估。
- `gsf` CLI 约定：用法错误退出码 2、普通错误退出码 1；CLI 入口已改版为 cobra（仅 `cmd/gsf`，T65–T66），命令与错误契约见 [make.md](make.md)；`--mini` 开关由 T68（生成器 `Options.Mini`）与 T69（CLI `--mini`、按模式 next 输出与测试）实现。

## 3. 目标 / 非目标

**目标**

- 一条命令生成可编译的新项目：默认完整版（功能与 `examples/app` 一致），`--mini` 生成最小可运行骨架；
- 生成时完成模块路径、应用名、`go.mod`、`.gitignore` 的改写；
- 完整版可编译，运行前按 `.env.example` 准备 `.env`（默认 SQLite + memory cache + database queue + local filesystem，无需 Redis；示例路由手动接入 auth，需要 `JWT_SECRET`）；`--mini` 在无 `.env`、无 DB/Redis 环境变量时可运行；
- 命令可被 `go install`、`go run @latest` 或本地 `go run ./cmd/gsf` 运行，行为一致。

**非目标**

- 不做交互式问答向导、模板市场、远程模板下载、自定义模板目录、`--demo` 选项；模式只有默认完整版与 `--mini` 两种；
- 不做热重载、项目升级/模板同步工具；`gsf make` 代码生成见 [make.md](make.md)（不改变本脚手架模板）；
- 不自动 `git init` / `git commit`；
- 不把装配实现重新放回模板/生成项目（装配属于框架 `app` 包，生成项目只保留 `Options` 清单与业务扩展；不提供旧 `internal/application` 兼容 shim）。

## 4. 角色与权限

本地开发者使用；不涉及登录、权限码或租户。

## 5. 需求（已确认）

- **FR-01 安装与运行**：仓库提供 `cmd/gsf`；`go install github.com/yekern/gin-simple-framework/cmd/gsf@latest` 后运行 `gsf`；也支持 `go run github.com/yekern/gin-simple-framework/cmd/gsf@latest new ...`；同一实现。
- **FR-02 命令形态**：`gsf new [--module <path>] [--no-tidy] [--mini] <dir>`；默认生成完整版，只有 `--mini` 生成最小可运行骨架（唯一模式开关，不提供 `--full`）；缺目录或多于一个位置参数返回用法错误（退出码 2）；`--module` 为空时用目录 basename；`--no-tidy` 跳过 `go mod tidy`。
- **FR-03 目录安全**：目标目录不存在则创建；存在且为空可用；存在且非空或目标是文件时返回错误（非零），不覆盖任何已有文件。
- **FR-04 模板改写**：两套模板内模块前缀 `github.com/yekern/gin-simple-framework/examples/app` 替换为 `--module`；`.env.example` 的 `APP_NAME=my-app` 改为目录名；写入 `go.mod` 与 `.gitignore`；完整版模板与 `examples/app` 非测试文件同步（`.gitignore` 复用最小模板）。
- **FR-05 框架版本**：安装版 CLI 写入 `require github.com/yekern/gin-simple-framework <version>`（与 CLI 版本一致）；空版本、`(devel)` 或含 `+dirty` 的构建不写 `require`，交给 `go mod tidy` 解析；本地源码/分支构建可能写入 pseudo-version，使用 `--no-tidy` + 本地 `replace` 验证（见 §6.3）。
- **FR-06 依赖整理**：默认执行 `go mod tidy`；失败返回错误并保留已生成文件；`--no-tidy` 不执行。
- **FR-07 输出**：成功输出 `created <dir> (<n> files)`；完整版下一步为 `next: cd <dir> && cp .env.example .env && go run ./cmd/app`，`--mini` 下一步为 `next: cd <dir> && go run ./cmd/app`；错误由 `gsf` CLI 入口统一输出 `error: ...`，命令不重复打印（入口实现见 [make.md](make.md) 的 CLI 改版）。
- **FR-08 运行模式**：默认完整版可 `go build`，运行前需按 `.env.example` 准备 `.env`（默认 SQLite + `QUEUE_DRIVER=database` + memory cache + local filesystem + 数据库 `refresh_tokens`，不需要 Redis；示例路由手动接入 auth，`JWT_SECRET` 来自 `.env` 或等价环境变量）；`--mini` 在无 `.env`、无 DB/Redis 环境变量时 `go run ./cmd/app --help` 成功、`serve` 可响应 `GET /ping`。
- **FR-09 框架装配**：生成项目不含 `internal/application`；装配由框架 `app` 包提供，`cmd/app/main.go` 只填 `app.Options` 并调用 `app.Run`；路由注册签名为 `func(*routing.Engine, *app.App) error`；自定义扩展服务保存在 `Package` 实例上并经闭包注入 Routes/Commands（不往 `App` 加字段、不提供服务定位器；生成项目不再有可改的本地装配文件）。
- **FR-10 模板计数**：完整版生成 21 个文件（19 个共享非测试文件 + `.gitignore` + `go.mod`，20 个内嵌文件）；`--mini` 生成 5 个文件（4 个内嵌文件 + `go.mod`）；`scaffold` 模板同步测试、生成测试、E2E 与 `cmd/gsf new` 输出计数同步更新。

## 6. 设计

### 6.1 模板模式（已确认）

两套内嵌模板（`_` 前缀使 Go 工具忽略这些目录；`//go:embed all:_template/app all:_template/mini`）：

```text
_template/app/                      # 默认：完整版（来自 examples/app 非测试文件）
├── .env.example
├── .gitignore                      # 模板专用（examples/app 无此文件）
├── cmd/app/main.go                 # 填 app.Options → app.Run
├── internal/{handler,model,routes}/...  # user/CRUD、JWT、路由示例（routes 引用框架 app 包）
├── commands/{commands,user_count}.go
├── factories/user_factory.go
├── jobs/{jobs,send_welcome_email}.go
├── lang/{en,messages,zh_cn}.go
├── migrations/
│   ├── 20261222_create_users.go
│   ├── 20261222_create_refresh_tokens.go
│   ├── 20261222_create_queue_jobs.go
│   └── 20261223_create_cache_entries.go
└── seeders/{seeders,user_seeder}.go
_template/mini/                     # --mini：当前 4 个内嵌文件最小骨架（生成 5 文件）
├── .env.example
├── .gitignore
├── cmd/app/main.go                 # 填 app.Options → app.Run
└── internal/routes/routes.go       # Register(r, a *app.App)
```

- 完整版模板 = `examples/app` 的 19 个非测试文件（不含 `*_test.go`）+ `.gitignore`（共 20 个内嵌文件）；生成结果 21 个文件（含 `go.mod`）；`--mini` 为当前 4 个内嵌文件（最小骨架）+ 生成的 `go.mod` = 5 个文件。
- 完整版在 `Options.Modules` 中显式启用 Database/Cache/Queue/Filesystem（Redis 可选、不默认启用），认证使用数据库 `refresh_tokens`（`auth.NewDatabaseRefreshStore`）；`.env.example` 随模板生成但**不会自动创建 `.env`**，运行前需 `cp .env.example .env`（默认 SQLite + `QUEUE_DRIVER=database` + memory cache + local filesystem；不需要 Redis；示例路由需要 `JWT_SECRET`）；`go build` 不依赖外部服务，默认验收使用临时 SQLite + `JWT_SECRET` 完成迁移/填充/登录与 `refresh_tokens` 验证。模板不含 `internal/application`；可选模块由 `Options.Modules` 显式启用，未启用模块的 env 键不被读取。
- mini 模板 `Options.Modules` 保持零值：不校验/不打开/不连接外部服务，`JWT_*` 不读取；无 `.env`/Redis 时 `--help` 成功、`serve` 响应 `/ping`；`App.DB`/`Redis`/`Cache`/`Queue`/`Filesystem` 均为 nil。
- 两套模板的本地 import 均保留前缀 `github.com/yekern/gin-simple-framework/examples/app`，由生成器替换为模块路径；`.env.example` 的 `APP_NAME=my-app` 改为目录 basename（`AppName` 选项仍可显式覆盖）。
- `examples/app` 保留完整示例并作为完整版模板的同步源；`scaffold` 测试对完整版模板与 `examples/app` 的 19 个非测试文件做字节级一致性断言（`.gitignore` 单独校验）；`TestMakeGeneratedProject` 使用 `Mini: true` 生成最小布局，避免与完整版已有的 user 文件冲突。

### 6.2 生成器包 `scaffold`

```go
type Options struct {
	Dir              string // 目标目录；不存在或空目录
	Module           string // 模块路径；空 = 目录名
	AppName          string // .env.example 的 APP_NAME；空 = 目录名
	FrameworkVersion string // 写入 require 的版本；空 = 不写
	Tidy             bool   // 生成后执行 go mod tidy
	Mini             bool   // true 使用 _template/mini；默认 false = _template/app 完整版
}

type Result struct {
	Dir   string
	Files []string // 相对目标目录的生成文件列表
}

func Generate(ctx context.Context, opts Options) (*Result, error)
```

- `Mini == false`（默认）使用 `_template/app` 完整版；`Mini == true` 使用 `_template/mini` 最小骨架；
- 目标目录检查：不存在 → `MkdirAll`；存在是文件 → error；存在且非空 → error；空目录 → 直接写入；
- 默认模块路径与应用名取目标目录绝对路径的 basename（目标目录为 `.` 时取当前目录名）；
- 按 `fs.WalkDir` 顺序复制所选模板：目录 `0755`、文件 `0644`；所有文件内容做模块前缀替换；`.env.example` 做 `APP_NAME=my-app` → `APP_NAME=<AppName>`；
- `go.mod`：`module <Module>`、`go 1.27.3`；`FrameworkVersion != ""` 时追加 `require github.com/yekern/gin-simple-framework <FrameworkVersion>`；
- `Tidy == true` 时运行 `go mod tidy`（`cmd.Dir = 目标目录`），失败返回含输出摘要的错误，已生成文件保留；
- 生成失败中途错误直接返回（不清理半成品，目录非空可被用户检查；目标目录检查在写入前完成）；
- 不做 Go 模块路径合法性校验（由 `go mod tidy`/`go build` 报错）；
- 每次调用只读模板 `embed.FS`，可并发调用不同目录。

### 6.3 CLI `cmd/gsf`（已实现）

> 实现为 cobra 结构（T65–T66），命令细节见 [make.md](make.md) 的 CLI 设计；`--mini` 开关与按模式 next 输出已由 T68/T69 实现。

- `cmd/gsf/main.go`：`signal.NotifyContext(SIGINT, SIGTERM)` → cobra root `ExecuteContextC(ctx)`；设置 `Version`（输出 `gsf <version>`）与 `SilenceUsage`/`SilenceErrors`，由入口统一输出错误并映射退出码（用法 2 / 运行 1）；
- `cmd/gsf/new.go`：`new` 子命令，恰好 1 个位置参数；`--module`（string）、`--no-tidy`（bool）、`--mini`（bool，默认 false=完整版），pflag 允许 flag 写在位置参数前后；
  - 调用 `scaffold.Generate`；成功输出 `created %s (%d files)`；`next` 按模式输出：完整版 `next: cd <dir> && cp .env.example .env && go run ./cmd/app`，`--mini` `next: cd <dir> && go run ./cmd/app`；
  - 框架版本：`debug.ReadBuildInfo()` 的 `Main.Version`；为空、`(devel)` 或含 `+dirty` 时传空字符串；`--version` 用同一版本（`dev` 缺省）；过滤规则之外的值（包括本地源码/分支构建可能产生的 pseudo-version）会原样写入 `go.mod` 的 `require`；
  - 本地与发布安装验证路径：
    - 已发布模块：`go install github.com/yekern/gin-simple-framework/cmd/gsf@latest`，随后 `gsf new <dir>` 正常执行 `go mod tidy`，生成的 `go.mod` 指向对应发布版本；
    - 本地源码：先执行 `go run ./cmd/gsf new --no-tidy <dir>`（或本地构建的 `gsf new --no-tidy <dir>`），避免 `go mod tidy` 在加本地 `replace` 前拉取发布版本；在生成项目的 `go.mod` 中加入 `replace github.com/yekern/gin-simple-framework => /path/to/gin-simple-framework`：若尚未写框架 `require`（通常 `(devel)` 构建即如此），补一行 `require github.com/yekern/gin-simple-framework v0.0.0`；若已由分支/commit 形态安装写入 pseudo-version，则保留该 `require` 并加 `replace`；然后再执行 `go mod tidy`/`go build`；
- `cmd/gsf/make.go` / `cmd/gsf/make_migration.go`：`make` 父命令与 11 个生成器子命令，调用 `scaffold.Make`；`migration` 的 `--create`/`--table` 互斥；参数/flag 校验与错误分类见 [make.md](make.md) 的 CLI 设计；
- `cmd/gsf/build.go` 等：`gsf build` 编译与版本注入子命令；命令参数、产物命名与错误契约见 [build.md](build.md)。
- `cmd/gsf/errors.go`：`usageError` 与运行错误分类；`cmd/gsf/project.go`：向上查找 `go.mod`。

### 6.4 文件布局（CLI 改版后）

```text
cmd/gsf/
├── main.go
├── errors.go
├── project.go
├── new.go
├── make.go
├── make_migration.go
├── build.go
├── build_target.go
├── build_version.go
├── new_test.go
├── make_test.go
├── build_test.go
└── build_e2e_test.go
scaffold/
├── scaffold.go
├── scaffold_test.go
├── e2e_test.go
├── _template/app/...       # 完整版（来自 examples/app 非测试文件 + .gitignore，20 内嵌）
└── _template/mini/...      # --mini（当前 4 个内嵌最小文件）
```

生成器与模板已在 T53 迁入 `scaffold/scaffold.go` 与 `scaffold/_template/app`；样板 `main.go` 在 T54 提升为 `cmd/gsf/`，样板目录 `examples/scaffold/` 已删除。`make` 生成器的 `scaffold/make*.go` 拆分见 [make.md](make.md)。

## 7. 默认值（基线、模板模式与框架 `app` 装配改版均已确认）

| 项 | 默认 |
|---|---|
| 命令/二进制名 | `gsf` |
| 安装方式 | `go install github.com/yekern/gin-simple-framework/cmd/gsf@latest` 或 `go run ...@latest`；不用 `go get` |
| 默认模板 | 完整版 = `examples/app` 的 19 个非测试文件 + `.gitignore` + `go.mod`（21 个文件），含 user/auth、迁移（users/refresh_tokens/queue_jobs/cache_entries）、seeders、jobs、commands、lang；默认 SQLite + memory cache + database queue + local filesystem，无 Redis 默认依赖 |
| 模板模式 | 默认完整版；`--mini` 是唯一模式开关，生成 5 个文件（4 个内嵌文件 + `go.mod`）最小骨架（不配置 `DB_*`/`REDIS_*`/`QUEUE_*`，无外部依赖可运行） |
| 模板位置 | 脚手架包内 `scaffold/_template/app`（完整版，19 个非测试文件 + `.gitignore`，20 个内嵌文件）与 `scaffold/_template/mini`（最小版，4 个内嵌文件），`//go:embed all:_template/app all:_template/mini` 内嵌 |
| `examples/app` | 保留完整示例并作为完整版模板同步源；`examples/app` 的 19 个非测试文件与 `_template/app` 字节级一致 |
| 装配归属 | 框架 `app` 包（`github.com/yekern/gin-simple-framework/app`）；生成项目不含 `internal/application`，`cmd/app/main.go` 只填 `app.Options` 并调用 `app.Run`；`internal/routes` 签名 `*app.App`；自定义服务的 `Package` 实例经闭包注入 Routes/Commands |
| 完整版下一步 | `next: cd <dir> && cp .env.example .env && go run ./cmd/app`；不自动创建 `.env` |
| `--mini` 下一步 | `next: cd <dir> && go run ./cmd/app` |
| `--module` 缺省 | 目标目录 basename |
| `APP_NAME` | 目标目录 basename |
| 框架版本 | CLI build info 版本；空/`(devel)`/`+dirty` 不写 require，由 tidy 解析；本地源码/分支构建可能写入 pseudo-version，用 `--no-tidy` + 本地 `replace` 验证，发布版用 `go install ...@latest`（策略暂不改动） |
| `go mod tidy` | 默认执行；`--no-tidy` 跳过；失败保留文件 |
| 目录覆盖 | 目标目录不存在或为空才生成，不提供 `--force` |
| `docs/app.md` | 保留完整示例说明；脚手架指向本文件；完整版模板以 `examples/app` 的非测试文件为同步源 |

## 8. 验收

| 场景 | 预期 | 验证 |
|---|---|---|
| 生成成功 | 默认（`Mini=false`）生成完整版 21 个文件（`examples/app` 19 个非测试文件 + `.gitignore` + `go.mod`）；`Mini=true` 生成 5 个最小文件；生成项目不含 `internal/application`；Go 文件无旧模块前缀；`APP_NAME=<目录名>`；`go.mod` 含 module、go 1.27.3 与（传入版本时）framework require | `go test -count=1 -v ./scaffold -run '^(TestGenerate|TestTemplate)$'` |
| 模板同步 | `_template/app` 的 19 个共享文件与 `examples/app` 非测试文件字节一致；`.gitignore` 存在且忽略 `.env`/`storage/`；`_template/mini` 保持 4 个内嵌文件最小结构（无 `internal/application`） | `go test -count=1 -v ./scaffold -run '^TestTemplate$'` |
| 框架装配 | 生成项目 `cmd/app/main.go` 调用框架 `app.Run`；`routes.Register` 签名为 `*app.App`；`internal/application` 不存在；自定义扩展服务经 `Package` 实例 + 闭包注入 | `go test -count=1 -v ./app -run '^(TestOptionsWiring\|TestModulesAssembly\|TestAPIDocAssembly\|TestPackages\|TestCustomPackages\|TestClose\|TestLazyConnections\|TestConfigErrors)$'`；`go test -count=1 -v ./examples/app/...`；`go test -count=1 -v ./scaffold -run '^(TestGenerate\|TestTemplate\|TestGeneratedProject)$'`；`go test -count=1 -v ./cmd/gsf -run '^TestNewCommand$'` |
| 完整版生成与运行 | 生成默认完整版 → 本地 `replace` → `go mod tidy`、`go build ./cmd/app` 成功；按 `.env.example` 最小配置（临时 SQLite、`QUEUE_DRIVER=database`、`CACHE_DRIVER=memory`、local filesystem、`JWT_SECRET`，无 Redis）后 `./app --help` 列出 `db:migrate`/`db:migrate:rollback`/`db:migrate:status`/`db:seed`/`queue:work`/`user:count`，`./app db:migrate` 输出 `migrate: ok`，`./app db:migrate:status` 显示 `20261222_create_users`/`20261222_create_refresh_tokens`/`20261222_create_queue_jobs`/`20261223_create_cache_entries` applied，`./app db:seed` 输出 `seed: ok (1)`，`./app user:count` 为 `users: 11`；重复 `./app db:seed` 仍输出 `seed: ok (1)` 且 `./app user:count` 保持 `users: 11`（seeder 幂等）；`POST /api/v1/auth/login`（`demo@example.com`/`secret123`）返回 access+refresh 且 `refresh_tokens` 表有该 guard 的哈希记录、带 access 的 `GET /api/v1/me` 返回 Demo | `go test -count=1 -v ./scaffold -run '^TestGeneratedProject$'` |
| `--mini` 生成与运行 | `Generate{Options{Mini:true}}` 生成 5 个文件；无 `.env`/DB/Redis 时 `./app --help` 成功（仅核心命令）、`./app serve` 响应 `GET /ping` 并 SIGTERM 优雅退出 | `go test -count=1 -v ./scaffold -run '^TestGeneratedProject$'`（mini 子测试） |
| 目录安全与默认值 | 缺 dir/非空目录/文件目标报错且不写入；空目录可用；`--module` 缺省=目录名；tidy 失败保留文件 | `go test -count=1 -v ./scaffold -run '^TestGenerateErrors$'` |
| CLI 行为 | `gsf --help`/`gsf new --help` 正常（cobra 格式，含 `--mini`）；缺参/多参退出码 2；默认输出 `created <dir> (21 files)` 与完整版 next（含 `cp .env.example .env`）；`--mini` 输出 `created <dir> (5 files)` 与最小版 next；`--module`/`--no-tidy`/`--mini` flag 在位置参数前后均可；`--no-tidy` 生效；`--version` 输出 `gsf <version>`；错误 stderr 以 `error: ` 开头；`gsf list` 按未知命令退出 2（CLI 改版后）；`gsf make` 测试不变 | `go test -count=1 -v ./cmd/gsf -run '^(TestNewCommand|TestNewErrors|TestVersion)$'`；`go test -count=1 -v ./cmd/gsf` |
| 并发生成 | 并发调用不同目录互不干扰，`-race` 通过 | `go test -race -count=1 ./scaffold -run '^TestGenerate$'` |
| make 生成项目 | `TestMakeGeneratedProject` 显式使用 `Mini: true` 生成最小项目后再执行 22 条 `make` 生成并 `go build ./...` 通过；不因完整版已有 user 文件而冲突 | `go test -count=1 -v ./scaffold -run '^TestMakeGeneratedProject$'` |
| 构建与文档 | `go build ./cmd/gsf` 通过；`docs/app.md`、`docs/scaffold.md` 状态 `已实现`；`docs/README.md`、`docs/console.md`、`docs/auth.md`、`docs/tasks.md` 同步；`CHANGELOG.md`（1.12.0）记录生成项目移除 `internal/application`、改由框架 `app` 包装配（破坏性：生成项目 import 改为 `app` 包）与文件数变化（完整版 21、`--mini` 5）；T84–T86 验收同步 | T84–T86 验收命令（见 `tasks.md`），含 `app`/`examples/app`/`scaffold`/`cmd/gsf` 测试、示例与 CLI 构建、`go vet`、`gofmt` 与文档链接检查 |

## 9. 开发任务

任务拆分与状态见 [`tasks.md`](tasks.md)：T53（`scaffold` 生成器与最小模板）、T54（`cmd/gsf` CLI 并删除样板）、T55（生成项目 E2E、文档与收尾）；模板模式改版（T68–T70 已完成）：T68（双模板与 `Mini`）、T69（`gsf new --mini` 与输出/测试更新）、T70（文档与 1.8.0 收尾）；框架 `app` 装配改版（T84–T86 已完成）：T84（框架 `app` 包与 `examples/app` 切换）、T85（模板与脚手架/CLI 测试同步）、T86（文档与 1.12.0 收尾）。

### Q-11～Q-15（已确认，按默认值）

| ID | 默认决策 |
|---|---|
| Q-11 | 完整版模板 = `examples/app` 的非测试文件 + `.gitignore`；最小版移到 `_template/mini`；完整版模板由测试与 `examples/app` 字节同步（计数由 Q-18 更新为 19 个非测试文件） |
| Q-12 | 完整版不自动创建 `.env`；`next` 提示包含 `cp .env.example .env`；完整版默认 SQLite + memory cache + database queue + local filesystem + 数据库 `refresh_tokens`，不默认启用 Redis；`--mini` 无外部依赖 |
| Q-13 | 完整版 E2E 仅用临时 SQLite + `JWT_SECRET`（无 Redis/miniredis）覆盖 `--help`（含 `db:*`/`queue:work`/`user:count`）、`db:migrate`/`db:migrate:status`/连续两次幂等 `db:seed`（第二次后 `user:count` 保持 11；迁移含 users/refresh_tokens/queue_jobs/cache_entries）与登录/`refresh_tokens` 验证；mini E2E 覆盖无依赖 `--help`/`serve /ping`/SIGTERM |
| Q-14 | 现有 `TestMakeGeneratedProject` 改为 `Mini: true`（最小布局）后再执行 make 链；`gsf make` 生成器行为不变 |
| Q-15 | `auth` 增加数据库 RefreshStore（`refresh_tokens`，已确认）与迁移 helper；`examples/app` 改为此默认栈（已确认，T72），完整版模板跟随同步 |

### Q-16～Q-18（已确认，框架 `app` 装配改版）

| ID | 决策 |
|---|---|
| Q-16 | 装配归框架 `app` 包（`Options`/`App`/`New`/`Run`/`Close`/`OnClose`/`Package`/`CommandPackage` + 可选模块由 `Options.Modules` 显式启用）；生成项目删除 `internal/application`，不保留兼容 shim |
| Q-17 | 自定义扩展服务保存于 `Package` 实例，经闭包注入 `Routes`/`Commands`；`App` 字段由框架固定，不提供 `App` 扩展字段/服务定位器/DI 容器 |
| Q-18 | 脚手架计数：完整版 21 个生成文件（19 共享 + `.gitignore` + `go.mod`），`--mini` 5 个（4 内嵌 + `go.mod`）；`examples/app` 同步删除 `internal/application`，示例/模板/CLI/测试全部切到框架 `app` 包 |
