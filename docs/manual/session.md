# session 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/session/`
> 设计文档：[docs/session.md](../session.md)｜[docs/cookie.md](../cookie.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `session.Open` + `Manager.Middleware()` 提供可选的服务端会话：Cookie 只保存随机不透明 Session ID，数据放 Memory / Database / Redis Store；
- 请求级 `*session.Session` 提供 JSON 数据读写（`Put`/`Get`/`Has`/`All`/`Forget`/`Flush`）与泛型 `Value[T]`/`ValueOr[T]`/`Pull[T]`；
- Flash 消息（当前请求 + 下一次请求可读，之后自动清除）与 `Now`/`Reflash`/`Keep`；
- 登录后 `Regenerate` 更换 Session ID 防固定，`Invalidate` 清空换 ID，`Destroy` 清空并让 Cookie 立即过期；
- Store 可插拔：内置 Memory（单进程）、Database（SQLite/MySQL/PostgreSQL）、Redis；也可实现 `Store` 用 `session.New` 注入。

`session` 是独立可选包，不进入 `app` 装配；完整配置、Store 行为与边界见 [docs/session.md](../session.md)。

## 运行前准备

- Go 1.27.3 及以上。
- 示例 [`examples/session/.env.example`](../../examples/session/.env.example) 显式使用 `SESSION_DRIVER=memory`，**无需外部服务**；Session Cookie 属性继承 `cookie.Jar`（`COOKIE_*`，示例未配置密钥，仅普通会话 Cookie 即可）。
- 生产切换 `database`/`redis` 需要对应管理器与迁移（见本页「功能：Store 三种实现」），并标明外部依赖；没有这些服务时保持 `memory` 即可运行。

```bash
cd examples/session
cp .env.example .env
```

## 快速开始

```bash
cd examples/session
cp .env.example .env
go build -o /tmp/gsf-session-demo .
HTTP_PORT=18086 /tmp/gsf-session-demo &
SERVER_PID=$!
JAR=/tmp/gsf-session.jar

curl -s -c "$JAR" "http://127.0.0.1:18086/me"
# 未登录: {"code":40100,"msg":"未登录","data":null}

curl -s -b "$JAR" -c "$JAR" -X POST "http://127.0.0.1:18086/login" \
  -H 'Content-Type: application/json' -d '{"user_id":"1001"}'
# 预期 data.user_id=1001；登录后 Session ID 已轮换，Cookie 写入新 ID

curl -s -b "$JAR" -c "$JAR" "http://127.0.0.1:18086/me"
# 预期 data={"user_id":"1001","notice":"欢迎回来"}（Flash 在本次请求可读）

curl -s -b "$JAR" -c "$JAR" "http://127.0.0.1:18086/me"
# 预期 data={"user_id":"1001"}（Flash 已过期）

curl -s -b "$JAR" -c "$JAR" -X POST "http://127.0.0.1:18086/logout"
# 预期 code=0；之后 /me 返回 40100

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-session-demo "$JAR"
```

## 功能：接入与中间件

示例中的初始化与挂载：

```go
jar, err := cookie.New(cookieCfg)
if err != nil {
	return
}

sess, err := session.Open(sessCfg, session.Dependencies{
	Cookie: jar,
	Logger: logger,
	// DB: dbMgr,    // SESSION_DRIVER=database 时传入
	// Redis: redisMgr, // SESSION_DRIVER=redis 时传入
})
if err != nil {
	return
}

r.Use(web.WrapMiddleware(sess.Middleware()))
```

- `Middleware` 进入 Handler 前读取 Cookie/加载 Store 并把 `*Session` 挂到请求上下文；没有有效会话时创建新 ID 并在 Handler 执行前写 Cookie；
- Handler 返回后：删除被轮换/销毁替换的旧 ID；已有会话或有修改/新建的会话保存 JSON payload；未触碰的新会话不落库；保存失败记录 `component=session` 错误日志，不覆盖已写响应；
- 路由内通过 `session.From(c)` 取当前会话；未挂中间件时返回 nil，业务需判空（示例返回 `50000`）；
- `*Session` 只在本次请求内有效，不要带到 goroutine 或请求结束后继续使用。

## 功能：数据读写与 Flash

登录处理器在 `Regenerate` 后写入普通数据与 Flash：

```go
s := session.From(c)
if s == nil {
	return nil, web.NewBizError(50000, "未启用会话中间件")
}

s.Regenerate() // 登录后更换 Session ID，防会话固定
if err := s.Put("user_id", req.UserID); err != nil {
	return nil, err
}
if err := s.Flash("notice", "欢迎回来"); err != nil {
	return nil, err
}
return MeResp{UserID: req.UserID}, nil
```

读取与泛型取值：

```go
userID, ok := session.Value[string](s, "user_id")
notice, _ := session.Value[string](s, "notice")
```

- 会话数据以 JSON 编码；`Put`/`Flash`/`Now` 遇到不可序列化值（如 channel/func）返回错误；`Value[T]` 缺失、为 nil 或类型不匹配返回零值与 false；
- `ValueOr[T](s, key, fallback)` 提供默认值；`Pull[T](s, key)` 读取并删除；`All()` 返回深拷贝；`Flush()` 清空数据与 Flash 但保留当前 ID；
- Flash 写入后当前请求与下一次请求可读，下一次请求保存时删除；`Now` 只在当前请求可见；`Reflash()` 延长本请求待过期 Flash 一次，`Keep(keys...)` 只延长指定键；`Forget(keys...)` 删除任意键；
- 示例中登录响应的 `Flash("notice", ...)` 在下一次 `GET /me` 返回 `notice`，再下一次请求即消失。

## 功能：ID 轮换与销毁

- `Regenerate()`：生成新 ID、保留数据、删除旧 ID；登录成功等场景使用（示例 `login` 调用）；
- `Invalidate()`：清空数据与 Flash 并生成新 ID、删除旧 ID；
- `Destroy()`：清空数据、标记删除旧 ID，并让浏览器 Cookie 立即过期（示例 `logout` 调用）；
- 三者都会在下次保存时删除旧 ID，并立即写响应 Cookie，**必须在 Handler 写出响应之前调用**；
- Cookie 中只有 Session ID（`crypto/rand` 32 字节 base64url，43 字符）；伪造或 Store 中不存在的 ID 一律按新会话处理；`SESSION_COOKIE` 改名后旧 Cookie 自然失效。

## 功能：Store 三种实现

| Store | 选择方式 | 依赖 / 说明 |
|---|---|---|
| Memory | `SESSION_DRIVER=memory` | 进程内 map + 锁，惰性过期；重启丢失；示例默认 |
| Database | `SESSION_DRIVER=database`（设计默认） | 复用 `database.Manager`；表默认 `sessions`，需先迁移 `session.CreateTable(ctx, schema, "sessions")`；过期行用 `PurgeExpired` 清理；`SESSION_DB_CONNECTION`/`SESSION_DB_TABLE` 可覆盖 |
| Redis | `SESSION_DRIVER=redis` | 复用 `redis.Manager`；key 为 `<Redis 前缀>session:<SHA-256(id) hex>`（不暴露原始 Session ID，Cookie 仍保存原始 ID），TTL 交给 Redis；旧版本 `session:<id>` 键不兼容读取、随 TTL 自然过期；`SESSION_REDIS_CONNECTION` 可覆盖；需要可访问 Redis |
| 自定义 | `session.New(store, jar, cfg, logger)` | 实现 `Store` 接口（`Load`/`Save`/`Delete`）显式注入 |

Database 驱动迁移辅助示例（设计文档形式）：

```go
func (CreateSessions) Up(ctx context.Context, s *database.Schema) error {
	return session.CreateTable(ctx, s, "sessions")
}

func (CreateSessions) Down(ctx context.Context, s *database.Schema) error {
	return session.DropTable(ctx, s, "sessions")
}
```

切换 database/redis 时除在 `.env` 设置 `SESSION_DRIVER` 与连接名外，还要在 `session.Dependencies` 传入对应 `DB`/`Redis` 管理器；示例只注入 `Cookie` 与 `Logger`（memory 无需外部依赖）。多实例部署必须使用共享后端（database 或 redis），memory 仅在单进程有效。

## 功能：配置与 Cookie 属性

- `SESSION_LIFETIME`（默认 `2h`，必须 > 0）同时作为 Session Cookie 的 `MaxAge`/`Expires` 与 Store TTL；每次通过中间件的请求刷新活跃时间与过期时间（滑动过期）；
- `SESSION_COOKIE`（默认 `session`）只允许 `[A-Za-z0-9_-]+`；`SESSION_DB_TABLE` 只允许合法标识符；
- Session Cookie 属性继承传入的 `cookie.Jar`（`COOKIE_PATH`/`COOKIE_DOMAIN`/`COOKIE_SECURE`/`COOKIE_SAMESITE`），`HttpOnly` 始终强制为 true；
- 非法 `SESSION_DRIVER`、非正时长、非法 Cookie 名或表名会在 `env.Err()` 记录；完整键与默认值见 [docs/session.md](../session.md)。

## 常见问题

- **默认驱动是哪个？** 设计默认 `database`；示例 `.env.example` 显式设置 `SESSION_DRIVER=memory` 以便无外部依赖运行；生产多实例请用 database 或 redis。
- **使用 database 驱动报错？** 需要传入 `Dependencies.DB` 并先执行 `session.CreateTable` 迁移；过期行可调 `PurgeExpired` 清理（不自动调度）。
- **使用 redis 驱动报错？** 需要传入 `Dependencies.Redis` 且能访问 Redis；key 自动带 Redis 连接前缀。
- **未挂中间件调用 `session.From` 会怎样？** 返回 nil；业务必须判断并返回错误（示例返回 `50000`）。
- **Flash 为什么只出现一次？** `Flash` 在下一次请求保存时清除；`Now` 只在当前请求可见；需要再保留一次调用 `Reflash`/`Keep`。
- **会话数据会加密吗？** 不会；Session 数据只做 JSON 编码，敏感数据不要放入 Session 或由 Store/业务自行加密。
- **登录后 Cookie 为什么变了？** `Regenerate` 会生成新 ID 并删除旧 ID，防止会话固定；调用必须在写响应之前。
- **并发请求同一会话会合并吗？** 不会；Session 是请求内可变对象，并发请求采用最后写入覆盖。

## 相关链接

- 设计文档：[docs/session.md](../session.md)、[docs/cookie.md](../cookie.md)、[docs/database.md](../database.md)、[docs/redis.md](../redis.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/session/](../../examples/session/)、[examples/session/main.go](../../examples/session/main.go)、[examples/session/.env.example](../../examples/session/.env.example)
- 手册：[用户开发者使用手册](README.md)、[cookie.md](cookie.md)、[csrf.md](csrf.md)
