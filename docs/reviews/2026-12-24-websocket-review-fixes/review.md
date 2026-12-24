# websocket 审查整改复审：阶段 28（T136–T146）修复结果

> 状态：已确认｜日期：2026-12-24
> 审查对象：阶段 28 整改结果（提交 `3a1479e`–`a7c29d9`），任务表见 [`archive/tasks-completed.md`](../../archive/tasks-completed.md) 阶段 28
> 基线：阶段 28 计划列出的 P1-1、P2-1～P2-3、P3-1～P3-6 共 10 项发现
> 结论：10 项发现全部按整改范围落地，T136–T146 验收命令通过；无阻塞缺陷。本快照只读。

## 1. 总评

| 维度 | 判定 | 说明 |
|---|---|---|
| 修复完整性 | 通过 | 1013 契约统一、4 处文档表述修正、`Conn.logger` 死字段清理、6 组回归测试补齐，均未夹带计划外行为或 API |
| 契约一致性 | 通过 | `validCloseCode`、`Conn.Close` GoDoc、`docs/websocket.md` 三处接受范围一致；`web.Timeout`/日志/写泵描述与实现一致 |
| 测试有效性 | 通过 | 新用例均能区分修复前后行为（1013 透传、房间隔离 vs 全量广播、队列背压与顺序、提前写入阻塞、Close 等待 pending 写入） |
| 收尾同步 | 通过 | `CHANGELOG.md` 1.21.1、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md` 一致；无断链、无草稿状态文档 |

## 2. 逐项复核

| 发现 | 任务 | 复核结论 | 证据 |
|---|---|---|---|
| P1-1 `1013` 关闭码契约矛盾 | T136 | 已修复 | `validCloseCode` 接受 `CloseTryAgainLater`（1013），其余保留码保持拒绝；`Conn.Close` GoDoc 与 `docs/websocket.md` 两处范围同步；`TestLifecycle/close with 1013 sends 1013` 与校验表覆盖合法/非法码 |
| P2-1 `web.Timeout` 禁配理由失实 | T137 | 已修复 | 文档说明连接上下文经 `context.WithoutCancel` 剥离 deadline/取消，`web.Timeout` 不会取消已升级连接，仅会在连接结束晚于超时后记录误导性 `request timed out`；与 `web/middleware.go` 实现一致；旧表述已删除 |
| P2-2 房间隔离 / 全量广播缺区分性测试 | T138 | 已修复 | `TestHub/room isolation and broadcast to all`：`Broadcast("a")` 仅 `a` 收到，`b` 与未入房间连接读超时无消息；`Broadcast("")` 三连接均收到；未改 `Hub` 实现 |
| P2-3 接收队列 16 背压无测试 | T139 | 已修复 | `TestConn/receive queue backpressure keeps messages in order`：使用 `recvQueueSize`，断言队列达到并维持 16，随后读取全部 `recvQueueSize+4` 条且顺序/内容完整；未改读写泵 |
| P3-1 示例描述声称演示 `Send` | T140 | 已修复 | `docs/websocket.md` 示例说明改为 `Read`/`ReadJSON`/`SendMessage`/`Broadcast`，与 `examples/websocket/main.go` 实际调用一致 |
| P3-2 日志覆盖描述大于实现、`Conn.logger` 未使用 | T141 | 已修复 | 文档收窄为升级失败与 handler error/panic 由包内记录、连接级错误经 `Read` 错误与 `Context` 暴露；`Conn.logger`、`newConn` 的 logger 参数已删除，`Hub.logger` 仍被使用 |
| P3-3 写泵独占写 Close 帧描述不符 | T142 | 已修复 | 文档改为写泵负责数据消息与 Ping，Close 帧由终止路径或 `CloseHandler` 通过 gorilla 允许并发调用的 `WriteControl` 写出；与实现及 gorilla 并发文档一致 |
| P3-4 `Message.Data` 调用方所有权缺 `Read` 侧测试 | T143 | 已修复 | `TestConn/read message data is owned by caller`：保存首条 `Data` 后继续读取第二条，断言首条内容未被复用/篡改 |
| P3-5 `WEBSOCKET_PONG_WAIT` 回退与子协议协商无测试 | T144 | 已修复 | `TestConfig/invalid values fall back` 加入 `WEBSOCKET_PONG_WAIT=bogus`，断言错误含键名且回退 60s；`TestUpgrade/subprotocols negotiate matching value` 断言响应头与 `conn.Subprotocol()` 为 `chat.v2` |
| P3-6 `Conn.Close` 阻塞 / `WriteTimeout` 验收未直接断言 | T145 | 已修复 | `TestLifecycle/close waits for pending write bounded by write timeout`：handler 先 `Send` 4 MiB 再 `Close(1000)`，客户端延迟读取；断言 Close 等待 pending 写入、耗时受上界约束、返回 `nil`，客户端收到 1 条数据与 `1000` 关闭帧 |
| 收尾（文档/CHANGELOG/归档） | T146 | 已修复 | `CHANGELOG.md` 1.21.1 只记录已落地修复；`docs/websocket.md` 状态 `已实现` 且验收表包含 `Close(1013)`；`docs/configuration.md` 引用无失实；阶段 28 任务表迁入归档，`docs/tasks.md` 与 `docs/README.md` 同步 |

## 3. 实际运行的验证

在本快照生成前，于提交 `a7c29d9` 工作区运行：

| 命令 | 结果 |
|---|---|
| `go test -count=1 -v ./websocket -run '^(TestConfig\|TestUpgrade\|TestConn\|TestHeartbeat\|TestLifecycle\|TestHub)$'` | PASS（全部顶层与子测试，`ok ... 2.607s`） |
| `go test -race -count=1 ./websocket -run '^(TestConn\|TestHub\|TestLifecycle)$'` | PASS（`ok ... 2.567s`） |
| `go test -count=5 ./websocket -run '^(TestLifecycle\|TestHub\|TestConn)$'` | PASS（重复 5 轮，`ok ... 4.841s`） |
| `go vet ./websocket ./examples/websocket` | PASS |
| `test -z "$(gofmt -l websocket examples/websocket)"` | PASS |
| `go build -o /dev/null ./examples/websocket` | PASS |
| 文档链接与草稿状态检查（`docs/` 相对链接、`> 状态：草稿`） | PASS（无断链、无草稿） |

## 4. 非阻塞观察（不要求修改）

- T145 用例的 pending 写入在客户端延迟 100ms 后完成，未强制触发 `WriteTimeout` 超时路径（该路径已由 `TestHub/hub close waits bounded by write timeout` 覆盖）；上界断言与参考用例同为 `3*WriteTimeout`，符合任务写法。
- T138 全量广播阶段重建了三条新连接：gorilla 读超时后连接不可再用，测试注释已说明；同一 Hub 上仍完成了房间隔离与全量广播的区分验证。
- T143 数据所有权当前由 gorilla `ReadMessage` 每条消息分配新切片保证；测试固化了对外契约，未来升级 gorilla 时若行为变化会被用例捕获。
