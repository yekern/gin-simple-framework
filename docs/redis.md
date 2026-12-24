# redis 设计（go-redis 薄封装 + 连接管理器）

> 状态：已实现｜日期：2026-12-24
> 模块装配：`app` 仅在 `Options.Modules.Redis = true` 时读取 `REDIS_*` 并装配 Redis（`App.Redis` 非 nil）；未启用时 `App.Redis` 为 nil 且不读取/校验 `REDIS_*`。cache/queue 选择 `redis` 驱动要求显式启用 `Modules.Redis`（不隐式启用）；redis 包不新增开关，既有 `ConfigFromEnv`/惰性 `Open` 行为不变。详见 [app.md](app.md)「显式模块装配（Options.Modules）」
> 用法示例：`examples/redis/main.go`、`examples/redis/.env.example`
> 包路径：`github.com/yekern/gin-simple-framework/redis`

## 一句话

基于 `github.com/redis/go-redis/v9` 的薄封装 + 连接管理器：支持 standalone / sentinel / cluster，多命名连接，从 env 建连接，统一 key 前缀、常用命令、泛型 JSON 助手、原子操作（分布式锁与 Lua `Eval`）、Hook 日志；未封装的命令用 `Raw()` 调原生 go-redis。后续 cache / queue 的 Redis 驱动直接拿命名连接（`redisMgr.Client("cache")` / `redisMgr.Client("queue")`），各自用不同的 DB/前缀/集群。

## 怎么用

```go
env := config.NewEnv(".env")
redisCfg := redis.ConfigFromEnv(env)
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

ctx := context.Background()
redisMgr, err := redis.Open(ctx, redisCfg, logger) // 校验 + 创建全部连接 + 日志 Hook；不 Ping，首次命令才连接
if err != nil {
    return err
}
defer redisMgr.Close()

rdb := redisMgr.Default() // 默认连接
// cacheRdb, err := redisMgr.Client("cache") // 多连接时按名字取
// queueRdb, err := redisMgr.Client("queue")

// key 自动带该连接的前缀：REDIS_PREFIX=app -> 实际 key 是 app:user:1:name
err = rdb.Set(ctx, "user:1:name", "tom", time.Hour)
name, err := rdb.Get(ctx, "user:1:name")
if errors.Is(err, redis.ErrNotFound) {
    // 未命中
}

ok, err := rdb.SetNX(ctx, "lock:key", "1", 10*time.Second)
err = rdb.HSet(ctx, "user:1", map[string]any{"name": "tom", "age": 18})

// 泛型 JSON 助手（包级函数，因为 Go 方法不能带类型参数）
err = redis.SetJSON(ctx, rdb, "user:1:profile", Profile{Name: "tom", Age: 18}, time.Hour)
profile, ok, err := redis.GetJSON[Profile](ctx, rdb, "user:1:profile")

// 没封装的命令：原生 go-redis（UniversalClient），不加前缀
n, err := rdb.Raw().Incr(ctx, "global-counter").Result()
```

### 给 cache / queue 用

- `cache` 的 Redis Store、`queue` 的 Redis 驱动构造时直接接收 `*redis.Client`，不自己再建连接或读 Redis 配置；
- `main` 里从同一个 `redis.Manager` 取各自命名连接再注入：

```go
cacheRdb, err := redisMgr.Client("cache")
queueRdb, err := redisMgr.Client("queue")

cacheStore, err := cache.Open(cacheCfg, cache.Dependencies{Env: env, Redis: redisMgr, Logger: logger}) // cacheCfg 指定 CACHE_DRIVER / CACHE_REDIS_CONNECTION
queued, err := queue.Open(queueCfg, queue.Dependencies{Env: env, Redis: redisMgr, Logger: logger}, jobs...) // queueCfg 指定 QUEUE_DRIVER / QUEUE_REDIS_CONNECTION
```

- 每个连接有自己的 `DB`、`Prefix`、超时、慢阈值，可以按用途隔离；
- standalone / sentinel 可以用不同 `DB`（如 cache DB 1、queue DB 2）；
- **cluster 模式只有 DB 0**（`DB != 0` 在 `Open` 校验报错），cache/queue 要隔离就配不同 `PREFIX` 或连不同集群；
- cache/queue 各自配置里只保留“用哪个 Redis 连接名”或直接由 main 决定，驱动本身不感知管理器。

## 类型与 API

### 配置与连接管理器

> `redis.ConfigFromEnv` 保持现有默认配置与多连接规则；`app` 仅在 `Options.Modules.Redis = true` 时读取 `REDIS_*` 并装配 Redis（未启用时不读取/校验，`App.Redis` 为 nil）。cache/queue 选择 `redis` 驱动要求显式启用 `Modules.Redis`（不隐式启用）；未显式设置 `REDIS_*` 时使用本文默认值（本地 `127.0.0.1:6379`），连接仍为惰性。

