# cookie 设计（普通 / 签名 / 加密 Cookie）

> 状态：已实现｜日期：2026-12-23
> 实现：普通/签名/加密 Cookie、密钥轮换与服务端过期校验（T103–T105 已完成）
> 用法示例：`examples/cookie/main.go`、`examples/cookie/.env.example`
> 包路径：`github.com/yekern/gin-simple-framework/cookie`
> 模块装配：不进入 `app` 内置模块装配（不设 `App.Cookie`，也不因出现 `COOKIE_*` 而自动装配）；与 `auth` 一样由业务代码手动构造 `cookie.Jar` 并注入路由/服务。`COOKIE_*` 仅在调用 `cookie.ConfigFromEnv` 时读取。
> 关联文档：[web.md](web.md)、[auth.md](auth.md)、[configuration.md](configuration.md)

## 一句话

`cookie` 包负责 HTTP Cookie 的默认安全属性、请求读取与响应写入、签名（HMAC-SHA256）、加密（AES-256-GCM）和服务端过期校验。现代方案下 Cookie 只承载少量客户端状态（主题、语言偏好、受保护的 refresh token 等）；不提供 Session、服务端会话存储或全自动加解密中间件，需要服务端状态/即时吊销时继续用数据库/Redis（例如 `auth` 的 RefreshStore）。

## 怎么用

```go
env := config.NewEnv(".env")
cfg := cookie.ConfigFromEnv(env)
webCfg := web.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}

jar, err := cookie.New(cfg) // 没有配置 COOKIE_KEY 也能构造，只是不能用签名/加密
if err != nil {
    return err
}

// 普通 Cookie：非敏感偏好；需要前端 JS 读取时把 HttpOnly 改成 false
func UpdateTheme(c *web.Context) (any, error) {
    var req struct {
        Theme string `json:"theme" binding:"required"`
    }
    if err := c.ShouldBindJSON(&req); err != nil {
        return nil, err
    }
    ck := jar.Plain("theme", req.Theme, 30*24*time.Hour)
    ck.HttpOnly = false // 前端脚本要读
    jar.Set(c, ck)
    return ThemeResp{Theme: req.Theme}, nil
}

func ShowTheme(c *web.Context) (any, error) {
    theme, err := jar.Get(c, "theme")
    if errors.Is(err, http.ErrNoCookie) {
        theme = "light"
    } else if err != nil {
        return nil, err
    }
    return ThemeResp{Theme: theme}, nil
}

// 会话 Cookie：lifetime <= 0，浏览器关闭即失效
jar.Set(c, jar.Session("theme", "dark"))

// 浏览器允许的最长生命周期（400 天）
jar.Set(c, jar.Forever("cookie_consent", "accepted"))

// 签名 Cookie：客户端可见但改不了，过期时间在 token 内由服务端校验
ck, err := jar.Signed("uid", "42", 7*24*time.Hour)
if err != nil {
    return err
}
jar.Set(c, ck)

uid, err := jar.GetSigned(c, "uid")
if errors.Is(err, cookie.ErrExpired) || errors.Is(err, cookie.ErrInvalid) {
    // 过期或被篡改，按未登录处理
}

// 加密 Cookie：客户端不可读且改不了（如 refresh token）
token, err := jar.Encrypted("refresh_token", refreshToken, 7*24*time.Hour)
if err != nil {
    return err
}
token.Path = "/api" // 按需覆盖单个 Cookie 的属性
jar.Set(c, token)

plain, err := jar.GetEncrypted(c, "refresh_token")

// 删除：发送同名、同 Path/Domain 的过期 Cookie
jar.Delete(c, "theme")
// 原 Cookie 用了自定义 Path/Domain 时，用 Forget 返回的 Cookie 覆盖后自己 Set
old := jar.Forget("refresh_token")
old.Path = "/api"
jar.Set(c, old)
```

完整示例见 `examples/cookie/main.go`。

## 配置

Cookie 包不参与 `app` 装配，以下键只在业务代码调用 `cookie.ConfigFromEnv` 时读取（与 `JWT_*` 同类）：

| 配置键 | 默认 | 说明 |
|---|---|---|
| `COOKIE_KEY` | 无 | 签名/加密密钥；任意字符串，至少 32 字节。不配置时普通 Cookie 仍可用，签名/加密读写返回 `ErrKeyMissing` |
| `COOKIE_PREVIOUS_KEYS` | 空 | 旧密钥列表（逗号分隔，每把至少 32 字节），只用于校验/解密旧 Cookie；设置时必须同时设置 `COOKIE_KEY` |
| `COOKIE_PATH` | `/` | 默认 Cookie Path；显式空串归一为 `/` |
| `COOKIE_DOMAIN` | 空 | 默认 Domain；空表示 host-only |
| `COOKIE_SECURE` | `false` | 是否只在 HTTPS 发送；生产应设为 `true`；`SameSite=None` 时必须为 `true` |
| `COOKIE_HTTP_ONLY` | `true` | 默认 HttpOnly；前端需要读取的 Cookie 在构造后单独设 `HttpOnly = false` |
| `COOKIE_SAMESITE` | `lax` | `lax` / `strict` / `none`（大小写不敏感）；空串按 `lax` |

