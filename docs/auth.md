# auth 设计（JWT + 多 Guards）

> 状态：已实现｜日期：2026-12-24
> 模块装配：可选模块由 `app.Options.Modules` 显式启用（见 [app.md](app.md)）；auth 接入方式不变，仍不进入骨架/Packages/App 字段
> 实现：JWT/Redis/Memory/数据库 `refresh_tokens` RefreshStore、Provider、Middleware
> T71/T72 已完成：数据库 RefreshStore；`examples/app` 默认栈 SQLite + memory cache + database queue + local filesystem（无 Redis 默认依赖）
> 用法示例：`examples/auth/main.go`、`examples/auth/models.go`、`examples/auth/.env.example`
> 关联文档：[config.md](config.md)、[web.md](web.md)、[database.md](database.md)、[logging.md](logging.md)
> 包路径：`github.com/yekern/gin-simple-framework/auth`
> 参考：本地 `/Users/maple/opt/go-framework/auth`（laravel-go 的 Authenticatable / Provider / Guard 泛型风格）

## 一句话

**按需接入**：`auth` 是独立可选包，不内置进应用骨架、`Packages` 或 `App` 字段。没有用户概念的系统不 import `auth`、不配置 `JWT_*`；需要认证的项目在自己的 routes/服务里手动构造 `auth.JWT[U]`、调用 `Validate()` 并注入路由组（示例见 `examples/app/internal/routes/routes.go`）。

认证 = 泛型 JWT Guard `auth.JWT[U]`（HS256 签名/校验 + `Provider[U]` 按 ID 加载用户 + `web.MiddlewareFunc` 中间件 + 泛型 `auth.User[U](c)` 取当前用户）。多身份就是多个 `JWT[User]` / `JWT[Admin]` 值，各自挂到路由组；token 里带 `guard` claim 做身份隔离，不需要为每个 guard 写一套必填环境变量——共用全局 `JWT_SECRET`，需要隔离密钥/TTL/issuer 时再用 `JWT_<NAME>_*` 覆盖。支持短效 access token + 一次性轮换 refresh token（refresh token 为随机不透明串，哈希后存 Redis/Memory/数据库 `refresh_tokens`，`RefreshStore` 接口可自定义），以及登录/刷新/登出辅助。支持多身份的 Provider（内置 `GORMProvider[U]`，自定义实现 `Provider[U]` 即可）；不涉及 session、OAuth、RBAC。

## 怎么用

### 定义用户和 Provider

```go
type User struct {
    ID           uint64 `gorm:"primaryKey" json:"id"`
    Email        string `json:"email"`
    PasswordHash string `json:"-"`
}

func (u User) AuthIdentifier() string { return strconv.FormatUint(u.ID, 10) }
func (u User) AuthPassword() string   { return u.PasswordHash } // 可选：用 auth.CheckPassword 时需要

// 真实项目用 GORM Provider；也可以自己实现 auth.Provider[User]
users := auth.GORMProvider[User]{
    DB:          db,            // *gorm.DB（来自 database.Manager）
    IDColumn:    "id",          // 默认 id
    LoginColumn: "email",       // 默认 email，FindByLogin 用
}
```

```go
type Admin struct {
    ID           uint64 `gorm:"primaryKey" json:"id"`
    Username     string `json:"username"`
    PasswordHash string `json:"-"`
}

func (a Admin) AuthIdentifier() string { return strconv.FormatUint(a.ID, 10) }
func (a Admin) AuthPassword() string   { return a.PasswordHash }
```

### 配置多个 Guard

```go
// 前置：db 来自 database.Manager.Default()/DB(name)。
env := config.NewEnv(".env")

// 1. 先把所有需要读取的配置读完(包含 logging),再统一检查 env.Err()
logCfg := logging.ConfigFromEnv(env)
userJWT := auth.JWTConfigFromEnv(env, "user")   // 读 JWT_* + JWT_USER_* 覆盖
adminJWT := auth.JWTConfigFromEnv(env, "admin") // 读全局 + JWT_ADMIN_* 覆盖
if err := env.Err(); err != nil {
    return err
}

logger, closeLog, err := logging.New(logCfg)
if err != nil {
    return err
}
defer closeLog()

users := auth.GORMProvider[User]{DB: db}   // db 已由上层取得
admins := auth.GORMProvider[Admin]{DB: db}

// refresh token 存储：数据库用 auth.NewDatabaseRefreshStore(db)（refresh_tokens 表）；
// 多实例/Redis 场景可先构造 redis 客户端再用 auth.NewRedisRefreshStore(client)；测试/单进程可用 auth.NewMemoryRefreshStore()。
refreshStore := auth.NewDatabaseRefreshStore(db)

userGuard := auth.JWT[User]{
    Name:         "user",
    Secret:       userJWT.Secret,
    Issuer:       userJWT.Issuer,
    TTL:          userJWT.TTL,          // access token TTL
    RefreshTTL:   userJWT.RefreshTTL,   // refresh token TTL
    RefreshStore: refreshStore,
    Provider:     users,
}

adminGuard := auth.JWT[Admin]{
    Name:         "admin",
    Secret:       adminJWT.Secret,
    Issuer:       adminJWT.Issuer,
    TTL:          adminJWT.TTL,
    RefreshTTL:   adminJWT.RefreshTTL,
    RefreshStore: refreshStore, // 同一个 store 可被多个 guard 共用；key 带 guard 名隔离
    Provider:     admins,
}

if err := userGuard.Validate(); err != nil {
    return err
}
if err := adminGuard.Validate(); err != nil {
    return err
}
```

### 登录签发与路由中间件

