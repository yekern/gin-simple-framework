# cache 设计（Store 驱动 + 泛型助手）

> 状态：已实现｜日期：2026-12-24
> 模块装配：`app` 仅在 `Options.Modules.Cache = true` 时读取 `CACHE_*` 并装配 `App.Cache`（默认 `CACHE_DRIVER=memory`）；未启用时 `App.Cache` 为 nil 且不读取/校验 `CACHE_*`。`database` 驱动要求同时启用 `Modules.Database`，`redis` 驱动要求同时启用 `Modules.Redis`（不隐式启用）。详见 [app.md](app.md)「显式模块装配（Options.Modules）」
> 实现：内置 `memory` / `redis` / `file` / `database` 驱动；`database` 驱动复用 `database.Manager` 命名连接、单表 `cache_entries`、`key_hash` 主键 + `token` 乐观并发、`cache.CreateTable`/`DropTable` 迁移辅助
> 用法示例：`examples/cache/main.go`、`examples/cache/.env.example`
> 关联文档：[redis.md](redis.md)（Redis 连接管理器）、[database.md](database.md)（数据库连接管理器）
> 包路径：`github.com/yekern/gin-simple-framework/cache`

## 一句话

缓存 = 小 `Store` 驱动接口（按 key 读写字节 + 原子计数/取出/按前缀清理）+ 驱动注册表（`cache.RegisterDriver("名字", 工厂)`，内置 `memory` / `redis` / `file` / `database` 也通过同一注册表登记）+ 具体 `Cache`（统一 key 前缀、JSON 编解码、Remember 并发合并、日志）+ 包级泛型函数 `Get[T]` / `Put[T]` / `PutForever[T]` / `Pull[T]` / `Remember[T]` / `RememberForever[T]`。新增驱动 = 实现 `Store` + `RegisterDriver`，不用改 cache 包；`CACHE_DRIVER` 写驱动名即可选中。内置 Store：`MemoryStore`（进程内）、`RedisStore`（复用 `redis.Manager` 的命名连接，如 `cache` 连接的 DB 1）、`FileStore`（单机目录持久化）、`DatabaseStore`（复用 `database.Manager` 的命名连接，单表持久化，需先迁移）。

## 怎么用

```go
env := config.NewEnv(".env")
cacheCfg := cache.ConfigFromEnv(env)
logCfg := logging.ConfigFromEnv(env)

// 只有对应驱动才需要读 Redis / 数据库配置（memory / file 都不需要）
var redisCfg redis.Config
var dbCfg database.Config
if cacheCfg.Driver == "redis" {
    redisCfg = redis.ConfigFromEnv(env)
}
if cacheCfg.Driver == "database" {
    dbCfg = database.ConfigFromEnv(env)
}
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

// driver=redis 时创建 Redis 连接管理器；driver=memory / file / database 不需要
var redisMgr *redis.Manager
if cacheCfg.Driver == "redis" {
    redisMgr, err = redis.Open(ctx, redisCfg, logger)
    if err != nil {
        return err
    }
    defer redisMgr.Close()
}

// driver=database 时创建数据库连接管理器（表需先通过 cache.CreateTable 迁移）
var dbMgr *database.Manager
if cacheCfg.Driver == "database" {
    dbMgr, err = database.Open(ctx, dbCfg, logger)
    if err != nil {
        return err
    }
    defer dbMgr.Close()
}

c, err := cache.Open(cacheCfg, cache.Dependencies{
    Env:    env,
    Redis:  redisMgr,
    DB:     dbMgr,
    Logger: logger,
}) // 按 CACHE_DRIVER 查注册表选 Store，套上 CACHE_PREFIX
if err != nil {
    return err
}

// 泛型读写：Go 方法不能带类型参数，所以是包级函数
err = cache.Put(ctx, c, "user:1", User{ID: 1, Name: "tom"}, 10*time.Minute)
user, ok, err := cache.Get[User](ctx, c, "user:1")

// Remember：未命中调用 loader 并回填；同一 Cache 实例内并发同 key 只执行一次 loader
user, err = cache.Remember(ctx, c, "user:2", time.Minute, func(ctx context.Context) (User, error) {
    return loadUser(ctx, 2)
})

// 原子取出并删除
user, ok, err = cache.Pull[User](ctx, c, "user:2")

// 原子计数（新建 key 时设置 TTL；已有 key 保持原 TTL）
n, err := c.Increment(ctx, "hits", 1, time.Hour)

// 清除本缓存前缀下的全部 key（CACHE_PREFIX 为空时拒绝）
err = c.ClearPrefix(ctx)
```

自定义 Store 或测试时：

```go
mem := cache.NewMemory()
c := cache.New(mem, "cache", logger) // prefix "cache" 归一为 "cache:"
```

## 配置

> `CACHE_DRIVER` 保持驱动选择语义；`app` 在 `Options.Modules.Cache = true` 时装配 `*cache.Cache`（默认 memory）。选 `database` 但未启用 `Modules.Database`、选 `redis` 但未启用 `Modules.Redis` → 启动报错（不隐式启用）。

```go
type Config struct {
    Driver          string // memory | redis | file | database，对应 CACHE_DRIVER；默认 memory
    Prefix          string // 对应 CACHE_PREFIX；未设置时取 APP_NAME（也为空则 "app"）；显式空串表示不加前缀
    RedisConnection string // 对应 CACHE_REDIS_CONNECTION；driver=redis 时取哪个 Redis 命名连接；未设置或空串时使用 redis.Manager 默认连接
    FilePath        string // 对应 CACHE_FILE_PATH；driver=file 时的缓存目录；默认 storage/cache
    DBConnection    string // 对应 CACHE_DB_CONNECTION；driver=database 时取哪个 database 命名连接；未设置或空串时使用 database.Manager 默认连接
    DBTable         string // 对应 CACHE_DB_TABLE；driver=database 时的表名；默认 cache_entries
}

func ConfigFromEnv(env *config.Env) Config
```

