# schedule 设计（定时任务 / Cron）

> 状态：已实现｜日期：2026-12-30
> 用法示例：`examples/schedule/main.go`、`examples/schedule/.env.example`
> 关联文档：[config.md](config.md)、[logging.md](logging.md)、[queue.md](queue.md)
> 包路径：`github.com/yekern/gin-simple-framework/schedule`
> 参考：本地 `/Users/maple/opt/go-framework/schedule`（laravel-go 的 Schedule / Task / 频率与约束）

## 一句话

定时任务在代码里定义（不写多条服务器 crontab），由一个 `schedule.Schedule` 收集任务：分钟级任务可由每分钟执行的 cron 调用 `app schedule:run`（内部 `Schedule.Run(ctx)`），秒级任务由按整秒循环的 `app schedule:work`（或支持秒字段的外部 cron 每秒调用 `schedule:run`）触发。任务类型有 `Call`（Go 函数）、`Job`（派发到队列）、`Exec`（外部程序，不经过 shell）；时间用 6 段 cron 表达式（秒 分 时 日 月 周，5 段兼容等价于秒=0）+ 常用频率方法 + 约束（星期/时间段/环境/When/Skip），全局时区默认 `Asia/Shanghai`（`PRC` 别名），任务可单独 `.Timezone` 覆盖。每个任务支持超时、`Before/After/OnSuccess/OnFailure` 钩子；配置 `Locker` 后，多实例部署会自动按“任务+秒”抢占分布式锁（同一秒只有一个实例执行），配合 `WithoutOverlapping` 防止长任务重叠。

## 怎么用

```go
env := config.NewEnv(".env")
schedCfg := schedule.ConfigFromEnv(env)
logCfg := logging.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}

logger, closeLog, err := logging.New(logCfg)
if err != nil {
    return err
}
defer closeLog()
slog.SetDefault(logger)

s, err := schedule.New(schedule.Config{
    Timezone:    schedCfg.Timezone,    // 全局 APP_TIMEZONE，默认 Asia/Shanghai（PRC 归一）
    Environment: schedCfg.Environment, // 全局 APP_ENV，默认 production
    Timeout:     schedCfg.Timeout,     // SCHEDULE_TIMEOUT，默认 0 不限制
    WorkDir:     schedCfg.WorkDir,     // SCHEDULE_WORK_DIR，Exec 工作目录，默认 "."
    LockPrefix:  schedCfg.LockPrefix,  // SCHEDULE_LOCK_PREFIX，默认 "schedule"
    Logger:      logger,               // 复用统一日志
    // Queue: q,                       // 只有使用 Job 任务时需要注入 *queue.Queue
    // Locker: schedule.NewRedisLocker(rdb), // 多实例部署必填：按任务+秒抢锁 + WithoutOverlapping
    // Output: io.Writer,              // Exec stdout/stderr 实时写入这里；nil 时成功输出丢弃、失败输出截断保留最后 4 KiB 进 error
    // Now: func() time.Time,          // 测试时钟；nil 用 time.Now
})
if err != nil {
    return err
}

s.Call("prune-recent-users", func(ctx context.Context) error {
    logging.From(ctx).Info("清理过期用户") // ctx 带 job/task 字段的 logger
    return nil
}).DailyAt("03:00")

s.Call("sync-invoices", syncInvoices).
    EveryFiveMinutes().
    Between("08:00", "17:00").
    Weekdays().
    Timeout(2 * time.Minute)

s.Exec("echo", "hello").EverySeconds(5).Timeout(10 * time.Second)

// 校验所有任务定义；有问题直接启动失败
if err := s.Check(); err != nil {
    return err
}

// 分钟级任务：由系统 cron 每分钟触发一次（cron 在每分钟第 0 秒启动进程）
// * * * * * cd /path/to/app && ./app schedule:run >> /dev/null 2>&1
// 秒级任务：使用长驻 schedule:work 按整秒循环，或由支持秒字段的外部 cron 每秒调用 schedule:run
err = s.Run(ctx) // 执行当前秒到期的任务，全部完成后返回
```

`Job` 任务（需要先 `queue.Open` 得到 `q` 并传给 `schedule.Config.Queue`）：

```go
s.Job(jobs.SendWeeklyDigest{}).
    EveryFiveMinutes().
    OnQueue("reports")
```

## 配置

```go
type Config struct {
    Timezone    string        // 全局 APP_TIMEZONE（不在 SCHEDULE_ 下）；默认 Asia/Shanghai；PRC 归一为 Asia/Shanghai
    Environment string        // 全局 APP_ENV（不在 SCHEDULE_ 下）；匹配 Task.Environments；默认 production
    Timeout     time.Duration // SCHEDULE_TIMEOUT：任务默认单次超时；默认 0（不限制）
    WorkDir     string        // SCHEDULE_WORK_DIR：Exec 命令工作目录；默认 "."
    LockPrefix  string        // SCHEDULE_LOCK_PREFIX：锁 key 前缀；默认 "schedule"
    Queue       *queue.Queue  // 可选：Job 任务派发用；nil 时存在 Job 任务会在 Check/Run 报错
    Locker      Locker        // 可选：多实例抢锁后端；nil 时不抢锁（仅单实例部署安全）
    Logger      *slog.Logger  // 默认 slog.Default()
    Output      io.Writer     // Exec 输出实时写入（stdout/stderr 合并，经 outputMu 串行）；nil 时成功输出丢弃、失败输出保留最后 4 KiB 进 error
    Now         func() time.Time // 可选：测试时钟；nil 用 time.Now
}

func ConfigFromEnv(env *config.Env) Config
func New(cfg Config) (*Schedule, error) // 校验时区/Timeout/Now；Logger nil 用 slog.Default；不检查 WorkDir 是否存在
```

