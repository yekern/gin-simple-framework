# 任务计划审查：docs/tasks.md

> 状态：已确认｜日期：2026-12-22
> 审查对象：[`docs/tasks.md`](../../tasks.md)（草稿，2026-12-22）
> 基线：`docs/` 16 份模块设计（均为草稿）、`examples/` 目标用法示例（当前不可编译）
> 结论：任务顺序基本合理（无环、无后置依赖），但**验收线、依赖元数据、文件布局、示例收口**有实质冲突，需先修订任务表再执行 T01。本快照只读，不复改任务文件。

## 1. 总评

| 维度 | 判定 | 说明 |
|---|---|---|
| 规划覆盖 | 基本合理 | 52 个任务覆盖 16 份模块设计，分 7 个阶段，模块无遗漏 |
| 任务链条 | 合理但依赖元数据不全 | 依赖图无环，所有依赖指向更小 ID；3 个入口（T01/T06/T42）；最长链 12 个任务；8 个任务缺依赖声明（9 条边，§2.2） |
| 任务周期 | 未量化 | 无工期/工作量/排期；执行规则强制每个任务停下等确认 → 52 轮确认，3 个入口也无法并行 |
| 冲突 | 有，需先修 | 14 组文件布局与设计文档不一致；多个任务验收测试名与设计文档不一致；T47/T48 与自身 §1 原则及“示例优先”决策冲突；4 个示例仍用标准库 log |
| 任务验收 | **不合理（P0）** | `go test -run` 0 命中仍退出 0，且无 `-count=1`、测试名漂移 → “验收通过”可能没跑任何测试；设计要求的 `-race`、`CGO_ENABLED=0`、schema/S3 用例未进入验收命令；T52 含“人工检查” |
| 设计文档状态 | 阻塞实现前置 | 16 份设计与 tasks.md 全是 `草稿`，均有“待确认（默认值）”；tasks.md 计划直接开始 T01，缺设计确认关口 |

## 2. 任务链条与依赖

### 2.1 链条形态

- 入口（无依赖）：T01、T06、T42。
- 阶段 0–5 按模块分组，阶段 6（T46–T52）汇合。
- 最长依赖链（12 个任务）：`T06 → T07 → T08 → T13 → T14 → T15 → T16 → T46 → T49 → T50 → T51 → T52`。
- 另一条等长链：`T01 → T02 → T17 → T19 → T20 → T21 → T44 → T46 → T49 → T50 → T51 → T52`。
- 依赖方向检查：52 个任务无环，且所有显式依赖 ID 都小于任务自身 ID；按当前严格串行规则不会出现编译顺序问题。依赖列的真正作用是并行化/恢复执行时的约束，因此 §2.2 是元数据缺陷，不会在串行下立即卡住，但会误导后续拆分与并行。

### 2.2 缺失依赖（证据）

| 任务 | 缺 | 依据 |
|---|---|---|
| T03 | T02 | `logging.ConfigFromEnv` 读 `APP_TIMEZONE`（经 `config.AppFromEnv`），`logging.md:58,78` |
| T24 | T02 | `redis.ConfigFromEnv` 读 `APP_DEBUG`（经 `config.AppFromEnv`），`redis.md:83,103` |
| T27 | T02 | `cache.ConfigFromEnv` 默认前缀取 `APP_NAME`，`cache.md:93,100` |
| T38 | T02、T17 | `JWTConfigFromEnv` 默认 issuer 取 `APP_NAME`（`auth.md:183`）；`GORMProvider` 用来自 `database.Manager` 的 `*gorm.DB`（`auth.md:31,235`），SQLite 验收需 database 打开逻辑 |
| T28 | T26 | RedisStore 的 Pull/Increment 经 `client.Eval` 执行 Lua（`cache.md:255-257`），Eval/Script 在 T26 |
| T31、T32 | T05 | worker 与事件回调用 `logging.Into/From`（`queue.md:432,451`） |
| T42 | T05 | console 执行前 `logging.Into(ctx, ...)`（`console.md:274,319`），验收也含 `TestContext` |

> 注：T03 未声明 T02 时，按串行序号 T02 仍在 T03 前执行，不会实际卡住；但 T03 的“依赖”列不成立。其余同理。

### 2.3 依赖写法

- T46 写 `T01–T45`、T47/T48 写 `T01–T16`/`T01–T45`、T52 写 `T51、T01–T51`：区间依赖让依赖图无法直接机器校验；T52 的 `T01–T51` 已被 `T51` 链式覆盖，冗余。
- T50 依赖 `T49、T39、T21、T23、T32、T34、T36、T37`：T49 已传递依赖 T46→T01–T45，后 6 项冗余；保留可读性可以，但应知道不是最小依赖。

## 3. 冲突项

