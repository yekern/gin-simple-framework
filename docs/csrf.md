# csrf 设计（签名 Cookie 双提交保护）

> 状态：已确认｜日期：2026-12-23
> 用法示例：`examples/csrf/main.go`、`examples/csrf/.env.example`（目标用法，包实现后可编译）
> 包路径：`github.com/yekern/gin-simple-framework/csrf`
> 模块装配：不进入 `app` 装配（无 `App.CSRF`）；业务手动 `csrf.New` 并用 `web.WrapMiddleware(protector.Middleware())` 挂到路由/组；不引入 `CSRF_*` 环境变量，选项由代码传入。
> 关联文档：[cookie.md](cookie.md)、[session.md](session.md)、[web.md](web.md)、[routing.md](routing.md)、[view.md](view.md)

## 一句话

`csrf` 是**可选的无状态 CSRF 保护包**：基于 `cookie` 包的签名 Cookie 做双提交校验，不依赖 Session、不需要服务端存储。安全方法（GET/HEAD/OPTIONS/TRACE）确保浏览器持有签名令牌 Cookie；其他方法要求请求携带匹配令牌（表单 `_token`、请求头 `X-CSRF-TOKEN` 或 `X-XSRF-TOKEN`），缺失/不匹配返回统一封套业务码 `40300` 并带 `X-CSRF-Error: token-mismatch`。

## 怎么用

```go
env := config.NewEnv(".env")
jar, err := cookie.New(cookie.ConfigFromEnv(env)) // 必须配置 COOKIE_KEY（签名密钥）
if err != nil {
    return err
}
protector, err := csrf.New(jar, csrf.Options{}) // 默认 Cookie=XSRF-TOKEN、Header=X-CSRF-TOKEN、Field=_token、Lifetime=2h
if err != nil {
    return err
}

// 挂到需要保护的路由/组；用命名中间件“csrf”方便 Without 排除 webhook
webRoutes := r.Group("/")
webRoutes.UseNamed("csrf", web.WrapMiddleware(protector.Middleware()))

webRoutes.GET("/form", func(c *web.Context) (any, error) {
    token := csrf.Token(c) // 中间件生成的原始 token；模板里放 hidden 字段
    html := `<form method="POST" action="/submit">
        <input type="hidden" name="_token" value="` + template.HTMLEscapeString(token) + `">
        <input name="name" value="demo">
        <button type="submit">提交</button>
    </form>`
    c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(html))
    return nil, nil
})

webRoutes.POST("/submit", func(c *web.Context) (any, error) {
    // CSRF 中间件已校验 _token（或请求头），并恢复了请求体
    return struct {
        Name string `json:"name"`
    }{Name: c.PostForm("name")}, nil
})

// 登录/退出后轮换令牌（必须在写出响应之前调用）
func Login(c *web.Context) (any, error) {
    if err := protector.Rotate(c); err != nil {
        return nil, err
    }
    return struct{}{}, nil
}

// 第三方 webhook 等无需 CSRF 的路由：
r.POST("/webhooks/pay", webhookHandler) // 不挂在 csrf 组内；或 group.Without("csrf")
```

前端 JavaScript（Axios 等）可直接读取 `XSRF-TOKEN` Cookie（该 Cookie 为 `HttpOnly=false` 的签名令牌），并把它的**完整 Cookie 值**作为 `X-XSRF-TOKEN` 请求头发回；或者把页面中的原始 `csrf.Token(c)` 值放进 `X-CSRF-TOKEN` 请求头。表单使用隐藏字段 `_token`（原始 token）。

完整示例见 `examples/csrf/main.go`。

## 选项与默认值

`csrf` 没有环境变量配置，使用 `Options`（零值自动补默认值）：

```go
type Options struct {
    Cookie       string        // 签名令牌 Cookie 名，默认 "XSRF-TOKEN"
    Header       string        // 原始 token 请求头名，默认 "X-CSRF-TOKEN"
    CookieHeader string        // 签名 Cookie 值请求头名，默认 "X-XSRF-TOKEN"
    Field        string        // 表单字段名，默认 "_token"
    Lifetime     time.Duration // 令牌与 Cookie 有效期，默认 2h
}
```