```go
// 登录（业务里校验密码后签发 access + refresh；这里用密码校验助手）
func Login(c *web.Context) (any, error) {
    var req struct {
        Email    string `json:"email" binding:"required,email"`
        Password string `json:"password" binding:"required"`
    }
    if err := c.ShouldBindJSON(&req); err != nil {
        return nil, err
    }

    u, err := users.FindByLogin(c.Request.Context(), req.Email)
    if err != nil || auth.CheckPassword(u, req.Password) != nil {
        return nil, web.NewBizError(40100, "邮箱或密码错误")
    }

    pair, err := userGuard.IssuePair(c.Request.Context(), u) // access + refresh（refresh 存哈希）
    if err != nil {
        return nil, err
    }
    return pair, nil // TokenPair{access_token, refresh_token, token_type, expires_in, refresh_expires_in}
}

// 刷新：客户端用 refresh_token 换新的一对；旧 refresh token 一次性消费（轮换）
func Refresh(c *web.Context) (any, error) {
    var req struct {
        RefreshToken string `json:"refresh_token" binding:"required"`
    }
    if err := c.ShouldBindJSON(&req); err != nil {
        return nil, err
    }
    pair, err := userGuard.Refresh(c.Request.Context(), req.RefreshToken)
    if err != nil {
        return nil, web.NewBizError(40100, "登录已过期，请重新登录")
    }
    return pair, nil
}

// 登出：撤销 refresh token（幂等）；access token 无状态，客户端自行丢弃，exp 前仍可能有效
func Logout(c *web.Context) (any, error) {
    var req struct {
        RefreshToken string `json:"refresh_token"`
    }
    if err := c.ShouldBindJSON(&req); err == nil {
        _ = userGuard.Revoke(c.Request.Context(), req.RefreshToken)
    }
    return struct{}{}, nil
}

// 受保护路由：把 guard.Middleware()（web.MiddlewareFunc）用 web.WrapMiddleware 挂到路由组
api := r.Group("/api/v1")
api.POST("/login", Login)

userGroup := api.Group("/user", web.WrapMiddleware(userGuard.Middleware()))
userGroup.GET("/profile", func(c *web.Context) (any, error) {
    u := auth.User[User](c) // *User；中间件已认证
    return UserResp{UserID: u.ID, Email: u.Email}, nil
})

adminGroup := api.Group("/admin", web.WrapMiddleware(adminGuard.Middleware()))
adminGroup.GET("/profile", func(c *web.Context) (any, error) {
    a := auth.User[Admin](c) // *Admin
    return AdminResp{UserID: a.ID, Username: a.Username}, nil
})
```

预期认证失败（未带/格式错的 token、token 过期/无效、用户不存在）时中间件返回 `web.NewBizError(40100, "未登录或登录已过期")` 并 `Abort`，Handler 不会执行；Provider/数据库故障或 guard 配置无效等内部错误以固定 `50000` + “系统内部错误”失败（debug 下也不回显内部细节），并在服务端日志记录原始原因（不含 token），同样 `Abort`。

## 配置

```go
type JWTConfig struct {
    Name       string        // guard 名（小写，[a-z0-9_]）；claim "guard" 用；默认 "default"
    Secret     string        // HS256 密钥；必填且 >= 32 字节；JWT_<NAME>_SECRET 或 JWT_SECRET
    Issuer     string        // iss；默认 JWT_ISSUER，再缺省用 APP_NAME（来自 config.AppFromEnv）
    TTL        time.Duration // access token 有效期；默认 JWT_TTL（默认 2h）；JWT_<NAME>_TTL 覆盖
    RefreshTTL time.Duration // refresh token 有效期；默认 JWT_REFRESH_TTL（默认 168h=7天）；JWT_<NAME>_REFRESH_TTL 覆盖
}

func JWTConfigFromEnv(env *config.Env, guard string) JWTConfig
```

| 配置键 | 默认 | 说明 |
|---|---|---|
| `JWT_SECRET` | 无，必填（使用某 guard 且该 guard 没有设置 `JWT_<NAME>_SECRET` 时） | HS256 签名密钥；至少 32 字节；缺失用 `env.Require` 记入 `env.Err()`；不打印/不拼错误 |
| `JWT_TTL` | `2h` | access token 有效期（`exp = iat + TTL`）；`env.Duration` 解析失败/负值记入 `env.Err()` 并回退默认；`JWT.Validate` 再检查 `<0`；生产可调短（如 15m） |
| `JWT_REFRESH_TTL` | `168h`（7 天） | refresh token 有效期（不写 refresh store 时用不到）；Go duration 格式，`168h` 不是 `7d` |
| `JWT_ISSUER` | `APP_NAME` | `iss` claim；空则回退 `gin-simple-framework` |
| `JWT_<NAME>_SECRET` | 继承 `JWT_SECRET` | 某个 guard 单独签名密钥（如 `JWT_ADMIN_SECRET`） |
| `JWT_<NAME>_TTL` | 继承 `JWT_TTL` | 某个 guard 单独 access TTL（如 `JWT_ADMIN_TTL=1h`） |
| `JWT_<NAME>_REFRESH_TTL` | 继承 `JWT_REFRESH_TTL` | 某个 guard 单独 refresh TTL |
| `JWT_<NAME>_ISSUER` | 继承 `JWT_ISSUER` | 某个 guard 单独 issuer（一般不需要） |

说明：

- `guard` 名规范化为小写、去空白；为空用 `"default"`；只允许 `[a-z0-9_]`，非法名字在 `JWT.Validate()` 报错。环境变量前缀为 `JWT_<UPPER_NAME>_`。
- **多 guard 的最小配置只需要一个 `JWT_SECRET`**：`user`、`admin` 共用同一密钥也没问题，因为每个 token 的 `guard` claim 必须等于当前 guard 的 `Name`，`user` 的 token 不能通过 `admin` guard；需要更强的密钥隔离时再加 `JWT_ADMIN_SECRET`。
- Secret 解析规则(`JWTConfigFromEnv(env, guard)`):先看 `JWT_<UPPER_GUARD>_SECRET`,存在且非空则用它;否则用 `JWT_SECRET`。只有需要回退且 `JWT_SECRET` 缺失/为空时记 `env.Require("JWT_SECRET")` 错误;各 guard 都写了独立 secret 时不需要全局 `JWT_SECRET`。一次调用只返回该 guard 的配置,多个 guard 各自调用。
- `JWTConfigFromEnv` 只读 env；`Provider`/`Extract`/`Now` 需要时在构造 `auth.JWT[U]` 时填。
- 环境变量缺失/长度不足:`env.Require` 负责缺 secret(回退路径);`JWT.Validate()` 检查生效 secret 长度 >=32、生效 Name 合法、生效 Issuer 非空、TTL/RefreshTTL >=0，以及 Provider 若实现 `Validate() error` 则调用它;`Validate()` 不修改接收者;示例在启动时调用 `Validate()`，有错直接失败启动。
- 原 `JWT_SECRET` 等值会经 `config.Env` 读取，错误消息不包含密钥值；不要打印 `JWTConfig.Secret`。