| 配置键 | 默认 | 说明 |
|---|---|---|
| `APP_TIMEZONE` | `Asia/Shanghai` | **全局应用配置**（`config.AppFromEnv`，与 logging/database 共用，不在 `SCHEDULE_` 下）；IANA 名，`PRC` 视作 `Asia/Shanghai`；cron 频率、At、Between 都按任务时区求值 |
| `APP_ENV` | `production` | **全局应用配置**（`config.AppFromEnv`，不在 `SCHEDULE_` 下）；匹配 `Task.Environments(...)`；为空时按 `production` |
| `SCHEDULE_TIMEOUT` | `0s` | 任务未设置 `Timeout` 时的默认单次超时；`0` 表示不限制 |
| `SCHEDULE_WORK_DIR` | `.` | `Exec` 的工作目录（相对/绝对路径）；为空用 `.` |
| `SCHEDULE_LOCK_PREFIX` | `schedule` | 分布式锁 key 前缀；为空用 `schedule`；多应用共用同一 Redis/锁存储时用不同前缀隔离 |

说明：

- `ConfigFromEnv` 读全局 `APP_TIMEZONE`/`APP_ENV`（经 `config.AppFromEnv` 归一，和 logging/database/cache 等用的是同一份 APP_* 定义；原裸 `TIMEZONE` 不再读取）以及 schedule 自己的 `SCHEDULE_TIMEOUT`/`SCHEDULE_WORK_DIR`/`SCHEDULE_LOCK_PREFIX`；`Queue`/`Locker`/`Logger`/`Output`/`Now` 由 main 填入（`Logger` 传前面 `logging.New` 的 `*slog.Logger`）。
- `New` 校验：时区能被 `time.LoadLocation` 加载；`Timeout < 0` 报错；`Queue` 可以为 nil（没有 Job 任务就行）；`Locker` 可以为 nil，但此时多实例部署会重复执行任务；`LockPrefix` 为空按 `schedule`；`Now` nil 用 `time.Now`；`WorkDir` 为空按 `.`，**不检查目录是否存在**（`Exec` 执行时由 `cmd.Dir` 报错为任务失败）。
- **多实例部署**：所有实例使用同一个共享 `Locker`（如同一个 Redis 连接/DB，或数据库锁表；不能用各自的 memory/file 锁）和相同 `LockPrefix`；`Locker` 为 nil 时只保证单实例调度。
- 任务的 `Timezone` 为空用 `Config.Timezone`；非法时区在 `Check()` 报错。

## 类型与 API

### Schedule

```go
type Schedule struct { /* cfg + tasks */ }

func New(cfg Config) (*Schedule, error)
func (s *Schedule) Call(name string, fn func(ctx context.Context) error) *Task // Go 函数任务
func (s *Schedule) Job(job any) *Task                                          // 派发队列任务（需 Config.Queue）
func (s *Schedule) Exec(program string, args ...string) *Task                  // 外部程序，不经过 shell
func (s *Schedule) Check() error                                               // 校验所有任务/依赖
func (s *Schedule) Tasks() []TaskInfo                                         // 注册顺序快照
func (s *Schedule) Run(ctx context.Context) error                              // 执行当前秒到期任务
func (s *Schedule) RunAt(ctx context.Context, now time.Time) error             // 指定时间执行（测试/手动）
```

- 任务按注册顺序保存；同一函数/命令可注册多条（不同参数/频率/名称），用 `.Name()` 区分日志里的名字。
- `Run` = `RunAt(ctx, s.cfg.Now())`；内部先 `Check()`，有非法任务直接返回错误且**不执行任何任务**。
- `RunAt` 按秒精确匹配（`now` 的秒、分、时、日、月、周都参与 cron 匹配）；到期任务按注册顺序调度：默认（`.Async()`）为每个任务启动 goroutine 并发执行；标记 `.Sync()` 的任务在 `Run` 主协程内同步执行并**等待它完成后再启动后续注册的任务**（屏障效果；在它之前已启动的异步任务可能仍在并发运行）。`Run` 等全部到期任务和钩子结束才返回；任何一个任务失败时记 error，其他任务照常运行（同步任务失败也不阻止后续任务启动），最后返回 `errors.Join` 汇总的错误（没有失败/没有到期任务返回 nil）。
- 运行模式只影响“任务之间的调度顺序/并发关系”，不改变任务内超时、锁、钩子、日志与失败处理规则；`Job` 任务的 `.Sync()` 只同步执行派发动作本身，worker 仍在队列里异步执行。
- `Run` 不做“补跑”：错过的秒不补；同一秒调用多次（无 Locker 时）会重复执行（调度器每个到期秒只应触发一次；多实例用 Locker 抢占，见下）。
- `Schedule` 定义完成后在执行前不要并发修改任务（配置阶段单线程）；`Run` 可重复调用。

### Task

每个 `Call`/`Job`/`Exec` 返回 `*Task`，方法链式调用返回同一个 `*Task`（启动配置阶段使用）：