```go
type Config struct {
    Default     string                      // 默认连接名（不单独设环境变量）：ConfigFromEnv 取 REDIS_CONNECTIONS 第一个；单连接固定 "default"
    Connections map[string]ConnectionConfig // 连接名 -> 连接配置
    Debug       bool                        // 全局调试开关，对应 APP_DEBUG（由 config.AppFromEnv 读取）；默认 false
}

type ConnectionConfig struct {
    Mode          string        // standalone | sentinel | cluster，默认 standalone
    Host          string        // standalone：REDIS_HOST，默认 127.0.0.1
    Port          int           // standalone：REDIS_PORT，默认 6379
    Addrs         []string      // sentinel/cluster：ADDRS 逗号分隔（host:port），必填
    MasterName    string        // sentinel：MASTER_NAME，必填
    Username      string        // USERNAME，默认空（Redis 6 ACL）
    Password      string        // PASSWORD，默认空
    DB            int           // DB，默认 0；cluster 必须为 0
    Prefix        string        // PREFIX，默认空
    PoolSize      int           // POOL_SIZE，默认 10
    DialTimeout   time.Duration // DIAL_TIMEOUT，默认 5s
    ReadTimeout   time.Duration // READ_TIMEOUT，默认 3s
    WriteTimeout  time.Duration // WRITE_TIMEOUT，默认 3s
    SlowThreshold time.Duration // SLOW_THRESHOLD，默认 50ms
}

func ConfigFromEnv(env *config.Env) Config // Debug 读 config.AppFromEnv(env).Debug

type Manager struct { /* 连接名 -> *Client、默认名 */ }

func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Manager, error)
func (m *Manager) Default() *Client              // 默认连接
func (m *Manager) Client(name string) (*Client, error) // 指定连接；name 为空取默认；未知名字返回错误
func (m *Manager) Names() []string               // 全部连接名，升序
func (m *Manager) DefaultName() string
func (m *Manager) Close() error                  // 关闭全部连接，幂等；多错误 errors.Join

type Client struct { /* 内部持有 goredis.UniversalClient、prefix、logger */ }

func (c *Client) Raw() goredis.UniversalClient // 原生客户端（standalone/sentinel 是 *goredis.Client，cluster 是 *goredis.ClusterClient）
func (c *Client) Key(name string) string       // 加本连接前缀的完整 key
func (c *Client) Ping(ctx context.Context) error
func (c *Client) Close() error
```

`Open` 行为：

- 校验：至少一个连接；连接名必须匹配 `[a-z0-9_]`（`ConfigFromEnv` 已把小写归一；手动构造 `Config` 不自动转小写、非法名直接报错）；`Default` 为空时仅当只有一个连接才自动取它，多个连接必须显式指定且在连接表中；每个连接 `Mode` ∈ `standalone|sentinel|cluster`；`standalone` 要求 `Host` 非空、`Port` 在 1..65535；`sentinel` 要求 `Addrs` 非空且每个是 `host:port`、`MasterName` 非空；`cluster` 要求 `Addrs` 非空且每个是 `host:port`、**生效 DB（含继承基配置）必须为 0**；`DB >= 0`、`PoolSize >= 0`、超时/慢阈值不能为负；非法时返回错误（带连接名/配置键，**不含密码**）。
- 按连接名升序创建全部连接：
  - `standalone`：`goredis.NewClient(&goredis.Options{Addr: JoinHostPort(Host, Port), ...})`
  - `sentinel`：`goredis.NewFailoverClient(&goredis.FailoverOptions{MasterName, SentinelAddrs: Addrs, ...})`
  - `cluster`：`goredis.NewClusterClient(&goredis.ClusterOptions{Addrs, ...})`
  - 均设置 `Username`/`Password`/`DB`（cluster 不传 DB）/`PoolSize`/`DialTimeout`/`ReadTimeout`/`WriteTimeout`。
- 每个连接注册日志 Hook（见下），并使用 `logger.With("component", "redis", "connection", name)`；`logger == nil` 用 `slog.Default()`。
- **不调用每个连接的 `Ping(ctx)`**：go-redis client 在首次实际命令时建立连接，不可达/认证失败在首次命令返回错误；`Client.Ping(ctx)` 保留供调用方显式健康检查。
- 全部配置合法并创建成功返回 `*Manager`。

`Client.Key` 前缀规则：`Prefix` 去首尾空白和末尾 `:`；前缀非空时 `Key("user:1")` → `<prefix>:user:1`，且始终叠加一层，不对入参做“是否已带前缀”的字符串判断（`Key("<prefix>:user:1")` → `<prefix>:<prefix>:user:1`）；前缀为空时原样返回。所有封装命令（含 `Lock`/`Eval`/`RunScript`/`Scan`）和 `GetJSON`/`SetJSON` 用 `Key` 或 `prefixedKeys`；`Raw()` 命令不加前缀。

