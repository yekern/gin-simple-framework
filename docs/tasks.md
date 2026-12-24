# 分片实现任务计划

> 状态：已确认｜日期：2026-12-24
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（阶段 0–24 模块均为 `已实现`；阶段 25 `notification` 进行中（T123–T125 已完成，T126 待开始）；`event` 已确认待开发；T01–T122 全部完成）
> 已完成任务归档：[`archive/tasks-completed.md`](archive/tasks-completed.md)（T01–T122，阶段 0–24，只读）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> 当前阶段：阶段 25 notification（T123–T125 已完成，T126 待开始）、阶段 26 event（T127–T129）待开始；阶段 0–24 已完成；新阶段按依赖顺序追加到本文 §3 / §4，阶段完成后整段迁入归档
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

已完成阶段：阶段 0–24（T01–T122），任务表与总览见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。

未完成阶段：阶段 25 notification（T123–T125 已完成，T126 待开始）、阶段 26 event（T127–T129），任务表见 §4。

## 4. 任务清单

待开始阶段按顺序追加如下，列固定为：

```text
| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
```

### 阶段 25：notification（消息通知 + 站内消息，T123–T126）

> 设计依据：[`notification.md`](notification.md)（`已确认`）。频道化消息投递 + 站内消息收件箱；不进入 `app` 装配；`NOTIFICATION_*` 仅配置站内消息存储。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T123 | 配置与站内消息存储：`Config`/`ConfigFromEnv`（`NOTIFICATION_DB_CONNECTION` 空选默认连接、`NOTIFICATION_DB_TABLE=notifications`、空表名归一、非法表名记入 `env.Err()` 并回退）；`NewInbox` 校验表名、非 nil `DB`、连接解析；`CreateInboxTable`/`DropInboxTable`（`notifications` 表列与索引）；`StoredMessage`；`List`（按 `id DESC`、`UnreadOnly`、`Limit` 默认 20 上限 100、`Offset` 校验）、`UnreadCount`、`MarkRead`（只更新未读行、幂等返回行数）、`MarkAllRead`、`Delete`、`Data` JSON 往返与非法值报错、收件人隔离；SQLite 单元测试 + MySQL/PostgreSQL 集成用例按环境变量跳过 | `notification/config.go`、`notification/inbox.go`、`notification/config_test.go`、`notification/inbox_test.go` | 无 | `go test -count=1 -v ./notification -run '^TestConfig$'`；`go test -count=1 -v ./notification -run '^TestInbox$'`；`go test -count=1 -v ./notification -run '^TestDatabaseIntegration$'`（未设环境变量时 skip 并注明） | 已完成 |
| T124 | 频道与通知发送：`Text`、`Messages`、`Notification[N]`、`Channel`、`NewChannel[N,R,M]`（名称 `^[a-z][a-z0-9_]*$`、重名/非法名与 nil `route`/`send` 由 `New` 返回错误）、`Notifier`/`New`/`Send`/`Channels`（先准备全部收件人并校验频道/载荷/路由，再按收件人顺序与频道注册顺序投递；缺省/nil/`route=false`/收件人类型不匹配跳过；未知频道、载荷类型不匹配、`Messages` 错误时不投递任何消息；投递首错停止且错误含频道名与收件人键；零收件人 no-op；nil 通知报错）、`InboxChannel`（`inbox` 名称、`Text` 载荷写入站内消息）；并发 `Send` | `notification/notification.go`、`notification/channel.go`、`notification/inbox.go`（频道部分）、`notification/channel_test.go`、`notification/send_test.go` | T123 | `go test -count=1 -v ./notification -run '^(TestChannel\|TestSend)$'`；`go test -race -count=1 ./notification -run '^TestSend$'` | 已完成 |
| T125 | 日志频道：`LogChannel[N]`（`log` 名称、`Text` 载荷；nil logger 用 `slog.Default()`；Info 级记录 `component=notification`、`channel=log`、`recipient`/`type`/`title`/`body`/`link`；不访问数据库） | `notification/log.go`、`notification/log_test.go` | T124 | `go test -count=1 -v ./notification -run '^TestLogChannel$'` | 已完成 |
| T126 | 收尾：`examples/notification` 编译通过（建表、发送、未读列表/计数、标记已读）；`docs/notification.md` 状态改 `已实现`；`docs/configuration.md` 新增 `NOTIFICATION_*` 汇总；`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md` 同步；全包测试与静态检查 | `examples/notification/**`、`docs/notification.md`、`docs/configuration.md`、`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md` | T123–T125 | `go test -count=1 -v ./notification -run '^(TestConfig\|TestChannel\|TestSend\|TestInbox\|TestLogChannel)$'`；`go test -count=1 -v ./notification -run '^TestDatabaseIntegration$'`（未设环境变量时 skip 并注明）；`go build -o /dev/null ./examples/notification`；`go vet ./notification ./examples/notification`；`test -z "$(gofmt -l notification examples/notification)"` | 待开始 |

