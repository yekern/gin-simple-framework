# 分片实现任务计划

> 状态：已确认｜日期：2026-12-23
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（16 份模块文档已实现 + [`scaffold.md`](scaffold.md) 已确认）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> 当前阶段：**T01–T52 已完成；scaffold 任务 T53–T55 待开始**；任务状态以本文总表为唯一来源
> 执行方式：一次只推进一个任务；完成并实际运行验收命令后停下，等待确认，不自动进入下一片
> 设计前置：每个模块的首个任务开工前，对应 `docs/<module>.md` 必须已从「草稿」确认到「已确认」（含默认值）；未确认不开始实现

## 1. 目的与范围

本任务文档把 `docs/` 中的 16 份模块设计拆成可独立开发、可独立测试、可独立审查的行为切片。遵循：

- 一次构建一个小任务，禁止把多个模块/多个行为合成一个无法定位问题的大提交；
- 每个任务开工前先读本行行为、对应设计文档章节和验收命令；
- 每个任务完成后必须实际运行验收命令，把输出贴出来再停下；
- 验收命令统一带 `-count=1 -v`；`-run` 正则必须至少命中一个真实存在的测试（输出出现 `=== RUN`），**0 个匹配测试视为失败**，测试名不存在或不匹配同样视为失败；
- 外部环境集成用例（MySQL/PostgreSQL/Redis Sentinel/Cluster/S3/MinIO 等）仍需列入验收命令，未设环境变量时按设计文档 `Skip`，并在报告中逐条注明跳过；
- 设计文档要求的并发用例必须在对应任务验收中运行 `go test -race -count=1`，不得只留到 T52；
- 依赖列中 `Txx–Tyy` 表示该区间内全部任务；`无` 表示无前置；`T01–T45` 等区间即全部前序任务；
- 每个示例目录必须在任务验收中出现一次 `go build`（见各任务验收列，通常挂在它依赖的最后一个模块任务，如 T05/T06/T12/T16/T23/T26/T29/T34/T36/T39/T41/T45/T49）；示例统一使用项目 logging 组件，不使用标准库 `log`；示例构建失败回到对应模块任务修复；
- 发现设计文档与实现不一致时，先修文档并确认，不在实现里静默改契约；
- 设计文档评审前置：每个模块的首个任务开始前，对应 `docs/<module>.md` 必须处于 `已确认`（含“待确认（默认值）”已确认）；实现完成时改 `已实现`；不得在草稿或未确认默认值上实现；
- 不顺手重构无关代码、不顺手升级依赖、不夹带未列入本任务的功能；
- 前一个任务未收口不并行开始下一个任务；需要扩大范围时先在本文件追加/拆分任务；
- 默认不执行 `git commit` / `git push`，除非用户明确要求；提交时只提交当前任务涉及的文件；
- 测试默认不依赖外部 MySQL/PostgreSQL/Redis：单元测试使用 SQLite（纯 Go）、miniredis、`httptest`、内存实现或 fake driver；真实服务集成测试用环境变量显式开启，未开启时允许 `Skip` 并在报告中注明“跳过”；
- 示例与实现同步收敛：模块任务收口时其覆盖的示例必须可编译；T47/T48 只做最终校验，不承担集中修代码。

## 2. 状态与完成定义（DoD）

状态只使用：`待开始` / `进行中` / `已完成` / `阻塞` / `取消`。

一个任务标记 `已完成` 必须同时满足：

1. 本任务行为已经实现，且没有超出该行范围；
2. 本行验收命令实际运行通过：命令带 `-count=1 -v`，输出中每个声明的测试名至少出现一次 `=== RUN` 且对应测试 PASS；跳过的外部环境用例以 `SKIP` 出现并在报告中逐条列出；**0 个匹配测试、测试名不存在或未实际运行，一律不算通过**（`go test` 退出 0 不代表通过）；
3. 本任务验收列中的示例构建命令 `go build` 通过（全部示例目录的构建分布在对应任务验收列中，见 T05/T06/T12/T16/T23/T26/T29/T34/T36/T39/T41/T45/T49）；
4. 对应设计文档已同步（实现中发现需要修订时先改文档并确认）；对应模块设计文档状态与代码一致；
5. 已把状态改为 `已完成`，并在回复里贴出改动文件、实际执行的命令与关键输出（含 `PASS`/`SKIP` 行）；
6. 等待用户确认后再进入下一任务。

## 3. 分片总览

```text
基础：     T01 config → T02 config.App → T03–T05 logging → T06 i18n → T07–T08 validation
Web/路由： T09 web.Context/Wrap → T10 web 中间件 → T11 CORS → T12 web.Server
          → T13 routing.New → T14 Route/Build/URL → T15 约束/Timeout/Without → T16 Resource/Fallback/404/405
数据库：   T17 database.Manager → T18 gorm 日志/时区 → T19 Schema 建表 → T20 Schema 变更/校验
          → T21 Migration → T22 Faker/Factory → T23 Seeder
Redis/Cache：T24 redis.Manager → T25 redis.Client → T26 Lock/Lua → T27 cache 核心/Memory
          → T28 cache RedisStore → T29 cache FileStore
Queue：    T30 queue 核心 → T31 Worker 基本执行 → T32 Worker DLQ/租约/事件 → T33 Redis 驱动 → T34 Database 驱动
定时/认证/文件/命令：T35 schedule 核心 → T36 schedule 执行 → T37 schedule 锁
          → T38 auth 基础 → T39 auth JWT/Refresh → T40 filesystem 核心/Local → T41 filesystem S3
          → T42 console 基础 → T43 serve/route:list → T44 db:* → T45 queue:work/schedule:*
装配/收口：T46 app 核心装配 → T47 核心示例最终校验 → T48 后端示例最终校验 → T49 app 示例编译
          → T50 app 业务链路测试 → T51 单二进制命令 E2E → T52 全仓回归/文档状态/CHANGELOG
脚手架：  T53 scaffold 生成器/最小模板 → T54 cmd/gsf CLI → T55 生成项目 E2E/文档收尾
```

## 4. 任务清单

