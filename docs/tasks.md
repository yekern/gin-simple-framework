# 分片实现任务计划

> 状态：已确认｜日期：2026-12-23
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（已完成模块均为 `已实现`；cookie/session/csrf/view 为 `已确认`，T103–T104 已完成，T105–T118 待实现）
> 已完成任务归档：[`archive/tasks-completed.md`](archive/tasks-completed.md)（T01–T102，阶段 0–19，只读）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> 当前阶段：**阶段 20（cookie）**进行中（T103–T104 已完成，T105 待开始）；阶段 21–23（session/csrf/view）已规划待开始；新阶段按依赖顺序追加到本文 §3 / §4，阶段完成后整段迁入归档
> 执行方式：一次只推进一个任务；完成并实际运行验收命令后停下，等待确认，不自动进入下一片
> 设计前置：每个模块的首个任务开工前，对应 `docs/<module>.md` 必须已从「草稿」确认到「已确认」（含默认值）；未确认不开始实现

## 1. 目的与范围

本任务文档把新需求的模块设计（`docs/<module>.md`）拆成可独立开发、可独立测试、可独立审查的行为切片。已完成阶段的任务表与历史进度记录归档在 [`archive/tasks-completed.md`](archive/tasks-completed.md)，只读；本文只保留执行规则、最终验收命令、未立项项与未完成任务。遵循：

- 一次构建一个小任务，禁止把多个模块/多个行为合成一个无法定位问题的大提交；
- 每个任务开工前先读本行行为、对应设计文档章节和验收命令；
- 每个任务完成后必须实际运行验收命令，把输出贴出来再停下；
- 验收命令统一带 `-count=1 -v`；`-run` 正则必须至少命中一个真实存在的测试（输出出现 `=== RUN`），**0 个匹配测试视为失败**，测试名不存在或不匹配同样视为失败；
- 外部环境集成用例（MySQL/PostgreSQL/Redis Sentinel/Cluster/S3/MinIO 等）仍需列入验收命令，未设环境变量时按设计文档 `Skip`，并在报告中逐条注明跳过；
- 设计文档要求的并发用例必须在对应任务验收中运行 `go test -race -count=1`；
- 依赖列中 `Txx–Tyy` 表示该区间内全部任务；`无` 表示无前置；
- 每个示例目录必须在任务验收中出现一次 `go build`（挂在它依赖的最后一个模块任务）；示例统一使用项目 logging 组件，不使用标准库 `log`；示例构建失败回到对应模块任务修复；
- 发现设计文档与实现不一致时，先修文档并确认，不在实现里静默改契约；
- 设计文档评审前置：每个模块的首个任务开始前，对应 `docs/<module>.md` 必须处于 `已确认`（含“待确认（默认值）”已确认）；实现完成时改 `已实现`；不得在草稿或未确认默认值上实现；
- 不顺手重构无关代码、不顺手升级依赖、不夹带未列入本任务的功能；
- 前一个任务未收口不并行开始下一个任务；需要扩大范围时先在本文件追加/拆分任务；
- 默认不执行 `git commit` / `git push`，除非用户明确要求；提交时只提交当前任务涉及的文件；
- 测试默认不依赖外部 MySQL/PostgreSQL/Redis：单元测试使用 SQLite（纯 Go）、miniredis、`httptest`、内存实现或 fake driver；真实服务集成测试用环境变量显式开启，未开启时允许 `Skip` 并在报告中注明“跳过”；
- 示例与实现同步收敛：模块任务收口时其覆盖的示例必须可编译。

## 2. 状态与完成定义（DoD）

状态只使用：`待开始` / `进行中` / `已完成` / `阻塞` / `取消`。

一个任务标记 `已完成` 必须同时满足：

1. 本任务行为已经实现，且没有超出该行范围；
2. 本行验收命令实际运行通过：命令带 `-count=1 -v`，输出中每个声明的测试名至少出现一次 `=== RUN` 且对应测试 PASS；跳过的外部环境用例以 `SKIP` 出现并在报告中逐条列出；**0 个匹配测试、测试名不存在或未实际运行，一律不算通过**（`go test` 退出 0 不代表通过）；
3. 本任务验收列中的示例构建命令 `go build` 通过；
4. 对应设计文档已同步（实现中发现需要修订时先改文档并确认）；对应模块设计文档状态与代码一致；
5. 已把状态改为 `已完成`，并在回复里贴出改动文件、实际执行的命令与关键输出（含 `PASS`/`SKIP` 行）；
6. 等待用户确认后再进入下一任务。

