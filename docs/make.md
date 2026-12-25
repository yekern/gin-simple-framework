# make 设计（`gsf make` 代码生成）

> 状态：已实现｜日期：2026-12-23
> 变更范围：`gsf` CLI 迁至 cobra 并改为 `gsf make <kind>` 子命令；拆分 `cmd/gsf` 与 `scaffold/make.go`；生成器 API 与生成文件内容不变
> 用法示例：`examples/make/`（生成文件样板不变，含 `admin/role` 子包链）
> 实现位置：`cmd/gsf/`（CLI）、`scaffold/`（生成器 + 内嵌模板）
> 关联文档：[scaffold.md](scaffold.md)、[build.md](build.md)、[console.md](console.md)、[app.md](app.md)、[database.md](database.md)、[queue.md](queue.md)、[schedule.md](schedule.md)
> 确认方式：T60–T64 按默认决策确认（Q-01～Q-06）并已实现；本次 CLI 改版按默认决策确认（Q-07～Q-10）并已实现（T65–T67）

## 一句话

给 `gsf new` 建出的项目补一套**代码生成命令**：在项目根运行 `gsf make <kind> <Name>`，按项目现有约定把单个文件写到固定目录（`internal/model`、`internal/repo`、`internal/service`、`internal/handler`、`migrations/`、`jobs/`、`tasks/`、`commands/`、`factories/`、`seeders/`、`internal/middleware`），生成内容直接使用项目模块路径、框架 API 与文档约定。**`<Name>` 支持子包路径**（如 `admin/user` → `internal/handler/admin/user.go`，`package admin`）。**只创建新文件，不修改已有文件**；需要手工注册的地方在 stdout 输出 `next:` 提示。生成的样板见 `examples/make/`，可整体编译。

## 本次 CLI 改版（已确认）

### 背景

当前 `cmd/gsf/make.go` 把 11 个 `make:*` 命令的描述、参数校验、flag 解析、`runMake` 和项目根查找写在一个文件里；`scaffold/make.go`（455 行）把名字/子包解析、迁移模板推导、前置检查、模板渲染、import 拼接、`next` 提示、模块读取和文件写入都放在一个文件里。同时 `gsf` 使用框架自研 `console`，命令是扁平的 `make:*`，标准库 `flag` 要求 flag 写在位置参数前（`gsf make:migration create_users --table users` 会报多余参数）。

### 目标形态

- **cobra 只用于 `gsf` 工具二进制**（`cmd/gsf`）；框架 `console`（生成的应用和 `console/commands` 使用）保持不变，不把 cobra 引入业务运行时。
- CLI 改为子命令树：

  ```text
  gsf new [--module path] [--no-tidy] [--mini] <dir>
  gsf make <kind> <Name> [...flags]
  gsf build [--package path] [--os goos] [--arch goarch] [--target os/arch]... [-o path] [--version string]
  ```

  `<kind>` 为 `model`、`migration`、`repo`、`service`、`handler`、`job`、`task`、`command`、`factory`、`seeder`、`middleware`；`gsf make --help` 列出全部类型。
- 旧的扁平命令 `gsf make:model` / `gsf make:handler` 等**移除**，不保留别名（破坏性变更；文档、脚本与 `next` 提示一起迁移）。
- pflag 交由 cobra：flag 可写在位置参数前后（如 `gsf make migration add_featured_flag --table posts` 与 `--table posts add_featured_flag` 等价）。
- 参数与 flag 校验交给 cobra：缺少/多余位置参数、未知子命令、`--create` 与 `--table` 同时使用均为用法错误（退出码 2）；生成器错误（找不到 `go.mod`、前置文件缺失、目标已存在、非法名字）为运行错误（退出码 1）。
- 输出契约保持：成功输出 `created <相对路径>`，有下一步时追加 `next: <提示>`；错误输出 `error: <消息>` 到 stderr，命令不重复打印。
- 版本与帮助：`gsf --version` 输出 `gsf <版本>`；保留 cobra 默认帮助格式（`gsf --help`、`gsf help [command]`、`gsf make --help`、`gsf make handler --help`）；cobra 根命令自动提供 `help` 与 `completion <bash|zsh|fish|powershell>`（不生成业务代码）；`gsf list` 与单横线 `-version` 不再提供（原 `console` 特有）。
- 文件拆分：
  - `cmd/gsf`：root/错误映射、`project.go`、`new.go`、`make.go`（父命令 + 生成器子命令 + `runMake`）、`make_migration.go`（迁移 flag 与校验）。
  - `scaffold`：`make.go`（公共 API 与编排）、`make_target.go`（名字/子包/类型解析）、`make_migration.go`（迁移 ID/表名/模板推导）、`make_template.go`（模板数据与渲染）、`make_guide.go`（前置检查与 `next` 提示）、`make_file.go`（`go.mod` 读取与文件写入）。
