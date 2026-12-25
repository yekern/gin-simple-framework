# 分片实现任务计划

> 状态：已确认｜日期：2026-12-25
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（阶段 0–40 模块均为 `已实现`，含 `manual.md`）
> 已完成任务归档：[`archive/tasks-completed.md`](archive/tasks-completed.md)（T01–T186、T202、T203、T204、T205，阶段 0–40，只读）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> websocket 规划审查：[`reviews/2026-12-24-websocket-plan/review.md`](reviews/2026-12-24-websocket-plan/review.md)
> captcha/apidoc 规划审查：[`reviews/2026-12-24-captcha-apidoc-plan/review.md`](reviews/2026-12-24-captcha-apidoc-plan/review.md)
> policy 规划审查：[`reviews/2026-12-25-policy-plan/review.md`](reviews/2026-12-25-policy-plan/review.md)
> 生产就绪复核：[`reviews/2026-12-25-production-readiness-recheck/review.md`](reviews/2026-12-25-production-readiness-recheck/review.md)
> 当前阶段：阶段 0–40（T01–T186、T202、T203、T204、T205）已全部完成并归档；阶段 41 apidoc 多文档（T206–T209）进行中（设计 [`apidoc.md`](apidoc.md)「多文档（已确认）」已按默认决策确认；T206–T208 已完成，T209 待开始）；新阶段按依赖顺序追加到本文 §3 / §4，阶段完成后整段迁入归档
> websocket 审查整改：T136–T146 已完成并迁入归档；P1-1、P2-1～P2-3 已修复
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

已完成阶段：阶段 0–40（T01–T186、T202、T203、T204、T205），任务表与总览见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。

已完成阶段记录：阶段 0–36（T01–T186）生产就绪整改等全部历史阶段；阶段 37 routing 路由权限码（T202，2026-12-25）；阶段 38 routing 组级文档隐藏与 apidoc 路由过滤（T203，2026-12-25）；阶段 39 apidoc 二进制响应与可选请求体（T204，2026-12-25）；阶段 40 captcha 图片验证码可读字体与干扰参数（T205，2026-12-25）。

进行中阶段：阶段 41 apidoc 多文档（T206–T209），设计见 [`apidoc.md`](apidoc.md)「多文档（已确认）」（2026-12-25 按默认决策确认 Q-12～Q-17）；按 T206→T209 顺序执行，阶段完成后整段迁入归档。

## 4. 任务清单

待开始阶段按顺序追加如下，列固定为：

```text
| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
```

阶段全部完成后，把该阶段的标题、说明与任务表整段迁入 [`archive/tasks-completed.md`](archive/tasks-completed.md)，§3 只保留一行完成记录。

进行中阶段：阶段 41 apidoc 多文档（T206–T209，设计已确认）；以下保留阶段 36 暂缓事项（预留未来任务编号）与不纳入说明，供后续立项参考。

### 阶段 41：apidoc 多文档（API 分组与 Scalar 切换，T206–T209）