`ErrNotFound` 是 `goredis.Nil` 的别名：`errors.Is(err, redis.ErrNotFound)` 判断不存在。

### 环境变量：单连接、多连接、模式

**单连接**（不设置 `REDIS_CONNECTIONS`）：只创建一个连接，名字固定为 `default`，不读取任何连接名环境变量；key 无连接前缀：

```dotenv
REDIS_MODE=standalone
REDIS_HOST=127.0.0.1
REDIS_PORT=6379
REDIS_USERNAME=
REDIS_PASSWORD=
REDIS_DB=0
REDIS_PREFIX=app
REDIS_POOL_SIZE=10
REDIS_DIAL_TIMEOUT=5s
REDIS_READ_TIMEOUT=3s
REDIS_WRITE_TIMEOUT=3s
REDIS_SLOW_THRESHOLD=50ms
```

切换集群/哨兵（standalone 读 `HOST/PORT`；cluster/sentinel 读 `ADDRS`）：

```dotenv
# cluster
REDIS_MODE=cluster
REDIS_ADDRS=10.0.0.1:6379,10.0.0.2:6379,10.0.0.3:6379

# sentinel
REDIS_MODE=sentinel
REDIS_ADDRS=10.0.0.1:26379,10.0.0.2:26379
REDIS_MASTER_NAME=mymaster
```

**多连接**：`REDIS_CONNECTIONS=cache,queue` 不是 Redis 服务端概念，也不是集群节点数，而是告诉 `redis.Open` “要创建哪几个命名 client”：这里创建 `cache`、`queue` 两个独立的 `*redis.Client`，存进 `Manager`，之后 `redisMgr.Client("cache")` / `Client("queue")` 取用。列表里有几个名字就创建几个 client；每个 client 自己可以是 standalone / sentinel / cluster。列表第一个就是默认连接（`redisMgr.Default()`）；不写 `REDIS_CONNECTIONS` 时只创建一个连接，名字固定为 `default`。没有 `REDIS_CONNECTION` 这个单独的环境变量。

每个命名连接用 `REDIS_<UPPER_NAME>_` 前缀覆盖；**不带前缀的 `REDIS_*` 是所有连接的基配置（默认值）**，命名连接没写的项自动继承基配置。

同一个 Redis 服务、cache 用 DB 1、queue 用 DB 2 的例子：

```dotenv
REDIS_CONNECTIONS=cache,queue

# 公共的 Redis 服务连接（所有命名连接继承）
REDIS_MODE=standalone
REDIS_HOST=127.0.0.1
REDIS_PORT=6379
REDIS_USERNAME=
REDIS_PASSWORD=pass

# cache / queue 各自只覆盖 DB；不同 DB 已经隔离，前缀可以省略
REDIS_CACHE_DB=1
REDIS_CACHE_PREFIX=cache   # 可选：需要额外 key 命名空间时再加

REDIS_QUEUE_DB=2
REDIS_QUEUE_PREFIX=queue   # 可选
```

最小配置只要：声明有哪些连接 + 公共 Redis 服务 + 每个连接不同的 DB：

```dotenv
REDIS_CONNECTIONS=cache,queue
REDIS_HOST=127.0.0.1
REDIS_PORT=6379
REDIS_CACHE_DB=1
REDIS_QUEUE_DB=2
```

（列表第一个 `cache` 就是默认连接 `redisMgr.Default()`；需要别的默认连接就调整列表顺序。）

写出来之后等价于两条连接：

| 连接名 | 主机/端口/密码 | DB | key 前缀 |
|---|---|---|---|
| `cache` | 127.0.0.1:6379 / pass | 1 | 空（设置了 `REDIS_CACHE_PREFIX` 才是 `cache:`） |
| `queue` | 127.0.0.1:6379 / pass | 2 | 空（设置了 `REDIS_QUEUE_PREFIX` 才是 `queue:`） |

`redis.Open` 会按名字创建两个独立的 go-redis client（各自固定自己的 DB；不是在一个 client 上切库，避免并发下 `SELECT` 互相影响）。

需要某个连接连不同集群时，只覆盖该连接的模式/地址即可：

```dotenv
REDIS_CACHE_MODE=cluster
REDIS_CACHE_ADDRS=10.0.0.1:6379,10.0.0.2:6379
# cluster 只有 DB 0；若基配置 REDIS_DB 非 0，必须显式覆盖 REDIS_CACHE_DB=0
# REDIS_CACHE_DB=0
```

规则：