- `scaffold.Make` 公共 API（`MakeOptions`/`MakeResult`/`MakeKind`/`Make`）与生成文件内容不变；`scaffold/make.go` 按职责拆分（T65）不改变任何行为与输出。前置检查错误中的命令提示从 `gsf make:model ...` 改为 `gsf make model ...`，与 CLI 改名在 T66 同步落地（同一任务内更新 `scaffold` 与 `cmd/gsf` 测试断言）。`examples/make/` 的 Go 样板不变。

### 确认问题（已确认）

| ID | 问题 | 决策 |
|---|---|---|
| Q-07 | 是否接受破坏性命令改名并移除旧 `make:*`（不保留别名）？ | 接受：改为 `gsf make <kind>`，旧命令移除 |
| Q-08 | `gsf list` 与 `-version` 兼容如何处理？ | `gsf list` 移除，改用 `gsf --help`/`gsf help`（含 cobra 内置 `completion`）；`--version` 保留并保持输出 `gsf <version>`，`-version` 移除；帮助采用 cobra 默认格式 |
| Q-09 | 错误输出与退出码契约？ | 保持：用法错误退出码 2（stderr 输出 `error: <消息>` + cobra usage），运行错误退出码 1（仅 `error: <消息>`，不打印 usage），帮助走 stdout 退出 0 |
| Q-10 | 依赖与框架边界？ | 只在 `cmd/gsf` 引入 `github.com/spf13/cobra`（及其间接依赖）；框架 `console` 不改；`scaffold` 不引入 cobra 类型 |

## 怎么用

```bash
# 在项目根（含 go.mod）或任意子目录运行；向上找最近 go.mod 作为项目根
gsf make model User
gsf make migration create_users
gsf make repo User
gsf make service User
gsf make handler User
gsf make job SendWelcomeEmail
gsf make task SendDigest
gsf make command user:cleanup
gsf make factory User
gsf make seeder User
gsf make middleware Auth

# 子包：最后一个 / 前是包目录，最后一段是类型名
gsf make model admin/Role
gsf make repo admin/Role
gsf make service admin/Role
gsf make handler admin/Role

# 迁移 flag 可放在位置参数前后
gsf make migration --create posts make_posts
gsf make migration add_featured_flag --table posts
```

典型输出：

```text
$ gsf make handler admin/Role
created internal/handler/admin/role.go
next: 在 internal/routes/routes.go 注册 h.Get（如 api.GET("/roles/:id", h.Get).Where("id", routing.Number)）

$ gsf make model User
created internal/model/user.go

$ gsf make --help
Available Commands:
  command      生成 console 命令（commands/）
  factory      生成模型工厂（factories/）
  handler      生成 HTTP 处理器（internal/handler/）
  job          生成队列作业（jobs/）
  middleware   生成业务中间件（internal/middleware/）
  migration    生成数据库迁移（migrations/）
  model        生成模型（internal/model/）
  repo         生成应用层数据访问（internal/repo/）
  seeder       生成数据填充器（seeders/）
  service      生成业务服务（internal/service/）
  task         生成定时任务（tasks/）
```

根命令另有 cobra 内置的 `help` 与 `completion` 子命令；`gsf make --help` 只列出上表 11 个生成器。

模型名与文件名的对应（`examples/make/` 就是这一组命令生成的输出样板，文件字节不变）：

