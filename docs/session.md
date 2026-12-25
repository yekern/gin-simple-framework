# session 设计（服务端会话 + Flash）

> 状态：已实现｜日期：2026-12-23
> 用法示例：`examples/session/main.go`、`examples/session/.env.example`
> 包路径：`github.com/yekern/gin-simple-framework/session`
> 模块装配：不进入 `app` 装配（无 `App.Session`，也不因 `SESSION_*` 自动装配）；由业务代码手动 `session.Open` 并挂载 `Manager.Middleware()`；`SESSION_*` 仅在 `session.ConfigFromEnv` 中读取。
> 关联文档：[cookie.md](cookie.md)、[web.md](web.md)、[database.md](database.md)、[redis.md](redis.md)、[csrf.md](csrf.md)

## 一句话

`session` 是**可选的服务端会话包**：Cookie 只保存随机不透明的 Session ID，数据放 Memory / Database / Redis Store；提供请求级 `Session`（JSON 数据、Flash 消息、`Regenerate/Invalidate/Destroy`）和 `Manager.Middleware()` 自动加载/保存。它不进入 `app` 装配；JWT 无状态认证（`auth`）仍是一等公民，只有需要服务端会话/Flash 的传统页面项目才手动接入。

## 怎么用

```go
env := config.NewEnv(".env")
cookieCfg := cookie.ConfigFromEnv(env)
sessCfg := session.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}

jar, err := cookie.New(cookieCfg)
if err != nil {
    return err
}

// driver=database/redis 时传入对应 Manager；driver=memory 时 DB/Redis 可为 nil
sess, err := session.Open(sessCfg, session.Dependencies{
    Cookie: jar,
    DB:     dbMgr,
    Redis:  redisMgr,
    Logger: logger,
})
if err != nil {
    return err
}

// 路由/组级别挂载（可用 UseNamed("session", ...) 配合 Without 排除）
r.Use(web.WrapMiddleware(sess.Middleware()))

func Login(c *web.Context) (any, error) {
    var req struct {
        UserID string `json:"user_id" binding:"required"`
    }
    if err := c.ShouldBindJSON(&req); err != nil {
        return nil, err
    }

    s := session.From(c)
    if s == nil {
        return nil, web.NewBizError(50000, "未启用会话中间件")
    }

    s.Regenerate() // 登录后更换 Session ID，防会话固定
    if err := s.Put("user_id", req.UserID); err != nil {
        return nil, err
    }
    if err := s.Flash("notice", "欢迎回来"); err != nil { // 下一次请求可读，随后自动过期
        return nil, err
    }
    return struct {
        UserID string `json:"user_id"`
    }{UserID: req.UserID}, nil
}

func Me(c *web.Context) (any, error) {
    s := session.From(c)
    userID, ok := session.Value[string](s, "user_id")
    if !ok {
        return nil, web.NewBizError(40100, "未登录")
    }

    notice, _ := session.Value[string](s, "notice")
    return struct {
        UserID string `json:"user_id"`
        Notice string `json:"notice,omitempty"`
    }{UserID: userID, Notice: notice}, nil
}

func Logout(c *web.Context) (any, error) {
    if s := session.From(c); s != nil {
        s.Destroy() // 删除服务端数据并让浏览器 Cookie 立即过期
    }
    return struct{}{}, nil
}
```

完整示例见 `examples/session/main.go`。

## 配置

> Session 包不参与 `app` 装配；`SESSION_*` 仅在调用 `session.ConfigFromEnv` 时读取。Session Cookie 的属性来自传入的 `cookie.Jar`（`COOKIE_PATH`/`COOKIE_DOMAIN`/`COOKIE_SECURE`/`COOKIE_SAMESITE`），`HttpOnly` 始终强制为 `true`。

| 配置键 | 默认 | 说明 |
|---|---|---|
| `SESSION_DRIVER` | `database` | `database` / `memory` / `redis`（大小写不敏感） |
| `SESSION_LIFETIME` | `2h` | 会话空闲有效期；同时作为 Session Cookie 的 `MaxAge`/`Expires` 与 Store 的 TTL。必须大于 0 |
| `SESSION_COOKIE` | `session` | Session ID Cookie 名；只允许 `[A-Za-z0-9_-]+` |
| `SESSION_DB_CONNECTION` | 未设置或空串时取 `database.Manager` 默认连接 | `driver=database` 使用 |
| `SESSION_DB_TABLE` | `sessions` | `driver=database` 的表名；只允许字母/数字/下划线且以字母或下划线开头 |
| `SESSION_REDIS_CONNECTION` | 未设置或空串时取 `redis.Manager` 默认连接 | `driver=redis` 使用 |

