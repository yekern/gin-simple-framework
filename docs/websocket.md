# websocket 设计（WebSocket 连接与房间广播）

> 状态：已实现｜日期：2026-12-24
> 用法示例：`examples/websocket/main.go`、`examples/websocket/.env.example`（可编译）
> 包路径：`github.com/yekern/gin-simple-framework/websocket`
> 底层依赖：`github.com/gorilla/websocket`（仅 `websocket` 包内部使用；业务代码不直接 import gorilla）
> 模块装配：`app` 在 `Options.Modules.WebSocket` 非 nil 时读取 `WEBSOCKET_*` 并装配 `App.WebSocket *websocket.Hub`（`websocket.New`，关闭应用时自动 `Close`；`websocket.Options` 提供代码字段 `Subprotocols`/`CheckOrigin`/`Logger`）；未启用时不读取/校验 `WEBSOCKET_*`、`App.WebSocket` 为 nil。业务在 `Options.Routes` 中把 `a.WebSocket.Handler(...)` 挂到路由；非 `app` 项目仍可手动 `websocket.New`。
> 关联文档：[web.md](web.md)、[routing.md](routing.md)、[auth.md](auth.md)、[configuration.md](configuration.md)

## 一句话

`websocket` 是**可选的 WebSocket 连接包**：把 `*web.Context` 上的 HTTP 请求升级为长连接（底层 `github.com/gorilla/websocket`，业务代码不接触 gorilla 类型），提供 `Conn` 的文本/二进制/JSON 读写、自动心跳与超时、有界发送队列（慢客户端以 `1013` 断开）、`Hub` 的显式房间（`Join`/`Leave`/`Broadcast`/`Close`）。配置 `app.Options.Modules.WebSocket` 时由 `app` 装配默认 Hub；不做认证协议、消息持久化/离线补发、断线重连协议或跨进程广播。

## 怎么用

使用 `app` 时在 `Options.Modules.WebSocket = &websocket.Options{...}` 启用，`App.WebSocket` 即默认 Hub（`Close` 时自动关闭），在 `Options.Routes` 中挂 `a.WebSocket.Handler(...)`；下列为不使用 `app` 或需要多个 Hub 时的手动构造方式。

```go
env := config.NewEnv(".env")
webCfg := web.ConfigFromEnv(env)
wsCfg := websocket.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}

hub, err := websocket.New(wsCfg)
if err != nil {
    return err // 非法时长、PingInterval >= PongWait、非法来源、负缓冲等
}

r, err := routing.New(webCfg)
if err != nil {
    return err
}
r.Use(web.RequestID())

// 原始 echo 端点：升级后自行读写；返回 nil 正常关闭（1000）
r.GET("/ws/echo", hub.Handler(func(c *web.Context, conn *websocket.Conn) error {
    for {
        msg, err := conn.Read()
        if err != nil {
            return nil // 对端关闭或连接结束
        }
        if err := conn.SendMessage(msg); err != nil { // 原样回写文本/二进制
            return err
        }
    }
}))

// 房间广播：路由参数/认证结果在升级后仍可从 *web.Context 读取
r.GET("/ws/rooms/:room", hub.Handler(func(c *web.Context, conn *websocket.Conn) error {
    room := c.Param("room")
    hub.Join(room, conn)
    defer hub.Leave(room, conn)

    for {
        var in struct {
            Text string `json:"text"`
        }
        if err := conn.ReadJSON(&in); err != nil {
            return err
        }
        // 广播给房间内全部连接（含发送者）；room 为空串表示全部连接
        if _, err := hub.Broadcast(room, map[string]string{"from": c.Query("name"), "text": in.Text}); err != nil {
            return err
        }
    }
}))

// 已升级的连接不受 http.Server.Shutdown 管理：应用在停机时显式关闭
go func() {
    <-ctx.Done()
    _ = hub.Close() // 以 1001（Going Away）关闭全部连接，幂等
}()

srv := web.NewServer(r, webCfg.Server)
return srv.Run(ctx)
```

完整示例见 `examples/websocket/main.go`（`/ws/echo` 与 `/ws/rooms/:room` 两个端点，演示 `Read`/`ReadJSON`/`SendMessage`/`Broadcast`、房间广播与停机关闭）。

