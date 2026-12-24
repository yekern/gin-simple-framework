# event 设计（事件分发与监听）

> 状态：已实现｜日期：2026-12-24
> 用法示例：`examples/event/main.go`
> 包路径：`github.com/yekern/gin-simple-framework/event`
> 模块装配：不进入 `app` 装配（无 `App.Events`，不读 `EVENT_*` 配置）；由业务在装配处构造 `event.New(...)` 并注入需要派发事件的代码、路由或命令。
> 关联文档：[queue.md](queue.md)、[app.md](app.md)

## 一句话

`event` 是**可选的进程内事件分发包**：事件是任意 Go 值，监听器是 `func(ctx, E) error`；`Dispatcher` 按注册顺序同步执行匹配的监听器（精确类型、接口实现或 `any`），支持“单个监听失败不阻止后续”的 `ContinueOnError` 和把事件转成队列任务的 `ListenQueued`。不依赖全局变量/容器，不进入 `app` 装配，不内置日志、WebSocket 广播或事务提交后钩子。

## 怎么用

```go
type OrderPlaced struct {
    OrderID int64
    Email   string
}

type Auditable interface {
    AuditEntry() string
}

func (e OrderPlaced) AuditEntry() string { return fmt.Sprintf("order %d placed", e.OrderID) }

events, err := event.New(
    // 同一事件按注册顺序执行
    event.Listen(func(ctx context.Context, e OrderPlaced) error {
        return sendReceipt(ctx, e.Email)
    }),
    // 接口监听：所有实现 Auditable 的事件都会进来
    event.Listen(func(ctx context.Context, e Auditable) error {
        _, err := db.ExecContext(ctx, "insert into audit_logs(entry) values (?)", e.AuditEntry())
        return err
    }),
    // ContinueOnError：本监听失败不阻止后续监听，错误最终合并返回
    event.Listen(func(ctx context.Context, e OrderPlaced) error {
        return notifyWarehouse(ctx, e.OrderID)
    }).ContinueOnError(),
    // 队列监听：把事件转成队列任务，交给 queue:work 的 Worker 执行
    event.ListenQueued(q, func(e OrderPlaced) any {
        return jobs.SendOrderReceipt{OrderID: e.OrderID, Email: e.Email}
    }),
)
if err != nil {
    return err // nil handler、nil 队列等构造错误
}

// 派发：同步等待所有（队列监听只等待入队结果）
if err := events.Dispatch(ctx, OrderPlaced{OrderID: 42, Email: "tom@example.com"}); err != nil {
    return err
}

if events.HasListeners(OrderPlaced{}) {
    // 可按事件类型判断是否有监听器，避免无意义的准备开销
}

for _, info := range events.Listeners() {
    slog.Info("listener", "event", info.Event, "listener", info.Listener, "queued", info.Queued)
}
```

完整示例见 `examples/event/main.go`。

## 类型与 API

```go
// Listener 是监听器的不透明值，由 Listen / ListenQueued 构造。
type Listener struct{ /* 事件类型、处理函数/队列构建函数、选项 */ }

// Listen 为事件类型 E 注册监听器；E 可以是具体类型、接口或 any。
// handle 为 nil 时构造出的 Listener 无效，event.New 返回错误。
func Listen[E any](handle func(ctx context.Context, event E) error) Listener

// ListenQueued 把事件 E 构造成队列任务 J 并立即入队（不等待 Worker 执行）。
// q 为 nil、job 为 nil 时构造出的 Listener 无效，event.New 返回错误。
func ListenQueued[E, J any](q *queue.Queue, job func(event E) J) Listener

// ContinueOnError 返回副本：该监听器返回错误时不停止后续监听器，
// 全部匹配监听器执行完后把错误 errors.Join 返回。
func (l Listener) ContinueOnError() Listener

// Info 是 Listeners 返回的监听器元数据（按注册顺序）。
type Info struct {
    Event           string // 事件类型名（接口或具体类型）
    Listener        string // 监听函数名；函数名不可得时为空
    Queued          bool
    ContinueOnError bool
}

type Dispatcher struct{ /* 构造后只读的监听器列表与按事件类型的匹配缓存 */ }

// New 校验监听器并返回分发器；允许同一监听器登记多次（会执行多次）。
func New(listeners ...Listener) (*Dispatcher, error)

// Dispatch 按注册顺序执行匹配 event 动态类型的监听器。
// event 为 nil 返回 ErrNilEvent。
func (d *Dispatcher) Dispatch(ctx context.Context, event any) error

// HasListeners 报告是否有监听器会接收 event（nil 事件返回 false）。
func (d *Dispatcher) HasListeners(event any) bool

// Listeners 返回监听器元数据副本（按注册顺序）。
func (d *Dispatcher) Listeners() []Info

var ErrNilEvent = errors.New("event: nil event")
```

- 监听器匹配：事件按 `Dispatch` 传入的动态类型匹配。`E` 为具体类型时要求动态类型完全相同（`OrderPlaced{}` 与 `*OrderPlaced` 是两种类型）；`E` 为接口时要求动态类型实现该接口；`E` 为 `any` 时接收所有事件。
- `Dispatcher` 方法对 nil 接收者安全：`nil` 分发器不执行任何监听器，`Dispatch` 对非 nil 事件返回 nil（`nil` 事件仍返回 `ErrNilEvent`），`HasListeners` 返回 false，`Listeners` 返回 nil。

## 行为规则