## 类型与 API

### 用户与 Provider

```go
type Authenticatable interface {
    AuthIdentifier() string // 用户主键字符串（数字 ID 建议 strconv.FormatUint）
}

type HasPassword interface {
    AuthPassword() string // 密码哈希（bcrypt）
}

type Provider[U any] interface {
    Find(ctx context.Context, id string) (*U, error) // 按 AuthIdentifier 加载用户
}

// 可选：登录按账号查询（FindByLogin）；GORMProvider 同时实现
type LoginProvider[U any] interface {
    FindByLogin(ctx context.Context, login string) (*U, error)
}

// 内置 GORM Provider；零字段用默认值
type GORMProvider[U any] struct {
    DB          *gorm.DB // 必填
    IDColumn    string   // 默认 "id"；只允许 [A-Za-z_][A-Za-z0-9_]*
    LoginColumn string   // 默认 "email"；FindByLogin 用；同样只允许标识符
}

func (p GORMProvider[U]) Validate() error // DB 非空、IDColumn/LoginColumn 合法;JWT.Validate 会调用它(若实现)
func (p GORMProvider[U]) Find(ctx context.Context, id string) (*U, error)
func (p GORMProvider[U]) FindByLogin(ctx context.Context, login string) (*U, error)
```

- `GORMProvider.Find`：`db.WithContext(ctx).Where(IDColumn + " = ?", id).First(&u)`；`gorm.ErrRecordNotFound` → `ErrUserNotFound`；其他 DB 错误原样包装返回;`DB==nil`/非法列名由 `Validate()` 与 Find 均返回 `ErrInvalidConfig`。
- `GORMProvider.FindByLogin`：按 `LoginColumn = ?` 查询；`ErrUserNotFound`/DB 错误同上。
- 列名不是 SQL 参数，必须校验标识符（只允许字母/数字/下划线且不以数字开头），非法返回 `ErrInvalidConfig`；不会把用户输入拼进 SQL。
- 自定义 Provider 只需实现 `Find`；需要登录时再实现 `FindByLogin`。

### JWT Guard

```go
type JWT[U Authenticatable] struct {
    Name         string        // guard 名；默认 "default"；只允许 [a-z0-9_]
    Secret       string        // HS256 密钥；必填 >= 32 字节
    Issuer       string        // iss；默认 "gin-simple-framework"
    TTL          time.Duration // access token 有效期；0 用默认 2h；<0 报错
    RefreshTTL   time.Duration // refresh token 有效期；0 用默认 168h；<0 报错
    Provider     Provider[U]   // 必填：按 sub 加载用户
    RefreshStore RefreshStore  // 可选：不配置则无 refresh token（Issue/Parse 仍可用）
    Extract      func(c *web.Context) string // 可选：提取 access token；默认 Authorization: Bearer <token>
    Now          func() time.Time // 可选：测试时钟；nil 用 time.Now
}

func (g JWT[U]) Validate() error
func (g JWT[U]) Issue(ctx context.Context, user *U) (string, error) // 只签发 access token
func (g JWT[U]) IssuePair(ctx context.Context, user *U) (TokenPair, error) // access + refresh（需要 RefreshStore）
func (g JWT[U]) Refresh(ctx context.Context, refreshToken string) (TokenPair, error) // 轮换 refresh，返回新的一对
func (g JWT[U]) Revoke(ctx context.Context, refreshToken string) error // 删除 refresh token（登出，幂等）
func (g JWT[U]) Parse(ctx context.Context, token string) (*U, error)
func (g JWT[U]) Authenticate(c *web.Context) (*U, error)
func (g JWT[U]) Middleware() web.MiddlewareFunc

// access + refresh 响应结构（IssuePair/Refresh 返回；JSON tags 可直接作为响应返回）
type TokenPair struct {
    TokenType        string `json:"token_type"`                   // "Bearer"
    AccessToken      string `json:"access_token"`
    RefreshToken     string `json:"refresh_token,omitempty"`
    ExpiresIn        int    `json:"expires_in"`                   // access TTL 秒
    RefreshExpiresIn int    `json:"refresh_expires_in,omitempty"` // refresh TTL 秒
}

// refresh token 存储接口（自定义数据库/内存/Redis 实现均可）
type RefreshRecord struct {
    UserID string `json:"user_id"`
}
type RefreshStore interface {
    Put(ctx context.Context, guard, hash string, record RefreshRecord, ttl time.Duration) error
    Consume(ctx context.Context, guard, hash string) (RefreshRecord, bool, error) // 原子取出并删除
    Delete(ctx context.Context, guard, hash string) error                       // 幂等删除
}

func NewRedisRefreshStore(client *redis.Client) RefreshStore // 生产用：key auth:refresh:<guard>:<hash>，Lua/GETDEL 原子消费
func NewMemoryRefreshStore() RefreshStore                    // 单进程/测试用；重启丢失
func NewDatabaseRefreshStore(db *gorm.DB) RefreshStore       // T71：表 refresh_tokens，原子 Consume；SQLite/PostgreSQL 走 DELETE ... RETURNING，MySQL 走 SELECT ... FOR UPDATE
func CreateRefreshTokensTable(ctx context.Context, s *database.Schema) error // T71：默认迁移 helper
func DropRefreshTokensTable(ctx context.Context, s *database.Schema) error   // T71：迁移回滚 helper
```

- `Validate`：Guard 名合法；`len(Secret) >= 32`；`Provider != nil`；`TTL >= 0`；`RefreshTTL >= 0`；`RefreshStore` 可以为 nil；否则 `errors.Join` 返回全部配置错误（`ErrInvalidConfig` 包装）。`Issue/Parse/Authenticate/IssuePair/Refresh/Revoke` 内部也会先校验，校验失败直接报错/fail-closed。
- `Issue`：`user == nil` 或缺 `Provider`/Secret 报错；取 `user.AuthIdentifier()`（空串报错）；生成 HS256 JWT：
  - header：`alg=HS256`, `typ=JWT`
  - claims：`sub=<AuthIdentifier>`、`guard=<Name>`、`iss=<Issuer>`、`iat=<now>`、`exp=<now+TTL>`；不写 `nbf`；无自定义 claims。