- 连接名：逗号分隔、去空白、转小写；只允许 `[a-z0-9_]`；`config.Env.List` 丢弃空项（`a,,b` -> `a,b`，全空 -> 未设置走单连接 `default`）；重复名在 `Open` 返回错误；环境变量前缀为大写 `REDIS_<NAME>_`。
- 继承顺序：默认值 → 不带前缀的 `REDIS_*` 基配置 → 带前缀的 `REDIS_<NAME>_*`。同名后缀的值存在（包括空串）就覆盖基配置；没设置才继承。`REDIS_CONNECTIONS` 本身不带连接前缀。
- 只有 `REDIS_CONNECTIONS` 需要显式列出命名连接；`cache`/`queue` 连接本身不需要重复写 HOST/PORT/PASSWORD/超时等，继承默认 Redis 配置，只覆盖例如 `DB` 即可。
- 默认连接：`REDIS_CONNECTIONS` 的第一个名字；不设置 `REDIS_CONNECTIONS` 时只有 `default` 一个连接。
- 每个连接的后缀：`MODE HOST PORT ADDRS MASTER_NAME USERNAME PASSWORD DB PREFIX POOL_SIZE DIAL_TIMEOUT READ_TIMEOUT WRITE_TIMEOUT SLOW_THRESHOLD`。按生效的 `MODE` 只使用对应项：
  - standalone：`HOST`、`PORT`（默认 `127.0.0.1` / `6379`）；
  - sentinel：`ADDRS`、`MASTER_NAME`，`DB` 有效；
  - cluster：`ADDRS`，`DB` 必须 0；
  - 其余公共项 `USERNAME/PASSWORD/DB/PREFIX/POOL_SIZE/DIAL_TIMEOUT/READ_TIMEOUT/WRITE_TIMEOUT/SLOW_THRESHOLD` 都生效（默认见 `ConnectionConfig`）。
- sentinel 的 `ADDRS`/`MASTER_NAME`、cluster 的 `ADDRS` 缺失在 `Open` 返回错误（错误带连接名和配置键）；其它解析错误由 `config.Env` 记入 `env.Err()`。
- 默认值（单连接直接用这些 key；多连接中 unprefixed 是基配置，prefixed 覆盖）：

| 后缀 | 默认 | 说明 |
|---|---|---|
| `MODE` | `standalone` | `standalone` / `sentinel` / `cluster` |
| `HOST` | `127.0.0.1` | standalone 使用 |
| `PORT` | `6379` | standalone 使用 |
| `ADDRS` | 无，必填 | sentinel/cluster 的 host:port 列表，逗号分隔 |
| `MASTER_NAME` | 无，必填 | sentinel 使用 |
| `USERNAME` / `PASSWORD` | 空 | 不打印密码 |
| `DB` | `0` | cluster 必须为 0 |
| `PREFIX` | 空 | key 前缀 |
| `POOL_SIZE` | `10` | |
| `DIAL_TIMEOUT` | `5s` | |
| `READ_TIMEOUT` | `3s` | |
| `WRITE_TIMEOUT` | `3s` | |
| `SLOW_THRESHOLD` | `50ms` | 慢命令阈值 |

### 常用命令

所有方法第一个参数是 `ctx`，key 参数自动加前缀；不存在时返回 `ErrNotFound`（`HGet` 字段不存在同样返回 `ErrNotFound`）；唯一例外是 `TTL`：key 不存在返回 `(-2, nil)`、无过期返回 `(-1, nil)`（与 go-redis/Redis 一致）。`ZScore` 不存在返回 `(0,false,nil)`。cluster 下跨槽的多 key 命令由 go-redis/服务端返回错误，不自动拆槽。

**字符串**

```go
func (c *Client) Get(ctx context.Context, key string) (string, error)
func (c *Client) Set(ctx context.Context, key string, value any, ttl time.Duration) error // ttl <= 0 不过期
func (c *Client) SetNX(ctx context.Context, key string, value any, ttl time.Duration) (bool, error)
func (c *Client) GetDel(ctx context.Context, key string) (string, error)
func (c *Client) MGet(ctx context.Context, keys ...string) ([]any, error) // 按输入顺序；不存在为 nil；key 自动加前缀
func (c *Client) MSet(ctx context.Context, values map[string]any) error   // key 自动加前缀
func (c *Client) Delete(ctx context.Context, keys ...string) (int64, error)
func (c *Client) Exists(ctx context.Context, key string) (bool, error)
func (c *Client) Expire(ctx context.Context, key string, ttl time.Duration) (bool, error)
func (c *Client) Persist(ctx context.Context, key string) (bool, error) // 移除过期时间
func (c *Client) TTL(ctx context.Context, key string) (time.Duration, error) // 同 go-redis：不存在返回 -2、无过期返回 -1，均 err=nil（TTL 是 ErrNotFound 的明确例外）
func (c *Client) IncrBy(ctx context.Context, key string, delta int64) (int64, error)
func (c *Client) IncrByFloat(ctx context.Context, key string, delta float64) (float64, error)
```

**Hash**