### 阶段 0：基础包（config / logging / i18n / validation）

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T01 | `config.Env` 读取真实环境变量与 `.env`（真实环境变量优先、后传文件覆盖先传、缺失忽略）、类型化读取、`Require`、`List`、`Group` 前缀视图、错误聚合且不泄露值 | `config/env.go`、`config/env_test.go` | 无 | `go test -count=1 -v ./config -run '^(TestEnvPrecedence\|TestEnvTypes\|TestEnvErrors\|TestEnvFile\|TestGroup)$'` | 已完成 |
| T02 | `config.AppFromEnv` 读取全局 `APP_NAME/APP_ENV/APP_DEBUG/APP_TIMEZONE/APP_LOCALE/APP_FALLBACK_LOCALE`，默认值、PRC→Asia/Shanghai 归一、非法时区入 `env.Err()` | `config/env.go`（`AppFromEnv` 按 `config.md` 文件布局）、`config/env_test.go` | T01 | `go test -count=1 -v ./config -run '^TestApp$'` | 已完成 |
| T03 | `logging.ConfigFromEnv` + `logging.New`：字段校验、`slog` 级别/文本/JSON、console/file 开关、至少一个输出、写入失败回退 stderr 不 panic | `logging/config.go`、`logging/logging.go`、`logging/*_test.go` | T01、T02 | `go test -count=1 -v ./logging -run '^(TestConfig\|TestFormat\|TestFallback)$'` | 已完成 |
| T04 | logging `daily`/`single` 模式：按配置时区跨天切文件、目录自动创建、`LOG_RETENTION_DAYS` 启动/跨天清理、single 不切割不清理、close 幂等、并发写入安全 | `logging/writer.go`、`logging/*_test.go` | T03 | `go test -count=1 -v ./logging -run '^(TestMode\|TestDailyRotate\|TestFileNaming\|TestRetention\|TestTimezone\|TestClose)$'`；`go test -race -count=1 ./logging` | 已完成 |
| T05 | logging context 传递：`Into/From`、无 logger 回退 `slog.Default()`、不改变全局 logger；同步 `examples/logging` 可编译 | `logging/logging.go`、`logging/*_test.go` | T03 | `go test -count=1 -v ./logging -run '^TestContext$'`；`go build -o /dev/null ./examples/logging` | 已完成 |
| T06 | `i18n.Translator`：Go map 注册/覆盖、默认/回退 locale 校验、Lookup、占位符最长匹配与不递归、`WithLocale/Locale`、`ResolveAcceptLanguage`（q 值/主语言/`*`）；同步 `examples/i18n` 改用项目 logging 组件 | `i18n/i18n.go`、`i18n/locale.go`、`i18n/*_test.go`、`examples/i18n/main.go` | T05 | `go test -count=1 -v ./i18n -run '^(TestNew\|TestMessages\|TestTranslate\|TestContext\|TestAcceptLanguage)$'`；`go test -race -count=1 ./i18n`；`go build -o /dev/null ./examples/i18n` | 已完成 |
| T07 | `validation.Validator`：validator/v10 引擎、`binding` tag、json 字段名、内置 `mobile`/`id_card`、自定义规则、`*Errors`、消息查找与 zh-CN/en 内置消息、`WithTranslator`/`WithDefaultLocale` | `validation/validation.go`、`validation/messages.go`、`validation/rules.go`、`validation/*_test.go` | T06 | `go test -count=1 -v ./validation -run '^(TestRules\|TestValidate\|TestRegister\|TestMessages\|TestI18n)$'` | 已完成 |
| T08 | validation 与 gin 集成：`InstallGin` 安装 active validator、`Translate` 使用已安装 validator、nil/默认 validator 行为、并发安全 | `validation/validation.go`、`validation/*_test.go` | T07 | `go test -count=1 -v ./validation -run '^TestGin$'`；`go test -race -count=1 ./validation -run '^TestGin$'` | 已完成 |

### 阶段 1：web / routing

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T09 | `web.Context`、`BizError`、`DataHandlerFunc`、`Wrap`/`WrapWith`/`WrapMiddleware`、统一成功/失败封套、错误分类（40000/40100/42200/40400/40500/41300/50000/50400）、`ShouldBindJSON`/`BindAndValid` 与校验错误翻译、logger/request_id | `web/context.go`、`web/error.go`、`web/handler.go`、对应测试 | T08 | `go test -count=1 -v ./web -run '^(TestWrap\|TestFail\|TestValidation\|TestContext)$'` | 已完成 |
| T10 | web 内置中间件：`Recovery`、`RequestID`、`AccessLog`、`BodyLimit`、`Timeout`、`Locale`；header/日志/Abort/响应覆盖规则 | `web/middleware.go`、`web/middleware_test.go` | T09、T02 | `go test -count=1 -v ./web -run '^(TestMiddleware\|TestLimitTimeout\|TestLocale)$'` | 已完成 |
| T11 | CORS：`CORSConfig`/`CORSConfigFromEnv`/`Validate`/`CORS` 薄封装 `github.com/gin-contrib/cors`；关闭时 no-op、预检 204/403、`*`+credentials 校验、AllowWildcard、大小写/空项处理 | `web/cors.go`、`web/cors_test.go` | T01、T09 | `go test -count=1 -v ./web -run '^TestCORS$'` | 已完成 |
| T12 | `web.Server`：`ConfigFromEnv`/`ServerConfigFromEnv`、`Run`、`Serve(ctx,ln)`、`Build() error` 探测、信号与 ctx 取消、在途请求等待、关机超时；同步 `examples/config` 可编译 | `web/server.go`、`web/config.go`、`web/server_test.go` | T02、T09 | `go test -count=1 -v ./web -run '^TestServer$'`；`go build -o /dev/null ./examples/config` | 已完成 |
| T13 | `routing.New(web.Config)` 创建 Engine：gin 模式、TrustedProxies（空传 nil）、validator 安装、Recovery、WrapWith Debug/Logger；Engine 显式转发/根组作用域骨架 | `routing/engine.go`、`routing/group.go`、对应测试 | T08、T09、T12 | `go test -count=1 -v ./routing -run '^(TestConfigDebug\|TestValidatorWiring\|TestEngineMethods)$'` | 已完成 |
| T14 | routing 核心注册与构建：GET/POST/.../ANY、Group/Use、Route 链式对象、Name 前缀、`UseNamed`、路由表收集、`Build()` 校验/注册/panic 转 error、`URL()`、`Routes()`/RouteInfo、Build 后 lateErr | `routing/route.go`、`routing/engine.go`（Build/URL/Routes）、`routing/group.go`、对应测试 | T13 | `go test -count=1 -v ./routing -run '^(TestRouteWrap\|TestRouteChain\|TestNamedRoutes\|TestBuild)$'` | 已完成 |
| T15 | routing 参数约束与作用域配置：`Constraint`/内置规则/`Matches`/`In`、组/路由 `Where`、`Timeout`、`Without` 命名中间件过滤、组/路由中间件顺序与约束检查 | `routing/constraint.go`、routing 测试 | T14、T10 | `go test -count=1 -v ./routing -run '^(TestConstraints\|TestTimeout\|TestWithout)$'` | 已完成 |
| T16 | routing 资源路由与错误响应：`Resource` 5 个 CRUD 动作/名称/Parameter、`Match`、`Match/Handle`、`UseNamed`、`Fallback`（全局/前缀）、默认 404/405 封套与 `Allow`、Build 冲突校验和启动失败；同步 `examples/validation`、`examples/http`、`examples/routing` 改用项目 logging 组件并可编译 | `routing/resource.go`、`routing/engine.go`（Fallback/404/405）、`routing/group.go`、对应测试、`examples/{http,routing,validation}/**/*.go` | T14、T15 | `go test -count=1 -v ./routing -run '^(TestResource\|TestNotFound\|TestBuild)$'`；`go build ./examples/validation ./examples/http ./examples/routing` | 已完成 |