## 配置（默认值已确认）

`Config` 零值字段取默认值；`ConfigFromEnv` 读取下列 `WEBSOCKET_*` 键，非法值记入 `env.Err()` 并回退默认值（跨字段校验失败时相关字段一并回退默认值；`WEBSOCKET_ALLOWED_ORIGINS` 中的非法条目记入 `env.Err()` 并忽略，其余合法条目保留）。`New` 对直接构造的 `Config` 做同一套校验并返回错误。

| 配置键 | 默认 | 说明 |
|---|---|---|
| `WEBSOCKET_ALLOWED_ORIGINS` | 空 | 允许的浏览器来源，逗号分隔的精确 `http://host[:port]` / `https://host[:port]`；空 = 仅同源（见“握手与来源校验”）。不支持 `*` 通配符 |
| `WEBSOCKET_READ_LIMIT` | `65536` | 单条消息最大字节数（64 KiB）；超过以 `1009` 关闭连接。必须大于 0 |
| `WEBSOCKET_HANDSHAKE_TIMEOUT` | `10s` | 握手超时；必须大于 0 |
| `WEBSOCKET_WRITE_TIMEOUT` | `10s` | 单次写（数据帧、Ping、Close）超时；必须大于 0 |
| `WEBSOCKET_PING_INTERVAL` | `30s` | 服务端 Ping 间隔；必须大于 0 且小于 `PONG_WAIT` |
| `WEBSOCKET_PONG_WAIT` | `60s` | 读/心跳空闲超时（从上次读取到下一次读取的最长等待）；必须大于 `PING_INTERVAL` |
| `WEBSOCKET_SEND_BUFFER` | `64` | 每连接发送队列容量；满队时断开慢客户端（`1013`）。必须大于 0 |
| `WEBSOCKET_SHUTDOWN_TIMEOUT` | `5s` | `Hub.Close()` 等待在途 handler 退出的上限；超时记 warn 后返回。必须大于 0 |

仅代码字段（不读环境变量）：

| 字段 | 默认 | 说明 |
|---|---|---|
| `Subprotocols` | 空 | 透传握手 `Sec-WebSocket-Protocol` 协商列表（gorilla 选第一个匹配） |
| `CheckOrigin` | 空 | 自定义来源校验；非 nil 时覆盖 `AllowedOrigins`/同源默认规则 |
| `Logger` | `slog.Default()` | 升级失败、handler error/panic 由包内记录（`component=websocket`，不记录消息内容）；连接级读写/心跳/慢客户端错误通过 `Read` 错误与 `Context` 暴露 |

## 类型与 API

