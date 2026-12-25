# queue 设计（驱动接口 + 注册表 + Worker）

> 状态：已实现｜日期：2026-12-24
> 模块装配：`app` 仅在 `Options.Modules.Queue = true` 时读取 `QUEUE_*` 并装配 `App.Queue`（未设 `QUEUE_DRIVER` 时默认 `redis`，要求同时启用 `Modules.Redis`）；`database` 驱动要求同时启用 `Modules.Database`（不隐式启用）。未启用时 `App.Queue` 为 nil、不读取/校验 `QUEUE_*`、不注册 `queue:work`；`Jobs`/`QueueEvents` 非空要求启用 `Modules.Queue`。详见 [app.md](app.md)「显式模块装配（Options.Modules）」
> 用法示例：`examples/queue/main.go`、`examples/queue/jobs/`、`examples/queue/.env.example`
> 关联文档：[redis.md](redis.md)、[database.md](database.md)、[schema.md](schema.md)、[logging.md](logging.md)、[cache.md](cache.md)（同样的驱动注册表风格）
> 包路径：`github.com/yekern/gin-simple-framework/queue`
> 参考：本地 `/Users/maple/opt/go-framework/queue`（laravel-go 的 Driver / Reserved / Worker 分层）

## 一句话

队列 = 小 `Driver` 接口（`Push` / `Reserve` / `Clear`）+ `Reserved` 租约句柄（`Attempts` / `Renew` / `Delete` / `Release`）+ 驱动注册表（`RegisterDriver`，内置 **`redis`** 和 **`database`**）+ 具体 `Queue`（作业登记、序列化、派发、批量/统计/清理）+ 具体 `Worker`（轮询、心跳续租、超时、重试、panic 恢复、失败日志）。作业是带 `Handle(ctx) error` 方法的 struct；NSQ / RabbitMQ / RocketMQ 等不内置，按 `Driver` 接口 + `RegisterDriver` 接入，`QUEUE_DRIVER` 写驱动名即可选中。worker 负责重试/超时/失败决策，驱动只负责存、租约、删、释放。

## 怎么用

作业文件（`examples/queue/jobs/send_welcome_email.go`）：

```go
type SendWelcomeEmail struct {
    UserID uint64 `json:"user_id"`
    Email  string `json:"email"`
}

func (SendWelcomeEmail) JobName() string { return "send_welcome_email" } // 可选，默认用类型名

func (SendWelcomeEmail) JobOptions() queue.Options { // 可选
    return queue.Options{
        Queue:   "default",
        Tries:   3,
        Timeout: 30 * time.Second,
        Backoff: 10 * time.Second,
    }
}

func (j SendWelcomeEmail) Handle(ctx context.Context) error {
    logging.From(ctx).Info("发送欢迎邮件", "user_id", j.UserID, "email", j.Email)
    return nil
}
```

```go
// examples/queue/jobs/jobs.go
func All() []any { return []any{SendWelcomeEmail{}} } // 新增作业文件后加一行
```

main / 生产者与 worker：

```go
env := config.NewEnv(".env")
queueCfg := queue.ConfigFromEnv(env)
redisCfg := redis.ConfigFromEnv(env) // 使用 database 驱动时改为 database.ConfigFromEnv(env)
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

// main 只注入依赖，不判断驱动类型；驱动由 QUEUE_DRIVER 在 queue.Open 内从注册表解析
redisMgr, err := redis.Open(context.Background(), redisCfg, logger)
if err != nil {
    return err
}
defer redisMgr.Close()

q, err := queue.Open(queueCfg, queue.Dependencies{
    Env:    env,
    Redis:  redisMgr,
    Logger: logger,
}, jobs.All()...)
if err != nil {
    return err
}

// 生产者：派发到默认队列，返回 job ID
id, err := q.Dispatch(ctx, jobs.SendWelcomeEmail{UserID: 1001, Email: "tom@example.com"})

// OnQueue / Delay 返回副本，可链式；q 本身不变
id, err = q.OnQueue("high").Delay(10 * time.Second).Dispatch(ctx, jobs.SendWelcomeEmail{UserID: 1002})
```

```go
// worker 进程（通常和生产者分开启动；ctx 建议用 signal.NotifyContext 响应 SIGINT/SIGTERM）
if err := q.Worker("high", "default").Run(ctx); err != nil {
    return err
}
```

使用 `database` 驱动时 main 的依赖部分换成数据库连接管理器（不需要改 `queue.Open` 之后的任何代码）：

```go
dbCfg := database.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}
dbMgr, err := database.Open(context.Background(), dbCfg, logger)
if err != nil {
    return err
}
defer dbMgr.Close()

q, err := queue.Open(queueCfg, queue.Dependencies{
    Env:    env,
    DB:     dbMgr,
    Logger: logger,
}, jobs.All()...)
```

```dotenv
# 默认 redis；内置可选 database；其他为注册的自定义驱动名（如 nsq / rabbitmq / rocketmq）
QUEUE_DRIVER=redis
QUEUE_NAME=default
QUEUE_REDIS_CONNECTION=         # 未设置或留空使用 redis.Manager 默认连接（示例可填 queue）
QUEUE_DB_CONNECTION=            # 未设置或留空使用 database.Manager 默认连接
QUEUE_DB_TABLE=queue_jobs       # database 驱动的队列表名
QUEUE_MAX_ATTEMPTS=3
QUEUE_TIMEOUT=60s
QUEUE_BACKOFF=10s
QUEUE_DLQ=failed                # 死信队列名；空串表示关闭死信（只删任务/记日志）
QUEUE_POLL_INTERVAL=1s
```

使用 `QUEUE_DRIVER=database` 前，先在应用迁移里建队列表（见下方「Database 驱动」）。

## 运行方式：主程序派发，worker 单独进程 / CLI

队列 worker **不随 HTTP 主程序默认启动**，推荐拆成独立进程（可以是同一份二进制的不同子命令，例如 `app serve` 和 `app queue:work`；后续 console 模块提供 `queue:work` 命令）：

- **Web / API / 生产者进程**：只 `Open` 队列并 `Dispatch`/`Bulk`，不调用 `Worker.Run`；
- **Worker 进程**：用相同的 `QUEUE_DRIVER`/Redis/DB 配置 `Open` 队列，执行 `q.Worker("high", "default").Run(ctx)`；收到 SIGINT/SIGTERM 后处理完当前任务退出；
- **一个 worker 进程 = 一个 `Worker.Run` 循环**：一个循环可以按优先级监听多个队列名（`high` 先于 `default`），不是“一个队列必须一个进程”；
- 需要并发或隔离时启动多个 worker 进程（supervisor/systemd/k8s 管理），例如：
  - `app queue:work --queue=high`（高并发）
  - `app queue:work --queue=default`
  - `app queue:work --queue=high,default`（单进程按顺序消费）
- 本地开发/示例为了演示方便，可以在同一个 `main` 里用参数切换（`examples/queue -worker`），但生产不要把 worker 和 HTTP server 绑在同一个生命周期里：HTTP 重启/滚动发布会误杀正在执行的任务，且横向扩容 web 副本会重复启动 worker。
- 多个 worker 进程共享同一队列是设计前提（`Reserve` 租约 + 至少一次语义）；不要用单进程内的全局状态假设互斥。
- 停止：worker 收到取消信号后不再 `Reserve` 新任务；在途 job 使用与 worker 取消解耦的上下文（`context.WithoutCancel(worker ctx)` + 任务 logger，并套用自身 timeout），不会被 worker 取消中止，按自身 timeout 完成后 settle 再退出；settle 使用 `context.WithoutCancel(worker ctx)` + 30s 超时，不会因 worker ctx 被取消而丢弃 Delete/Release/Push；被强杀的任务靠租约过期回到队列重试（至少一次，作业需幂等）。

## 配置

> `app` 仅在 `Options.Modules.Queue = true` 时读取 `QUEUE_*` 并装配队列；未启用时不读取也不校验 `QUEUE_*`、`App.Queue` 为 nil 且不注册 `queue:work`。启用后缺失键取默认值：`QUEUE_DRIVER` 未设置时默认 `redis`（要求同时启用 `Modules.Redis`），选择 `database` 时要求同时启用 `Modules.Database`（不隐式启用）。

