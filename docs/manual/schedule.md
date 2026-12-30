# schedule 使用手册

> 状态：已实现｜日期：2026-12-30
> 示例：`examples/schedule/`
> 设计文档：[docs/schedule.md](../schedule.md)｜[docs/queue.md](../queue.md)｜[docs/app.md](../app.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `schedule.Schedule` 注册定时任务：`Call`（Go 函数）、`Job`（派发队列任务）、`Exec`（外部程序，不经过 shell）；
- 用 6 段 cron（`秒 分 时 日 月 周`，5 段兼容等价于秒=0）或常用频率方法（每秒/每 N 秒/每分钟/每 5 分钟/每日/每周/每月）定义执行时间，并叠加时区与约束（`Weekdays`、`Between`、`Environments`、`When`、`Skip`）；
- 支持任务超时、`Before`/`After`/`OnSuccess`/`OnFailure` 钩子与 panic 恢复；
- 默认并发执行到期任务（`.Async()`），也可标记 `.Sync()` 作为顺序屏障；`Run` 等待全部到期任务和钩子结束；
- 配置共享 `Locker` 后按「任务+秒」多实例抢占，并用 `WithoutOverlapping*` 防止长任务跨秒重叠；
- 分钟级任务由 `schedule:run` 每分钟触发一次，秒级任务由 `schedule:work` 按整秒循环（或支持秒字段的外部 cron 每秒调用 `schedule:run`）。

完整配置键、默认值、cron 语法与锁语义见 [docs/schedule.md](../schedule.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上；`Call`/`Exec` 任务不需要外部服务。
- 默认无需必填配置；最小 `.env` 见 [`examples/schedule/.env.example`](../../examples/schedule/.env.example)（可覆盖 `APP_TIMEZONE`、`APP_ENV`、`SCHEDULE_*`）。
- 多实例部署的秒抢占与 `WithoutOverlapping` 需要共享 `Locker`（内置 `schedule.NewRedisLocker(rdb)` 复用 Redis 连接）；示例默认单实例运行、不注入 `Locker` 与 `Queue`。

```bash
cd examples/schedule
cp .env.example .env
```

## 快速开始

```bash
cd examples/schedule
cp .env.example .env
go run .
rm .env
```

示例调用 `s.RunAt(ctx, time.Now().Truncate(time.Minute))`，以当前分钟第 0 秒模拟一次到期调用。每次都会运行 `EveryMinute` 的 `echo`/`sync-marker` 与 `EverySeconds(5)` 的 `heartbeat-seconds`（第 0 秒命中 5 的倍数）任务；预期输出含以下内容且无 `level=ERROR`（若当前时间命中 `sync-invoices` 的约束，还会额外输出同步账单日志）：

```text
time=... level=INFO msg="schedule task started" component=schedule task=sync-marker
time=... level=INFO msg=同步任务执行 component=schedule task=sync-marker
time=... level=INFO msg="schedule task succeeded" component=schedule task=sync-marker duration=...
time=... level=INFO msg="schedule task started" component=schedule task=echo
time=... level=INFO msg="schedule task succeeded" component=schedule task=echo duration=...
time=... level=INFO msg="schedule task started" component=schedule task=heartbeat-seconds
time=... level=INFO msg=秒级心跳 component=schedule task=heartbeat-seconds
time=... level=INFO msg="schedule task succeeded" component=schedule task=heartbeat-seconds duration=...
```

`echo` 任务的 `schedule task succeeded` 是验收断言目标，退出码为 0。

## 功能：任务类型（Call / Job / Exec）

```go
s, err := schedule.New(schedule.Config{
	Timezone:    schedCfg.Timezone,
	Environment: schedCfg.Environment,
	Timeout:     schedCfg.Timeout,
	WorkDir:     schedCfg.WorkDir,
	LockPrefix:  schedCfg.LockPrefix,
	Logger:      logger,
	// Queue: q,                            // 使用 Job 任务时注入 *queue.Queue
	// Locker: schedule.NewRedisLocker(rdb), // 多实例部署时注入共享 Locker
})
```

示例中的三种任务：

```go
// Call：Go 函数；ctx 带 task 字段的 logger 与任务超时/取消
s.Call("prune-recent-users", func(ctx context.Context) error {
	logging.From(ctx).Info("清理过期数据")
	return nil
}).DailyAt("03:00")

s.Call("sync-invoices", func(ctx context.Context) error {
	logging.From(ctx).Info("同步账单")
	return nil
}).
	EveryFiveMinutes().
	Weekdays().
	Between("08:00", "17:00").
	Timeout(2 * time.Minute)

// 秒级任务：每 5 秒执行一次（等价于 Cron("*/5 * * * * *")）
s.Call("heartbeat-seconds", func(ctx context.Context) error {
	logging.From(ctx).Info("秒级心跳")
	return nil
}).EverySeconds(5)

// Exec：外部程序，参数原样传递、不经过 shell；成功输出写 Config.Output，失败输出进 error
s.Exec("echo", "scheduled task").
	EveryMinute().
	Async().
	Timeout(10 * time.Second).
	OnFailure(func(ctx context.Context, r schedule.Result) error {
		logging.From(ctx).Error("定时任务失败", "task", r.Task.Name, "err", r.Err)
		return nil
	})
```

- `Call` 的 name 必填且最终任务名必须合法且唯一（`Exec` 程序路径含 `/` 等字符时需显式 `.Name("...")`）；
- `Job` 任务（示例中为注释形式）需要 `Config.Queue` 并已登记作业类型：`s.Job(jobs.SendWeeklyDigest{}).EveryFiveMinutes().OnQueue("reports")`；调度器只负责派发，重试/死信由队列 worker 负责；
- `Exec` 工作目录取 `SCHEDULE_WORK_DIR`（默认 `.`），不检查目录是否存在，执行失败按任务失败处理；不会经过 shell，需要管道请写包装脚本。

## 功能：频率与约束

频率方法：`EverySecond`（每秒）、`EverySeconds(n)`（n 1–59，秒数能被 n 整除时触发）、`EveryMinute`、`EveryFiveMinutes`、`EveryTenMinutes`、`EveryFifteenMinutes`、`EveryThirtyMinutes`、`Hourly`、`HourlyAt(min)`、`Daily`、`DailyAt("HH:MM")`、`At("HH:MM")`、`Days(weekdays...)`、`Weekdays`、`Weekends`、`WeeklyOn(day, at)`、`MonthlyOn(day, at)`。分钟级方法都固定秒=0（默认 `0 * * * * *`）；也可用 `.Cron("秒 分 时 日 月 周")`（6 段）或 `.Cron("分 时 日 月 周")`（5 段兼容，等价于秒=0）。`At`/`DailyAt`/`Between`/`UnlessBetween` 仍是 `HH:MM` 分钟精度，精确秒用 6 段 `Cron`。

约束按以下顺序求值：

1. cron 频率匹配；
2. `Environments(env...)` 匹配 `APP_ENV`（空表示所有环境）；
3. `Between(start, end)` / `UnlessBetween(start, end)`（闭区间，支持跨午夜）；
4. `When(fn)` 全部为 true 才继续；
5. `Skip(fn)` 任一为 true 则跳过。

前 3 项与 `Skip=true` 跳过不算失败、不触发任务钩子；`When`/`Skip` 返回 error 视为任务失败并进入 `After`/`OnFailure`。任务可用 `.Timezone("UTC")` 覆盖全局 `APP_TIMEZONE`；`Check()` 会校验 cron、时间、时区、负超时、重复任务名、Job 缺 Queue、`WithoutOverlapping*` 缺 Locker 等问题，`Run` 在校验失败时不执行任何任务。

## 功能：异步与同步模式

```go
// 默认异步（也可显式写 .Async()）：与其它到期任务并发执行
s.Exec("echo", "scheduled task").EveryMinute().Async()

// 同步：在 Run 主协程内按注册顺序执行并等待完成，完成后才启动后续注册任务
s.Call("sync-marker", func(ctx context.Context) error {
	logging.From(ctx).Info("同步任务执行")
	return nil
}).EveryMinute().Sync()
```

- 默认 `.Async()` 会为每个到期任务启动 goroutine 并发执行；`.Sync()` 形成屏障，按注册顺序串行等待，但在它之前已启动的异步任务可能仍在运行；
- 两种模式下 `Run` 都等待全部到期任务和钩子结束才返回；`schedule:run` 进程不会提前退出，也不是 fire-and-forget；需要跨进程后台执行与重试请用 `Job` 任务；
- 同步任务失败不阻止后续任务启动，所有失败最终用 `errors.Join` 汇总返回；`TaskInfo.Mode` 反映 `async`/`sync`。

## 功能：多实例锁与防重叠

- 配置 `Locker` 后，每个到期任务先抢「任务 + 当前秒」锁（key 使用传入时间的 UTC 秒，TTL 2 秒且不释放），抢到的实例才执行，其他实例跳过（`reason=claimed`）；所有实例必须共享同一后端与 `LockPrefix`；
- `WithoutOverlapping()` / `WithoutOverlappingFor(d)` 在执行前抢任务级重叠锁并在运行期间按 `d/2` 续租，结束后释放，防止跨秒长任务重叠；`WithoutOverlapping*` 在 `Locker == nil` 时会让 `Check` 报错；
- 锁获取错误按任务失败处理（fail-closed，不执行任务）；内置只有 `schedule.NewRedisLocker(rdb)`，其他后端实现 `Locker` 接口接入；
- 本示例为保持无外部依赖，不注入 `Locker`（单实例模拟）；多实例部署接线见示例中 `Locker` 注释与 [docs/schedule.md](../schedule.md)。

## 功能：超时、钩子与日志

- 生效超时：`Task.Timeout`（>0）优先于 `SCHEDULE_TIMEOUT`（默认不限制）；超时以 `context.DeadlineExceeded` 作为任务失败；
- `Call`/`Job` 的 panic 被 recover 为 error 并按失败处理；`Exec` 由 `exec.CommandContext` 终止子进程；
- 钩子 `Before`/`After`/`OnSuccess`/`OnFailure` 在任务 goroutine 内同步按注册顺序执行，使用去除任务超时取消的 context；`Before` 返回错误会阻止任务主体并触发 `After`/`OnFailure`；钩子自身错误计入 `Run` 返回但不改变任务的 `Result.Err`；钩子 panic 被 recover 记录后继续；
- 任务日志带 `component=schedule` 与 `task` 字段，开始/成功/失败/跳过各有日志；任务函数内用 `logging.From(ctx)` 获取带 `task` 的 logger。

## 功能：运行方式与命令

- 分钟级任务：系统 cron 每分钟执行一次单二进制应用的 `schedule:run`（应用入口解析 env 并构造 `Schedule`；`schedule:run` 命令执行 `Check` 后 `Run(ctx)`）；cron 在每分钟第 0 秒启动进程，对应 5 段表达式与秒=0 的任务；
- 秒级任务：使用长驻 `schedule:work` 按整秒循环调用 `Run`（对齐每个整秒；单 tick 任务失败记录日志后继续下一整秒，`Check` 失败或 ctx 取消退出），或由支持秒字段的外部 cron 每秒调用 `schedule:run`（一次性执行，任务失败返回非 0 退出码）；示例用 `RunAt` 模拟一次到期调用；
- 两种命令由单二进制应用 [`examples/app/`](../../examples/app/) 的 `Options.Modules`/`app` 装配提供，接线见 [docs/app.md](../app.md) 与 [docs/console.md](../console.md)；
- `Run` 不做补跑：错过的秒不补；无 `Locker` 时同一秒重复调用会再次执行（配置 `Locker` 后同一秒再次调用按 `reason=claimed` 跳过；生产由 cron/`schedule:work` 每个到期秒触发一次，多实例靠 Locker 抢占）。
- 分钟级触发窗口：5 段表达式与 `EveryMinute` 等秒=0 任务要求 `schedule:run` 在目标分钟的第 0 秒内完成时间采样；cron/进程启动延迟跨过第 0 秒时该分钟按 `reason=cron` 跳过且不补跑。

## 常见问题

- **需要 Redis 吗？** 单实例 `Call`/`Exec` 不需要；只有注入 `NewRedisLocker` 或 `Job` 使用 Redis 队列时才需要 Redis。
- **秒级任务怎么运行？** 用长驻 `./myapp schedule:work`（按整秒循环，生产可用），或用支持秒字段的外部 cron 每秒执行 `./myapp schedule:run`；`schedule:work` 的多实例防重同样依赖共享 `Locker`。
- **错过一秒会补跑吗？** 不会；`Run` 只处理当前秒，不做持久化执行历史或补跑。
- **单个任务报错会停掉 `schedule:work` 吗？** 不会；单 tick 的任务/钩子错误记录 error 日志后继续下一整秒，启动 `Check` 失败或 ctx 取消才退出；一次性 `schedule:run` 遇任务失败返回非 0 退出码。
- **长任务会与下一次执行重叠吗？** 默认不会自动防重叠；配置 `Locker` 并给任务加 `WithoutOverlappingFor(d)` 后会用共享锁防止重叠，长任务仍建议改为 `Job` 派发到队列。
- **`.Async()` 是后台脱离进程吗？** 不是；它只是与其他到期任务并发，`Run` 仍等待所有任务结束；跨进程异步用 `Job`。
- **`Exec` 会经过 shell 吗？** 不会；参数原样传给程序，需要管道/重定向请写脚本；工作目录不存在时该次任务失败而不是 `Check` 失败。
- **任务失败了会影响其他任务吗？** 不会；其他到期任务继续执行，`Run` 最终返回 `errors.Join` 汇总的错误。
- **`Check` 报 `WithoutOverlapping` 需要 Locker？** 多实例防重叠必须提供共享 `Locker`；单实例场景可去掉 `.WithoutOverlapping*()`，或注入共享锁后端。
- **时区为什么不是 UTC？** 默认全局 `APP_TIMEZONE=Asia/Shanghai`（`PRC` 归一）；cron/At/Between 按任务时区（可 `.Timezone` 覆盖）求值。

## 相关链接

- 设计文档：[docs/schedule.md](../schedule.md)、[docs/queue.md](../queue.md)、[docs/app.md](../app.md)、[docs/console.md](../console.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/schedule/](../../examples/schedule/)、[examples/schedule/main.go](../../examples/schedule/main.go)、[examples/schedule/.env.example](../../examples/schedule/.env.example)
- 手册：[用户开发者使用手册](README.md)、[queue.md](queue.md)