| 命令 | 生成文件 | 生成类型 / 入口 |
|---|---|---|
| `gsf make model User` | `internal/model/user.go` | `model.User`（含 `ID`、`CreatedAt`、`UpdatedAt`、`TableName()`） |
| `gsf make migration create_users` | `migrations/20261223_create_users.go` | `migrations.CreateUsers`（`init()` 里 `database.Register`） |
| `gsf make repo User` | `internal/repo/user.go` | `repo.UserRepo` + `NewUserRepo(db *gorm.DB)` + `Get(ctx, id)` |
| `gsf make service User` | `internal/service/user.go` | `service.UserService` + `NewUserService(r *repo.UserRepo)` + `Get(ctx, id)` |
| `gsf make handler User` | `internal/handler/user.go` | `handler.UserHandler` + `NewUserHandler(svc)` + `Get(c *web.Context) (any, error)` |
| `gsf make job SendWelcomeEmail` | `jobs/send_welcome_email.go` | `jobs.SendWelcomeEmail`（`JobName()` + `Handle(ctx) error`） |
| `gsf make task SendDigest` | `tasks/send_digest.go` | `tasks.RegisterSendDigest(s *schedule.Schedule)` |
| `gsf make command user:cleanup` | `commands/user_cleanup.go` | `commands.UserCleanup`（`Name`/`Description`/`Run`） |
| `gsf make factory User` | `factories/user_factory.go` | `factories.UserFactory` + `NewUserFactory()` |
| `gsf make seeder User` | `seeders/user_seeder.go` | `seeders.UserSeeder`（`Name()="users"` + `Run` 用工厂建 10 条） |
| `gsf make middleware Auth` | `internal/middleware/auth.go` | `middleware.Auth(c *web.Context)` |
| `gsf make handler admin/Role` | `internal/handler/admin/role.go` | `package admin`，`admin.RoleHandler`（样板还含同子包的 model/repo/service） |

`examples/make/` 的 import 路径是 `github.com/yekern/gin-simple-framework/examples/make/...`；实际生成时替换为项目 `go.mod` 的模块路径，其余内容一致（`examples/make/internal/{model,repo,service,handler}/admin/role.go` 演示子包与 import 别名）。CLI 改版不改变这些样板文件。

## 生成器列表

| 子命令 | 位置参数 | flags | 前置文件（缺失则报错） |
|---|---|---|---|
| `gsf make model` | `<Name>` | 无 | 无 |
| `gsf make migration` | `<name>` | `--create <table>`、`--table <table>`（互斥） | 无 |
| `gsf make repo` | `<Name>` | 无 | `internal/model/<subpath>/<snake>.go` |
| `gsf make service` | `<Name>` | 无 | `internal/repo/<subpath>/<snake>.go` |
| `gsf make handler` | `<Name>` | 无 | `internal/service/<subpath>/<snake>.go` |
| `gsf make job` | `<Name>` | 无 | 无 |
| `gsf make task` | `<Name>` | 无 | 无 |
| `gsf make command` | `<name>` 或 `<TypeName>` | 无 | 无 |
| `gsf make factory` | `<Name>` | 无 | `internal/model/<subpath>/<snake>.go` |
| `gsf make seeder` | `<Name>` | 无 | `factories/<subpath>/<snake>_factory.go` |
| `gsf make middleware` | `<Name>` | 无 | 无 |

说明：

- `<Name>` 可以是 `User`，也可以是 `admin/user` / `admin/v1/user`：最后一段是名字，前面的段是子包目录；所有类型都支持子包（migration 写到 `migrations/<subpath>/<date>_<name>.go`，`next` 提示导入对应的 `_ "<module>/migrations/<subpath>"`）。
- 子包路径每段必须匹配 `^[a-z][a-z0-9_]*$`，且不能是 Go 关键字或 `main`；生成文件的 `package` 取子包最后一段（无子包时取根包名：`model`/`repo`/`service`/`handler`/`middleware`/`jobs`/`tasks`/`commands`/`factories`/`seeders`/`migrations`）。
- 跨子包引用使用**显式 import 别名**（子包名可能与 `model`/`repo`/`service`/`factories` 不同）：如 `gsf make repo admin/User` 写 `model "<module>/internal/model/admin"` 并在代码里用 `model.User`；根包时不加别名（路径末段本身就是 `model` 等包名）。
- 前置文件在**相同子包路径**下查找：`gsf make repo admin/Role` 需要 `internal/model/admin/role.go`；缺失时错误信息给出 `gsf make model admin/Role` 提示。
- `gsf make job` 是队列作业（`jobs/`，`Handle(ctx) error`）；`gsf make task` 是定时任务（`tasks/`，`schedule.Call`）。两者不混用。
- `gsf make repo` 生成的是**应用层**数据访问（`internal/repo`），不是框架包：`database` 包仍直接返回 `*gorm.DB`，复杂查询直接用 gorm（与 [database.md](database.md) 一致）。
- 生成的 `handler.Get` 解析 `:id`、调 `service.Get`，把 `gorm.ErrRecordNotFound` 映射为 `web.NewBizError(40400, "记录不存在")`，参数非法映射 `40000`；路由不自动注册，输出 `next:` 提示。
- 生成的 `factory.Definition` / `seeder.Run` 可直接编译；`seeder` 用工厂 `CreateMany(ctx, db, 10)`，模型字段填充与唯一约束由使用者在 `Definition` 里补全。