```go
type Config struct {
    Driver          string        // QUEUE_DRIVER：redis | database | 注册名；默认 redis
    Queue           string        // QUEUE_NAME：默认队列名；默认 default
    RedisConnection string        // QUEUE_REDIS_CONNECTION：redis 驱动用哪个 Redis 命名连接；未设置或空串时使用 redis.Manager 默认连接
    DBConnection    string        // QUEUE_DB_CONNECTION：database 驱动用哪个数据库命名连接；未设置或空串时使用 database.Manager 默认连接
    DBTable         string        // QUEUE_DB_TABLE：database 驱动的队列表名；默认 queue_jobs
    MaxAttempts     int           // QUEUE_MAX_ATTEMPTS：作业默认最大尝试次数；默认 3
    Timeout         time.Duration // QUEUE_TIMEOUT：作业默认单次超时；默认 60s
    Backoff         time.Duration // QUEUE_BACKOFF：重试前等待；默认 10s
    DLQ             string        // QUEUE_DLQ：死信队列名（同一驱动上的普通队列）；默认 failed；空串关闭死信
    PollInterval    time.Duration // QUEUE_POLL_INTERVAL：worker 无任务时轮询间隔；默认 1s
}

func ConfigFromEnv(env *config.Env) Config
```

| 配置键 | 默认 | 说明 |
|---|---|---|
| `QUEUE_DRIVER` | `redis` | 内置 `redis` / `database`，或 `queue.RegisterDriver` 注册的自定义驱动名（大小写不敏感） |
| `QUEUE_NAME` | `default` | 派发未指定队列、作业也没写 `JobOptions().Queue` 时使用的队列名 |
| `QUEUE_REDIS_CONNECTION` | 未设置或空串时取 `redis.Manager` 默认连接 | 仅 `driver=redis` 使用；从 `redis.Manager.Client(name)` 取连接，显式非空名称按名称解析（例子用 `queue` 连接的 DB 2） |
| `QUEUE_DB_CONNECTION` | 未设置或空串时取 `database.Manager` 默认连接 | 仅 `driver=database` 使用；从 `database.Manager.DB(name)` 取连接，显式非空名称按名称解析 |
| `QUEUE_DB_TABLE` | `queue_jobs` | 仅 `driver=database` 使用；队列表名（`[A-Za-z_][A-Za-z0-9_]*`，字母或下划线开头，其余字母/数字/下划线；非法名称在 `Open` 报错） |
| `QUEUE_MAX_ATTEMPTS` | `3` | 作业未设置 `Tries` 时的最大尝试次数（包含首次） |
| `QUEUE_TIMEOUT` | `60s` | 作业未设置 `Timeout` 时的单次执行超时 |
| `QUEUE_BACKOFF` | `10s` | 作业未设置 `Backoff` 时的重试前等待 |
| `QUEUE_DLQ` | `failed` | 最终失败任务的死信队列名；存在同一驱动上（Redis 的 `failed` 队列 / database 表里 `queue=failed` 的行）；空串关闭死信（退回 `Failer`/删除）；不能与 `QUEUE_NAME` 相同 |
| `QUEUE_POLL_INTERVAL` | `1s` | worker 没有取到任务时的 sleep；也为 Reserve 错误后的退避 |

说明：

- `QUEUE_DRIVER=redis` 需要 `Dependencies.Redis`（`redis.Manager`），按 `QUEUE_REDIS_CONNECTION` 取 `*redis.Client`（未设置或空串时取管理器默认连接）；缺失/连接不存在返回错误；`Dependencies.DB` 可为 nil（未用到的依赖可不注入，也不需要读它的配置）。
- `QUEUE_DRIVER=database` 需要 `Dependencies.DB`（`database.Manager`），按 `QUEUE_DB_CONNECTION` 取 `*gorm.DB`（未设置或空串时取管理器默认连接）；缺失/连接不存在返回错误；`Dependencies.Redis` 可为 nil；队列表需提前用 `queue.CreateTable` 迁移。
- `Open` 不做驱动类型判断，按 `QUEUE_DRIVER` 查注册表调用工厂；main 不需要写 `if Driver == ...`；每个部署只打开它实际用到的那个连接管理器。
- 和 Redis/DB 一样：`REDIS_QUEUE_DB=2` 必须配合 `REDIS_CONNECTIONS` 包含 `queue` 才会被读取；`DB_READ_*` 同理需要 `DB_CONNECTIONS` 列出。
- 两阶段校验：`ConfigFromEnv` 只负责读取（bool/int/duration 类型解析失败记入 `env.Err()` 并回退默认值）；语义校验在 `Open` 返回 error：空/未知驱动名、`MaxAttempts < 1`、`Timeout <= 0`、`Backoff < 0`、`PollInterval <= 0`、非法 `DBTable` 名称、`DLQ` 与 `Queue` 同名、已注册作业 `JobOptions().Queue` 等于 `DLQ`、`Queue` 为空规范为 `default`；错误带配置键，不含敏感值。`Dispatch`/`OnQueue` 时若生效队列等于 `DLQ`（且 DLQ 非空）返回错误（不写死信队列）。
- 死信队列不能放进 `Worker` 的监听队列列表（如 `q.Worker("high", "default")` 不要包含 `failed`）。**强制规则**：worker 在 `Reserve` 返回后若发现 `Reserved.Queue() == q.DLQ()`（且 DLQ 非空），不解析 payload、不执行任何作业、不触发回调，直接 `Delete`（若 `Reserved` 实现 `Failer` 则先 `Fail`）并记 error 日志（`reason=dlq_in_worker`）；避免死信 payload 被误当普通 envelope 执行。

## 类型与 API

### 作业

```go
// 作业类型必须实现；通过 jobs.All() 传给 Open 登记
type Handler interface {
    Handle(ctx context.Context) error
}

// 可选：自定义作业名（默认使用结构体类型名；重命名/跨包同名冲突时提供稳定名字）
type Named interface { JobName() string }

// 可选：作业自己的队列/重试/超时/重试间隔
type Options struct {
    Queue   string        // 派发未用 OnQueue 指定时使用的队列；空用 Config.Queue
    Tries   int           // 最大尝试次数（含首次）；0 用 Config.MaxAttempts
    Timeout time.Duration // 单次执行超时；0 用 Config.Timeout
    Backoff time.Duration // 失败后重试前等待；0 用 Config.Backoff
}
type Optioned interface { JobOptions() Options }
```

- 注册时传零值：`Open(..., SendWelcomeEmail{})`（指针零值也接受，统一解引用为结构体类型）；不是 struct、未实现 `Handle`、名字为空或重复时 `Open` 返回错误（一次列出全部问题）。
- 作业靠 `.JobOptions()` 在 **worker 解码后** 计算，所以修改作业的 Options 对已排队任务也生效；派发时只编码作业数据、ID、作业名、派发时间。
- 作业必须能被 `encoding/json` 序列化/反序列化；不要放 channel、func、未导出字段依赖等；`Handle` 相同类型的所有实例应共用签名与注册名。

### Queue（派发/管理）与依赖