- `IssuePair`：`RefreshStore == nil` 返回 `ErrRefreshDisabled`；校验通过后签 access token（同 `Issue`），生成 32 字节 `crypto/rand` 的 refresh token（base64url 无 padding，约 43 字符），SHA-256 hex 后 `RefreshStore.Put(ctx, g.Name, hash, RefreshRecord{UserID: sub}, refreshTTL)`；Put 失败返回错误且不返回 token；成功返回 `TokenPair{TokenType:"Bearer", AccessToken, RefreshToken, ExpiresIn:int(ttl.Seconds()), RefreshExpiresIn:int(refreshTTL.Seconds())}`。原始 refresh token 不落库、不写日志。
- `Refresh`：需要 `RefreshStore`（nil 返回 `ErrRefreshDisabled`）；空/格式错误 refresh token
  → `ErrInvalidRefreshToken`；哈希后 `RefreshStore.Consume(ctx, g.Name, hash)` 原子取出并删除记录：`ok=false`（不存在/过期/已被消费）返回 `ErrInvalidRefreshToken`；`ok=true` 后按 `record.UserID` 调 `Provider.Find` 加载用户，找不到返回同时满足 `errors.Is(err, ErrInvalidRefreshToken)` 与 `errors.Is(err, ErrUserNotFound)` 的包装错误（中间件/HTTP 统一 40100）；成功后生成新 access token + 新 refresh token 并 `Put` 新记录（轮换：旧 refresh token 已消费，不可复用；新 token 重新获得完整 `RefreshTTL`，滑动过期）；任何存储/Provider 错误返回 error（fail-closed）。
- `Revoke`：空 token、不存在、已过期、或 `RefreshStore == nil` 都返回 nil（幂等 no-op）；否则哈希后 `RefreshStore.Delete(ctx, g.Name, hash)`；用于登出，多设备登录各自独立（只撤销当前 refresh token）。
- `Parse`：只接受 `HS256`；校验签名、`iss` 等于 `g.Issuer`、`guard` 等于 `g.Name`、`exp` 必须存在且未过期（`g.Now`），`sub` 非空；失败返回 `ErrTokenExpired`（`errors.Is` jwt expired）/`ErrTokenInvalid`（签名/算法/issuer/guard/sub 错误）；校验通过后 `Provider.Find(ctx, sub)`，找不到返回 `ErrUserNotFound`，其他 DB 错误包装返回。**不**信任 token 里的其他字段作为用户信息（只用 `sub` 回表加载最新用户）。
- `Authenticate(c)`：用 `Extract`（默认从 `Authorization: Bearer <token>` 取，大小写不敏感 `Bearer`，缺少/格式错返回 `ErrUnauthenticated`）取 token，再调 `Parse(c.Request.Context(), token)`。
- `Middleware`：返回 `web.MiddlewareFunc`（用 `web.WrapMiddleware(guard.Middleware())` 挂到路由组）。预期认证失败（`ErrUnauthenticated`/`ErrTokenInvalid`/`ErrTokenExpired`/`ErrUserNotFound`）：`c.Fail(web.NewBizError(40100, "未登录或登录已过期"))`、`c.Abort()`、不调用 `Next`（不向客户端暴露 token 失效原因）；其他内部错误（`Provider.Find` 的 DB/其他错误、`Validate` 配置错误）：`c.Fail(web.NewBizError(50000, "系统内部错误"))` 并把原始错误文本放进 `BizError.Cause` 的脱敏包装（日志记录原始原因、不含 token；`Cause` 上的 `context.DeadlineExceeded`/`io.EOF` 等不会触发 `web` 的 50400/40000 前缀分类），`c.Abort()`、不调用 `Next`；认证成功：把 `*U` 存进上下文（类型 key + guard 名 key），设置 `c.Set("user_id", uint64)`（当 `AuthIdentifier()` 可解析为 uint64 时，兼容 `web.Context.UserID()`），`c.Set("auth_guard", g.Name)`，然后 `c.Next()`。
- `Extract` 自定义：返回空串视为未登录；例如从 Cookie 取 token：`Extract: func(c *web.Context) string { v, _ := c.Cookie("access_token"); return v }`（自定义函数负责去掉 `Bearer ` 前缀如果需要）。

### 当前用户与密码辅助

```go
func User[U any](c *web.Context) *U              // 按 U 类型取当前 guard 写入的用户；未认证返回 nil
func UserFrom[U any](c *web.Context, guard string) *U // 同一用户类型被多个 guard 使用时按 guard 名取
func HashPassword(plain string) (string, error)  // bcrypt.GenerateFromPassword(plain, bcrypt.DefaultCost)
func CheckPassword(user HasPassword, plain string) error // bcrypt 比对；不匹配返回 ErrInvalidCredentials
```

- 一个用户类型对应一个 guard 时直接用 `auth.User[models.User](c)`；同一类型（如 `models.User`）同时有 `user` 和 `admin` 两个 guard 时用 `auth.UserFrom[models.User](c, "admin")`（中间件按 guard 名分别存）。
- `auth.User[U](c)` 返回 `*U`，路由未挂对应 guard 中间件或类型不匹配时返回 `nil`；中间件保证受保护路由非 nil，Handler 仍可防御性判空。
- `HashPassword` 使用 bcrypt 默认 cost（10）；密码超过 72 字节返回错误；`CheckPassword` 传入 user 为 nil 返回错误；比对失败返回 `ErrInvalidCredentials`（不区分用户不存在/密码错误，避免用户枚举）；密码哈希由业务存储，auth 不做用户表/密码重置。

### 错误

```go
var (
    ErrUnauthenticated     = errors.New("auth: unauthenticated")
    ErrTokenExpired        = errors.New("auth: token expired")
    ErrTokenInvalid        = errors.New("auth: invalid token")
    ErrUserNotFound        = errors.New("auth: user not found")
    ErrInvalidCredentials  = errors.New("auth: invalid credentials")
    ErrInvalidConfig       = errors.New("auth: invalid config")
    ErrRefreshDisabled     = errors.New("auth: refresh token disabled")
    ErrInvalidRefreshToken = errors.New("auth: invalid refresh token")
)
const CodeUnauthenticated = 40100 // web 业务码
```