### 阶段 2：database / schema

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T17 | database 配置与管理器：统一 `DB_*` 字段、多连接继承覆盖、SQLite 纯 Go（`glebarez/sqlite` + `modernc.org/sqlite`）、DSN 内部生成、`Open` 打开并 Ping 全部连接、`DB/Default/Names/DefaultName/Close`、SQLite `:memory:` 强制单连接、DSN/错误信息不泄露密码 | `database/config.go`、`database/open.go`、`database/*_test.go` | T01、T02 | `go test -count=1 -v ./database -run '^(TestConfigSingle\|TestConfigMulti\|TestDSN\|TestManager\|TestManagerFailures\|TestOpenValidation\|TestOpenSQLite)$'`；`CGO_ENABLED=0 go test -count=1 ./database -run '^TestOpenSQLite$'` | 已完成 |
| T18 | database 日志/时区：gorm 日志适配到传入 slog（component/connection/慢 SQL/errors/NotFound/调试级别/参数值规则）、`APP_DEBUG` 开关、App 时区 `NowFunc` 与每连接会话时区（集成测试可跳过） | `database/logger.go`、`database/open.go`（时区/NowFunc）、对应测试 | T17、T03 | `go test -count=1 -v ./database -run '^(TestLogger\|TestTimezone)$'` | 已完成 |
| T19 | Schema 构建器建表：Table/Column 类型集合、三方言映射、列修饰、Comment、Create/DropTable/DropTableIfExists/RenameTable/TruncateTable 的 DDL 与错误；只写建表断言（测试中 alter 断言在 T20 追加） | `database/schema.go`、`database/schema_sql.go`、对应测试 | T17 | `go test -count=1 -v ./database -run '^(TestSchemaSQL\|TestSchemaEscaping\|TestSchemaComments\|TestSchemaSQLite\|TestSchemaValidation)$'` | 已完成 |
| T20 | Schema 变更与校验：Table alter（加/删/改列、改名、加索引、Comment）、SQLite 限制与 `ErrUnsupported`、Create 索引列校验、Exec/DB、Change MySQL/PostgreSQL 方言；追加 T19 对应测试中的 alter 断言 | `database/schema.go`、`database/schema_sql.go`、对应测试 | T19 | `go test -count=1 -v ./database -run '^(TestSchemaSQL\|TestSchemaEscaping\|TestSchemaComments\|TestSchemaSQLite\|TestSchemaValidation\|TestSchemaIntegration)$'`（`TestSchemaIntegration` 未设 `TEST_MYSQL_DSN`/`TEST_POSTGRES_DSN` 时 skip 并注明） | 已完成 |
| T21 | 迁移：`Migration` 接口 + `Register`、`schema_migrations` 建表、按 ID 排序、`Migrate` 单次 batch、失败即停、`Rollback` 最后一批逆序、`MigrateStatus`；测试隔离 reset helper；示例迁移集成验证 | `database/migrate.go`、`database/migrate_test.go` | T19、T20 | `go test -count=1 -v ./database -run '^(TestMigrationRegistry\|TestMigrate\|TestMigrateStatus\|TestRollback\|TestSchemaMigration)$'` | 已完成 |
| T22 | Faker + 泛型 `Factory[T]`：方法数据集、`Make/MakeMany/Create/CreateMany`、`State/WithSeed/WithFaker` 不可变语义、seed 可复现、并发安全 | `database/factory.go`、`database/*_test.go` | T17 | `go test -count=1 -v ./database -run '^(TestFaker\|TestFactory)$'`；`go test -race -count=1 ./database -run '^(TestFaker\|TestFactory)$'` | 已完成 |
| T23 | Seeder：`Seeder` 接口（Name/Run）、`Seed` 顺序执行、空/nil/重名校验、单 seeder 选择（供 CLI 使用）、错误传播；同步 `examples/database` 可编译 | `database/seed.go`、`database/seed_test.go`、`examples/database/**/*.go` | T17、T03、T21、T22 | `go test -count=1 -v ./database -run '^TestSeed$'`；`go build -o /dev/null ./examples/database` | 已完成 |

### 阶段 3：redis / cache

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T24 | redis 配置与连接管理器：单连接/多连接、配置继承、standalone/sentinel/cluster 校验、连接名规则、`Open` 全 Ping、`Client/Default/Names/DefaultName/Close`、Hook 日志（错误/慢/调试，不泄密） | `redis/config.go`、`redis/manager.go`、`redis/hook.go`、对应测试 | T01、T02、T03 | `go test -count=1 -v ./redis -run '^(TestConfigSingle\|TestConfigMulti\|TestConfigValidation\|TestManager\|TestModes\|TestHook)$'` | 已完成 |
| T25 | redis 客户端封装：Strings/Hash/Set/ZSet/List 常用命令、prefix 归一、`ErrNotFound` 与 TTL 例外、Scan 迭代器、包级 `GetJSON/SetJSON` | `redis/client.go`、对应测试 | T24 | `go test -count=1 -v ./redis -run '^(TestPrefix\|TestStrings\|TestCollections\|TestScan\|TestJSON)$'` | 已完成 |
| T26 | redis 原子能力：`Lock`（SET NX PX、Lua Extend/Release token 校验）、`Eval`、`Script`（EVALSHA fallback、key 自动前缀、nil/空脚本错误）；同步 `examples/redis` 可编译 | `redis/lock.go`、对应测试、`examples/redis/main.go` | T25 | `go test -count=1 -v ./redis -run '^(TestLock\|TestEval\|TestScript)$'`；`go test -race -count=1 ./redis`；`go build -o /dev/null ./examples/redis` | 已完成 |
| T27 | cache 核心：Config/Open/RegisterDriver 注册表、`Cache`/`New`、前缀规整、Store 接口、泛型 `Get/Put/Pull/Remember`、Forever 别名、singleflight、MemoryStore、错误传播/日志 | `cache/config.go`、`cache/cache.go`、`cache/memory.go`、对应测试 | T01、T02、T03 | `go test -count=1 -v ./cache -run '^(TestConfig\|TestDriverRegistry\|TestPrefix\|TestGeneric\|TestRemember\|TestMemory\|TestAtomic\|TestLog)$'` | 已完成 |
| T28 | cache RedisStore：复用 redis.Manager client，Get/Put/Delete/Pull/Increment/ClearPrefix、Lua 原子、Scan 清理、cluster 不跨槽批量 DEL、错误映射；追加 TestAtomic 的 Redis 断言 | `cache/redis.go`、`cache/redis_test.go` | T27、T24、T25、T26 | `go test -count=1 -v ./cache -run '^(TestRedis\|TestRedisClusterClearPrefix\|TestAtomic)$'`（`TestRedisClusterClearPrefix` 需集群集成环境，未设环境变量时 skip 并注明） | 已完成 |
| T29 | cache FileStore：目录创建、SHA-256 文件名、临时文件+rename 原子写、文件锁串行写、TTL 惰性过期、ClearPrefix 安全清理、上下文取消锁等待；同步 `examples/cache` 可编译；追加 TestAtomic 的 File 断言 | `cache/file.go`、`cache/file_test.go`、`examples/cache/main.go` | T27、T28 | `go test -count=1 -v ./cache -run '^(TestFile\|TestAtomic)$'`；`go test -race -count=1 ./cache`；`go build -o /dev/null ./examples/cache` | 已完成 |

### 阶段 4：queue

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T30 | queue 核心：ConfigFromEnv/Open、作业注册校验、`Envelope`、Queue 生成 32hex ID、`Dispatch/Bulk`、`OnQueue/Delay`、`On*` 事件注册、驱动注册表、fake driver 测试 | `queue/config.go`、`queue/queue.go`、`queue/driver.go`、`queue/registry.go`、对应测试 | T01、T03 | `go test -count=1 -v ./queue -run '^(TestConfig\|TestOpen\|TestDriverRegistry\|TestJobs\|TestDispatch\|TestEvents)$'` | 已完成 |
| T31 | queue Worker 基本执行：Reserve/Work/Run、单任务 Timeout、panic recover、Attempts、Options 优先级、Outcome 类型、settle 使用 WithoutCancel 30s、失败 Release/Backoff、worker ctx logger | `queue/worker.go`、`queue/*_test.go`（fake driver） | T30、T03、T05 | `go test -count=1 -v ./queue -run '^(TestWorker\|TestWorkerOptions\|TestWorkerRun\|TestWorkerCancellation\|TestLogging)$'` | 已完成 |
| T32 | queue Worker 完整语义：DLQ 强制规则、死信写入/不删原任务、`RetryDeadLetters` 新 ID 重放、Delete/Release false 的 lease_lost、心跳续租、OnSuccess/OnFailure/OnRetry/OnDeadLetter 回调与 panic recover、DLQ/Package 校验 | `queue/worker.go`、`queue/queue.go`、对应测试 | T31、T05 | `go test -count=1 -v ./queue -run '^(TestDeadLetter\|TestHeartbeat\|TestEvents)$'` | 已完成 |
| T33 | queue Redis 驱动：Lua Push/Reserve/Renew/Delete/Release/Clear、delayed/available/reserved/payloads/attempts keys、BulkPusher/Sizer、miniredis 测试、ID 由 Queue 提供；追加 TestDriverLease 的 Redis 断言 | `queue/redis.go`、`queue/redis_test.go` | T30、T24、T25、T26 | `go test -count=1 -v ./queue -run '^(TestRedisDriver\|TestDriverLease)$'` | 已完成 |
| T34 | queue Database 驱动：`queue_jobs` 表、CreateTable/DropTable（适配 database.Schema）、条件 UPDATE 原子 Reserve/Renew/Delete/Release、Bulk、Sizes、SQLite 测试；追加 TestDriverLease 的 database 断言；同步 `examples/queue` 可编译 | `queue/database.go`、`queue/schema.go`、`queue/database_test.go`、`examples/queue/**/*.go` | T30–T33、T17、T19 | `go test -count=1 -v ./queue -run '^(TestDatabaseDriver\|TestDriverLease)$'`；`go test -race -count=1 ./queue`；`go build -o /dev/null ./examples/queue` | 已完成 |

