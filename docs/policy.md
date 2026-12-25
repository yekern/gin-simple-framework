# policy 设计（资源级权限：Policy + Gate）

> 状态：已实现｜日期：2026-12-25
> 用法示例：`examples/policy/main.go`、`examples/policy/.env.example`
> 包路径：`github.com/yekern/gin-simple-framework/policy`
> 模块装配：不进入 `app` 装配（无 `App.Policy`、无配置键）；业务在启动/路由装配处显式构造 `policy.New[U]()`、注册策略并通过中间件或 Handler 调用。示例见 `examples/policy/`。
> 关联文档：[auth.md](auth.md)、[web.md](web.md)、[routing.md](routing.md)

## 一句话

`policy` 是**可选的资源级授权包**：用 `Policy[U, R]` 策略回答“用户 U 能否对资源实例 R 执行动作 action”，用 `Gate[U]` 统一注册、解析与判定，并提供 `Before` 全局钩子（如管理员放行）和 HTTP 路由中间件 `Require/RequireType`。它只做授权（谁能不能做什么），认证仍由 [auth.md](auth.md) 负责；不进入 `app` 装配、无配置键、无全局单例、无第三方依赖。

## 目标 / 非目标

**目标**

- 一个资源类型对应一个策略实现，动作语义由策略自己决定（`view`/`create`/`update`/`delete` 等字符串），避免 Handler 里散落 `if user.ID != post.AuthorID` 之类的内联判断。
- 编译期类型安全：策略同时绑定用户类型 `U` 与资源类型 `R`；`Gate[U]` 保证同一实例只判定同一用户类型。
- 提供一条错误语义清晰的判定入口 `Authorize(ctx, user, action, resource) error`，以及可直接挂在路由上的中间件。
- 与框架观感一致：显式构造、显式注册、并发安全、nil/未注册 fail-closed。

**非目标**：见「边界与不做」；本期不做 RBAC/权限码表、策略 DSL、通配、列表范围过滤、审计、缓存或 `gsf make policy`。

## 怎么用

```go
// 1) 定义资源策略：实现 Policy[User, *Post]；资源类型用指针，nil *Post 表示“创建”这类无实例动作。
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

// 2) 显式构造 Gate 并注册策略与全局钩子（错误在装配阶段处理）。
gate := policy.New[User]()
if err := policy.Register(gate, postPolicy{}); err != nil {
    return err // nil gate/policy、接口资源类型或重复注册
}
if err := policy.Before(gate, func(_ context.Context, user *User) (allowed, decided bool) {
    if user != nil && user.Role == "admin" {
        return true, true // 管理员直接放行；其余情况 (false, false) 表示不表态
    }
    return false, false
}); err != nil {
    return err
}

// 3) 路由中间件：先认证（auth 中间件），再按动作授权；资源由业务 loader 加载。
protected := api.Group("/posts", web.WrapMiddleware(userGuard.Middleware()))
protected.POST("", createPost).
    Middleware(web.WrapMiddleware(policy.RequireType[*Post](gate, "create")))
protected.PUT("/:id", updatePost).
    Middleware(web.WrapMiddleware(policy.Require[User](gate, "update", loadPost(postStore))))
protected.DELETE("/:id", deletePost).
    Middleware(web.WrapMiddleware(policy.Require[User](gate, "delete", loadPost(postStore))))

// 4) 公开或需要自定义错误文案的 Handler：直接调用 Authorize（访客传 nil user）。
user, _ := userGuard.Authenticate(c) // 未登录或 token 无效时 user 为 nil
if err := gate.Authorize(c.Request.Context(), user, "view", post); err != nil {
    if errors.Is(err, policy.ErrDenied) || errors.Is(err, policy.ErrNoPolicy) {
        return nil, web.NewBizError(policy.CodeForbidden, "无权查看该文章")
    }
    return nil, err
}
```

完整可运行装配、内存用户/文章存储与登录流程见 `examples/policy/main.go`。

## 配置

无。`policy` 不读取任何环境变量，不新增 `configuration.md` 条目；不需要数据库表/迁移。

## 类型与 API