### 3.1 文件布局冲突（tasks.md“主要文件” vs 设计文档「文件布局」）

| 任务 | tasks.md 写法 | 设计文档 | 依据 |
|---|---|---|---|
| T02 | `config/app.go` | `config/env.go`（未列 app.go） | `config.md` 文件布局 |
| T03/T04/T05 | `logging/logger.go`、`rotate.go`、`context.go` | `logging/config.go`、`logging.go`、`writer.go` | `logging.md` 文件布局 |
| T08 | `validation/gin.go` | `validation/validation.go`（InstallGin/Translate） | `validation.md` 文件布局 |
| T14 | `routing/table.go`、`routing/build.go` | `routing/engine.go`（Build/URL/Routes） | `routing.md` 文件布局 |
| T16 | `routing/fallback.go` | `routing/engine.go`、`group.go` | `routing.md` 文件布局 |
| T17/T18 | `database/manager.go`、`database/timezone.go` | `database/open.go`（Manager/Open/时区） | `database.md:449` |
| T20 | `database/schema_alter.go` | `database/schema.go` | `schema.md` 文件布局 |
| T22/T23 | `database/faker.go`、`database/seeder.go` | `database/factory.go`、`database/seed.go` | `database.md` 文件布局 |
| T25/T26 | `redis/json.go`、`redis/script.go` | `redis/client.go`、`redis/lock.go` | `redis.md` 文件布局 |
| T30/T32 | `queue/envelope.go`、`queue/dlq.go`、`queue/events.go` | `queue/queue.go`、`queue/worker.go` | `queue.md` 文件布局 |
| T33/T34 | `queue/driver_redis.go`、`queue/driver_database.go` | `queue/redis.go`、`queue/database.go` | `queue.md` 文件布局 |
| T37 | `schedule/locker.go`、`schedule/redis_locker.go` | `schedule/lock.go` | `schedule.md` 文件布局 |
| T39 | `auth/middleware.go` | `auth/jwt.go`（Middleware 在 jwt.go） | `auth.md:387` |
| T43 | `console/commands/route_list.go` | `console/commands/route.go` | `console.md:292` |

处理：保持单一事实源——推荐设计文档拥有文件布局（实现前已确认），tasks.md 的“主要文件”改为引用设计文档章节或写设计文档中的文件名；若确实要拆文件，先改设计文档再写任务。

### 3.2 验收测试名冲突（导致验收可能 0 命中）

Go 的 `go test -run` 只做子串/正则匹配，**0 个匹配测试时退出码仍为 0**；无 `-count=1` 还会复用缓存。

- 任务表有、设计文档验收表没有的测试名：T02 `TestAppFromEnv`、T09 `TestSuccess`、T14 `TestRouter`、T19 `TestSchemaCreate`、T20 `TestSchemaAlter`、T45 `TestQueueWork`、T50 `TestAuthFlow`、T51 `TestBinaryE2E`。
- 典型 0 命中：
  - T02 `-run 'TestAppFromEnv|TestTimezone'` vs `config.md` 的 `TestApp`；
  - T19 `-run 'TestSchemaCreate|TestSchemaDialect'` vs `schema.md` 的 `TestSchemaSQL|TestSchemaSQLite|TestSchemaComments|TestSchemaEscaping`；
  - T45 `-run 'TestQueueWork|TestSchedule'` vs `console.md` 的 `TestQueue`；
  - T51 `-run TestBinaryE2E` vs `app.md` 的 `TestSingleBinaryRoles|TestDefaultCommands|TestMinimalConfig|TestScheduleCommands|TestShutdown`；
  - T39 `TestGuards` vs `auth.md` 的 `TestMultiGuard`。
- 设计文档有、任何任务切片验收都没覆盖的测试名：
  - logging：`TestFileNaming`、`TestFallback`、`TestTimezone`
  - validation：`TestRules`、`TestLocale`
  - web：`TestContext`、`TestValidation`、`TestLimitTimeout`
  - routing：`TestEngineMethods`、`TestNamedRoutes`
  - database：`TestDSN`、`TestOpenValidation`、`TestManager`、`TestManagerFailures`、`TestSchemaSQL`、`TestSchemaSQLite`、`TestSchemaComments`、`TestSchemaEscaping`、`TestSchemaIntegration`、`TestSchemaMigration`
  - redis：`TestManager`、`TestModes`、`TestCollections`
  - cache：`TestAtomic`、`TestLog`
  - queue：`TestOpen`、`TestDriverRegistry`、`TestLogging`
  - schedule：`TestConfig`、`TestFrequencies`、`TestJobTask`、`TestTimezone`
  - auth：`TestValidate`、`TestMultiGuard`、`TestRevoke`
  - filesystem：`TestPaths`、`TestLogging`、`TestClose`、`TestOpenCleanup`（`TestS3Integration` 未进入命令）
  - console：`TestFlags`、`TestContext`、`TestCommandExample`
  - app：`TestDefaultCommands`、`TestMinimalConfig`、`TestShutdown`、`TestScheduleCommands`、`TestSingleBinaryRoles`、`TestAuthOptional`、`TestConfigErrors`