- Cookie 的 `Path`/`Domain`/`Secure`/`SameSite` 继承传入 `cookie.Jar` 的配置（`COOKIE_*`）；Cookie 的 `HttpOnly` 强制为 `false`（前端需要读取 `XSRF-TOKEN` 作为 `X-XSRF-TOKEN` 回传）。
- `csrf.New` 校验 `cookie.Jar` 可用于签名（未配置 `COOKIE_KEY` 或密钥不可用时返回错误）；令牌 Cookie 使用 `Jar.Signed`，过期时间同时写入签名 token 与 Cookie 属性。
- `Options` 字段为空字符串时使用默认名；`Lifetime == 0` 使用默认 `2h`，`Lifetime < 0` 返回错误；`Cookie` 需为合法 Cookie 名，`Header`/`CookieHeader` 需为非空合法 HTTP 头名，`Field` 不能为空，否则 `New` 返回错误。
- 不使用路径 glob 排除列表；排除单个路由/分组使用 `routing` 的命名中间件 `Without("csrf")` 或把路由放在未挂载中间件的组内。

## 类型与 API

```go
type Options struct {
    Cookie       string
    Header       string
    CookieHeader string
    Field        string
    Lifetime     time.Duration
}

type Protector struct{ /* cookie.Jar + 归一化后的 Options */ }

func New(jar *cookie.Jar, opts Options) (*Protector, error)

// web.MiddlewareFunc：挂载时使用 web.WrapMiddleware(protector.Middleware())
func (p *Protector) Middleware() web.MiddlewareFunc

// 原始 token（非签名值）；中间件未执行时返回 ""
func Token(c *web.Context) string

// 生成新 token 并立即写新的签名 Cookie；必须在本请求写出响应前调用（登录、退出后）
func (p *Protector) Rotate(c *web.Context) error
```

错误与响应契约：

- 校验失败时中间件写响应头 `X-CSRF-Error: token-mismatch`，调用 `c.Fail(web.NewBizError(40300, "CSRF token 校验失败"))` 并 `c.Abort()`，handler 不执行。沿用框架约定，`Fail` 写出 HTTP 200 的 `{code,msg,data}` 封套（`code=40300`）。
- `Token(c)` 返回原始随机 token（43 字符 base64 RawURL）；`Rotate` 的签名/随机失败返回 error，由 handler 按普通错误处理。
- 不导出错误 sentinel；客户端通过响应封套 `code=40300` 与 `X-CSRF-Error` 头识别 CSRF 失败。

## 行为规则

- **令牌生成**：32 字节 `crypto/rand`，base64 RawURL 编码（43 字符）；通过 `cookie.Jar.Signed(Cookie, token, Lifetime)` 生成签名 Cookie 值（`v1` 签名 token，绑定 Cookie 名称并内嵌过期时间）。
- **安全方法**：`GET`、`HEAD`、`OPTIONS`、`TRACE`。中间件读取 `XSRF-TOKEN` 并验签：Cookie 存在且有效时复用其原始 token；缺失、被篡改或过期时生成新 token 并写新的签名 Cookie（在 handler 执行前写入响应头）。无论安全还是非安全方法，只要 Cookie 验签有效，原始 token 都写入请求上下文供 `csrf.Token(c)` 读取。
- **非安全方法**（除上述四种外的所有方法，包括 `POST`/`PUT`/`PATCH`/`DELETE`）：必须同时持有有效签名 Cookie 且请求携带匹配的 token；Cookie 缺失/无效或请求 token 缺失/不匹配一律拒绝。**不把 `Sec-Fetch-Site` 作为绕过条件**（所有状态变更请求都必须带 token，语义更简单、可测试）。
- **token 来源**（按顺序检查）：
  1. 请求头 `X-CSRF-TOKEN`：携带原始 token，和 Cookie 验签解出的原始 token 做常量时间比较；
  2. 请求头 `X-XSRF-TOKEN`：携带 `XSRF-TOKEN` Cookie 的完整签名值（Axios 默认行为），与请求 Cookie 原值做常量时间比较（同时要求该 Cookie 已验签有效）；
  3. 表单字段 `_token`（`Field`）：仅处理 `application/x-www-form-urlencoded` 与 `multipart/form-data`，携带原始 token；读取请求体上限 1 MiB，读取后**完整恢复请求体**给 handler（`Content-Type` 与其他内容不变）；超过上限或不是表单类型时不解析表单 token（必须用请求头）。