```go
func (t *Task) Name(name string) *Task
func (t *Task) Cron(expr string) *Task // 6 段 cron（秒 分 时 日 月 周）；5 段兼容（分 时 日 月 周，秒=0）

// 常用频率（都是设置 cron 字段的快捷方法）
func (t *Task) EverySecond() *Task           // 秒=*
func (t *Task) EverySeconds(n int) *Task     // 秒=*/n（n 1-59）；非法 n 在 Check 报错
func (t *Task) EveryMinute() *Task           // 秒=0，分=*
func (t *Task) EveryFiveMinutes() *Task      // 秒=0，分=*/5
func (t *Task) EveryTenMinutes() *Task       // 秒=0，分=*/10
func (t *Task) EveryFifteenMinutes() *Task   // 秒=0，分=*/15
func (t *Task) EveryThirtyMinutes() *Task    // 秒=0，分=*/30
func (t *Task) Hourly() *Task
func (t *Task) HourlyAt(minute int) *Task // 0-59，秒=0
func (t *Task) Daily() *Task              // 00:00:00
func (t *Task) DailyAt(at string) *Task   // "HH:MM"，秒=0
func (t *Task) At(at string) *Task        // 设置时:分（秒=0），保留日/月/周字段
func (t *Task) Days(days ...time.Weekday) *Task
func (t *Task) Weekdays() *Task
func (t *Task) Weekends() *Task
func (t *Task) WeeklyOn(day time.Weekday, at string) *Task
func (t *Task) MonthlyOn(day int, at string) *Task // day 1-31, at "HH:MM"

// 约束
func (t *Task) Between(start, end string) *Task       // "HH:MM"，闭区间（分钟精度）；可跨午夜（23:00-04:00）
func (t *Task) UnlessBetween(start, end string) *Task
func (t *Task) Environments(env ...string) *Task      // 匹配 APP_ENV；不匹配则跳过（不算失败）
func (t *Task) When(fn func(ctx context.Context) (bool, error)) *Task // 全部为 true 才运行
func (t *Task) Skip(fn func(ctx context.Context) (bool, error)) *Task // 任一为 true 则跳过

// 运行控制
func (t *Task) Timezone(name string) *Task  // 覆盖 Config.Timezone
func (t *Task) Timeout(d time.Duration) *Task // >0 覆盖 Config.Timeout；0 用 Config；<0 报错
func (t *Task) OnQueue(name string) *Task    // 仅 Job 任务：覆盖作业/默认队列
func (t *Task) WithoutOverlapping() *Task    // 上次运行未结束时跳过本次；锁 TTL 默认 24h
func (t *Task) WithoutOverlappingFor(d time.Duration) *Task // 指定重叠锁 TTL（必须 >0；需配置 Config.Locker）
func (t *Task) Async() *Task // 异步（默认）：与其它到期任务并发执行，不阻塞后续任务注册；Run 结束前等它完成
func (t *Task) Sync() *Task  // 同步：在 Run 主协程按注册顺序执行并等待完成，完成前不启动后续任务（屏障）

// 钩子（同步、按注册顺序；见下方规则）
func (t *Task) Before(fn func(ctx context.Context) error) *Task
func (t *Task) After(fn func(ctx context.Context, result Result) error) *Task
func (t *Task) OnSuccess(fn func(ctx context.Context, result Result) error) *Task
func (t *Task) OnFailure(fn func(ctx context.Context, result Result) error) *Task
```

### 分布式锁接口（多实例抢任务）

```go
type Locker interface {
    // Acquire 尝试获取 key 的锁，ttl 后自动过期；成功返回 Lock 句柄与 ok=true；失败 ok=false, err=nil
    Acquire(ctx context.Context, key string, ttl time.Duration) (lock Lock, ok bool, err error)
}

type Lock interface {
    Extend(ctx context.Context) (bool, error)    // 续租到 Acquire 时的 TTL；锁已不属于自己返回 false
    Release(ctx context.Context) (bool, error)   // 释放；锁已不属于自己返回 false
}

// 内置 Redis 锁适配器：复用 redis.Client.Lock(key, ttl)（token + Lua compare-and-delete），
// 锁 key 会再经过 redis.Client 的连接前缀；key 由 schedule 传入（含 LockPrefix）。
func NewRedisLocker(client *redis.Client) Locker
```

- 自定义实现（数据库锁表、etcd、Consul 等）实现 `Locker` 即可；多实例必须使用所有实例共享的锁存储。
- `Locker` 为 nil：不抢锁，只适用于单实例调度；`Check` 发现任务用了 `WithoutOverlapping*` 但 Locker 为 nil 时返回错误。
- 内置只有 Redis 适配器（复用已有的 `redis.Client.Lock`）；数据库锁不内置，需要时自定义 `Locker` 或后续单独设计。

`TaskInfo` / `Result`：

```go
type TaskInfo struct {
    Name       string // 任务名（Call 的 name / Job 类型名 / Exec 命令，或 Task.Name 覆盖）
    Kind       string // "call" | "job" | "exec"
    Expression string // 生效的 6 段 cron（5 段输入归一为前导秒 0）
    Timezone   string // 生效时区
    Timeout    time.Duration // 生效超时（0 表示不限）
    Mode       string // "async"（默认）| "sync"
    Command    string // Exec 命令名（Job/Call 为空）
    Args       []string
    Queue      string // Job 生效队列（其它为空）
    Environments []string
}

type Result struct {
    Task      TaskInfo
    StartedAt time.Time
    Duration  time.Duration
    Err       error // nil 表示成功
}

func (r Result) Succeeded() bool { return r.Err == nil }
```

### 任务类型

- **任务名（用于日志和分布式锁 key）**：最终名 = `.Name()` 覆盖值，或默认值：`Call` 的 `name`、`Job` 的作业注册名、`Exec` 的 `program`。最终名必须非空且匹配 `[A-Za-z0-9._-]+`（否则 `Check` 报错，`Exec` 程序路径含 `/` 等字符时请显式 `.Name("...")`）；`Check` 要求所有任务最终名**唯一**（重复名会共享 `:second:` 与 `:overlap:` 锁 key，必须报错）。
- **Call**：`name` 必填且为有效任务名；`fn` 为 nil `Check` 报错；执行时 `Before` 后调用 `fn(ctx)`，`ctx` 带任务超时、取消信号和 `task` logger。
- **运行模式**：默认异步（`.Async()`），到点后并发执行；`.Sync()` 让该任务在 `Run` 主协程内同步执行并等待完成，完成后才继续启动后续注册的任务（屏障）。两种模式下 `Run` 都等待所有到期任务和钩子结束后才返回，`schedule:run` 进程不会提前退出；真正的后台/跨进程异步请用 `Job` 派发到队列（worker 执行、支持重试/死信）。
- **Job**：`job` 必须是已登记到队列的作业类型；执行时用 `Config.Queue`（未注入在 `Check` 报错）调 `Dispatch`；`.OnQueue` 覆盖目标队列（空字符串表示用作业/默认队列，且只对 Job 任务有效，用在其它任务 `Check` 报错）。
- **Exec**：`program` 必填；用 `exec.CommandContext` 直接执行（不经过 shell，防注入）；工作目录 `Config.WorkDir`（空 `"."`，目录不存在时该次执行作为任务失败返回 error，不影响 `Check` 的其他静态校验）；继承当前环境变量；stdout/stderr 合并**流式**写出，不再 `CombinedOutput` 全量入内存：`Config.Output` 非 nil 时直接实时写入（经 `outputMu` 串行，多个任务不竞态/不交错写坏 writer），失败时 error 含退出原因（`Config.Output` 写入失败也会并入 error）；`Config.Output` 为 nil 时成功输出丢弃，失败仅保留**最后 4 KiB**（超出时前缀 `...[truncated]\n`）放进 error 作为任务失败返回（不是 `Check` 返回错误）。带空格/管道需求请自行写包装脚本或后续加 Shell 任务。