```go
type Config struct {
    HandshakeTimeout time.Duration // WEBSOCKET_HANDSHAKE_TIMEOUT; default 10s
    ReadLimit        int64         // WEBSOCKET_READ_LIMIT; default 65536
    WriteTimeout     time.Duration // WEBSOCKET_WRITE_TIMEOUT; default 10s
    PingInterval     time.Duration // WEBSOCKET_PING_INTERVAL; default 30s
    PongWait         time.Duration // WEBSOCKET_PONG_WAIT; default 60s
    SendBuffer       int           // WEBSOCKET_SEND_BUFFER; default 64
    ShutdownTimeout  time.Duration // WEBSOCKET_SHUTDOWN_TIMEOUT; default 5s
    AllowedOrigins   []string      // WEBSOCKET_ALLOWED_ORIGINS; empty = same-origin only
    Subprotocols     []string      // code only
    CheckOrigin      func(*http.Request) bool // code only; overrides AllowedOrigins
    Logger           *slog.Logger  // code only; nil uses slog.Default()
}

func DefaultConfig() Config
func ConfigFromEnv(env *config.Env) Config

// HandlerFunc 在连接升级成功后执行；返回时连接关闭：
// nil -> 1000，非 nil error -> 1011，panic -> 1011（包内捕获并记录日志）。
// c 仅用于读取请求信息（路由参数、查询参数、UserID、请求头）；升级后不得再写 HTTP 响应，
// 也不得在返回后继续持有 c。
type HandlerFunc func(c *web.Context, conn *Conn) error

type Hub struct{ /* 连接登记与房间表 */ }

// New 校验 Config 并返回 Hub；所有经 Hub.Handler 升级的连接都登记在 Hub 中。
func New(cfg Config) (*Hub, error)

// Handler 返回可注册到 routing 的原始端点 handler：校验来源并升级为 WebSocket，
// 然后阻塞执行 handle 直到连接关闭。handle 为 nil 时升级前返回错误。
func (h *Hub) Handler(handle HandlerFunc) web.DataHandlerFunc

// 房间：名称任意非空字符串、区分大小写；Join/Leave 幂等；空房间名 Join 忽略。
func (h *Hub) Join(room string, conn *Conn)
func (h *Hub) Leave(room string, conn *Conn)
func (h *Hub) Broadcast(room string, payload any) (int, error) // JSON 编码一次，按连接排队发送
func (h *Hub) BroadcastMessage(room string, msg Message) int   // 原样文本/二进制
func (h *Hub) Count(room string) int                           // room=="" 返回全部已登记连接数
func (h *Hub) Close() error                                    // 以 1001 关闭全部连接，等待在途 handler（≤ ShutdownTimeout）；幂等

type MessageType int

const (
    Text MessageType = iota + 1
    Binary
)

type Message struct {
    Type MessageType
    Data []byte
}

// 标准关闭码常量（供业务传给 Conn.Close）
const (
    CloseNormal          = 1000
    CloseGoingAway       = 1001
    ClosePolicyViolation = 1008
    CloseMessageTooBig   = 1009
    CloseInternalError   = 1011
    CloseTryAgainLater   = 1013
)

type Conn struct{ /* 底层连接、读写泵、发送队列 */ }

// Read 返回下一条数据消息（Text/Binary）；控制帧（Ping/Pong/Close）由包内部处理。
// 同一连接同一时刻只能有一个 goroutine 调用 Read / ReadJSON。
func (c *Conn) Read() (Message, error)

// ReadJSON 读取下一条数据消息并 json.Unmarshal 到 v。
// 解码失败返回原始 JSON 错误且不关闭连接；连接已结束时返回 *CloseError 或包装 ErrClosed。
func (c *Conn) ReadJSON(v any) error

// Send 把 payload 编码为 JSON 文本消息并排队发送（异步写；返回时仅保证入队）。
// 编码失败立即返回且不影响连接；队列满返回 ErrSendQueueFull 并触发 1013 关闭；已关闭返回 ErrClosed。
func (c *Conn) Send(payload any) error

// SendMessage 把 Text/Binary 消息复制后排队发送；Type 非法返回 ErrInvalidMessageType。
func (c *Conn) SendMessage(msg Message) error

// Close 发送 Close 帧并关闭连接（阻塞至 Close 帧写出或 WriteTimeout）；并发安全、幂等。
// code 只接受 1000–1003、1007–1011、1013、3000–4999；reason 必须是合法 UTF-8 且不超过 123 字节。
func (c *Conn) Close(code int, reason string) error

// Context 返回连接级上下文：连接关闭（任一方关闭、心跳/读写失败、服务端 Close）时取消；
// 继承握手请求的上下文（保留 request_id 等值，但不受 Handler 上下文生命周期影响）。
func (c *Conn) Context() context.Context

// Done 等价于 Context().Done()。
func (c *Conn) Done() <-chan struct{}

func (c *Conn) RemoteAddr() string

// CloseError 表示对端发来 Close 帧（含读限制触发的 1009）；Code/Text 为对端关闭码与原因。
type CloseError struct {
    Code int
    Text string
}

func (e *CloseError) Error() string

var (
    ErrClosed             = errors.New("websocket: connection closed")
    ErrSendQueueFull      = errors.New("websocket: send buffer full")
    ErrInvalidMessageType = errors.New("websocket: invalid message type")
    ErrInvalidCloseCode   = errors.New("websocket: invalid close code")
    ErrInvalidCloseReason = errors.New("websocket: invalid close reason")
)
```

