# websocket 规划审查：设计文档与阶段 27 任务表

> 状态：已确认｜日期：2026-12-24
> 审查对象：[`docs/websocket.md`](../../websocket.md)（已确认）、[`docs/tasks.md`](../../tasks.md) §4 阶段 27（T130–T135）、`examples/websocket/main.go`
> 基线：`docs/README.md` 模块索引（阶段 0–26 已归档，阶段 27 待开始）
> 结论：发现 6 项规划缺陷（P1 3 项、P2 3 项），已直接修订 `docs/tasks.md` 与 `docs/websocket.md`；修订后任务链无环、依赖均指向更小 ID、验收命令与设计验收表逐一对应，可开始 T130。本快照只读。

## 1. 总评

| 维度 | 判定 | 说明 |
|---|---|---|
| 规划覆盖 | 合理 | 5 个实现任务 + 1 个收尾任务覆盖配置/来源、握手与生命周期、连接读写与慢客户端、心跳与超时、Hub 房间广播与停机、示例与文档同步 |
| 任务链条 | 合理 | 依赖均指向更小 ID：T130 → T131 → T132 → T133；T134 依赖 T131、T132；T135 依赖 T130–T134；无孤立任务、无后置依赖 |
| 模块边界 | 合理 | 独立包、不进入 `app` 装配、不读配置自动启用；业务不直接 import gorilla；包内读写泵与 `Hub` 职责与 `docs/websocket.md`「一句话」「边界与不做」一致 |
| 冲突 | 已修订 | 切片边界原把 `Read` 关闭行为写入 T131、T134 原漏声明对 T132 的依赖；`WEBSOCKET_*` 配置汇总原未进入收尾任务 |
| 任务验收 | 合理 | 每条任务验收命令均带 `-count=1 -v`（`go test`），并发用例带 `-race -count=1`，测试名与 `docs/websocket.md` 验收表一致；示例构建挂在 T135 |
| 设计状态 | 已确认 | `docs/websocket.md` 状态为 `已确认`，Q-01～Q-08 按默认决策确认；配置小节标题与验收表状态一致 |

## 2. 审查发现与修订

| 级别 | 发现 | 依据 | 修订（已改任务表/设计文档） |
|---|---|---|---|
| P1 | 切片边界交叉：T131 原写“`Conn.Close` 调用后可重复读取返回 `*CloseError`/包装 `ErrClosed`”，而 `Read` 在 T132 才实现 | T131/T132 行为与文件划分 | 从 T131 移除读取断言；T132 覆盖 `Read` 关闭错误契约（`*CloseError` / 包装 `ErrClosed`） |
| P1 | 设计验收表把跨切片断言放错测试：`TestLifecycle` 原含 `Hub.Close` 与新请求拒绝（T134 才有 `Hub` 关闭语义）；`TestConn` 原含关闭码/原因校验（T131 的 `Conn.Close`）；`TestHeartbeat` 原含队列满 `1013`（T132 的发送队列） | `docs/websocket.md` 原验收表 vs 任务切片 | 验收表重分配：关闭码/原因 → `TestLifecycle`；队列满/`1013`/对端断开取消上下文 → `TestConn`；`Hub.Close`/关闭后拒绝升级与 `ErrClosed`/`Count=0` → `TestHub`；`TestHeartbeat` 只保留 Ping/Pong/`PongWait`/写超时 |
| P1 | 配置键漂移风险：新增 7 个 `WEBSOCKET_*` 键未进入 `docs/configuration.md` 汇总，也未进入「仅在业务代码手动接入」清单 | 仓库规则：`configuration.md` 汇总全部环境变量 | T135 明确新增 `WEBSOCKET_*` 汇总与手动接入清单，并列入主要文件 |
| P2 | 依赖元数据缺失：T134（广播/自动清理）依赖 T132 的 `SendMessage`/接收队列/`Done`，原未声明；T130 未声明 `go.mod`/`go.sum` 变更与依赖验证 | T132 产出、T134 行为 | T134 依赖改为 `T131、T132`；T130 主要文件加 `go.mod`/`go.sum`，验收加 `go list -m github.com/gorilla/websocket` |
| P2 | 配置来源规则含糊：`WEBSOCKET_ALLOWED_ORIGINS` 含非法条目时是整表回退还是忽略条目，原文档未写 | `docs/websocket.md` 配置小节 | 明确非法条目记 `env.Err()` 并忽略、其余合法条目保留；`New` 对直接构造的非法来源返回错误 |
| P2 | 状态同步遗漏：`docs/README.md` 顶部当前阶段与 `tasks.md` 行、`docs/tasks.md` §3/§7 需同步阶段 27；新增审查快照需挂索引 | 文档治理：索引可达、单一事实源 | 已同步 README 顶部、索引行、任务与验收表、tasks §3/§7；本快照已挂 README 与 tasks 头部 |

## 3. 归属映射（任务 → 测试）

| 任务 | 验收测试 | 关键覆盖 |
|---|---|---|
| T130 | `TestConfig` | 默认值、7 键、非法值回退、跨字段回退、来源解析/匹配、`New` 校验、`go.mod` 直接依赖 |
| T131 | `TestUpgrade`、`TestLifecycle` | 升级握手、来源拒绝、握手失败 4xx、中间件鉴权、`(nil,nil)`、返回 nil/error/panic 关闭码、上下文取消、`Conn.Close` 与关闭码/原因校验 |
| T132 | `TestConn`（含 `-race`） | `Read`/`ReadJSON`/`Send`/`SendMessage`、编码/解码错误、数据复制、发送队列满 `1013`、读限制 `1009`、关闭错误、并发安全 |
| T133 | `TestHeartbeat` | Ping 间隔、Pong/数据续期、`PongWait` 超时 `1001`、`WriteTimeout` |
| T134 | `TestHub`（含 `-race`） | 房间幂等/隔离、广播编码一次与入队数、全部连接广播、自动清理、`Hub.Close` 1001、关闭后行为、并发 |
| T135 | 全量 websocket 测试 + 示例构建 + vet/gofmt | `examples/websocket` 编译、`docs/configuration.md`、文档状态、`CHANGELOG.md` 1.21.0 |

## 4. 保留风险与边界（不阻塞）

- 跨进程/多实例广播不在本期范围（多实例需业务经 `redis`/`queue` 另行同步），文档已列为非目标。
- hijacked 连接不受 `http.Server.Shutdown` 覆盖；文档与示例均要求应用调用 `hub.Close()`，T134 验收该行为，T135 验收示例。
- `permessage-deflate` 压缩、Token 握手协议、客户端拨号器与房间权限 API 均明确不做；后续如有需求另行立项，不在本阶段追加任务。