行为约束：

- `ConfigFromEnv` 读取非法 `COOKIE_SAMESITE` 时记录 `env.Err()` 并回退 `lax`；`COOKIE_PREVIOUS_KEYS` 非空而 `COOKIE_KEY` 为空时记录 `env.Err()` 并忽略旧密钥。
- `cookie.New` 校验：配置了密钥时每把至少 32 字节、`SameSite` 取值合法、`SameSite=None` 必须 `Secure=true`；错误信息只含位置/规则，不包含密钥值。
- 手动构造 `Config` 建议从 `cookie.DefaultConfig()` 开始或修改 `ConfigFromEnv` 的返回值；`New` 会补 `Path="/"` 与 `SameSite=Lax`（未指定时），其余属性按 `Config` 原样使用。

## 类型与 API

```go
const MaxLifetime = 400 * 24 * time.Hour // 浏览器允许的最长持久 Cookie 生命周期

type Config struct {
    Path     string        // COOKIE_PATH，默认 "/"
    Domain   string        // COOKIE_DOMAIN，默认 ""
    Secure   bool          // COOKIE_SECURE，默认 false
    HttpOnly bool          // COOKIE_HTTP_ONLY，默认 true
    SameSite http.SameSite // COOKIE_SAMESITE，默认 Lax
    Keys     []string      // 第一个为当前签发密钥，其余只用于校验/解密旧值
}

func DefaultConfig() Config
func ConfigFromEnv(env *config.Env) Config
func New(cfg Config) (*Jar, error)

type Jar struct{ /* 配置 + 派生后的签名/加密密钥；构造后只读 */ }

// 构造 Cookie（默认属性来自 Jar 的 Config，返回后可继续修改任意字段再 Set）
func (j *Jar) Plain(name, value string, lifetime time.Duration) *http.Cookie
func (j *Jar) Session(name, value string) *http.Cookie          // lifetime <= 0
func (j *Jar) Forever(name, value string) *http.Cookie          // MaxLifetime
func (j *Jar) Forget(name string) *http.Cookie                  // 过期 Cookie

// 签名 / 加密（返回的 Cookie Value 是版本化的 URL-safe token）
func (j *Jar) Signed(name, value string, lifetime time.Duration) (*http.Cookie, error)
func (j *Jar) Encrypted(name, value string, lifetime time.Duration) (*http.Cookie, error)

// 响应写入 / 请求读取
func (j *Jar) Set(c *web.Context, ck *http.Cookie)
func (j *Jar) Delete(c *web.Context, name string) // Set(Forget(name))；使用 Jar 的 Path/Domain
func (j *Jar) Get(c *web.Context, name string) (string, error)
func (j *Jar) GetSigned(c *web.Context, name string) (string, error)
func (j *Jar) GetEncrypted(c *web.Context, name string) (string, error)

var (
    ErrInvalid    = errors.New("cookie: invalid value")       // 格式错误、签名不符、密钥不对、跨 Cookie 名复制
    ErrExpired    = errors.New("cookie: expired")             // token 内过期时间已到
    ErrKeyMissing = errors.New("cookie: key not configured")  // 未配置 COOKIE_KEY 却使用签名/加密
)
```

- 读取不存在的 Cookie 一律返回标准库 `http.ErrNoCookie`（`errors.Is` 可判断）；`GetSigned`/`GetEncrypted` 只在 Cookie 存在时才会返回 `ErrKeyMissing` / `ErrInvalid` / `ErrExpired`。
- `Set` 只写响应头（`http.SetCookie`）；`Delete` 发送过期 Cookie。两者都不修改当前请求的 `Request`，同一请求里写完立刻 `Get` 仍读到旧请求值。
- `Jar` 构造后不再修改，可被并发使用；返回的 `*http.Cookie` 是调用方独占的可变对象，可逐次覆盖 `Path`/`Domain`/`SameSite`/`HttpOnly`/`Expires` 等字段。

## 行为规则