## 3. 阶段总览

已完成阶段：阶段 0–19（T01–T102），任务表与总览见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。

当前阶段：阶段 20（cookie）进行中；阶段 21–23（session/csrf/view）已规划待开始。新阶段按依赖顺序在此登记：

```text
阶段 20：cookie  —— T103 普通 Cookie/Jar/配置 → T104 签名/加密与错误 → T105 示例构建/文档/CHANGELOG
阶段 21：session —— T106 配置/数据/MemoryStore → T107 中间件生命周期 → T108 Flash/ID 轮换
                    → T109 DatabaseStore → T110 RedisStore → T111 示例/文档/CHANGELOG
阶段 22：csrf    —— T112 选项/构造/安全请求签发 → T113 非安全校验与表单恢复
                    → T114 Rotate → T115 示例/文档/CHANGELOG
阶段 23：view    —— T116 配置/扫描/独立编译布局 → T117 Render/Write/并发 → T118 示例/文档/CHANGELOG
```

## 4. 任务清单

当前未完成任务：阶段 20–23（cookie/session/csrf/view，T105–T118）。新阶段在此按顺序追加小节与表格，列固定为：

```text
| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
```

阶段全部完成后，把该阶段的标题、说明与任务表整段迁入 [`archive/tasks-completed.md`](archive/tasks-completed.md)，§3 只保留一行完成记录。

### 阶段 20：cookie（已确认，T103–T104 已完成，T105 待开始）

> 设计依据：[`cookie.md`](cookie.md)（`已确认`）。`cookie` 不进入 `app` 装配；普通/签名/加密 Cookie 显式选择；密钥 `COOKIE_KEY` + `COOKIE_PREVIOUS_KEYS`，签名 HMAC-SHA256、加密 AES-256-GCM，服务端校验内嵌过期时间。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T103 | `cookie.Config`/`DefaultConfig`/`ConfigFromEnv` 与 `cookie.New` 校验（7 个 `COOKIE_*` 键、路径 `/` 归一、SameSite 解析/回退、旧密钥无主密钥时记入 `env.Err()` 并忽略旧密钥、密钥长度与 `SameSite=None` 需 `Secure`、错误不含密钥值）；`Jar` 普通 Cookie 构造器 `Plain/Session/Forever/Forget`（默认属性、MaxAge 向上取整秒最少 1 秒、Expires、会话与 400 天、Forget 负 MaxAge+过去 Expires、可覆盖字段）；`Set/Delete/Get` 通过 `*web.Context` 读写普通 Cookie，缺失返回 `http.ErrNoCookie`，同一请求 Set 后 Get 仍读旧值 | `cookie/config.go`、`cookie/cookie.go`、`cookie/config_test.go`、`cookie/cookie_test.go` | 无 | `go test -count=1 -v ./cookie -run '^(TestConfig\|TestNew\|TestBuilders\|TestPlain)$'` | 已完成 |
| T104 | 签名与加密 Cookie：密钥派生（SHA-256 域分离）、HMAC-SHA256 签名、AES-256-GCM 随机 nonce + AAD 绑定 Cookie 名、`v1` 版本编解码、服务端过期校验、`COOKIE_PREVIOUS_KEYS` 轮换读取尝试全部密钥；`Signed/Encrypted/GetSigned/GetEncrypted` 与 `ErrInvalid`/`ErrExpired`/`ErrKeyMissing` 错误契约（缺 Cookie 为 `http.ErrNoCookie`；错误文本不含值/密钥/明文；包内可替换时钟，不依赖长等待） | `cookie/codec.go`、`cookie/cookie.go`、`cookie/codec_test.go`、`cookie/cookie_test.go` | T103 | `go test -count=1 -v ./cookie -run '^(TestSigned\|TestEncrypted\|TestErrors)$'` | 已完成 |
| T105 | 收尾：`examples/cookie` 编译通过；`docs/cookie.md` 状态改 `已实现`（回填实际测试与默认决策保持已确认）；`docs/README.md`、`docs/configuration.md`（新增可选 `COOKIE_*` 汇总）、`docs/tasks.md`、`CHANGELOG.md` 同步；全包测试与静态检查 | `examples/cookie/**`、`docs/cookie.md`、`docs/README.md`、`docs/configuration.md`、`docs/tasks.md`、`CHANGELOG.md` | T104 | `go test -count=1 -v ./cookie -run '^(TestConfig\|TestNew\|TestBuilders\|TestPlain\|TestSigned\|TestEncrypted\|TestErrors)$'`；`go build -o /dev/null ./examples/cookie`；`go vet ./cookie ./examples/cookie`；`test -z "$(gofmt -l cookie examples/cookie)"` | 待开始 |

