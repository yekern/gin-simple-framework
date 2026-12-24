# 分片实现任务计划

> 状态：已确认｜日期：2026-12-24
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（阶段 0–26 模块均为 `已实现`；`websocket` 已确认待开发；T01–T129 全部完成）
> 已完成任务归档：[`archive/tasks-completed.md`](archive/tasks-completed.md)（T01–T129，阶段 0–26，只读）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> websocket 规划审查：[`reviews/2026-12-24-websocket-plan/review.md`](reviews/2026-12-24-websocket-plan/review.md)
> 当前阶段：阶段 27 websocket（T130–T135）待开始；阶段 0–26 已完成；新阶段按依赖顺序追加到本文 §3 / §4，阶段完成后整段迁入归档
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

已完成阶段：阶段 0–26（T01–T129），任务表与总览见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。

待开始阶段：阶段 27 websocket（T130–T135），任务表见 §4。

## 4. 任务清单

待开始阶段按顺序追加如下，列固定为：

```text
| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
```

阶段全部完成后，把该阶段的标题、说明与任务表整段迁入 [`archive/tasks-completed.md`](archive/tasks-completed.md)，§3 只保留一行完成记录。

### 阶段 27：websocket（WebSocket 连接与房间广播，T130–T135）

> 设计依据：[`websocket.md`](websocket.md)（`已确认`）。底层封装 `github.com/gorilla/websocket`，业务代码不直接 import gorilla；不进入 `app` 装配；`WEBSOCKET_*` 仅在 `websocket.ConfigFromEnv` 读取。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T130 | 配置、来源与构造：`Config`/`DefaultConfig`/`ConfigFromEnv`（7 个 `WEBSOCKET_*` 键，非法值记 `env.Err()` 并回退，`PingInterval >= PongWait` 一并回退）；`New(cfg)` 校验负时长/非正 limit 与 buffer/跨字段约束/来源解析并返回含字段错误；默认同源（Origin host == 请求 Host，无 Origin 放行）、`AllowedOrigins` 精确匹配（scheme+host 大小写不敏感，不支持 `*`）、`CheckOrigin` 覆盖；`go.mod` 新增直接依赖 `github.com/gorilla/websocket` | `websocket/config.go`、`websocket/config_test.go`、`go.mod`、`go.sum` | 无 | `go test -count=1 -v ./websocket -run '^TestConfig$'`；`go list -m github.com/gorilla/websocket` | 已完成 |
| T131 | 握手升级与生命周期：`Hub.Handler` 原始端点（GET + Upgrade 握手、来源拒绝、握手失败返回明文 HTTP 4xx 不写 JSON 封套、成功升级返回 `(nil,nil)`、nil handle 升级前报错）；上游中间件鉴权失败不升级；`HandlerFunc` 返回 nil → `1000`、error → `1011` 并记日志（`component=websocket`，不含消息内容）、panic → 包内 recover + `1011`；连接上下文关闭时取消且 `c.Request.Context()` 同步；`Conn.Close` 写 Close 帧阻塞至写出或 `WriteTimeout`、幂等；非法关闭码（非 1000–1003/1007–1011/3000–4999）与非法原因（非 UTF-8 或 >123 字节）被拒绝 | `websocket/hub.go`、`websocket/conn.go`、`websocket/hub_test.go`、`websocket/lifecycle_test.go` | T130 | `go test -count=1 -v ./websocket -run '^(TestUpgrade\|TestLifecycle)$'` | 已完成 |
| T132 | 连接读写与慢客户端：`Conn.Read`/`ReadJSON`/`Send`/`SendMessage`（文本/二进制/JSON、`Message.Data` 由调用方拥有、`SendMessage` 复制数据、非法 `MessageType` 返回 `ErrInvalidMessageType`）；内部读泵（控制帧内部处理、接收队列 16 背压）与写泵；`ReadJSON` 解码错误返回原始错误且不关闭连接；`Send` JSON 编码错误不关闭连接；`Send`/`SendMessage` 异步排队，队列满返回 `ErrSendQueueFull` 并以 `1013` 关闭，已关闭返回 `ErrClosed`；`ReadLimit` 超限以 `1009` 关闭并返回 `*CloseError{Code:1009}`；对端 Close 帧返回 `*CloseError`，断开/写失败取消上下文并返回包装 `ErrClosed`；`Read`/`ReadJSON` 单消费者、`Send`/`SendMessage`/`Close` 并发安全（`-race`） | `websocket/conn.go`、`websocket/conn_test.go` | T131 | `go test -count=1 -v ./websocket -run '^TestConn$'`；`go test -race -count=1 ./websocket -run '^TestConn$'` | 待开始 |
| T133 | 心跳与超时：写泵按 `PingInterval` 发送 Ping，读泵按 `PongWait` 设置读截止并在 Pong/数据帧续期；无活动超过 `PongWait` 以 `1001` 关闭并取消上下文，`Read` 返回包装 `ErrClosed`；单次写超过 `WriteTimeout` 关闭连接 | `websocket/conn.go`（心跳/超时部分）、`websocket/heartbeat_test.go` | T131、T132 | `go test -count=1 -v ./websocket -run '^TestHeartbeat$'` | 待开始 |
| T134 | Hub 房间、广播与停机：`Join`/`Leave` 幂等、空房间名忽略、已关闭连接 no-op；房间区分大小写与隔离；`Broadcast(room, payload)` JSON 编码一次（编码错误返回且不发送）、返回成功入队数、慢客户端/已关闭连接跳过；`BroadcastMessage` 原样文本/二进制；`room==""` 广播全部登记连接；`Count(room)`（`""` 为全部）；经 `Hub.Handler` 升级的连接自动登记、关闭后自动从全部房间与登记表移除；`Hub.Close` 幂等、以 `1001` 关闭全部连接并等待（受 `WriteTimeout` 约束），关闭后新请求在升级前返回 `ErrClosed`、`Broadcast` 返回 `ErrClosed`、`Count` 为 0；并发 `Join`/`Leave`/`Broadcast`/`Close` 通过 `-race` | `websocket/hub.go`（房间/广播部分）、`websocket/hub_test.go` | T131、T132 | `go test -count=1 -v ./websocket -run '^TestHub$'`；`go test -race -count=1 ./websocket -run '^TestHub$'` | 待开始 |
| T135 | 收尾：`examples/websocket` 编译通过（`/ws/echo` 与 `/ws/rooms/:room`、停机关闭）；`docs/websocket.md` 状态改 `已实现`；`docs/configuration.md` 新增 `WEBSOCKET_*` 汇总与「仅在业务代码手动接入」清单；`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md`（1.21.0）同步 | `examples/websocket/**`、`docs/websocket.md`、`docs/configuration.md`、`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md` | T130–T134 | `go test -count=1 -v ./websocket -run '^(TestConfig\|TestUpgrade\|TestConn\|TestHeartbeat\|TestLifecycle\|TestHub)$'`；`go test -race -count=1 ./websocket -run '^(TestConn\|TestHub)$'`；`go build -o /dev/null ./examples/websocket`；`go vet ./websocket ./examples/websocket`；`test -z "$(gofmt -l websocket examples/websocket)"` | 待开始 |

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

- 全部任务（T01–T129，阶段 0–26）已完成；任务表与历史进度记录在 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
- 阶段 27 websocket（T130–T135）已确认待开始：设计文档 [`websocket.md`](websocket.md)，任务表见 §4。
- 阶段 26 event（T127–T129）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 25 notification（T123–T126）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 24（`gsf build`）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 23（view）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 新需求流程：先确认设计文档（`docs/<module>.md`）→ 在本文件追加阶段任务 → 逐任务验收 → 阶段完成后迁入归档。