```go
// Policy 是资源策略契约。R 是资源类型（推荐指针类型，如 *Post），action 由业务自定义。
type Policy[U, R any] interface {
    Allow(ctx context.Context, user *U, action string, resource R) bool
}

// BeforeFunc 是全局钩子：decided=false 表示不表态继续判定；decided=true 时以 allowed 直接裁决。
type BeforeFunc[U any] func(ctx context.Context, user *U) (allowed bool, decided bool)

// Gate 是按用户类型 U 隔离的授权器。用 New 构造；nil Gate 按无策略处理（fail-closed）。
type Gate[U any] struct{ /* ... */ }

func New[U any]() *Gate[U]

// Register 按 reflect.TypeFor[R]() 注册策略；R 必须是具体类型，同一资源类型只允许注册一次。
func Register[U, R any](g *Gate[U], p Policy[U, R]) error

// Before 追加全局钩子，按注册顺序执行，首个 decided=true 的钩子生效。
func Before[U any](g *Gate[U], hook BeforeFunc[U]) error

// Allow 只是判定结果；在没有任何 Before 钩子裁决时，无策略/未注册/nil 资源都返回 false。
func (g *Gate[U]) Allow(ctx context.Context, user *U, action string, resource any) bool

// Authorize 返回授权错误：Before 钩子或策略拒绝 → *DeniedError（errors.Is ErrDenied）；
// 在没有任何 Before 钩子裁决时，资源类型未注册、resource 未类型化 nil 或 Gate 为 nil → 包装 ErrNoPolicy。
func (g *Gate[U]) Authorize(ctx context.Context, user *U, action string, resource any) error

// DeniedError 描述一次被拒绝的动作；Resource 是资源动态类型名（如 "*main.Post"），未类型化 nil 资源为 ""。
type DeniedError struct {
    Action   string
    Resource string
}

func (e *DeniedError) Error() string
func (e *DeniedError) Unwrap() error // ErrDenied

var (
    ErrDenied              = errors.New("policy: denied")
    ErrNoPolicy            = errors.New("policy: no policy registered")
    ErrAlreadyRegistered   = errors.New("policy: policy already registered")
    ErrInvalidRegistration = errors.New("policy: invalid registration")
)

// HTTP 集成（middleware.go；依赖 auth 与 web）
const CodeForbidden = 40300

// ResourceFunc 为当前请求加载被授权资源；返回类型化 nil 指针（如 (*Post)(nil)）表示无实例动作。
type ResourceFunc func(c *web.Context) (any, error)

// Require：认证用户 U → load 资源 → Authorize；失败按约定返回 40100/40300 或透传 load 错误并 Abort。
func Require[U any](g *Gate[U], action string, load ResourceFunc) web.MiddlewareFunc

// RequireType：不加载实例，用 R 的零值授权（R 传 *Post 时即 nil *Post，用于 create 类动作）；
// 调用写 policy.RequireType[*Post](gate, "create")，用户类型 U 从 gate 推导。
func RequireType[R, U any](g *Gate[U], action string) web.MiddlewareFunc
```

`Register(gate, p)` 与 `RequireType[*Post](gate, "create")` 依赖 Go 1.27 的类型推导（由具体策略类型或单个显式 `R` 推导其余类型参数，当前 `go.mod` 要求 Go 1.27.3）；推导有歧义时可写全 `policy.Register[User, *Post](gate, p)`。

## 行为规则

### 注册与解析

- 资源键是**精确的 Go 反射类型**：注册用 `reflect.TypeFor[R]()`，判定用 `reflect.TypeOf(resource)`；不做指针/值归一化，不做按类型名/包路径的字符串匹配。
  - 推荐注册与判定都使用指针类型（`Policy[User, *Post]` + 传 `post *Post`）；`nil *Post` 作为 interface 值仍保留动态类型 `*Post`，可正常解析到策略并检查无实例动作。
  - 传未类型化 `nil` 无法解析类型 → 视为无策略；传值 `Post` 而注册的是 `*Post`（或反之）→ 无策略。
- `R` 必须是具体类型：`reflect.TypeFor[R]().Kind() == reflect.Interface` 时 `Register` 返回 `ErrInvalidRegistration`（接口键永远不会等于具体动态类型）。
- `Register` 校验并返回错误：nil Gate、nil Policy（含类型化 nil 指针/接口）→ `ErrInvalidRegistration`；同一资源类型已注册 → `ErrAlreadyRegistered`；不提供覆盖/注销；需要替换策略时新建 Gate。
- `Before` 校验并返回错误：nil Gate、nil 钩子 → `ErrInvalidRegistration`；允许注册多个钩子，按注册顺序执行。
- 注册可在并发读之间进行（见「并发」），但业务通常在启动阶段完成全部注册。

### 判定顺序