| 配置键 | 默认 | 说明 |
|---|---|---|
| `CACHE_DRIVER` | `memory` | 驱动名（大小写不敏感，`ConfigFromEnv` 归一为小写）：内置 `memory` / `redis` / `file` / `database`，或通过 `RegisterDriver` 注册的自定义驱动名 |
| `CACHE_PREFIX` | 未设置时取 `APP_NAME`（也为空则 `app`） | Cache 自己的 key 前缀；默认复用应用名，多个应用共用同一个 Redis DB 时自然隔离；显式设置可覆盖（设为空串表示不加前缀，此时 `ClearPrefix` 拒绝执行） |
| `CACHE_REDIS_CONNECTION` | 未设置或空串时取 `redis.Manager` 默认连接 | 仅 `driver=redis` 使用；从 `redis.Manager.Client(name)` 取连接，显式非空名称按名称解析（例如 `cache` 用的是 DB 1 的命名连接） |
| `CACHE_FILE_PATH` | `storage/cache` | 仅 `driver=file` 使用；文件缓存根目录，不存在时自动创建 |
| `CACHE_DB_CONNECTION` | 未设置或空串时取 `database.Manager` 默认连接 | 仅 `driver=database` 使用；从 `database.Manager.DB(name)` 取连接，显式非空名称按名称解析 |
| `CACHE_DB_TABLE` | `cache_entries` | 仅 `driver=database` 使用；缓存表名（只允许字母/数字/下划线且以字母或下划线开头），非法名称在 `Open` 报错 |

说明：

- `CACHE_DRIVER=memory`、`CACHE_DRIVER=file` 或 `CACHE_DRIVER=database` 不需要 Redis 配置；`file` 驱动由 `Open` 调 `NewFile(FilePath)`，目录创建失败返回错误。
- `CACHE_DRIVER=database` 需要 `Dependencies.DB`（`database.Manager`），按 `CACHE_DB_CONNECTION` 取 `*gorm.DB` 构造 `DatabaseStore`；Manager 为空/连接不存在时 `Open` 返回错误；表需提前用 `cache.CreateTable` 迁移（见下方「DatabaseStore」）。
- `APP_NAME` 默认前缀：未显式设置 `CACHE_PREFIX` 时，`ConfigFromEnv` 读取 `APP_NAME`（如 `APP_NAME=gin-simple-framework` → 前缀 `gin-simple-framework:`）；`APP_NAME` 也未设置或为空时回退 `app`。建议 `APP_NAME` 使用小写字母、数字、`-`/`_`。
- `CACHE_DRIVER=redis` 需要传 `redis.Manager`，按 `CACHE_REDIS_CONNECTION` 取 `*redis.Client` 构造 `RedisStore`；连接不存在/Manager 为空时 `Open` 返回错误。
- `CACHE_DRIVER=mongo` 这类自定义名字：在 `Open` 前调用 `cache.RegisterDriver("mongo", 工厂)`，`Open` 查注册表调用工厂；未注册返回错误（错误列出驱动名）；内置名字 `memory/redis/file/database` 已被占用，重复注册返回错误。
- 前缀叠加：Cache 先把 `CACHE_PREFIX` 加到业务 key 上（`user:1` → `cache:user:1`），再交给 Store；`RedisStore` 通过 `*redis.Client` 调用命令，若该 Redis 命名连接自己也配了 `REDIS_<NAME>_PREFIX`，Redis 客户端会再叠加一层（最终 `redis前缀:cache:user:1`）。默认 Redis 连接前缀为空，一般不会叠加；不想叠加就把对应 Redis 连接的 `PREFIX` 留空。

## 类型与 API

### Cache 与 Store

```go
type Store interface {
    Get(ctx context.Context, key string) (value []byte, ok bool, err error)
    Put(ctx context.Context, key string, value []byte, ttl time.Duration) error
    Delete(ctx context.Context, key string) error
    Pull(ctx context.Context, key string) (value []byte, ok bool, err error) // 原子取出并删除
    Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) // 原子加减
    ClearPrefix(ctx context.Context, prefix string) error // 删除以 prefix 开头的全部 key
}

type Cache struct { /* store、prefix、logger、singleflight */ }

func New(store Store, prefix string, logger *slog.Logger) *Cache // 显式注入 Store / 测试用；logger 可 nil
func Open(cfg Config, deps Dependencies) (*Cache, error) // 按 CACHE_DRIVER 查注册表选 Store（与 queue.Open 的 Dependencies 风格一致）

var (
    ErrEmptyPrefix    = errors.New("cache: prefix is empty")
    ErrInvalidCounter = errors.New("cache: counter value is not an integer")
    ErrValueTooLarge  = errors.New("cache: value too large") // DatabaseStore 的 payload 超过 65535 字节
)

type Dependencies struct {
    Env    *config.Env       // 自定义驱动可从中读取自己的配置键；可为 nil
    Redis  *redis.Manager    // 可选依赖：redis 驱动使用
    DB     *database.Manager // 可选依赖：database 驱动使用
    Logger *slog.Logger      // 已注入的 logger
}
type DriverContext struct {
    Dependencies
    Config Config // 当前 cache 配置（Driver/Prefix/RedisConnection/FilePath/DBConnection/DBTable）
}
type DriverFactory func(ctx DriverContext) (Store, error)

// 注册/扩展驱动：名字按小写匹配，只允许 [a-z0-9_]；空名/非法字符/重复注册（含内置名）返回 error；并发安全
func RegisterDriver(name string, factory DriverFactory) error

func (c *Cache) Has(ctx context.Context, key string) (bool, error)
func (c *Cache) Forget(ctx context.Context, key string) error
func (c *Cache) Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error)
func (c *Cache) ClearPrefix(ctx context.Context) error

func Get[T any](ctx context.Context, c *Cache, key string) (T, bool, error)
func Put[T any](ctx context.Context, c *Cache, key string, value T, ttl time.Duration) error
func PutForever[T any](ctx context.Context, c *Cache, key string, value T) error // Put(..., 0) 的别名
func Pull[T any](ctx context.Context, c *Cache, key string) (T, bool, error)
func Remember[T any](ctx context.Context, c *Cache, key string, ttl time.Duration, loader func(context.Context) (T, error)) (T, error)
func RememberForever[T any](ctx context.Context, c *Cache, key string, loader func(context.Context) (T, error)) (T, error) // Remember(..., 0, loader) 的别名
```

