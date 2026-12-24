# cookie 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/cookie/`
> 设计文档：[docs/cookie.md](../cookie.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `cookie.New(cfg)` 构造只读 `cookie.Jar`，提供统一安全默认属性（Path、HttpOnly、SameSite 等）；
- 读写普通 Cookie（`Plain`/`Session`/`Forever`）、签名 Cookie（HMAC-SHA256，`Signed`/`GetSigned`）与加密 Cookie（AES-256-GCM，`Encrypted`/`GetEncrypted`）；
- 服务端校验签名/加密 token 的过期时间，篡改、格式错误、跨 Cookie 名复制、密钥不对返回 `ErrInvalid`，过期返回 `ErrExpired`；
- 支持密钥轮换（`COOKIE_KEY` + `COOKIE_PREVIOUS_KEYS`：当前密钥签发，读取尝试全部密钥）；
- 用 `Delete`/`Forget` 清除 Cookie，默认属性可逐个 `*http.Cookie` 覆盖。

`cookie` 是独立可选包，不进入 `app` 装配；完整配置键、token 格式与边界见 [docs/cookie.md](../cookie.md)。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 普通 Cookie 不需要密钥；签名/加密 Cookie 需要配置 `COOKIE_KEY`（至少 32 字节）。示例 [`examples/cookie/.env.example`](../../examples/cookie/.env.example) 已包含最小配置：

```bash
cd examples/cookie
cp .env.example .env
```

## 快速开始

```bash
cd examples/cookie
cp .env.example .env
go build -o /tmp/gsf-cookie-demo .
HTTP_PORT=18084 /tmp/gsf-cookie-demo &
SERVER_PID=$!

curl -s "http://127.0.0.1:18084/theme"
# 预期: {"code":0,"msg":"success","data":{"theme":"light"}}

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-cookie-demo
```

## 功能：普通 Cookie

示例 [`examples/cookie/main.go`](../../examples/cookie/main.go) 的主题读写：

```go
func (h themeHandler) get(c *web.Context) (any, error) {
	theme, err := h.jar.Get(c, "theme")
	if errors.Is(err, http.ErrNoCookie) {
		theme = "light"
	} else if err != nil {
		return nil, err
	}
	return ThemeResp{Theme: theme}, nil
}

func (h themeHandler) update(c *web.Context) (any, error) {
	var req ThemeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err
	}
	ck := h.jar.Plain("theme", req.Theme, 30*24*time.Hour)
	ck.HttpOnly = false // 前端需要读取主题
	h.jar.Set(c, ck)
	return ThemeResp{Theme: req.Theme}, nil
}
```

- `Plain(name, value, lifetime)` 返回可继续修改字段的 `*http.Cookie`；`Session` 表示浏览器关闭即失效，`Forever` 等价 400 天（浏览器允许的最长生命周期）；
- 缺失 Cookie 返回标准库 `http.ErrNoCookie`；`Set`/`Delete` 只写响应头，同一请求内 `Set` 后 `Get` 仍读到旧请求值；
- 普通 Cookie 值原样读写，不做 URL/JSON/base64 编码；含特殊字符或敏感值请使用签名/加密。

## 功能：签名 Cookie

登录接口把 `uid` 写成签名 Cookie，资料接口读取：

```go
uid, err := h.jar.Signed("uid", req.UserID, 7*24*time.Hour)
if err != nil {
	return nil, err
}
h.jar.Set(c, uid)
```

```go
uid, err := h.jar.GetSigned(c, "uid")
if err != nil {
	if errors.Is(err, http.ErrNoCookie) ||
		errors.Is(err, cookie.ErrInvalid) ||
		errors.Is(err, cookie.ErrExpired) {
		return nil, web.NewBizError(40100, "请先登录")
	}
	return nil, err
}
return ProfileResp{UserID: uid}, nil
```

签名 token 带 `v1` 前缀并绑定 Cookie 名、值和服务端过期时间；篡改值、把值复制到其它 Cookie 名、密钥不匹配均返回 `ErrInvalid`，到达过期时间返回 `ErrExpired`。`lifetime <= 0` 时不写服务端过期时间，只依赖浏览器会话生命周期。

## 功能：加密 Cookie

`refresh_token` 用加密 Cookie 保存，前端不可读且不可篡改；示例同时演示写入与读取：

```go
token, err := h.jar.Encrypted("refresh_token", "demo-refresh-token", 7*24*time.Hour)
if err != nil {
	return nil, err
}
token.Path = "/api" // 只随 API 路径发送
h.jar.Set(c, token)
```

```go
token, err := h.jar.GetEncrypted(c, "refresh_token")
if err != nil {
	if errors.Is(err, http.ErrNoCookie) ||
		errors.Is(err, cookie.ErrInvalid) ||
		errors.Is(err, cookie.ErrExpired) {
		return nil, web.NewBizError(40100, "请先登录")
	}
	return nil, err
}
return struct {
	RefreshToken string `json:"refresh_token"`
}{RefreshToken: token}, nil
```

加密使用 AES-256-GCM，每次写入生成随机 nonce，同一明文重复写入得到不同密文；版本与 Cookie 名作为 AAD 绑定。完整读写流程可用示例跑一遍：

```bash
cd examples/cookie
cp .env.example .env
go build -o /tmp/gsf-cookie-demo .
HTTP_PORT=18084 /tmp/gsf-cookie-demo &
SERVER_PID=$!

curl -s -c /tmp/cookie.jar -X POST "http://127.0.0.1:18084/api/login" \
  -H 'Content-Type: application/json' -d '{"user_id":"42"}'
# 预期 data.user_id=42，并写入 uid 签名 Cookie 与 Path=/api 的 refresh_token 加密 Cookie

curl -s -b /tmp/cookie.jar "http://127.0.0.1:18084/api/profile"
# 预期 data.user_id=42

curl -s -b /tmp/cookie.jar "http://127.0.0.1:18084/api/refresh"
# 预期 data.refresh_token=demo-refresh-token

curl -s -b /tmp/cookie.jar -c /tmp/cookie.jar -X POST "http://127.0.0.1:18084/api/logout"
# 预期 code=0；之后 profile/refresh 返回 code=40100

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-cookie-demo /tmp/cookie.jar
```

## 功能：删除与路径匹配

`Delete(c, name)` 发送同名、同 Path/Domain 的过期 Cookie；如果原 Cookie 使用了自定义 `Path`/`Domain`（如 `/api`），用 `Forget` 后覆盖属性再 `Set`：

```go
h.jar.Delete(c, "uid")

refresh := h.jar.Forget("refresh_token")
refresh.Path = "/api"
h.jar.Set(c, refresh)
```

删除必须与被删 Cookie 的 `Name`/`Path`/`Domain` 一致，否则浏览器不会清除原 Cookie。

## 功能：密钥与轮换

- `COOKIE_KEY` 是当前签发/加密密钥（任意字符串，至少 32 字节）；不配置时普通 Cookie 仍可用，签名/加密读写返回 `cookie.ErrKeyMissing`；
- `COOKIE_PREVIOUS_KEYS` 为旧密钥列表（逗号分隔，每把至少 32 字节），读取时依次尝试全部密钥，写入始终用当前密钥；轮换时把新密钥设为 `COOKIE_KEY`、旧密钥放入 `COOKIE_PREVIOUS_KEYS`；设置旧密钥时必须同时设置 `COOKIE_KEY`；
- 每把密钥经 SHA-256 域分离派生出独立的签名密钥与加密密钥，签名与加密不共用同一把派生密钥；错误文本不含 Cookie 值、密钥或明文；
- 默认属性来自 `COOKIE_*`（Path `/`、Secure `false`、HttpOnly `true`、SameSite `lax`、Domain 空）；生产环境应设置 `COOKIE_SECURE=true`，`SameSite=None` 时必须 `Secure=true`。完整键与默认值见 [docs/cookie.md](../cookie.md)。

## 常见问题

- **`cookie` 会进入 `app` 装配吗？** 不会；没有 `App.Cookie`，业务手动 `cookie.New(cookie.ConfigFromEnv(env))` 并注入路由。
- **签名和加密怎么选？** 签名只防篡改、客户端可见（如 `uid`）；加密防读改（如 refresh token）；普通 Cookie 不防篡改，只适合非敏感偏好。
- **为什么 `GetSigned`/`GetEncrypted` 返回 `ErrKeyMissing`？** 对应 Cookie 存在但未配置 `COOKIE_KEY`（或配置无效）；不存在时优先返回 `http.ErrNoCookie`。
- **同一请求里 Set 后立刻 Get 为什么还是旧值？** `Set` 只写响应头，不修改当前请求 Cookie；`Get` 读的是请求头里的旧值。
- **为什么 `Delete` 没清掉 Cookie？** 旧 Cookie 使用了自定义 Path 或 Domain；用 `Forget` 构造同属性过期 Cookie 覆盖再 `Set`。
- **没有密钥能用吗？** 能；普通 Cookie 正常工作，签名/加密在缺少密钥时返回 `ErrKeyMissing`。
- **密钥从哪来、会写日志吗？** 来自 `COOKIE_KEY`/`COOKIE_PREVIOUS_KEYS` 配置，不接入 KMS，错误文本不含密钥值；业务不要打印 Cookie 值或密钥。

## 相关链接

- 设计文档：[docs/cookie.md](../cookie.md)、[docs/web.md](../web.md)、[docs/auth.md](../auth.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/cookie/](../../examples/cookie/)、[examples/cookie/main.go](../../examples/cookie/main.go)、[examples/cookie/.env.example](../../examples/cookie/.env.example)
- 手册：[用户开发者使用手册](README.md)、[auth.md](auth.md)