## 文件与命名规则

- 输入名去空白后用 `/` 拆成子包路径与最后一段名字；最后一段必须匹配 `^[A-Za-z][A-Za-z0-9_-]*$`（`gsf make command` 额外允许 `:`）。转换复用 `str.Snake`/`str.Camel`/`str.Kebab`（见 [utils.md](utils.md)）。
- 文件名用 `str.Snake`：`UserProfile` / `user_profile` → `user_profile.go`；生成 snake 以 `_test` 结尾时拒绝（会被 Go 当作测试文件），空名、非法字符、路径分隔符拒绝；子包段非法（空段、大写、关键字）拒绝。
- 类型名用 `str.Camel`；`handler`/`service`/`repo`/`factory`/`seeder` 自动补后缀（`User` 和 `UserHandler` 都生成 `UserHandler` + `internal/handler/user.go`；`UserService`→`UserService`，`UserFactory`→`UserFactory`，`UserSeeder`→`UserSeeder`）。
- 表名用 GORM 默认命名策略 `schema.NamingStrategy{}.TableName(typeName)`（`User`→`users`、`Category`→`categories`、`Person`→`people`），不自定义复数规则；`model.TableName()`、`handler.Get` 注释与 `seeder.Name()` 使用同一个结果。
- `gsf make command` 的命令名：最后一段含 `:`/`-`/`_` 时按小写原样使用（`user:cleanup` → 命令名 `user:cleanup`，类型 `UserCleanup`，文件 `commands/user_cleanup.go`）；不含分隔符（`UserCleanup`）时命令名取 `str.Kebab(type)`（`user-cleanup`）。生成的命令名必须满足 console 的 `[a-z][a-z0-9:_-]*`。
- `gsf make task` 的任务名用 snake（`SendDigest` → `send_digest`，满足 schedule 的 `[A-Za-z0-9._-]+`）；注册函数名 `Register<TypeName>`。
- 生成代码统一经过 `go/format`，写出的文件即 gofmt 结果。

## 迁移名与模板解析

- 文件与迁移 ID：`<YYYYMMDD>_<snake>`（本地日期，`Now` 可注入测试；与 [database.md](database.md) 的 `YYYYMMDD_描述` 一致），文件路径 `migrations/<subpath>/<id>.go`（无子包时 `migrations/<id>.go`），`init()` 调 `database.Register("<id>", <Type>{})`。
- 模板类型由名字决定（与 laravel-go `make:migration` 的推导一致）：
  - `--create <table>` 或名字匹配 `create_<table>[_table]` → 建表模板：`s.Create(table, ...)` 写 `t.ID()`、`t.Timestamps()`、`t.Comment("<table>")`，`Down` 为 `s.DropTable(table)`；
  - `--table <table>` 或名字匹配 `..._to_<table>[_table]` / `..._from_...` / `..._in_...` → 改表模板：`s.Table(table, func(t *database.Table) {})`（Up 与 Down 同样给出表名，列操作由使用者补）；
  - 推导不出表名时 → 空迁移：`Up`/`Down` 均 `return nil`（数据迁移等），仍可通过 `database.Register` 登记。
- `--create` 与 `--table` 同时给出返回用法错误（退出码 2）；表名经 `str.Snake` 归一，必须匹配 `^[a-z][a-z0-9_]*$`。
- 目标文件已存在（同日同名迁移）返回错误，不覆盖。

## 生成器 API（`scaffold`）

```go
type MakeKind string

const (
	MakeModel      MakeKind = "model"
	MakeMigration  MakeKind = "migration"
	MakeRepo       MakeKind = "repo"
	MakeService    MakeKind = "service"
	MakeHandler    MakeKind = "handler"
	MakeJob        MakeKind = "job"
	MakeTask       MakeKind = "task"
	MakeCommand    MakeKind = "command"
	MakeFactory    MakeKind = "factory"
	MakeSeeder     MakeKind = "seeder"
	MakeMiddleware MakeKind = "middleware"
)

type MakeOptions struct {
	Dir    string    // 项目根目录（必须含 go.mod）；为空用当前目录
	Kind   MakeKind
	Name   string    // 类型名或 <subpath>/<Name>
	Create string    // gsf make migration --create
	Table  string    // gsf make migration --table
	Now    time.Time // 零值用 time.Now；迁移日期取 Now 的本地日期
}

type MakeResult struct {
	Path string // 相对项目根目录的生成文件路径（/ 分隔）
	Next string // 可选 next 提示；空表示无需手工注册
}

func Make(opts MakeOptions) (*MakeResult, error)
```