1. 复制当前 Before 钩子列表与目标策略引用（锁内快照，回调在锁外执行）。
2. 按注册顺序调用 Before 钩子：`decided=false` 跳过；首个 `decided=true` 立即以 `allowed` 结束（`allowed=true` 放行，即使该资源类型未注册策略、resource 未类型化 nil；`allowed=false` 拒绝）。钩子只接收 `ctx` 与 `user`，不感知 action/resource，因此其裁决作用于全部动作与资源类型。
3. 按资源动态类型查找策略：未注册 → 无策略（`Allow=false`，`Authorize` 包装 `ErrNoPolicy`）。
4. 调用 `Policy.Allow(ctx, user, action, resource)`：`true` 放行，`false` 拒绝→ `*DeniedError{Action, Resource}`。
- `user == nil` 会原样传给 Before 钩子与策略（访客判定由策略自己表态，如公开文章 `view` 返回 true）；Gateway 不额外替业务拒绝访客。
- 动作 `action` 是业务自定义字符串，原样透传；框架不枚举、不校验、不归一化大小写。空 action 同样交给策略决定。
- 策略收到 `ctx` 为调用方传入值，不做替换/超时包一层；策略可自行短路。
- nil Gate：`Allow` 返回 false；`Authorize` 返回包装 `ErrNoPolicy` 的错误（fail-closed，不 panic）。

### 错误契约

- `Allow` 只返回 bool：没有任何 Before 裁决时，拒绝与无策略都折叠为 `false`。
- `Authorize` 区分两类失败（均在没有任何 Before 钩子裁决的前提下），便于服务端日志/告警，但客户端是否区分由业务决定：
  - `errors.Is(err, policy.ErrDenied)`：Before 钩子或已注册策略明确拒绝；`errors.As(err, &denied)` 可取 `Action`/`Resource`。
  - `errors.Is(err, policy.ErrNoPolicy)`：资源类型无策略、`resource` 为未类型化 nil、或 Gate 为 nil。
- 错误消息不包含用户 ID/邮箱/资源内容等业务数据；`DeniedError.Resource` 只放类型名（未类型化 nil 资源为空串 `""`，类型化 nil 指针保留其类型名）。
- `DeniedError` 只由 Gate 构造，业务不应依赖其具体文本，只用 sentinel + 字段。

### HTTP 中间件

- `Require` 的执行顺序固定为：**认证 → 加载资源 → 授权**，任一步失败立即 `Abort`，后续中间件与 Handler 不执行。
  1. `auth.User[U](c)` 为 nil → `web.NewBizError(auth.CodeUnauthenticated, "未登录或登录已过期")`（40100）；中间件不替业务放行访客，公开路由请用 Handler 内 `Authorize`。
  2. `load(c)` 返回非 nil 错误 → `c.Fail(err)` 透传（业务 `web.BizError` 原样映射；普通错误按 web 规则映射 50000）；`load` 为 nil 时不加载，resource 为未类型化 nil，仍进入授权判定（无 Before 放行时 `ErrNoPolicy` → 40300；Before 放行时允许；需要实例的动作应提供 loader）。
  3. `Authorize(ctx, user, action, resource)` 返回 `ErrDenied` 或 `ErrNoPolicy` → `web.NewBizError(policy.CodeForbidden, "无权限执行此操作")`（40300）；其他错误（当前实现不应出现）走 `c.Fail(err)`；成功则 `c.Next()` 进入下一中间件。
- `RequireType[R, U](g, action)` 等价于让 load 返回 `R` 的零值：`R=*Post` 时即 `(*Post)(nil)`，用于 `create` 等无实例动作；`R` 传值类型时传零值实例（键必须匹配）。
- 中间件只认 `auth.User[U](c)`：同一用户类型挂了多个 guard 时，`User[U]` 可能不是期望 guard 的那个用户；此时改用 Handler 内 `auth.UserFrom[U](c, guard)` + `gate.Authorize`。`Require` 不提供自定义用户提取回调或自定义拒绝文案（需要时用 Handler 内 `Authorize`）。
- 资源加载结果不会自动放入上下文；示例通过 loader 自己 `c.Set(...)` 复用给 Handler（属于业务选择，框架不约定 key）。
- `CodeForbidden = 40300` 与 `csrf` 的拒绝业务码同段；40100 复用 `auth.CodeUnauthenticated`。

### 并发