说明：

- `ConfigFromEnv` 遇到非法 `SESSION_DRIVER`、非法时长/非正值、非法 Cookie 名、非法表名时记录 `env.Err()`；非法驱动回退 `database`，非正时长回退默认 `2h`；驱动值归一为小写。
- `Open` 校验：`Config.Lifetime > 0`（手动构造 `Config` 时 `<=0` 由 `New`/`Open` 报错）、Cookie 名合法、`Dependencies.Cookie` 非 nil；`database` 需要 `DB` 且连接存在；`redis` 需要 `Redis` 且连接存在；未知驱动返回错误。
- Session 包不负责迁移；`database` 驱动需先调用 `session.CreateTable`（见下方 Store）。`redis` 键为 `<Redis 连接前缀>session:<SHA-256(id) hex>`（不暴露原始 Session ID，Cookie 仍保存原始 ID），TTL 由 Redis 自动过期；升级提示：旧版本 `session:<id>` 键不再被读取，随 TTL 自然过期（不兼容读取）；修改 `SESSION_COOKIE` 等配置后旧 Cookie 自然失效。

## 类型与 API

```go
type Config struct {
    Driver          string        // SESSION_DRIVER，默认 database
    Lifetime        time.Duration // SESSION_LIFETIME，默认 2h
    Cookie          string        // SESSION_COOKIE，默认 session
    DBConnection    string        // SESSION_DB_CONNECTION；空串取默认连接
    DBTable         string        // SESSION_DB_TABLE，默认 sessions
    RedisConnection string        // SESSION_REDIS_CONNECTION；空串取默认连接
}

func ConfigFromEnv(env *config.Env) Config

type Dependencies struct {
    Cookie *cookie.Jar       // 必填：Session Cookie 的读写与属性默认值
    DB     *database.Manager // driver=database 需要
    Redis  *redis.Manager    // driver=redis 需要
    Logger *slog.Logger      // 可选：保存失败日志；nil 用 slog.Default()
}

func Open(cfg Config, deps Dependencies) (*Manager, error)
func New(store Store, jar *cookie.Jar, cfg Config, logger *slog.Logger) (*Manager, error) // 显式 Store（测试/自定义）

type Manager struct{ /* 配置、Store、cookie.Jar、logger */ }

// 中间件：加载/创建 Session、在 handler 前写 Session Cookie、handler 返回后保存
func (m *Manager) Middleware() web.MiddlewareFunc

// 请求级访问：未挂载 Middleware 时返回 nil
func From(c *web.Context) *Session

// 泛型读取/取出（s 为 nil 时返回零值、false）
func Value[T any](s *Session, key string) (T, bool)
func ValueOr[T any](s *Session, key string, fallback T) T
func Pull[T any](s *Session, key string) (T, bool)

type Session struct{ /* 从请求上下文取；请求结束后不要继续使用 */ }

func (s *Session) ID() string
func (s *Session) Get(key string) any
func (s *Session) Put(key string, value any) error
func (s *Session) Has(key string) bool         // 存在且值非 nil
func (s *Session) Exists(key string) bool      // 键存在（即使值为 nil）
func (s *Session) All() map[string]any         // 深拷贝
func (s *Session) Forget(keys ...string)
func (s *Session) Flush()                      // 清空数据与 Flash，保留当前 ID（换 ID 用 Regenerate/Invalidate）
func (s *Session) Flash(key string, value any) error // 当前请求 + 下一次请求可读，随后过期
func (s *Session) Now(key string, value any) error   // 仅当前请求可读
func (s *Session) Reflash()                    // 将本请求待过期的 Flash 再保留一次
func (s *Session) Keep(keys ...string)         // 只保留指定待过期 Flash
func (s *Session) Regenerate()                 // 新 ID，保留数据，删除旧 ID
func (s *Session) Invalidate()                 // 清空数据，新 ID，删除旧 ID
func (s *Session) Destroy()                    // 清空数据，删除旧 ID，并让浏览器 Cookie 立即过期
```

### Store 与内置实现