### 内置 Store

```go
type MemoryStore struct { /* 进程内 map + 锁 */ }
func NewMemory() *MemoryStore // 实现 Store

type RedisStore struct { /* 包装 *redis.Client */ }
func NewRedis(client *redis.Client) *RedisStore // 实现 Store；client 为空时方法返回错误

type FileStore struct { /* 目录 + 进程内锁 + 全局文件锁 */ }
func NewFile(dir string) (*FileStore, error) // 创建目录（不存在时），实现 Store

type DatabaseStore struct { /* 包装 *gorm.DB + 表名 */ }
func NewDatabase(db *gorm.DB, table string) *DatabaseStore // 实现 Store；空表名 = cache_entries
func CreateTable(ctx context.Context, s *database.Schema, table string) error // 迁移辅助：建表与索引
func DropTable(ctx context.Context, s *database.Schema, table string) error   // 迁移辅助：删表
```

### 驱动 / 适配器约定

缓存的“驱动”就是 `Store` 接口 + 驱动注册表：**实现 `Store` 后注册一个名字，`CACHE_DRIVER=名字` 就会调用你的工厂**；`Cache` 本身不关心底层是内存、Redis、文件还是第三方库（bigcache、memcache 等）。这和 Laravel 的 `Cache::extend('mongo', fn)` 思路一致，但只剩“注册名 → 工厂 → Store”一层，没有 Facade/容器。

新增一个第三方缓存驱动的完整步骤：

```go
// 1. 实现 cache.Store（六个方法转发到底层库）
type MongoStore struct { /* 第三方客户端 */ }

var _ cache.Store = (*MongoStore)(nil)

func (s *MongoStore) Get(ctx context.Context, key string) ([]byte, bool, error) { /* ... */ }
func (s *MongoStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error { /* ... */ }
func (s *MongoStore) Delete(ctx context.Context, key string) error { /* ... */ }
func (s *MongoStore) Pull(ctx context.Context, key string) ([]byte, bool, error) { /* 原子取出并删除 */ }
func (s *MongoStore) Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) { /* 原子加减 */ }
func (s *MongoStore) ClearPrefix(ctx context.Context, prefix string) error { /* 删除 prefix 开头的 key */ }

// 2. 注册驱动（放在驱动包的 init() 或 main 里均可）
func init() {
    err := cache.RegisterDriver("mongo", func(dc cache.DriverContext) (cache.Store, error) {
        uri := ""
        if dc.Env != nil { // DriverContext.Env 可能为 nil，读取前判空
            uri = dc.Env.String("CACHE_MONGO_URI", "") // 自定义驱动自己的配置键
        }
        return NewMongoStore(uri) // 返回实现 Store 的实例
    })
    if err != nil {
        panic(err)
    }
}
```

```dotenv
# 3. 配置里写驱动名即可，cache.Open 不需要改
CACHE_DRIVER=mongo
```

```go
// 4. 业务照旧
c, err := cache.Open(cacheCfg, cache.Dependencies{
    Env:    env,
    Redis:  redisMgr,
    Logger: logger,
}) // 查注册表找到 mongo 工厂
cache.Put(ctx, c, "user:1", User{...}, time.Minute)
```

约定：

- 内置 `memory` / `redis` / `file` / `database` 也在同一注册表里登记（包初始化时注册），`Open` 不写死 `switch`；工厂返回错误、未注册驱动、重复注册都返回明确错误。
- `RegisterDriver` 名字按小写匹配，只允许 `[a-z0-9_]`；空名/重复名（包括覆盖内置名）返回 error；注册表并发安全。
- 工厂在每次 `Open` 时调用一次；`DriverContext` 嵌入 `Dependencies`（`Env`/`Redis`/`DB`/`Logger`）并带 `Config`；`Env` 供自定义驱动读自己的配置键（如 `CACHE_MONGO_URI`）；**`Env` 可能为 nil**，自定义驱动读取前判空（内置驱动不依赖它）；示例工厂为 `if dc.Env != nil { uri = dc.Env.String(...) }`。
- 不想走配置名时，也可以直接 `cache.New(&MongoStore{...}, "app", logger)` 显式注入同一个 Store 实现。
- `Store` 收到的是 `Cache` 已经加过前缀的完整 key；适配器不要再加一层前缀。
- `Pull`、`Increment` 必须原子（锁、Lua、事务等由适配器负责）；实现不了就返回错误，不能悄悄退化成非原子。
- 所有方法返回的 error 原样返回给调用方；`ClearPrefix` 只删 `prefix` 开头的 key，前缀为空时由 `Cache` 提前拒绝。
- 不做 Laravel 式 `Manager`（`cache.driver['x']` 那种多实例按名查找的全局句柄）和 Facade/容器：一个 `cache.Open` 返回当前 `CACHE_DRIVER` 对应的 `*Cache`；同进程要多个驱动就 `Open`/`New` 多次，显式持有各自的 `*Cache`。
- Go 版对应关系：`Store` 接口 ≈ Laravel 的 cache store 契约；`RegisterDriver` ≈ `Cache::extend`；`MemoryStore`/`RedisStore`/`FileStore` ≈ 各 driver；`Cache` ≈ 统一包装（序列化、前缀、Remember、日志）。工厂在 `Open` 时按配置名解析，不靠容器。