- **默认属性**：`Path="/"`、`Domain=""`（host-only）、`Secure=false`、`HttpOnly=true`、`SameSite=Lax`。所有构造器先套默认属性，再按需由调用方修改单个 Cookie 字段。
- **生命周期**：`lifetime <= 0` 表示会话 Cookie（不写 `MaxAge`/`Expires`）；`lifetime > 0` 时 `MaxAge` 向上取整到秒且至少 1 秒，同时写 `Expires = now + 取整后时长`（UTC）。`Forever` 等价于 `MaxLifetime`（400 天）。`Forget` 设置 `MaxAge=-1`（线上 `Max-Age=0`）与过去的 `Expires`；删除必须与被删 Cookie 的 `Name`/`Path`/`Domain` 一致。
- **普通 Cookie**：值原样读写，不自动做 URL/JSON/base64 编码。调用方保证值是合法 cookie-octet 文本（ASCII，不含 `;`、空白、控制字符）；任意文本或敏感值用签名/加密。需要前端 JS 读取时调用方自行设 `HttpOnly=false`，包不会自动放宽。
- **签名 Cookie**：格式带版本前缀（`v1`），用 HMAC-SHA256 对“版本 + Cookie 名 + 过期时间 + 值”做完整性校验，输出 URL-safe base64 token。`lifetime > 0` 时把过期时间写进 token，读取时服务端校验，到达过期时间返回 `ErrExpired`；`lifetime <= 0` 时不写服务端过期时间，只依赖浏览器会话生命周期。篡改值、把值复制到另一个 Cookie 名、格式错误、密钥不匹配均返回 `ErrInvalid`。
- **加密 Cookie**：AES-256-GCM，每次写入生成随机 12 字节 nonce；过期时间与值一起放在密文中，版本与 Cookie 名作为附加认证数据（AAD），输出 `v1.` + URL-safe base64。读取顺序与错误语义同签名 Cookie（`ErrExpired`/`ErrInvalid`）；同一值重复写入得到不同密文，密文中不出现明文。
- **密钥派生与轮换**：每把配置密钥分别通过 SHA-256 域分离派生签名密钥和加密密钥，签名与加密不共用同一把派生密钥。`Keys[0]` 用于签发/加密，读取时依次尝试 `Keys[0..n]`，因此轮换步骤是把新密钥设为 `COOKIE_KEY`、旧密钥移到 `COOKIE_PREVIOUS_KEYS`；旧密钥移出后对应旧 Cookie 返回 `ErrInvalid`。签名 token 无法跨用途/跨名称复用。
- **无密钥**：`New` 可以不带密钥成功；此时普通 Cookie 正常工作，`Signed`/`Encrypted`/`GetSigned`/`GetEncrypted` 在缺少密钥时返回 `ErrKeyMissing`。
- **错误文本**：不包含 Cookie 值、密钥值或明文；只说明原因（如 malformed token、expired、key not configured）。
- **时钟**：不提供公开时钟接口；过期测试通过包内可替换的 `now` 字段控制，不依赖等待长 TTL。

## 文件布局

```text
cookie/
├── config.go   // Config、DefaultConfig、ConfigFromEnv、New 校验
├── cookie.go   // Jar、Cookie 构造器、Set/Delete/Get/GetSigned/GetEncrypted、错误
├── codec.go    // 密钥派生、HMAC-SHA256 签名、AES-256-GCM 加密、token 编解码与过期校验
└── *_test.go
```

示例：`examples/cookie/main.go`、`examples/cookie/.env.example`。

## 边界与不做