```go
type Dependencies struct {
    Env    *config.Env      // 自定义驱动读配置键；可为 nil（内置驱动只依赖 Config；自定义驱动读取前需判空）
    Redis  *redis.Manager   // redis 驱动需要
    DB     *database.Manager // database 驱动需要
    Logger *slog.Logger     // 默认 slog.Default()
}

type Envelope struct { // 队列中保存的作业信封（JSON）
    ID           string          `json:"id"`            // 任务 ID，由 Queue 在派发前生成
    Job          string          `json:"job"`           // 注册的作业名
    Data         json.RawMessage `json:"data"`          // 作业值的 JSON 编码
    DispatchedAt int64           `json:"dispatched_at"` // 派发时间 Unix 毫秒
}

type Queue struct { /* driver、jobs 注册、默认选项、logger */ }

func Open(cfg Config, deps Dependencies, jobs ...any) (*Queue, error)
func (q *Queue) Dispatch(ctx context.Context, job any) (string, error) // 返回新生成的 job ID
func (q *Queue) Bulk(ctx context.Context, jobs ...any) ([]string, error)
func (q *Queue) OnQueue(name string) *Queue       // 返回副本，不改原 q
func (q *Queue) Delay(d time.Duration) *Queue     // 返回副本，不改原 q
func (q *Queue) Clear(ctx context.Context, queue string) (int64, error)
func (q *Queue) Sizes(ctx context.Context, queue string) (Sizes, error) // 驱动未实现 Sizer 返回 ErrUnsupported
func (q *Queue) Worker(queues ...string) *Worker // 不传 queues 用 []string{q.cfg.Queue}
func (q *Queue) RetryDeadLetters(ctx context.Context, limit int) (int, error) // 把死信重新派发回原队列；limit<=0 表示不限数量
func (q *Queue) DLQ() string // 生效的死信队列名（空表示关闭）

// 事件回调：全部返回新的 Queue 副本（不改原 q），同一个事件可注册多个，按注册顺序执行
func (q *Queue) OnSuccess(fn func(ctx context.Context, e JobSucceeded)) *Queue
func (q *Queue) OnFailure(fn func(ctx context.Context, e JobFailed)) *Queue
func (q *Queue) OnRetry(fn func(ctx context.Context, e JobRetrying)) *Queue
func (q *Queue) OnDeadLetter(fn func(ctx context.Context, e JobDeadLettered)) *Queue

type JobInfo struct {
    ID          string // job ID
    Job         string // 作业名；不可读 payload 时为空或尽力提取
    Queue       string // 当前队列名（死信事件里是原队列）
    Attempt     int    // 第几次尝试（从 1 开始）
    MaxAttempts int    // 生效的最大尝试次数
}

type JobSucceeded struct {
    JobInfo
    Duration time.Duration // 从开始执行到 settle 完成
}

type JobFailed struct {
    JobInfo
    Err      error         // 本次失败原因（业务 error / 超时 / panic / payload 错误）
    Duration time.Duration
}

type JobRetrying struct {
    JobInfo
    Err   error         // 本次失败原因
    Delay time.Duration // 重试前等待（放回队列的 delay）
}

type JobDeadLettered struct {
    JobInfo
    Err      error         // 最终失败原因
    DLQ      string        // 死信队列名
    Duration time.Duration
}

// 写入死信队列（QUEUE_DLQ）的 payload 结构（JSON）
type DeadLetter struct {
    ID       string          `json:"id"`       // 原 job ID
    Job      string          `json:"job"`      // 原作业名
    Queue    string          `json:"queue"`    // 原队列名（重放目标）
    Payload  json.RawMessage `json:"payload"`  // 原 envelope 原始 JSON 字节
    Attempts int             `json:"attempts"` // 最终失败时的尝试次数
    Error    string          `json:"error"`    // 最后/最严重的错误文本
    FailedAt int64           `json:"failed_at"` // 进入死信的时间（Unix 毫秒）
}
```

- **ID 归属**：`Queue` 在派发前生成 job ID（`crypto/rand` 16 字节 → 32 位小写 hex），写入 `Envelope.ID`；驱动不生成 ID、不解析 payload，只使用传入的 ID。
- `Dispatch` 流程：检查作业类型已登记 → 计算生效队列（`q 上 OnQueue` > `JobOptions().Queue` > `Config.Queue`）→ 校验生效队列 != 非空 `DLQ` → 生成 ID/编码 `Envelope` JSON → 调 `Driver.Push(ctx, queue, id, payload, q.delay)` → 返回 ID。
- 作业未登记、编码失败、生效队列是 DLQ、驱动 Push 错误都返回 error。
- `OnQueue` / `Delay` 返回新副本（原 `q` 不变），所以可安全并发使用/链式调用；`Delay` 只影响随后的那次 Dispatch。
- `Bulk` 先为所有作业生成各自的 ID 和 `Envelope`；驱动实现 `BulkPusher` 时传 `[]PushItem{ID, Payload, Delay}`（每个 Delay 均为 q.delay），没有实现则逐个 `Push`；部分失败时前面的作业可能已入队（不保证原子），返回 error 不返回部分 ID。
- `Sizes` 需要驱动实现 `Sizer`，否则返回 `ErrUnsupported`；`Clear` 调驱动 `Clear`。
- `RetryDeadLetters` 从 `QUEUE_DLQ` 逐个 `Reserve` 死信：必须先校验当前队列是 DLQ（走死信专用路径，不解析为普通 envelope）；解出 `DeadLetter` 后为该次重放生成**新 job ID**，把原 `DeadLetter.Payload` 解析为 `Envelope`、替换 `ID`/`DispatchedAt=now` 后重新编码，再以新 ID、delay 0 `Push` 回 `DeadLetter.Queue`（空则 `Config.Queue`；若等于 DLQ 则报错）；Push 成功后 `Delete` 死信并返回计数。`QUEUE_DLQ` 为空返回错误；解出失败返回错误且死信保留（租约过期后可重试）；Push 失败时尽力 `Release(ctx, 0)` 并返回错误；Push 成功但 `Delete` 返回 error 或 `false` 都返回错误（false 包装 `ErrLeaseLost`；重放可能重复，至少一次，死信可能残留）。死信队列只能通过此方法重放，不允许普通 `Worker` 处理（误配时按“DLQ 强制规则”删除）。
- 另给 `func (q *Queue) DLQ() string` 返回生效的死信队列名（空表示关闭），方便运维/命令展示。
- 事件回调方法与 `OnQueue`/`Delay` 一样返回新 `Queue` 副本（原 `q` 不变），所以要在创建 `Worker` 之前 `q = q.OnSuccess(...).OnFailure(...)`；回调只属于用它创建出来的 worker（同一个 `*Queue` 共享），并发安全；`fn == nil` 忽略。
- 事件回调是队列模块自己的轻量钩子，不依赖后面的 event 模块；以后有事件总线可以在回调里转发。
- Queue 本身并发安全；不持有请求级状态；不负责关闭 `redisMgr` / `dbMgr`（由 main 关闭）。
- 单次 `Open` 返回一个默认驱动连接；同进程需要多连接就 `Open` 多次。

### Worker 与 WorkerOptions

```go
type WorkerOptions struct {
    MaxAttempts  int           // >0 覆盖该 worker 处理作业的最大尝试次数；0 继承作业 Options / Config
    Timeout      time.Duration // >0 覆盖该 worker 的单次超时；0 继承作业 Options / Config
    Backoff      time.Duration // >0 覆盖该 worker 的重试前等待；0 继承作业 Options / Config
    PollInterval time.Duration // >0 覆盖该 worker 的轮询/错误退避间隔；0 继承 Config.PollInterval
}

type Worker struct { /* q、队列列表、WorkerOptions */ }

func (q *Queue) Worker(queues ...string) *Worker       // 不传 queues 用 []string{q.cfg.Queue}
func (w *Worker) WithOptions(opts WorkerOptions) (*Worker, error) // 返回副本；负值/非法值返回 error
func (w *Worker) Run(ctx context.Context) error        // 阻塞循环，ctx 取消后返回 nil
func (w *Worker) Work(ctx context.Context) (Result, error) // 最多处理一个任务（测试 / queue:work --once 用）

type Outcome string
const (
    OutcomeSucceeded Outcome = "succeeded"
    OutcomeRetrying  Outcome = "retrying"
    OutcomeFailed    Outcome = "failed"
    OutcomeLeaseLost Outcome = "lease_lost" // 任务执行成功但 Delete 返回 false（租约已丢，可能被重复执行）
)

var (
    ErrLeaseLost      = errors.New("queue: lease lost")
    ErrDeadLetterQueue = errors.New("queue: reserved from dead-letter queue")
)

type Result struct {
    Processed bool   // 是否取到了任务
    ID        string
    Job       string
    Queue     string
    Attempts  int
    Outcome   Outcome // OutcomeSucceeded / OutcomeRetrying / OutcomeFailed / OutcomeLeaseLost
    Err       error   // 任务失败 error（retrying/failed/lost 时非 nil；lost 为 ErrLeaseLost）
}
```