```go
func (c *Client) HGet(ctx context.Context, key, field string) (string, error)
func (c *Client) HMGet(ctx context.Context, key string, fields ...string) ([]any, error) // 不存在为 nil
func (c *Client) HSet(ctx context.Context, key string, values map[string]any) error
func (c *Client) HGetAll(ctx context.Context, key string) (map[string]string, error)
func (c *Client) HDel(ctx context.Context, key string, fields ...string) (int64, error)
func (c *Client) HExists(ctx context.Context, key, field string) (bool, error)
func (c *Client) HIncrBy(ctx context.Context, key, field string, delta int64) (int64, error)
```

**Set**

```go
func (c *Client) SAdd(ctx context.Context, key string, members ...any) (int64, error)
func (c *Client) SRem(ctx context.Context, key string, members ...any) (int64, error)
func (c *Client) SMembers(ctx context.Context, key string) ([]string, error)
func (c *Client) SIsMember(ctx context.Context, key string, member any) (bool, error)
func (c *Client) SCard(ctx context.Context, key string) (int64, error)
```

**ZSet**

```go
func (c *Client) ZAdd(ctx context.Context, key string, members ...goredis.Z) (int64, error)
func (c *Client) ZRem(ctx context.Context, key string, members ...any) (int64, error)
func (c *Client) ZScore(ctx context.Context, key string, member any) (score float64, ok bool, err error) // 不存在 ok=false
func (c *Client) ZIncrBy(ctx context.Context, key string, delta float64, member any) (float64, error)
func (c *Client) ZRangeByScore(ctx context.Context, key, min, max string) ([]string, error) // min/max 支持 -inf/+inf/(1 等
func (c *Client) ZRangeByScoreWithScores(ctx context.Context, key, min, max string) ([]goredis.Z, error)
func (c *Client) ZCard(ctx context.Context, key string) (int64, error)
```

**List**

```go
func (c *Client) LPush(ctx context.Context, key string, values ...any) (int64, error)
func (c *Client) RPush(ctx context.Context, key string, values ...any) (int64, error)
func (c *Client) LPop(ctx context.Context, key string) (string, error)
func (c *Client) RPop(ctx context.Context, key string) (string, error)
func (c *Client) LLen(ctx context.Context, key string) (int64, error)
func (c *Client) LRange(ctx context.Context, key string, start, stop int64) ([]string, error)
func (c *Client) LIndex(ctx context.Context, key string, index int64) (string, error) // 不存在返回 ErrNotFound
func (c *Client) LTrim(ctx context.Context, key string, start, stop int64) error
```

**Scan（迭代器，禁止用 KEYS）**

```go
func (c *Client) Scan(ctx context.Context, match string, count int64) iter.Seq2[string, error]
```

- `match` 是相对本连接前缀的 pattern：`Scan(ctx, "user:*", 100)` 扫描 `<prefix>:user:*`；`match` 为空等价 `*`（扫描本前缀下全部 key）；`count <= 0` 用默认 `100`。`match` 始终叠加一次连接前缀，不做“已带前缀不重复”判断。
- 返回的 key **已去掉本连接前缀（只去除一层）**，可直接传给 `Get/Delete` 等封装方法；需要完整 key 时 `c.Key(k)`。
- 底层循环使用 `SCAN cursor MATCH ... COUNT ...`；调用方 `break` 提前结束迭代；Redis 错误通过 `err` 项返回后停止。cluster 模式下按 go-redis 的集群 Scan 语义遍历各节点。
- 不提供 `Keys` 包装（生产禁用）。

多 key 命令（`Delete`、`MGet`、`MSet`）在 cluster 模式下需 key 在同一 slot（或用 hash tag）；跨槽由 go-redis/服务端返回错误，不自动拆槽。

**泛型 JSON 助手**（包级函数；未命中返回 `ok=false, err=nil`）

```go
func GetJSON[T any](ctx context.Context, c *Client, key string) (T, bool, error)
func SetJSON[T any](ctx context.Context, c *Client, key string, value T, ttl time.Duration) error
```

- `SetJSON`：先 `json.Marshal`，序列化失败不写 Redis；写入用 `Set`（ttl <= 0 不过期）。
- `GetJSON`：未命中返回 `零值, false, nil`；JSON 解析失败返回 `零值, false, err`。
- 其他命令（Pub/Sub、Pipeline、事务、Stream、Geo 等）用 `Raw()`；需要前缀时自己 `rdb.Key(...)`。

### 原子操作与锁

Redis 的单条命令本身是原子的：`SetNX`、`GetDel`、`IncrBy`/`IncrByFloat`、`HIncrBy`、`SAdd`、`LPush/LPop/RPop`、ZSet 操作都已覆盖，不需要额外封装。多步操作需要原子性时提供两个入口：

**分布式锁 `Lock`**

```go
type Lock struct { /* 连接、加了前缀的 key、ttl、随机 token */ }

func (c *Client) Lock(key string, ttl time.Duration) (*Lock, error) // key 自动加前缀；ttl <= 0 默认 30s
func (l *Lock) Acquire(ctx context.Context) (bool, error) // SET key token NX PX ttl；拿到返回 true
func (l *Lock) Extend(ctx context.Context) (bool, error)  // Lua：token 匹配才 PEXPIRE
func (l *Lock) Release(ctx context.Context) (bool, error) // Lua：token 匹配才 DEL
```