### 阶段 21：session（已确认，T106–T111 待开始）

> 设计依据：[`session.md`](session.md)（`已确认`）。`session` 不进入 `app` 装配；Cookie 只保存不透明 Session ID；内置 Memory/Database/Redis Store；中间件在 handler 前写 Cookie、handler 后保存。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T106 | `session.Config`/`ConfigFromEnv`（`SESSION_DRIVER` 默认 `database`、`SESSION_LIFETIME=2h`、`SESSION_COOKIE=session`、`SESSION_DB_CONNECTION`/`SESSION_DB_TABLE=sessions`、`SESSION_REDIS_CONNECTION`；非法值记 `env.Err()` 与回退/归一）；`Open`/`New` 校验（Lifetime>0、Cookie/表名、非 nil `cookie.Jar`、driver 对应 Manager/连接、未知驱动；显式 Store 注入）；`Store` 接口与 `MemoryStore`（并发安全、惰性过期、Load/Save/Delete）；`Session` 数据 API `Put/Get/Has/Exists/All/Forget/Flush` 与泛型 `Value/ValueOr/Pull`（JSON 往返、不可编码返回错误、All 深拷贝、nil Session 语义） | `session/config.go`、`session/store.go`、`session/session.go`、`session/config_test.go`、`session/store_test.go`、`session/session_test.go` | T103 | `go test -count=1 -v ./session -run '^(TestConfig\|TestNew\|TestData\|TestStoreMemory)$'`；`go test -race -count=1 ./session -run '^TestStoreMemory$'` | 待开始 |
| T107 | `Manager` 与 `Middleware()` 请求生命周期：读取/校验 ID Cookie、加载 Store、无效或不存在 ID 重新生成、handler 前写 Session Cookie（继承 Jar 属性且 HttpOnly=true）、已有会话每次请求刷新 TTL、未触碰新会话不落库、加载失败 handler 前 `c.Fail` 中止、保存失败记录 `component=session` 日志、`session.From(c)` 与中间件未挂载返回 nil | `session/session.go`、`session/middleware.go`（或 `session/session.go` 内实现）、`session/middleware_test.go` | T106 | `go test -count=1 -v ./session -run '^TestMiddleware$'` | 待开始 |
| T108 | Flash 生命周期（`Flash` 当前+下一次、`Now` 仅当前、`Reflash`/`Keep`/`Forget`、保存时 aging）与 ID 轮换（`Regenerate` 保留数据换 ID、`Invalidate` 清空换 ID、`Destroy` 清空并立即过期 Cookie；旧 ID 下次 Save 删除；Cookie 头在响应写出前生效） | `session/session.go`、`session/session_test.go`、`session/flash_test.go`、`session/regenerate_test.go` | T107 | `go test -count=1 -v ./session -run '^(TestFlash\|TestRegenerate)$'` | 待开始 |
| T109 | `DatabaseStore`：`NewDatabaseStore`、`CreateTable`/`DropTable`（`sessions` 表 id/payload/expires_at 与索引、表名校验）、Load 忽略过期行、Save upsert 刷新 expires_at、Delete、`PurgeExpired`、方言 SQL（SQLite/MySQL/PostgreSQL）与非法方言/空 db 错误；SQLite 单元测试 + MySQL/PostgreSQL 集成测试按 `TEST_MYSQL_DSN`/`TEST_POSTGRES_DSN` 跳过 | `session/database.go`、`session/database_test.go` | T106 | `go test -count=1 -v ./session -run '^TestStoreDatabase$'`；`go test -count=1 -v ./session -run '^TestDatabaseIntegration$'`（未设环境变量时 skip 并注明） | 待开始 |
| T110 | `RedisStore`：`NewRedisStore` 复用 `*redis.Client`，key `<连接前缀>session:<id>`，Load（`redis.ErrNotFound` 返回 found=false）、Save 带 TTL、Delete；miniredis 单元测试（含 TTL 过期与连接前缀叠加）+ 集群集成测试按 `TEST_REDIS_CLUSTER_ADDRS` 跳过 | `session/redis.go`、`session/redis_test.go` | T106 | `go test -count=1 -v ./session -run '^TestStoreRedis$'`；`go test -count=1 -v ./session -run '^TestRedisCluster$'`（未设环境变量时 skip 并注明） | 待开始 |
| T111 | 收尾：`examples/session` 编译通过；`docs/session.md` 状态改 `已实现`；`docs/README.md`、`docs/configuration.md`（新增可选 `SESSION_*` 汇总）、`docs/tasks.md`、`CHANGELOG.md` 同步；全包测试与静态检查 | `examples/session/**`、`docs/session.md`、`docs/README.md`、`docs/configuration.md`、`docs/tasks.md`、`CHANGELOG.md` | T106–T110 | `go test -count=1 -v ./session -run '^(TestConfig\|TestNew\|TestData\|TestStoreMemory\|TestMiddleware\|TestFlash\|TestRegenerate\|TestStoreDatabase\|TestStoreRedis)$'`；`go test -race -count=1 ./session -run '^TestStoreMemory$'`；`go build -o /dev/null ./examples/session`；`go vet ./session ./examples/session`；`test -z "$(gofmt -l session examples/session)"` | 待开始 |