- **顺序与同步**：`Dispatch` 在调用方 goroutine 上按注册顺序执行所有匹配监听器；不并发执行、不改变顺序、不去重。`ListenQueued` 的监听器在派发时只调用 `q.Dispatch(ctx, job(event))` 并入队（拿到任务 ID 后丢弃），不等待 Worker 执行。
- **错误策略**：默认监听器返回 error 时立即停止执行后续监听器并返回该 error；标记了 `ContinueOnError` 的监听器出错时记录错误后继续执行后续监听器。若最终有错误，返回 `errors.Join(所有错误)`（单错误时保持原 error 可用 `errors.Is/As` 判断）。入队失败同样按该策略处理。
- **不 recover**：监听器 panic 不在 `event` 内捕获，直接向上传播（HTTP 请求由 `web.Recovery` 兜底，队列任务由 Worker 兜底）；需要自定义恢复时由监听器自身处理。
- **队列监听**：`ListenQueued` 构造的任务类型必须在 `queue.Open(..., jobs...)` 中注册，否则 `Dispatch` 返回 `queue` 的“未注册任务”错误（默认停止，其余策略同上）。队列名、重试、超时由任务自身实现 `queue.Optioned`（`JobOptions()`）决定，`event` 不另设队列选项。
- **上下文**：`Dispatch` 把传入的 `ctx` 原样交给每个监听器与队列入队调用；`event` 不向 ctx 写入值、不读取全局状态。
- **并发**：`Dispatcher` 构造后只读，`Dispatch`/`HasListeners`/`Listeners` 可并发调用；监听器函数与队列构建函数由调用方保证并发安全。注册只在构造阶段进行，不提供运行时 `Register/Remove`。
- **错误文本**：错误由监听器/队列原样返回（`errors.Join` 包装），`event` 不重写错误消息、不记录日志。

## 文件布局

```text
event/
├── event.go     // Listener、Listen、ListenQueued、Dispatcher、New、Dispatch、HasListeners、Listeners、Info、ErrNilEvent
└── *_test.go
```

示例：`examples/event/main.go`。

## 边界与不做

- 不进入 `app` 装配，不提供 `App.Events`，不读 `EVENT_*` 配置；事件分发器由业务显式构造并注入（不使用 context scope / 全局单例）。
- 不做 WebSocket 广播（`broadcast`）、SMTP/消息通知（属 `notification`）、模型事件、事件持久化/重放/事件表、延迟/去抖/节流。
- 不做数据库事务提交后延迟执行（`database` 包不提供按 ctx 追踪事务的能力）；需要“提交后再通知”时由业务在事务成功后自行派发，或使用队列监听（入队动作仍在调用方事务外执行）。
- 不做重试、死信、超时或并发执行；这些能力由队列任务（`queue`）承担，`ListenQueued` 只负责入队。
- 不提供测试 Fake/录制器与 `event:list` 命令；`Listeners()` 只提供元数据供业务/后续命令使用。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 监听器构造与匹配 | `Listen` 精确类型、接口实现、`any` 三种匹配；`OrderPlaced` 与 `*OrderPlaced` 区分；同监听器多次登记执行多次；`ContinueOnError` 返回副本不改原值；`New` 拒绝 nil handler/nil 队列 | `go test -count=1 -v ./event -run '^TestListen$'` |
| 派发与错误策略 | 按注册顺序执行；首错停止；`ContinueOnError` 继续并 `errors.Join`；`Dispatch` nil 事件返回 `ErrNilEvent`；`ctx` 原样传入；`HasListeners` 正确；nil 分发器安全；并发 `Dispatch` 通过 `-race` | `go test -count=1 -v ./event -run '^TestDispatch$'`；`go test -race -count=1 ./event -run '^TestDispatch$'` |
| 队列监听 | `ListenQueued` 调用 `queue.Dispatch` 入队并返回队列错误；任务未注册时返回错误；`ContinueOnError` 下入队失败不阻止后续监听 | `go test -count=1 -v ./event -run '^TestQueued$'` |
| 元数据 | `Listeners()` 按注册顺序返回事件名、函数名、`Queued`/`ContinueOnError` 标志；返回副本不被调用方修改 | `go test -count=1 -v ./event -run '^TestListeners$'` |
| 示例构建 | `examples/event/main.go` 可编译 | `go build -o /dev/null ./examples/event` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-06 全部采用默认值）。

| ID | 默认决策 |
|---|---|
| Q-01 | 独立 `event` 包，不进入 `app` 装配、不读环境变量；`event.New(listeners...)` 显式构造并注入，不使用全局分发器/context 作用域 |
| Q-02 | 事件为任意 Go 值；`Listen[E]` 按动态类型精确匹配，`E` 为接口匹配实现、`any` 匹配全部；按注册顺序同步执行，不做优先级/去重/并发 |
| Q-03 | API：`Listen` / `ListenQueued` / `Listener.ContinueOnError` / `New`（返回 `(*Dispatcher, error)`）/ `Dispatch` / `HasListeners` / `Listeners` / `ErrNilEvent`；`Dispatch(nil)` 返回错误而非 panic |
| Q-04 | 错误策略：默认首错停止；`ContinueOnError` 继续并 `errors.Join`；监听器 panic 不 recover；`ctx` 原样传递；不记录日志 |
| Q-05 | 队列监听：`ListenQueued[E, J](q, func(E) J)` 在派发时调用 `q.Dispatch` 入队，不等待 Worker；任务需在 `queue.Open` 注册，队列选项由任务自身 `JobOptions()` 决定；`event` 不提供重试/延迟参数 |
| Q-06 | 不做事务提交后延迟执行、广播/WebSocket、模型事件、事件持久化、Fake/录制器、`event:list` 命令与运行时注册/移除 |