### 阶段 5：schedule / auth / filesystem / console

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T35 | schedule 核心：ConfigFromEnv/New/Check、5 段 cron 解析与表达式、快捷频率/时间窗口/环境/条件、任务最终名合法唯一校验（Exec 路径需显式 Name） | `schedule/config.go`、`schedule/schedule.go`、`schedule/task.go`、`schedule/cron.go`、对应测试 | T01、T02 | `go test -count=1 -v ./schedule -run '^(TestConfig\|TestCron\|TestFrequencies\|TestConstraints\|TestCheck)$'` | 已完成 |
| T36 | schedule 执行：Call/Job/Exec、Task Timeout、异步/同步屏障、Run/RunAt 并发等待、钩子顺序/panic/错误汇总、Exec WorkDir/4KiB 截断/取消；同步 `examples/schedule` 可编译 | `schedule/run.go`、`schedule/task.go`、对应测试、`examples/schedule/main.go` | T35、T03、T05 | `go test -count=1 -v ./schedule -run '^(TestRun\|TestRunMode\|TestJobTask\|TestExec\|TestHooks\|TestTimeoutPanic\|TestTimezone)$'`；`go build -o /dev/null ./examples/schedule` | 已完成 |
| T37 | schedule 分布式锁：`Locker` 接口、Redis Locker（token Lua Extend/Release）、分钟抢占 key 使用 RunAt now UTC、`WithoutOverlapping`/续租/释放/fail-closed 钩子语义 | `schedule/lock.go`、对应测试 | T36、T26 | `go test -count=1 -v ./schedule -run '^(TestMinuteClaim\|TestWithoutOverlapping\|TestRedisLocker)$'`；`go test -race -count=1 ./schedule` | 已完成 |
| T38 | auth 基础：`Authenticatable`/`HasPassword`、`Provider`/`LoginProvider`/`GORMProvider`（Validate/Find/FindByLogin）、密码 Helper、RefreshStore（Memory/Redis、Consume 原子）、JWTConfigFromEnv/默认值 | `auth/*.go`（按 `auth.md` 文件布局：`provider.go`/`password.go`/`refresh.go`/`jwt.go`/`context.go`/`errors.go`）、`auth/*_test.go` | T01、T02、T17、T24、T25 | `go test -count=1 -v ./auth -run '^(TestConfig\|TestValidate\|TestRefreshStore\|TestProvider\|TestPassword)$'` | 已完成 |
| T39 | auth JWT：`JWT[U]` Issue/Parse/Authenticate/Middleware、IssuePair/Refresh/Revoke、多 Guards claim 隔离、RefreshStore 一次性消费与错误包装；同步 `examples/auth` 手动注入接线并改用项目 logging 组件 | `auth/jwt.go`、`auth/refresh.go`、`auth/context.go`、`examples/auth/main.go`、`examples/auth/models.go`、对应测试 | T38、T09、T14 | `go test -count=1 -v ./auth -run '^(TestJWT\|TestMultiGuard\|TestRefresh\|TestRevoke\|TestMiddleware)$'`；`go test -race -count=1 ./auth`；`go build -o /dev/null ./examples/auth` | 已完成 |
| T40 | filesystem 核心：Config/Manager、磁盘继承/覆盖、Driver 注册表、Disk 前缀/路径校验/Exists/Size、local 驱动操作与原子写、Files/AllFiles/Directories、错误/日志/Close | `filesystem/config.go`、`filesystem/filesystem.go`、`filesystem/local.go`、对应测试 | T01、T03 | `go test -count=1 -v ./filesystem -run '^(TestConfig\|TestDriverRegistry\|TestOpenCleanup\|TestPaths\|TestLocal\|TestLocalDirectory\|TestLogging\|TestClose)$'` | 已完成 |
| T41 | filesystem S3 驱动：AWS SDK v2 Put/Get/Stream/Stat/Delete/Copy/Move/DeleteDirectory、URL/TemporaryURL、Prefix 不重复、PathStyle/Endpoint/自定义 URL；httptest 离线测试 + 可选 MinIO 集成 skip；同步 `examples/filesystem` 可编译 | `filesystem/s3.go`、`filesystem/s3_test.go` | T40 | `go test -count=1 -v ./filesystem -run '^(TestS3Unit\|TestS3Integration)$'`（`TestS3Integration` 未设 `TEST_S3_*` 时 skip 并注明）；`go build -o /dev/null ./examples/filesystem` | 已完成 |
| T42 | console 基础：`Command`/`Flagged`/`Context`、`Application` 注册校验、`help/list/--version`、flag 解析、退出码映射、输出/`Table` 左对齐、日志 ctx `component/command`、signal ctx 行为 | `console/console.go`、`console/context.go`、`console/errors.go`、对应测试 | T05 | `go test -count=1 -v ./console -run '^(TestRegister\|TestHelp\|TestFlags\|TestRun\|TestContext\|TestCommandExample)$'` | 已完成 |
| T43 | `console/commands` 基础命令：`HTTPServe(srv)` 与 `RouteList(r)`（Build 失败返回 error、过滤、表格字段/空值、HTTP 优雅停机） | `console/commands/serve.go`、`console/commands/route.go`、对应测试 | T42、T12、T14 | `go test -count=1 -v ./console/commands -run '^(TestServe\|TestRouteList\|TestTable)$'` | 已完成 |
| T44 | `console/commands` DB 命令：`DBMigrate/DBRollback/DBMigrateStatus/DBSeed`，固定输出格式、status 表字段、单 seeder 选择、错误传播 | `console/commands/db.go`、`console/commands/db_test.go` | T42、T21、T23 | `go test -count=1 -v ./console/commands -run '^TestDB$'` | 已完成 |
| T45 | `console/commands` queue/schedule 命令：`QueueWork` flags/once 输出/WorkerOptions、`ScheduleRun`/`ScheduleWork` 循环与取消；同步 `examples/console` 可编译 | `console/commands/queue.go`、`console/commands/schedule.go`、对应测试、`examples/console/**/*.go` | T42、T32、T34、T36、T37 | `go test -count=1 -v ./console/commands -run '^(TestQueue\|TestSchedule)$'`；`go build -o /dev/null ./examples/console` | 已完成 |