- 生成器内部用 `scaffold/_template/make/<kind>.go.tmpl`（迁移用 `migration_{create,alter,empty}.go.tmpl`）渲染，模板按 kind 选定；不依赖外部命令，可在测试中并发生成不同目录（与 `scaffold.Generate` 同风格）。
- `Make` 返回的错误是普通 error（目录/名字/子包/前置/已存在）；用法级错误（参数个数、`--create`/`--table` 冲突）由 `cmd/gsf` 产生，不进入 `scaffold`。
- `scaffold` 不依赖 cobra；CLI 迁移只改变调用方式与错误提示，不改变生成文件字节。

## CLI 设计（`cmd/gsf`，cobra）

### 命令树

```text
gsf
├── new [--module path] [--no-tidy] [--mini] <dir>
├── make
│   ├── model <Name>
│   ├── migration [--create table|--table table] <name>
│   ├── repo <Name>
│   ├── service <Name>
│   ├── handler <Name>
│   ├── job <Name>
│   ├── task <Name>
│   ├── command <name|TypeName>
│   ├── factory <Name>
│   ├── seeder <Name>
│   └── middleware <Name>
└── build [--package path] [--os goos] [--arch goarch] [--target os/arch]... [-o path] [--version string]  # 见 build.md
```

- root 命令设置 `Version` 并自定义版本模板为 `gsf <version>`；设置 `SilenceUsage`/`SilenceErrors`，由入口统一输出与映射退出码。
- `new` 子命令：`Args` 恰好 1 个位置参数；`--module`、`--no-tidy` 不变，新增 `--mini`（默认 false=完整版，透传 `scaffold.Options.Mini`）；成功输出保持 `created <dir> (<n> files)` + 按模式输出 next：完整版 `next: cd <dir> && cp .env.example .env && go run ./cmd/app`，`--mini` `next: cd <dir> && go run ./cmd/app`。
- `make` 父命令：`RunE` 打印子命令帮助（`gsf make` / `gsf make --help` 退出 0）；`Args` 拒绝多余位置参数并返回未知生成类型的用法错误（退出码 2）。
- 每个生成器子命令：`Use: "<kind> <Name>"`、`Short` 描述、`Args` 恰好 1 个位置参数；`RunE` 调用共享 `runMake`。
- `migration` 子命令：`--create`、`--table`（pflag，允许写在位置参数前后）；二者互斥在命令参数校验中检查（用法错误退出码 2）。
- 项目根：仍从当前目录向上找最近 `go.mod`；找不到返回运行错误（退出码 1）；路径相对项目根展示。
- 输出：成功两行 `created <相对路径>` + 可选 `next: <提示>`；`Next` 规则与旧版一致（见「边界与失败」）。
- 帮助：使用 cobra 默认帮助格式（`Usage:`/`Available Commands:`/`Flags:`）；`gsf --help`、`gsf help`、`gsf make --help`、`gsf make handler --help` 输出到 stdout 并退出 0；根命令同时提供 cobra 内置 `completion <bash|zsh|fish|powershell>`（不生成业务代码）。
- 兼容边界：`gsf make:model` 等旧命令与 `gsf list` 不再注册，调用时按未知命令处理（用法错误退出码 2）；`-version` 不再支持，使用 `--version`。
- 错误分类实现（类型化分类，不做字符串匹配）：
  - 各命令 `RunE` 返回的错误统一包装为 `runError` → 运行错误（退出码 1，只输出 `error: <消息>`，不打印 usage；`ctx` 取消按运行错误处理）。
  - 自定义 `Args` 与 migration 命令 `PreRunE` 互斥校验返回 `usageError` → 用法错误（退出码 2）。
  - cobra 自身返回的其余错误（未知命令/子命令、未知 flag、flag 解析失败）不是 `runError` → 统一归为用法错误（退出码 2）。
  - 帮助与 `--version` 返回 nil → 退出码 0；`errors.go` 按上述类型映射输出与退出码。