> 设计：[`apidoc.md`](apidoc.md)「多文档（已确认）」（2026-12-25 按默认决策确认 Q-12～Q-17）
> 范围：多份 OpenAPI 文档 + 单个 Scalar 页面用 `sources` 在左上角切换；单文档行为、`API_DOCS_*` 键与 scaffold 不变；不升级 Scalar bundle、不新增第三方依赖、不做版本化 spec。
> 状态：T206–T208 `已完成`，T209 `待开始`。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T206 | 多文档配置与生成核心：`apidoc.Options` 改为 `apidoc` 包自有 struct 并新增 `Docs []Doc`（`Doc` 扁平字段：`Slug` 必填唯一且以小写字母开头、`Title` 空默认 Slug、`Version` 空默认 `dev`、`Description`/`BaseURL`/`IncludePrefixes`/`ExcludePrefixes`/`SecuritySchemes`）；`len(Docs)==0` 单文档现状不变，非空即多文档；单文档顶层字段与 `Docs` 混用报错；`Generate` 遇到非空 `Docs` 报错；多文档逐份按 `Doc` 配置调用单文档生成（独立 info/security/过滤/operationId）；空文档与文档间路由重叠允许；`internal/openapi` 不承载多文档编排。 | `apidoc/apidoc.go`、`apidoc/multi.go`、`apidoc/*_test.go` | 无 | `go test -count=1 -v ./apidoc -run '^(TestMultiDocOptions\|TestMultiDocGenerate)$'`；回归 `go test -count=1 -v ./apidoc -run '^(TestGenerate\|TestGenerateRouteFilters\|TestOperationID)$'` | 已完成 |
| T207 | 多文档运行时挂载与 Scalar 切换：`Mount` 在多文档模式按 `Config.SpecPath` 推导（去尾部 `/`、去 `.json` 后缀、追加 `/<slug>.json`）并注册每份隐藏原始 GET spec；每份独立 `sync.Once` 缓存，生成失败记 error 日志（含 `doc=<slug>`）并返回 500，不影响其他文档；`Config.Path` 与任一 spec 路径冲突在 `Mount` 报错；`UI=scalar` 时同一 `Config.Path` 页面用 `<script id="api-reference" data-configuration="...">` 输出 `sources: [{url,title,slug}]`（声明顺序即切换顺序，第一份默认，页面 `<title>` 固定 `API Documentation`）；`UI=none` 只注册全部 spec；新增 `ScalarSource` 与 `ScalarSourcesHTML(sources, scalarJSURL, title)`（空 sources/空 URL/空 JS URL 报错、空标题回退 `API Documentation`、html/template 转义），`ScalarHTML` 与单文档页面不变。 | `apidoc/mount.go`、`apidoc/scalar.go`、`apidoc/config.go`（如需路径推导/校验）、`apidoc/*_test.go` | T206 | `go test -count=1 -v ./apidoc -run '^(TestScalarSourcesHTML\|TestMultiDocMount)$'`；回归 `go test -count=1 -v ./apidoc -run '^(TestConfig\|TestScalarHTML\|TestMount)$'` | 已完成 |
| T208 | 多文档 CLI 与 app 装配：`docs:generate` 新增 `--doc <slug>`；多文档带 `--doc` 时与单文档一样写 stdout 或 `--out <file>`；不带 `--doc` 时 `--out` 视为目录，先全部生成再逐份写 `<dir>/<slug>.json`（自动建目录，任一文档失败不产生部分文件）；未知 slug、多文档缺 `--out` 且无 `--doc`、单文档传 `--doc` 均报错；`--format` 仍仅 `json`；先 `engine.Build()`。`app.Options.Modules.APIDoc` 传多文档 `Options` 时无需 app 生产代码改动：挂载全部 spec 与切换页、注册同一个 `docs:generate`。 | `apidoc/command.go`、`apidoc/command_test.go`、`app/app_test.go` | T206、T207 | `go test -count=1 -v ./apidoc -run '^TestDocsGenerate'`；`go test -count=1 -v ./app -run '^TestAPIDocAssembly$'` | 已完成 |
| T209 | 示例与文档收尾：`examples/apidoc` 演示管理后台与 C 端两份文档（按 `IncludePrefixes` 分流，各自标题/安全方案），`/docs` 可左上角切换；`docs/apidoc.md` 页面顶栏与多文档章节状态改 `已实现`、验收表头改「验收」并回填实际结果，同步「类型与 API」（合并 `Options.Docs`/`Doc`/`ScalarSource`/`ScalarSourcesHTML`/`Generate` 多文档报错与 `Mount`/`Command` 多文档说明，移除多文档指向说明）、「文件布局」（新增 `multi.go`，更新 `scalar.go`/`command.go`）与「实现来源」（`Options` 不再仅为别名；Scalar 多文档渲染）；`docs/manual/apidoc.md` 增「多文档」用法；`docs/configuration.md` 注明多文档模式下 `API_DOCS_SPEC_PATH` 作为推导基路径；`docs/README.md` 索引行同步；`CHANGELOG.md` 1.34.0（含升级须知：多文档 spec 路径推导、Scalar 页面改用 `data-configuration`）；阶段 41 任务表迁入 `docs/archive/tasks-completed.md` 并更新 §3/§7。 | `examples/apidoc/**`、`docs/apidoc.md`、`docs/manual/apidoc.md`、`docs/configuration.md`、`docs/README.md`、`CHANGELOG.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md` | T206–T208 | `go test -count=1 -v ./apidoc -run '^(TestMultiDocOptions\|TestMultiDocGenerate\|TestScalarSourcesHTML\|TestMultiDocMount\|TestDocsGenerate)$'`；`go test -count=1 -v ./app -run '^TestAPIDocAssembly$'`；`go build -o /dev/null ./examples/apidoc`；`go vet ./apidoc ./app ./examples/apidoc`；`test -z "$(gofmt -l apidoc app examples/apidoc)"`；`docs/tasks.md` §6 文档链接检查；`! grep -l '^> 状态：草稿' docs/*.md` | 待开始 |

