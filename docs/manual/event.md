# event 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/event/`
> 设计文档：[docs/event.md](../event.md)｜[docs/queue.md](../queue.md)｜[docs/logging.md](../logging.md)

## 能做什么

- 用 `event.New(listeners...)` 显式构造进程内事件分发器 `*event.Dispatcher`，不依赖全局单例/容器；
- 监听器按动态类型匹配：具体类型、接口实现或 `any`；同一事件按注册顺序同步执行；
- 默认监听器首个错误立即停止；`Listener.ContinueOnError()` 让该监听器失败后继续执行后续监听器，最终用 `errors.Join` 汇总；
- `ListenQueued` 把事件转换为队列任务并入队（不等待 Worker 执行），由队列负责任务重试/死信；
- `HasListeners` 判断某事件是否有监听器，`Listeners()` 返回注册顺序的监听器元数据。

完整 API、匹配规则与边界见 [docs/event.md](../event.md)。

## 运行前准备

- Go 1.27.3 及以上；事件分发本身不需要外部服务与配置。
- 示例没有 `.env.example`，直接在该目录运行。若使用 `ListenQueued`，需要先 `queue.Open` 并登记对应作业类型（`queue` 驱动可能依赖 Redis/数据库）。

```bash
cd examples/event
```

## 快速开始

```bash
cd examples/event
go run .
```

预期输出包含 `OrderPlaced 已注册监听器`、按注册顺序执行的 `发送收据`/`记录审计`/`准备发货`、`部分监听失败`（WARN，来自故意失败的 `ContinueOnError` 监听器）以及多条 `监听器` 元数据，无 `level=ERROR`：

```text
... INFO OrderPlaced 已注册监听器
... INFO 发送收据 email=tom@example.com order=42
... INFO 记录审计 entry="order 42 placed"
... INFO 准备发货 order=42
... WARN 部分监听失败 err=通知服务暂不可用
... INFO 监听器 event=main.OrderPlaced listener=... queued=false continue_on_error=false
... INFO 监听器 event=main.Auditable listener=... queued=false continue_on_error=false
... INFO 监听器 event=main.OrderPlaced listener=... queued=false continue_on_error=true
```

## 功能：事件与监听器匹配

示例定义事件与接口：

```go
type OrderPlaced struct {
	OrderID int64
	Email   string
}

type Auditable interface {
	AuditEntry() string
}

func (e OrderPlaced) AuditEntry() string {
	return fmt.Sprintf("order %d placed", e.OrderID)
}
```

注册监听器时按事件类型声明：

```go
events, err := event.New(
	event.Listen(func(ctx context.Context, e OrderPlaced) error {
		logger.Info("发送收据", "email", e.Email, "order", e.OrderID)
		return nil
	}),
	event.Listen(func(ctx context.Context, e Auditable) error {
		logger.Info("记录审计", "entry", e.AuditEntry())
		return nil
	}),
	event.Listen(func(ctx context.Context, e OrderPlaced) error {
		return errors.New("通知服务暂不可用")
	}).ContinueOnError(),
	event.Listen(func(ctx context.Context, e OrderPlaced) error {
		logger.Info("准备发货", "order", e.OrderID)
		return nil
	}),
)
```

- `E` 为具体类型时要求 `Dispatch` 传入的动态类型完全一致（`OrderPlaced` 与 `*OrderPlaced` 是两种类型）；`E` 为接口时匹配所有实现该接口的动态类型；`E` 为 `any` 时接收所有事件；
- `Listen` 的 handler 为 nil、`ListenQueued` 的队列/job 为 nil 时 `event.New` 返回错误；同一监听器可登记多次（执行多次）；
- `Dispatcher` 构造后只读，可在多个请求/任务间并发 `Dispatch`/`HasListeners`/`Listeners`；监听器函数自身的并发安全由调用方保证。

## 功能：派发与错误策略

示例派发事件并在有监听器时记录：

```go
if events.HasListeners(OrderPlaced{}) {
	logger.Info("OrderPlaced 已注册监听器")
}

if err := events.Dispatch(ctx, OrderPlaced{OrderID: 42, Email: "tom@example.com"}); err != nil {
	logger.Warn("部分监听失败", "err", err)
}
```