- usage 输出：根命令设置 `SilenceUsage`/`SilenceErrors`，入口统一输出 `error: <消息>` 到 stderr；用法错误额外输出**出错命令**的 `UsageString()`（`usageError` 携带命令/用法，或失败后按 `root.Find(args)` 回退到根命令 usage），子命令缺参时不得打印根命令 usage。
- CLI 测试：每次执行构造新的 root command tree，不跨用例复用 command 实例或 flag 状态。
- 中文提示：位置参数校验使用自定义 `Args` 函数返回 `用法: ...`（不使用 `cobra.ExactArgs` 的英文默认消息）；`--create`/`--table` 互斥在 migration 命令的 `PreRunE` 显式检查并返回 `--create 与 --table 不能同时使用`（不依赖 cobra 互斥标记的英文消息）。

### 错误与退出码

| 情况 | 输出 | 退出码 |
|---|---|---|
| 帮助（`--help` / `help`） | 帮助文本到 stdout | 0 |
| `--version` | `gsf <version>` 到 stdout | 0 |
| 用法错误（缺/多位置参数、未知命令/子命令、未知 flag、`--create` 与 `--table` 冲突） | stderr：`error: <消息>`，随后输出对应命令的 usage（cobra `UsageString()`） | 2 |
| 运行错误（找不到 `go.mod`、名字/子包非法、前置文件缺失、目标已存在、生成器其他错误） | stderr：`error: <消息>`（不打印 usage） | 1 |
| 成功 | stdout：`created <路径>` + 可选 `next: <提示>` | 0 |

用法错误消息保留中文提示（例如 `用法: gsf make model <Name>`、`用法: gsf new [--module path] [--no-tidy] [--mini] <dir>`）；`--create` 与 `--table` 同时使用时提示 `--create 与 --table 不能同时使用`。`Args`/flag 解析错误统一归为用法错误；`RunE` 内生成器返回的错误归为运行错误。用法错误同时输出出错命令的 usage；运行错误不输出 usage；`gsf make` 无参数与 `gsf make --help` 均输出子命令帮助并退出 0。

### 依赖边界

- `cmd/gsf` 使用 `github.com/spf13/cobra`；框架 `console` 包、生成的应用模板和 `console/commands` 均不引入 cobra。
- `scaffold` 不依赖 cobra；`scaffold.Make` 可被测试或其他调用方直接使用。

## 文件布局（CLI 改版后）

```text
cmd/gsf/
├── main.go             # cobra root、Execute、版本/IO、退出码映射
├── errors.go           # usageError 类型与错误分类（用法错误 vs 运行错误）
├── project.go          # findProjectRoot
├── new.go              # gsf new 子命令
├── make.go             # gsf make 父命令、生成器子命令注册、runMake
├── make_migration.go   # gsf make migration 的 --create/--table 与互斥校验
├── build.go            # gsf build 子命令（详见 build.md）
├── build_target.go
├── build_version.go
├── new_test.go
├── make_test.go
├── build_test.go
└── build_e2e_test.go
scaffold/
├── scaffold.go         # gsf new 项目生成（不改）
├── make.go             # Make 编排、MakeKind、MakeOptions/MakeResult
├── make_target.go      # parseMakeTarget、suffixInfo、pkgName、名字/子包校验
├── make_migration.go   # migrationSpec 与名字模式推导
├── make_template.go    # makeTemplateData、renderMake、joinImport/importLine
├── make_guide.go       # checkPrerequisites、nextHint、subImportNote
├── make_file.go        # readModulePath、writeNewFile
├── make_test.go        # 各 kind 生成内容、子包、前置检查、命名/迁移规则、已存在/非法名/并发
├── make_examples_test.go # 生成输出与 examples/make 字节一致
├── make_e2e_test.go    # 生成项目 + 全部 make 生成后 go build ./...
└── _template/make/
    ├── model.go.tmpl
    ├── migration_create.go.tmpl
    ├── migration_alter.go.tmpl
    ├── migration_empty.go.tmpl
    ├── repo.go.tmpl
    ├── service.go.tmpl
    ├── handler.go.tmpl
    ├── job.go.tmpl
    ├── task.go.tmpl
    ├── command.go.tmpl
    ├── factory.go.tmpl
    ├── seeder.go.tmpl
    └── middleware.go.tmpl
examples/make/
├── internal/model/user.go
├── internal/model/admin/role.go
├── internal/repo/user.go
├── internal/repo/admin/role.go
├── internal/service/user.go
├── internal/service/admin/role.go
├── internal/handler/user.go
├── internal/handler/admin/role.go
├── internal/middleware/auth.go
├── migrations/20261223_create_users.go
├── jobs/send_welcome_email.go
├── tasks/send_digest.go
├── commands/user_cleanup.go
├── factories/user_factory.go
└── seeders/user_seeder.go
```