### 阶段 6：应用装配、示例校验与最终验收

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T46 | `examples/app/internal/application` 核心装配：`Options`、`Package`/`CommandPackage`、`New` 校验/Configure/Init/OnClose、`Run`、日志/全局 logger、核心里程碑、依赖校验（Seeders/Jobs/QueueEvents）；`Packages` 为空时不读外部配置（简单 API 由 T50 的 `TestSimpleAPIHelp` 验收） | `examples/app/internal/application/app.go`、`packages.go`、对应测试 | T01–T45 | `go test -count=1 -v ./examples/app/internal/application -run '^(TestOptionsWiring\|TestOptionsRequiresPackage\|TestPackages\|TestClose\|TestConfigErrors)$'` | 已完成 |
| T47 | 核心示例最终编译校验：只校验、不修改示例代码；确认 config/logging/i18n/validation/http/routing 示例全部可编译且不再使用标准库 `log`（`examples/http`、`examples/i18n`、`examples/routing`、`examples/validation` 已改项目 logging 组件）；失败回到对应模块任务修复并更新其验收 | `examples/{config,logging,i18n,validation,http,routing}/**/*.go` | T01–T16 | `go build ./examples/config ./examples/logging ./examples/i18n ./examples/validation ./examples/http ./examples/routing` | 已完成 |
| T48 | 后端示例最终编译校验：只校验、不修改示例代码；确认 database/redis/cache/queue/schedule/auth/filesystem/console 示例全部可编译且统一使用项目 logging 组件；失败回到对应模块任务修复并更新其验收 | `examples/{database,redis,cache,queue,schedule,auth,filesystem,console}/**/*.go` | T01–T45 | `go build ./examples/database ./examples/redis ./examples/cache ./examples/queue ./examples/schedule ./examples/auth ./examples/filesystem ./examples/console` | 已完成 |
| T49 | app 示例编译收敛：确保 `examples/app` 下的 application/routes/handler/model/seeders/migrations/commands/jobs/lang 全部与框架实现 API 一致并可编译 | `examples/app/**/*.go` | T46、T47、T48 | `go build ./examples/app/...` | 已完成 |
| T50 | app 业务链路测试：路由注册、手动 JWT guard 注入、`/auth/login` 登录→`/me`、用户创建/查询 cache、SQLite 迁移/Seeder、Queue 回调、最小环境变量与简单 API；必要时修正本示例代码 | `examples/app/**/*_test.go`、`examples/app/internal/routes/routes_test.go`（必要时修正示例代码） | T49 | `go test -count=1 -v ./examples/app -run '^(TestHTTPFlow\|TestDBCommands\|TestSimpleAPIHelp\|TestMinimalConfig)$'`；`go test -count=1 -v ./examples/app/internal/routes -run '^TestAuthOptional$'` | 已完成 |
| T51 | 单二进制命令 E2E：`serve`、`route:list`、`db:migrate`、`db:seed`、`db:migrate:status`、`queue:work --once`、`schedule:run`、`schedule:work`、`user:count`、`--help/list`、默认命令、退出码、优雅停机与资源清理；修复 `routing.New` 在 `gin.New()` 前设置 gin 模式，避免 `APP_DEBUG=false` 时 CLI 输出混入 GIN-debug 警告 | `examples/app/**/*_test.go`（必要时补测试 helper）、`routing/engine.go` | T50 | `go test -count=1 -v ./examples/app -run '^(TestSingleBinaryRoles\|TestDefaultCommands\|TestScheduleCommands\|TestShutdown)$'`；`go test -count=1 ./routing` | 已完成 |
| T52 | 全仓回归与收尾：运行 §6 全部最终验收命令；回填各设计文档实际变更并把 16 份设计文档状态改为 `已实现`；更新 `docs/tasks.md` 全部状态与文档头为 `已实现`；按 `config.md` 验收表核对示例 `.env.example` 最小化与各组件配置默认值测试；更新 `CHANGELOG.md`（不存在则创建，含版本变更/升级须知）；输出最终验收报告 | `docs/**`、`CHANGELOG.md` | T51 | 见 §6（全量测试/race/CGO/构建/vet/gofmt/CHANGELOG/文档状态/链接检查） | 已完成 |

### 阶段 7：新项目脚手架（scaffold）

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T53 | `scaffold` 生成器与最小模板：`Options`/`Result`/`Generate`；`_template/app` 最小骨架（`.env.example`、`.gitignore`、`cmd/app/main.go`、`internal/application/{app,packages}.go`、`internal/routes/routes.go`，`Packages` 为空 + `GET /ping`）；模块前缀替换、`APP_NAME` 替换、写 `go.mod`（module + go 1.27.3 + 可选 framework require）；目标目录不存在/空目录可用、文件/非空目录报错不写入；默认 `go mod tidy`、失败保留文件；从 `examples/scaffold/` 样板迁入正式包 | `scaffold/scaffold.go`、`scaffold/_template/app/**`、`scaffold/scaffold_test.go` | 无 | `go test -count=1 -v ./scaffold -run '^(TestGenerate\|TestGenerateErrors\|TestTemplate)$'` | 待开始 |
| T54 | `cmd/gsf` CLI：`console` 应用 `gsf` 注册 `new [--module path] [--no-tidy] <dir>`；缺/多位置参数返回 `Usagef`（退出码 2）；flag 解析；框架版本取 build info（`(devel)`/`+dirty` 传空）；成功输出 `created <dir> (<n> files)` 与下一步命令；`--help`/`--version`；删除样板 `examples/scaffold/`（模板已迁至 `scaffold/_template`） | `cmd/gsf/main.go`、`cmd/gsf/new.go`、`cmd/gsf/new_test.go`、删除 `examples/scaffold/**` | T53、T42 | `go test -count=1 -v ./cmd/gsf -run '^(TestNewCommand\|TestNewErrors\|TestVersion)$'`；`go build -o /dev/null ./cmd/gsf` | 待开始 |
| T55 | 生成项目 E2E 与文档收尾：临时目录生成最小项目 → 本地 `replace` → `go mod tidy` → `go build ./cmd/app`；无 `.env`/Redis 下 `./app --help` 成功、`./app serve` 响应 `GET /ping` 并 SIGTERM 优雅退出；模板 `internal/application` 与 `examples/app` 同源一致性断言；更新 `docs/scaffold.md` 状态 `已实现`、`docs/README.md`、`docs/app.md`（边界已改，核对）、`CHANGELOG.md`、`docs/tasks.md` 状态 | `scaffold/e2e_test.go`、`docs/scaffold.md`、`docs/app.md`、`docs/README.md`、`CHANGELOG.md`、`docs/tasks.md` | T53、T54 | `go test -count=1 -v ./scaffold -run '^TestGeneratedProject$'`；`go build -o /dev/null ./cmd/gsf`；`go vet ./scaffold ./cmd/gsf`；`test -z "$(gofmt -l .)"`；§6 文档链接检查命令 | 待开始 |

## 5. 任务执行时的审查点

每个任务完成后回复必须包含：

1. 本任务 ID 与行为（对应本文件行）；
2. 开工前对应设计文档状态已确认（每个模块首个任务），以及改动文件列表（不夹带无关文件）；
3. 实际执行的验收命令和关键输出（失败也照样贴）：必须包含 `-v` 输出中的 `=== RUN`、`PASS`/`SKIP` 行；0 个匹配测试或未实际运行即失败；
4. 与设计文档不一致的地方以及是否已修文档（设计文档修订先确认再改）；
5. 本任务未覆盖/跳过的用例及原因（例如外部 MySQL/PostgreSQL/Redis 集成测试需要环境变量）；
6. 下一任务建议；**等待用户说继续后才开始下一任务**。

## 6. T52 最终验收命令

```bash
go test -count=1 ./...
go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth
CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
test -z "$(gofmt -l .)"
test -s CHANGELOG.md
! grep -l '^> 状态：草稿' docs/*.md
python3 -c "import os,re,sys; bad=[(p,t) for r,_,fs in os.walk('docs') for f in fs if f.endswith('.md') for p in [os.path.join(r,f)] for s in [re.sub(r'\x60{3}.*?\x60{3}', '', open(p).read(), flags=re.S)] for s in [re.sub(r'\x60[^\x60\n]*\x60', '', s)] for t in re.findall(r'\]\(([^)#]+)', s) if not t.startswith(('http','mailto:')) and not os.path.exists(os.path.normpath(os.path.join(r,t)))]; print(bad); sys.exit(1 if bad else 0)"
```

## 7. 当前进度