## 行为规则

### Cron 表达式与频率

- **6 段**：`second minute hour day-of-month month day-of-week`（秒 0-59 在最前）；**5 段**兼容写法 `minute hour day-of-month month day-of-week` 等价于在最前补 `0`（即每分钟第 0 秒触发）。`Cron(expr)` 按字段数（5 或 6）选择，其它段数报错「must have 5 or 6 fields」。
- 5 段表达式与 `EveryMinute` 等秒=0 方法只在第 0 秒命中：触发进程必须在该分钟的第 0 秒内完成 `Run` 的时间采样；外部 cron/调度器启动延迟跨过第 0 秒时该分钟会按 `reason=cron` 跳过且不补跑（见「运行方式」的启动窗口说明）。
- 每段支持：`*`、`*/n`、`a-b`、`a-b/n`、`a,b,c`；month 支持 `1-12` 或 `JAN-DEC`；weekday 支持 `0-7` 或 `SUN-SAT`（0 和 7 都是周日），大小写不敏感；不支持 `L`、`W`、`#`、宏名称。
- 日与周同时受限（两者都不是 `*`）时按 **OR** 匹配（满足任一即可，laravel/cron 语义）；只受限一个时按该字段匹配。
- 任务时区（`Task.Timezone` 非空则它，否则 `Config.Timezone`）用于把 `now` 转成当地时间，再匹配 second/minute/hour/day/month/weekday；`At`/`Between`/`UnlessBetween` 同样用任务时区。
- 默认频率 `0 * * * * *`（每分钟第 0 秒；与旧版 5 段默认一致）。
- 频率/时间方法只改对应 cron 字段：`EverySecond()` → 秒=`*`；`EverySeconds(5)` → 秒=`*/5`；`EveryMinute()`/`EveryFiveMinutes()`/`EveryTenMinutes()`/`EveryFifteenMinutes()`/`EveryThirtyMinutes()` 设分字段并重置秒=0；`HourlyAt(17)` → 秒=0, 分=17, 时=`*`；`DailyAt("03:00")`/`At("HH:MM")` → 秒=0 并设时:分（`At` 保留日/月/周字段）；`WeeklyOn(Monday,"08:00")` → 秒=0, 分=0, 时=8, 周=1；`MonthlyOn(4,"15:00")` → 秒=0, 分=0, 时=15, 日=4。`Days`/`Weekdays`/`Weekends` 只改星期字段，不改秒（例如 `.EverySecond().Weekdays()` 保留每秒 + 工作日）。
- `EverySeconds(n)` 要求 `1 <= n <= 59`，在当分钟内秒数能被 `n` 整除时触发（如 `EverySeconds(5)` 在 0/5/10/…/55 秒触发）；非法 `n` 在 `Check` 报错。
- `Check` 校验所有表达式、时间（`HH:MM` 00:00–23:59）、`Days` 0–6、`MonthlyOn` day 1–31、`HourlyAt` 0–59、`EverySeconds` 1–59、时区可加载、Timeout 非负、Call name/fn 非空、Job 需要 Queue、Exec program 非空、OnQueue 只用于 Job、任务最终名合法且唯一、`WithoutOverlappingFor(d)` 的 `d <= 0` 报错、用了 `WithoutOverlapping*` 但 `Config.Locker == nil` 报错。

### 约束与跳过

求值顺序（每个到期秒）：

1. 频率匹配（按秒精确匹配；不匹配直接跳过，debug 日志）
2. `Environments`（`Config.Environment` 不在列表则跳过）
3. `Between` / `UnlessBetween`（闭区间，分钟精度；跨午夜按 start > end 处理）
4. `When` 全部为 true（返回 error → 任务失败，不执行 body）
5. `Skip` 任一为 true 则跳过（返回 error → 任务失败，不执行 body）

- `Between`/`UnlessBetween` 仍按 `HH:MM` 分钟窗口判断（`at.Hour()*60 + at.Minute()`），不提供秒级窗口；需要精确秒用 6 段 cron。
- 跳过（1–3、5 为 true）不算失败、不触发任务钩子/回调；记 debug（`component=schedule`、`task`、`reason`）。
- 条件检查返回 error 视为任务失败：记录 error、计入 `Run` 返回 error；`Result.Err` 为该 error，运行 `After`/`OnFailure` 钩子，但不执行 `Before`/body/`OnSuccess`。
- `Environments` 为空的表示所有环境运行；`Config.Environment` 空按 `production`。

### 多实例抢任务与防重叠

**秒抢占（默认，需 Config.Locker 非 nil）**：