- **不接受的来源**：URL query 中的 `_token`、Cookie 与请求体之外的隐式值；JSON 请求体不解析 token（JSON 请求用 `X-CSRF-TOKEN` / `X-XSRF-TOKEN` 头）。
- **请求体恢复**：表单解析消耗的 body 必须恢复，handler 后续的 `ShouldBind`/`PostForm` 能正常读取；解析失败时按 token 缺失处理。
- **Rotate**：生成新 token，立即写新签名 Cookie 并更新请求上下文中的 `Token(c)`；旧 token 在下一次请求校验时因与 Cookie 不匹配而失败。必须在 handler 写出响应前调用；常用于登录成功、退出登录后。
- **有效期**：`Lifetime` 同时用于 Cookie `MaxAge`/`Expires` 与签名 token 内嵌过期时间；到达过期时间后，安全请求自动签发新 token，非安全请求拒绝（要求页面重新获取 token）。有效 Cookie 不重新签发。
- **无状态**：服务端不存 token 表；客户端丢失/旧 token 无法单独吊销，只有过期或 `Rotate` 后旧 token 失效。需要强绑定用户/会话时，业务应在登录/退出时调用 `Rotate`，并配合短 `Lifetime`、HTTPS 与 `SameSite=Lax/Strict`。
- **并发**：`Protector` 构造后只读、可并发使用；单次请求的 token 存在请求上下文/`web.Context` 中，不跨请求共享。
- **安全建议**：生产环境配置 `COOKIE_SECURE=true`、`COOKIE_SAMESITE=lax` 或 `strict`、Cookie `Domain` 留空（host-only，避免兄弟子域注入令牌）；不要把 token 放进 URL 或日志；`XSRF-TOKEN` 可被同源 JS 读取是双提交模式的要求，不要把它当秘密。

## 文件布局

```text
csrf/
├── csrf.go      // Options、Protector、New、Token、Rotate、Middleware
├── token.go     // 表单/请求头 token 提取、请求体读取与恢复、常量时间比较
└── *_test.go
```

示例：`examples/csrf/main.go`、`examples/csrf/.env.example`。

## 边界与不做