```go
type Store interface {
    Load(ctx context.Context, id string) (payload []byte, found bool, err error)
    Save(ctx context.Context, id string, payload []byte, ttl time.Duration) error
    Delete(ctx context.Context, id string) error
}

type MemoryStore struct{ /* sync.Mutex + map，惰性过期；无后台 goroutine */ }
func NewMemoryStore() *MemoryStore

type DatabaseStore struct{ /* 复用 *gorm.DB；方言 SQL；SQLite/MySQL/PostgreSQL */ }
func NewDatabaseStore(db *gorm.DB, table string) *DatabaseStore // table 为空用 sessions
func (s *DatabaseStore) PurgeExpired(ctx context.Context) error

type RedisStore struct{ /* 复用 *redis.Client；key = session:<SHA-256(id) hex>，TTL 交给 Redis */ }
func NewRedisStore(client *redis.Client) *RedisStore

func CreateTable(ctx context.Context, s *database.Schema, table string) error // table 为空用 sessions
func DropTable(ctx context.Context, s *database.Schema, table string) error
```

`DatabaseStore` 表结构（`CreateTable` 使用现有 `database.Schema`）：

| 列 | 类型/约束 | 说明 |
|---|---|---|
| `id` | `CHAR(64)` 主键 | Session ID（32 字节随机值的 base64 RawURL 编码，43 字符） |
| `payload` | `BINARY`/`BLOB` 非空 | JSON 编码的会话数据与 Flash 标记 |
| `expires_at` | `BIGINT` 非空、索引 | 过期时间（Unix 毫秒）；Load 只返回未过期行 |

`DatabaseStore.Load` 只读未过期行；过期的 Session 返回 `found=false`（不返回错误），过期行由 `PurgeExpired` 或后续 Save 覆盖清理。`PurgeExpired` 不自动调度，可挂到 `schedule`；`RedisStore` 的过期由 Redis 负责；`MemoryStore` 惰性过期。

## 行为规则

- **Cookie 与 ID**：浏览器 Cookie 只保存 Session ID，不保存任何会话数据。ID 由 `crypto/rand` 生成 32 字节并做 base64 RawURL 编码（43 字符）；格式不合法或 Store 中不存在的 Cookie 一律视为新会话（丢弃客户端伪造 ID，重新生成）。
- **中间件时序**：进入 handler 前读取 Cookie/加载 Store，并把 `*Session` 挂到请求上下文；如果请求没有有效 Session，创建新 ID，并在 handler 执行前立即写 Session Cookie（保证 handler 无论走 JSON 封套还是直接写 HTML，会话写入都指向正确 ID）。handler 返回后：删除被 Regenerate/Invalidate/Destroy 替换的旧 ID；已有 Session（用于刷新活跃时间与 TTL）或有修改/新建的 Session 保存 JSON payload；未触碰的新会话不落库。保存失败写 `component=session` 错误日志，不覆盖已写出的响应；加载失败在 handler 前经 `c.Fail` 返回并中止。
- **滑动过期**：Store 的 TTL 与 Cookie 的 `MaxAge`/`Expires` 都使用 `SESSION_LIFETIME`；每次通过中间件的请求都会刷新 Cookie 过期时间，已有 Session 的 Save 刷新 Store 过期时间。`ConfigFromEnv` 将非正时长回退默认 `2h`；手动构造 `Config` 时 `Lifetime <= 0` 在 `New`/`Open` 校验失败。
- **数据编码**：Session 数据按 JSON 存取（`encoding/json`）。`Put`/`Flash`/`Now` 遇到不能 JSON 编码的值（如 channel、函数）返回错误，不 panic；`Get` 返回 JSON 解码后的值（数字为 `float64`）；`Value[T]` 通过 JSON 再解码为具体类型，缺失、`nil` 或类型不匹配返回零值与 `false`；`Pull[T]` 同时删除键；`All` 返回深拷贝，不共享内部 map。
- **键**：键是普通字符串，不做 `.` 嵌套路径解析；需要嵌套结构时存一个 map/struct 并用 `Value[T]` 解码。
- **Flash**：`Flash(key, value)` 写入当前请求可见、下一次请求仍可见的数据，并在下一次请求保存时删除；`Now` 只当前请求可见并在保存时删除；`Reflash()` 把下一次本应删除的全部 Flash 再延长一次；`Keep(keys...)` 只延长指定键；`Forget` 可直接删除任意键。Flash 与普通数据共用同一 `data` map，键名冲突以最后一次写入为准。
- **ID 轮换**：`Regenerate` 生成新 ID、保留数据；`Invalidate` 清空数据与 Flash 并生成新 ID；`Destroy` 清空数据、标记删除旧 ID 并让 Cookie 立即过期（`Forget`）。三者都会在下次 Save 时删除旧 ID；`Regenerate/Invalidate/Destroy` 会立即写响应 Cookie，必须在 handler 写出响应之前调用（典型位置：登录成功后、退出登录时）。`Flush` 只清空数据与 Flash，不换 ID。
- **同请求读写**：中间件在 handler 前写入响应 Cookie，因此 `session.From(c)` 读的是当前会话对象；`Put` 后同请求立即能读到新值。`session.From(c)` 返回 nil 表示该路由没有挂 Session 中间件，调用方需自行判断（或由业务错误返回）。
- **并发**：Session 是一次请求内的可变对象，请求结束后不可继续持有；并发请求同一 Session 采用最后写入覆盖，不提供跨请求锁或合并语义。Store 实现自身保证并发调用安全（MemoryStore 内部加锁；Database/Redis 依赖各自连接）。
- **错误语义**：`Open/New` 的配置或依赖错误直接返回；Store 读写错误由中间件返回/记录；缺失 Cookie 不是错误（新建会话）。