- token 在 `Lock()` 创建时用 `crypto/rand` 生成，不可预测；`Release`/`Extend` 用 Lua 对比 token 后再操作，**非持有者/已过期返回 `(false, nil)`，不会误删别人的锁**；Redis 错误返回 error。
- `Acquire` = `SET key token NX PX ttl`，单命令原子抢锁；不提供等待/自旋（调用方可按需重试）；不提供 watchdog 自动续期，长任务由调用方定时 `Extend`。
- key 走本连接前缀；单 key 锁在 cluster 下同样可用。
- 典型用法：

```go
lock, err := rdb.Lock("report:daily", 30*time.Second)
if err != nil {
    return err
}
ok, err := lock.Acquire(ctx)
if err != nil {
    return err
}
if !ok {
    return nil // 别人持有
}
defer lock.Release(ctx)
```

**Lua 脚本 `Eval`**

```go
func (c *Client) Eval(ctx context.Context, script string, keys []string, args ...any) (any, error)
```

- 对 `keys` 逐个加本连接前缀后调用 go-redis `Eval`（脚本内用 `KEYS[1]`、`ARGV[1]`）。
- cluster 下脚本涉及的所有 key 必须在同一 slot（或使用 hash tag），否则服务端/客户端报错，不自动拆槽。
- 返回值为 Redis 原始结果（`int64`/`string`/`[]any`/nil 等，按 go-redis 规则），由调用方断言。
- 常用原子逻辑（compare-and-delete、token 校验、限流计数）都可在业务里用 `Eval` 实现；`Lock` 就是内置的 compare-and-delete/expire 脚本。

**脚本缓存 `Script`（EVALSHA 复用）**

```go
type Script struct { /* 脚本源码 + goredis.Script */ }

func NewScript(src string) *Script
func (c *Client) RunScript(ctx context.Context, script *Script, keys []string, args ...any) (any, error)
```

- `NewScript` 接收 Lua 源码，可包级复用（并发安全）；`RunScript` 对 `keys` 逐个加本连接前缀；
- 先尝试 `EVALSHA`，服务端没有缓存（`NOSCRIPT`）时自动用 `EVAL` 并缓存执行（go-redis `Script.Run` 语义），后续走 SHA；
- `script == nil` 或源码为空返回错误；脚本错误、Redis 错误原样返回；返回值同 `Eval` 由调用方断言；
- cluster 下同样要求 keys 同槽；需要自定义 SHA 生命周期时用 `Raw().ScriptLoad`/`EvalSha`。

**Lua 的边界**：`redis` 包只提供通用的 `Eval` / `Script` / `Lock` 和单命令原子操作。业务或某模块专用的脚本不塞进 redis 核心，由对应模块用它们实现：cache 的原子 `Pull`/`Increment`/批量删除、queue 的 reserve/ack/retry、限流器计数等放到 cache / queue / 业务自己的包里。

## 日志 Hook

- `Open` 给每个连接注册 go-redis `Hook`，**`Raw()` 发出的命令也会经过**；cluster/sentinel 同样生效。
- 使用传入的 `*slog.Logger` 派生 `logger.With("component", "redis", "connection", name)`；不另建日志输出。
- 记录规则：
  - 命令返回错误（`goredis.Nil` 除外）→ `error`；
  - 执行时间 ≥ `SlowThreshold` → `warn`；
  - `Config.Debug=false`（默认，来自 `APP_DEBUG`）：正常且不慢的命令不打日志；
  - `Config.Debug=true`：每条命令额外以 `debug` 级别记录（仍只带 `command`/`key`/`duration`，不记录 value、密码、完整参数）。
- 调试开关只有全局 `APP_DEBUG`（`Config.Debug`），不再有 `REDIS_DEBUG`；`SlowThreshold` 是慢命令阈值，不是调试开关。
- 字段：`component=redis`、`connection=<连接名>`、`command`、`duration`、`key`（能取到第一个 key 时）；错误带 `err`；**不记录 value、密码、完整参数**（调试模式也不放开）。
- Pipeline 按单条命令经 `ProcessPipelineHook` 记录，不单独打 pipeline 汇总日志。

## 文件布局

```text
redis/
├── config.go   // Config、ConnectionConfig、ConfigFromEnv、校验
├── manager.go  // Manager、Open、Default/Client/Names/Close
├── client.go   // Client、常用命令、Key 前缀、JSON 助手
├── lock.go     // Lock、Lua 原子脚本、Eval
├── hook.go     // go-redis Hook → slog
└── *_test.go
```

示例：`examples/redis/main.go`、`examples/redis/.env.example`。