- 读错误约定：对端发来 Close 帧（含读限制触发的 `1009`）返回 `*CloseError`；心跳超时、读写失败、慢客户端 `1013`、`Hub.Close`、本端 `Conn.Close` 之后的读取返回 `errors.Is(err, ErrClosed)` 为真的错误（保留底层原因）。示例用 `errors.As(*CloseError)` 或 `errors.Is(ErrClosed)` 判断连接是否结束。
- `Message.Data` 由调用方拥有；`SendMessage` 入队前复制传入数据。

## 行为规则

### 握手与来源校验

- `Hub.Handler` 是**原始端点**：上游中间件（`RequestID`/`AccessLog`/认证/会话等）在握手请求上正常执行，认证失败照常输出 JSON 封套并中止，不会升级；升级成功写 `101` 后 `Handler` 返回 `(nil, nil)`，适配器不再写成功封套。
- 握手失败（非 GET、缺少 `Upgrade`/`Connection`、`Sec-WebSocket-Version` 不符、来源被拒）按 WebSocket 协议由底层直接写 HTTP 4xx 文本响应（不套 JSON 封套），`Handler` 不再把该错误交给 `web.Fail`。
- 来源校验默认**同源**：请求无 `Origin` 头（非浏览器客户端）放行；有 `Origin` 时其 host（含端口）须与请求 `Host` 一致（忽略 scheme，兼容反向代理 TLS 终止）。配置 `AllowedOrigins` 后改为精确匹配列表中的 scheme+host（大小写不敏感），无 `Origin` 仍放行；不支持通配符，复杂规则用 `CheckOrigin`。
- 认证复用既有中间件（`auth` JWT 请求头、`session` Cookie 等）：浏览器握手会携带 Cookie，同源校验用于防止跨站 WebSocket 劫持；鉴权后的 `user_id` 等从 `*web.Context` 读取。
- 不要给 WebSocket 路由挂 `web.Timeout`：连接上下文经 `context.WithoutCancel` 剥离了请求上下文的 deadline/取消，`web.Timeout` 不会取消已升级的连接；但连接结束晚于超时后，`web.Timeout` 会因上下文已超时记录误导性的 `request timed out` 日志。连接存活性由本包的心跳/读超时控制。

### 连接生命周期与上下文

- 包内部为每条连接启动读泵与写泵：读泵独占底层读取（处理控制帧、分发数据消息）；写泵负责数据消息与 Ping，Close 帧由终止路径或 `CloseHandler` 通过 gorilla 允许并发调用的 `WriteControl` 写出，底层写互斥由 gorilla 保证。业务侧 `Read`/`ReadJSON` 从内部有界接收队列（容量 16 条）取消息；队列满时读泵暂停读取形成背压。
- `Conn.Context()` 从握手请求上下文派生并可取消：对端关闭、心跳超时、读写错误、慢客户端、`Conn.Close`、`Hub.Close` 都会取消；`HandlerFunc` 执行前 `c.Request` 的上下文被替换为该连接上下文，因此 `logging.From(c.Request.Context())` 可用且随连接结束取消。
- `HandlerFunc` 返回时：返回 `nil` 且连接未关闭 → 以 `1000` 关闭；返回 error → 记录 error 日志并以 `1011` 关闭；发生 panic → 包内 recover、记录 error 与堆栈、以 `1011` 关闭（不交给 `web.Recovery`，避免向已劫持的连接写响应）。
- 升级后的连接不再属于 `http.Server` 的活跃请求，`web.Server.Run` / `http.Server.Shutdown` 不会关闭也不会等待它们；应用必须在停机时调用 `hub.Close()`（示例在 `ctx.Done()` 时关闭）。`Hub.Close()` 关闭连接后等待在途 `HandlerFunc` 退出（上限 `ShutdownTimeout`，默认 5s；超时记 `component=websocket` warn 并返回），之后到达的新升级请求在升级前返回 `ErrClosed`。`app` 装配时 `App.Close()` / `New` 失败回滚会最先关闭 Hub，先于 `Options.Packages`/`Configure` 登记资源与 DB/Redis/Filesystem。
- `Hub` 自动登记经 `Hub.Handler` 升级的连接；连接结束时自动从全部房间与登记表移除（无需业务 `Leave`，显式 `Leave` 仍可用）。

