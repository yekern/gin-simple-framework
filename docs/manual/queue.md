# queue 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/queue/`
> 设计文档：[docs/queue.md](../queue.md)｜[docs/redis.md](../redis.md)｜[docs/database.md](../database.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 把带 `Handle(ctx) error` 的作业 struct 登记到队列并派发：`Dispatch`/`Bulk`、`OnQueue`、`Delay`，返回 32 位 hex job ID；
- 用独立 Worker 进程轮询队列：优先级队列顺序、租约与心跳、超时、重试退避、panic 恢复、优雅停止；
- 最终失败写入死信队列（DLQ，默认 `failed`），用 `RetryDeadLetters` 手动重放；
- 注册成功/失败/重试/死信四类生命周期回调（返回副本，不影响原 `Queue`）；
- 通过驱动注册表选择 `redis`（默认）或 `database` 驱动，也可用 `RegisterDriver` 接入自定义后端；单二进制应用由 `app` 装配并注册 `queue:work`。

完整配置键、默认值、Driver 接口、Envelope 与边界见 [docs/queue.md](../queue.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上。
- **示例使用 Redis 驱动**，需要可访问的 Redis（默认 `127.0.0.1:6379`）。最小 `.env` 见 [`examples/queue/.env.example`](../../examples/queue/.env.example)；先检查本机 Redis：

```bash
redis-cli -h 127.0.0.1 -p 6379 ping
# 预期: PONG
```

- 没有 Redis 时的替代路径：使用 `database` 驱动（复用 SQLite/MySQL/PostgreSQL），单二进制应用 [`examples/app/`](../../examples/app/) 默认就是 SQLite + database 队列，无需 Redis；本示例固定使用 Redis 连接，无 Redis 时验收应标注 SKIP 并说明原因。

```bash
cd examples/queue
cp .env.example .env
```

## 快速开始

生产者与 Worker 通常拆成两个进程（本地示例用 `-worker` 参数切换）：

```bash
cd examples/queue
cp .env.example .env

# 终端 1：派发两个作业（默认队列 + 延迟的 high 队列）
go run .

# 终端 2：启动 worker，看到任务成功后 Ctrl-C 停止
go run . -worker

rm -f .env
```

生产者预期输出：

```text
time=... level=INFO msg=已派发 component=app id=<32位hex> queue=default
time=... level=INFO msg=已延迟派发 component=app id=<32位hex> queue=high
```

Worker 预期输出（队列按 high → default 顺序消费，无 `level=ERROR`；首次运行 Redis Lua 脚本缓存回退可能出现一条已知 `NOSCRIPT No matching script` 错误日志，见常见问题）：

```text
time=... level=INFO msg="worker 启动" component=app queues="[high default]"
time=... level=INFO msg=发送欢迎邮件 component=queue job=send_welcome_email id=... queue=default attempt=1 user_id=1001 email=tom@example.com
time=... level=INFO msg=任务成功 component=queue job=send_welcome_email id=... duration=...
```

## 功能：作业定义与登记

每个作业一个文件：实现 `Handle(ctx) error`，可选 `JobName()` 与 `JobOptions()`；`jobs.All()` 返回全部作业零值并传给 `queue.Open`：

```go
// examples/queue/jobs/send_welcome_email.go
type SendWelcomeEmail struct {
	UserID uint64 `json:"user_id"`
	Email  string `json:"email"`
}

func (SendWelcomeEmail) JobName() string { return "send_welcome_email" }

func (SendWelcomeEmail) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "default",
		Tries:   3,
		Timeout: 30 * time.Second,
		Backoff: 10 * time.Second,
	}
}

func (j SendWelcomeEmail) Handle(ctx context.Context) error {
	// worker 会把带 job/id/queue/attempt 字段的 logger 放进 ctx
	logging.From(ctx).Info("发送欢迎邮件", "user_id", j.UserID, "email", j.Email)
	return nil
}
```

```go
// examples/queue/jobs/jobs.go
func All() []any { return []any{SendWelcomeEmail{}} }
```

作业必须可被 `encoding/json` 序列化/反序列化；未登记作业、编码失败、空名/重名、未实现 `Handle` 在 `Open` 或 `Dispatch` 返回错误。`JobOptions()` 在 worker 解码后计算，修改 Options 对已入队任务生效。

## 功能：派发与队列副本

```go
id, err := q.Dispatch(ctx, jobs.SendWelcomeEmail{
	UserID: 1001,
	Email:  "tom@example.com",
})
appLog.Info("已派发", "id", id, "queue", queueCfg.Queue)

id, err = q.OnQueue("high").Delay(10*time.Second).Dispatch(ctx, jobs.SendWelcomeEmail{
	UserID: 1002,
	Email:  "jerry@example.com",
})
appLog.Info("已延迟派发", "id", id, "queue", "high")
```

- `OnQueue` / `Delay` 返回新的 `*Queue` 副本，不修改原 `q`，可链式组合；`Dispatch` 返回派发前生成的 job ID；
- 生效队列优先级：`OnQueue` > `JobOptions().Queue` > `QUEUE_NAME`；生效队列等于非空死信队列时 `Dispatch` 返回错误；
- 信封字段为 `id`/`job`/`data`/`dispatched_at`；`Bulk` 批量派发（部分失败不保证原子），`Clear` 清空队列，`Sizes` 统计待处理/延迟/保留数量（驱动不支持时返回 `ErrUnsupported`）。

## 功能：Worker、重试与超时

```go
w, err := q.Worker("high", "default").WithOptions(queue.WorkerOptions{
	MaxAttempts: 5,
	Timeout:     2 * time.Minute,
})
if err != nil {
	return
}
if err := w.Run(ctx); err != nil {
	return
}
```

- 队列列表按顺序优先消费（`high` 先于 `default`）；不传队列名时使用 `QUEUE_NAME`；`ctx` 取消后不再领取新任务，等待当前任务结算后退出；
- 配置优先级：`WorkerOptions` > 作业 `JobOptions()` > 全局 `QUEUE_*` 配置；`WithOptions` 返回副本，只影响当前 worker；
- 每次尝试带超时执行，`Handle` 内 panic 被 recover 为 error；失败且未达最大尝试次数时按 `Backoff` 放回队列重试；达到上限后走永久失败/死信流程；
- 执行期间按心跳续租；worker 崩溃或租约过期后任务会被其他 worker 重新领取——**至少一次投递，作业必须幂等**；
- 无任务时按 `QUEUE_POLL_INTERVAL` 轮询等待；不提供 worker 并发池，需要并发就启动多个 worker 进程/goroutine。

## 功能：死信（DLQ）与事件回调

回调在创建 Worker 之前注册，返回新的 `Queue` 副本：

```go
q = q.
	OnSuccess(func(ctx context.Context, e queue.JobSucceeded) {
		logging.From(ctx).Info("任务成功", "job", e.Job, "id", e.ID, "duration", e.Duration)
	}).
	OnFailure(func(ctx context.Context, e queue.JobFailed) {
		logging.From(ctx).Warn("任务失败", "job", e.Job, "id", e.ID, "attempt", e.Attempt, "err", e.Err)
	}).
	OnRetry(func(ctx context.Context, e queue.JobRetrying) {
		logging.From(ctx).Warn("任务重试", "job", e.Job, "id", e.ID, "attempt", e.Attempt, "delay", e.Delay)
	}).
	OnDeadLetter(func(ctx context.Context, e queue.JobDeadLettered) {
		logging.From(ctx).Error("任务进入死信", "job", e.Job, "id", e.ID, "dlq", e.DLQ, "err", e.Err)
	})
```

- 一次失败尝试的事件顺序：`OnFailure` → 重试成功时 `OnRetry`，或写死信成功时 `OnDeadLetter`；成功只触发 `OnSuccess`（租约丢失不计成功）；回调同步执行且 panic 被 recover，不影响 worker 继续运行；
- 永久失败默认写入死信队列 `QUEUE_DLQ`（默认 `failed`，同一驱动上的普通队列），payload 是包含原 job 信息与错误文本的 `DeadLetter` JSON；`QUEUE_DLQ` 为空串时关闭死信（退回 `Failer`/删除）；
- 死信不自动消费，也不要把死信队列加入 `Worker` 队列列表；需要重放时调用 `q.RetryDeadLetters(ctx, limit)`（`limit <= 0` 不限数量），会生成新 job ID 重新派发回原队列；
- 示例默认作业成功，**默认运行不会触发重试或死信**（避免正常演示产生 `error` 日志）；回调注册已完整展示，重试/死信路径由框架测试覆盖，需要观察失败行为可在业务作业中返回 error。

## 功能：驱动与 database 接线

示例固定使用 Redis 驱动：`redis.Open` 创建 `redis.Manager` 后传入 `queue.Dependencies{Redis: redisMgr}`，`queue.Open` 按 `QUEUE_DRIVER` 从注册表解析驱动。内置驱动只有 `redis` 与 `database`，`NSQ`/`RabbitMQ` 等通过 `queue.RegisterDriver` 自定义接入。

切换到 database 驱动时，把依赖换成 `database.Manager`（`QUEUE_DRIVER=database` + `DB_*` 配置），并先用迁移创建队列表（`queue.CreateTable`）：

```go
dbMgr, err := database.Open(ctx, database.ConfigFromEnv(env), logger)
if err != nil {
	return
}
defer dbMgr.Close()

q, err := queue.Open(queue.ConfigFromEnv(env), queue.Dependencies{
	Env:    env,
	DB:     dbMgr,
	Logger: logger,
}, jobs.All()...)
```

单二进制应用 [`examples/app/`](../../examples/app/) 已采用 SQLite + database 队列：`migrations/20261222_create_queue_jobs.go` 调用 `queue.CreateTable`，`.env.example` 配置 `QUEUE_DRIVER=database`，并通过 `Options.Modules.Queue` 启用、注册 `queue:work` 命令；完整接线见 [`examples/app/cmd/app/main.go`](../../examples/app/cmd/app/main.go) 与 [docs/app.md](../app.md)。`queue` 示例本身保持 Redis 驱动，不在示例中混入数据库初始化。

## 常见问题

- **示例需要 Redis 吗？** 需要；无 Redis 时改用 `examples/app` 的 database 队列（SQLite，无需外部服务），或配置其他可用 Redis。
- **首次运行 Worker 出现 `NOSCRIPT No matching script` 的 `level=ERROR`？** 这是 Redis 驱动首次经 `Script.Run` 执行 Lua 时 `EVALSHA` 未命中、自动回退 `EVAL` 的已知日志；随后命令成功，后续运行走脚本缓存，不应再用它判定失败。
- **worker 和 HTTP 服务能放同一个进程吗？** 本地可以用 `-worker` 参数切换，生产应拆成独立进程（如同一二进制的 `queue:work` 子命令），避免滚动发布误杀任务或 web 副本重复启动 worker。
- **任务为什么可能执行多次？** 队列是至少一次投递：租约过期、worker 崩溃或结算失败会导致重新领取；作业处理器必须幂等。
- **死信队列会被自动重试吗？** 不会；使用 `RetryDeadLetters` 手动重放，或排查后自行清理；不要把死信队列加入 worker 监听列表。
- **`WorkerOptions` 能关闭超时吗？** 不能；覆盖值必须为正数，优先级 `WorkerOptions` > `JobOptions` > `Config`。
- **回调可靠吗？** 回调同步执行但不持久化、不重试（至多一次），不能依赖它做可靠副作用；需要可靠副作用应在作业/事务中落库或再派发一个 job。
- **日志会包含 payload 或密码吗？** worker 日志带 `component=queue` 与 `job`/`id`/`queue`/`attempt`，不主动打印 payload；不要在作业字段中放密码等敏感信息。

## 相关链接

- 设计文档：[docs/queue.md](../queue.md)、[docs/redis.md](../redis.md)、[docs/database.md](../database.md)、[docs/app.md](../app.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/queue/](../../examples/queue/)、[examples/queue/main.go](../../examples/queue/main.go)、[examples/queue/jobs/send_welcome_email.go](../../examples/queue/jobs/send_welcome_email.go)、[examples/queue/jobs/jobs.go](../../examples/queue/jobs/jobs.go)、[examples/queue/.env.example](../../examples/queue/.env.example)
- 手册：[用户开发者使用手册](README.md)