### 阶段 36 暂缓事项（预留未来任务编号）

| 预留 ID | 事项 | 暂缓原因 |
|---|---|---|
| T187 | MySQL TLS 配置入口（`DB_TLS_MODE` 与 CA/cert/key 映射 `gomysql.Config.TLSConfig`） | 属 P2 功能扩展，需先确认新配置键与证书校验语义；非本轮发布阻塞；使用私有网络 MySQL 可暂缓 |
| T188 | `App.Close` 并发安全（锁/once 与错误聚合） | P3；当前无内部并发调用，公共契约未承诺并发 `Close`，需确认 API 语义后再做 |
| T189 | `cache.Remember` singleflight 的 leader ctx/等待者取消语义 | P3；`docs/cache.md` 未约定取消语义，改 `WithoutCancel`/`DoChan` 属并发契约变更 |
| T190 | `cache.DatabaseStore` 乐观重试上限/退避与 `ClearPrefix` 分批 | P3；文档已声明重试策略，属大规模性能优化 |
| T191 | Queue database 复合索引与冲突重试退避 | P3；需索引迁移与真实 MySQL/PostgreSQL `EXPLAIN` 验证 |
| T192 | SQLite 文件库 WAL / busy_timeout / 连接池默认 | P3；文档定位开发与中小流量；DSN pragma 与已有 `file:` URI 兼容需单独设计 |
| T193 | `scaffold.Generate` 并发同目录 `O_EXCL`/原子占位 | P3；并发写同一目标非文档承诺场景 |
| T194 | Session 登出与在途请求保存竞态（CAS/墓碑） | P3；需跨 Store 的删除/保存一致性设计，`docs/session.md` 只约定最后写入覆盖 |
| T195 | `AccessLog` panic 请求日志与 `Recovery` 对 `http.ErrAbortHandler` 的处理 | P3；低概率可观测性边界，需核对标准库中止约定 |
| T196 | `cache.FileStore` 进程内互斥锁等待的 ctx 取消 | P3；低频路径，需改为可取消信号量 |
| T197 | CLI 边缘项批次：console 多余位置参数、`gsf help` 退出码、符号链接项目根、`gsf build` 外层 git tag、子包迁移 ID 碰撞、next 提示补子包 import | P3；非生产阻塞，随 CLI 整理批次处理 |
| T198 | 热路径性能优化：routing `ServeHTTP` Build 锁快路、`web.Locale` 缓存、`BroadcastMessage` 共享 payload、`apidoc` 失败日志限频 | P3；性能优化，不与正确性修复混用 |
| T199 | Redis Cluster `Client.Scan` 集群遍历修复与验证（影响 `cache.ClearPrefix`） | 待验证；需真实 Redis Cluster 或集群模拟环境，先确认 go-redis 集群遍历 API 行为 |
| T200 | 健康检查/就绪探针、指标与部署运维手册 | P3 路线图功能缺口；需产品确认范围与暴露面 |
| T201 | 真实 MySQL/PostgreSQL/Redis Sentinel/Cluster/S3 集成验证与 `govulncheck` 依赖扫描 | 需要外部环境与网络；本轮未覆盖，留待发布前专项 |

### 阶段 36 不纳入说明（不重开/非缺陷）