- `Dispatch` 在调用方 goroutine 按注册顺序同步执行所有匹配监听器，不并发、不去重、不改变顺序；`ctx` 原样传给每个监听器；
- 默认某个监听器返回 error 时立即停止并返回该错误；标记 `ContinueOnError` 的监听器失败时继续执行后续监听器；
- 最终有多个错误时返回 `errors.Join`；单错误时保留原始 error，可用 `errors.Is/As` 判断；
- `Dispatch(ctx, nil)` 返回 `event.ErrNilEvent`；nil `*Dispatcher` 对非 nil 事件不执行监听器并返回 nil，`HasListeners` 返回 false；
- 监听器 panic 不在 `event` 内捕获，会直接向上传播（HTTP 由 `web.Recovery` 兜底，队列任务由 Worker 兜底）。

## 功能：队列监听

需要把事件转为后台任务时使用 `ListenQueued`（示例为保持无外部依赖未启用，接线方式如下）：

```go
event.ListenQueued(q, func(e OrderPlaced) any {
	return jobs.SendOrderReceipt{OrderID: e.OrderID, Email: e.Email}
})
```

- `q` 为 `*queue.Queue`；`job` 根据事件返回要派发的作业值，派发时只调用 `q.Dispatch(ctx, job(event))` 入队并丢弃返回的 ID，不等待 Worker 执行；
- 作业类型必须在 `queue.Open(..., jobs...)` 中注册，否则 `Dispatch` 返回队列的“未注册任务”错误；
- 队列名、重试次数、超时、退避由作业自身的 `JobOptions()` 决定，`event` 不提供额外的队列选项；
- 入队失败按普通监听器错误参与当前错误策略（默认停止，`ContinueOnError` 则继续并汇总）；队列 Worker 侧的重试/死信由 `queue` 负责。

## 功能：监听器元数据

```go
for _, info := range events.Listeners() {
	logger.Info("监听器",
		"event", info.Event,
		"listener", info.Listener,
		"queued", info.Queued,
		"continue_on_error", info.ContinueOnError,
	)
}
```

`Listeners()` 按注册顺序返回 `event.Info` 副本（`Event` 类型名、`Listener` 函数名、`Queued`、`ContinueOnError`）；修改返回值不影响分发器。`HasListeners(event)` 在无匹配监听器或 event 为 nil 时返回 false。

## 常见问题

- **事件分发器会进入 `app` 装配吗？** 不会；`event` 不提供 `App.Events`、不读取 `EVENT_*`，由业务显式构造并注入需要派发事件的代码/路由。
- **为什么监听器没被调用？** 检查事件动态类型：值类型与指针类型不同；注册的是具体类型时要求完全一致；实现接口的监听器只匹配实现该接口的值。
- **一个监听器失败会影响其他监听器吗？** 默认会立即停止并返回该错误；给该监听器加 `.ContinueOnError()` 后继续执行后续监听器，错误最终合并返回。
- **能异步/并行执行监听器吗？** 不能；派发是同步、按注册顺序执行的。需要异步处理请使用 `ListenQueued` 交给队列 Worker。
- **`ListenQueued` 会等待作业执行完成吗？** 不会；它只等待入队结果，任务执行、重试与死信由队列 Worker 处理。
- **监听器 panic 会被捕获吗？** 不会；`event` 不做 recover，需要在上层（HTTP/Worker）或监听器内部自行处理。
- **支持运行时注册/移除监听器吗？** 不支持；监听器在 `event.New` 构造阶段确定，之后只读。
- **事件会持久化或重放吗？** 不会；`event` 不做事件表、持久化、重放、延迟/去抖。

## 相关链接

- 设计文档：[docs/event.md](../event.md)、[docs/queue.md](../queue.md)
- 示例：[examples/event/](../../examples/event/)、[examples/event/main.go](../../examples/event/main.go)
- 手册：[用户开发者使用手册](README.md)、[queue.md](queue.md)