- `WithOptions` 返回新的 `*Worker` 副本（原 worker 不变）；字段规则：`0` = 继承下一层（作业 Options/Config），`< 0` 返回 error；`MaxAttempts` 覆盖值必须为正整数，`Timeout/Backoff/PollInterval` 覆盖值必须 > 0；不支持用 0 禁用超时/退避（不允许覆盖为无限）。
- 配置优先级（仅对该 worker 生效，不影响其他 worker/进程）：**WorkerOptions > 作业 `JobOptions()` > `Config` 全局默认**。例如两个 worker 同时消费同名队列，可以分别设置 `MaxAttempts: 3, Timeout: 30s` 和 `MaxAttempts: 5, Timeout: 2m`；CLI 的 `--tries`/`--timeout`/`--backoff`/`--sleep` 后续直接映射到 `WorkerOptions`。
- `Run` 循环：`Reserve(ctx, queues)` → 没任务则按生效的 `PollInterval` sleep（响应 ctx 取消）→ 有任务则执行一次处理并 settle → 继续。`ctx` 取消后不再领取新任务，等待在途 job 按自身 timeout 完成并 settle 后返回 nil；`Reserve` 返回错误时记 warn 日志并 sleep `PollInterval` 后重试。
- `Work` 只取一个任务；取不到返回 `Result{Processed:false}, nil`；settle 阶段与驱动交互失败返回 error（任务的业务错误放在 `Result.Err`，不作为 `Work` 的 error）。
- **job ctx**：每次尝试的 `Handle` ctx 由 `context.WithoutCancel(workerCtx)`（保留 value/logger）+ 任务 logger 派生，再套 `context.WithTimeout(..., timeout)`；worker 取消不会中止在途 handler，任务自身 timeout 仍会取消。
- **settle ctx**：settle 阶段的 `Reserved.Delete/Release/Fail`、死信 `Driver.Push` 使用 `context.WithTimeout(context.WithoutCancel(workerCtx), 30*time.Second)`，保证取消信号不会跳过结算；回调使用 `context.WithoutCancel(workerCtx)`。
- 队列顺序：`Reserve` 传入的 `queues` 按顺序，驱动从第一个有任务的队列取（`high` 优先于 `default`）。
- 不做 worker 并发池；需要并发就启动多个 worker 进程/goroutine（各自 `q.Worker(...).Run(ctx)`）。

### Driver 接口与注册表

```go
const (
    Lease     = 60 * time.Second // 一次任务租约；过期后其他 worker 可重新领取
    Heartbeat = 15 * time.Second // worker 续租间隔
)

type PushItem struct {
    ID      string        // 由 Queue 生成，驱动不得改写
    Payload []byte        // Envelope JSON
    Delay   time.Duration // 延迟入队
}

type Driver interface {
    Push(ctx context.Context, queue, id string, payload []byte, delay time.Duration) error
    Reserve(ctx context.Context, queues []string) (Reserved, error) // 没有任务返回 (nil, nil)；可长轮询但必须响应 ctx 取消
    Clear(ctx context.Context, queue string) (int64, error)
}

type Reserved interface {
    Queue() string
    Payload() []byte
    Attempts() int // 从 1 开始：首次领取为 1；Release/重试/租约过期后重新领取递增
    Renew(ctx context.Context) (bool, error)   // 续租到 Lease；租约已丢返回 false
    Delete(ctx context.Context) (bool, error)  // 成功 settle 后删除；租约已丢返回 false
    Release(ctx context.Context, delay time.Duration) (bool, error) // 放回队列（保留 attempt 计数），delay 后再取
}

// 可选能力（驱动按需实现）
type BulkPusher interface { PushBulk(ctx context.Context, queue string, items []PushItem) error }
type Sizer interface { Sizes(ctx context.Context, queue string) (Sizes, error) }
type Sizes struct { Pending, Delayed, Reserved int64 }
func (s Sizes) Total() int64
type Failer interface { // 由 Reserved 句柄实现：永久失败时把失败记录交给后端，worker 不再 Delete
    Fail(ctx context.Context, err error) (bool, error)
}
```

驱动注册表（和 cache 同一套风格）：

```go
type DriverContext struct {
    Dependencies              // 含 Env / Redis / DB / Logger；Env 可能为 nil，自定义驱动使用前判空
    Config       Config       // 当前 queue 配置
}
type DriverFactory func(DriverContext) (Driver, error)

// 注册/扩展驱动：名字按小写匹配，只允许 [a-z0-9_]；空名/非法字符/重复注册（含内置名）返回 error；并发安全
func RegisterDriver(name string, factory DriverFactory) error
```

内置驱动在包初始化时注册：**`redis`**、**`database`**；`Open` 查注册表调用工厂，没有写死 `switch`；未注册驱动返回错误并列出驱动名。NSQ / RabbitMQ / RocketMQ 等不内置，通过 `RegisterDriver` 接入。

## 行为规则

### 作业执行与重试

- **超时**：每次尝试用 `context.WithTimeout(context.WithoutCancel(workerCtx) + task logger, timeout)` 运行 `Handle`；worker 取消不会中止在途 handler，任务自身 timeout 仍会取消。`Handle` 必须尊重 `ctx`。超时返回 `context.DeadlineExceeded`（包装后）并按失败处理；超时后 worker 仍会 settle 任务，但原 goroutine 若忽略 ctx 可能在后台继续运行（无法强杀）。
- **panic**：`Handle` 内 panic 被 recover 转成 error（含 panic 值），按普通失败重试/最终失败处理；记录错误日志。
- **心跳**：任务执行期间每 `Heartbeat` 调 `Reserved.Renew(ctx)`；若返回 `false` 记 warn（租约丢失，可能被其他 worker 重复执行），后续 `Delete/Release` 按驱动返回结果处理，不重试第二次。
- **成功**：`Reserved.Delete(ctx)` 返回 `true` → `Outcome=OutcomeSucceeded`，触发 `OnSuccess`；日志 debug（`job`/`id`/`queue`/`attempts`/`duration`）。`Delete` 返回 `false, nil`（租约已丢）→ `Outcome=OutcomeLeaseLost`、`Result.Err=ErrLeaseLost`，不触发 `OnSuccess`/`OnFailure`/`OnRetry`/`OnDeadLetter`，日志 warn（`phase=settle`、`reason=lease_lost`）；`Work` 返回的 error 仍为 nil（协调警告，不重试）。
- **重试机制**：
  - `maxAttempts` = `WorkerOptions.MaxAttempts`（>0）否则 `JobOptions().Tries`（>0）否则 `Config.MaxAttempts`（默认 3）；包含首次执行；`attempts = Reserved.Attempts()`。
  - `timeout` = `WorkerOptions.Timeout`（>0）否则 `JobOptions().Timeout`（>0）否则 `Config.Timeout`（默认 60s）。
  - 失败后若 `attempts < maxAttempts`：`Reserved.Release(ctx, backoff)` 放回队列，`backoff` = `WorkerOptions.Backoff`（>0）否则 `JobOptions().Backoff`（>0）否则 `Config.Backoff`（默认 10s）；`Outcome=retrying`；日志 warn（`component=queue`、`job`、`id`、`queue`、`attempt`、`max_attempts`、`retry_in`、`err`）。重试延迟由驱动的 delayed/available 机制实现；`Release` 保留 attempts，下次 Reserve 后 attempts 递增。
  - 退避固定为单个 `Backoff` 时长（v1 不做序列/指数退避、随机抖动、`RetryFor` 时间窗）。
  - 失败后若 `attempts >= maxAttempts`：走「永久失败」流程（见下），`Outcome=OutcomeFailed`。
- **永久失败（死信）**：
  1. 若当前队列等于死信队列 `DLQ`（误把死信队列放进 worker 监听）：直接删除（或 `Failer.Fail`），记 error，**不再写入死信**（防递归）。
  2. 若 `QUEUE_DLQ` 非空（默认 `failed`）：构造 `DeadLetter`（保留原 job id），JSON 序列化后生成一个新的死信队列传输 ID（避免与仍在原队列中的行主键冲突），调用 `Driver.Push(ctx, dlq, dlqItemID, deadPayload, 0)`。Push 成功后 `Reserved.Delete(ctx)`（返回 true 或租约已丢 false），`Outcome=OutcomeFailed`，日志 error（`component=queue`、`job`、`id`、`queue`、`attempts`、`dlq`、`err`）。Push 失败时**不删除原任务**，返回结算 error（原任务保留在 reserved，租约到期后可被重新领取；至少一次，不丢任务但可能重复执行/重复写死信）。
  3. 若 `QUEUE_DLQ` 为空：若 `Reserved` 实现 `Failer` 则调 `Fail(ctx, err)`，否则 `Delete(ctx)`；`Outcome=OutcomeFailed`，日志 error；不写死信。
  4. 死信本身是一个普通队列（同一 Driver 上的 `dlq` 队列）：Redis 是 `queues:{failed}:*`，database 是 `queue_jobs` 表里 `queue='failed'` 的行；包含原 payload 原样字节，不修改原 envelope。
