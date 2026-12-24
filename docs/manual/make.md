# make 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/make/`
> 设计文档：[docs/make.md](../make.md)｜[docs/scaffold.md](../scaffold.md)｜[docs/utils.md](../utils.md)

## 能做什么

- 用 `gsf make <kind> <Name>` 在已有项目根按约定生成单个 Go 文件，覆盖 11 种类型：`model`、`migration`、`repo`、`service`、`handler`、`job`、`task`、`command`、`factory`、`seeder`、`middleware`；
- 类型名支持子包路径（如 `admin/Role` → `internal/handler/admin/role.go`，`package admin`），自动生成 snake/camel 名称、GORM 默认表名与 import 别名；
- 迁移支持 `--create <table>`、`--table <table>` 与名字模式推导（建表/改表/空迁移）；
- **只创建新文件**：不修改任何既有文件、不覆盖已存在目标、没有 force 开关；需要手工注册的地方在 stdout 给出 `next:` 提示；
- 生成结果经 `go/format` 格式化，生成样板见 `examples/make/`（可整体编译）。

CLI 参数、生成器清单、命名与前置检查规则见 [docs/make.md](../make.md)，本页不重复维护完整契约。

## 运行前准备

- Go 1.27.3 及以上；无需外部服务。
- 在项目根或任意子目录运行（命令向上查找最近 `go.mod` 作为项目根）；示例目录 `examples/make/` 是已生成样板的集合，不在其中运行生成命令。
- 安装或本地运行 `gsf`：

```bash
go install github.com/yekern/gin-simple-framework/cmd/gsf@latest
# 或在仓库源码内：go run ./cmd/gsf make --help
```

## 快速开始

示例 `examples/make/` 对应下列生成结果，可整体编译验证：

```bash
cd examples/make
go build ./...
```

典型生成命令（在含 `go.mod` 的项目根运行）：

```text
gsf make model User
gsf make migration create_users
gsf make repo User
gsf make service User
gsf make handler admin/Role
gsf make job SendWelcomeEmail
gsf make task SendDigest
gsf make command user:cleanup
gsf make factory User
gsf make seeder User
gsf make middleware Auth
```

成功输出 `created <相对路径>`，需要注册时追加 `next: ...`；错误输出 `error: <消息>`（用法错误退出码 2，运行/生成错误退出码 1）。

## 功能：生成器清单

| 子命令 | 位置参数 | 生成文件 | 生成类型/入口 |
|---|---|---|---|
| `gsf make model` | `<Name>` | `internal/model/<snake>.go` | `model.User`（ID/CreatedAt/UpdatedAt/TableName） |
| `gsf make migration` | `<name>` | `migrations/<YYYYMMDD>_<snake>.go` | `database.Register` 的建表/改表/空迁移 |
| `gsf make repo` | `<Name>` | `internal/repo/<snake>.go` | `repo.UserRepo`（需先有 model） |
| `gsf make service` | `<Name>` | `internal/service/<snake>.go` | `service.UserService`（需先有 repo） |
| `gsf make handler` | `<Name>` | `internal/handler/<snake>.go` | `handler.UserHandler` + `Get`（需先有 service） |
| `gsf make job` | `<Name>` | `jobs/<snake>.go` | 队列作业（`Handle(ctx) error`） |
| `gsf make task` | `<Name>` | `tasks/<snake>.go` | `Register<Type>(s *schedule.Schedule)` |
| `gsf make command` | `<name>` 或 `<TypeName>` | `commands/<snake>.go` | `console.Command` |
| `gsf make factory` | `<Name>` | `factories/<snake>_factory.go` | `UserFactory` + `NewUserFactory()`（需先有 model） |
| `gsf make seeder` | `<Name>` | `seeders/<snake>_seeder.go` | `UserSeeder`（需先有 factory） |
| `gsf make middleware` | `<Name>` | `internal/middleware/<snake>.go` | 业务中间件 `func(c *web.Context)` |

示例 [`examples/make/internal/handler/user.go`](../../examples/make/internal/handler/user.go)、[`examples/make/internal/handler/admin/role.go`](../../examples/make/internal/handler/admin/role.go)、[`examples/make/migrations/20261223_create_users.go`](../../examples/make/migrations/20261223_create_users.go) 等展示了各生成物的最终形态与 import 约定。

## 功能：子包、命名与迁移推导