- 多个实例都按相同秒触发（`schedule:work` 或外部 cron）时，对每个到期任务先抢「任务 + 当前秒」的锁：key = `<LockPrefix>:second:<taskName>:<YYYYMMDDHHMMSS>`（**使用 RunAt 传入的 now（或 Run 内一次性取的 cfg.Now()）的 UTC 秒**，不是再次调用 wall clock；测试可用固定 Now）；TTL = 2 秒且**不释放**，让同一秒内的其它实例都抢不到，过期自动清理。
- 抢到（`Acquire` 返回 true）才执行任务；没抢到视为跳过（debug 日志 `reason=claimed`，不算失败、不跑钩子）。
- 所有到期任务都抢锁，不需要逐任务加 `OnOneRunner`；即使某个实例先处理到某个任务，每个任务仍只有一个实例执行（不同任务可以被不同实例抢到，天然分散）。
- 锁后端错误按任务失败处理（fail-closed：记录 error、计入 `Run` 返回 error、不执行该任务，避免锁故障时所有实例同时重复执行）；该失败按“任务失败”触发 `After`/`OnFailure`（不执行 `Before`/body/`OnSuccess`，`Result.Err` 为锁错误）。
- 同一秒 `Run` 被重复调用时，同一个实例也只有第一次抢到锁，第二次跳过。
- 不同实例的时钟偏差跨越秒边界时，秒抢占 key 会不同（可能重复执行）；对执行时长超过 1 秒或跨实例时钟不可靠的任务，使用 `WithoutOverlapping*` 防重，或让所有实例同步时钟。
- 升级须知：旧版使用的 `<LockPrefix>:minute:<taskName>:<YYYYMMDDHHMM>` key 已废弃；滚动升级期间禁止新旧版本调度实例同时运行，需同步切换。

**防重叠（`Task.WithoutOverlapping()` / `WithoutOverlappingFor(d)`）**：

- 在秒抢占之后、执行 body 之前抢 `Overlapping` 锁：key = `<LockPrefix>:overlap:<taskName>`；TTL = `d`（默认 24h；`WithoutOverlapping` 等价 `WithoutOverlappingFor(24h)`）；抢不到则跳过（debug 日志 `reason=overlapping`，不算失败、不跑钩子）。
- 任务运行期间每 `d/2` 调用 `Lock.Extend(ctx)` 续租（使用 `context.WithoutCancel` 的上下文，任务超时/退出不会中断续租）；`Extend` 返回 false 记 warn（锁被外部释放/过期）；任务结束（成功/失败/超时/panic 后）在 `defer` 中 `Release`（同样用 WithoutCancel 上下文）；崩溃时靠 TTL 自动过期。
- 长任务用 `WithoutOverlappingFor(d)` 指定合理的 TTL（不必等 24h 过期）；任务执行超过 `2d` 前会持续续租，不会因为时间超过 TTL 被其它实例重入（除非续租失败）。
- 锁 acquire 错误按任务失败处理（fail-closed），并触发 `After`/`OnFailure`（不执行 `Before`/body/`OnSuccess`）；`Release`/`Extend` 返回 false 只记 warn，不影响任务结果。
- 秒抢占与防重叠可同时使用：前者防止同一秒多个实例重复，后者防止任务跨秒重叠。

**没有 Locker 时**：不做任何锁，所有实例都会执行到期任务；`WithoutOverlapping*` 在 `Check` 直接报错；文档默认按单调度器实例部署，多实例部署时必须注入共享 `Locker`（如 `schedule.NewRedisLocker(rdb)`）。

### 执行、超时与钩子

- 超时：生效 `timeout` = `Task.Timeout`（>0）否则 `Config.Timeout`（0 不限制）；>0 时给任务 `context.WithTimeout(ctx, timeout)`；Call/Job/Exec 必须尊重 ctx；超时以 `context.DeadlineExceeded`（包装）作为任务失败；与 queue 一样不能强杀 goroutine。
- Exec 取消/超时：`exec.CommandContext` 在 Unix 用独立进程组（`Setpgid`）并 kill 整个进程组，孙进程（如 `sh -c 'sleep 2; ...'` 里的 `sleep`）不会持有管道拖住 `Wait`；所有平台设置 `WaitDelay=2s` 兜底，取消/超时后 `RunAt` 在任务超时阈值附近返回。非 Unix 平台回退为默认取消（杀直接子进程）+ `WaitDelay`。
- Exec 输出：stdout/stderr 写入同一 writer，`Config.Output` 非 nil 时实时写入（`outputMu` 串行）；`Config.Output` 为 nil 时仅保留末尾 4 KiB 供失败 error，内存有界。
- panic：`Call`/`Job` 任务的 panic 被 recover 转成 error（含 panic 值）并按失败处理；`Exec` 不会 panic。
- 钩子：均在任务执行 goroutine 内**同步按注册顺序**执行，`ctx` 为去掉任务超时取消的 `context.WithoutCancel(taskCtx)` + 带 `task` logger（避免钩子里 DB 写被超时 ctx 取消；需要超时自己加）；单个钩子 panic 被 recover 记 error（`phase=hook`）并继续后面的钩子/其它任务。
  - `Before`：body 前执行；任一返回 error → body 不执行，任务失败（之后仍执行 `After`/`OnFailure`）。
  - `After`：body 或条件/Before 失败后都会执行，无论成功失败；每个 `After` 都执行，即使前面的钩子报错。
  - `OnSuccess`：任务成功（body 返回 nil）后执行。
  - `OnFailure`：任务失败后执行。
  - 钩子返回的 error 记 error 日志并计入 `Run` 的返回 error，**不改变**任务 `Result.Err` 和是否触发 `OnFailure`；`OnFailure` 自身报错同样只记录/汇总，不再递归触发。
- 任务日志：logger 派生 `component=schedule`；每个任务 `ctx` 放 `logging.Into(ctx, logger.With("task", name))`，任务函数里 `logging.From(ctx)` 可用；开始/成功/失败/跳过都有日志（成功 info 带 duration；失败 error 带 err；跳过 debug 带 reason）。
- `Result.Duration` 统计 body（含 `Before`）耗时；不含 `After`/`OnSuccess`/`OnFailure` 钩子耗时。