- **不可读 payload / 未知作业名**：永久失败（走上面的死信流程，仍可写入死信便于排查；若当前队列已是死信则按“DLQ 强制规则”直接删），记 error 日志（`job`/`id`/`queue`/`err`），不重试（没有作业类型/Options 可用）。不可读的非 JSON payload 在 `DeadLetter.Payload` 中以 JSON 字符串保存原字节，保证死信 JSON 可序列化；合法 envelope 字节保持原样。
- **DLQ 优先检查**：`Reserve` 返回后、解析 envelope 前，若 `Reserved.Queue() == DLQ()`（DLQ 非空），直接按“DLQ 强制规则”删除且 `Result{Outcome:OutcomeFailed, Err:ErrDeadLetterQueue}`，不执行作业、不触发任何回调。
- **死信重放**：`Queue.RetryDeadLetters(ctx, limit)` 只处理 `QUEUE_DLQ`：循环 `Driver.Reserve(ctx, []string{dlq})`（最多 `limit` 条，`limit<=0` 处理到空）；依次处理死信：解出 `DeadLetter` → 解析其 `Payload` 为 `Envelope` → 生成新 ID、更新 `ID`/`DispatchedAt=now` 重新编码 → 以新 ID、delay 0 `Push` 回 `DeadLetter.Queue`（空则 `Config.Queue`；若等于 DLQ 则报错并保留）→ `Delete` 死信 → 计数。`Delete`/Push 等 settle 调用同样使用 `WithoutCancel`+超时（若调用方 ctx 已取消仍能结算）。解出失败返回 error 且死信保留（租约过期后可重试）；Push 失败时尽力 `Release(ctx, 0)` 并返回 error；Push 成功但 `Delete` 返回 error 或 `false`（包装 `ErrLeaseLost`）都返回 error（可能重复重放，死信可能残留）。死信里 `DeadLetter.Attempts` 保留失败时的次数供排查；重放后作为新任务重新从 `Attempts()=1` 开始计数。
- **attempts 与租约**：由驱动维护；首次 `Attempts()=1`；`Release` 后再 `Reserve` 递增；租约过期后新 worker 重新 `Reserve` 也递增。任务在租约过期/worker 崩溃/超时未 settle 时可能被另一个 worker 再次执行——**至少一次（at-least-once），作业需幂等**。
- **租约丢失**：`Renew` 返回 `(false, nil)` 时不要重试续租；`Delete/Release` 返回 `(false, nil)` 表示任务已不归当前 worker，worker 不再操作它。
- **logger**：传入的 `*slog.Logger` 派生 `component=queue`；每个任务执行前把 `logger.With("job", name, "id", id, "queue", queue, "attempt", attempts)` 经 `logging.Into` 放进 `Handle` 的 ctx，作业里用 `logging.From(ctx)` 写日志。
- **失败结算**：`Work` 中判断失败后 `Reserved.Delete/Release/Fail` 自身返回 error 时，`Work` 返回该 error，worker 日志记 error（`component=queue`、`phase=settle`）。永久失败路径写死信成功后再 `Delete` 原任务返回 `false` 时，`Outcome` 仍为 `OutcomeFailed`（原失败已发生），记录 warn（`reason=lease_lost_after_dlq`）；`OnDeadLetter` 已在 Push 成功时触发；原任务可能被重复执行（至少一次）。重试路径 `Release` 返回 `false` → `Outcome=OutcomeLeaseLost`、`Err=ErrLeaseLost`（保留原失败 `cause` 进日志），不触发 `OnRetry`，`Work` 返回 nil。

### 事件与回调

四个生命周期事件（对应 成功 / 失败 / 重试 / 死信）：

| 事件 | 触发时机 | 说明 |
|---|---|---|
| `JobSucceeded` / `OnSuccess` | `Handle` 正常返回且 `Reserved.Delete` 确认成功（`true`）后 | 成功只触发这一个事件；租约已丢（`Delete` 返回 false）不计成功，记 warn |
| `JobFailed` / `OnFailure` | 每次尝试失败后（业务 error / 超时 / panic / 不可读 payload / 未知作业名） | **每个失败尝试都会触发一次**，不管接下来是重试、死信还是删除；即使 settle 失败也触发；成功但 Delete=false（lease_lost）不触发 |
| `JobRetrying` / `OnRetry` | 本次失败且 `attempts < maxAttempts`，并且 `Reserved.Release(ctx, backoff)` 返回 `true` 后 | 表示已成功放回队列等待下次尝试；`Release` 返回 false（租约丢失）或 error 时不触发，只记 warn/error |
| `JobDeadLettered` / `OnDeadLetter` | 最终失败且死信 `Driver.Push` 成功后 | `DLQ` 为死信队列名；`QUEUE_DLQ` 为空或死信 Push 失败时不触发（Push 失败会记 settle error） |

触发顺序与规则：

- 一次失败尝试的事件顺序固定为：`OnFailure` →（重试成功时）`OnRetry`；或 `OnFailure` →（写死信成功时）`OnDeadLetter`；最终失败但死信关闭时只有 `OnFailure`。
- 不可读 payload / 未知作业：`Name` 尽力从 payload 提取（解析不出为空），`OnFailure` 必触发；死信写入成功再触发 `OnDeadLetter`；若当前队列就是死信队列，按“DLQ 强制规则”处理（不执行、不触发回调、不再写死信）。
- 回调在任务 `settle` 之后**同步**执行（worker 处理下一个任务前），按注册顺序调用；耗时操作请放进另一个 job，不要阻塞 worker。
- 回调拿到的 `ctx` 是 `context.WithoutCancel(worker ctx)` 加上带 `job`/`id`/`queue`/`attempt` 字段的 logger（`logging.From(ctx)` 可用），避免任务超时/退出取消导致回调里的 DB 写入立刻失败；回调内部需要超时请自己 `context.WithTimeout`。回调在 settle 之后执行；settle 使用独立的 30s `WithoutCancel` ctx（见 Worker）。
- 单个回调 panic 会被 recover 并记 error 日志（`component=queue`、`phase=callback`、`event`、`job`、`id`、`queue`），**不影响**其他回调、任务结算和 worker 继续运行。
- 回调不持久化、不重试：如果进程在 settle 后、回调前崩溃，该次回调会丢失（at-most-once）；回调失败后也不会补发。需要可靠副作用（发通知、写审计）时，用事务/outbox 或在回调里再派发一个 job；不要在回调里依赖“恰好一次”。
- 回调没有返回值，内部错误自行处理/记录日志；`On*` 只用于观察与副作用，不能修改 `Result.Outcome`/重试决策（决策在回调之前已完成）。

### Redis 驱动（内置）

- 通过 `redis.Manager` 的命名连接（`QUEUE_REDIS_CONNECTION`，未设置或空串时取管理器默认连接；如 `queue` 连接 DB 2）创建 `NewRedisDriver(client *redis.Client)`；不自己建连接、不读 Redis 配置。
- 每个队列 key 集合（`{name}` 为 hash tag，cluster 下同一队列所有 key 落同一 slot）：

  | key | 类型 | 用途 |
  |---|---|---|
  | `queues:{name}:available` | list | 可立即领取的 job ID（FIFO） |
  | `queues:{name}:delayed` | zset | 延迟作业，score = 到期时间（Unix 毫秒） |
  | `queues:{name}:reserved` | zset | 已领取作业，score = 租约到期时间（Unix 毫秒） |
  | `queues:{name}:payloads` | hash | job ID → payload 字节 |
  | `queues:{name}:attempts` | hash | job ID → 领取次数 |

  若该 Redis 连接配了 `REDIS_<NAME>_PREFIX`，redis 客户端会在这些 key 前再统一加前缀（默认空）。