- 业务直接调 `guard.Parse/Authenticate` 时可用 `errors.Is` 判断；通过中间件时**预期认证失败**（`ErrUnauthenticated`/`ErrTokenInvalid`/`ErrTokenExpired`/`ErrUserNotFound`）映射为业务码 `40100` + 通用消息；Provider/数据库等内部错误与配置错误走固定 `50000`/“系统内部错误”并记录原始原因（即使原因是 `context.DeadlineExceeded`/`io.EOF` 也保持 50000；固定 `40100` 仅限预期认证失败）。

## 行为规则

### JWT 与安全

- 算法只支持 HS256（HMAC-SHA256）；拒绝 `alg=none` 及其他算法（显式 `jwt.WithValidMethods([]string{"HS256"})`）。
- 密钥要求：`len(Secret) >= 32` 字节；密钥从环境变量读取，缺失/过短启动失败；不要把密钥写入日志/错误/响应；多次 `JWTConfigFromEnv` 读同一个全局 `JWT_SECRET` 不会造成重复占用。
- Claims 隔离：`guard` claim 必须等于 guard 的 `Name`；即使多个 guard 共用同一密钥，user token 也不能通过 admin guard；`iss` 必须匹配；`sub` 仅作为主键去 `Provider.Find` 加载用户，用户被删除/禁用后旧 token 立即失效（`ErrUserNotFound`）。
- TTL/时钟：`Issue`/`IssuePair` 用 `Now`（默认 `time.Now`）生成 `iat`/`exp`；`Parse` 用同一时钟校验，不额外做 leeway（时钟偏差要求部署机 NTP 同步）；access token 过期后用 refresh token 换新的一对，不直接刷新 access token。
- Token 提取：默认 `Authorization: Bearer <token>`；`Extract` 自定义时返回完整 JWT 字符串（不含 Bearer 前缀）；refresh token 不走 Authorization 头（放 body/安全 Cookie 由业务决定）。
- 无状态 access token：服务端不存 session/黑名单；access token 无法单独吊销，到期前仍有效；登出撤销 refresh token，客户端丢弃 access token；需要全部立即失效可轮换 `JWT_SECRET`（所有已发 token 失效）。
- 错误信息：预期认证失败的中间件响应固定 `40100`/“未登录或登录已过期”，不区分过期/签名错误/用户不存在；Provider/数据库等内部错误返回固定 `50000`/“系统内部错误”（debug 下也不回显内部细节）并在服务端日志记录原因，日志不打印 access/refresh token 原文、Secret 或密码。

### Refresh Token

- **形态**：refresh token 是随机不透明串（32 字节 crypto/rand，base64url 无 padding，约 43 字符），不是 JWT；只返回给客户端一次；服务端只保存 SHA-256 hex 哈希及 `RefreshRecord{UserID}`，不保存原文。不要把 refresh token 当 access token 放 `Authorization` 头（它会因不是 JWT 被 `Parse` 拒绝）。`NewRedisRefreshStore(client *redis.Client)` 的 `redis.Client` 是框架 `redis` 包类型（见 [redis.md](redis.md)）。
- **存储 key**：`RefreshStore` 接收 `guard`（小写）和 token 哈希；内置 Redis 实现 key 为 `auth:refresh:<guard>:<hash>`（再经 redis.Client 连接前缀），TTL = `RefreshTTL`；同一个 Redis store 可被多个 guard 共用，guard 名保证隔离。内存实现 `NewMemoryRefreshStore()` 仅供测试/单进程，重启丢失、多实例不共享。
- **原子一次性消费**：`Refresh` 先 `Consume`（Redis：Lua `GET`+`DEL` 或 `GETDEL` 原子；Memory：锁内读出并删除），再签发新 token；同一 refresh token 并发刷新只有一个成功，其余得到 `ErrInvalidRefreshToken`；旧 token 消费后不可复用（轮换）；不实现 refresh token 家族/重用检测（检测到重用只按无效处理，不吊销整个会话家族）。
- **TTL**：`RefreshTTL <= 0` 用默认 168h；`<0` 在 Validate 报错；每次 `Refresh` 成功签发的新 refresh token 获得完整 `RefreshTTL`（滑动续期，没有绝对会话上限；可后续加 `RefreshMaxAge`）。`RefreshStore.Put` 错误时 `IssuePair`/`Refresh` 返回错误，不返回半成品 token。
- **用户状态**：`Refresh` 用记录的 `UserID` 调 `Provider.Find` 重新加载用户；用户被删除/禁用时刷新失败，返回同时满足 `errors.Is(err, ErrInvalidRefreshToken)` 和 `errors.Is(err, ErrUserNotFound)` 的包装错误（旧 refresh token 已原子消费，客户端需重新登录）；不直接用 refresh 记录里的旧信息签发 token。
- **Revoke/登出**：`Revoke(ctx, refreshToken)` 哈希后 `Delete`；空串、不存在、已过期都返回 nil（幂等）；只撤销当前设备的 refresh token，多设备登录互不影响；无“登出全部设备”（可后续按 user 索引）。
- **存储错误**：Redis/存储不可用、序列化/协议错误直接返回 error（fail-closed），不会跳过校验签发 token；错误日志不包含原始 refresh token。
- **安全传输**：refresh endpoint 只接收 POST（不要把 refresh token 放 URL query）；Web 场景建议 HttpOnly + Secure + SameSite Cookie 存 refresh token，移动端用安全存储；access token 不落 localStorage 的取舍由前端决定。
- **内存 store**：`NewMemoryRefreshStore` 惰性过期（无后台清理）；并发安全；单进程内有效；禁止用于多实例生产（各实例看不到彼此的 refresh token）。
- **自定义 store**：实现 `RefreshStore` 即可接数据库等；`Consume` 必须原子（如事务/`DELETE ... RETURNING`/行锁），`Delete` 幂等；键包含 guard + hash，存储记录只放 `UserID`。

### 多 Guards 与上下文