- 子包路径：`<subpath>/<Name>` 的最后一段是类型名，前面是子包目录；每段子包必须小写标识符且不能是关键字/`main`；`examples/make/internal/model/admin/role.go` 等演示 `admin` 子包链与显式 import 别名；
- 文件名统一用 `str.Snake`（`UserProfile` → `user_profile.go`），类型名用 `str.Camel`；`handler`/`service`/`repo`/`factory`/`seeder` 自动补后缀；`command` 最后一段含 `:`/`-`/`_` 时按小写原样作为命令名，否则用 kebab；
- 表名按 GORM 默认命名策略（`User` → `users`、`Category` → `categories`），`model.TableName()`、`handler` 注释与 `seeder.Name()` 使用同一结果；
- 迁移：
  - `--create posts` 或名字匹配 `create_posts[_table]` → 建表模板（`s.Create` + `t.ID()`/`t.Timestamps()`/表注释，`Down` 为 `DropTable`）；
  - `--table posts` 或名字匹配 `..._to_posts`/`..._from_...`/`..._in_...` → 改表模板（`s.Table`，Up/Down 给表名，列操作自行补）；
  - 推导不出表名 → 空迁移（`Up`/`Down` 返回 nil，仍登记）；
- `--create` 与 `--table` 互斥；flag 可写在位置参数前后；目标文件已存在则报错，不覆盖。

## 功能：CLI 形态与错误契约

`gsf` 基于 cobra，命令树为：

```text
gsf
├── new [--module path] [--no-tidy] [--mini] <dir>
├── make <kind> <Name> [flags]
└── build [--package path] [--os goos] [--arch goarch] [--target os/arch]... [-o path] [--version string]
```

- `gsf make --help` 列出 11 个生成器；根命令另有 `help` 与 `completion`；`gsf make <kind> --help` 查看单个生成器用法；
- 缺/多位置参数、未知子命令、未知 flag、`--create` 与 `--table` 冲突是用法错误（退出码 2，stderr 输出 `error: <消息>` 与对应命令 usage）；
- 找不到 `go.mod`、非法名字/子包、前置文件缺失、目标已存在是运行错误（退出码 1，只输出 `error: <消息>`，不打印 usage）；
- 前置文件在同一子包路径下检查：`repo` 需 model、`service` 需 repo、`handler` 需 service、`factory` 需 model、`seeder` 需 factory；缺失时会提示先执行的 `gsf make ...` 命令。

## 功能：生成后注册

生成器只创建文件，不会改动既有代码；按 `next:` 提示完成注册：

- `handler` 生成后在 `internal/routes/routes.go` 注册路由（如 `api.GET("/roles/:id", h.Get)`）；`examples/make` 展示子包 handler 形态；
- `job` 生成后加入 `jobs.All()`；`task` 在 `Options.Schedule` 中调用 `Register<Type>(s)`；`command` 加入 `commands.All()`；
- `migration` 文件在 `init()` 中自动 `database.Register`，只需确保对应迁移包已被空导入；
- `model`/`repo`/`service`/`handler`/`factory`/`seeder` 生成后可编译；`seeder` 的字段填充与唯一约束需按模型在 `Definition` 中补全。

## 常见问题

- **能在任何目录运行吗？** 命令从当前目录向上查找最近 `go.mod` 作为项目根；没有 `go.mod` 返回运行错误（退出码 1）。
- **会覆盖已有文件吗？** 不会；目标文件已存在直接报错，不提供 `--force`，也不修改其它既有文件。
- **`gsf make:model` 还能用吗？** 不能；旧扁平命令与 `gsf list` 已移除，使用 `gsf make model` / `gsf --help`。
- **前置文件缺失怎么办？** 按错误提示先生成依赖类型（如 `handler` 需要 `service`，`service` 需要 `repo`，`repo`/`factory` 需要 `model`，`seeder` 需要 `factory`），并在相同子包路径下。
- **支持哪些生成类型？** 只有表中 11 种；request/resource/test/event/listener 等不在范围内。
- **生成后为什么没有自动注册路由/命令？** 生成器不 patch 既有文件；按 stdout 的 `next:` 提示手工注册即可。
- **迁移日期是怎么来的？** 取当前本地日期的 `YYYYMMDD`；同一天同名迁移目标已存在会报错，可改名或调整日期。
- **示例 `examples/make/` 能运行吗？** 它是生成物样板集合（没有 `main`），进入 `examples/make` 后 `go build ./...` 即可验证可编译。

## 相关链接

- 设计文档：[docs/make.md](../make.md)、[docs/scaffold.md](../scaffold.md)、[docs/console.md](../console.md)、[docs/utils.md](../utils.md)
- 示例：[examples/make/](../../examples/make/)、[examples/make/internal/handler/user.go](../../examples/make/internal/handler/user.go)、[examples/make/internal/handler/admin/role.go](../../examples/make/internal/handler/admin/role.go)、[examples/make/migrations/20261223_create_users.go](../../examples/make/migrations/20261223_create_users.go)
- 手册：[用户开发者使用手册](README.md)、[console.md](console.md)、[app.md](app.md)