### 读写、心跳与慢客户端

- `Send`/`SendMessage` 只在入队后返回（异步写），写失败、写超时会关闭连接并取消上下文，通过 `Read` 错误与 `Context().Done()` 暴露；`Send` 的 JSON 编码错误同步返回且保持连接。
- 发送队列容量 = `SendBuffer`（默认 64）。队列满时 `Send`/`SendMessage` 返回 `ErrSendQueueFull`，连接以 `1013`（"send buffer full"）关闭；`Broadcast` 跳过该连接并计入关闭。
- 心跳：写泵每 `PingInterval` 发 Ping；读泵在每次读取前设置 `PongWait` 读超时，收到 Pong 或任意数据帧即续期；超过 `PongWait` 无活动则以 `1001`（"heartbeat timeout"）关闭。
- 读限制：单条消息超过 `ReadLimit` 由底层以 `1009` 关闭，`Read` 返回 `*CloseError{Code: 1009}`。
- 并发：`Read`/`ReadJSON` 单消费者（同一时刻一个 goroutine）；`Send`/`SendMessage`/`Close`/`Context`/`Done`/`RemoteAddr` 并发安全。
- `Close(code, reason)` 只接受 1000–1003、1007–1011、1013、3000–4999，拒绝保留码返回 `ErrInvalidCloseCode`；原因非 UTF-8 或超过 123 字节返回 `ErrInvalidCloseReason`。连接已关闭时再次调用返回 `nil`。

### 房间与广播

- 房间名任意非空字符串、区分大小写；`Join` 只登记已升级且未关闭的连接，空房间名或已关闭连接为 no-op；`Broadcast` 的 `room == ""` 表示向 Hub 登记的全部连接广播，非空房间不存在时返回 `(0, nil)`。
- `Broadcast` 先把 `payload` 编码一次 JSON（编码错误返回该错误、不发送），再对房间成员快照逐连接入队，返回成功入队数量；入队失败（队列满/已关闭）的连接按慢客户端策略关闭并跳过。`BroadcastMessage` 对每条连接复制消息后入队，返回成功数量。
- `Broadcast`/`Count`/`Join`/`Leave`/`Close` 与连接自动清理并发安全；房间顺序与广播到达顺序不做保证（异步写队列）。`Hub.Close()` 幂等，以 `1001`（"server shutting down"）关闭全部连接，等待关闭动作完成（每条至多受 `WriteTimeout` 约束）并等待在途 handler 退出（至多 `ShutdownTimeout`，超时记 warn），之后 `Broadcast` 返回 `ErrClosed`、`Count` 为 0、新请求在升级前返回 `ErrClosed`。

### 日志

- 升级失败、handler error/panic 由包内记录（`Config.Logger` 默认 `slog.Default()`，`component=websocket`，不记录消息内容）；连接级读写/心跳/慢客户端错误通过 `Read` 错误与 `Context` 暴露。业务在 `HandlerFunc` 中用 `logging.From(conn.Context())` 记录自身日志（已含 `RequestID` 中间件注入的 `request_id`）。

## 文件布局

```text
websocket/
├── config.go    // Config、DefaultConfig、ConfigFromEnv、校验、来源匹配
├── conn.go      // Conn、读写泵、心跳、发送队列、CloseError 与错误
├── hub.go       // Hub、New、Handler、Join/Leave/Broadcast/Count/Close
└── *_test.go    // httptest + gorilla 客户端驱动的端到端用例
```

示例：`examples/websocket/main.go`、`examples/websocket/.env.example`。依赖：`go.mod` 新增直接依赖 `github.com/gorilla/websocket`（无传递依赖）；业务代码与示例只引用本项目 `websocket` 包。

## 边界与不做

