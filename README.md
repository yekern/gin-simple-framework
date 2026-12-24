# gin-simple-framework

一个受 Laravel 启发的 Go Web / 应用框架：把 gin、GORM、go-redis 等组件包装成项目自己的统一门面，**一个二进制文件同时承载 HTTP 服务、命令行、队列 Worker 和定时任务**。

- 显式装配，无全局单例：入口只填写 `app.Options`，装配逻辑集中在框架 `app` 包。
- 显式模块装配：可选模块由 `app.Options.Modules` 显式启用；未启用时不读取/校验对应 env 并保持关闭。
- 默认技术栈开箱即用：SQLite（纯 Go，无 CGO）+ memory 缓存 + database 队列 + 本地文件系统，**不依赖 Redis 即可运行**。
- 文档先行：31 份模块设计文档、配置汇总、任务清单与用户开发者使用手册都在 [`docs/`](docs/README.md)。

## 特性

| 模块 | 能力 |
|---|---|
| HTTP / 路由 | gin 增强 Context、统一 `{code,msg,data}` 响应、中间件、CORS、路由分组、命名路由、参数约束、Resource、路由中间件排除 |
| 配置 | 真实环境变量优先于 `.env`、多文件叠加、前缀分组视图、错误聚合且不泄露值 |
| 日志 | 基于 `slog`，文本/JSON，console/文件双输出，按配置时区 daily/single 轮转与保留天数清理 |
| 数据库 | 多连接管理器（MySQL / PostgreSQL / 纯 Go SQLite）、自研 Schema 构建器、单文件 Up/Down 迁移、Factory / Faker / Seeder |
| Redis / 缓存 / 队列 / 定时任务 | Redis 连接管理器（单机/Sentinel/Cluster）、可注册驱动缓存与队列（内置 memory/file/redis/database、redis/database）、cron 定时任务与分布式锁 |
| 认证 | 可选 JWT Guard：短效 Access Token + 不透明 Refresh Token（哈希存储、原子消费），RefreshStore 支持内存/Redis/数据库 |
| 文件系统 | 本地与 S3 多磁盘管理器、驱动注册 |
| 国际化 / 校验 | 翻译消息表、`Accept-Language` 解析；`go-playground/validator` 封装与中英文错误翻译 |
| CLI / 代码生成 | `gsf new` 脚手架（默认完整版 / `--mini`）；`gsf make` 生成 11 类代码（model、migration、repo、service、handler、middleware、job、task、command、factory、seeder）；`gsf build` 纯 Go 编译、交叉/多目标与版本注入 |
| 工具包 | `str`、`collection`、`cast`、`datetime` |

## 环境要求

- Go **1.27.3** 及以上
- 无需 CGO（SQLite 使用纯 Go 实现）
- 默认配置不需要任何外部服务

## 快速开始

### 新建项目

```bash
go install github.com/yekern/gin-simple-framework/cmd/gsf@latest

# 默认生成完整版项目（SQLite + memory cache + database queue + local filesystem）
gsf new my-app
cd my-app
cp .env.example .env

go run ./cmd/app          # 默认启动 HTTP 服务（等同 ./app serve）
```

只需要最小骨架时加 `--mini`：

```bash
gsf new --mini my-app
```

`gsf new` 支持 `--module <path>`（自定义 Go 模块路径）、`--no-tidy`（跳过 `go mod tidy`）；用法错误退出码 2，运行错误退出码 1。

### 运行示例

```bash
# 单二进制应用骨架（HTTP / CLI / 队列 / 调度）
cd examples/app
cp .env.example .env
go run ./cmd/app serve
go run ./cmd/app db:migrate
go run ./cmd/app queue:work
go run ./cmd/app schedule:run

# 其他模块示例：回到仓库根目录，进入各示例目录复制 .env.example 后运行
cd ../..
(cd examples/config && cp .env.example .env && go run . && rm -f .env)
(cd examples/cache && cp .env.example .env && go run . && rm -f .env)
(cd examples/http && cp .env.example .env && go run .) # 服务示例，Ctrl-C 后 rm -f .env
```

### 代码生成

```bash
gsf make model User
gsf make handler admin/user
gsf make migration create_users --create users
```

生成器只创建新文件、不修改既有文件、目标已存在则报错；存在的注册步骤会以提示形式输出。

### 编译与版本注入

```bash
gsf build                                                   # 编译 ./cmd/app 到 build/<name>（固定 CGO_ENABLED=0）
gsf build --target linux/amd64 --target windows/amd64       # 交叉/多目标
gsf build --version v1.2.3 -o dist/myapp                    # 显式版本与输出路径
```

版本默认取 `git describe --tags --always --dirty`（失败回退 `dev`），通过 `-ldflags "-X main.version=<版本>"` 注入；产物命名、平台参数与错误契约见 [`docs/build.md`](docs/build.md)。

## 目录结构

```text
app/            应用装配（Options / App / New / Run）
config/ logging/ i18n/ validation/ web/ routing/ database/ redis/ cache/ queue/ schedule/ auth/ filesystem/ console/
str/ collection/ cast/ datetime/   业务工具包
cmd/gsf/        gsf 命令行（cobra）
scaffold/       项目脚手架与内嵌模板
docs/           模块设计文档、配置汇总、任务计划与用户开发者使用手册
examples/       各模块可运行示例；examples/app 为单二进制骨架
```

更多说明见 [`docs/README.md`](docs/README.md)，用户开发者使用手册见 [`docs/manual/README.md`](docs/manual/README.md)，全部环境变量见 [`docs/configuration.md`](docs/configuration.md)。

## 开发与测试

```bash
go test -count=1 ./...
go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth
CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
test -z "$(gofmt -l .)"
```

## 许可证

[MIT](LICENSE)
