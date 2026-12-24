# 分片实现任务计划

> 状态：已确认｜日期：2026-12-24
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（阶段 0–27 模块均为 `已实现`；T01–T135 全部完成）
> 已完成任务归档：[`archive/tasks-completed.md`](archive/tasks-completed.md)（T01–T135，阶段 0–27，只读）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> websocket 规划审查：[`reviews/2026-12-24-websocket-plan/review.md`](reviews/2026-12-24-websocket-plan/review.md)
> 当前阶段：阶段 28 websocket 审查整改（T136–T146）待开始；阶段 0–27 已完成；新阶段按依赖顺序追加到本文 §3 / §4，阶段完成后整段迁入归档
> websocket 审查整改：基于两轮架构/源码审查与独立复核，必须先修复 P1-1、P2-1～P2-3，任务表见 §4 阶段 28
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

已完成阶段：阶段 0–27（T01–T135），任务表与总览见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。

待开始阶段：阶段 28 websocket 审查整改（T136–T146），任务表见 §4；新阶段按依赖顺序追加到 §4。

## 4. 任务清单

待开始阶段按顺序追加如下，列固定为：

```text
| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
```

阶段全部完成后，把该阶段的标题、说明与任务表整段迁入 [`archive/tasks-completed.md`](archive/tasks-completed.md)，§3 只保留一行完成记录。

### 阶段 28：websocket 审查整改（T136–T146，待开始）

> 来源：两轮 websocket 架构/源码审查与独立复核。范围仅限 `websocket` 模块的契约修正、文档修正与回归测试补齐；不推翻现有 `Hub`/`Conn`/读写泵架构，不修改 `web`/`routing`/`app` 等其他模块，不新增功能。本轮只制定计划，实施时一次只推进一个任务并实际运行验收命令。

**问题 → 任务映射**

