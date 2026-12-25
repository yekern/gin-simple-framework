# policy 使用手册

> 状态：已实现｜日期：2026-12-25
> 示例：`examples/policy/`
> 设计文档：[docs/policy.md](../policy.md)｜配置参考：[configuration.md](../configuration.md)｜相关：[auth.md](auth.md)、[http.md](http.md)

## 能做什么

- 用 `Policy[U, R]` 回答“用户 U 能否对资源 R 执行动作 action”，把资源级权限判断从 Handler 的内联 `if` 收敛到策略类型；
- 用 `Gate[U]` 的 `New`/`Register`/`Before`/`Allow`/`Authorize` 显式注册策略、执行全局 `Before` 钩子（例如管理员放行）并统一判定；
- 用路由中间件 `Require[U]` / `RequireType[R]` 按“认证 → 加载资源 → 授权”顺序保护接口：未登录 40100、拒绝或无策略 40300、资源不存在等 loader 错误原样透传；
- 在公开路由或需要细粒度错误文案的 Handler 内直接调用 `Gate.Authorize`（访客传 `nil` user）；
- `policy` 是独立可选包：不进入 `app` 装配、无配置键、无全局默认 Gate；注册与判定并发安全（RWMutex 快照，回调在锁外执行）。

完整接口、错误语义与边界见 [docs/policy.md](../policy.md)，本页不重复维护契约表。

## 运行前准备

- Go 1.27.3 及以上，无需数据库、Redis 或外部服务（示例使用内存用户/文章存储）。
- `.env` 只需 `APP_*` 与 `JWT_SECRET`（至少 32 字节），示例只用 access token，见 [`examples/policy/.env.example`](../../examples/policy/.env.example)。

```bash
cd examples/policy
cp .env.example .env
```

## 快速开始

示例路由：`POST /api/login`、公开 `GET /api/posts/:id`、受保护 `POST /api/posts`、`PUT /api/posts/:id`、`DELETE /api/posts/:id`。预置用户 `alice@example.com`（作者）、`bob@example.com`（普通用户）、`admin@example.com`（管理员），密码均为 `secret`；文章 1 为公开文章，文章 2 为 Alice 的草稿。

```bash
cd examples/policy
cp .env.example .env
go build -o /tmp/gsf-policy-demo .
HTTP_PORT=18090 /tmp/gsf-policy-demo &
SERVER_PID=$!

# 访客公开文章 view 与草稿 view
curl -s http://127.0.0.1:18090/api/posts/1
# 预期 code=0，data 为“公开文章”
curl -s http://127.0.0.1:18090/api/posts/2
# 预期 code=40300，msg="无权查看该文章"

# 登录拿 access token（示例不使用 refresh token）
ALICE=$(curl -s -X POST http://127.0.0.1:18090/api/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"alice@example.com","password":"secret"}' |
  sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
BOB=$(curl -s -X POST http://127.0.0.1:18090/api/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"bob@example.com","password":"secret"}' |
  sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
ADMIN=$(curl -s -X POST http://127.0.0.1:18090/api/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@example.com","password":"secret"}' |
  sed -n 's/.*"token":"\([^"]*\)".*/\1/p')

# 作者读取草稿；无 token 创建返回 40100
curl -s -H "Authorization: Bearer $ALICE" http://127.0.0.1:18090/api/posts/2
curl -s -X POST http://127.0.0.1:18090/api/posts \
  -H 'Content-Type: application/json' -d '{"title":"noauth"}'

# 作者 create 成功，update 自己的文章成功；非作者 update 返回 40300；不存在资源透传 40400
curl -s -X POST http://127.0.0.1:18090/api/posts \
  -H "Authorization: Bearer $ALICE" -H 'Content-Type: application/json' \
  -d '{"title":"Alice 新文章"}'
curl -s -X PUT http://127.0.0.1:18090/api/posts/3 \
  -H "Authorization: Bearer $ALICE" -H 'Content-Type: application/json' \
  -d '{"title":"Alice 更新"}'
curl -s -X PUT http://127.0.0.1:18090/api/posts/3 \
  -H "Authorization: Bearer $BOB" -H 'Content-Type: application/json' \
  -d '{"title":"Bob 篡改"}'
curl -s -X PUT http://127.0.0.1:18090/api/posts/999 \
  -H "Authorization: Bearer $ALICE" -H 'Content-Type: application/json' \
  -d '{"title":"missing"}'

# 管理员由 Before 钩子直接放行：可 view 草稿、delete 任意文章
curl -s -H "Authorization: Bearer $ADMIN" http://127.0.0.1:18090/api/posts/2
curl -s -X DELETE -H "Authorization: Bearer $ADMIN" http://127.0.0.1:18090/api/posts/1

kill "$SERVER_PID"
wait "$SERVER_PID" 2>/dev/null
rm -f .env
```