## 行为规则

### 通用语义

- **key 前缀**：`Cache` 对**前缀**做规整（去首尾空白、内部空白转 `-`、去掉末尾 `:`；非空时拼 `prefix + ":" + key`；空前缀不加）；业务 key 原样拼接，不裁剪/改写。`Store` 收到的是已经加过 Cache 前缀的完整 key。`CACHE_PREFIX` 未设置时默认取 `APP_NAME`（也为空则 `app`），多应用共用同一个 Redis DB/数据库缓存表时不会串 key；显式 `CACHE_PREFIX` 可覆盖，设成空串可关闭前缀（此时 `ClearPrefix` 返回 `ErrEmptyPrefix`）。
- **TTL**：`ttl <= 0` 表示不过期。过期判断：当前时间 `>= expiresAt` 即视为不存在（`ok=false`）。`PutForever[T]` / `RememberForever[T]` 只是调用 `Put(..., 0)` / `Remember(..., 0, loader)` 的别名，没有额外语义。
- **序列化**：`Put`/`Get`/`Pull`/`Remember` 使用 `encoding/json`；`Put` 序列化失败不写 Store 并返回错误；`Get`/`Pull` 反序列化失败返回 `零值, false, err`；`Increment` 操作十进制 ASCII 整数字符串（`"42"`，内置 Store 统一存字符串），已有值不是十进制 `int64` 时返回 `ErrInvalidCounter`。
- **错误**：Store 错误、编解码错误、加载函数错误都返回给调用方；Cache 同时用注入的 logger 记录 error（`component=cache`、`op`、`key`、`err`，不记录 value）；`logger == nil` 用 `slog.Default()`。
- **Has**：调用 `Store.Get`，命中返回 true（不反序列化）。
- **Forget**：调用 `Store.Delete`；key 不存在不报错。
- **ClearPrefix**：只清除当前 Cache 前缀下的 key；**Cache 前缀为空时返回 `ErrEmptyPrefix`，不执行任何删除**（防止清空整个内存/Redis 库）；不提供 FlushAll。
- **Pull**：原子读取并删除（由 Store 的 `Pull` 保证）；未命中 `ok=false`；Redis 用 Lua 保证原子；Memory 用锁保证原子。
- **Increment**：原子加减；key 不存在时从 0 开始并（若 `ttl > 0`）设置 TTL；key 已存在时保持原 TTL（不重置）；store 中值不是整数返回错误。
- **Remember**：
  1. 先 `Get[T]`；命中直接返回，不调用 loader。`RememberForever` 与之相同，只是 TTL 固定为 0（不过期）。
  2. 未命中：同一 `Cache` 实例内对同一完整 key 用 `singleflight` 合并并发请求，只调用一次 loader；其他并发请求等待同一结果。`singleflight` 按结果类型 `T` 隔离：同一 key 上不同类型并发时各自执行各自的 loader 并返回自身类型结果（底层存储键仍相同），不会把一种类型的结果交给另一种类型。
  3. loader 成功：序列化并 `Put` 缓存（`ttl <= 0` 按不过期）；返回结果；loader 返回 error：不写缓存，所有等待者得到同一 error；loader panic：被 recover 转成 error（记日志），不污染 singleflight 状态，下次调用可重试。
  4. 读写缓存本身的错误也返回（不静默当 miss）；跨进程不合并 loader，只有单实例内合并。
- 请求结束后不要持有 `Cache` 以外的请求级对象；Cache 本身并发安全。

### MemoryStore

- 进程内 `map[string]entry{data []byte, expiresAt time.Time}` + `sync.Mutex`；所有方法并发安全。
- `Put`/`Get` 复制字节，调用方修改入参/返回值不影响存储内容；TTL 惰性过期（访问时检查并删除），不启后台 goroutine、无 `Close`。
- `Increment`/`Pull`/`ClearPrefix` 在锁内完成，保证原子/一致。
- 数据不跨进程、不持久化，进程退出即丢失；仅用于单实例开发/测试/降级。

### RedisStore