- Guard 是值类型 `JWT[U]`，每个 guard 有自己的 `Name`、`Secret`、`Issuer`、`TTL`、`RefreshTTL`、`RefreshStore`、`Provider` 与路由中间件；多身份 = 多个 `JWT[User]` / `JWT[Admin]` 实例，互不共享 token 校验规则；refresh token 存储 key 带 `guard` 名，多 guard 共用一个 RefreshStore 也不会串用。
- 路由组挂载：`web.WrapMiddleware(userGuard.Middleware())`、`web.WrapMiddleware(adminGuard.Middleware())`；可同时挂多个中间件（顺序执行）；同一请求经过多个 guard 中间件时，后认证成功的 guard 覆盖 `user_id`/`auth_guard` 与同名类型 key，需按 guard 名区分时用 `auth.UserFrom[U](c, guard)`。
- 上下文 key：类型 key `auth.User[U](c)` 与 guard 名 key `auth.UserFrom[U](c, guard)` 同时写入；`c.UserID()` 兼容处理：仅当 `AuthIdentifier()` 是十进制 uint64 时设置 `user_id`；非数字 ID（UUID/string）请用 `auth.User[U](c).AuthIdentifier()`，`c.UserID()` 返回 0。
- 多 Guard 用户类型建议不同（`models.User` / `models.Admin`）；如果共用同一类型（例如管理员存在 User 的 role 字段），必须给两个 guard 不同 `Name`，并用 `UserFrom` 或只在一个路由组使用一个 guard。
- Token 签发用对应的 guard：`userGuard.Issue`/`IssuePair` 得到的 access token 只能通过 `userGuard` 认证；`adminGuard` 会因 `guard` claim 不匹配拒绝；refresh token 也按 guard 隔离。
- 并发安全：`JWT[U]` 值在配置后只读，可并发调用 `Issue/IssuePair/Refresh/Revoke/Parse/Authenticate/Middleware`；`RefreshStore`、`Now`/`Extract`/`Provider` 必须并发安全。
- **默认值解析**：`Validate()` 只校验不修改接收者；`Issue/IssuePair/Refresh/Parse/Authenticate/Middleware` 内部使用生效值:Name 空 -> `"default"`,Issuer 空 -> `"gin-simple-framework"`,TTL==0 -> 2h,RefreshTTL==0 -> 168h,Now nil -> `time.Now`;TTL/RefreshTTL <0 在 Validate 报错;Secret 长度不足在 Validate 报错。

### GORM Provider

- `DB` 必须非 nil（空指针返回 `ErrInvalidConfig`）；`IDColumn`/`LoginColumn` 默认 `id`/`email`，必须匹配 `^[A-Za-z_][A-Za-z0-9_]*$`，否则返回 `ErrInvalidConfig`（防止标识符注入）。
- `Find`/`FindByLogin` 用 `db.WithContext(ctx)` 执行，不缓存用户；每次认证都会查一次数据库（高并发场景可自行实现带缓存的 `Provider[U]`）。
- 支持 MySQL/PostgreSQL/SQLite，遵循 database 模块连接和时区；不定义 gorm model；数据库 refresh_tokens 表由 `CreateRefreshTokensTable`/`DropRefreshTokensTable` 迁移 helper 创建（应用迁移调用）。
- 表/列映射由业务 model（`gorm` 约定或 TableName）决定；软删除（gorm `DeletedAt`）自动生效（删除的用户认证失败）。

## 文件布局

```text
auth/
├── jwt.go        // JWT[U]、JWTConfig、JWTConfigFromEnv、Issue/Parse/Authenticate/Middleware、Validate
├── refresh.go    // TokenPair、RefreshStore、RefreshRecord、IssuePair/Refresh/Revoke、Redis/Memory store
├── refresh_database.go // NewDatabaseRefreshStore、Create/DropRefreshTokensTable
├── context.go    // User[U]、UserFrom[U]、上下文 key、user_id 兼容、CodeUnauthenticated
├── provider.go   // Authenticatable、Provider[U]、LoginProvider[U]、GORMProvider[U]
├── password.go   // HasPassword、HashPassword、CheckPassword
├── errors.go     // 错误哨兵
└── *_test.go
```

示例：

```text
examples/auth/
├── main.go
├── models.go
└── .env.example
```

## 边界与不做

- 不做 Session/Cookie 认证、单点登录、OAuth/OIDC；refresh token 为一次性轮换的不透明 token（Redis/Memory/数据库 `refresh_tokens` store，可自定义 `RefreshStore`），不做 refresh token 家族重用检测/“登出全部设备”/绝对会话上限；access token 无状态黑名单，登出后 exp 前仍有效。
- 不做 RS256/ES256/密钥轮换（JWKS）；需要非对称签名或密钥轮换时后续在 `JWT.Validate/Parse` 里加 KeyFunc，不改 Guard 调用方式。
- 不做 RBAC/权限码/Ability；资源级授权（`Policy`/`Gate`/`Before`/`Require`）由可选独立包 [`policy`](policy.md) 提供（不进入 `app` 装配）；guard 只解决“你是谁”。
- 不做用户 CRUD/注册/找回密码/邮箱验证/密码强度策略；`HashPassword/CheckPassword` 只提供 bcrypt 哈希与比对。
- 不做自定义 claims 签发（roles/tenant 等放 JWT）；需要时通过 `Provider.Find` 加载完整用户后从数据库/缓存取，避免旧 claims 过期问题。
- 内置 Redis/Memory/数据库 `refresh_tokens` 三种 RefreshStore 实现（数据库实现见「数据库 RefreshStore（已实现，T71）」）；不把 refresh token 存进 access JWT 或 Cookie helper。
- 不做 `auth.Manager`/全局容器/自动扫描模型/自动注册；多 guard 在业务装配处（routes/服务）显式构造并挂到路由组；不依赖反射注册用户类型。
- 应用骨架（框架 `app` 包）不内置 auth：`app.Options.Packages` 仅保留给自定义扩展（内置 Database/Redis/Cache/Queue/Filesystem/APIDoc/WebSocket 由 `app.Options.Modules` 显式启用，见 [app.md](app.md)「显式模块装配（Options.Modules）」）；`Options.Routes` 签名为 `func(*routing.Engine, *app.App) error`，需要 JWT 时由业务在 `Routes` 中手动调用 `auth.JWTConfigFromEnv(a.Env, ...)`、构造 `auth.JWT[U]`、`Validate()` 再注入中间件；错误通过 `Routes` 返回 error 中止启动；没有用户概念的系统完全不引入 auth、不读取 `JWT_*`。
- 认证失败不返回具体原因（防探测）；日志/响应中不打印 token、密码、Secret。