## 边界与失败

- 只写一个新文件；绝不改写已有文件（包括 `jobs.All()`、`commands.All()`、`routes.go`、`main.go`）。写文件用 `O_CREATE|O_EXCL`，检查与写入之间不覆盖已有文件。
- `Make` 不执行 `go build`/`go mod tidy`，不联网、不启动子进程。
- 生成器不校验 Go 模块路径合法性、不扫描整个项目、不做 AST 分析、不自动发现已有类型；前置检查仅按上表的固定文件路径做 `os.Stat`（存在即可，内容不解析）。
- 模板是骨架：路由/业务字段/列定义由使用者填写；生成的 `handler.Get` 直接返回 model 值，需要响应 DTO 时自行改。
- `seeder` 依赖 `factory`、`factory` 依赖 `model`；缺前置按上表报错并提示先运行的 `gsf make <kind>` 命令，不自动补生成。
- 名字大小写不折叠到已有文件：`User` 与 `user` 归一为同一文件 `user.go`，第二次生成返回已存在错误。
- 默认完整版脚手架（`gsf new`，A 方案）已包含 `user` 示例（model/handler/factory/seeder/job/migration）；`make` 只创建新文件、不覆盖，使用同名时返回已存在错误。需要生成自己的用户层时请换名或先移除示例文件；`gsf new --mini` 无这些示例文件。
- 子包只在生成的文件自身目录内生效；不自动创建或修改父包的 `All()`/路由注册。
- `next` 规则：
  - handler：提示在 `internal/routes/routes.go` 注册；
  - job：提示把 `<pkg>.<Name>{}` 加入 `jobs.All()` 并在 `cmd/app/main.go` 传 `Jobs: jobs.All()`（子包附 `（import "<path>"）`）；
  - task：提示在 `registerSchedule` 中调用 `<pkg>.Register<Name>(s)`（子包附 import）；
  - command：提示把 `&<pkg>.<Name>{}` 加入 `commands.All()` 并传 `Commands`（子包附 import）；
  - seeder：提示把 `<pkg>.<Name>{}` 加入 `seeders.All()`（子包附 import）；
  - migration：提示确保 `cmd/app/main.go` 空导入 `_ "<module>/migrations[/<subpath>]"`；
  - middleware：提示用 `web.WrapMiddleware(<pkg>.<Name>)` 挂载；
  - model/repo/service/factory：无 `next`。

## 边界与不做

- 不做交互式问答、覆盖确认、`--force`/`--dry-run`、自定义模板目录、远程模板。
- 不生成 `request`/`resource`/`test`/`event`/`listener`/`controller`（别名）等本框架没有对应概念或本版不覆盖的类型；`controller` 就是 `handler`。
- 不生成 CRUD 全套方法（只生成 `Get` 一个示例方法），不做路由/DI/项目文件自动改写。
- 不改 `scaffold.Generate`（`gsf new` 的最小模板保持不变）；新项目的业务文件用 `gsf make <kind>` 逐步添加。
- 不把 cobra 用于框架 `console` 或业务应用；不改生成器模板与生成文件格式。
- 不保留 `gsf make:*`、`gsf list`、`-version` 兼容别名。

## 验收