## 文件布局

```text
session/
├── config.go    // Config、ConfigFromEnv、Open/New 校验
├── session.go   // Session、Manager、中间件、Flash、泛型 Value/Pull、JSON payload
├── store.go     // Store 接口、MemoryStore
├── database.go  // DatabaseStore、CreateTable/DropTable、PurgeExpired
├── redis.go     // RedisStore
└── *_test.go
```

示例：`examples/session/main.go`、`examples/session/.env.example`。

## 边界与不做

- 不进入 `app` 装配，不提供 `App.Session`；不因 `SESSION_*` 出现自动启用。JWT 无状态认证仍是默认推荐；Session 是传统页面/Flash 场景的可选方案。
- 不把会话数据放在 Cookie 里（不做 cookie session driver，也不做客户端加密会话）；Cookie 只放 Session ID。需要无状态小数据用 `cookie` 包的签名/加密 Cookie。
- 不做 CSRF token 存储；CSRF 由独立 `csrf` 包基于签名 Cookie 实现，不依赖 Session（见 [csrf.md](csrf.md)）。
- 不做“登录用户设备列表”、按用户批量踢下线、跨请求乐观锁/冲突合并；需要按用户会话管理时可在 Store 上扩展业务字段或自行实现 `Store`。
- 不做后台 GC goroutine；`DatabaseStore` 过期行由 `PurgeExpired` 手动/定时清理，MemoryStore 惰性清理，Redis 依赖 TTL。
- 不做会话数据加密；敏感数据不应放入 Session（或由 Store/业务自行加密）。不限制单个 Session payload 大小（业务自行控制，避免把大对象放进会话）。
- 不提供自动保存失败重试；保存发生在 handler 之后，失败只记录错误日志。需要严格在响应前拿到保存错误时，业务应在 handler 写出响应前完成会话写入（当前实现仍会在请求结束后保存）。
- 不实现 cookie 级 `SESSION_EXPIRE_ON_CLOSE`、按 IP/UA 绑定校验；Cookie 属性继承 `cookie.Jar` 的默认值（HttpOnly 固定 true）。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 配置与默认值 | `ConfigFromEnv` 读取 `SESSION_*` 与默认值（Driver=database、Lifetime=2h、Cookie=session、Table=sessions）；非法驱动/负时长/Cookie 名/表名记录 `env.Err()`；驱动名归一为小写 | `go test -count=1 -v ./session -run '^TestConfig$'` |
| 构造与依赖 | `Open`/`New` 校验 Lifetime>0、Cookie 名、非 nil Jar、database/redis 依赖与连接存在、未知驱动报错；显式 `New(store, ...)` 可用自定义 Store | `go test -count=1 -v ./session -run '^TestNew$'` |
| 会话数据 | `Put/Get/Has/Exists/All/Forget/Flush`、`Value[T]/ValueOr/Pull` 的 JSON 往返、缺失/null/类型不匹配、不可序列化值返回错误、`All` 深拷贝；`Flush` 保留 ID | `go test -count=1 -v ./session -run '^TestData$'` |
| Flash 生命周期 | `Flash` 当前+下一次可读、下一次保存后消失；`Now` 仅当前；`Reflash`/`Keep` 延长指定 Flash；`Forget` 删除；多请求序列验证 | `go test -count=1 -v ./session -run '^TestFlash$'` |
| 中间件生命周期 | 首次请求创建/写 Cookie、已有 Cookie 加载、无效/不存在 ID 重新生成、修改后保存、未触碰新会话不落库、已有会话刷新 TTL、加载错误中止、保存错误记录日志（不覆盖响应） | `go test -count=1 -v ./session -run '^TestMiddleware$'` |
| ID 轮换与销毁 | `Regenerate` 保留数据换 ID 并删旧 ID；`Invalidate` 清空数据换 ID 删旧 ID；`Destroy` 清空、删旧 ID、Cookie 立即过期；Cookie 头在响应写出前生效 | `go test -count=1 -v ./session -run '^TestRegenerate$'` |
| MemoryStore | Load/Save/Delete 正常；TTL 惰性过期；数据隔离；并发读写 `-race` | `go test -count=1 -v ./session -run '^TestStoreMemory$'`；`go test -race -count=1 ./session -run '^TestStoreMemory$'` |
| DatabaseStore | SQLite 临时库 + `CreateTable`：CRUD、过期行 Load 返回 false、Save 覆盖并刷新 expires_at、`PurgeExpired` 只删过期行、`DropTable`；表名校验/非法方言报错；MySQL/PostgreSQL 集成测试按环境变量跳过 | `go test -count=1 -v ./session -run '^TestStoreDatabase$'`；`go test -count=1 -v ./session -run '^TestDatabaseIntegration$'`（未设环境变量时 skip） |
| RedisStore | miniredis：Load/Save/Delete、TTL 设置与过期、`redis.ErrNotFound` 视为 found=false、连接前缀叠加；集群集成按环境变量跳过 | `go test -count=1 -v ./session -run '^TestStoreRedis$'`；`go test -count=1 -v ./session -run '^TestRedisCluster$'`（未设环境变量时 skip） |
| RedisStore Key 脱敏 | 存储 key 为 `session:<SHA-256(id) hex>`（叠加连接前缀），Redis 中 key 不含原始 Session ID；Save/Load/Delete 正常；旧 key `session:<id>` 不被 Load 读取且 Save/Delete 不触碰旧 key | `go test -count=1 -v ./session -run '^TestStoreRedisHidesSessionID$'` |
| 示例构建 | `examples/session/main.go` 可编译 | `go build -o /dev/null ./examples/session` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-08 全部采用默认值）。