- 全部状态变更用 Lua 脚本（经 `redis.Client.RunScript`）：`Push`（使用 Queue 传入的 ID 作为 payloads/available key，不生成 ID；`delay>0` 进 delayed，否则 rpush）、`Reserve`（把到期的 delayed 每次最多 100 个迁到 available；回收租约过期的 reserved 每次最多 100 个并重入 available，积压租约由后续 `Reserve` 分批清掉；从 available 取一个、`HINCRBY attempts`、在 reserved 记录 `now+Lease`；返回 id/attempts/payload）、`Renew`/`Delete`/`Release`（先校验 attempts 与 reserved 仍属当前租约，再更新，返回 1/0）、`Clear`（删除该队列全部 key 并返回数量）、批量 Push（`PushBulk` 使用每个 `PushItem.ID`）、Sizes。
- `BulkPusher`：每批最多 1000 个 payload 用 Lua 一次写入；`Sizer`：`Pending` = available + 已到期 delayed + 已过期 reserved，`Delayed` = 未到期 delayed，`Reserved` = 未过期 reserved。
- 不支持阻塞弹出（v1），worker 通过 `PollInterval` 轮询；`Reserve` 在 ctx 取消时返回。
- 作业在 Redis 中按至少一次语义存储；租约到期由下一次 `Reserve` 回收，单次最多回收 100 条过期租约（积压超过 100 条时由多轮 `Reserve` 分批清掉，避免单次脚本 O(N) 阻塞 Redis）。
- Redis 连接生命周期由 `redis.Manager.Close()` 负责，Queue/Driver 不关闭 client。

### Database 驱动（内置）

- 使用 `database.Manager` 的连接（`QUEUE_DB_CONNECTION`，未设置或空串时取管理器默认连接），只当 SQL 执行器用（`*gorm.DB` 的 `Exec`/`Query`/`Transaction`），不定义 gorm model、不反射表结构；支持 MySQL / PostgreSQL / SQLite；方言识别（`database.DialectorName`/`ParseDialect`）与占位符重写复用 `database.Dialect`（`RebindPlaceholders`）。
- 表名 `QUEUE_DB_TABLE`（默认 `queue_jobs`），只允许 `[A-Za-z_][A-Za-z0-9_]*`，否则 `Open` 报错（防 SQL 注入/非法标识符）。`Push`/`PushBulk` 使用 Queue 传入的 ID 作为主键写入 `id` 列（不自行生成 ID）。队列表结构：

  | 列 | 类型（schema 抽象） | 说明 |
  |---|---|---|
  | `id` | String(36), Primary | job ID |
  | `queue` | String(191), NotNull, Index | 队列名 |
  | `payload` | Text, NotNull | envelope JSON |
  | `attempts` | Integer, NotNull, Default 0 | 已领取次数 |
  | `available_at` | BigInteger, NotNull, Index | 可领取时间（Unix 毫秒） |
  | `reserved_until` | BigInteger, Nullable, Index | 租约到期时间（Unix 毫秒）；NULL 表示未被领取 |
  | `created_at` | BigInteger, NotNull | 入队时间（Unix 毫秒），FIFO 排序用 |

- 迁移辅助（用已有 Schema 构建器，跨三种方言）：

  ```go
  // migrations/20261224_create_queue_jobs.go（示例，按已有迁移约定写 Up/Down）
  func (CreateQueueJobs) Up(ctx context.Context, s *database.Schema) error {
      return queue.CreateTable(ctx, s, "queue_jobs") // 空字符串按默认 queue_jobs
  }

  func (CreateQueueJobs) Down(ctx context.Context, s *database.Schema) error {
      return queue.DropTable(ctx, s, "queue_jobs")
  }
  ```

  `queue.CreateTable(ctx, s, table)` 创建上表及索引；`queue.DropTable(ctx, s, table)` 删除表；表名要与 `QUEUE_DB_TABLE` 一致。
- 时间统一用 Unix 毫秒整数（`time.Now().UnixMilli()`），不依赖数据库时区/日期类型；`TTL` 与租约比较都在 SQL 里用毫秒值。
- **Push**：`INSERT INTO <table> (id, queue, payload, attempts, available_at, reserved_until, created_at) VALUES (...)`；`delay > 0` 时 `available_at = now + delay`，否则 `now`；`reserved_until` 为 NULL。
- **Reserve(queues)**：按 `queues` 顺序逐个队列尝试；不长时间持有事务、不持有事务执行作业：
  1. 查询该队列最早可领取任务：`WHERE queue = ? AND available_at <= ? AND (reserved_until IS NULL OR reserved_until <= ?) ORDER BY created_at ASC, id ASC LIMIT 1`；
  2. 原子领取：`UPDATE <table> SET attempts = attempts + 1, reserved_until = ? WHERE id = ? AND attempts = ? AND available_at <= ? AND (reserved_until IS NULL OR reserved_until <= ?)`（`reserved_until = now + Lease`；条件同时匹配读取到的 attempts 与 available_at，避免并发领取或 Release 退避被绕过）；`RowsAffected = 0` 表示被其他 worker 抢走或已不可领取，重试查询；`RowsAffected = 1` 则返回 `Reserved`（`Attempts` = 查询到的 attempts + 1，与数据库一致；`Payload` = 查到的 payload）；
  3. 三个数据库都用这条「条件 UPDATE」即可（不依赖 MySQL/Postgres 的 `FOR UPDATE SKIP LOCKED`，SQLite 也能跑）；多 worker 并发时可能空转重试，但不会重复领取。
- **Renew**：`UPDATE ... SET reserved_until = now + Lease WHERE id = ? AND attempts = ? AND reserved_until IS NOT NULL AND reserved_until > now`；`RowsAffected = 1` 成功，否则返回 `false`（租约已丢）。
- **Delete**：`DELETE FROM <table> WHERE id = ? AND attempts = ? AND reserved_until IS NOT NULL AND reserved_until > now`；`RowsAffected = 1` 成功，否则 `false`。
- **Release**：`UPDATE ... SET reserved_until = NULL, available_at = now + delay WHERE id = ? AND attempts = ? AND reserved_until IS NOT NULL AND reserved_until > now`；`attempts` 保留不重置；成功 `true`，租约已丢失返回 `false`。
- **Clear**：`DELETE FROM <table> WHERE queue = ?`，返回删除行数。
- **Sizes**：三条 `COUNT(*)`（或一条条件聚合）：`Reserved` = `reserved_until IS NOT NULL AND reserved_until > now`；`Delayed` = 未被有效保留且 `available_at > now`；`Pending` = 未被有效保留且 `available_at <= now`。过期保留的算入 Pending。
- **BulkPusher**：在事务内分批 `INSERT`（每批 500 行）；部分失败回滚该批事务，驱动返回 error。
- 驱动不重试 SQL 错误；连接/查询/事务错误原样返回给调用方（worker 按 Reserve 错误/结算错误处理）。
- `database.Manager.Close()` 由 main 负责，Queue/Driver 不关闭连接。

### 自定义驱动（NSQ / RabbitMQ / RocketMQ 等）

内置只提供 `redis` 和 `database`；其他后端由独立驱动包实现 `Driver`（以及 `Reserved` 句柄）后注册，不改 queue 包。以 NSQ 为例：

```go
func init() {
    err := queue.RegisterDriver("nsq", func(dc queue.DriverContext) (queue.Driver, error) {
        addr := "127.0.0.1:4150"
        if dc.Env != nil {
            addr = dc.Env.String("QUEUE_NSQ_ADDR", addr)
        }
        return nsqdriver.New(addr, dc.Logger.With("component", "queue", "driver", "nsq"))
    })
    if err != nil {
        panic(err)
    }
}
```

```dotenv
QUEUE_DRIVER=nsq
QUEUE_NSQ_ADDR=127.0.0.1:4150
```

驱动作者约定：