### Job 任务

- `s.Job(job)` 运行时调 `s.cfg.Queue` 的 `Dispatch(ctx, job)`（有 `.OnQueue(name)` 时用 `s.cfg.Queue.OnQueue(name).Dispatch`）；返回 job ID/错误不直接返回（只影响任务成功/失败）；job 类型必须已在 queue 的 `Open(..., jobs...)` 登记。
- Job 任务只是派发，耗时极短；真正的重试/超时/死信由队列 worker 负责（任务本身只受调度器 Timeout 约束派发动作）。
- `Config.Queue` 为 nil 时有 Job 任务在 `Check` 报错。

## 运行方式

- **分钟级任务**：服务器配一条 cron：`* * * * * cd /path/to/app && ./app schedule:run >> /dev/null 2>&1`（应用入口读取 env 并构造 `Schedule`；`schedule:run` 命令执行 `Check` 后调用 `Run(ctx)`）。cron 在每分钟第 0 秒启动进程，对应 5 段 cron 表达式与 `EveryMinute` 等秒=0 的任务；单次 `schedule:run` 处理当前秒到期的任务，等它们全部结束再退出；任务失败时进程退出码非 0（日志里有错误）。
- **启动窗口**：5 段/秒=0 任务要求进程在目标分钟的第 0 秒内完成 `time.Now()` 采样；若 cron 启动、进程初始化或环境加载跨过第 0 秒，该分钟任务会按 `reason=cron` 跳过且不补跑。分钟级任务需保证触发进程及时进入第 0 秒（如精简启动流程、将分钟级任务改用 `schedule:work`），或接受发送延迟风险。
- **秒级任务**：使用长驻 `./app schedule:work`（按整秒循环：对齐到下一个整秒后调用 `s.Run(ctx)`，直到 ctx 取消），或使用支持秒字段的外部 cron 每秒调用 `schedule:run`。`schedule:work` 每次 tick 都走同一 `Run`/`RunAt` 语义（含 Check、抢占锁、防重叠、超时、钩子），单 tick 的任务/钩子错误由 `schedule` 模块记录并按任务失败日志输出；命令记录 tick 失败日志后继续下一个整秒，只有启动 `Check` 失败或 `ctx` 取消才退出。`schedule:run` 是一次性命令，任一任务失败即返回非 0 退出码。多实例部署时配合共享 `Locker` 按秒抢占，同一秒只有一个实例执行同一任务。
- 多实例部署：所有实例配置同一个共享 `Locker`（如 Redis，且共享 `LockPrefix`）后，按「任务+秒」抢占执行；`Locker == nil` 时只部署一个调度器实例。长任务仍建议用 `Job` 派发到队列，必要时用 `WithoutOverlapping` 防跨秒重叠。
- 锁存储必须是所有实例共享的后端（Redis 等）；memory/file 这种每实例独立的锁不能用于多实例抢任务。抢锁失败/fail-closed 时该任务本次不执行并记 error。
- 本地开发可用 `schedule:work` 按秒循环，或直接 `RunAt` 测试；示例 main 用 `RunAt` 模拟一次到期调用。
- 时钟同步：秒级匹配要求调度进程主机时钟准确；多实例部署应启用 NTP，跨秒偏差可能导致同一秒任务在不同实例上分别执行（秒抢占 key 不同），此时用 `WithoutOverlapping*` 兜底。
- 调度器进程与 HTTP/队列 worker 分离；不要放到 HTTP main 里随服务启动。

## 文件布局

```text
schedule/
├── config.go  // Config、ConfigFromEnv、时区归一
├── schedule.go // Schedule、New、Call/Job/Exec、Check、Tasks
├── task.go     // Task、频率/约束/钩子方法、TaskInfo、Result、校验
├── cron.go     // 6 段（兼容 5 段）cron 解析与按秒匹配
├── run.go      // Run/RunAt、并发执行、超时/约束/钩子/日志、Exec 输出写入器
├── exec_unix.go    // Unix：Exec 独立进程组 + 整组 kill
├── exec_other.go   // 非 Unix：Exec 默认取消 + WaitDelay 兜底
├── lock.go     // Locker/Lock 接口、NewRedisLocker、秒抢占/防重叠锁与续租
└── *_test.go
```

示例：

```text
examples/schedule/
├── main.go
└── .env.example
```

## 边界与不做