| ID | 默认决策 |
|---|---|
| Q-01 | 独立 `session` 包，不进入 `app` 装配；手动 `session.Open` + `Manager.Middleware()`；`SESSION_*` 只在 `ConfigFromEnv` 读取 |
| Q-02 | 默认驱动 `database`（多实例/持久，符合生产语义）；内置 `memory`/`database`/`redis`；自定义 Store 通过 `session.New(store, ...)` 注入；不提供 file/cookie driver |
| Q-03 | Cookie 只保存随机不透明 Session ID（32 字节 base64url），服务端保存 JSON 数据；Cookie 属性复用 `cookie.Jar`，HttpOnly 强制 true；不做 cookie 会话 |
| Q-04 | 默认 `SESSION_LIFETIME=2h`、`SESSION_COOKIE=session`、`SESSION_DB_TABLE=sessions`，采用滑动过期；`SESSION_LIFETIME<=0` 报错 |
| Q-05 | 请求级 API：`session.From(c)`、`Session` 方法 + 包级泛型 `Value/ValueOr/Pull`；键为普通字符串，不做点号嵌套；JSON 编码，不可编码返回错误 |
| Q-06 | Flash 语义：`Flash` 当前+下一次、`Now` 仅当前、`Reflash`/`Keep` 延长、自动 aging；`Regenerate` 保留数据换 ID、`Invalidate` 清空换 ID、`Destroy` 清空并删 Cookie |
| Q-07 | 中间件在 handler 前写 Session Cookie、handler 后保存；加载失败在 handler 前返回，保存失败记录 `component=session` 日志；已有会话每次请求刷新活跃/TTL；DatabaseStore 过期行不自动 GC，提供 `PurgeExpired`（Redis 用 TTL，Memory 惰性） |
| Q-08 | 不依赖/不实现 CSRF（由 `csrf` 包独立完成）；不做会话加密、设备列表、跨请求并发合并、自动清理 goroutine |