- 驱动只负责存、租约、删除、释放，不实现重试/超时/失败决策（worker 统一做）；payload 是不透明 `[]byte`，不要解析作业内容；`Push`/`PushBulk` 必须使用 Queue 传入的 `id`（不得生成/改写 ID），`PushBulk` 一次最多处理 1000 个 item（超过由 Queue 分批）。
- `Reserve` 一次只把一个任务租给一个 worker，租约时长使用 `Lease`；worker 会按 `Heartbeat` 调 `Reserved.Renew`；租约过期后必须允许其他 worker 重新领取；`Reserved` 要能识别租约是否仍属于当前 worker（`Renew/Delete/Release` 返回 false）。
- `Attempts()` 从 1 起，`Release` 后再领取要递增；`Reserved.Release(ctx, delay)` 在 delay 后重新可领取（驱动用延迟队列/可见性超时/延迟级别实现；RocketMQ 延迟级别、RabbitMQ TTL+DLX、NSQ 无原生延迟时需驱动自行调度）。
- `Clear(ctx, queue)` 删除该队列所有待处理/延迟/保留任务并返回删除数量。
- 可选实现 `BulkPusher`（批量入队）、`Sizer`（统计）、`Reserved` 可额外实现 `Failer`（后端自己记录永久失败）。
- 依赖从 `DriverContext` 取（`Env` 读自定义配置键，**读取前判空**；`Redis`/`DB` 复用连接管理器、`Logger`）；不要在驱动内部新建全局 logger/全局配置；错误信息不能包含密码/密钥。
- NSQ / RabbitMQ / RocketMQ 的配置键由各自驱动文档声明，不预设；需要时单独设计。

## 文件布局

```text
queue/
├── config.go      // Config、ConfigFromEnv
├── driver.go      // Driver、Reserved、BulkPusher、Sizer、Failer、Sizes、Lease/Heartbeat
├── registry.go    // RegisterDriver、DriverContext、DriverFactory、内置驱动 init 注册
├── queue.go       // Queue、Dependencies、Open、Dispatch/Bulk/Clear/Sizes、OnQueue/Delay、作业登记与 envelope
├── worker.go      // Worker、Run/Work、超时/重试/panic/心跳/Result
├── redis.go       // Redis 驱动（Lua 脚本、key 布局）
├── database.go    // Database 驱动（SQL、Reserved 实现、Sizes/Bulk）
├── schema.go      // CreateTable / DropTable（用 database.Schema）
└── *_test.go
```

示例：

```text
examples/queue/
├── main.go
├── .env.example
└── jobs/
    ├── jobs.go
    └── send_welcome_email.go
```

## 边界与不做

