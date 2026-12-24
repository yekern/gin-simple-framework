# csrf 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/csrf/`
> 设计文档：[docs/csrf.md](../csrf.md)｜[docs/cookie.md](../cookie.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 基于 `cookie.Jar` 的签名 Cookie 做无状态 CSRF 双提交校验，不依赖 Session/服务端存储；
- 安全方法（GET/HEAD/OPTIONS/TRACE）确保持有有效签名令牌 Cookie，并允许用 `csrf.Token(c)` 取原始 token；
- 非安全方法（POST/PUT/PATCH/DELETE 等）要求请求携带匹配 token：请求头 `X-CSRF-TOKEN`、签名 Cookie 回传头 `X-XSRF-TOKEN` 或表单字段 `_token`；
- 校验失败统一返回 `code=40300` 封套并带 `X-CSRF-Error: token-mismatch`，Handler 不执行；
- 提供 `Rotate(c)` 在登录/退出后轮换 token；不使用 `CSRF_*` 环境变量，选项由代码传入。

`csrf` 是独立可选包，不进入 `app` 装配；完整默认值、token 来源与安全边界见 [docs/csrf.md](../csrf.md)。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 令牌是签名 Cookie，**必须配置 `COOKIE_KEY`（至少 32 字节）**；示例 [`examples/csrf/.env.example`](../../examples/csrf/.env.example) 已包含最小配置：

```bash
cd examples/csrf
cp .env.example .env
```

## 快速开始

```bash
cd examples/csrf
cp .env.example .env
go build -o /tmp/gsf-csrf-demo .
HTTP_PORT=18085 /tmp/gsf-csrf-demo &
SERVER_PID=$!
JAR=/tmp/gsf-csrf.jar

curl -s -c "$JAR" "http://127.0.0.1:18085/form" -o /tmp/gsf-form.html
TOKEN=$(sed -n 's/.*name="_token" value="\([^"]*\)".*/\1/p' /tmp/gsf-form.html)

curl -s -b "$JAR" -X POST "http://127.0.0.1:18085/submit" \
  --data-urlencode "_token=$TOKEN" --data-urlencode "name=alice"
# 预期: {"code":0,"msg":"success","data":{"name":"alice"}}

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-csrf-demo "$JAR" /tmp/gsf-form.html
```

## 功能：签名令牌与安全方法

示例用命名中间件挂载保护，并生成带隐藏字段的表单：

```go
r.UseNamed("csrf", web.WrapMiddleware(protector.Middleware()))

func showForm() web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		token := csrf.Token(c) // 安全请求由中间件确保存在
		form := `...<input type="hidden" name="_token" value="` +
			template.HTMLEscapeString(token) + `">...`
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(form))
		return nil, nil
	}
}
```

- token 是 32 字节 `crypto/rand` 的 base64 RawURL 字符串（43 字符）；通过 `cookie.Jar.Signed` 写入签名 Cookie（默认名 `XSRF-TOKEN`，`HttpOnly=false` 供前端读取），有效期默认 2h；
- 安全方法进入时：Cookie 有效则复用其中原始 token；缺失、被篡改或过期时生成新 token 并立即写新签名 Cookie；`Token(c)` 读取原始 token；
- Cookie 的属性（Path/Domain/Secure/SameSite）继承 `cookie.Jar` 的 `COOKIE_*` 配置。

## 功能：非安全请求校验

- 非安全方法必须同时持有有效签名 Cookie 与匹配 token；缺失/篡改/过期 Cookie 或错误/缺失 token 一律拒绝：
  HTTP 200 封套 `{"code":40300,"msg":"CSRF token 校验失败","data":null}`，并带响应头 `X-CSRF-Error: token-mismatch`；Handler 不执行；
- token 来源按顺序检查：
  1. `X-CSRF-TOKEN` 请求头：原始 token（如 `csrf.Token(c)` 的值）；
  2. `X-XSRF-TOKEN` 请求头：`XSRF-TOKEN` Cookie 的完整签名值（Axios 默认行为）；
  3. 表单字段 `_token`：仅 `application/x-www-form-urlencoded` 与 `multipart/form-data`，读取上限 1 MiB，读取后完整恢复请求体给 Handler；
- JSON 请求体中的 token 与 URL query 的 `_token` **不被接受**；JSON 请求请使用 `X-CSRF-TOKEN` 或 `X-XSRF-TOKEN` 头；
- 不把 `Sec-Fetch-Site` 作为绕过条件，所有状态变更请求都必须带 token。

失败响应示例（请求未带 token）：

```bash
cd examples/csrf
cp .env.example .env
go build -o /tmp/gsf-csrf-demo .
HTTP_PORT=18085 /tmp/gsf-csrf-demo &
SERVER_PID=$!
JAR=/tmp/gsf-csrf.jar