- 设计文档：16 份模块文档均已实现（`config.md`、`logging.md`、`i18n.md`、`validation.md`、`web.md`、`routing.md`、`database.md`、`schema.md`、`redis.md`、`cache.md`、`queue.md`、`schedule.md`、`auth.md`、`filesystem.md`、`console.md`、`app.md`）
- 新需求 `scaffold.md`：按默认决策确认（Q-01～Q-06：命令名 `gsf`、最小可运行模板、`scaffold/_template/app` 内嵌、`--module` 默认目录名、默认 `go mod tidy`、`docs/app.md` 边界已改）；样板 `examples/scaffold/` 已按最小模板更新；任务 T53–T55 待开始
- 审查修订：已按 [`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md) 修订任务表（依赖、验收测试名、文件布局、示例收口、验收命令）
- 产品代码：**T01–T45 已完成**（`config.Env`、`config.AppFromEnv`、logging 配置/构造、`daily`/`single` 写入与清理、`Into`/`From`、`i18n.Translator`、`validation.Validator`、`InstallGin`/`Translate`、`web.Context`/`BizError`/`Wrap`/`WrapWith`/`WrapMiddleware`、统一封套与错误分类、`BindAndValid`、`Recovery`/`RequestID`/`AccessLog`/`BodyLimit`/`Timeout`/`Locale`、`CORSConfig`/`CORSConfigFromEnv`/`CORS`、`Config`/`ConfigFromEnv`/`ServerConfig`/`ServerConfigFromEnv`/`Server`/`Run`/`Serve`/`Shutdown`、`routing.New`/`Engine`/`RouterGroup`/`Route` 基础转发与作用域骨架、routing 注册/Build 校验/`URL`/`Routes`、参数约束 `Number`/`Alpha`/`AlphaNumeric`/`UUID`/`ULID`/`In`/`Matches`、组/路由 `Where` 覆盖与约束检查、`Timeout` 覆盖与清除、`Without` 命名中间件过滤与 Build 校验、`Resource` 5 个 CRUD 动作与参数校验、全局/前缀最长匹配 `Fallback`、默认 404/405 封套与 `Allow`、HTTP 200 封套与全局中间件、`examples/{validation,http,routing}` 改用项目 logging 组件、database 配置与管理器（`Config`/`ConfigFromEnv` 统一 `DB_*` 字段与多连接继承覆盖、DSN 内部生成、`Open`/`Manager`/`DB`/`Default`/`Names`/`Close`、SQLite 纯 Go 与 `:memory:` 单连接、校验与错误脱敏、gorm slog 日志适配与 `APP_DEBUG` 参数展开规则、App 时区 `NowFunc` 与 MySQL/PostgreSQL 每物理连接会话时区）、Schema 构建器建表（`NewSchema`/`Table`/`Column` 类型与修饰、三方言类型映射与 DDL、Create/DropTable/DropTableIfExists/RenameTable/TruncateTable、Comment 方言处理、标识符/字面量转义、SQLite AUTOINCREMENT 与校验错误）、Schema 变更与校验（`Schema.Table` 按调用顺序收集加/删/改列、改名、建删索引与表注释；`Change()` MySQL `MODIFY COLUMN` / PostgreSQL `ALTER COLUMN` 拆分语句 / SQLite `ErrUnsupported`；SQLite ADD COLUMN 静态限制；Create 索引列存在性校验；`Exec`/`DB`；`TestSchemaIntegration` 环境变量未设时 skip））、迁移（`Migration` 接口、`ErrIrreversible`、`Register` 注册表与使用前校验、`schema_migrations` 首次自动建表、按 ID 排序、`Migrate` 单次 batch/失败即停保留已完成记录、`Rollback` 最后一批逆序/失败即停/未登记 ID 报错、`MigrateStatus` 已登记迁移状态、包内 `resetRegistryForTest` 测试隔离、示例 `CreateUsers`/`AddPhoneToUsers` 迁移集成测试）、Faker 与泛型 `Factory[T]`（`NewFaker(seed)` 与 `Name`/`Email`/`Mobile`/`Int`/`Bool`/`String`，互斥锁并发安全、同 seed 序列可复现；`NewFactory` 随机 seed、`WithSeed`/`WithFaker`/`State` 返回副本且不改原工厂、`Make`/`MakeMany` 不写库、`Create` 回填主键、`CreateMany` 批量写入、`n <= 0` 返回空切片且不访问数据库、gorm 错误透传）、填充（`Seeder` 接口 `Name`/`Run`、`Seed` 校验阶段先收集全部名称并拒绝 nil/空名/重名、按传入顺序执行遇错即停并包装 seeder 名、不自动开事务、不记录执行状态、可单传一个 seeder 按 `Name` 筛选执行、`examples/database` 已同步可编译）、redis 配置与连接管理器（`redis.Config`/`ConnectionConfig`/`ConfigFromEnv` 单连接 `default` 与 `REDIS_CONNECTIONS` 多连接继承覆盖、standalone/sentinel/cluster 校验与连接名规则、`Open` 按名创建并 Ping 全部连接失败关闭已建连接、`Manager` `Default`/`Client`/`Names`/`DefaultName`/`Close` 幂等合并错误、`Client` `Raw`/`Ping`/`Close`、slog Hook 错误/慢/调试日志与密码/value 脱敏、go-redis 身份与维护通知握手禁用）、redis 客户端封装（Strings/Hash/Set/ZSet/List 常用命令统一加前缀与 `ErrNotFound`/TTL 例外、`Client.Key` prefix 归一与去重、`Scan` 迭代器按相对 pattern 扫描并剥离前缀、包级泛型 `GetJSON`/`SetJSON`）、redis 原子能力（`Client.Lock` 随机 token + `SET NX PX`/Lua token 校验 `Extend`/`Release`、`Client.Eval` key 自动前缀、`Script`/`NewScript`/`RunScript` EVALSHA→EVAL 回退与缓存复用、nil/空脚本校验；`examples/redis` 可编译）、cache 核心（`Config`/`ConfigFromEnv` 默认 `memory` 与 `APP_NAME`/`app` 前缀回退、`Store` 接口、驱动注册表含内置名字保留与并发安全、`Cache`/`New`/`Open` 前缀规整、泛型 `Get/Put/Pull/Remember` 与 `PutForever`/`RememberForever`、singleflight 合并与 loader panic 恢复、`MemoryStore` 惰性过期/原子 Pull/Increment/按前缀清理、错误日志 `component=cache` 不含 value）、cache RedisStore（内置 redis 驱动按 `CACHE_REDIS_CONNECTION` 取 `redis.Manager` 连接、`NewRedis` 复用 `*redis.Client`、Get/Put/Delete、Lua 原子 Pull 与 Increment TTL 规则、非整数/溢出映射 `ErrInvalidCounter`、Scan 逐 key Delete 清前缀且不产生跨槽批量 DEL、nil client/Redis 错误传播、`TestAtomic` 追加 RedisStore 断言）、cache FileStore（内置 file 驱动按 `CACHE_FILE_PATH` 创建目录、SHA-256 hex 文件名与 `CFS1` 记录头保存 key/过期时间/值、`0600` 文件权限、同目录临时文件+rename 原子写、进程内互斥锁+`<root>/.lock` 全局文件锁与 ctx 取消等待、Get/Pull 惰性过期删除、Increment 十进制 ASCII 与 TTL 规则、ClearPrefix 仅清理本文件格式且忽略 `.lock`/临时/无关文件、损坏文件报错、两个 FileStore 实例并发 Increment 不丢更新；`TestAtomic` 追加 FileStore 断言；`examples/cache` 可编译）、queue 核心（`Config`/`ConfigFromEnv` 10 个 `QUEUE_*` 键与默认值、`Open` 配置/作业校验汇总与空队列规范 `default`、作业值与指针按结构体类型登记/默认类型名/`JobName`/`JobOptions` DLQ 冲突校验、`Envelope` 与 crypto/rand 32 位小写 hex 作业 ID、`Dispatch` 队列优先级 `OnQueue` > `JobOptions.Queue` > `Config.Queue` 与 DLQ 拒绝、`OnQueue`/`Delay` 与 `On*` 回调返回副本不可变、`Bulk` 驱动 `BulkPusher` 按队列分组与 1000 分批/回退逐个 `Push`、`Clear`/`Sizes`/`ErrUnsupported`、驱动注册表自定义驱动与内置 `redis`/`database` 名称保留、并发注册安全、fake driver 测试）、queue Worker 基本执行（`Worker`/`WorkerOptions`/`WithOptions` 副本与负值校验、`q.Worker` 队列列表默认、`Work` Reserve/解码后计算 `JobOptions`/Options 优先级 WorkerOptions > JobOptions > Config、Timeout 与仅使用 `WithoutCancel` 30s settle 的 Delete/Release、panic recover 与超时结算、Attempts/Backoff 重试与最终失败删除、未注册/不可读 payload 永久失败、Outcome 与 lease_lost 判定、`Run` 轮询/Reserve 错误 warn 重试/取消后退出 nil、任务 ctx 经 `logging.Into` 带 component=queue/job/id/queue/attempt、fake driver 测试）、queue Worker 完整语义（DLQ 强制规则不解析/不执行/不触发回调并优先 Failer/Delete、永久失败写 DeadLetter JSON（原 job ID 保留、新传输 ID）后 Delete、Push 失败不删原任务、DLQ 关闭退回 Failer/Delete、不可读 payload/未知作业写入死信、`RetryDeadLetters` 新 ID/新 DispatchedAt 重放原队列并支持 limit/空队列/目标 DLQ 校验/释放与删除结算错误、心跳 Renew 固定间隔与 false 后停止/错误继续、OnSuccess/OnFailure/OnRetry/OnDeadLetter 在 settle 后按序触发且 panic recover、回调 ctx 使用 WithoutCancel 并带任务 logger、lease_lost 时不触发对应事件、`TestDeadLetter`/`TestHeartbeat`/`TestEvents` 覆盖）、queue Redis 驱动（内置 redis 工厂按 `QUEUE_REDIS_CONNECTION` 取 `redis.Manager` 连接、`NewRedisDriver` 复用 `*redis.Client`、Lua 原子 Push/PushBulk/Reserve/Renew/Delete/Release/Clear/Sizes、`queues:{name}:available|delayed|reserved|payloads|attempts` key 布局与 hash tag、到期 delayed 每次最多 100 迁移与过期 reserved 回收、attempts 递增与 Release 保留、租约校验与过期 false、BulkPusher 1000 分批、Sizer 计数、连接 key 前缀、nil client 错误、miniredis 测试与 `TestDriverLease` Redis 断言）、queue Database 驱动（内置 database 工厂按 `QUEUE_DB_CONNECTION` 取 `database.Manager` 连接、`NewDatabaseDriver` 复用 `*gorm.DB`、`CreateTable`/`DropTable` 用 `database.Schema` 生成三方言 DDL 与注释索引、`queue_jobs` 表结构与条件 UPDATE 原子 Reserve/Renew/Delete/Release、`attempts` 递增与 Release 保留、lease 校验与过期 false、BulkPusher 每批 500 行事务与失败批次回滚、Sizer 条件聚合、Clear 按队列删除、表名/空库校验、SQLite 测试与 `TestDriverLease` database 断言、`examples/queue` 同步并可编译）、schedule 核心（`Config`/`ConfigFromEnv` 读取全局 `APP_TIMEZONE`/`APP_ENV` 与 `SCHEDULE_TIMEOUT`/`SCHEDULE_WORK_DIR`/`SCHEDULE_LOCK_PREFIX` 默认值、`New` 时区/PRC 归一/负超时校验与默认 Logger/Now；`Schedule` `Call`/`Job`/`Exec`/`Check`/`Tasks`、`Task` 链式频率方法/`Cron`/`At`/`DailyAt`/`Daily`/`Days`/`Weekdays`/`Weekends`/`WeeklyOn`/`MonthlyOn`、约束 `Between`/`UnlessBetween` 跨午夜/`Environments`/`When`/`Skip` 与按序求值、`Timezone`/`Timeout`/`OnQueue`/`WithoutOverlapping*`/`Async`/`Sync`/钩子注册；5 段 cron 解析 `*`/步长/区间/列表/月份与星期名/0 与 7 周日/DOM 与 DOW 同时受限 OR；最终任务名校验 `[A-Za-z0-9._-]+` 唯一性与 Exec 路径显式 Name、Job 需要 `Config.Queue` 与 `queue.Handler`、`WithoutOverlapping*` 需要 `Config.Locker`、`Check` 汇总所有任务错误；`TaskInfo`/`Result` 与 `Locker`/`Lock` 接口、schedule 执行（`Run`/`RunAt` 先 `Check` 再按注册顺序调度、默认 Async 并发与 Sync 主协程屏障、失败 errors.Join 汇总、同一分钟重复执行且不补跑；任务超时 `Task.Timeout` > `Config.Timeout`/0 不限、Call/Job/Exec 超时与 panic recover；Exec 用 `CommandContext` 不经 shell、WorkDir、继承环境变量、成功输出到 Output、失败 combined output 最后 4KiB 截断、取消/超时终止进程；Job 经 `Config.Queue` 或 `OnQueue` 派发且不等待 worker；Before/After/OnSuccess/OnFailure 同步按注册顺序、钩子 panic recover、钩子错误汇总但不改 Result.Err、钩子 ctx 用 WithoutCancel 并带 task logger；`component=schedule`/`task` 生命周期日志；`examples/schedule` 可编译）、schedule 分布式锁（`Locker`/`Lock` 接口与 `NewRedisLocker` 复用 `redis.Client.Lock` 连接前缀、分钟抢占 key `<LockPrefix>:minute:<task>:<UTC YYYYMMDDHHMM>` TTL 2m 不释放、`WithoutOverlapping` key `<LockPrefix>:overlap:<task>` 默认 24h、d/2 续租与 WithoutCancel 上下文、任务结束/失败/超时/panic 后 Release、acquire 错误 fail-closed 触发 After/OnFailure、跳过 reason claimed/overlapping、Extend/Release false 仅 warn；Redis 锁适配器 token Lua Extend/Release 与过期重用）、auth 基础（`Authenticatable`/`HasPassword`、`Provider`/`LoginProvider`/`GORMProvider` Validate/Find/FindByLogin 与标识符列校验、`HashPassword`/`CheckPassword` bcrypt 与 nil/空 hash ErrInvalidCredentials、`RefreshStore` 接口与 `NewMemoryRefreshStore`/`NewRedisRefreshStore`（key `auth:refresh:<guard>:<hash>`、JSON `user_id`、GetDel 原子 Consume、惰性过期、Redis 错误传播）、`JWTConfig`/`JWTConfigFromEnv` 全局与 `JWT_<NAME>_*` 覆盖/guard 归一/issuer APP_NAME 回退/缺 secret 通过 `env.Require` 记录/非法与负 TTL 通过 `config.Env.AddError` 记入 env.Err 并回退默认、`JWT[U].Validate` 校验名称/secret 长度/Provider/TTL 并调用 Provider.Validate；`config.Env.AddError` 补充辅助）、auth JWT（`JWT[U]` HS256 `Issue`/`Parse` 手动校验 sub/guard/iss/exp、`IssuePair`/`Refresh`/`Revoke` 与一次性 refresh 轮换、`RefreshStore=nil` 返回 ErrRefreshDisabled、刷新消费失败/用户删除错误包装、Access 与 Refresh TTL 秒数、TokenPair、`Authenticate` 默认 Bearer/自定义 `Extract`、`Middleware` 固定 40100 返回与 Abort、`User`/`UserFrom`/`auth_guard`/数字 `user_id` 上下文、`examples/auth` 同步并使用项目 logging 组件）、filesystem 核心（`Config`/`DiskConfig`/`ConfigFromEnv` 读取 `FILESYSTEM_DISKS` 与公共基配置/`FILESYSTEM_<NAME>_*` 覆盖和默认值；`Open` 校验磁盘名/驱动/前缀、`RegisterDriver` 注册表与 `DriverContext`、内置 `local` 名称保留、失败逆序关闭 `io.Closer` 并 join 错误；`Manager` `Default`/`Disk`/`Names`/`Close` 幂等；`Disk` 路径规整与非法路径拒绝、Prefix 拼接与列表剥离、`Exists`/`Size`/`LastModified`/`Stat` 与错误包装/日志 `component=filesystem` 且不记录内容；local 驱动 `Put`/`PutStream` 临时文件+rename 原子写与 `0644`、`Get`/`GetStream`/`Stat`/`Delete`/`Copy`/`Move`、`MakeDirectory`/`DeleteDirectory`、`Files`/`AllFiles`/`Directories` 与取消感知、`URL` 逐段转义/`TemporaryURL` 返回 `ErrUnsupported`）、filesystem S3 驱动（内置 `s3` 注册与配置校验、静态凭据/AWS 默认凭据链、Endpoint 与 PathStyle、`Put`/`Get`/`GetStream`/`Stat`/`Delete`/`Copy`/`Move`/`MakeDirectory`/`DeleteDirectory`、`PutStream` 经 `manager.Uploader`、`NoSuchKey`/`NotFound`/404 映射 `ErrNotFound`、按 1000/批分页删除、`Files`/`AllFiles`/`Directories` 跳过 `/` 占位并去前缀、`URL` 自定义/PathStyle/虚拟主机/默认 AWS、SigV4 `TemporaryURL` TTL 1s–7d、httptest 离线 stub 与 `TEST_S3_*` 集成 skip））、console 基础（`Command`/`Flagged`/`Context`、`Application` `New` 默认值与 `Register` 整批校验（nil/空名/非法名/重复/保留名 `help`/`list` 原子拒绝）、`SetIO` nil 回退 os 流、`Execute` 内置 `help`/`list`/`--version` 与命令 `flag.FlagSet` 解析（`-h/--help` 用法、未知 flag/非法值 `UsageError`、命令未实现 `Flagged` 显示 `无`）、`Run` 退出码映射（0/1/2/130/`ExitError`）与错误单次打印、`Context` Args/Arg/NArg/Stdin/Stdout/Stderr/Line/Linef/Error/Errorf/`Table` 左对齐两空格与列补齐裁剪、命令 ctx 注入 `component=console`/`command=<name>` logger、`signal.NotifyContext` 取消返回 130 不打印；`examples/console` 可编译）、console commands 基础（`HTTPServe(srv)` 命令 `serve` 转发 `web.Server.Run(ctx)`、ctx 取消后等待在途请求并优雅停机返回 nil、监听错误/nil server 返回 error；`RouteList(r)` 命令 `route:list` 先 `Engine.Build()`（失败返回原始错误、退出码 1）再读 `Routes()`，`Table` 输出 `METHOD PATH NAME MIDDLEWARE`，多方法 `,` 连接、ANY/空方法 `*`、空 NAME/MIDDLEWARE `-`，支持 `--path` 子串、`--name` 子串、`--method` 大小写不敏感精确匹配，无匹配仅输出表头并返回 nil））、console commands DB（`DBMigrate` 命令 `db:migrate` 调 `database.Migrate` 成功输出 `migrate: ok`；`DBRollback` 命令 `db:migrate:rollback` 调 `database.Rollback` 成功输出 `rollback: ok`；`DBMigrateStatus` 命令 `db:migrate:status` 调 `database.MigrateStatus` 用 `Table` 输出 `ID STATUS BATCH APPLIED_AT`，已应用 `applied/<n>/RFC3339`、未应用 `pending/-/-`；`DBSeed` 命令 `db:seed [name]` 无参数调 `database.Seed` 全部执行并输出 `seed: ok (<N>)`，单参数按 `Name()` 筛选只执行匹配 seeder（输出 `seed: ok (1)`，未知名称返回 error），多余参数返回 `Usagef`；nil DB 与 seeder 错误原样传播，`TestDB` 覆盖 SQLite 迁移/状态/回滚流程与 seeder 选择））、console commands queue/schedule（`QueueWork(q, defaultQueues...)` 命令 `queue:work` 支持 `--queue` 逗号列表去空项并回退 `defaultQueues`/`q.Worker()` 默认队列、`--once` 调 `Work` 输出固定行 `processed/id/job/queue/attempts/outcome/err`（空值 `-`，`Work` 错误返回）、`--tries/--timeout/--backoff/--sleep` 映射 `WorkerOptions`（0 继承、负数/非法 duration 为用法错误）、非 once 调 `Worker.Run(ctx)`；`ScheduleRun(s)` 命令 `schedule:run` 先 `Check` 再 `Run(ctx)` 且错误原样返回、输出保持安静；`ScheduleWork(s)` 命令 `schedule:work` 先 `Check` 再按整分钟对齐循环执行 `Run(ctx)` 直至 ctx 取消；`examples/console` 更新注释并可编译））
- 产品代码：**T46 已完成**（`examples/app/internal/application` 核心装配：`Options`/`Package`/`CommandPackage`、`New` 先校验包列表与 Seeders/Jobs/QueueEvents 依赖再统一 Configure→一次 `env.Err()`→按列表顺序 Init、失败路径按关闭栈逆序清理、`OnClose`/`Close` 幂等与错误汇总、`Run` 设置全局 logger 并在返回前关闭资源、`Packages` 为空不读取外部模块配置；新增 `app_test.go` 覆盖 `TestOptionsWiring`/`TestOptionsRequiresPackage`/`TestPackages`/`TestClose`/`TestConfigErrors`）
- 产品代码：**T47 已完成**（核心示例最终编译校验：`go build ./examples/config ./examples/logging ./examples/i18n ./examples/validation ./examples/http ./examples/routing` 通过；六个示例 `*.go` 无标准库 `log` 导入/调用）
- 产品代码：**T48 已完成**（后端示例最终编译校验：`go build ./examples/database ./examples/redis ./examples/cache ./examples/queue ./examples/schedule ./examples/auth ./examples/filesystem ./examples/console` 通过；八个示例 `*.go` 无标准库 `log` 导入/调用）
- 产品代码：**T49 已完成**（`go build ./examples/app/...` 通过；移除 `cmd/app/main.go` 中“尚未实现不能编译”的过期说明；示例无标准库 `log`）
- 产品代码：**T50 已完成**（新增 `examples/app/app_test.go` 与 `examples/app/internal/routes/routes_test.go`：`TestHTTPFlow` 覆盖种子登录→`/me`、鉴权 40100、用户校验/开库/密码哈希、欢迎邮件入队与 Worker 消费及 QueueEvents 回调、用户查询缓存命中、非数字 id 40400 与不存在 40400；`TestDBCommands` 覆盖 SQLite 迁移重复执行、状态表、全部与指定 Seeder；`TestSimpleAPIHelp` 覆盖空 Packages 简单 API `/ping` 与最小命令表；`TestMinimalConfig` 校验 `.env.example` 最小键并用临时目录启动完整示例；`TestAuthOptional` 覆盖缺包/缺 Redis/缺或短 `JWT_SECRET` 启动错误、无路由不要求 JWT、手动 guard 注册登录与受保护 `/me` 路由）
- 产品代码：**T51 已完成**（新增 `examples/app/e2e_test.go` 编译并执行真实 `./cmd/app` 二进制：`TestSingleBinaryRoles` 覆盖 route:list、db:migrate、db:seed、db:migrate:status、user:count、queue:work --once 及欢迎邮件 handler 日志；`TestDefaultCommands` 覆盖 `--help`/`list`/`help db:seed`/`--version`、未知命令退出码 2 与无参数默认 serve；`TestScheduleCommands` 覆盖 schedule:run 心跳执行与 schedule:work SIGTERM 退出；`TestShutdown` 覆盖显式 serve、SIGTERM 优雅停机、端口关闭、日志关闭记录与 SQLite 文件存在；修复 `routing.New` 先设置 gin 模式再 `gin.New()`，避免 `APP_DEBUG=false` 时 CLI 输出混入 GIN-debug 警告）
- 产品代码：**T52 已完成**（16 份设计文档与 `docs/tasks.md` 状态改为 `已实现`；新增 `CHANGELOG.md` 1.0.0；核对全部示例 `.env.example` 最小化并修正 `i18n`/`validation` 默认值注释；修正 §6 文档链接检查忽略行内代码与代码块；§6 全量测试、race、CGO_ENABLED=0、Linux 构建、vet、gofmt、CHANGELOG、状态与链接检查全部通过）
- 收尾完成：T01–T52 全部任务已完成。