| 场景 | 预期 | 验证 |
|---|---|---|
| 生成器（行为保持） | `scaffold` 拆分后 `scaffold.Make` API、错误提示与生成内容均不变；各 kind、子包、前置检查、命名/文件安全、示例字节一致与生成项目 E2E 均通过（提示改为 `gsf make model Order` 在 T66 与 CLI 同步验证） | `go test -count=1 -v ./scaffold -run '^TestMake'`；`go test -race -count=1 ./scaffold -run '^TestMakeNames$'`；`go vet ./scaffold` |
| CLI 命令树 | `gsf --help` 列出 `new`/`make`/`build`；`gsf make` 与 `gsf make --help` 列出 11 个子命令并退出 0；`gsf make model User`、`gsf make handler admin/user`、`gsf make migration create_users`、`gsf make migration add_featured_flag --table posts` 均生成正确文件；`gsf completion bash` 成功；`gsf make:model`、`gsf list` 按未知命令退出 2；`-version` 退出 2；`--version` 精确输出 `gsf <version>` | `go test -count=1 -v ./cmd/gsf` |
| CLI 参数与错误 | 缺/多位置参数、未知子命令、未知 flag、`--create` 与 `--table` 冲突退出 2 且 stderr 含 `error: ` 与**出错命令**的 usage（冲突含中文提示；子命令缺参打印子命令 usage 而非根命令）；找不到 `go.mod`、前置缺失、目标已存在退出 1 且只含 `error: ` 无 usage；成功输出 `created ...` + 可选 `next:`；前置缺失提示 `gsf make model Order`；`gsf new` 成功输出、退出码与 `error:` 前缀保持，帮助与 usage 文本改为 cobra 格式；每次测试构造新的 root command tree | `go test -count=1 -v ./cmd/gsf -run '^(TestMake|TestNew|TestVersion)'`；`go test -count=1 -v ./scaffold -run '^TestMake'` |
| 示例与构建 | `examples/make/` 样板不变且字节一致；`gsf` 可构建；`examples/make` 可构建 | `go test -count=1 -v ./scaffold -run '^TestMakeExamples$'`；`go build -o /dev/null ./cmd/gsf`；`go build -o /dev/null ./examples/make/...` |
| 静态与文档 | `go vet ./scaffold ./cmd/gsf`、`gofmt` 无输出；文档相对链接可达；文档状态/任务状态与代码一致；`docs/make.md` 全文无未确认状态残留；CHANGELOG 记录 1.7.0（含破坏性命令改名、移除命令与 cobra 依赖说明） | `go vet ./scaffold ./cmd/gsf`；`test -z "$(gofmt -l .)"`；`! grep -nE '评[审]中|待[确]认' docs/make.md`；§6 文档链接检查 |

## 决策记录

### 已确认（T60–T64，已实现）

按默认决策确认（Q-01～Q-06 全部采用默认值）；追加确认：`<Name>` 支持子包路径 `<subpath>/<Name>`（如 `admin/user`），规则见「文件与命名规则」。

| ID | 决策 |
|---|---|
| Q-01 | 原形态：每类一个 `make:<kind>` 扁平命令；**本次改版后由 Q-07 取代** |
| Q-02 | 生成器集合为 11 类；`job` 为队列作业（`jobs/`），`task` 为定时任务（`tasks/`）；不做 request/resource/test/event/listener |
| Q-03 | 只创建新文件，不修改已有文件；目标已存在报错，无 `--force`；成功输出 `created <path>` + 可选 `next:`；migration 用 `init()` 自动注册；项目根从当前目录向上找 `go.mod` |
| Q-04 | 分层链 `model → repo → service → handler`、`model → factory → seeder`；缺前置报错并提示先运行的命令，不自动补生成；前置文件在相同子包路径下查找 |
| Q-05 | 文件 `str.Snake`，类型 `str.Camel`+后缀，表名取 GORM `NamingStrategy.TableName`；command 有分隔符时沿用、无分隔符时 kebab；task 名 snake；子包路径段为小写包名，生成文件 `package` 取子包最后一段，跨子包引用使用显式 import 别名 |
| Q-06 | 迁移文件名/ID `<YYYYMMDD>_<snake>`（本地日期，`Now` 可注入）；`create_*` 建表、`*_to/from/in_*` 改表、`--create`/`--table` 显式指定、推导不出为空迁移；`--create` 与 `--table` 互斥；子包迁移写 `migrations/<subpath>/` |

### 本次已确认（Q-07～Q-10，已实现）

| ID | 决策 |
|---|---|
| Q-07 | CLI 改为子命令 `gsf make <kind> <Name>`；移除旧 `make:*` 命令，不保留别名 |
| Q-08 | 移除 `gsf list` 与单横线 `-version`；改用 `gsf --help`/`gsf help`（含 cobra 内置 `completion`）与 `--version`；帮助采用 cobra 默认格式；`--version` 输出保持 `gsf <version>` |
| Q-09 | 用法错误退出码 2（stderr：`error: <消息>` + cobra usage）；运行错误退出码 1（仅 `error: <消息>`）；帮助 stdout 退出 0 |
| Q-10 | cobra 仅用于 `cmd/gsf`（`github.com/spf13/cobra` 及间接依赖）；框架 `console`、生成应用与 `scaffold` 不引入 cobra |