### 阶段 26：event（事件分发与监听，T127–T129）

> 设计依据：[`event.md`](event.md)（`已确认`）。进程内泛型事件分发与队列监听；不进入 `app` 装配；无环境变量配置。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T127 | 事件分发核心：`Listener`、`Listen[E]`、`ContinueOnError`（返回副本）、`Info`、`Dispatcher`、`New`（nil handler 校验）、`Dispatch`（精确类型/接口实现/`any` 匹配；注册顺序同步执行；首错停止；`ContinueOnError` 继续并 `errors.Join`；`nil` 事件返回 `ErrNilEvent`；`ctx` 原样传递；panic 不 recover）、`HasListeners`、`Listeners`（元数据副本）、nil 分发器安全；并发 `Dispatch` | `event/event.go`、`event/event_test.go` | 无 | `go test -count=1 -v ./event -run '^(TestListen\|TestDispatch\|TestListeners)$'`；`go test -race -count=1 ./event -run '^TestDispatch$'` | 待开始 |
| T128 | 队列监听：`ListenQueued[E,J](q, func(E) J)` 在派发时调用 `q.Dispatch` 入队并返回队列错误；nil 队列由 `New` 拒绝；任务未注册返回队列错误；`ContinueOnError` 下入队失败不阻止后续监听 | `event/event.go`（队列监听部分）、`event/queue_test.go` | T127、T30 | `go test -count=1 -v ./event -run '^TestQueued$'` | 待开始 |
| T129 | 收尾：`examples/event` 编译通过（精确/接口监听、`ContinueOnError`、`Listeners` 元数据）；`docs/event.md` 状态改 `已实现`；`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md` 同步；全包测试与静态检查 | `examples/event/**`、`docs/event.md`、`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md` | T127、T128 | `go test -count=1 -v ./event -run '^(TestListen\|TestDispatch\|TestListeners\|TestQueued)$'`；`go test -race -count=1 ./event -run '^TestDispatch$'`；`go build -o /dev/null ./examples/event`；`go vet ./event ./examples/event`；`test -z "$(gofmt -l event examples/event)"` | 待开始 |

阶段全部完成后，把该阶段的标题、说明与任务表整段迁入 [`archive/tasks-completed.md`](archive/tasks-completed.md)，§3 只保留一行完成记录。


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

- 全部任务（T01–T122，阶段 0–24）已完成；任务表与历史进度记录在 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
- 阶段 25 notification（T123–T126）：T123–T125 已完成，T126 待开始；设计文档 [`notification.md`](notification.md) 已确认。
- 阶段 26 event（T127–T129）待开始；设计文档 [`event.md`](event.md) 已确认。
- 阶段 24（`gsf build`）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 23（view）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 新需求流程：先确认设计文档（`docs/<module>.md`）→ 在本文件追加阶段任务 → 逐任务验收 → 阶段完成后迁入归档。