## 数据库 RefreshStore（已实现，T71）

- 表名已确认：`refresh_tokens`（不是 `personal_access_tokens`；access token 仍是无状态 JWT，不落库）。
- 字段：`id` 主键、`guard`（varchar 64，not null）、`token_hash`（char 64，not null，SHA-256 hex）、`user_id`（varchar 64，not null）、`expires_at`（datetime/timestamp，not null）、`created_at`（timestamp）；唯一索引 `(guard, token_hash)`，普通索引 `expires_at`。
- `auth.NewDatabaseRefreshStore(db *gorm.DB)` 使用固定表 `refresh_tokens`；`db == nil` 时所有操作返回错误（fail-closed）。`auth.CreateRefreshTokensTable`/`DropRefreshTokensTable` 基于 `database.Schema`，供应用默认迁移调用。
- `Put`：写入/替换 `(guard, token_hash)` 的 `user_id` 与 `expires_at = now + ttl`；不保存原始 refresh token。
- `Consume`：用 `database.DialectorName` + `database.ParseDialect` 识别方言（不支持返回 `auth: consume database refresh token: unsupported dialect %q`），按 `SupportsDeleteReturning()` 分发：SQLite/PostgreSQL 用单语句 `DELETE ... WHERE guard/token_hash/未过期 RETURNING user_id` 原子删除并返回记录；MySQL 用事务内 `SELECT ... FOR UPDATE` 后条件 `DELETE`；保证并发下同一 refresh token 至多成功一次，不存在/已过期/已消费返回 `ok=false`；`Delete` 幂等。
- 过期记录可惰性处理（`Consume` 不返回过期记录；查询按 `expires_at > now`），不要求后台清理任务；错误包装为 `auth: ...` 且不包含 token/hash 原文。
- 测试：`TestDatabaseRefreshStore` 覆盖 SQLite 往返、过期、重复消费、多 guard 隔离、并发 `Consume` 只有一个成功（`-race`）、`db==nil`/SQL 错误 fail-closed、Put/Delete 幂等；现有 Redis/Memory store 测试不变。
- `examples/app` 已增加默认迁移 `refresh_tokens`（T72）与 `queue_jobs`；`routes.go` 使用 `NewDatabaseRefreshStore(a.DB.Default())`，不再要求 Redis；`examples/app` 默认栈为 SQLite + memory cache + database queue + local filesystem（T72 已完成；`docs/scaffold.md` 完整版模板同步 source 已具备该默认栈）。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 配置读取 | `JWTConfigFromEnv(env,"user")`/`("admin")` 读全局 `JWT_SECRET`/`JWT_TTL`/`JWT_REFRESH_TTL`/`JWT_ISSUER` 与 `JWT_<NAME>_*` 覆盖；缺 secret 时 `env.Require` 记错；guard 名归一化；issuer 缺省取 APP_NAME 再回退默认值；TTL/RefreshTTL 默认值与非法值；env.Err 汇总且不含密钥值 | `go test ./auth -run TestConfig` |
| Validate | 缺 Provider、secret < 32 字节、非法 guard 名、负 TTL 返回 ErrInvalidConfig；空 guard 名/0 TTL/空 issuer 用默认值；合法配置通过 | `go test ./auth -run TestValidate` |
| Issue/Parse | `Issue` 生成 HS256 JWT，含 sub/guard/iss/iat/exp；`Parse` 成功返回通过 Provider 加载的用户；签名错误、alg=none/RS256、issuer 不符、guard 不符、空 sub、过期 token 分别返回 ErrTokenInvalid/ErrTokenExpired；Provider 找不到用户返回 ErrUserNotFound；用户删除后旧 token 失效 | `go test ./auth -run TestJWT` |
| 多 Guards | `userGuard` 签发的 token 用 `adminGuard` Parse 返回 ErrTokenInvalid（guard 不符）；共用同一 secret 时仍然隔离；不同 guard 各自 TTL/secret/refresh TTL/provider 互不影响；同类型多 guard 时 `UserFrom` 按名取到对应用户；refresh token 按 guard key 隔离 | `go test ./auth -run TestMultiGuard` |
| Refresh Token | `RefreshStore=nil` 时 IssuePair/Refresh 返回 ErrRefreshDisabled、Issue 仍可用；IssuePair 返回 access+refresh（TokenPair 字段/TTL 秒）；存储只保存 SHA-256 哈希与 user_id，不保存原始 refresh token；旧 refresh token 消费后不可复用；并发用同一 refresh token 只有一个成功，其余 ErrInvalidRefreshToken；用户删除后 Refresh 失败；Put/Consume 错误 fail-closed；RefreshTTL 默认 168h、每次刷新滑动续期；Refresh 不修改 access token 校验规则 | `go test ./auth -run TestRefresh` |
| Refresh Store | Memory store Put/Consume/Delete、过期、并发安全 `-race`；Redis store（miniredis）：key `auth:refresh:<guard>:<hash>` 带 TTL、Consume Lua 原子、Delete 幂等、不误删其他 guard/用户、Redis 错误返回；自定义 RefreshStore 实现测试 | `go test ./auth -run TestRefreshStore` |
| 数据库 RefreshStore（T71） | `refresh_tokens` 表/helper、Put/Consume/Delete、TTL 过期、多 guard 隔离、并发 Consume 只有一个成功、db 为空/SQL 错误 fail-closed、原始 token 不落库 | `go test -count=1 -v ./auth -run '^TestDatabaseRefreshStore$'`；`go test -race -count=1 ./auth -run '^TestDatabaseRefreshStore$'` |
| Revoke | Revoke 删除 refresh token 后 Refresh 返回 ErrInvalidRefreshToken；不存在/空串/已过期幂等返回 nil；只撤销当前 token，不影响同一用户其他登录的 refresh token；不删除 access token（仍可解析到 exp） | `go test ./auth -run TestRevoke` |
| Middleware | 未带 token/格式错/过期/无效 token/用户不存在 → 返回 `BizError` code 40100 固定消息、Abort、Handler 不执行；有效 token → 设置 `auth.User[U](c)`、`UserFrom`、`auth_guard`、数字 ID 时 `c.UserID()` 可读；非数字 ID 不设置 user_id；自定义 Extract 生效；`User[U]` 未认证返回 nil | `go test ./auth -run TestMiddleware` |
| Middleware 错误分类 | Provider 返回 DB 错误/`io.ErrUnexpectedEOF`/`context.DeadlineExceeded` → 固定 `50000` 内部消息、Abort、Handler 不执行，日志含原始原因且不含 access token；缺 token/无效 token/过期 token/用户不存在 → 固定 `40100` 消息；配置无效等非预期错误同样走 `50000` | `go test ./auth -run TestMiddlewareErrorClassification` |
| Provider/GORM | 自定义 Provider 实现 Find；GORMProvider 在 sqlite 临时库 Find/FindByLogin 正确；未找到映射 ErrUserNotFound；DB 错误返回；非法 IDColumn/LoginColumn/DB nil 返回 ErrInvalidConfig；特殊字符 ID 通过绑定参数安全查询 | `go test ./auth -run TestProvider` |
| 密码辅助 | HashPassword 生成 bcrypt 可被 CheckPassword 验证；错误密码/空 hash 返回 ErrInvalidCredentials；>72 字节密码报错；hash 不含明文 | `go test ./auth -run TestPassword` |
| 并发/竞态 | 并发 Issue/Parse/Authenticate/Middleware（只读 Guard）在 `go test -race ./auth` 下无竞态 | `go test -race ./auth` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 接入方式 | 独立可选包，手动注入：不进入应用骨架/Packages/App 字段；业务在 routes/服务里构造 guard、Validate 并加到路由组；无用户系统不引入、不读 `JWT_*`、不需要 `JWT_SECRET`；无全局单例/自动注册 |
| 认证方式 | access token 无状态 JWT，HS256（HMAC-SHA256）；密钥 `JWT_SECRET` >= 32 字节；refresh token 为随机不透明串，哈希后存 RefreshStore（Redis/Memory/数据库 `refresh_tokens`/自定义），TTL 默认 7 天 |
| 多 Guards | 多个值类型 `auth.JWT[U]`，各自 Name/Secret/Issuer/TTL/RefreshTTL/RefreshStore/Provider，挂到各自路由组；token `guard` claim 隔离；默认共用 `JWT_SECRET`，可用 `JWT_<NAME>_SECRET` 覆盖（各 guard 均有独立 secret 时全局 `JWT_SECRET` 可不设）；refresh key 带 guard 隔离 |
| 默认值/校验 | `Validate()` 只读不修改：Secret≥32、Name 合法、Issuer 非空、TTL/RefreshTTL≥0、Provider 若实现 `Validate()` 则调用；生效默认 Name=default、Issuer=gin-simple-framework、TTL=2h、RefreshTTL=168h；`Revoke` 在 RefreshStore=nil 时返回 nil；Refresh 遇用户被删返回同时匹配 ErrInvalidRefreshToken 与 ErrUserNotFound 的包装错误 |
| 配置读取 | `JWTConfigFromEnv(env, guard)` 读 `JWT_SECRET`/`JWT_TTL`（默认 2h）/`JWT_REFRESH_TTL`（默认 168h）/`JWT_ISSUER`（默认 APP_NAME），并支持 `JWT_<NAME>_SECRET/TTL/REFRESH_TTL/ISSUER` 覆盖；缺 secret 记入 `env.Err()` |
| 用户/Provider | `Authenticatable{AuthIdentifier() string}`；`Provider[U]{Find(ctx,id)}`；可选 `LoginProvider[U]{FindByLogin(ctx,login)}`；内置 `GORMProvider[U]`（IDColumn 默认 id、LoginColumn 默认 email） |
| Claims/校验 | sub/guard/iss/iat/exp；只接受 HS256；校验签名、iss、guard、exp（必需）、sub 非空；按 sub 调 Provider.Find 加载最新用户；不校验 nbf、无 leeway、无自定义 claims |
| 取用户 | 中间件写入类型 key + guard 名 key；`auth.User[U](c)`、`auth.UserFrom[U](c, guard)`；`user_id` 仅当 ID 是 uint64 时写入以兼容 `web.Context.UserID()` |
| 中间件失败 | 预期认证失败（`ErrUnauthenticated`/`ErrTokenInvalid`/`ErrTokenExpired`/`ErrUserNotFound`）→ `web.NewBizError(40100, "未登录或登录已过期")` + Abort，不区分过期/无效/用户不存在、不向客户端泄露细节；内部错误（Provider DB/配置，含以 `context.DeadlineExceeded`/`io.EOF` 为 cause 的错误）→ `web.NewBizError(50000, "系统内部错误")`（`Cause` 为脱敏包装，日志记录原始原因、不含 token，不吃 `web` 的 40000/50400 前缀分类）+ Abort |
| Token 提取 | 默认 `Authorization: Bearer <token>`；`Extract func(*web.Context) string` 可自定义（Cookie 等） |
| 密码 | `HashPassword`/`CheckPassword`（bcrypt 默认 cost）作为登录辅助；`HasPassword{AuthPassword() string}`；不做注册/找回密码 |
| Refresh Token | `IssuePair` 签 access+refresh；`Refresh(ctx, refreshToken)` 原子 Consume 旧 token + 轮换新 token 对 + 重新 `Provider.Find` 用户；`Revoke(ctx, refreshToken)` 幂等删除（登出）；刷新滑动续期、无绝对会话上限；单设备会话，无家族复用检测/登出全部；Redis/数据库 refresh store 内置，Memory 仅测试 |
| 刷新/吊销 | access token 无状态不可单独吊销（exp 前有效）；登出撤销 refresh token；轮换 `JWT_SECRET` 使全部 access token 失效；不做 access token 黑名单/Refresh 家族检测 |
| 授权 | `auth` 只认证身份；资源级授权使用可选独立包 [`policy`](policy.md)（`Policy`/`Gate`/`Before`/`Require`）；RBAC/权限码不在 `auth` 范围 |