- 修复方向：设计文档「验收」表拥有测试名这一事实；tasks.md 逐任务验收引用设计文档对应行/测试名，不另造名字；命令加 `-count=1 -v`；DoD 增加“输出中必须有至少一个 `=== RUN` 且对应测试 PASS，0 个测试视为失败”。

### 3.3 示例收口与项目决策、原则冲突

- tasks.md §1 第 1 条要求“禁止把多个模块/多个行为合成一个无法定位问题的大提交”，但 T47 一次覆盖 6 个示例目录、T48 一次覆盖 9 个目录、T49 覆盖整个 app 示例；与自身原则冲突。建议合并进各模块任务（每个模块任务验收加 `go build ./examples/<module>`），或至少按示例目录拆任务。
- 项目约定“示例是交付物、跟随已定结构决策”“示例先写，再写实现”与 T47–T49 把示例修复推迟到全部框架实现之后冲突：T01–T45 期间示例一直不可编译，API 漂移只能在最后集中暴露。建议每模块完成时同步构建该模块示例，T47/T48 降级为“全示例最终编译校验”（只验收不改代码，或只保留确实未覆盖的目录）。
- 已存在的决策冲突：`examples/http/main.go`、`examples/i18n/main.go`、`examples/routing/main.go`、`examples/validation/main.go` 仍使用标准库 `"log"`/`log.Fatal`；项目约定应用代码与示例统一使用项目 logging 组件。T47 只写“修复导入/API 与设计文档不一致”，未明确替换标准库 logger，容易漏掉。
- 边界重叠：T39 行为写“手动注入示例接线”，主要文件只列 `auth/*.go`；若改 `examples/auth/main.go` 就与 T48 范围重叠。T50“必要时修正本示例代码”与 T49/T51 重叠。建议明确：模块任务不改 examples，样例统一由 T47–T49 处理；或模块任务负责自身示例并删掉对应 T47–T49 子项。

### 3.4 流程/契约冲突

- 16 份设计文档全为 `草稿`，且都带“待确认（默认值）”表；`doc-governance` 生命周期要求设计进入 `已确认` 后才冻结契约开始实现。tasks.md 写“用户确认本任务文档后，执行 T01”，缺设计确认关口。建议：开始每个模块第一个任务前先确认该模块设计（状态改 `已确认`），或在 tasks.md 增加“设计确认”前置步骤。
- T52 验收含“人工检查 `docs/README.md` 链接与任务状态”——违反项目已定规则“验收标准必须是具体可验证的断言，不能写 manual test”。应改成可执行检查脚本/命令，或拆成明确逐项断言。
- T52 的 `CHANGELOG.md（若创建）` 使交付物不确定；按全局规则 8 每个功能应有 1 条 CHANGELOG，建议改为明确要求（仓库无该文件则创建）。
- DoD 第 3 条“相关示例若在该任务范围内，已经能 go build”——“若在该任务范围内”给了跳过编译的出口，是示例收口冲突的根源之一；建议改成“每个模块任务必须在验收中构建对应示例”。
- 术语不一致：§1 说“一次只推进一个任务”，DoD/§5 说“片”；建议统一为“任务”或先定义“片 = 任务”。
- §6“当前进度”与总表状态重复（目前一致），与“任务状态以本文总表为唯一来源”存在漂移风险；建议 §6 只写阶段入口说明，不写状态。

## 4. 任务周期与执行节奏

- 任务表没有工期、工作量或日历排期，“周期”无法从文档量化。
- 若“周期”= 迭代节奏：当前规则是每个任务完成即停、等用户确认（§1、DoD 第 6 条），52 个任务 = 52 轮确认；连 3 个无依赖入口（T01/T06/T42）也被“一次只推进一个任务”串行化。最长关键路径 12 个任务。
- 建议（按风险偏好二选一）：
  - 保守：保持逐任务确认，但在概要中明确“52 轮确认、无并行”，避免误以为是按周排期；
  - 提效：改为按阶段（7 个阶段）或每 3–5 个任务一个检查点；阶段内允许无依赖任务并行（T01/T06 可并行，T42 在 T05 后可与 T13 链并行）。代价是问题定位粒度变大，需要依赖表先修复（§2.2）。