- 不重开 T01–T172 已完成任务；T184 是模板 seeder 幂等的新缺陷修复（T161 仅修复 `examples/database/main.go` 首次运行碰撞并已记录重复运行限制），T185/T186 是规则与文档同步。
- 复核确认为设计取舍/文档化边界、不作为缺陷立项：H-02 内存 store 惰性过期、H-04 `.env.example` 本地调试默认、M-14 `httpclient` 不设响应体上限、M-16 的 HTTP 200 封套、Cookie `Secure=false` 默认、apidoc 无内置认证/CDN、notification 无自动清理、`RetryDeadLetters` 至少一次重复、event 监听不 recover、schedule overlap 续租仅 warn、filesystem symlink 不检测、migrations 无并发锁；以上仅在 T186 补充必要文档提醒，不改自动行为。
- 不纳入本阶段的 P3 架构/性能优化与功能扩展见上方暂缓表（T187–T201）；`examples/database` 重复运行限制按现有 `docs/manual/database.md` 保留，不追加到本轮。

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
| P3-5 `Conn.Close` 幂等措辞（`docs/websocket.md:241`） | **暂时不需要修改** | 参数校验优先、相同合法参数重复调用返回 `nil` 是合理契约；仅措辞可细化，不阻塞；未来若要求“已关闭后任意参数均返回 nil”再改代码/文档。 |
| `originAllowed` 对 `Origin` 的 userinfo/path 解析加固（`websocket/config.go:236-262`） | **暂时不需要修改** | 浏览器不会发送含 userinfo/path 的 `Origin`，且无 `Origin` 本就按设计放行（非浏览器客户端不受同源保护）；不构成本阶段可利用漏洞；未来可复用 `parseOrigin` 严格校验作加固。 |
| `Send` 与并发 `Close` 的线性化语义 | **暂时不需要修改** | 文档只承诺并发安全、未承诺线性化顺序；无泄漏/死锁或数据损坏，竞争下的返回值差异不改变安全性；未来若需严格顺序再定义并发契约。 |
| 非承诺边界测试（`BroadcastMessage` 跳过已关闭连接、`ReadJSON` 连接结束后错误等） | **暂时不需要修改** | 不属于 T132/T134 明确承诺的验收点；现有测试覆盖契约主路径，未来按需补测。 |
| 根 `README.md` 特性表/目录未列 `websocket` | **暂时不需要修改** | 非阶段 27 T135 验收范围，属历史文档口径；待统一文档整理时同步。 |
| 协商子协议结果访问器 `Conn.Subprotocol()` | **需要未来版本再考虑** | 当前文档只承诺 `Subprotocols` 透传协商列表，未承诺暴露协商结果；新增 API 属功能扩展，需单独设计/确认后再立项。 |
| 连接级错误日志（心跳超时、读写失败、慢客户端 1013 记录 error 日志） | **需要未来版本再考虑** | T141 仅收窄文档并删除死字段，不新增日志行为；若运维需要连接级日志，需另行设计字段、级别与脱敏策略后再实现。 |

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
go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth ./validation ./database ./scaffold ./app ./session ./view ./notification ./event ./websocket ./captcha ./httpclient ./policy
CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth ./cache ./session ./console/commands ./scaffold
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
test -z "$(gofmt -l .)"
test -s CHANGELOG.md
! grep -l '^> 状态：草稿' docs/*.md
python3 -c "import os,re,sys; bad=[(p,t) for r,_,fs in os.walk('docs') for f in fs if f.endswith('.md') for p in [os.path.join(r,f)] for s in [re.sub(r'\x60{3}.*?\x60{3}', '', open(p).read(), flags=re.S)] for s in [re.sub(r'\x60[^\x60\n]*\x60', '', s)] for t in re.findall(r'\]\(([^)#]+)', s) if not t.startswith(('http','mailto:')) and not os.path.exists(os.path.normpath(os.path.join(r,t)))]; print(bad); sys.exit(1 if bad else 0)"
go build ./examples/...
go test -count=1 ./examples/...
```

注：`! grep -l '^> 状态：草稿' docs/*.md` 要求最终验收时 `docs/*.md` 中没有草稿；新增设计草稿需在最终验收前完成确认并写入任务，或按文档治理移出 `docs/` 根目录。

## 7. 当前进度

- 阶段 41 apidoc 多文档（T206–T209）进行中（2026-12-25 按默认决策确认 Q-12～Q-17）：T206 已完成——`apidoc.Options` 改为包自有 struct 并新增 `Docs []Doc`，多文档模式校验（顶层字段混用、`Slug` 规则与唯一性、`Title` 默认 Slug、`Version` 默认 dev）与按文档独立生成（`TestMultiDocOptions`/`TestMultiDocGenerate` 通过）；T207 已完成——多文档 `Mount` 按 `Config.SpecPath` 推导每份 spec（`/openapi/<slug>.json`）并注册隐藏原始路由，每份独立缓存/失败隔离（日志带 `doc=<slug>`），Scalar 页面用 `data-configuration` 的 `sources` 切换（新增 `ScalarSource`/`ScalarSourcesHTML`），`TestScalarSourcesHTML`/`TestMultiDocMount` 通过；T208 已完成——`docs:generate` 新增 `--doc <slug>`（多文档选择生成）、多文档无 `--doc` 时 `--out` 作为目录写 `<slug>.json`（先全部生成再写）、单文档传 `--doc`/未知 slug/缺 `--out` 报错，`app.Options.Modules.APIDoc` 多文档装配测试通过（`TestDocsGenerate`/`TestAPIDocAssembly`）；T209 待开始：示例与文档收尾；设计见 [`apidoc.md`](apidoc.md)「多文档（已确认）」。
- 阶段 40 captcha 图片验证码可读字体与干扰参数（T205）已完成并归档（2026-12-25）：`digit`/`char`/`math` 改用内嵌 `wqy-microhei.ttc` 字体（digit 使用完整 `0-9` 字符集，避开缺少 `5` 的 `base64Captcha.TxtNumbers`；去除像素字体、80 噪点与强制贯穿线）；`Config` 新增 `NoiseCount`（`CAPTCHA_NOISE_COUNT`，默认 0）与 `Lines`（`CAPTCHA_LINES`，默认 none）；`examples/captcha/.env.example`、`docs/captcha.md`、`docs/manual/captcha.md`、`docs/configuration.md` 同步；验收 `TestConfig`、`TestImage` 与示例构建通过；任务表迁入 `docs/archive/tasks-completed.md`，`CHANGELOG.md` 1.33.0。
- 阶段 39 apidoc 二进制响应与可选请求体（T204）已完成并归档（2026-12-25）：`Route.ResponseBinary`/`RouteResponseDoc.MediaType` 生成原始二进制 200 响应；`Route.RequestOptional`/`RouteDocs.RequestOptional` 生成可选 JSON 请求体；`examples/apidoc` 新增 CSV 导出与可选搜索请求示例；`docs/apidoc.md`、`docs/routing.md` 与手册同步；验收 `TestGenerateBinaryAndOptionalRequest`、`TestRouteDocs` 与示例构建通过；任务表迁入 `docs/archive/tasks-completed.md`，`CHANGELOG.md` 1.32.0。
- 阶段 38 routing 组级文档隐藏与 apidoc 路由过滤（T203）已完成并归档（2026-12-25）：`RouterGroup.Hidden()`/`Engine.Hidden()` 派生组、子组继承，`Routes()` 合并进 `RouteInfo.Docs.Hidden`；`apidoc.Options` 新增 `IncludePrefixes`/`ExcludePrefixes`（静态前缀规范化、段边界匹配、Exclude 优先、先于 operationId 预留/元数据校验）；`examples/apidoc` 演示三种排除；`docs/apidoc.md`、`docs/routing.md` 与手册同步；验收 `TestGenerateRouteFilters`、`TestGroupHidden` 与示例构建通过；任务表迁入 `docs/archive/tasks-completed.md`，`CHANGELOG.md` 1.31.0。
- 阶段 37 routing 路由权限码（T202）已完成并归档（2026-12-25）：`Route.Code(code string) *Route` 设置权限码、`RouteInfo.Code` 由 `Routes()` 暴露（`routing/route.go`、`routing/engine.go`）；原样保存、空串清除、不拼组 `Name` 前缀、不校验格式/唯一性、不实现授权；`examples/routing/main.go` 设置并输出 Code；`docs/routing.md`、`docs/manual/routing.md` 同步；验收 `TestRouteCode` 与 `examples/routing` 构建通过；任务表迁入 `docs/archive/tasks-completed.md`，`CHANGELOG.md` 1.30.0。
- 阶段 36 生产就绪整改（T173–T186）已完成并归档：发布阻塞项 T173–T176（HTTP 默认防护、schedule Exec、queue worker 停机、WebSocket 停机）与 T177–T185（routing 入口/中间件顺序、auth 中间件分类、httpclient 非法 URL 脱敏、session Redis key 哈希、queue Redis 过期租约分批、CORS 前置校验、seeder 幂等、规则与门禁同步）均完成；T186 收尾完成文档一致性修正、`CHANGELOG.md` 1.29.0、`AGENTS.md`/`docs/README.md`/`README.md` 同步、阶段表迁入归档与 §6 全量最终验收。全部阶段（0–36，T01–T186）已完成，当前无进行中/待开始任务。
- 阶段 35 policy（T170–T172）已完成并归档：独立可选 `policy` 包（`Policy`/`Gate`/`Before`/`Allow`/`Authorize`、`Require`/`RequireType` 中间件）；`examples/policy` 可编译并冒烟通过；`docs/policy.md` 状态 `已实现`、手册 `docs/manual/policy.md`、覆盖矩阵更新为 28 个示例/32 份设计文档；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.28.0）；任务表见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
- 阶段 0–35（T01–T172）全部完成并归档，任务表与历史进度记录在 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
- 阶段 33 用户开发者使用手册（T159–T165）已完成并归档：`docs/manual/` 全部模块教程页与覆盖矩阵（27 个示例、31 份设计文档）；手册入口挂入 `docs/README.md` 与根 `README.md`；补齐示例缺口与修复（logging/config/http/apidoc/cache/schedule/database/filesystem/redis/cookie）；`docs/manual.md` 状态 `已实现`；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.27.0）。
- 阶段 34 httpclient（T166–T169）已完成并归档：可选独立 `httpclient` 包（JSON 便捷方法、`Request` 构建器、默认 10s 超时、幂等重试与退避、非 2xx `*Error`、展示 URL 脱敏与 debug 日志；不读环境变量、不进入 `app` 装配）；`examples/httpclient` 可编译并运行；`docs/httpclient.md` 状态 `已实现`；`docs/configuration.md` 补充 httpclient 不读环境变量；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.26.0）。
- 阶段 32 显式模块装配（T158）已完成并归档：`app.Options.Modules` 显式启用 Database/Redis/Cache/Queue/Filesystem（bool）与 APIDoc/WebSocket（指针选项）；未启用不读取/校验对应 env；依赖不隐式启用；`app/modules.go`、`websocket.Options`；examples/app、scaffold 双模板、app/scaffold/routes 测试同步；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.25.0）。
- 阶段 31 apidoc 接入 `app` 装配（T157）已完成并归档（**已被阶段 32/T158 的 `Options.Modules.APIDoc` 显式装配取代，以下为历史记录**）：任意 `API_DOCS_*` 键配置即启用（`app.New` 在 `Routes` 后自动 `apidoc.Mount`、自动注册 `docs:generate`、`App.APIDoc` 非 nil）；新增 `app.Options.APIDoc *apidoc.Options`；未配置禁用，非法配置与 `Options.APIDoc` 无配置启动报错；新增 `TestAPIDocAssembly`；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.24.0）。
- 阶段 29 captcha（T147–T150）已完成并归档：可选独立 `captcha` 包（image/behavior 双模式、一次性 `cache.Pull` 校验、8 个 `CAPTCHA_*` 键）；`examples/captcha` 可编译；`docs/captcha.md` 状态 `已实现`；`docs/configuration.md` 新增 `CAPTCHA_*` 汇总；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.22.0）。
- 阶段 30 apidoc（T151–T156）已完成并归档：可选独立 `apidoc` 包（路由链文档元数据、DTO Schema 反射、OpenAPI 3.0.3 生成、Scalar UI 与运行时挂载、`docs:generate` 命令）；`examples/apidoc` 可编译；`docs/apidoc.md` 状态 `已实现`；`docs/configuration.md` 新增 `API_DOCS_*` 汇总与手动接入清单；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.23.0）。
- 阶段 28 websocket 审查整改（T136–T146）已完成（任务表已迁入归档）：修复 1013 关闭码契约、修正 `web.Timeout`/示例/日志/写泵文档、删除未使用的 `Conn.logger`、补齐房间隔离/背压/数据所有权/配置与子协议/Close 超时测试；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.21.1）。
- 阶段 27 websocket（T130–T135）已完成（任务表已迁入归档）；设计文档 [`websocket.md`](websocket.md)，版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.21.0）。
- 阶段 26 event（T127–T129）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 25 notification（T123–T126）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 24（`gsf build`）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 23（view）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 新需求流程：先确认设计文档（`docs/<module>.md`）→ 在本文件追加阶段任务 → 逐任务验收 → 阶段完成后迁入归档。