- `NewRedis(client *redis.Client)` 复用 `redis.Manager` 的命名连接（如 `cache` 连接，DB 1）；自己不建连接、不读 Redis 环境变量。
- `Get`：`client.Get`，`errors.Is(err, redis.ErrNotFound)` → `ok=false, nil`；其他错误返回。
- `Put`：`client.Set(ctx, key, value, ttl)`；`Delete`：`client.Delete(ctx, key)`。
- `Pull`：用 Lua（`GET` + `DEL`，或 `GETDEL`）保证原子，返回 value/ok；Lua 经 `client.Eval`，key 由 redis 客户端自动加它自己的前缀。
- `Increment`：Lua 原子执行 `INCRBY`，仅当 key 之前不存在且 `ttl > 0` 时 `PEXPIRE`，返回新值；`ttl <= 0` 新建也无过期；已有 key 的 TTL 不变。
- `ClearPrefix`：调用 `client.Scan(ctx, escapeGlob(prefix)+"*", 500)` 分页遍历；`SCAN MATCH` 前缀中的 Redis glob 元字符（`\`、`*`、`?`、`[`、`]`）逐个反斜杠转义，避免前缀被当作通配模式；**cluster 下不可对跨槽 key 做一次多 key `DEL`**：逐个 key `Delete`（或按 slot 分组后在各自 slot 内批量），保证不产生 `CROSSSLOT`；不使用 `KEYS`；出错即停并返回；只删匹配前缀的 key。
- 所有 `*redis.Client` 命令都经过 Redis 的日志 Hook（`component=redis`、`connection=<名字>`）；Cache 层错误另记 `component=cache`（带 `op`/`key`）。Redis 连接由 `redis.Manager.Close()` 关闭，Cache 不负责关闭连接。

### FileStore

定位：**单机、低频写入、需要进程重启后仍保留**的缓存；不需要 Redis/外部服务，但吞吐和并发远低于内存/Redis，不适合高频写、大 value 或多机共享。

- 存储布局：每个 key 一个文件，放在 `CACHE_FILE_PATH`（默认 `storage/cache`，目录自动创建）。文件名是完整 key（含 Cache 前缀）的 SHA-256 hex，避免 key 里的 `/`、`..`、特殊字符造成路径问题；文件头保存原始 key 和过期时间（0 表示不过期），后面是原始 value 字节；文件权限 `0600`。
- 原子写：写入同目录临时文件后 `os.Rename` 覆盖目标文件；并发读者只会看到旧的完整文件或新的完整文件，不会读到半写内容；`Get` 命中时无锁读。
- 并发/多进程：Store 内有进程内互斥锁；所有写/删除/Pull/Increment/ClearPrefix 以及过期删除都持有 `<root>/.lock` 全局文件锁（`github.com/gofrs/flock`），保证同一目录下多个 goroutine/多个进程的原子操作不丢更新；锁等待跟随 `ctx`，取消时返回错误。锁是全局的（不是每 key 一把），写操作串行；只支持本机磁盘，不支持 NFS/SMB 等网络共享盘。
- TTL：过期条目在 `Get`/`Pull` 时惰性处理：发现过期后加锁重新确认再删除，返回 `ok=false`；不启动后台清理协程。未被访问的过期文件会留在磁盘，需要 `ClearPrefix` 或手动清理。
- `Pull`：锁内读取，存在且未过期则删除文件并返回 value；不存在/已过期返回 `ok=false`。
- `Increment`：锁内读-改-写，值以十进制整数字符串保存；新建时若 `ttl > 0` 则设置过期时间，已有 key 保持原 TTL；值不是整数或 `int64` 溢出返回错误。
- `ClearPrefix`：锁内遍历目录内本 Store 写的缓存文件，读取文件头里的 key，删除以 `prefix` 开头的条目；忽略 `.lock`、临时文件和其它无关文件；扫描是 O(文件数)，只适合文件数量不大的场景。
- 损坏文件（头部/格式非法、随机读失败）返回错误；文件不存在视为 miss（`ok=false`）。
- 当前目录/路径不可写、磁盘满、锁获取失败等 IO 错误原样返回给调用方。

### DatabaseStore

定位：复用应用已有的 SQL 数据库（MySQL / PostgreSQL / SQLite）持久化缓存，不需要 Redis 或本地文件目录；适合已有数据库、无 Redis、需要多实例共享缓存的场景。每次缓存操作都访问数据库，吞吐低于 memory/redis，不适合极高频热数据。

- 配置与依赖：`CACHE_DRIVER=database`；从 `Dependencies.DB`（`database.Manager`）按 `CACHE_DB_CONNECTION`（未设置或空串时取管理器默认连接）取 `*gorm.DB`；Manager 为 nil 或连接不存在时 `Open` 返回错误；连接的创建/关闭由应用负责，Store 不关闭连接。
- 只当 SQL 执行器用（`*gorm.DB` 的 `Exec`/`Query`），不定义 gorm model、不反射表结构；SQL 按方言（mysql / postgres / sqlite）生成；方言识别（`database.DialectorName`/`ParseDialect`）、标识符引用与占位符重写复用 `database.Dialect`（`QuoteIdentifier`/`RebindPlaceholders`；upsert 子句仍按方言分支保留在本模块）；不支持的方言返回错误（与 `queue.DatabaseDriver` 一致）。
- 表名 `CACHE_DB_TABLE`（默认 `cache_entries`），只允许 `[A-Za-z_][A-Za-z0-9_]*`，否则 `Open` 报错（防 SQL 注入/非法标识符）。表结构：

  | 列 | 类型（schema 抽象） | 说明 |
  |---|---|---|
  | `key_hash` | String(64), Primary | 完整 key 的 SHA-256 小写 hex；所有单 key 查询/更新都按此列，避免 MySQL 默认大小写不敏感 collation 导致 `Foo`/`foo` 冲突 |
  | `cache_key` | String(255), NotNull, Index | 原始完整 key（含 Cache 前缀）；供 `ClearPrefix` 候选扫描，再做大小写敏感过滤 |
  | `payload` | Binary, NotNull | 序列化后的 value 字节；计数器存十进制 ASCII 整数字符串；上限 65535 字节（MySQL `BLOB` 限制） |
  | `expires_at` | BigInteger, Nullable, Index | 过期时间（Unix 毫秒）；NULL 表示不过期 |
  | `token` | String(32), NotNull | 行版本：每次写入生成新的 32 位 hex 随机串，供 `Pull`/`Increment` 条件更新 |

- key 长度：完整 key（含前缀）按 UTF-8 字符数 ≤ 255；超长在所有操作前返回错误（避免不同方言对 varchar 长度/截断行为不一致）。所有 key 等值比较走 `key_hash`（大小写敏感、与方言 collation 无关）；`cache_key` 只存原始值用于前缀清理。
- payload 上限：`Put` 在写入前检查 `len(value) > 65535`，超限返回 `ErrValueTooLarge`（所有方言统一限制，不依赖 MySQL `BLOB` 截断/报错行为）。
- 表与列都必须带 Schema 注释（`t.Comment` 与每个列的 `.Comment`）；MySQL 内联 `COMMENT`，PostgreSQL 输出 `COMMENT ON TABLE/COLUMN`，SQLite 按 Schema 构建器约定不支持注释。
- 迁移辅助（用已有 Schema 构建器，跨三种方言）：

  ```go
  // migrations/20261223_create_cache_entries.go（示例，按已有迁移约定写 Up/Down）
  func (CreateCacheEntries) Up(ctx context.Context, s *database.Schema) error {
      return cache.CreateTable(ctx, s, "cache_entries") // 空字符串按默认 cache_entries
  }

  func (CreateCacheEntries) Down(ctx context.Context, s *database.Schema) error {
      return cache.DropTable(ctx, s, "cache_entries")
  }
  ```

  `cache.CreateTable(ctx, s, table)` 创建上表及索引；`cache.DropTable(ctx, s, table)` 删除表；表名要与 `CACHE_DB_TABLE` 一致。`examples/app` 与完整版脚手架模板同步增加 `cache_entries` 默认迁移（默认 `CACHE_DRIVER` 仍为 memory，迁移不影响默认行为）。
- 时间统一用 Unix 毫秒整数（Go 侧 `time.Now().UnixMilli()`，作为参数传入 SQL），不依赖数据库时钟、时区或日期函数；`expires_at IS NOT NULL AND expires_at <= now` 视为过期。正 TTL 换算毫秒时向上取整且至少 1ms（`ttl > 0` 不得得到 `expires_at == now`）。
- **Put**：按方言 upsert（MySQL `ON DUPLICATE KEY UPDATE`；PostgreSQL/SQLite `ON CONFLICT (key_hash) DO UPDATE`），按 `key_hash` 定位，写入 `cache_key`、`payload`、`expires_at`（`ttl <= 0` 为 NULL，否则 `now + max(1ms, ceil(ttl))`）和新的 `token`；覆盖已有 key（包括已过期行）。
- **Get**：按 `key_hash` 查 `payload, expires_at, token`；不存在或已过期返回 `ok=false`；已过期的行按读到的 `token` 条件惰性删除，不返回过期值；清理失败返回错误。
- **Delete**：按 `key_hash` 删除；不存在不报错。
- **Pull（原子）**：循环：按 `key_hash` 查 `payload, expires_at, token`；不存在/已过期返回 miss（已过期行按 `token` 惰性删除）；否则按读到的 `token` 执行 `DELETE WHERE key_hash = ? AND token = ?`：`RowsAffected = 1` 返回该 payload；`RowsAffected = 0`（并发 Pull 或并发 Put 换了版本）**重新查询并重试**，只有确认 key 不存在/已过期才返回 miss（循环检查 `ctx`，并发写入后的活值不会被跳过）；并发 Pull 同一 key 只有一个成功。
- **Increment（原子）**：乐观 CAS 循环：按 `key_hash` 查 `payload, expires_at, token`；key 不存在则按 `delta` 新建（`ttl > 0` 设置 `expires_at = now + max(1ms, ceil(ttl))`，否则 NULL；仅唯一约束冲突时重试，只读/权限/磁盘等非唯一 INSERT 错误立即返回原错误）；key 已过期则按读到的 `token` 条件 `UPDATE` 为新建值（`payload=delta`、按 `ttl` 设置新 `expires_at`、新 `token`），`RowsAffected=1` 返回 `delta`，`0` 则重试；key 存在且未过期则校验 `payload` 是十进制 `int64`（否则 `ErrInvalidCounter`），做溢出检查的加减，`UPDATE payload, token WHERE key_hash = ? AND token = ?`（`expires_at` 不变），`RowsAffected = 0` 则重试；每轮重试检查 `ctx` 取消，错误原样返回；新建时结果是 `delta`（从 0 开始）；已有 key 保持原 TTL。
- **ClearPrefix**：分两步做大小写敏感清理：先用 `SELECT key_hash, cache_key FROM <table> WHERE cache_key LIKE ? ESCAPE '!'`（对 prefix 里的 `!`、`%`、`_` 逐个用 `!` 转义后拼 `%`）取候选行，再在 Go 侧用 `strings.HasPrefix(cache_key, prefix)` 精确过滤（collation 导致的 LIKE 过匹配在此排除，不会漏删）；最后按 `key_hash` 分批（每批 500 个）`DELETE WHERE key_hash IN (...)`，只删真正以 prefix 开头的行。prefix 为空时直接调用 Store 也返回 `ErrEmptyPrefix` 且不删除任何行（Cache 层已先拒绝）。
- 错误：`db == nil`、不支持的方言、非法表名、超长 key、超限 payload、SQL 错误、随机 token 生成失败都返回错误；SQL 错误不吞掉，由 Cache 层记 `component=cache`（含 `op`/`key`，不含 value）。
- 过期行不启动后台清理；未被访问的过期行保留在表里（与 FileStore 同样的惰性策略），需要时可 `ClearPrefix` 或定时执行 `DELETE FROM <table> WHERE expires_at IS NOT NULL AND expires_at <= ?`。不提供额外清理 API。

## 文件布局

```text
cache/
├── config.go   // Config、ConfigFromEnv
├── cache.go    // Cache、New/Open、Has/Forget/Increment/ClearPrefix、泛型 Get/Put/Pull/Remember 及 Forever 别名
├── memory.go   // MemoryStore
├── redis.go    // RedisStore、Lua 脚本
├── file.go     // FileStore：文件格式、原子写、文件锁
├── database.go // DatabaseStore：方言 SQL、乐观并发、表结构、CreateTable/DropTable
└── *_test.go
```

示例：`examples/cache/main.go`、`examples/cache/.env.example`。

## 边界与不做

- 内置驱动有 `memory`、`redis`、`file`、`database`；任何第三方缓存库实现 `Store` 后调用 `cache.RegisterDriver` 注册名字即可通过 `CACHE_DRIVER` 使用，或直接传 `cache.New` 显式注入；不提供 PHP 风格的 Cache Manager/Facade/容器。
- DatabaseStore 每次操作访问数据库，单表、key 最多 255 个字符、payload 最多 65535 字节；不定义 gorm model、不自动迁移、不后台清理过期行；`Increment`/`Pull` 版本冲突时乐观重试（`ctx` 取消则返回错误）；不保证跨进程 loader 合并（singleflight 仍仅进程内）。
- FileStore 只面向单机本地磁盘的低频缓存：不支持网络共享盘（NFS/SMB）上的跨机一致性；写操作由全局文件锁串行，不是高并发驱动；不做文件压缩、分片、后台清理；过期文件未访问时不会自动删除。
- 不提供 `FlushAll`/清空整个 Redis/内存/目录/数据库表；`ClearPrefix` 在当前 Cache 前缀为空时拒绝执行。
- 不做跨进程 loader 合并（singleflight 仅进程内）；不做缓存预热、TTL 随机抖动、标签缓存、多级缓存自动编排。
- 不做异步清理/后台过期协程；MemoryStore/FileStore/DatabaseStore 惰性过期；Redis 过期由 Redis 自己处理。
- 不自动重试 Store 操作；Store 错误返回调用方。
- 不自动做敏感数据脱敏；不要把不应写入缓存的数据传入。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 配置与驱动选择 | `ConfigFromEnv` 读取 `CACHE_DRIVER`/`CACHE_PREFIX`/`CACHE_REDIS_CONNECTION`/`CACHE_FILE_PATH`/`CACHE_DB_CONNECTION`/`CACHE_DB_TABLE` 与默认值（file 默认 `storage/cache`，db table 默认 `cache_entries`；redis/db connection 未设置或空串时使用管理器默认连接）；未设 `CACHE_PREFIX` 时取 `APP_NAME`、两者都空回退 `app`；memory/file 无需 redisMgr/DB；redis 按名称取连接，缺失/未知连接返回错误；database 缺 DB/未知连接/非法表名返回错误；非法 driver 报错；file 目录创建失败报错 | `go test ./cache -run '^(TestConfig\|TestMultiConnectionDefaults)$'` |
| 驱动注册与扩展 | 内置 memory/redis/file/database 已注册；自定义驱动 `RegisterDriver("mongo", factory)` 后 `CACHE_DRIVER=mongo` 能选中并调用工厂；工厂收到 DriverContext（Dependencies 的 Env/Redis/DB/Logger + Config）；未注册驱动返回错误；空名/非法字符/重复注册/覆盖内置名返回错误；并发注册安全 | `go test ./cache -run TestDriverRegistry` |
| 前缀 | `Prefix="cache"`/`"cache:"` 归一为 `cache:`；`user:1` → `cache:user:1`；`ConfigFromEnv` 未设 `CACHE_PREFIX` 时取 `APP_NAME`（为空回退 `app`）；显式空串不加前缀；ClearPrefix 空前缀返回 `ErrEmptyPrefix` 且不删除 | `go test ./cache -run TestPrefix` |
| 泛型读写 | `Put`/`Get[T]` 往返正确；未命中 `ok=false`；不可序列化值不写入；坏 JSON 返回错误；ttl 过期用短 TTL(≤50ms) 或 `miniredis.FastForward` 验证，不等待长 TTL；`PutForever`/`RememberForever` 等价于 TTL=0，写入后不过期 | `go test ./cache -run TestGeneric` |
| Pull / Increment | Pull 原子取出并删除（并发只有一个成功）；Increment 新建 key 设 TTL、已有 key 保持 TTL、负数 delta、非整数返回 `ErrInvalidCounter`、并发计数准确；DatabaseStore 仅对唯一约束冲突重试，非唯一 INSERT 错误立即返回原错误；四个内置 Store 都把计数器存为十进制 ASCII 整数字符串 | `go test ./cache -run TestAtomic` |
| Remember | 命中不调用 loader；未命中调用一次并回填；loader 返回错误不写缓存且所有等待者得到错误；loader panic 被 recover，单飞状态释放；并发同 key loader 只执行一次；不同 key 互不阻塞；同 key 不同类型并发各自成功返回自身类型 | `go test ./cache -run TestRemember` |
| MemoryStore | Get/Put/Delete/Pull/Increment/ClearPrefix 正确；读写字节复制；TTL 惰性过期；并发安全 `-race` | `go test ./cache -run TestMemory` |
| RedisStore | 用 `redis.Manager` 的命名连接（miniredis 可测 standalone）；带 Cache 前缀；miss→ok=false；Pull Lua 原子；Increment Lua 的 TTL 规则；ClearPrefix 用 Scan + 逐 key/按槽删除、前缀 glob 元字符转义（`app[1]:k` 与 `app1:k` 不串删）、不动其他前缀、cluster 模式不产生 CROSSSLOT；不用 KEYS；Redis 错误返回 | `go test ./cache -run TestRedis`、`TestRedisClearPrefixEscapesGlob`、`TestRedisClusterClearPrefix`(需集群集成环境) |
| FileStore | 自动创建目录；Put/Get/Delete/Pull/Increment/ClearPrefix 正确；带 Cache 前缀；TTL 过期惰性删除；原子写并发读不出现半写；`.lock`/临时文件/其它文件不被 ClearPrefix 删除；损坏文件返回错误；两个 FileStore 实例（同进程）并发 Increment 不丢计数；context 取消的锁等待返回错误；路径不可写报错 | `go test ./cache -run TestFile` |
| DatabaseStore | SQLite 临时库 + `cache.CreateTable` 建表：Put/Get/Delete/Pull/Increment/ClearPrefix 正确；带 Cache 前缀；`cache:Foo` 与 `cache:foo` 是两个不同 key；TTL 过期惰性处理（已过期行不返回；正 TTL 最小 1ms）；`ClearPrefix` 转义 `%`/`_`/`!`、大小写敏感（不删不同大小写前缀），空 prefix 返回 `ErrEmptyPrefix`；key 超过 255 字符报错；payload 超过 65535 字节返回 `ErrValueTooLarge`；非法表名/`db==nil`/不支持方言报错；并发 `Pull` 只有一个成功，版本冲突时重试不返回虚假 miss 且不删除并发 Put 的新值；`Increment` 并发计数准确、新建设 TTL/已有保持 TTL、非整数 `ErrInvalidCounter`、溢出报错；`CreateTable` 的 MySQL/PostgreSQL DDL 含表/列注释，三方言均含索引；Put/Increment/ClearPrefix 的三方言 SQL（upsert、条件更新、LIKE 转义）有方言断言；`-race` 通过 | `go test ./cache -run TestDatabase`；`go test -race ./cache -run TestDatabase` |
| 日志 | Cache 错误日志带 `component=cache`、`op`、`key`、`err`，不含 value；不另建日志输出 | `go test ./cache -run TestLog` |
| 并发/竞态 | 并发读写/Remember/Pull/Increment 在 `go test -race ./cache` 下通过 | `go test -race ./cache` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 测试时钟 | 不引入公开时钟接口；TTL 测试用短 TTL(≤50ms) 或 `miniredis.FastForward` |
| 配置 | `CACHE_DRIVER=memory`（memory/redis/file/database）、`CACHE_PREFIX` 未设时取 `APP_NAME`（为空则 `app`；显式空串不加前缀）、`CACHE_REDIS_CONNECTION` 未设置或空串时取 `redis.Manager` 默认连接、`CACHE_FILE_PATH=storage/cache`、`CACHE_DB_CONNECTION` 未设置或空串时取 `database.Manager` 默认连接、`CACHE_DB_TABLE=cache_entries` |
| 驱动构造 | 驱动注册表 `cache.RegisterDriver(name, factory)`；`cache.Open(cfg, cache.Dependencies{Env, Redis, DB, Logger})` 按 `CACHE_DRIVER` 查注册表并调用工厂（与 queue 一致）；内置 memory/redis/file/database 同注册表登记；`cache.New(store, prefix, logger)` 显式注入自定义适配器 |
| Store 接口 | `Get/Put/Delete/Pull/Increment/ClearPrefix` 六个方法；自定义 Store 通过 `RegisterDriver` 扩展，不改 cache 包 |
| 内置 Store | `MemoryStore`（进程内、惰性过期、无 Close）；`RedisStore`（复用 `*redis.Client`，Lua 原子 Pull/Increment，Scan 清前缀并转义 glob 元字符）；`FileStore`（单机目录持久化、SHA-256 文件名、临时文件+rename 原子写、全局文件锁 `gofrs/flock` 串行写、惰性过期、无后台清理）；`DatabaseStore`（复用 `database.Manager` 命名连接，单表 `cache_entries`，`key_hash` 主键 + `cache_key` 原始值，payload ≤ 65535 字节，Unix 毫秒 `expires_at` + `token` 乐观并发（Pull/Increment 冲突重试），方言 upsert，大小写敏感 ClearPrefix（LIKE 候选 + Go 精确过滤 + 分批删），惰性过期、无后台清理，需先迁移） |
| 迁移 | `cache.CreateTable`/`cache.DropTable`；`examples/app` 与 `scaffold/_template/app` 默认迁移 `20261223_create_cache_entries.go` |
| JSON | `encoding/json`；包级泛型函数 `Get/Put/Pull/Remember` + 别名 `PutForever/RememberForever`；ttl <= 0 不过期 |
| Remember | 进程内 singleflight（按结果类型隔离）；loader 错误不缓存；loader panic recover 转 error；缓存读写错误返回 |
| Increment | 新建 key 设置 TTL（ttl>0 时）；已有 key 保持原 TTL；值非整数报错 |
| ClearPrefix | 只清当前 Cache 前缀；空前缀返回 `ErrEmptyPrefix`；无 FlushAll |
| 日志 | 复用传入 `*slog.Logger`，`component=cache`，只记错误；不含 value |