- `Gate` 的 `Register`、`Before`、`Allow`、`Authorize` 均由 `sync.RWMutex` 保护，可并发调用；判定路径只在锁内做 map/slice 快照与复制，Before 钩子与策略回调都在锁外执行，回调里再次操作 Gate 不会死锁。
- 框架保证注册表读写无竞态，但同一个 Policy 实例会被多个请求并发调用，策略实现需自行保证并发安全（推荐无状态、只用入参与只读依赖）。
- Policy 返回 bool，不返回 error：策略内部的数据加载/失败应自行决定是否拒绝（fail-closed 建议返回 false 并记录日志），框架不捕获 panic。

## 文件布局

```text
policy/
├── policy.go      // Policy、BeforeFunc、Gate、New、Register、Before、Allow、Authorize、DeniedError、哨兵错误
├── middleware.go  // CodeForbidden、ResourceFunc、Require、RequireType（依赖 auth、web）
└── *_test.go      // 注册/判定/Before/中间件/并发
examples/policy/
├── main.go        // 示例：策略注册、Before 管理员放行、Require/RequireType 中间件、Handler 内 Authorize
└── .env.example   // APP_* + JWT_SECRET（示例只用 access token，无外部依赖）
```

`policy.go` 只依赖标准库（`context`、`errors`、`fmt`、`reflect`、`sync`）；`middleware.go` 依赖 `auth`、`web`。不修改 `go.mod`/`go.sum`，不修改 `app` 装配。

## 边界与不做

- 不做 RBAC/角色表/权限码持久化/角色继承/策略 DSL（如 Casbin）；角色判断由业务写在 Policy 或 Before 钩子里（示例用 `User.Role`）。
- 不做字段级/行级过滤、列表范围过滤（query scoping）或多租户：Gate 只回答单个资源实例/动作的 boolean。
- 不做通配动作、通配资源类型、策略继承、优先级排序或回退策略；一个资源类型一个策略，未注册即无权限（fail-closed）。
- 不做审计日志、授权结果缓存、异步判定或指标；需要时由业务在 Policy 或中间件外层补充。
- 不做自动扫描/反射注册、全局默认 Gate、`app` 装配或配置键；`gsf make policy` 不在本期范围（`make` 维持 11 类）。
- 不做 Route 参数自动绑定资源或自动 404：`ResourceFunc` 由业务提供并负责把加载错误映射成业务错误。
- 认证只认 `auth` 的 `JWT` 中间件写入的用户（`auth.User[U]`）；不解析自定义 header/会话，也不替业务签发/校验 token。
- `BeforeFunc` 只接收 `ctx` 与 `user`，不接收 action/resource；`decided=true` 时对**所有动作与资源类型**生效（放行会跳过全部策略，包括未注册类型）。需要按动作/资源类型区分（如“管理员可改不可删”）时写进各 Policy，或不要注册全局放行钩子。
- 收尾同步（T172 已完成）：`docs/policy.md` 状态 `已实现`、`docs/README.md` 索引与阶段记录、`docs/auth.md` 与 `docs/web.md` 授权指引指向 policy、手册 `docs/manual/policy.md` + `docs/manual/README.md` 覆盖矩阵与 `docs/manual.md` 计数（28 个示例 / 32 份设计文档）、根 `README.md` 包列表/手动接入清单/示例数、`CHANGELOG.md`（1.28.0）。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 注册校验 | nil Gate/Policy（含类型化 nil 指针）→ `ErrInvalidRegistration`；接口资源类型 → `ErrInvalidRegistration`；同一资源类型重复注册 → `ErrAlreadyRegistered`；正常注册返回 nil；值/指针接收者策略均可注册 | `go test -count=1 -v ./policy -run '^TestRegister$'` 通过（2026-12-25） |
| Allow / Authorize | 允许返回 true/nil；策略拒绝返回 false/`*DeniedError`（`errors.Is ErrDenied`、`errors.As` 取 Action/Resource，Resource 未类型化 nil 时为 `""`）；在无 Before 裁决时：未注册资源类型、未类型化 nil 资源、nil Gate → false / `ErrNoPolicy`；`Before` 放行时即使无策略/未注册类型/未类型化 nil 也允许；值类型与指针类型键精确匹配（混用即无策略）；nil user 透传给策略 | `go test -count=1 -v ./policy -run '^TestGate$'` 通过（2026-12-25） |
| Before 钩子 | 多钩子按注册顺序追加执行（不覆盖）；首个 decided=true 生效；decided=true 且 allowed=false 拒绝且不调用策略；`decided=false` 继续到策略；nil Gate/钩子注册报错 | `go test -count=1 -v ./policy -run '^TestBefore$'` 通过（2026-12-25） |
| HTTP 中间件 | `Require`：未认证 → 40100 + Abort；loader 返回 BizError → 原样码/消息 + Abort；无 Before 裁决的拒绝/无策略 → 40300 "无权限执行此操作" + Abort；Before 放行（含未注册/未类型化 nil 资源）→ Handler 运行；Before 拒绝 → 40300；`load=nil` 且无 Before 放行 → 40300；允许 → Handler 运行并读到 loader 写入上下文的数据；loader 返回普通错误 → 50000；`RequireType[*Post]` 以 nil *Post 判定 create；`CodeForbidden==40300` | `go test -count=1 -v ./policy -run '^TestMiddleware$'` 通过（2026-12-25） |
| 并发 | 并发 `Register/Before/Allow/Authorize` 无竞态、无死锁（含在钩子/策略回调里再次调用 Allow）；`-race` 通过 | `go test -race -count=1 ./policy -run '^TestConcurrent$'` 通过（2026-12-25） |
| 示例构建 | `examples/policy` 可编译；`go vet`/`gofmt` 通过 | `go build -o /dev/null ./examples/policy`；`go vet ./policy ./examples/policy`；`test -z "$(gofmt -l policy examples/policy)"` |
| 示例冒烟 | guest 公开 view=0、guest 草稿=40300、作者 view=0、管理员 Before view/delete=0、非作者 update=40300、无 token create=40100、作者 create/update=0、404 透传=40400，无 `level=ERROR` | `cd examples/policy && cp .env.example .env && HTTP_PORT=18090 go run .` 后 curl 断言通过（2026-12-25） |