- 防重/互斥通过 `Locker` + 秒抢占锁 + `WithoutOverlapping*` 实现；只内置 Redis 锁适配器（复用 `redis.Client.Lock`），数据库锁表/etcd 等需自定义 `Locker`；不做 `schedule:clear-cache`（锁靠 TTL 过期或手动释放），不做跨任务的全局 leader 选举。
- 多实例防重依赖所有实例共享同一锁后端和相同 `LockPrefix`；不校验实例是否同版本/同任务列表（实例间任务定义应随同一版本发布保持一致）。
- 不支持亚秒（毫秒/纳秒）粒度、`L`/`W`/`#` 扩展 cron、`Command`/`Shell` 任务（`Command` 依赖后续 console 模块；需要 shell 时自己写包装脚本用 `Exec`）。
- `At`/`DailyAt`/`WeeklyOn`/`MonthlyOn`/`Between`/`UnlessBetween` 仍使用 `HH:MM` 分钟精度（秒固定为 0 或按分钟窗口判断）；需要精确秒使用 6 段 `Cron`。
- 不做补跑/漏跑补偿、持久化执行记录/失败任务表、时区 DST 特殊处理（按 IANA 时区正常转换；跨 DST 的任务按本地时间规则匹配）。
- 不做事件总线/全局事件系统：v1 只有任务级 `Before/After/OnSuccess/OnFailure` 钩子；后续可以接入 event 模块。
- 不提供脱离调度进程的 fire-and-forget goroutine：`schedule:run` 进程退出会杀死后台 goroutine；需要后台异步/重试/死信请用 `Job` 任务派发到队列。`.Async()` 只表示与其它到期任务并发执行（Run 仍等待全部完成）。
- 钩子/任务不自动重试；任务失败只记录 error + 返回汇总错误，需要重试请把任务实现为幂等并等待下一次频率，或改用 `Job` 走队列重试。
- 默认不同任务并发执行；需要顺序可用 `Task.Sync()` 做屏障，或改用 `Job` 走队列；共享外部资源仍需自行加锁/幂等。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 配置 | `ConfigFromEnv` 通过全局 APP 配置读取 `APP_TIMEZONE`/`APP_ENV`，并读取 `SCHEDULE_TIMEOUT`/`SCHEDULE_WORK_DIR` 与默认值；`APP_TIMEZONE=PRC` 归一为 `Asia/Shanghai`；空 `APP_ENV` 按 `production`；`New` 非法时区/负超时报错；`Logger` nil 用默认；不再读取裸 `TIMEZONE` | `go test ./schedule -run TestConfig` |
| Cron 解析 | 6 段（秒在前）与 5 段（等价秒=0）的 `*`/list/range/step/月份名/星期名/0&7 周日；秒字段精确匹配与步进；5 段只在第 0 秒命中；非法段/越界/段数为 5、6 之外报错；DOM 与 DOW 同时受限为 OR；时区转换后按本地时间匹配；不匹配秒不运行 | `go test ./schedule -run TestCron` |
| 频率方法 | `EverySecond`/`EverySeconds`/`EveryMinute`/`EveryFiveMinutes`/`EveryTenMinutes`/`EveryFifteenMinutes`/`EveryThirtyMinutes`/`Hourly`/`HourlyAt`/`Daily`/`DailyAt`/`At`/`Days`/`Weekdays`/`Weekends`/`WeeklyOn`/`MonthlyOn` 生成的 6 段表达式与预期一致（分钟级方法与 `At` 固定秒=0；`Days`/`Weekdays`/`Weekends` 保留秒字段） | `go test ./schedule -run TestFrequencies` |
| 约束 | Environments 不匹配/ Between、UnlessBetween（含跨午夜）/ Skip=true 跳过且不算失败（无钩子）；When 全部 true 才运行；When/Skip 返回 error 记失败并返回错误；条件失败时不执行 body 但执行 After/OnFailure | `go test ./schedule -run TestConstraints` |
| Check | 空 Call name/fn、Exec 空 program、非法 cron/时间/时区、负 Timeout、Job 但 Queue=nil、OnQueue 用于非 Job、MonthlyOn 非法 day、HourlyAt 越界、EverySeconds 越界、最终任务名为空/非法字符/重复(含 Exec 程序路径需显式 Name)都在 Check 汇总报错；Run 在 Check 失败时不执行任何任务 | `go test ./schedule -run TestCheck` |
| Run 执行 | `RunAt` 按秒到期精确执行 Call/Exec/Job（6 段秒级任务与 5 段秒=0 任务）；到期任务并发执行、全部结束后返回；一个失败不阻止其他任务；Run 返回 errors.Join 汇总；无到期任务返回 nil；错过秒不补跑；无 Locker 同一秒重复调用会再次执行 | `go test ./schedule -run TestRun` |
| 超时/panic | Task.Timeout 优先于 Config.Timeout；超时产生 DeadlineExceeded 并被记失败；Call panic 被 recover 成 error；Exec 超时由 CommandContext 终止（Unix 杀进程组）；0 超时不主动取消 | `go test ./schedule -run TestTimeoutPanic` |
| 钩子 | Before 报错阻止 body 并触发 After/OnFailure；After 无论成败都执行；OnSuccess/OnFailure 按结果执行；多个钩子按注册顺序且一个报错继续；钩子 panic recover；钩子 error 计入 Run 返回但不变 Result.Err；ctx 去除任务超时且带 task logger | `go test ./schedule -run TestHooks` |
| Job 任务 | 注入 queue 后 Job 任务派发到 `OnQueue` 指定队列（需先 queue.Open 注册作业）；未注入 Queue 时 Check 报错；Dispatch 失败使任务失败；不等待 worker 执行 | `go test ./schedule -run TestJobTask` |
| Exec | 执行外部程序（参数原样传递、不经 shell）、WorkDir 为空用 `.`、不存在目录导致该次执行失败而非 Check 失败、输出写入 Config.Output（失败也流式写入且不重复进 error）、非 0 退出返回 error、ctx 取消/超时终止进程 | `go test ./schedule -run TestExec` |
| Exec 进程树 | `sh -c 'sleep 2; echo done'` 超时 200ms 时在 <1s 返回且 `sleep` 孙进程被一起终止；取消同样杀进程组；Windows skip | `go test ./schedule -run TestExecProcessTree` |
| Exec 输出上限 | Output 为 nil 时失败 error 仅保留最后 4 KiB（超长带 `...[truncated]`、不保留开头；恰好 4 KiB 不标截断）；Output 非 nil 时命令运行期间即流式写入（不是结束后再写），写入失败即使命令也失败仍并入 error；并发任务写同一 writer 由 `outputMu` 串行 | `go test ./schedule -run TestExecOutputBounded` |
| 时区 | 全局 `Asia/Shanghai` 下 `DailyAt("03:00")` 仅在对应 UTC 时间匹配；任务 `Timezone("UTC")` 覆盖全局；`PRC` 等价 `Asia/Shanghai`；`Result.Task.Timezone/Expression`（6 段）正确 | `go test ./schedule -run TestTimezone` |
| 日志与并发 | 日志带 `component=schedule`、`task`；开始/成功/失败/跳过字段正确；并发 `Run`/任务隔离在 `go test -race ./schedule` 下通过 | `go test -race ./schedule` |
| 运行模式 | 默认 `.Async()`：多个到期任务并发执行（可用阻塞/通道验证重叠）；`.Sync()`：同步任务完成前不启动后续注册任务，多个 sync 按注册顺序串行；sync 之前的 async 任务可继续运行；sync 失败/超时/panic 不阻止后续任务启动；两种模式 Run 都等待全部任务和钩子完成才返回；TaskInfo.Mode 正确 | `go test ./schedule -run TestRunMode` |
| 多实例秒抢占 | Locker 非 nil 时同一任务同一秒两个 Schedule 实例并发 RunAt(固定 now)：只有一个实例执行任务，另一个跳过（reason=claimed）；同名任务不同实例不会重复；不同任务可各自抢到；同一实例同秒二次 Run 跳过；next second 新 key 可再次执行；key 使用传入 now 的 UTC 秒；锁 TTL=2s、不释放；acquire 返回 error 时任务失败不执行（fail-closed）且触发 After/OnFailure、不触发 Before/OnSuccess | `go test ./schedule -run TestSecondClaim` |
| WithoutOverlapping | 任务运行期间持锁：另一个实例同时 Run 跳过（reason=overlapping）；运行结束后锁释放，下一次可运行；`WithoutOverlappingFor(d)` 指定 TTL；长任务在 d/2 续租，Extend 返回 false 记 warn；任务失败/超时/panic 后仍释放锁；Locker=nil 时 Check 报错；d<=0 时 Check 报错；acquire error fail-closed 且触发 After/OnFailure、不触发 Before/OnSuccess | `go test ./schedule -run TestWithoutOverlapping` |
| Redis 锁适配器 | `NewRedisLocker(client)` 用 miniredis/redis 测试：Acquire 互斥、Extend 续期、Release 只释放自己的锁、过期后可再获取、Locker key 带 schedule LockPrefix 和 redis 连接前缀；释放/续期返回 false 不误删他人锁 | `go test ./schedule -run TestRedisLocker` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 包名/基线 | 包 `schedule`；参考本地 laravel-go `schedule` 的 `Schedule`/`Task`/频率/约束/钩子，按 6 段 cron 扩展秒级 |
| 配置 | 全局 `APP_TIMEZONE=Asia/Shanghai`（`PRC` 别名）、全局 `APP_ENV=production`、`SCHEDULE_TIMEOUT=0`（不限）、`SCHEDULE_WORK_DIR=.`、`SCHEDULE_LOCK_PREFIX=schedule`；时区/环境属于 APP 全局配置，不在 SCHEDULE_ 下 |
| 多实例调度 | `Config.Locker`（共享后端）+ 秒抢占锁 `<prefix>:second:<task>:<UTC YYYYMMDDHHMMSS>` TTL 2s 不释放；所有到期任务自动抢锁；`WithoutOverlapping()` 默认 24h / `WithoutOverlappingFor(d)` 持 `<prefix>:overlap:<task>` 锁并定时续租；Locker nil 仅单实例；内置 `NewRedisLocker(client)`，其他后端自定义 `Locker` |
| 任务类型 | `Call`（Go 函数）、`Job`（派发到 queue，需注入 `*queue.Queue`）、`Exec`（外部程序，不经 shell）；`Command`/`Shell` 后续 |
| 频率 | 6 段 cron `second minute hour day month weekday`；5 段兼容等价于秒=0；默认 `0 * * * * *`（每分钟第 0 秒）；常用方法 `EverySecond/EverySeconds/EveryMinute/EveryFiveMinutes/EveryTenMinutes/EveryFifteenMinutes/EveryThirtyMinutes/Hourly/HourlyAt/Daily/DailyAt/At/Days/Weekdays/Weekends/WeeklyOn/MonthlyOn`；DOM+DOW 同时受限按 OR |
| 约束 | `Between/UnlessBetween`（HH:MM 分钟精度，含跨午夜）、`Environments`、`When`、`Skip`；跳过不失败，条件 error 失败 |
| 时区 | 全局 `APP_TIMEZONE` 默认 `Asia/Shanghai`（PRC 别名）；`Task.Timezone` 可覆盖；cron/At/Between 按任务时区 |
| 运行 | `Schedule.Run(ctx)`/`RunAt(ctx, now)` 执行当前秒到期任务；默认到期任务并发、`.Sync()` 顺序屏障、全部完成后返回、失败 errors.Join；不做补跑/去重；分钟级任务由每分钟 cron 触发 `schedule:run`（进程须在秒 0 内采样），秒级任务由 `schedule:work` 按整秒循环（单 tick 失败记日志后继续，`Check` 失败或 ctx 取消退出）或秒级外部 cron 调 `schedule:run`；调度器独立于 HTTP/worker |
| 超时/panic | `Task.Timeout` > `Config.Timeout`（默认 0 不限）；任务 panic recover 为 error；超时不强杀 goroutine（Exec 由 CommandContext 取消：Unix 杀进程组，全部平台 `WaitDelay=2s` 兜底）；Exec 输出流式，Output=nil 时失败 error 仅留最后 4 KiB |
| 运行模式 | 默认 Async（到期任务并发，Run 等待全部完成）；`Task.Sync()` 作为屏障在主协程同步执行，完成后才启动后续任务；不提供 fire-and-forget；后台异步用 `Job` 队列任务 |
| 钩子 | `Before/After/OnSuccess/OnFailure` 同步按注册顺序；钩子 panic recover；钩子 error 记日志并进 Run 返回错误；任务级回调，不接全局事件总线 |
| 不做 | 不做全局 leader 选举、亚秒粒度、Command/Shell、补跑、执行历史/失败重试、事件总线、schedule:clear-cache、数据库 Locker 内置；防重用 Locker + 秒抢占 + WithoutOverlapping；长任务优先用 `Job` |