## 边界与不做

- 支持 standalone / sentinel / cluster 三种模式；多命名连接通过 `Manager` 管理。
- 提供分布式锁（SET NX PX + Lua 校验 token）、`Eval`、`Script`；不做限流器、Pub/Sub、Stream 封装，需要时用 `Eval`/`Script`/`Raw()`。
- 不封装全部 go-redis 命令；覆盖常用字符串/Hash/Set/ZSet/List/Scan/JSON + `Lock`/`Eval`/`Script`，其余（Pub/Sub、Pipeline、事务、Stream、Geo、HyperLogLog 等）走 `Raw()`。
- 不把业务/模块专用 Lua 脚本放进 redis 包（cache/queue/限流器的脚本在各自模块里用 `Eval`/`Script` 实现）。
- 不包装 `KEYS`；遍历用 `Scan`。cluster 下不自动处理跨槽多 key 操作。
- 不做自动重试/熔断；重连交给 go-redis；`Open` 不 Ping，首次命令连接并暴露错误。
- 不把密码、value、完整命令参数写进错误或日志。
- 不做 key 自动清理/扫描；批量清理留给 cache 模块或业务。
- cluster 下不自动处理跨槽多 key 操作（由 go-redis/服务端报错）。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 配置读取（单连接） | 不设 `REDIS_CONNECTIONS`：读取 `REDIS_*` 与默认值；按 `REDIS_MODE` 使用对应项（standalone HOST/PORT；sentinel/cluster ADDRS/MasterName）；连接名固定为 `default` | `go test ./redis -run TestConfigSingle` |
| 配置读取（多连接继承） | `REDIS_CONNECTIONS=cache,queue` + 公共 `REDIS_HOST/PORT/PASSWORD` + `REDIS_CACHE_DB=1`/`REDIS_QUEUE_DB=2`：cache 继承公共主机密码、DB=1；queue 继承公共主机密码、DB=2；`REDIS_<NAME>_*` 显式值（含空串）覆盖基配置，未设置继承基配置；默认连接为列表第一个（cache）；空名/重复名/非法名报错 | `go test ./redis -run TestConfigMulti` |
| 模式校验 | 非法 Mode、standalone 空 Host/端口越界、sentinel/cluster 空 ADDRS 或非法 host:port、sentinel 空 MasterName、cluster DB!=0、负数 DB/PoolSize/超时 → 错误（含连接名/键，不含密码） | `go test ./redis -run TestConfigValidation` |
| 连接与管理器 | miniredis 下 standalone `Open` 不建立连接；`Default()`/`Client("")`/`Client("read")`、`Names()`、`DefaultName()`；未知名称错误；`Close()` 幂等、多错误合并 | `go test ./redis -run TestManager` |
| Open 惰性连接 | 服务不可达（如关闭的本地端口）时 `redis.Open` 成功返回 `*Manager`；`Open` 不建立连接（miniredis 连接数为 0）；首次命令返回连接错误（不含密码）；显式 `Client.Ping` 返回连接错误 | `go test ./redis -run '^TestOpenDoesNotConnect$'` |
| Sentinel / Cluster | 选项构造正确（Addr/MasterName/Username/Password/DB/Pool/超时）；真实 sentinel/cluster 集成测试环境变量开启，默认跳过 | `go test ./redis -run TestModes` |
| 前缀 | `Prefix="app"`/`"app:"` 归一为 `app:`；`Key("user:1")` = `app:user:1`；已带同名前缀的 key 仍叠加一层（`Key("app:user:1")` = `app:app:user:1`）；空前缀原样；`Raw()` 不加前缀；`Lock`/`Eval`/`RunScript`/`Scan` 与封装命令一致；每个命名连接用自己的前缀 | `go test ./redis -run TestPrefix` |
| 字符串命令 | Set/Get/SetNX/GetDel/MGet/MSet/Delete/Exists/Expire/Persist/TTL/IncrBy/IncrByFloat 正确；MGet 按序且缺失为 nil；未命中 `errors.Is(err, ErrNotFound)`；TTL 不存在返回 (-2,nil)、无过期返回 (-1,nil)；ttl<=0 不过期 | `go test ./redis -run TestStrings` |
| Hash / Set / ZSet / List | HGet/HMGet/HSet/HGetAll/HDel/HExists/HIncrBy；SAdd/SRem/SMembers/SIsMember/SCard；ZAdd/ZRem/ZScore/ZIncrBy/ZRangeByScore/ZRangeByScoreWithScores/ZCard；LPush/RPush/LPop/RPop/LLen/LRange/LIndex/LTrim 正确；key 带前缀 | `go test ./redis -run TestCollections` |
| Scan | `Scan(ctx, "user:*", 100)` 只返回该前缀下的 key 且已去前缀，可直接传给 Delete/Get；空 match 扫描全部；提前 break 正常结束；错误经 err 返回；不用 KEYS | `go test ./redis -run TestScan` |
| JSON 助手 | `SetJSON`/`GetJSON[T]` 往返正确；未命中 `ok=false, err=nil`；不可序列化值不写入；坏 JSON 返回错误；ttl 生效 | `go test ./redis -run TestJSON` |
| 分布式锁 | 两个 Lock 实例抢同一 key 互斥；非持有者 Release/Extend 返回 false 不删/不续期；持有者 Extend 后过期时间延长；过期后旧持有者 Release 返回 false；key 带前缀；失败路径返回 error | `go test ./redis -run TestLock` |
| Eval | 脚本能用 KEYS（自动加前缀）和 ARGV；返回原始结果正确；脚本错误返回 error；键同槽约束在 cluster 集成测试中验证（默认跳过） | `go test ./redis -run TestEval` |
| Script | `RunScript` 首次执行（EVALSHA 无缓存回退 EVAL）并返回正确结果，后续复用脚本缓存；keys 自动加前缀；nil/空脚本报错；脚本错误返回 error；并发复用安全 | `go test ./redis -run TestScript` |
| 日志 Hook | 错误与慢命令进入传入 slog：`component=redis`、`connection`、`command`、`duration`、`key`（有则带）、`err`；默认普通命令不打日志；`APP_DEBUG=true` 时每条命令以 debug 记录且仍不带 value/密码/完整参数；`Raw()` 命令也经过 Hook | `go test ./redis -run TestHook` |
| 并发/竞态 | 并发 Get/Set/JSON 在 `go test -race ./redis` 下无竞态 | `go test -race ./redis` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 客户端库 | `github.com/redis/go-redis/v9`（内部 `goredis.UniversalClient`） |
| 模式 | standalone（HOST/PORT）、sentinel（ADDRS + MASTER_NAME）、cluster（ADDRS，DB=0） |
| 多连接 | `REDIS_CONNECTIONS=a,b` 声明要初始化的命名 client 列表（非集群概念；列表长度 = client 实例数）；公共 `REDIS_*` 基配置 + `REDIS_<NAME>_*` 覆盖；同服务不同 DB 就是两个命名连接各覆盖 `DB`；`Open` 返回 `*Manager`，`Default`/`Client(name)` 取连接；`Open` 校验配置并创建全部 client，不 Ping；首次命令连接失败返回错误，配置错误关闭已建资源 |
| 单连接 key | 统一连接参数名；standalone `REDIS_MODE/HOST/PORT`，sentinel/cluster 用 `ADDRS`/`MASTER_NAME`；其余 `USERNAME/PASSWORD/DB/PREFIX/POOL_SIZE/时间超时/SLOW_THRESHOLD` |
| 连接选择给 cache/queue | 驱动接收 `*redis.Client`；main 用 `redisMgr.Client("cache")`/`Client("queue")` 注入；命名连接未写的配置自动合并默认 Redis 配置（最小情况只配 `REDIS_CONNECTIONS` + 各自 `DB`）；cluster 靠不同 PREFIX 或不同集群区分（DB 仅 0） |
| key 前缀 | 自动加在封装命令（含 `Lock`/`Eval`/`Script`/`Scan`）和 JSON 助手上，始终叠加一层、不做已带前缀判断；`Raw()` 不加；`Prefix` 末尾冒号归一 |
| 不存在 | `ErrNotFound`（`goredis.Nil` 别名）；JSON 助手用 `ok=false` |
| 日志 | go-redis Hook → 传入 slog，`component=redis`、`connection`；默认只记错误和慢命令；`APP_DEBUG=true`（`Config.Debug`）额外逐条 debug 记录命令（仍不记 value/密码/完整参数）；`SlowThreshold` 是阈值不是调试开关 |
| 调试开关 | 只有全局 `APP_DEBUG`；`redis.Config.Debug` 由 `config.AppFromEnv(env).Debug` 读取；无 `REDIS_DEBUG` |
| 命令覆盖 | 字符串/Hash/Set/ZSet/List + Scan + JSON 常用方法 + `Lock`/`Eval`/`Script`；其余用 `Raw()`；不包装 KEYS |
| JSON | `encoding/json`；包级泛型函数；ttl <= 0 不过期 |
| 原子操作 | 单命令本身原子（SetNX/IncrBy/HIncrBy/GetDel/List/ZSet）；多步提供 `Lock`（SET NX PX + Lua 校验 token 的 Extend/Release，无等待/无 watchdog，ttl<=0 默认 30s）+ `Eval`（keys 自动加前缀）+ `Script`（EVALSHA 缓存复用） |
| Lua 边界 | 只提供通用 `Eval`/`Script`/`Lock`；cache/queue/限流器等专用脚本放到各自模块或业务里，不塞进 redis 包 |
| 不做 | 限流器、Pub/Sub、Stream、Pipeline 封装、自动重试、跨槽多 key 处理 |