| 问题 | 分类 | 任务 | 说明 |
|---|---|---|---|
| P1-1 `CloseTryAgainLater=1013` 与 `Conn.Close` 校验/文档/测试矛盾 | **必须修复** | T136 | 统一 1013 的接受范围与测试、文档 |
| P2-1 `web.Timeout` 禁配理由失实 | **必须修复** | T137 | 仅修 `docs/websocket.md` 表述，不改中间件 |
| P2-2 T134 房间隔离 / `room==""` 全量广播缺区分性测试 | **必须修复** | T138 | 补测试，不改实现 |
| P2-3 T132 接收队列 16 背压无测试 | **必须修复** | T139 | 补测试，不改实现 |
| P3-1 文档声称示例演示 `Send` 但示例未调用 | 建议修复 | T140 | 收窄文档描述，不改示例行为 |
| P3-2 `Config.Logger` 覆盖描述大于实现，`Conn.logger` 未使用 | 建议修复 | T141 | 收窄文档并删除死字段，不新增日志行为 |
| P3-3 写泵“独占写 Close 帧”描述与实现不符 | 建议修复 | T142 | 仅修并发模型文档表述 |
| P3-4 `Message.Data` 由调用方拥有缺 `Read` 侧测试 | 建议修复 | T143 | 补测试 |
| P3-5 `WEBSOCKET_PONG_WAIT` 非法回退 / `Subprotocols` 协商无测试 | 建议修复 | T144 | 补测试，不改实现 |
| P3-6 `Conn.Close` 阻塞/`WriteTimeout` 验收未直接断言 | 建议修复 | T145 | 补测试 |
| 整改收尾（文档/CHANGELOG/归档） | **必须修复（收尾）** | T146 | 依赖 T136–T145 |

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T136 | 【必须修复】P1-1 统一关闭码 1013 契约：`validCloseCode` 接受 `CloseTryAgainLater=1013`（其余非法码 1004–1006、1012、1014 等保持拒绝）；`lifecycle_test.go` 将 1013 移入合法表并断言 `Close(1013,"")` 客户端收到 `1013`，删除 1013 非法断言；同步 `Conn.Close` GoDoc 与 `docs/websocket.md` 两处接受范围（1000–1003、1007–1011、1013、3000–4999）并保持常量“供业务传给 `Conn.Close`”说明；不新增其他关闭码/API | `websocket/conn.go`、`websocket/lifecycle_test.go`、`docs/websocket.md` | 无 | `go test -count=1 -v ./websocket -run '^(TestLifecycle\|TestConn)$'`；`go test -race -count=1 ./websocket -run '^TestLifecycle$'`；`go vet ./websocket`；`test -z "$(gofmt -l websocket)"`；回归 `go test -count=1 ./websocket` | 已完成 |
| T137 | 【必须修复】P2-1 修正 `docs/websocket.md:224` 的 `web.Timeout` 理由：说明连接上下文经 `context.WithoutCancel` 剥离 deadline/取消，`web.Timeout` 不会取消已升级连接，只会在连接结束超过超时后产生误导性 `request timed out` 日志；保留“不要同用”的结论与心跳/读超时负责存活性的说明；不改 `web/middleware.go` | `docs/websocket.md` | T136 | `! grep -q "长连接到点被取消" docs/websocket.md`；`grep -q "WithoutCancel" docs/websocket.md && grep -q "request timed out" docs/websocket.md`；回归 `go test -count=1 -v ./websocket -run '^TestLifecycle$'`、`go test -count=1 ./websocket` | 已完成 |
| T138 | 【必须修复】P2-2 补 T134 房间隔离与全量广播区分性测试：在 `TestHub` 新增子测试，建立 `room=a`、`room=b` 与未加入任何房间的三个连接；`Broadcast("a", ...)` 仅 `a` 连接收到，`b`/未入房间连接读取超时无消息；`Broadcast("", ...)` 三个连接均收到；不修改 `Hub` 实现 | `websocket/hub_test.go` | T136 | `go test -count=1 -v ./websocket -run '^TestHub$'`；`go test -race -count=1 ./websocket -run '^TestHub$'`；回归 `go test -count=1 ./websocket` | 已完成 |
| T139 | 【必须修复】P2-3 补 T132 接收队列 16 背压测试：在 `TestConn` 新增子测试，handler 先不读、客户端发送超过 16 条消息；断言服务端接收队列长度达到并维持 `recvQueueSize`（16）且读泵满队后暂停（不丢消息），随后 handler 依次读取全部消息且内容/顺序完整；使用 `recvQueueSize` 常量，不修改读写泵实现 | `websocket/conn_test.go` | T136 | `go test -count=1 -v ./websocket -run '^TestConn$'`；`go test -race -count=1 ./websocket -run '^TestConn$'`；回归 `go test -count=1 ./websocket` | 已完成 |
| T140 | 【建议修复】P3-1 修正 `docs/websocket.md:78` 示例描述：改为示例实际演示的 `Read`/`ReadJSON`/`SendMessage`/`Broadcast`，不再声称演示 `Send`；不改 `examples/websocket/main.go` 行为 | `docs/websocket.md` | T137 | `grep -n "完整示例见" docs/websocket.md`（确认不再声称演示 `Send`）；回归 `go build -o /dev/null ./examples/websocket`、`go test -count=1 ./websocket` | 已完成 |
| T141 | 【建议修复】P3-2 收窄日志文档并清理死字段：将 `docs/websocket.md:100,251` 改为“升级失败、handler error/panic 由包内记录（`component=websocket`，不记录消息内容）；连接级读写/心跳/慢客户端错误通过 `Read` 错误与 `Context` 暴露”；删除 `Conn.logger` 未使用字段及 `newConn` 的 `logger` 参数/`Hub.Handler` 对应传参（纯内部清理，不新增连接级日志） | `websocket/conn.go`、`websocket/hub.go`、`docs/websocket.md` | T136、T137 | `go test -count=1 -v ./websocket -run '^(TestConfig\|TestLifecycle)$'`；`go vet ./websocket`；`test -z "$(gofmt -l websocket)"`；`grep -n "Config.Logger" docs/websocket.md`；回归 `go test -count=1 ./websocket` | 已完成 |
| T142 | 【建议修复】P3-3 修正 `docs/websocket.md:228` 写泵并发模型描述：写泵负责数据消息与 Ping；Close 帧由终止路径/`CloseHandler` 通过 gorilla 允许并发调用的 `WriteControl` 写出，底层写互斥由 gorilla 保证；不修改代码 | `docs/websocket.md` | T140 | `grep -n "写泵" docs/websocket.md` 核对新表述；回归 `go test -count=1 ./websocket` | 已完成 |
| T143 | 【建议修复】P3-4 补 `Read` 侧 `Message.Data` 所有权测试：在 `TestConn` 新增子测试，客户端发送两条消息，handler 保存第一条 `Data` 后继续读取第二条，断言第一条数据内容未被后续读取复用/篡改；不修改实现 | `websocket/conn_test.go` | T139 | `go test -count=1 -v ./websocket -run '^TestConn$'`；`go test -race -count=1 ./websocket -run '^TestConn$'`；回归 `go test -count=1 ./websocket` | 已完成 |
| T144 | 【建议修复】P3-5 补齐配置与子协议边界测试：`TestConfig` 非法值表加入 `WEBSOCKET_PONG_WAIT: "bogus"`，断言 `env.Err()` 含 `WEBSOCKET_PONG_WAIT` 且回退 60s；新增子协议协商测试，服务端 `Config.Subprotocols` 与客户端请求匹配时响应 `Sec-WebSocket-Protocol` 为协商值（按 gorilla 行为）；不修改实现 | `websocket/config_test.go`、`websocket/hub_test.go` | T138、T143 | `go test -count=1 -v ./websocket -run '^(TestConfig\|TestUpgrade)$'`；`go test -race -count=1 ./websocket -run '^TestUpgrade$'`；回归 `go test -count=1 ./websocket` | 已完成 |
| T145 | 【建议修复】P3-6 补 `Conn.Close` 阻塞与 `WriteTimeout` 断言：在 `TestLifecycle` 新增慢客户端场景（缩小读缓冲、不读），`WriteTimeout` 设为短时长，handler 先 `Send` 大 payload 再 `Conn.Close(CloseNormal,"")`；断言 Close 确实等待 pending 写入且耗时受 `WriteTimeout` 上界约束、返回 `nil`，客户端读到 `1000`；仿照 `TestHub/hub_close_waits_bounded_by_write_timeout`，不改实现 | `websocket/lifecycle_test.go` | T136 | `go test -count=1 -v ./websocket -run '^TestLifecycle$'`；`go test -race -count=1 ./websocket -run '^TestLifecycle$'`；回归 `go test -count=1 ./websocket` | 待开始 |
| T146 | 【必须修复（收尾）】阶段 28 收尾：`CHANGELOG.md` 新增 1.21.1 记录 T136–T145（只写已落地修复，不写计划）；核对 `docs/websocket.md` 状态/验收表与实现、`docs/configuration.md` 引用无失实；`docs/README.md` 阶段说明与索引同步；全部任务完成后将阶段 28 任务表整段迁入 `docs/archive/tasks-completed.md`，`docs/tasks.md` §3/§7 更新 | `CHANGELOG.md`、`docs/websocket.md`、`docs/configuration.md`、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md` | T136–T145 | `go test -count=1 -v ./websocket -run '^(TestConfig\|TestUpgrade\|TestConn\|TestHeartbeat\|TestLifecycle\|TestHub)$'`；`go test -race -count=1 ./websocket -run '^(TestConn\|TestHub\|TestLifecycle)$'`；`go build -o /dev/null ./examples/websocket`；`go vet ./websocket ./examples/websocket`；`test -z "$(gofmt -l websocket examples/websocket)"`；`grep -q "^## 1.21.1" CHANGELOG.md`；回归 `go test -count=1 ./websocket` | 待开始 |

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

- 全部任务（T01–T135，阶段 0–27）已完成；任务表与历史进度记录在 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
- 阶段 28 websocket 审查整改（T136–T146）计划已立项、待开始；必须修复 T136–T139（P1-1、P2-1～P2-3），建议修复 T140–T145，收尾 T146；详见 §4。本轮只制定计划，未修改代码。
- 阶段 27 websocket（T130–T135）已完成（任务表已迁入归档）；设计文档 [`websocket.md`](websocket.md)，版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.21.0）。
- 阶段 26 event（T127–T129）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 25 notification（T123–T126）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 24（`gsf build`）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 23（view）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 新需求流程：先确认设计文档（`docs/<module>.md`）→ 在本文件追加阶段任务 → 逐任务验收 → 阶段完成后迁入归档。