- 颗粒度偏粗的任务（与 §1“一次构建一个小任务”不完全一致）：T17（配置+多连接+SQLite+管理器+Ping）、T19–T21（schema+alter+migration）、T30（queue config+registry+envelope+dispatch+bulk+events）、T32（DLQ+heartbeat+events+retry）、T38（provider+GORM+password+refresh store+config）、T42（console 全部）、T46（app 全部装配）。可拆细，或至少在行为切片→测试名上建立逐项映射。

## 5. 验收修复清单（建议直接改 tasks.md）

1. 先确认/冻结 16 份设计文档（至少每个模块首个任务前），并同步设计文档状态。
2. 统一测试名：以设计文档「验收」表为唯一来源，修正 T02/T09/T14/T19/T20/T45/T50/T51/T39 等命令及 §3.2 所有未覆盖项。
3. 所有 `go test` 验收加 `-count=1 -v`；DoD 增加“0 个匹配测试 = 失败”和“贴出 PASS/跳过用例”。
4. 补上设计文档要求但任务验收缺失的检查：
   - `go test -race ./logging ./redis ./cache ./queue ./schedule ./auth`（各模块任务或 T52）；
   - `CGO_ENABLED=0 go test ./database ./queue ./auth` 与 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`（`database.md` 验收）；
   - schema 集成与 comments/escaping/SQL 测试、S3 集成 skip 断言纳入对应任务（或明确 T52 执行）。
5. 对齐“主要文件”与设计文档文件布局（§3.1），或先改设计文档。
6. 修依赖列（§2.2），区间依赖写清楚；明确 T39/T50/T51 的范围归属。
7. 示例策略二选一：每模块任务构建对应示例并删掉 T47/T48 的大爆炸；或拆分 T47/T48，并明确 T47 包含把 4 个示例的标准库 log 换为项目 logging。
8. T52：把“人工检查”换成可执行命令；CHANGELOG 要求写死；补 `go test -race ./...`/构建检查（如不在各任务中做）。

## 6. 验收缺口速查（按任务）

| 任务 | 缺口 |
|---|---|
| T01/T02 | 0 命中风险（`TestAppFromEnv`）；`TestApp` 未覆盖；T01 命令含设计文档不存在的 `TestRequire` |
| T03–T05 | `TestFileNaming`、`TestFallback`、`TestTimezone` 未覆盖；无 `-race`；T03 命令含不存在的 `TestOutput` |
| T07/T08 | `TestRules`、`TestLocale` 未覆盖 |
| T09/T10 | 0 命中风险（`TestSuccess`/`TestBind` vs `TestValidation`/`TestContext`）；`TestLimitTimeout` 未覆盖；T10 写的 `TestBodyLimit`/`TestTimeout` 不匹配文档名 |
| T13–T16 | 0 命中风险（`TestRouter`）；`TestEngineMethods`、`TestNamedRoutes` 未覆盖（`TestConfigDebug` 由 T13 `TestConfig` 覆盖）；T16 含不存在的 `TestMatchHandle`/`TestBuildValidate` |
| T17–T23 | T17 漏 `TestDSN`/`TestOpenValidation`/`TestManager*`；T19/T20 测试名与 schema.md 全不匹配；缺 Comments/Escaping/SQL/SQLite/Integration/Migration；缺 CGO_ENABLED=0 |
| T24–T26 | T24 漏 `TestManager`/`TestModes`；T25 用 `TestHash/TestSet/TestZSet/TestList` 替代文档的 `TestCollections` → `TestCollections` 未跑 |
| T27–T29 | `TestAtomic`、`TestLog` 未覆盖；无 `-race` |
| T30–T34 | T30 漏 `TestOpen`/`TestDriverRegistry`；T32 用 `TestQueueEvents`/`TestRetryDeadLetters` 替代/新增，`TestLogging` 未覆盖；无 `-race` |
| T35–T37 | T35 漏 `TestConfig`/`TestFrequencies`；T36 漏 `TestJobTask`/`TestTimezone`；无 `-race` |
| T38/T39 | `TestValidate`、`TestRevoke`、`TestMultiGuard` 未覆盖（`TestGuards` 不匹配）；GORMProvider 缺 database 依赖；无 `-race` |
| T40/T41 | T40 漏 `TestPaths`/`TestLogging`/`TestClose`/`TestOpenCleanup`；T41 命令不含 `TestS3Integration`（无法验证 skip 行为） |
| T42–T45 | T42 漏 `TestFlags`/`TestContext`/`TestCommandExample`；T45 `TestQueueWork` vs 文档 `TestQueue` → 0 命中风险；缺 `TestTable` 对应文档命令 |
| T46–T52 | T46 漏 `TestConfigErrors`；T50 用 `TestAuthFlow` 而非 `TestAuthOptional`，`TestQueue` 无文档对应；T51 命令与文档全部不匹配（0 命中）；T52 缺 `-race`/CGO 检查，含“人工检查”与“若创建 CHANGELOG” |