- 不做 Session、Flash 消息、服务端会话存储、CSRF token 生成、记住我持久化或登录认证；认证仍由 `auth` 的 JWT + RefreshStore 负责。Cookie 只是传输载体，可用来放业务选择的 refresh token，但需要服务端即时吊销时仍使用 RefreshStore。
- 不提供自动加解密所有 Cookie 的中间件/白名单；每个 Cookie 在构造时显式选择普通/签名/加密，避免响应写出顺序和中间件层级带来的隐式行为。
- 不做 JSON/结构体自动序列化、Cookie 压缩或分块；单个 Cookie 受浏览器约 4KB 上限约束，只放小值，大对象放服务端存储。
- 不做客户端 `cookiejar`、不做对已有 gin `SetCookie`/`Cookie` 调用的拦截或重写；业务可继续直接使用 gin 原生方法处理不需要本包能力的场景。
- 不做 Domain/Path 的跨域推导、`__Host-`/`__Secure-` 前缀自动添加；按需由调用方设置名称与属性。
- 密钥只来自配置字符串，不接入 KMS/外部密钥服务；不记录 Cookie 值或密钥到日志；不做密钥轮换自动化。
- 安全边界：明文 Cookie 可被用户查看和修改；签名只防篡改不防读取；加密防读改，但客户端仍持有密文副本，无法单独吊销——敏感状态需要短 TTL 和服务端撤销机制。生产环境应设置 `COOKIE_SECURE=true`、合适的 `SameSite` 与 `HttpOnly`。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 配置读取与默认值 | `ConfigFromEnv` 读取 7 个 `COOKIE_*` 键与默认值（Path `/`、Secure false、HttpOnly true、SameSite Lax、空密钥）；显式 `COOKIE_PATH=` 归一 `/`；非法 `COOKIE_SAMESITE` 记录 `env.Err()` 并回退 Lax；`COOKIE_PREVIOUS_KEYS` 无 `COOKIE_KEY` 时记录 `env.Err()` 并忽略旧密钥 | `go test -count=1 -v ./cookie -run '^TestConfig$'` |
| 构造与校验 | `DefaultConfig` 默认属性正确；`New` 补空 Path/SameSite；密钥少于 32 字节、非法 SameSite、`SameSite=None` 且 `Secure=false` 返回错误且错误文本不含密钥值；合法多密钥构造成功 | `go test -count=1 -v ./cookie -run '^TestNew$'` |
| Cookie 构造器 | `Plain`/`Session`/`Forever`/`Forget` 属性正确（MaxAge 向上取整且最少 1 秒、Expires 与 MaxAge 一致、会话 Cookie 无过期字段、Forget 为负 MaxAge + 过去 Expires）；默认属性来自 Config；返回的 Cookie 可单独覆盖字段 | `go test -count=1 -v ./cookie -run '^TestBuilders$'` |
| 普通 Cookie 读写 | 通过 `web.Context` + `httptest` 写 `Set-Cookie` 并读回；缺失返回 `http.ErrNoCookie`；`Delete` 发送过期 Cookie；同一请求内 Set 后 Get 仍读旧请求值；自定义 Path/Domain 可用 `Forget` 覆盖删除 | `go test -count=1 -v ./cookie -run '^TestPlain$'` |
| 签名 Cookie | 往返一致；篡改值/格式错误/换 Cookie 名/错误密钥返回 `ErrInvalid`；过期返回 `ErrExpired`；旧密钥可校验、当前密钥签发优先；会话签名 Cookie 无服务端过期；无密钥返回 `ErrKeyMissing` | `go test -count=1 -v ./cookie -run '^TestSigned$'` |
| 加密 Cookie | 普通文本、Unicode、含分隔符文本往返一致；同一值两次加密密文不同；密文不含明文；篡改/nonce 截断/换 Cookie 名/错误密钥返回 `ErrInvalid`；过期返回 `ErrExpired`；旧密钥可解密；无密钥返回 `ErrKeyMissing` | `go test -count=1 -v ./cookie -run '^TestEncrypted$'` |
| 错误与安全文本 | `errors.Is` 可识别 `ErrInvalid`/`ErrExpired`/`ErrKeyMissing`/`http.ErrNoCookie`；错误文本不含 Cookie 值、密钥值或明文 | `go test -count=1 -v ./cookie -run '^TestErrors$'` |
| 示例构建 | `examples/cookie/main.go` 可编译 | `go build -o /dev/null ./examples/cookie` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-07 全部采用默认值）。

| ID | 默认决策 |
|---|---|
| Q-01 | 独立 `cookie` 包，不进入 `app` 装配（无 `App.Cookie`）；与 `auth` 同样由业务手动构造 `cookie.Jar`；`COOKIE_*` 仅在 `cookie.ConfigFromEnv` 中读取 |
| Q-02 | API 形态：`cookie.New(Config) *Jar`；构造器 `Plain/Session/Forever/Forget/Signed/Encrypted` 返回可修改的 `*http.Cookie`；读写用 `Set/Delete/Get/GetSigned/GetEncrypted`；不提供全自动中间件 |
| Q-03 | 每个 Cookie 显式选择普通/签名/加密三种模式，不做全局 `EncryptCookies` 白名单 |
| Q-04 | 默认属性 `Path=/`、`Domain=""`、`Secure=false`、`HttpOnly=true`、`SameSite=Lax`；`lifetime<=0` 为会话 Cookie；`Forever=400 天`；正 TTL 的 MaxAge 向上取整秒且至少 1 秒；`SameSite=None` 必须 `Secure=true` |
| Q-05 | 密钥 `COOKIE_KEY` + `COOKIE_PREVIOUS_KEYS`（每把至少 32 字节，当前签发用第一把，读取尝试全部）；签名 HMAC-SHA256、加密 AES-256-GCM；token 带 `v1` 版本并绑定 Cookie 名；`lifetime>0` 时过期时间写入 token 并由服务端校验；不做公钥/外部 KMS |
| Q-06 | 错误契约：缺失返回 `http.ErrNoCookie`；`ErrInvalid`/`ErrExpired`/`ErrKeyMissing`；错误文本不含值、密钥或明文；不提供公开时钟接口，测试用包内 `now` |
| Q-07 | 不做 Session/Flash/CSRF/服务端会话存储/JSON 自动序列化；`auth` 继续使用 JWT + RefreshStore，Cookie 仅作为业务可选传输载体 |