curl -s -c "$JAR" -o /dev/null "http://127.0.0.1:18085/form"
curl -s -i -b "$JAR" -X POST "http://127.0.0.1:18085/submit" \
  --data-urlencode "name=alice" | head -n 5
# HTTP/1.1 200 OK
# X-Csrf-Error: token-mismatch
# {"code":40300,"msg":"CSRF token 校验失败","data":null}

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-csrf-demo "$JAR"
```

## 功能：表单与请求体恢复

表单校验通过后，Handler 仍能正常读取完整表单数据：

```go
func submit(c *web.Context) (any, error) {
	// CSRF 中间件已校验 _token（或请求头），并恢复了表单请求体
	return SubmitResp{Name: c.PostForm("name")}, nil
}
```

除表单外，其它非表单请求体不在 CSRF 中间件中解析，需用请求头携带 token；请求体超过 1 MiB 时不解析表单 token，同样要求请求头。

## 功能：Rotate 与登录/退出联动

```go
func rotate(protector *csrf.Protector) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		if err := protector.Rotate(c); err != nil {
			return nil, err
		}
		return struct {
			Rotated bool `json:"rotated"`
		}{Rotated: true}, nil
	}
}
```

- `Rotate` 生成新 token、立即写新签名 Cookie 并更新请求上下文中的 `Token(c)`；旧 token 在下一次非安全请求因与 Cookie 不匹配而失败；
- 必须在 Handler 写出响应之前调用，常用于登录成功、退出登录后；示例注册为 `POST /rotate`；
- 有效 Cookie 不会在安全请求中重复刷新，过期后安全请求自动重签，非安全请求直接拒绝要求重新获取页面。

## 功能：选项与路由排除

`csrf.New(jar, csrf.Options{})` 零值自动补默认值：

```go
protector, err := csrf.New(jar, csrf.Options{})
if err != nil {
	return
}
```

- 默认：Cookie `XSRF-TOKEN`、Header `X-CSRF-TOKEN`、CookieHeader `X-XSRF-TOKEN`、Field `_token`、Lifetime `2h`；非法 Cookie/Header/Field 名或负 Lifetime 返回错误；需要 `cookie.Jar` 可签名（未配置 `COOKIE_KEY` 返回错误）；
- 示例用 `r.UseNamed("csrf", web.WrapMiddleware(protector.Middleware()))` 挂全局，需要排除单个路由（如 webhook）时用 `Without("csrf")` 或把路由放到未挂载组；
- 生产建议 `COOKIE_SECURE=true`、`COOKIE_SAMESITE=lax`/`strict`、`COOKIE_DOMAIN` 留空；不要把 token 放进 URL 或日志。

## 常见问题

- **为什么失败响应 HTTP 状态是 200？** 框架统一用封套表达业务错误：HTTP 200 + `code=40300`，并附带 `X-CSRF-Error: token-mismatch` 头。
- **需要配置 Session 或 `CSRF_*` 环境变量吗？** 都不需要；令牌只存签名 Cookie，无服务端存储；`csrf` 不读取 `CSRF_*`，选项通过 `csrf.Options` 传入。
- **前端 AJAX 怎么带 token？** 从 `XSRF-TOKEN` Cookie 读取完整值放到 `X-XSRF-TOKEN` 头（Axios 默认），或把 `csrf.Token(c)` 原始值放到 `X-CSRF-TOKEN` 头；JSON 请求不能用表单字段。
- **为什么 `XSRF-TOKEN` Cookie 不是 HttpOnly？** 双提交模式需要同源 JS 读取它作为 `X-XSRF-TOKEN` 回传；它不被视为秘密，安全性来自签名与 Cookie/头匹配。
- **登录/退出后旧 token 还能用吗？** 调用 `Rotate(c)` 后不能；不调用时旧 Cookie 在有效期内仍可复用，因此应在登录状态变化时轮换。
- **支持 query 参数 `_token` 或 JSON body 里的 token 吗？** 不支持；只接受两个请求头与表单字段。
- **能按路径 glob 排除吗？** 不能；用路由分组或 `routing` 的 `Without("csrf")` 排除，或把 webhook 放在未挂 CSRF 的组。
- **校验错误会泄露 token 吗？** 不会；失败响应与错误文本不包含 token 或 Cookie 值。

## 相关链接

- 设计文档：[docs/csrf.md](../csrf.md)、[docs/cookie.md](../cookie.md)、[docs/session.md](../session.md)、[docs/routing.md](../routing.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/csrf/](../../examples/csrf/)、[examples/csrf/main.go](../../examples/csrf/main.go)、[examples/csrf/.env.example](../../examples/csrf/.env.example)
- 手册：[用户开发者使用手册](README.md)、[cookie.md](cookie.md)、[session.md](session.md)