- 不进入 `app` 装配，不提供 `App.CSRF`，不读取 `CSRF_*` 环境变量；业务按需构造并挂到路由组。
- 不依赖 Session，不做“同步器 token 存会话”模式；令牌只放在签名 Cookie 中，无服务端存储。需要会话绑定 token 的项目可以自行在业务层结合 `session`/`auth` 实现，本包不耦合。
- 不做 `Sec-Fetch-Site` 同源快速通道、Origin/Referer 白名单、`AllowSameSite`、`Except` glob；排除用路由分组或 `Without`，严格校验 token。
- 不处理 JSON/纯文本请求体里的 `_token`；非表单请求必须用请求头。不读取 URL query 中的 token。
- 不做 CSRF token 的自动注入模板 helper；模板中把 `csrf.Token(c)` 作为页面数据（例如 `{{.CSRFToken}}`）由 `view` 渲染，避免与 `view` 包耦合。
- 不做 token 服务端撤销列表、风控/限流、点击劫持/CSP 等其他 Web 安全项；需要时由反向代理或业务中间件处理。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 选项与构造 | 空字符串选项归一为默认名，`Lifetime==0` 用默认 `2h`；`Lifetime<0`、非法 Cookie/Header/Field 名返回错误；`New` 校验 `cookie.Jar` 可用于签名（未配置 `COOKIE_KEY` 返回错误） | `go test -count=1 -v ./csrf -run '^TestOptions$'` |
| 签发安全请求 | GET/HEAD/OPTIONS/TRACE 无 Cookie 时生成 token、`Token(c)` 可取、响应写 `XSRF-TOKEN` 签名 Cookie（HttpOnly=false，属性继承 Jar，MaxAge/Expires 与 Lifetime 一致）；已有有效 Cookie 复用且不重签；过期/篡改 Cookie 重新签发 | `go test -count=1 -v ./csrf -run '^TestIssue$'` |
| 非安全请求校验 | POST/PUT/PATCH/DELETE 在缺失/篡改/过期 Cookie 或缺失/错误 token 时返回 `code=40300` 封套、`X-CSRF-Error: token-mismatch` 且 handler 不执行；header `X-CSRF-TOKEN` 原始 token、`X-XSRF-TOKEN` 签名 Cookie 值、表单 `_token`（urlencoded 与 multipart）均通过；query `_token`、JSON body 中的 token 不通过 | `go test -count=1 -v ./csrf -run '^TestProtect$'` |
| 表单与 body 恢复 | `_token` 位于 urlencoded/multipart 时校验通过且 handler 仍能读到完整表单/请求体；超过 1 MiB 不解析表单 token 且原 body 未被消费；错误 token 返回 40300 | `go test -count=1 -v ./csrf -run '^TestFormBody$'` |
| Rotate 与上下文 | `Rotate` 生成新 token 并立即写新 Cookie，`Token(c)` 更新；旧 token 在下一次非安全请求被拒绝；中间件未挂载时 `Token(c)==""` | `go test -count=1 -v ./csrf -run '^TestRotate$'` |
| 错误与安全文本 | 失败响应不包含 token 值；错误文本/响应不含 Cookie 值与签名；无效 Cookie 被当作缺失处理 | `go test -count=1 -v ./csrf -run '^TestErrors$'` |
| 示例构建 | `examples/csrf/main.go` 可编译（包实现后） | `go build -o /dev/null ./examples/csrf` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-07 全部采用默认值）。

| ID | 默认决策 |
|---|---|
| Q-01 | 独立 `csrf` 包，不进入 `app` 装配；基于 `cookie.Jar` 签名 Cookie 的双提交校验，不依赖 Session；业务手动 `csrf.New` + `Middleware()` |
| Q-02 | 默认 `Options`：`Cookie=XSRF-TOKEN`、`Header=X-CSRF-TOKEN`、`CookieHeader=X-XSRF-TOKEN`、`Field=_token`、`Lifetime=2h`；`Options{}` 零值自动补默认；不引入 `CSRF_*` 环境变量 |
| Q-03 | 安全方法 GET/HEAD/OPTIONS/TRACE 自动签发/复用签名 Cookie；其他方法全部必须携带匹配 token；不信任 `Sec-Fetch-Site` 单独放行 |
| Q-04 | token 来源：`X-CSRF-TOKEN` 原始 token、`X-XSRF-TOKEN` 签名 Cookie 值、`_token` 表单字段（urlencoded/multipart，≤1 MiB，读取后恢复 body）；不支持 JSON body/query token；忽略 `_token` 的 URL 参数 |
| Q-05 | 失败响应：设置 `X-CSRF-Error: token-mismatch`，用框架 `web.Fail(web.NewBizError(40300, "CSRF token 校验失败"))` 返回 HTTP 200 封套；不提供 sentinel 错误 |
| Q-06 | `Token(c)` 返回原始 token；`Rotate(c)` 生成新 token 并立即写新 Cookie（响应前调用）；有效 Cookie 不重复刷新，过期/失效时安全请求自动重签 |
| Q-07 | 不做 `Sec-Fetch-Site`/Origin/Referer 放行、不做 glob 排除（用路由分组或 `Without("csrf")`）、不做模板 helper（token 作为页面数据）；不把 token 当秘密或做服务端撤销 |