### 阶段 22：csrf（已确认，T112–T115 待开始）

> 设计依据：[`csrf.md`](csrf.md)（`已确认`）。基于 `cookie.Jar` 签名 Cookie 的无状态双提交保护，不依赖 Session；所有非安全方法强制校验 token；失败返回 `40300` 封套与 `X-CSRF-Error: token-mismatch`。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T112 | `csrf.Options`/`Protector`/`New`（默认名与 Lifetime、负数/非法名错误、校验 Jar 可签名，未配置 `COOKIE_KEY` 返回错误）；安全方法 GET/HEAD/OPTIONS/TRACE 签发/复用 `XSRF-TOKEN` 签名 Cookie（HttpOnly=false、属性继承 Jar、过期/篡改重签）；`Token(c)` 读写上下文（未挂载返回空）；错误文本不含 token/Cookie/签名 | `csrf/csrf.go`、`csrf/token.go`、`csrf/options_test.go`、`csrf/issue_test.go` | T104 | `go test -count=1 -v ./csrf -run '^(TestOptions\|TestIssue\|TestErrors)$'` | 待开始 |
| T113 | 非安全方法校验：`X-CSRF-TOKEN` 原始 token、`X-XSRF-TOKEN` 签名 Cookie 值、表单 `_token`（urlencoded/multipart，读取上限 1 MiB 且完整恢复 body）；query/JSON body token 不接受；常量时间比较；失败写 `X-CSRF-Error: token-mismatch`、`c.Fail(40300)` 并 Abort（handler 不执行）；Cookie 缺失/过期/篡改拒绝 | `csrf/csrf.go`、`csrf/token.go`、`csrf/protect_test.go`、`csrf/form_test.go` | T112 | `go test -count=1 -v ./csrf -run '^(TestProtect\|TestFormBody)$'` | 待开始 |
| T114 | `Rotate(c)`：生成新 token、立即写新签名 Cookie 并更新上下文 `Token(c)`；旧 token 下一次非安全请求失败；响应写出前生效 | `csrf/csrf.go`、`csrf/csrf_test.go` | T113 | `go test -count=1 -v ./csrf -run '^TestRotate$'` | 待开始 |
| T115 | 收尾：`examples/csrf` 编译通过；`docs/csrf.md` 状态改 `已实现`；`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md` 同步；全包测试与静态检查 | `examples/csrf/**`、`docs/csrf.md`、`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md` | T112–T114 | `go test -count=1 -v ./csrf -run '^(TestOptions\|TestIssue\|TestErrors\|TestProtect\|TestFormBody\|TestRotate)$'`；`go build -o /dev/null ./examples/csrf`；`go vet ./csrf ./examples/csrf`；`test -z "$(gofmt -l csrf examples/csrf)"` | 待开始 |

