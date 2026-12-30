# Gin Simple Framework

**Go Web / 应用框架**：把 gin、GORM、go-redis 等组件包装成项目自己的统一门面，**一个二进制文件同时承载 HTTP 服务、命令行、队列 Worker 和定时任务**。

[![Go Version](https://img.shields.io/badge/Go-1.27.3%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![Module](https://img.shields.io/badge/module-github.com%2Fyekern%2Fgin--simple--framework-blue)](go.mod)

> `gin-simple-framework` 是独立 Go module `github.com/yekern/gin-simple-framework`。业务项目通过 `gsf new` 生成，只 `import` 框架库，不复制框架代码。

## 目录

- [特性概览](#特性概览)
- [环境要求](#环境要求)
- [安装](#安装)
- [快速开始](#快速开始)
- [生成项目结构](#生成项目结构)
- [构建与部署](#构建与部署)
- [配置说明](#配置说明)
- [CLI 命令](#cli-命令)
- [文档地图](#文档地图)
- [开源组件与许可证](#开源组件与许可证)
- [框架仓库验证](#框架仓库验证)
- [许可证](#许可证)

## 特性概览

| 领域 | 能力 |
|---|---|
| 应用装配 | `app.Options` + `app.Run` 单一组合；核心模块始终装配，可选模块由 `Options.Modules` 显式启用；单二进制角色切换与优雅退出 |
| HTTP 与 API | gin 增强 Context、统一 `{code,msg,data}` 封套、请求校验、中间件、CORS、路由分组、命名路由、参数约束、Resource、`Without` 中间件排除；OpenAPI 3.0.3、Scalar UI 与 `docs:generate` |
| 鉴权与安全 | 可选 JWT Guard（短效 Access Token + 不透明 Refresh Token，哈希存储、原子消费；Memory/Database/Redis RefreshStore）、资源级授权 `policy`（`Policy`/`Gate`/`Before`/`Require`）、签名/加密 Cookie、服务端 Session、CSRF、图片/行为验证码 |
| 数据访问 | GORM 多连接管理器（MySQL / PostgreSQL / 纯 Go SQLite）、自研 Schema 构建器、SQL 方言适配器、单文件 Up/Down 迁移、Factory / Faker / Seeder |
| 异步与调度 | 可注册驱动缓存（memory / redis / file / database）与队列（redis / database）、Worker 重试与死信、cron 定时任务与分布式锁、事件分发与队列监听、通知与站内消息 |
| 存储与集成 | 本地 / S3 多磁盘文件系统、出站 HTTP 客户端（超时、幂等重试、JSON 便捷方法与 `*Error`）、WebSocket 房间广播、Redis 连接管理（单机/Sentinel/Cluster）与 Lua/锁、i18n、视图 |
| 工程化 | `gsf new` 脚手架（完整版 / `--mini`）、`gsf make` 11 类代码生成、`gsf build` 纯 Go 编译与交叉/多目标构建及版本注入；工具包 `str`、`collection`、`cast`、`datetime` |

## 环境要求

- **Go 1.27.3+**（见 [`go.mod`](go.mod)）
- **无需 CGO**：SQLite 使用纯 Go 实现（`glebarez/sqlite` + `modernc.org/sqlite`）
- **默认不需要任何外部服务**：生成项目默认栈为 SQLite + memory 缓存 + database 队列 + 本地文件系统，不依赖 Redis
- **可选**：MySQL / PostgreSQL / Redis / S3（按配置启用）、Git（`gsf build` 默认从 `git describe` 推导版本，失败回退 `dev`）

## 安装

### 1. 安装 `gsf` CLI（推荐）

```bash
go install github.com/yekern/gin-simple-framework/cmd/gsf@latest
gsf --version
gsf --help
```

也可以不安装，一次性从模块运行：

```bash
go run github.com/yekern/gin-simple-framework/cmd/gsf@latest new my-app
```

本地开发或需要修改框架源码时从仓库构建：

```bash
git clone https://github.com/yekern/gin-simple-framework.git gin-simple-framework
cd gin-simple-framework
go build -o gsf ./cmd/gsf
export PATH="$PWD:$PATH"
```

### 2. 作为 Go 依赖引入已有项目

```bash
go get github.com/yekern/gin-simple-framework@latest
```

> [!TIP]
> 本地源码验证路径：`go run ./cmd/gsf new --no-tidy <dir>` 生成项目后，在生成项目 `go.mod` 加入 `replace github.com/yekern/gin-simple-framework => /path/to/gin-simple-framework`（若未写入框架 `require`，补 `require github.com/yekern/gin-simple-framework v0.0.0`），再执行 `go mod tidy`。发布版 CLI 生成的 `go.mod` 直接指向对应发布版本。

## 快速开始

### 1. 生成项目并启动

```bash
gsf new my-app
cd my-app
cp .env.example .env

# 默认 SQLite：storage/database.sqlite
go run ./cmd/app db:migrate
go run ./cmd/app db:seed          # 含演示账号 demo@example.com / secret123

# 启动 HTTP 服务（默认监听 :8080，Ctrl+C / SIGTERM 优雅退出）
go run ./cmd/app serve
```

自定义模块路径：

```bash
gsf new --module example.com/demo demo
```

只需要最小可运行骨架时加 `--mini`（无数据库/Redis/队列/缓存/文件系统配置，`/ping` 路由）：

```bash
gsf new --mini mini-app
cd mini-app
go run ./cmd/app
```

### 2. 验证接口

另开终端：

```bash
curl -s -X POST http://127.0.0.1:8080/api/v1/users \
  -H 'Content-Type: application/json' \
  -d '{"name":"新用户","email":"new@example.com","mobile":"13800138000","password":"secret123"}'

curl -s http://127.0.0.1:8080/api/v1/users/1

# 签发 access token 并访问受保护接口
TOKEN=$(curl -s -X POST http://127.0.0.1:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"demo@example.com","password":"secret123"}' \
  | sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p')
curl -s -H "Authorization: Bearer $TOKEN" http://127.0.0.1:8080/api/v1/me

go run ./cmd/app route:list
go run ./cmd/app --version
```

其他单二进制角色：

```bash
go run ./cmd/app queue:work          # 队列 Worker
go run ./cmd/app schedule:run        # 执行当前秒到期任务
```

### 3. 构建可执行文件

```bash
gsf build                            # 当前平台 -> build/my-app
gsf build --os linux --arch amd64    # 交叉编译 -> build/my-app-linux-amd64
```

生成项目自带 `.env.example`（最小配置与默认值说明）、`.gitignore`、`go.mod` 与完整的用户/认证/迁移/填充/队列示例。生成器**只写入不存在或为空的目录，拒绝覆盖已有文件**；`.env` 由用户自行复制，不自动创建。

## 生成项目结构

默认完整版生成 **21 个文件**（与 [`examples/app`](examples/app) 保持同步）：

```text
my-app/
├── cmd/app/main.go             # 入口：填 app.Options → app.Run（子命令决定角色）
├── internal/
│   ├── handler/user.go         # HTTP 处理器（返回 (any, error)）
│   ├── model/user.go           # GORM 模型（含 AuthIdentifier/AuthPassword）
│   └── routes/routes.go        # Register(r *routing.Engine, a *app.App) error
├── commands/
│   ├── commands.go             # 自定义命令列表
│   └── user_count.go           # 示例命令
├── factories/user_factory.go   # 模型工厂
├── jobs/
│   ├── jobs.go
│   └── send_welcome_email.go   # 示例队列作业
├── lang/
│   ├── messages.go             # Messages()
│   ├── zh_cn.go / en.go        # 语言消息表
├── migrations/
│   ├── 20261222_create_users.go
│   ├── 20261222_create_refresh_tokens.go
│   ├── 20261222_create_queue_jobs.go
│   └── 20261223_create_cache_entries.go
├── seeders/
│   ├── seeders.go
│   └── user_seeder.go
├── .env.example                # 最小配置模板（APP_NAME 已改写为目录名）
├── .gitignore                  # 忽略 .env、storage/、build/ 等
└── go.mod                      # 依赖 github.com/yekern/gin-simple-framework
```

- 完整版 `Options.Modules` 显式启用 `Database` / `Cache` / `Queue` / `Filesystem`，默认 SQLite + memory 缓存 + database 队列 + local filesystem；示例路由手动接入 JWT（数据库 `refresh_tokens`）。
- `--mini` 生成 **5 个文件**（`.env.example`、`.gitignore`、`cmd/app/main.go`、`internal/routes/routes.go`、`go.mod`），`Modules` 为零值，无外部依赖即可运行。
- `gsf make` 可继续生成 `internal/repo`、`internal/service`、`internal/middleware`、`tasks/` 等目录；规则见 [`docs/make.md`](docs/make.md)。

框架仓库自身结构：

```text
app/ config/ logging/ i18n/ validation/ web/ routing/ apidoc/ database/ redis/ cache/ queue/ schedule/
auth/ policy/ cookie/ session/ csrf/ captcha/ filesystem/ event/ notification/ view/ websocket/ httpclient/ console/
str/ collection/ cast/ datetime/   业务工具包
cmd/gsf/  scaffold/                CLI 与项目脚手架（内嵌模板）
docs/                              模块设计文档、配置汇总、任务归档与用户开发者使用手册
examples/                          28 个示例目录（27 个可运行，examples/make 为生成物汇总）；examples/app 为单二进制骨架
```

## 构建与部署

### `gsf build`

```bash
gsf build                                   # 当前平台 -> build/<name>[.exe]
gsf build --os linux --arch amd64           # 单目标交叉编译 -> build/<name>-linux-amd64
gsf build --target linux/amd64 --target windows/amd64
gsf build --version v1.2.3 -o dist/myapp    # 显式版本与输出路径（-o 仅单目标）
```

| flag | 默认 | 说明 |
|---|---|---|
| `--package` | `./cmd/app` | 要编译的 main 包路径（相对项目根） |
| `--os` / `--arch` | 宿主 GOOS / GOARCH | 单目标覆盖，与 `--target` 互斥 |
| `--target` | 无 | 可重复 `<os>/<arch>`，按顺序多目标构建 |
| `-o, --output` | `build/<name>` | 仅单目标可用；相对项目根或绝对路径 |
| `--version` | `git describe --tags --always --dirty`，失败回退 `dev` | 通过 `-ldflags "-X main.version=<版本>"` 注入，产物 `--version` 可见 |

- 构建环境固定 `CGO_ENABLED=0`，不提供关闭开关，支持交叉编译；产物命名规则、冲突与错误契约见 [`docs/build.md`](docs/build.md)。
- 默认二进制名取项目 `go.mod` 的 `module` 最后一段；单目标等于宿主为 `build/<name>`，跨平台或多目标自动追加 `-<os>-<arch>`，Windows 目标加 `.exe`。

### 多实例部署要点

- **一个二进制、一份镜像**：web 用 `./my-app` 或 `./my-app serve`，worker 用 `./my-app queue:work`，cron 用 `./my-app schedule:run`；不需要为每种角色编译不同二进制。
- **迁移不随 HTTP 启动**：发布时单独执行一次 `db:migrate`（及按需 `db:seed`）。
- **定时任务**：分钟级任务用 crontab 每分钟执行 `./my-app schedule:run`；秒级任务用长驻 `./my-app schedule:work` 按整秒循环（或支持秒字段的外部 cron 每秒调用 `schedule:run`）；多实例依赖 `schedule` 的 Redis 抢锁。
- **共享状态**：默认 SQLite 是本地文件；多实例部署使用 MySQL / PostgreSQL（`DB_DRIVER=mysql` 或 `postgres`），缓存/队列按需切换 `redis` 或 `database` 驱动，并同时启用对应 `Options.Modules`（`Redis` / `Database`）。
- **生产安全**：`APP_DEBUG=false` 关闭调试输出（gin 模式/错误详情、GORM SQL、Redis debug）；`LOG_LEVEL` 独立控制最低日志级别。

## 配置说明

- **加载顺序**：真实环境变量优先于 `.env`；`NewEnv` 传入多个文件时后传覆盖先传，文件不存在忽略。**显式空串算已设置**。
- **错误聚合**：校验分两阶段：解析与 `ConfigFromEnv` 语义错误进入 `env.Err()`（启动时检查；`CORS_*` 语义错误在调用 `Options.Packages` 与装配模块前失败），其余 `Open`/`New`/`Validate` 语义错误由对应组件返回并导致启动失败或首次使用返回；错误消息只含键名与原因，不输出配置值。
- **类型格式**：`bool`、`int`、Go `duration`（如 `500ms`、`2m`、`1h`，**没有 `d` 单位**）、逗号分隔 `list`。
- **全局配置**：`APP_NAME`、`APP_ENV`、`APP_DEBUG`（唯一调试开关）、`APP_TIMEZONE`（默认 `Asia/Shanghai`）、`APP_LOCALE`、`APP_FALLBACK_LOCALE`；`LOG_LEVEL` 不随 `APP_DEBUG` 改变。
- **模块装配**：核心模块（config / logging / i18n / validation / web / console / schedule）始终装配；可选模块由 `app.Options.Modules` 显式启用，未启用时不读取、不校验对应 env：
  - `Modules.Database`（`DB_*`）、`Modules.Redis`（`REDIS_*`）、`Modules.Cache`（`CACHE_*`，默认 `memory`）、`Modules.Queue`（`QUEUE_*`，默认驱动 `redis`）、`Modules.Filesystem`（`FILESYSTEM_*`，默认 `local`）。
  - `Modules.APIDoc`（非 nil 读取 `API_DOCS_*`）、`Modules.WebSocket`（非 nil 读取 `WEBSOCKET_*`）。
  - 依赖不隐式启用：`Seeders` → `Database`；`Jobs`/`QueueEvents` → `Queue`；缓存/队列选 `redis` 驱动 → `Redis`，选 `database` 驱动 → `Database`。
  - 手动接入、不进入 `app` 装配：`auth`、`policy`、`cookie`、`session`、`csrf`、`captcha`、`event`、`notification`、`view`、`httpclient`；`JWT_*`、`COOKIE_*`、`SESSION_*`、`CAPTCHA_*`、`NOTIFICATION_*`、`VIEW_PATH` 仅在业务代码手动接入时读取，`httpclient` 与 `policy` 不读取环境变量。
- **多连接/多磁盘**：`DB_CONNECTIONS`、`REDIS_CONNECTIONS`、`FILESYSTEM_DISKS` 列表第一项为默认；命名实例继承公共 `*_*` 再应用 `<PREFIX>_<NAME>_*` 覆盖。
- **HTTP 监听**：由 `HTTP_HOST` + `HTTP_PORT`（默认 `8080`）组合成监听地址，配置值不需要自带冒号。

完整配置键、默认值与示例 `.env` 见 [`docs/configuration.md`](docs/configuration.md)，逐项行为以对应模块设计文档为准。

## CLI 命令

### 框架 CLI（`gsf`）

| 命令 | 说明 |
|---|---|
| `gsf new [--module path] [--no-tidy] [--mini] <dir>` | 生成项目（默认完整版 21 文件 / `--mini` 5 文件）；目标目录非空或为文件时报错，不覆盖 |
| `gsf make <kind> <Name> [...]` | 生成单个业务文件；支持子包路径；`migration` 支持 `--create`/`--table`（互斥）；只创建新文件，已存在报错，无覆盖 flag |
| `gsf build [--package path] [--os goos] [--arch goarch] [--target os/arch]... [-o path] [--version string]` | 固定 `CGO_ENABLED=0` 构建项目二进制到 `build/`，支持交叉/多目标与版本注入 |
| `gsf --version` / `gsf --help` | 输出版本 / 帮助；用法错误退出码 2，运行错误退出码 1 |

`gsf make` 的 11 类生成器：`model`、`migration`、`repo`、`service`、`handler`、`middleware`、`job`、`task`、`command`、`factory`、`seeder`。迁移按 `--create`/`--table` 推导模板；其他生成器可写子包路径。生成顺序有前置依赖：`repo` 需先有 `model`、`service` 需先有 `repo`、`handler` 需先有 `service`、`seeder` 需先有 `factory`（子包路径需同子包前置），缺失时命令会报错并提示上一条命令。

### 项目内命令（`go run ./cmd/app` 或编译产物）

| 命令 | 说明 |
|---|---|
| `serve` | 启动 HTTP 服务；无参数默认即 `serve`，收到 `SIGINT/SIGTERM` 优雅停机 |
| `queue:work [--queue=high,default] [--once] [--tries N] [--timeout D] [--backoff D] [--sleep D]` | 消费队列任务；可多进程运行 |
| `schedule:run` / `schedule:work` | 执行当前秒到期任务（生产 cron 每分钟触发分钟级任务）/ 按整秒循环（秒级任务长驻运行器） |
| `db:migrate` / `db:migrate:rollback` / `db:migrate:status` | 数据库迁移执行、回滚、状态 |
| `db:seed [name]` | 按 `seeders.All()` 顺序填充，或只运行指定 seeder |
| `route:list [--path ...] [--name ...] [--method ...]` | 列出路由（触发 `Engine.Build()`，路由冲突在此报错） |
| `docs:generate` | 生成 OpenAPI 文档（仅在启用 `Modules.APIDoc` 时注册） |
| `user:count` | 生成项目的示例业务命令（`Options.Commands`） |
| `list` / `help <command>` / `--version` | 命令列表、帮助与版本 |

## 文档地图

| 文档 | 内容 |
|---|---|
| [`docs/README.md`](docs/README.md) | 仓库全部文档索引（模块设计文档、配置汇总、任务归档与手册） |
| [`docs/manual/README.md`](docs/manual/README.md) | 用户开发者使用手册总索引：按模块、按功能的教程与示例覆盖矩阵 |
| [`docs/manual/getting-started.md`](docs/manual/getting-started.md) | 安装 `gsf`、创建项目、编译、运行示例与单二进制角色 |
| [`docs/configuration.md`](docs/configuration.md) | 全部环境变量汇总：可复制示例 `.env` 与逐项说明 |
| [`docs/app.md`](docs/app.md) | 应用骨架、`Options`/`Modules` 装配、单二进制运行方式与部署 |
| [`docs/scaffold.md`](docs/scaffold.md) | `gsf new` 双模板、文件计数与生成规则 |
| [`docs/make.md`](docs/make.md) | `gsf make` 11 类生成器、子包路径与注册提示 |
| [`docs/build.md`](docs/build.md) | `gsf build` 参数、产物命名、版本注入与错误契约 |
| [`docs/archive/tasks-completed.md`](docs/archive/tasks-completed.md) | 阶段 0–42（T01–T186、T202–T209、T210–T213）已完成任务归档 |

## 开源组件与许可证

本项目使用以下直接依赖（版本与 `go.mod` 同步；间接依赖由 `go.mod` 的 `indirect` 块与 `go.sum` 固定）：

| 组件 | 版本 | 用途 | 许可证 |
|---|---|---|---|
| [gin-gonic/gin](https://github.com/gin-gonic/gin) | v1.11.0 | HTTP 引擎 | MIT |
| [gin-contrib/cors](https://github.com/gin-contrib/cors) | v1.7.6 | CORS 中间件 | MIT |
| [gorm.io/gorm](https://github.com/go-gorm/gorm) | v1.31.2 | ORM | MIT |
| [gorm.io/driver/mysql](https://github.com/go-gorm/mysql) | v1.6.0 | GORM MySQL 驱动 | MIT |
| [gorm.io/driver/postgres](https://github.com/go-gorm/postgres) | v1.6.3 | GORM PostgreSQL 驱动 | MIT |
| [go-sql-driver/mysql](https://github.com/go-sql-driver/mysql) | v1.8.1 | MySQL 底层驱动 | MPL-2.0 |
| [glebarez/sqlite](https://github.com/glebarez/sqlite) | v1.11.0 | 纯 Go SQLite GORM 驱动 | MIT |
| [go-playground/validator/v10](https://github.com/go-playground/validator) | v10.30.6 | 请求参数校验 | MIT |
| [redis/go-redis/v9](https://github.com/redis/go-redis) | v9.24.1 | Redis 客户端 | BSD-2-Clause |
| [alicebob/miniredis/v2](https://github.com/alicebob/miniredis) | v2.41.0 | 测试用内存 Redis（仅测试） | MIT |
| [aws/aws-sdk-go-v2](https://github.com/aws/aws-sdk-go-v2) | v1.51.1 | AWS SDK 基础模块 | Apache-2.0 |
| [aws/aws-sdk-go-v2/config](https://github.com/aws/aws-sdk-go-v2) | v1.34.2 | AWS SDK 配置加载 | Apache-2.0 |
| [aws/aws-sdk-go-v2/credentials](https://github.com/aws/aws-sdk-go-v2) | v1.22.2 | AWS SDK 凭据 | Apache-2.0 |
| [aws/aws-sdk-go-v2/feature/s3/manager](https://github.com/aws/aws-sdk-go-v2) | v1.23.41 | S3 上传/下载管理器 | Apache-2.0 |
| [aws/aws-sdk-go-v2/service/s3](https://github.com/aws/aws-sdk-go-v2) | v1.119.2 | S3 服务客户端 | Apache-2.0 |
| [aws/smithy-go](https://github.com/aws/smithy-go) | v1.31.2 | AWS SDK 公共运行时 | Apache-2.0 |
| [golang-jwt/jwt/v5](https://github.com/golang-jwt/jwt) | v5.4.0 | JWT 签发与校验 | MIT |
| [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) | v0.58.0 | bcrypt 等密码学工具 | BSD-3-Clause |
| [golang.org/x/sync](https://pkg.go.dev/golang.org/x/sync) | v0.24.0 | singleflight 并发合并 | BSD-3-Clause |
| [gorilla/websocket](https://github.com/gorilla/websocket) | v1.5.3 | WebSocket 连接 | BSD-2-Clause |
| [joho/godotenv](https://github.com/joho/godotenv) | v1.5.1 | `.env` 文件解析 | MIT |
| [gofrs/flock](https://github.com/gofrs/flock) | v0.13.2 | 跨平台文件锁 | BSD-3-Clause |
| [spf13/cobra](https://github.com/spf13/cobra) | v1.10.2 | `gsf` 命令行 | Apache-2.0 |
| [mojocn/base64Captcha](https://github.com/mojocn/base64Captcha) | v1.3.8 | 图片验证码 | Apache-2.0 |
| [wenlng/go-captcha/v2](https://github.com/wenlng/go-captcha) | v2.0.5 | 行为验证码 | Apache-2.0 |
| [wenlng/go-captcha-assets](https://github.com/wenlng/go-captcha-assets) | v1.0.7 | 行为验证码字体与图片资源 | Apache-2.0 |

此外使用 Go 标准库（遵循 Go 许可证）；间接依赖包括 `modernc.org/sqlite`（BSD-3-Clause）等，详见 `go list -m all`。各组件的版权与许可证归其作者所有。

## 框架仓库验证

```bash
go build ./examples/...
go build -o /dev/null ./cmd/gsf
go test -count=1 ./...
go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth ./validation ./database ./scaffold ./app ./session ./view ./notification ./event ./websocket ./captcha ./httpclient ./policy
CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth ./cache ./session ./console/commands ./scaffold
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
test -z "$(gofmt -l .)"
test -s CHANGELOG.md
! grep -l '^> 状态：草稿' docs/*.md
# 文档链接检查：执行 docs/tasks.md §6 的 python3 命令（输出 [] 且退出 0）
go test -count=1 ./examples/...
```

门禁命令与 [`docs/tasks.md`](docs/tasks.md) §6 保持一致；文档链接检查、草稿检查与 `CHANGELOG.md` 非空检查是提交/发布前必过项。

需要真实外部依赖的集成测试（`TEST_MYSQL_DSN`、`TEST_POSTGRES_DSN`、`TEST_REDIS_SENTINEL_ADDRS`/`TEST_REDIS_CLUSTER_ADDRS`、`TEST_S3_*`）在环境变量未设置时明确 `SKIP`，不会伪造通过。

## 许可证

本项目采用 [MIT License](LICENSE)。