- 内置驱动只有 `redis` 和 `database`；NSQ / RabbitMQ / RocketMQ / SQS 等不内置，按 `Driver` 接口 + `RegisterDriver` 自定义接入。
- v1 不做：作业链（chain）、批量回调（batch）、唯一作业（unique）、防抖（debounce）、作业中间件、`queue:"model"` 自动重载模型、失败任务持久化表（死信用同一驱动的 DLQ 队列代替）、`queue:retry` CLI 命令（先用 `Queue.RetryDeadLetters`）、worker 并发池/优先级抢占（队列顺序即优先级）、Redis 阻塞弹出。
- 死信队列不自动消费；不要把死信队列加入 `Worker` 队列列表；`RetryDeadLetters` 是至少一次重放（可能重复），作业仍需幂等；死信 payload 中会包含错误文本，注意不要泄露敏感信息。
- 单次 `queue.Open` 只对应一个驱动实例（一个连接/队列后端）；要多个后端/多组队列，创建多个 `*Queue` 并在 main 里显式持有。
- 不做延迟队列的精确到秒保证：Redis delayed 用毫秒 zset、database 用毫秒 `available_at`，worker 轮询粒度受 `PollInterval` 影响；`Delay <= 0` 视为立即。
- 不强杀超时作业的 goroutine；作业必须尊重 ctx 并及时返回。
- 至少一次投递：worker 崩溃、租约过期、超时后任务可能重复执行；作业处理器需幂等。
- 不做跨进程 worker 协调/重启信号/暂停；由部署工具（supervisor/systemd/k8s）和进程信号控制。
- 不自动脱敏 payload/日志；不要把密码等敏感信息放在作业字段里。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 配置读取 | `ConfigFromEnv` 读取 10 个键与默认值（driver=redis、queue=default、db table=queue_jobs、max attempts=3、timeout=60s、backoff=10s、dlq=failed、poll=1s；redis/db connection 未设置或空串时使用管理器默认连接）；bool/int/duration 类型解析失败进入 `env.Err()` 并回退默认值 | `go test ./queue -run '^(TestConfig\|TestMultiConnectionDefaults)$'` |
| Open 校验 | 未注册驱动、非法驱动名、MaxAttempts<1、Timeout<=0、Backoff<0、PollInterval<=0、非法 DBTable 名称、DLQ 与 Queue 同名等语义错误在 `Open` 返回 error（带配置键，启动失败）；`QUEUE_NAME` 为空规范为 default；redis 缺 manager/未知连接报错；database 缺 manager/未知连接报错 | `go test ./queue -run TestOpen` |
| 驱动注册表 | 内置 redis/database 可 `Open`；自定义驱动 `RegisterDriver` 后 `QUEUE_DRIVER=自定义名` 可选中并调用工厂；工厂收到 DriverContext（Env/Redis/DB/Logger/Config）；空名/非法字符/重复注册/覆盖内置名返回错误；并发注册安全 | `go test ./queue -run TestDriverRegistry` |
| 作业登记 | 作业零值（值和指针）按类型登记；默认名=类型名；`JobName()` 覆盖；重复名/空名/未实现 Handle/非 struct 返回错误；`Open` 一次汇总多个错误 | `go test ./queue -run TestJobs` |
| Dispatch | 序列化 envelope（id/job/data/dispatched_at）；返回非空 job ID；未登记作业/不可序列化/Push 失败返回错误；队列优先级 OnQueue > JobOptions.Queue > Config.Queue；OnQueue/Delay 返回副本不改原 q；delay 传给 Driver.Push | `go test ./queue -run TestDispatch` |
| 重试与超时 | 第一次失败 attempts<max 时 Release 且 delay=backoff，`Outcome=OutcomeRetrying`；达到 max 后进入死信流程，`Outcome=OutcomeFailed`；作业成功且 Delete=true → `Outcome=OutcomeSucceeded`；超时产生 DeadlineExceeded 并结算；panic 被 recover 转 error；不可读 payload/未知 job 进入死信流程并记日志 | `go test ./queue -run TestWorker` |
| 死信与重放 | 永久失败时 Push `DeadLetter` JSON（id/job/queue/payload/attempts/error/failed_at）到 `QUEUE_DLQ` 再 Delete 原任务，日志带 dlq；死信队列与普通队列隔离；`QUEUE_DLQ=` 为空时退回 Failer/Delete 不写死信；DLQ Push 失败不删原任务且 Work 返回 settle error；误把 DLQ 加入 worker 时无论 payload 可读与否都直接删除、不执行任何 job、不触发回调；`RetryDeadLetters` 生成新 envelope ID 并 Push 回原队列、成功删死信，limit 生效，空 DLQ/原队列等于 DLQ 报错，解出失败/Push 失败/Delete error 或 false 的行为；Redis 与 database 驱动都覆盖 | `go test ./queue -run TestDeadLetter` |
| 心跳与租约 | 运行中每 Heartbeat 调 Renew；Renew 返回 false 记 warn 且不重复续租；成功路径 Delete=false → `OutcomeLeaseLost`、ErrLeaseLost、不触发 OnSuccess/OnFailure、Work 返回 nil；失败路径 Release=false → `OutcomeLeaseLost`/不触发 OnRetry；settle 使用 WithoutCancel ctx：ctx 取消后 Delete/Release/DLQ Push 仍执行；settle error由 Work 返回并被 Run 记日志 | `go test ./queue -run TestHeartbeat`、`TestWorkerCancellation` |
| 测试 seam | worker 逻辑用 fake Driver/Reserved 测；租约过期不真实 sleep：Redis 测试直接改 zset score、database 测试改 `reserved_until` 为过去时间；如需缩短运行中租约/心跳，用包内测试变量覆盖 `Lease/Heartbeat`（不导出），默认保持 60s/15s | `go test ./queue -run TestDriverLease` |
| Worker.Run | 无任务按 PollInterval 等待；ctx 取消后不再领取新任务，等待在途 job 完成并 settle 后返回 nil；Reserve 错误记 warn 并继续重试；队列按顺序优先取高优先级；Run 处理多个任务 | `go test ./queue -run TestWorkerRun` |
| 优雅停机与取消 | worker 取消不中止在途 handler（保留 value/logger，按自身 timeout 完成并 settle）；取消后无新 Reserve；job timeout 仍取消 handler 并按失败重试；settle 不受取消影响 | `go test ./queue -run '^(TestWorkerCancellation\|TestWorkerGracefulShutdown)$'` |
| WorkerOptions | `WithOptions` 返回副本不改原 worker；优先级 WorkerOptions > JobOptions > Config 对 MaxAttempts/Timeout/Backoff 均生效；PollInterval 覆盖只影响该 worker；负值返回错误；两个 worker 不同 MaxAttempts/Timeout 互不影响 | `go test ./queue -run TestWorkerOptions` |
| Redis 驱动 | 用 miniredis + `redis.Manager` 命名连接（`queue` DB 隔离）可测；Push/Reserve 取回 payload；delay 到期后才能领取；租约过期后可被重新领取且 attempts 递增；Renew/Delete/Release 过期后返回 false；多 worker 并发 Reserve 同一任务只被一个领取；Clear 清理队列、不影响其他队列；Sizes 正确；Bulk 每批 1000；Lua 无 KEYS 全量扫描；Redis 连接 prefix 场景 | `go test ./queue -run TestRedisDriver` |
| Redis 过期租约分批回收 | 单次 `Reserve` 最多把 100 条过期 reserved 迁回 available（延迟分支仍每次最多 100）；多轮 `Reserve` 后 250 条积压租约全部回收并逐一领取，attempts 递增且无重复/遗留 | `go test -count=1 -v ./queue -run '^TestRedisReserveExpiredLeaseBatch$'` |
| Database 驱动 | sqlite 临时库 + `database.Manager` 可测：CreateTable/DropTable（三种方言 SQL 生成）；Push/Reserve/Attempts/Payload 正确；delay 到期后才能领取；租约过期后可重新领取且 attempts 递增；Renew/Delete/Release 过期后返回 false；多 goroutine/多 Worker 并发 Reserve 同一任务只被一个领取；Clear 不影响其他队列；Sizes 正确；Bulk 事务分批；表名非法被拒绝；MySQL/Postgres 通过 schema 生成的 SQL 做方言断言 | `go test ./queue -run TestDatabaseDriver` |
| 日志与上下文 | worker 日志 `component=queue`，含 job/id/queue/attempt；重试 warn、最终失败 error；`logging.From(ctx)` 在 Handle 中带 job 字段；日志不含 payload 数据（除 error 文本外） | `go test ./queue -run TestLogging` |
| 事件回调 | `OnSuccess/OnFailure/OnRetry/OnDeadLetter` 返回副本不改原 q；成功只触发 OnSuccess；失败每次触发 OnFailure，随后按结果触发 OnRetry 或 OnDeadLetter（死信关闭/写死信失败不触发 DeadLettered）；Release/Delete 返回 false 时不触发对应成功/重试事件；回调顺序符合规则；多个回调按注册顺序执行；回调 panic 被 recover 且不影响其他回调和 worker；回调 ctx 无取消且带 job logger；与 Redis/database 驱动场景均覆盖 | `go test ./queue -run TestEvents` |
| 并发/竞态 | 并发 Dispatch/OnQueue/Delay/Worker 在 `go test -race ./queue` 下通过 | `go test -race ./queue` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 参考基线 | 按本地 laravel-go `queue` 的 `Driver` / `Reserved` / `Worker` 分层，但 v1 不实现 chain/batch/unique/debounce/失败表 |
| 内置驱动 | 只有 `redis` 和 `database`；NSQ / RabbitMQ / RocketMQ 等通过 `RegisterDriver` 自定义接入，不内置 |
| 配置 | `QUEUE_DRIVER` 默认 `redis`（redis/database/自定义名）；`QUEUE_NAME=default`；`QUEUE_REDIS_CONNECTION` 未设置或空串时取 `redis.Manager` 默认连接；`QUEUE_DB_CONNECTION` 未设置或空串时取 `database.Manager` 默认连接；`QUEUE_DB_TABLE=queue_jobs`；`QUEUE_MAX_ATTEMPTS=3`；`QUEUE_TIMEOUT=60s`；`QUEUE_BACKOFF=10s`；`QUEUE_DLQ=failed`（空串关闭）；`QUEUE_POLL_INTERVAL=1s` |
| 依赖注入 | `queue.Open(cfg, queue.Dependencies{Env, Redis, DB, Logger}, jobs...)`；自定义驱动工厂收到 `DriverContext{Dependencies, Config}` |
| Driver SPI | `Driver{Push(ctx,queue,id,payload,delay),Reserve,Clear}` + `Reserved{Queue,Payload,Attempts,Renew,Delete,Release}`；可选 `BulkPusher{PushBulk(ctx,queue,[]PushItem)}`/`Sizer`/`Failer`；Queue 生成 ID 并写入 Envelope；`Lease=60s`、`Heartbeat=15s`（测试可覆盖包内变量）；死信 Push 使用新的传输 ID，DeadLetter.ID 保留原 job ID |
| Envelope | `{id,job,data,dispatched_at}` JSON；ID 为 32 位 hex；`data` 为作业值 JSON；`dispatched_at` Unix 毫秒；死信 Payload 是该 envelope 原始字节，重放时换新 ID |
| 作业定义 | 每作业一文件：struct + `Handle(ctx) error`，可选 `JobName()`/`JobOptions()`；`jobs.All()` 列表传给 `Open`；默认名=类型名 |
| 派发 | `Queue.Dispatch` 返回 job ID；`OnQueue`/`Delay` 返回副本链式；队列优先级 `OnQueue` > `JobOptions.Queue` > `QUEUE_NAME`；payload 为 JSON envelope |
| 重试/超时 | 优先级 WorkerOptions > `JobOptions()` > Config；尝试次数默认 3、单次 timeout 默认 60s、backoff 默认 10s；`Handle` 的 panic recover 为 error；worker 取消不中止在途 job（按自身 timeout 完成并 settle），取消后不再 Reserve；至少一次投递，作业需幂等 |
| Worker 独立配置 | `q.Worker("high").WithOptions(queue.WorkerOptions{MaxAttempts: 5, Timeout: 2*time.Minute})` 只影响该 worker；CLI 后续用 `--tries/--timeout/--backoff/--sleep` 映射 |
| 失败处理 | 最终失败写入死信队列 `QUEUE_DLQ`（默认 `failed`，同一驱动上的普通队列，payload 为 `DeadLetter` JSON）+ 删除原任务 + error 日志；`QUEUE_DLQ` 为空时退回 `Failer`/Delete；提供 `RetryDeadLetters(ctx, limit)` 手动重放；v1 不做 failed_jobs 表/独立重试命令、不自动消费死信 |
| 事件回调 | `OnSuccess` / `OnFailure` / `OnRetry` / `OnDeadLetter`，返回新 Queue 副本；同步执行、按注册顺序；每个失败尝试必触发 OnFailure；回调 panic recover；ctx 无任务取消并带 job logger；事件不持久化不重试（at-most-once），不改变重试/结算决策 |
| Redis 驱动 | key `queues:{name}:available|delayed|reserved|payloads|attempts`；Lua 原子；hash tag 支持 cluster；轮询不阻塞；bulk 每批 1000；实现 BulkPusher + Sizer |
| Database 驱动 | `queue_jobs` 表（id/queue/payload/attempts/available_at/reserved_until/created_at，时间用 Unix 毫秒）；`queue.CreateTable`/`DropTable` 用 Schema 构建跨方言；条件 UPDATE 原子领取 + 租约字段归属校验；实现 BulkPusher + Sizer；不依赖 `FOR UPDATE SKIP LOCKED` |
| Logger | 复用传入 `*slog.Logger`，worker 派生 `component=queue`；任务 ctx 放带 job/id/queue/attempt 的 logger（`logging.Into/From`） |