### 阶段 23：view（已确认，T116–T118 待开始）

> 设计依据：[`view.md`](view.md)（`已确认`）。基于 `html/template`；点分视图名；每个视图独立编译其引用闭包，布局 block 互不泄漏；不内置业务/请求 helper。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T116 | `view.Config`/`ConfigFromEnv`（`VIEW_PATH` 默认 `resources/views`、空串归一）、`FS` 模式（`Root` 为 FS 内前缀）、`New`：`.html` 递归扫描、点分视图名映射与冲突检查、`Funcs` 注册、每视图独立编译引用闭包（`{{template}}`/`{{block}}`/`{{define}}` 布局覆盖与页面 block 隔离、缺失引用报错、循环引用终止）、`Exists`/`ErrNotFound` 与含文件名的解析错误 | `view/config.go`、`view/view.go`、`view/compile.go`、`view/view_test.go` | 无 | `go test -count=1 -v ./view -run '^(TestNew\|TestLayouts)$'` | 待开始 |
| T117 | `Render`（缓冲返回字节、自动转义、`template.HTML` 原样、struct/map/nil 数据、自定义 Funcs 及错误传播、失败返回 nil+err）、`Write`/`WriteStatus`（200/指定状态 + `text/html; charset=utf-8`、渲染失败不写 body）、缺失视图 `ErrNotFound`、错误文本含视图名且不转储数据、并发 `Render`/`Write` 安全 | `view/view.go`、`view/view_test.go` | T116 | `go test -count=1 -v ./view -run '^(TestRender\|TestWrite\|TestErrors)$'`；`go test -race -count=1 ./view -run '^TestRender$'` | 待开始 |
| T118 | 收尾：`examples/view` 编译通过并可渲染 `templates/`（含 `layouts/base.html` 与 `home.html` 布局）；`docs/view.md` 状态改 `已实现`；`docs/README.md`、`docs/configuration.md`（新增可选 `VIEW_PATH` 汇总）、`docs/tasks.md`、`CHANGELOG.md` 同步；全包测试与静态检查 | `examples/view/**`、`docs/view.md`、`docs/README.md`、`docs/configuration.md`、`docs/tasks.md`、`CHANGELOG.md` | T116、T117 | `go test -count=1 -v ./view -run '^(TestNew\|TestLayouts\|TestRender\|TestWrite\|TestErrors)$'`；`go test -race -count=1 ./view -run '^TestRender$'`；`go build -o /dev/null ./examples/view`；`go vet ./view ./examples/view`；`test -z "$(gofmt -l view examples/view)"` | 待开始 |

### 审查整改不立项项（暂不修改 / 未来版本再考虑）