> 实测（2026-12-25，T172 收尾）：`go test -count=1 -v ./policy -run '^(TestRegister|TestGate|TestBefore|TestMiddleware)$'` 与 `go test -race -count=1 ./policy -run '^TestConcurrent$'` 全部 PASS（无外部依赖、无 SKIP）；`go build -o /dev/null ./examples/policy`、`go vet ./policy ./examples/policy`、`test -z "$(gofmt -l policy examples/policy)"` 通过；示例冒烟通过（guest 公开 view 0、guest 草稿 40300、作者 view 0、管理员 Before view/delete 0、非作者 update 40300、无 token create 40100、作者 create/update 0、404 透传 40400，服务日志无 `level=ERROR`）；文档链接检查通过。

## 默认决策（已确认）

按默认决策确认（Q-01～Q-06 全部采用默认值）。

| ID | 问题 | 默认决策 |
|---|---|---|
| Q-01 | 授权能力放在哪里？ | 独立可选包 `policy`（不并入 `auth`）；不进入 `app` 装配、无配置键、无全局默认 Gate；按用户类型显式 `policy.New[U]()` |
| Q-02 | 策略与注册形态？ | `Policy[U, R]{Allow(ctx, *U, action, R) bool}`；泛型 `Register[U, R](gate, p) error` 按 `reflect.TypeFor[R]()` 精确注册；`R` 需具体类型、推荐指针（`*Post`）；重复注册报错、不覆盖；action 为自由字符串不归一化 |
| Q-03 | 判定顺序、访客与错误？ | Before 钩子（首个 decided 生效）→ 对应 Policy → 无策略视为无权限；nil user 透传给策略/钩子；`Allow` 折叠为 bool，`Authorize` 区分 `ErrDenied`/`ErrNoPolicy`；nil Gate fail-closed |
| Q-04 | HTTP 中间件行为？ | `Require` 顺序 认证→加载→授权；未登录 40100「未登录或登录已过期」；拒绝与无策略统一 40300「无权限执行此操作」；loader 错误经 `c.Fail` 透传；`RequireType[R]` 用 `R` 零值判定无实例动作；只认 `auth.User[U]` |
| Q-05 | 并发与回调约束？ | Gate 用 RWMutex，回调在锁外执行；并发 Register/Before/Allow/Authorize 安全；Policy 并发安全由业务负责；Policy 返回 bool 不返回 error、框架不 recover panic |
| Q-06 | 本期范围边界？ | 不做 RBAC/权限码表/Casbin/DSL/通配/列表过滤/多租户/审计/缓存/`gsf make policy`；不改 `go.mod`、`configuration.md`、`app` 装配 |