预期关键响应（完整封套 `{"code","msg","data"}`）：

- 访客公开文章 `GET /api/posts/1` → `code=0`；草稿 `GET /api/posts/2` → `code=40300`、`msg="无权查看该文章"`；
- 作者 `GET /api/posts/2` → `code=0`；无 token `POST /api/posts` → `code=40100`、`msg="未登录或登录已过期"`；
- 作者 `POST /api/posts` → `code=0`、`data.id=3`；作者 `PUT /api/posts/3` → `code=0`（标题更新）；非作者 Bob `PUT /api/posts/3` → `code=40300`、`msg="无权限执行此操作"`；`PUT /api/posts/999` → `code=40400`、`msg="文章不存在"`；
- 管理员 `GET /api/posts/2` → `code=0`；管理员 `DELETE /api/posts/1` → `code=0`（`data={}`）。

服务日志应无 `level=ERROR`（40100/40300/40400 业务错误按 `WARN` 记录）。

## 功能：资源策略与 Gate

在 `examples/policy/main.go` 中，`Post` 的策略实现 `policy.Policy[User, *Post]`；`nil *Post` 表示 `create` 这类无实例动作：

```go
type postPolicy struct{}

func (postPolicy) Allow(_ context.Context, user *User, action string, post *Post) bool {
	switch action {
	case "view":
		if post == nil {
			return false
		}
		if post.Published {
			return true
		}
		return user != nil && user.ID == post.AuthorID
	case "create":
		return user != nil
	case "update", "delete":
		return post != nil && user != nil && user.ID == post.AuthorID
	default:
		return false
	}
}
```

显式构造 Gate 并注册策略：

```go
gate := policy.New[User]()
if err := policy.Register(gate, postPolicy{}); err != nil {
	return err
}
```

`Register` 按 `reflect.TypeFor[R]()` 精确注册（不归一化值/指针）；同一资源类型重复注册返回 `policy.ErrAlreadyRegistered`，nil Gate/Policy、类型化 nil 策略或接口资源类型返回 `policy.ErrInvalidRegistration`。

## 功能：Before 全局钩子

管理员放行写在 `Before` 钩子里，钩子只接收 `ctx` 与 `user`，首个 `decided=true` 生效：

```go
func adminBypass(_ context.Context, user *User) (allowed, decided bool) {
	if user != nil && user.Role == "admin" {
		return true, true
	}
	return false, false
}

if err := policy.Before(gate, adminBypass); err != nil {
	return err
}
```

`Before` 追加不覆盖；放行会跳过全部策略（包括未注册类型与未类型化 nil 资源），拒绝则统一返回 `*DeniedError`。`Before` 不感知 action/resource，按动作细化的规则写进 Policy；需要替换策略时新建 Gate。

## 功能：路由中间件 Require 与 RequireType

受保护路由先挂 `auth` 中间件，再挂 `policy.Require` / `policy.RequireType`：

```go
protected := api.Group("/posts", web.WrapMiddleware(userGuard.Middleware()))
protected.POST("", createPostHandler(posts)).
	Middleware(web.WrapMiddleware(policy.RequireType[*Post](gate, "create")))
protected.PUT("/:id", updatePostHandler(posts)).
	Middleware(web.WrapMiddleware(policy.Require[User](gate, "update", loadPost(posts))))
protected.DELETE("/:id", deletePostHandler(posts)).
	Middleware(web.WrapMiddleware(policy.Require[User](gate, "delete", loadPost(posts))))
```