| 项目 | 分类 | 说明 |
|---|---|---|
| C9 `app.New` 失败路径丢弃 close 错误（`app/app.go:174-177`） | **暂时不需要修改** | 资源仍被关闭、无泄漏；仅影响启动失败时的关闭错误可观测性。未来可按需 `errors.Join` 并补错误文本断言。 |
| D6 `QUEUE_DB_TABLE` 校验范围（`queue/queue.go:177-179` vs `docs/queue.md:172`） | **暂时不需要修改** | `queue/queue_test.go` 已固化所有驱动均校验非法表名，避免改变既有行为；未来可按需调整文档措辞。 |
| P2 `env.Err()` 单点检查后的回调错误（`app/app.go:154-159,263-268,313-317,352-356`） | **暂时不需要修改** | 文档定义为统一检查一次，回调通过返回 error 表达配置失败（示例已检查 `a.Env.Err()`）；未来如需强制二次检查再调整 API/文档。 |
| P3 `Options.QueueEvents` 返回 nil（`app/app.go:251-254`） | **暂时不需要修改** | 属回调返回值契约防御，无现有实际故障；未来可加非 nil 校验。 |
| P10 Routing `Route` 链式配置与 `Routes/URL` 并发读写（`routing/route.go:30-90`、`routing/engine.go:438-470`） | **暂时不需要修改** | 文档约定配置阶段单线程；未来如支持并发配置再冻结或加锁。 |
| P1 多 `app.New` 的 gin mode/validation 全局状态（`routing/engine.go:68-92`、`validation/validation.go:227-250`） | **需要未来版本再考虑** | 需要把 validator 与 gin mode 纳入 App/Engine 实例级隔离并调整 `web.Fail` 翻译路径，属架构级 API 变更。 |
| P4 `web.BodyLimit`/`Timeout`/`WrapMiddleware` 嵌入模式 logger 默认值（`web/middleware.go:161-197`） | **需要未来版本再考虑** | 生产 `Run` 下默认 logger 已被替换；嵌入模式注入 logger/debug 需扩展中间件工厂签名。 |
| P7 Schedule 重叠锁续租依赖 `Locker.Extend` 响应取消（`schedule/lock.go:90-122`） | **需要未来版本再考虑** | 自定义 `Locker` 契约问题，需补充超时/取消设计，不在本轮改变接口。 |
| P8 本地 Filesystem 忽略 context 取消（`filesystem/local.go:112-217`） | **需要未来版本再考虑** | 本地同步 IO 的取消与部分写入语义需单独设计，当前无测试契约要求。 |
| P9 `ClearPrefix`/`DeleteDirectory` 全量 key 入内存（`cache/database.go:446-490`、`filesystem/s3.go:444-510`） | **需要未来版本再考虑** | 属大规模清理的可扩展性优化，需要分页游标/流式删除设计。 |
| P11 Validation 内置 tag 清单手工维护（`validation/rules.go:104-121`） | **需要未来版本再考虑** | 当前 validator/v10.30.6 除内部 `validateFn` 外清单完整；下次升级 validator 时必须补回归检查。 |
| 第一轮：Named connection 继承解析三处重复（`database/config.go`、`redis/config.go`、`filesystem/config.go`） | **需要未来版本再考虑** | 结构性收敛，按“不进行没有必要的大规模重构”延后；本期仅处理 T88/T89 的默认连接语义。 |
| D5 本地 `gsf` pseudo-version 代码策略（`cmd/gsf/main.go:48-62`） | **需要未来版本再考虑** | 涉及发布模块版本检测与 `go install` 语义；本轮仅由 T99 修正文档并明确本地 `replace` 验证路径。 |

## 5. 任务执行时的审查点

每个任务完成后回复必须包含：

1. 本任务 ID 与行为（对应本文件行）；
2. 开工前对应设计文档状态已确认（每个模块首个任务），以及改动文件列表（不夹带无关文件）；
3. 实际执行的验收命令和关键输出（失败也照样贴）：必须包含 `-v` 输出中的 `=== RUN`、`PASS`/`SKIP` 行；0 个匹配测试或未实际运行即失败；
4. 与设计文档不一致的地方以及是否已修文档（设计文档修订先确认再改）；
5. 本任务未覆盖/跳过的用例及原因（例如外部 MySQL/PostgreSQL/Redis 集成测试需要环境变量）；
6. 下一任务建议；**等待用户说继续后才开始下一任务**。

## 6. 最终验收命令（原 T52）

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

注：`! grep -l '^> 状态：草稿' docs/*.md` 要求最终验收时 `docs/*.md` 中没有草稿；新增设计草稿需在最终验收前完成确认并写入任务，或按文档治理移出 `docs/` 根目录。

## 7. 当前进度

- 全部任务（T01–T102，阶段 0–19）已完成；任务表与历史进度记录在 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
- 当前阶段 20（cookie）进行中（T103–T104 已完成，T105 待开始），阶段 21–23（session/csrf/view）已确认并已规划；T105–T118 待开始；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 新需求流程：先确认设计文档（`docs/<module>.md`）→ 在本文件追加阶段任务 → 逐任务验收 → 阶段完成后迁入归档。