- `app.Options.Modules.WebSocket` 非 nil 时装配 `App.WebSocket`（读取 `WEBSOCKET_*`、关闭应用时关闭 Hub、业务在 `Options.Routes` 挂 `Handler`）；未启用时不读取 `WEBSOCKET_*`；手动 `websocket.New` 仍适用于非 `app` 项目，汇总见 [configuration.md](configuration.md)。
- 不做 SSE/长轮询/HTTP2 Server Push；不做其他 WebSocket 库的驱动抽象（只封装 gorilla）；不暴露 gorilla 的 `*websocket.Conn`。
- 不做消息持久化、离线补发、历史消息、已读回执；不做重连/退避协议、业务级 ACK、心跳应用协议。
- 不做房间权限/成员管理 API（权限由业务在 `Join` 前与广播前自行判断）；不做跨进程/多实例广播（多实例需经 `redis`/`queue` 另建同步）。
- 不做压缩（permessage-deflate）、自定义 HTTP 握手头、客户端拨号器；不做 Token 握手协议（鉴权用既有 HTTP 中间件，或业务在 `HandlerFunc` 开始时校验并关闭）。
- 不自动接管 `http.Server.Shutdown`（hijacked 连接不受其覆盖）；`app` 装配下由 `App.Close` 最先调用 `hub.Close()` 并等待，非 `app` 项目由应用自行在停机时调用。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 配置与构造 | `DefaultConfig` 默认值；`ConfigFromEnv` 读取 8 个 `WEBSOCKET_*` 键，非法值（含 `WEBSOCKET_SHUTDOWN_TIMEOUT<=0`）记 `env.Err()` 并回退，`PingInterval >= PongWait` 一并回退；`New` 拒绝负时长/非正 limit/buffer/负 `ShutdownTimeout`/非法来源并返回含字段的错误；`CheckOrigin` 覆盖列表 | `go test -count=1 -v ./websocket -run '^TestConfig$'` |
| app 装配 | `Modules.WebSocket` 非 nil 时读取 `WEBSOCKET_*` 构造 `App.WebSocket *websocket.Hub`（`Options` 提供 `Subprotocols`/`CheckOrigin`/`Logger`）；`App.Close` 与 `New` 失败回滚最先关闭 Hub（先于 `Options.Packages`/`Configure` 登记资源与 DB/Redis/Filesystem），重复 `Close` 幂等；未启用时 `App.WebSocket == nil` 且不读取 `WEBSOCKET_*`；非法 `WEBSOCKET_*` 启动报错 | `go test -count=1 -v ./app -run '^(TestModulesAssembly\|TestCloseWebSocketBeforePackages)$'` |
| 握手与来源 | 同源默认放行/拒绝、无 `Origin` 放行、`AllowedOrigins` 精确匹配（scheme+host 大小写不敏感）、`CheckOrigin` 覆盖；非升级请求返回 HTTP 4xx 且不写 JSON 封套；路由中间件认证失败不升级；成功升级后 handler 返回 `(nil,nil)` 不写成功封套 | `go test -count=1 -v ./websocket -run '^TestUpgrade$'` |
| 连接读写 | 文本/二进制 `Read`+`SendMessage`；`ReadJSON` 编码/解码与非法 JSON 不关闭连接；`Send` JSON 编码错误不关闭连接；`ReadLimit` 触发 `1009`；发送队列满返回 `ErrSendQueueFull` 并以 `1013` 关闭；对端断开取消上下文；`Read`/`ReadJSON` 单消费者、`Send`/`SendMessage`/`Close` 并发（`-race`）；`SendMessage` 复制数据；非法消息类型校验 | `go test -count=1 -v ./websocket -run '^TestConn$'`；`go test -race -count=1 ./websocket -run '^TestConn$'` |
| 心跳与超时 | Ping 按间隔发送、Pong/数据帧续期；无活动超过 `PongWait` 以 `1001` 关闭并取消上下文；写超时关闭连接 | `go test -count=1 -v ./websocket -run '^TestHeartbeat$'` |
| 生命周期与关闭 | handler 返回 nil 关闭 `1000`；返回 error 与 panic 均记录日志并关闭 `1011`；连接关闭取消上下文且 `c.Request.Context()` 同步取消；`Conn.Close` 阻塞到 Close 帧写出且幂等；`Close(1013)` 透传 1013；非法关闭码/原因被拒绝 | `go test -count=1 -v ./websocket -run '^TestLifecycle$'` |
| Hub 房间与广播 | `Join`/`Leave` 幂等与空房间忽略；房间隔离；`Broadcast` 编码一次、编码失败不发送、返回入队数；`BroadcastMessage` 原样文本/二进制；`room==""` 广播全部登记连接；`Count`；连接关闭后自动从房间与登记表移除；慢客户端被关闭并跳过；`Hub.Close` 以 `1001` 关闭全部连接并等待关闭动作与在途 handler，之后新请求在升级前返回 `ErrClosed`、`Broadcast` 返回 `ErrClosed`、`Count` 为 0；并发 `Join/Leave/Broadcast/Close` 通过 `-race` | `go test -count=1 -v ./websocket -run '^TestHub$'`；`go test -race -count=1 ./websocket -run '^TestHub$'`；`go test -count=1 -v ./websocket -run '^TestHubCloseWaitsHandlers$'` |
| 停机等待 handler | 阻塞 handler 在 `Hub.Close` 中等待，释放后 `Close` 返回且连接数归零；忽略连接 ctx 的 handler 在 `ShutdownTimeout` 后由 `Close` 记 warn 并返回；重复 `Close` 幂等返回 nil | `go test -count=1 -v ./websocket -run '^TestHubCloseWaitsHandlers$'` |
| 示例构建 | `examples/websocket/main.go` 可编译 | `go build -o /dev/null ./examples/websocket` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-08 全部采用默认值）。