- `Require[U]` 顺序固定为**认证 → 加载资源 → 授权**：`auth.User[U](c)` 为空返回 40100 并 `Abort`；loader 返回错误经 `c.Fail` 透传并 `Abort`；`ErrDenied`/`ErrNoPolicy` 统一返回 40300；成功 `c.Next()`。
- `RequireType[R, U](gate, action)` 等价于 loader 返回 `R` 的零值：`RequireType[*Post](gate, "create")` 以 `(*Post)(nil)` 判定 `create`，`U` 由 gate 推导；`R` 传值类型时传零值实例。
- 示例的 `loadPost` 在 loader 内 `c.Set` 保存文章，Handler 通过 `postFromContext` 复用；框架不约定上下文 key。
- 中间件只认 `auth.User[U](c)`；同用户类型多 guard 时在 Handler 内用 `auth.UserFrom[U](c, guard)` + `gate.Authorize`。

## 功能：Handler 内 Authorize

公开读取或需要自定义错误文案时在 Handler 内直接调用 `Authorize`：

```go
user, _ := guard.Authenticate(c) // 未登录或 token 无效时 user 为 nil
if err := gate.Authorize(c.Request.Context(), user, "view", post); err != nil {
	if errors.Is(err, policy.ErrDenied) || errors.Is(err, policy.ErrNoPolicy) {
		return nil, web.NewBizError(policy.CodeForbidden, "无权查看该文章")
	}
	return nil, err
}
```

`Allow` 只返回 bool 并把无策略折叠为 `false`；`Authorize` 区分 `ErrDenied`（`*DeniedError{Action, Resource}`）与 `ErrNoPolicy`；nil Gate fail-closed；`user == nil` 原样传给 Before/Policy，访客判定由策略决定。

## 常见问题

- **为什么不进入 `app` 装配 / 没有环境变量？** `policy` 按设计独立且可选，无全局默认 Gate；在业务启动或路由装配处显式 `policy.New[U]()`、注册策略与 `Before`，并像示例一样手动接入 `auth`。
- **为什么 `Register(gate, postPolicy{})` 能推断类型参数？** Go 1.27 支持由策略方法集推导 `U`/`R`；有歧义时写全 `policy.Register[User, *Post](gate, p)`。
- **传 `nil` 资源为什么拿到 `ErrNoPolicy`？** 未类型化 `nil` 没有动态类型，无法匹配策略；无实例动作请传类型化 nil（如 `(*Post)(nil)`，`RequireType` 已自动处理），或由 `Before` 先裁决。
- **`Before` 能只对某个 action 放行吗？** 不能；`BeforeFunc` 只收 `ctx` 与 `user`，裁决作用于全部动作与资源类型。只针对某动作的规则写进对应 Policy。
- **策略会被并发调用吗？** 会；`Gate` 自身并发安全（RWMutex 快照、回调锁外），同一 Policy 实例需由业务保证并发安全（建议无状态）。
- **管理员能删/改任意文章，能按动作细分吗？** 示例用 `Before` 实现全动作放行；若要“管理员可改不可删”，把角色判断写进 `postPolicy.Allow`，不要注册全局放行钩子。
- **`Require` 不登录能走 Before 放行吗？** 不能；`Require` 强制认证（40100），访客访问请用公开路由 + Handler 内 `Authorize`。

## 相关链接

- 设计文档：[docs/policy.md](../policy.md)、[docs/auth.md](../auth.md)、[docs/web.md](../web.md)、[docs/configuration.md](../configuration.md)
- 示例：[examples/policy/](../../examples/policy/)、[examples/policy/main.go](../../examples/policy/main.go)、[examples/policy/.env.example](../../examples/policy/.env.example)
- 手册：[用户开发者使用手册](README.md)、[auth.md](auth.md)、[http.md](http.md)
