# auth 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/auth/`
> 设计文档：[docs/auth.md](../auth.md)｜配置参考：[configuration.md](../configuration.md)｜数据库：[docs/database.md](../database.md)

## 能做什么

- 用泛型 JWT Guard `auth.JWT[U]` 做 HS256 access token 认证：Provider 按 ID 加载用户，中间件校验并把当前用户放进请求上下文；
- 登录时签发短效 access token + 随机不透明 refresh token；refresh token 只存 SHA-256 哈希，通过 `RefreshStore` 一次性消费并轮换；
- 内置三种 `RefreshStore`：Redis、Memory（单进程/测试）、数据库 `refresh_tokens` 表，也可自定义实现；
- 多身份就是多个 `JWT[User]` / `JWT[Admin]` 值：各自 Provider/密钥/TTL 与路由组，token 的 `guard` claim 做身份隔离；
- 提供 `GORMProvider[U]` 与自定义 `Provider[U]`、`HashPassword`/`CheckPassword` 密码辅助；
- `auth` 是独立可选包：不进入 `app` 装配，由业务在路由/服务里手动构造 Guard、`Validate()` 并注入路由组。

完整配置键、默认值、错误哨兵与安全边界见 [docs/auth.md](../auth.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上。
- **示例使用 Redis 作为 RefreshStore**，需要可访问的 Redis（默认 `127.0.0.1:6379`）；最小 `.env` 见 [`examples/auth/.env.example`](../../examples/auth/.env.example)（`JWT_SECRET` 至少 32 字节 + Redis 默认配置）。检查 Redis：

```bash
redis-cli -h 127.0.0.1 -p 6379 ping
# 预期: PONG
```

- 没有 Redis 时的替代路径：`auth.NewMemoryRefreshStore()` 仅适合单进程/测试；生产无 Redis 可用 `auth.NewDatabaseRefreshStore(db)`（SQLite/MySQL/PostgreSQL，[`examples/app/`](../../examples/app/) 默认采用该方案，无需 Redis）。示例保持 Redis RefreshStore，无 Redis 时验收应标注 SKIP 并说明原因。

```bash
cd examples/auth
cp .env.example .env
```

## 快速开始

```bash
cd examples/auth
cp .env.example .env
go build -o /tmp/gsf-auth-demo .
HTTP_PORT=18080 /tmp/gsf-auth-demo &
SERVER_PID=$!

curl -s -X POST "http://127.0.0.1:18080/api/v1/login" \
  -H 'Content-Type: application/json' \
  -d '{"email":"tom@example.com","password":"secret"}'
# 预期 code=0，data 含 token_type=Bearer、access_token、refresh_token、expires_in、refresh_expires_in

TOKEN=$(curl -s -X POST "http://127.0.0.1:18080/api/v1/login" \
  -H 'Content-Type: application/json' \
  -d '{"email":"tom@example.com","password":"secret"}' |
  python3 -c "import sys,json; print(json.load(sys.stdin)['data']['access_token'])")

curl -s -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:18080/api/v1/user/profile"
# 预期 code=0，data={"user_id":1001,"email":"tom@example.com"}

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-auth-demo
```

未带 token 访问受保护路由返回统一封套 `{"code":40100,"msg":"未登录或登录已过期","data":null}`（HTTP 200），不暴露过期/签名错误等细节。

## 功能：用户与 Provider

用户类型实现 `auth.Authenticatable`（`AuthIdentifier() string`）和可选的 `auth.HasPassword`（`AuthPassword() string`）：

```go
// examples/auth/models.go
type User struct {
	ID           uint64
	Email        string
	PasswordHash string
}

func (u User) AuthIdentifier() string { return strconv.FormatUint(u.ID, 10) }
func (u User) AuthPassword() string   { return u.PasswordHash }
```

Provider 负责按 ID 加载用户：

- 示例 [`examples/auth/models.go`](../../examples/auth/models.go) 用内存 `userStore` / `adminStore` 实现 `Find` 与 `FindByLogin`；
- 真实项目使用内置 `auth.GORMProvider[U]`：`GORMProvider[U]{DB: db}`（`IDColumn` 默认 `id`、`LoginColumn` 默认 `email`），列名必须是合法标识符；[`examples/app/internal/routes/routes.go`](../../examples/app/internal/routes/routes.go) 展示了数据库版本的接线；
- 自定义 Provider 只需实现 `Find(ctx, id)`；需要登录查询时再实现 `FindByLogin(ctx, login)`。找不到用户返回 `auth.ErrUserNotFound`。

密码辅助：`auth.HashPassword(plain)` 使用 bcrypt 默认 cost；`auth.CheckPassword(user, plain)` 比对失败返回 `auth.ErrInvalidCredentials`（不区分用户不存在/密码错误）。

## 功能：Guard 配置与多 Guards

从 env 读取每个 guard 的配置，必须在统一检查 `env.Err()` 前读完：

```go
userJWT := auth.JWTConfigFromEnv(env, "user")   // 读 JWT_* + JWT_USER_* 覆盖
adminJWT := auth.JWTConfigFromEnv(env, "admin") // 读全局 + JWT_ADMIN_* 覆盖
if err := env.Err(); err != nil {
	return
}

userGuard := auth.JWT[User]{
	Name:         "user",
	Secret:       userJWT.Secret,
	Issuer:       userJWT.Issuer,
	TTL:          userJWT.TTL,
	RefreshTTL:   userJWT.RefreshTTL,
	RefreshStore: refreshStore,
	Provider:     users,
}

adminGuard := auth.JWT[Admin]{
	Name:         "admin",
	Secret:       adminJWT.Secret,
	Issuer:       adminJWT.Issuer,
	TTL:          adminJWT.TTL,
	RefreshTTL:   adminJWT.RefreshTTL,
	RefreshStore: refreshStore, // 可共用；key 带 guard 名隔离
	Provider:     admins,
}

if err := userGuard.Validate(); err != nil {
	return
}
if err := adminGuard.Validate(); err != nil {
	return
}
```

- 多 guard 最小配置只需要一个 `JWT_SECRET`；需要隔离密钥/TTL/issuer 时用 `JWT_<NAME>_*` 覆盖；
- `Validate` 校验 guard 名、密钥长度（>=32 字节）、Provider、TTL/RefreshTTL 非负，并调用 Provider 的 `Validate()`（如实现）；失败启动即报错；
- token 携带 `sub`/`guard`/`iss`/`iat`/`exp`，只接受 HS256；`user` token 即使共用密钥也无法通过 `admin` guard（`guard` claim 不匹配）；`sub` 只作主键回表加载最新用户，用户删除后旧 token 立即失效。

## 功能：登录、刷新与登出

示例 [`examples/auth/main.go`](../../examples/auth/main.go) 的登录处理：

```go
u, err := store.FindByLogin(c.Request.Context(), req.Email)
if err != nil || auth.CheckPassword(u, req.Password) != nil {
	return nil, web.NewBizError(40100, "邮箱或密码错误")
}
pair, err := guard.IssuePair(c.Request.Context(), u) // access + refresh（refresh 只存哈希）
if err != nil {
	return nil, err
}
return pair, nil
```

刷新与登出：

```go
pair, err := guard.Refresh(c.Request.Context(), req.RefreshToken) // 旧 refresh 一次性消费并轮换
if err != nil {
	return nil, web.NewBizError(40100, "登录已过期，请重新登录")
}
// ...
_ = guard.Revoke(c.Request.Context(), req.RefreshToken) // 幂等撤销 refresh token
```

- `IssuePair` 返回 `TokenPair`（`token_type` 为 `Bearer`，`access_token`、`refresh_token`、`expires_in`、`refresh_expires_in`）；原始 refresh token 不落库、不写日志，只存 SHA-256 哈希与 `user_id`；
- `Refresh` 原子消费旧 refresh token 并签发新的一对（滑动续期，旧 token 立即失效）；同一 refresh token 并发刷新只有一个成功，其余返回无效；
- `Revoke` 删除 refresh token（空串/不存在/已过期均返回 nil）；access token 无状态，登出后 exp 前仍可能有效，客户端应丢弃；
- 签发/解析使用 `JWT_TTL`（默认 2h）与 `JWT_REFRESH_TTL`（默认 168h）；不要再把 refresh token 放到 `Authorization` 头里。

## 功能：RefreshStore 三种实现

`RefreshStore` 接口为 `Put`/`Consume`（原子取出并删除）/`Delete`，key 都带 guard 名，多个 guard 共用一个 store 不会串用：

| 实现 | 构造方式 | 适用场景 / 外部依赖 |
|---|---|---|
| Redis | `auth.NewRedisRefreshStore(rdb)` | 示例默认；多实例生产，需可访问 Redis；key 为 `auth:refresh:<guard>:<hash>`（再加 Redis 连接前缀），TTL=RefreshTTL |
| Database | `auth.NewDatabaseRefreshStore(db)` | 复用 SQLite/MySQL/PostgreSQL；无 Redis 可用；表 `refresh_tokens` 由迁移 `auth.CreateRefreshTokensTable` 创建，[`examples/app/`](../../examples/app/) 默认使用此实现与默认迁移 [`examples/app/migrations/20261222_create_refresh_tokens.go`](../../examples/app/migrations/20261222_create_refresh_tokens.go) |
| Memory | `auth.NewMemoryRefreshStore()` | 单进程/测试；重启丢失、多实例不共享，禁止用于多实例生产 |
| 自定义 | 实现 `auth.RefreshStore` | 其他存储；`Consume` 必须原子，`Delete` 幂等，记录只放 `UserID` |

示例中 Redis 连接来自 `redis.Open`：

```go
redisMgr, err := redis.Open(ctx, redisCfg, logger)
rdb, err := redisMgr.Client("default")
refreshStore := auth.NewRedisRefreshStore(rdb)
```

Database 版本（无需 Redis）的接线见 [`examples/app/internal/routes/routes.go`](../../examples/app/internal/routes/routes.go)：`auth.NewDatabaseRefreshStore(a.DB.Default())` + `auth.GORMProvider[model.User]{DB: a.DB.Default()}`。

## 功能：中间件与取当前用户

```go
userGroup := api.Group("/user", web.WrapMiddleware(userGuard.Middleware()))
userGroup.GET("/profile", func(c *web.Context) (any, error) {
	u := auth.User[User](c)
	if u == nil {
		return nil, web.NewBizError(40100, "未登录")
	}
	return UserProfileResp{UserID: u.ID, Email: u.Email}, nil
})
```

- `Middleware()` 默认从 `Authorization: Bearer <token>` 取 access token；可自定义 `Extract`；
- 预期认证失败（缺/格式错/过期/无效 token、用户不存在）统一 `c.Fail(web.NewBizError(40100, "未登录或登录已过期"))` 并 Abort，Handler 不执行；Provider/数据库故障或配置无效等内部错误返回固定 `50000`/“系统内部错误”并在日志记录原因（不含 token），同样 Abort；认证成功写入类型 key 与 guard 名 key，`auth.User[U](c)` 取当前用户，同一类型多个 guard 时用 `auth.UserFrom[U](c, guard)`；
- 当 `AuthIdentifier()` 可解析为十进制 uint64 时同时设置 `c.Set("user_id", ...)`，兼容 `web.Context.UserID()`；非数字 ID 请用 `AuthIdentifier()`；
- 多个 guard 中间件同时生效时，后认证成功的 guard 覆盖 `user_id`/`auth_guard` 与同名类型 key，按 guard 名区分请使用 `UserFrom`。

## 常见问题

- **示例必须依赖 Redis 吗？** 示例的 RefreshStore 使用 Redis；无 Redis 时可改用 `examples/app` 的 `NewDatabaseRefreshStore`（SQLite，无外部依赖）或单进程 `NewMemoryRefreshStore`。
- **refresh token 为什么要存哈希？** 服务端只保存 SHA-256 哈希，不保存原始 token；原始值只在签发响应返回一次，数据库/Redis 泄露不会直接得到可用 token。
- **旧 refresh token 为什么刷新失败？** 刷新时 `Consume` 原子取出并删除旧记录后再签发新的一对；旧 token 立即失效，重复使用返回 `ErrInvalidRefreshToken`。
- **登出后 access token 还能用吗？** 能用到 exp；access token 无状态不可单独吊销，登出只撤销 refresh token；需要全部立即失效可轮换 `JWT_SECRET`。
- **user 的 token 能访问 admin 路由吗？** 不能；每个 token 的 `guard` claim 必须等于当前 guard 的 `Name`，即使共用同一个 `JWT_SECRET` 也不通。
- **`auth` 会自动进入应用装配吗？** 不会；它不进入 `app.Options.Modules`，需要用户认证的项目在业务路由里手动构造并 `Validate()` Guard；没有用户概念的系统不需配置 `JWT_*`。
- **支持 RBAC/权限码吗？** 不支持；auth 只认证身份，授权由业务中间件或权限模块实现。
- **日志和错误会泄露 token/密码吗？** 预期认证失败只返回通用 40100 消息；内部错误返回固定 50000“系统内部错误”并在日志记录原因，不记录 token；`JWT_SECRET`、access/refresh token、密码哈希与明文都不应写入日志，业务需避免打印。

## 相关链接

- 设计文档：[docs/auth.md](../auth.md)、[docs/config.md](../config.md)、[docs/redis.md](../redis.md)、[docs/database.md](../database.md)、[docs/app.md](../app.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/auth/](../../examples/auth/)、[examples/auth/main.go](../../examples/auth/main.go)、[examples/auth/models.go](../../examples/auth/models.go)、[examples/auth/.env.example](../../examples/auth/.env.example)、[examples/app/internal/routes/routes.go](../../examples/app/internal/routes/routes.go)
- 手册：[用户开发者使用手册](README.md)