| ID | 默认决策 |
|---|---|
| Q-01 | 独立 `websocket` 包，底层 gorilla/websocket，业务不直接 import gorilla；`app` 装配由 `Options.Modules.WebSocket` 显式启用（不因 `WEBSOCKET_*` 自动启用）；入口 `websocket.New(Config) (*Hub, error)` + `Hub.Handler(HandlerFunc)` |
| Q-02 | 回调签名 `HandlerFunc func(c *web.Context, conn *Conn) error`（可读路由参数/鉴权信息，升级后只读不写响应）；返回 nil → `1000`，error → `1011` 并记日志，panic → 包内 recover + `1011` |
| Q-03 | 包内读写泵：`Read`/`ReadJSON` 单消费者（接收队列 16），`Send`/`SendMessage` 异步队列（默认 64，满则 `1013`）；默认 `PongWait=60s`、`PingInterval=30s`、`ReadLimit=64KiB`、`WriteTimeout=10s`；支持 Text/Binary 与 JSON |
| Q-04 | `Join`/`Leave`/`Broadcast`/`BroadcastMessage`/`Count`/`Close`；房间名由业务定义，`room==""` 表示全部连接；Hub 自动登记/清理经 `Hub.Handler` 升级的连接；`Hub.Close` 以 `1001` 关闭并等待在途 handler（≤ `ShutdownTimeout`），不接管 `http.Server.Shutdown` |
| Q-05 | `ConfigFromEnv` 读取 `WEBSOCKET_ALLOWED_ORIGINS`、`WEBSOCKET_READ_LIMIT`、`WEBSOCKET_HANDSHAKE_TIMEOUT`、`WEBSOCKET_WRITE_TIMEOUT`、`WEBSOCKET_PING_INTERVAL`、`WEBSOCKET_PONG_WAIT`、`WEBSOCKET_SEND_BUFFER`、`WEBSOCKET_SHUTDOWN_TIMEOUT`（默认 5s）；`Subprotocols`/`CheckOrigin`/`Logger` 仅代码配置 |
| Q-06 | 默认同源（Origin host == 请求 Host，无 Origin 放行）；`AllowedOrigins` 精确 `http(s)://host[:port]`（不支持 `*`）；`CheckOrigin` 可覆盖；握手失败按底层返回明文 HTTP 4xx，不套 JSON 封套；鉴权复用既有 HTTP 中间件 |
| Q-07 | 不与 `web.Timeout` 同用（文档明确禁止）；不拦截 `web.Recovery`（升级后由包内 recover）；应用负责在停机时调用 `hub.Close()` |
| Q-08 | 不做 SSE/长轮询、跨进程广播、消息持久化/离线补发/历史、重连协议、房间权限 API、压缩、Token 握手协议、客户端拨号器、其他 WebSocket 驱动抽象 |
