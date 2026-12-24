# websocket 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/websocket/`
> 设计文档：[docs/websocket.md](../websocket.md)｜[docs/web.md](../web.md)｜[docs/routing.md](../routing.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `websocket.New(cfg)` 创建 `Hub`，把 `*web.Context` 上的 HTTP 请求升级为长连接（业务不接触 gorilla 类型）；
- 在 `HandlerFunc` 中读写文本/二进制消息（`Read`/`SendMessage`）或 JSON（`ReadJSON`/`Send`）；
- 包内自动处理 Ping/Pong 心跳、读超时、连接关闭与上下文取消；发送队列满时以 `1013` 断开慢客户端；
- 用 `Hub` 的房间 API 做隔离广播：`Join`/`Leave`/`Broadcast`/`BroadcastMessage`/`Count`/`Close`；
- `app.Options.Modules.WebSocket` 非 nil 时由应用装配 `App.WebSocket` 默认 Hub，非 `app` 项目可手动构造。

完整配置键、关闭码表、心跳与慢客户端语义见 [docs/websocket.md](../websocket.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 最小 `.env` 见 [`examples/websocket/.env.example`](../../examples/websocket/.env.example)（HTTP 服务 + 可选的 `WEBSOCKET_*` 覆盖项）。默认来源校验为同源（无 `Origin` 头的非浏览器客户端放行）。

```bash
cd examples/websocket
cp .env.example .env
```

## 快速开始

```bash
cd examples/websocket
cp .env.example .env
go build -o /tmp/gsf-websocket-demo .
HTTP_PORT=18089 /tmp/gsf-websocket-demo &
SERVER_PID=$!

curl -s -i --max-time 2 \
  -H 'Connection: Upgrade' \
  -H 'Upgrade: websocket' \
  -H 'Sec-WebSocket-Version: 13' \
  -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' \
  "http://127.0.0.1:18089/ws/echo" | head -n 5
# 预期: HTTP/1.1 101 Switching Protocols / Upgrade: websocket / Sec-WebSocket-Accept: ...

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-websocket-demo
```

`curl` 仅用于验证握手升级；实际的文本/JSON 收发可使用任意 WebSocket 客户端连接 `ws://127.0.0.1:18089/ws/echo` 或 `ws://127.0.0.1:18089/ws/rooms/demo?name=alice`。

## 功能：升级与 HandlerFunc

示例 [`examples/websocket/main.go`](../../examples/websocket/main.go) 注册了两个端点：

```go
r.GET("/ws/echo", hub.Handler(echo))
r.GET("/ws/rooms/:room", hub.Handler(chatRoom(hub)))
```

- `Hub.Handler(handle)` 是原始端点：上游中间件（`RequestID`/`AccessLog`/认证/会话）在握手请求上正常执行，认证失败照常返回 JSON 封套并中止，不会升级；升级成功后 Handler 返回 `(nil, nil)`，不再写成功封套；
- `HandlerFunc` 签名 `func(c *web.Context, conn *websocket.Conn) error`：`c` 只用于读取路由参数、查询参数、请求头、`UserID` 等信息，升级后不得再写 HTTP 响应，也不能在返回后继续持有；
- Handler 返回 `nil` 以 `1000` 正常关闭；返回 error 记录 error 日志并以 `1011` 关闭；发生 panic 由包内 recover、记录日志并以 `1011` 关闭；
- 握手失败（非 GET、缺少 Upgrade 头、版本不符、来源被拒）按 WebSocket 协议返回 HTTP 4xx，不套统一封套；
- 来源校验默认同源（`Origin` 的 host 含端口与请求 `Host` 一致，忽略 scheme；无 `Origin` 放行）；配置 `WEBSOCKET_ALLOWED_ORIGINS` 后精确匹配列表，复杂规则通过代码字段 `CheckOrigin` 覆盖；不支持 `*`。

## 功能：读写消息、JSON 与心跳

原始 echo 使用 `Read` + `SendMessage`：

```go
func echo(c *web.Context, conn *websocket.Conn) error {
	logger := logging.From(conn.Context())
	for {
		msg, err := conn.Read()
		if err != nil {
			if connClosed(err) {
				logger.Info("echo 连接关闭", "err", err)
				return nil
			}
			return err
		}
		if err := conn.SendMessage(msg); err != nil {
			return err
		}
	}
}
```

- `Read` 返回下一条 Text/Binary 数据消息（控制帧由包内部处理）；`ReadJSON(&v)` 解码失败返回原始 JSON 错误且不关闭连接；
- `Send` 把 payload 编码为 JSON 文本消息入队；`SendMessage` 复制文本/二进制后入队；都是异步写，返回时仅保证入队；编码失败不影响连接，队列满返回 `ErrSendQueueFull` 并以 `1013` 关闭；
- 连接关闭错误：对端 Close 帧（含读限制触发的 `1009`）返回 `*websocket.CloseError`；心跳超时、读写失败、本端关闭等返回 `errors.Is(err, websocket.ErrClosed)` 为真的错误；示例用 `connClosed` 统一判断；
- 心跳：写泵每 `WEBSOCKET_PING_INTERVAL` 发 Ping；读泵在 `WEBSOCKET_PONG_WAIT` 内无活动时以 `1001` 关闭；单条消息超过 `WEBSOCKET_READ_LIMIT` 以 `1009` 关闭；
- `Read`/`ReadJSON` 同一连接同一时刻只能有一个 goroutine 调用；`Send`/`SendMessage`/`Close`/`Context`/`Done` 并发安全。

## 功能：房间与广播

示例聊天室把同房间消息广播给所有连接：

```go
hub.Join(room, conn)
defer hub.Leave(room, conn)

if _, err := hub.Broadcast(room, ChatMessage{
	Room: room, From: "system", Text: name + " 加入了房间", At: time.Now(),
}); err != nil {
	return err
}
logger.Info("进入房间", "online", hub.Count(room))
```

- 房间名为任意非空字符串、区分大小写；`Join`/`Leave` 幂等，空房间名或已关闭连接为 no-op；连接结束时 Hub 自动从所有房间与登记表移除（显式 `Leave` 可选）；
- `Broadcast(room, payload)` 先 JSON 编码一次再逐连接入队，返回成功入队数量；`payload` 编码失败返回错误且不发送；`room == ""` 表示向 Hub 全部连接广播；
- `BroadcastMessage(room, msg)` 原样发送文本/二进制；慢客户端（队列满）会被关闭并跳过，计入关闭数量；
- 示例聊天室对 `ReadJSON` 解码失败只记 warn 并继续等待下一条；`hub.Count(room)` 查看在线数；房间顺序与广播到达顺序不做保证。

## 功能：生命周期与关闭

```go
go func() {
	<-ctx.Done()
	if err := hub.Close(); err != nil {
		appLog.Warn("关闭 WebSocket 连接失败", "err", err)
	}
}()
```

- 升级后的连接不再属于 `http.Server` 的活跃请求，**`web.Server.Shutdown` 不会关闭也不会等待它们**；应用必须在停机时调用 `hub.Close()`（示例在 `ctx.Done()` 与 `srv.Run` 返回后各调用一次，幂等）；
- `Hub.Close()` 以 `1001`（Going Away）关闭全部连接并等待关闭动作完成；之后新升级请求在升级前返回错误，`Broadcast` 返回 `ErrClosed`，`Count` 为 0；
- `Conn.Context()` 在任一方关闭、心跳超时、读写失败、慢客户端、`Conn.Close`/`Hub.Close` 时取消，并继承握手请求的上下文值（`request_id` 等）；Handler 内可用 `logging.From(conn.Context())`；
- `Conn.Close(code, reason)` 只接受允许的关闭码与合法原因，重复调用返回 nil。

## 功能：配置与 app 装配

- `websocket.ConfigFromEnv(env)` 读取 `WEBSOCKET_ALLOWED_ORIGINS`、`WEBSOCKET_READ_LIMIT`、`WEBSOCKET_HANDSHAKE_TIMEOUT`、`WEBSOCKET_WRITE_TIMEOUT`、`WEBSOCKET_PING_INTERVAL`、`WEBSOCKET_PONG_WAIT`、`WEBSOCKET_SEND_BUFFER`；非法值记入 `env.Err()` 并回退默认，`PingInterval >= PongWait` 一并回退；
- `Subprotocols`、`CheckOrigin`、`Logger` 仅代码配置；`New` 校验全部字段并返回 `*Hub`；
- `app` 装配：`app.Options.Modules.WebSocket = &websocket.Options{...}` 非 nil 时读取 `WEBSOCKET_*` 并创建 `App.WebSocket`，关闭应用时自动 `hub.Close()`；业务在 `Options.Routes` 中挂 `a.WebSocket.Handler(...)`。未启用时 `App.WebSocket` 为 nil、不读取 `WEBSOCKET_*`；仅配置 `WEBSOCKET_*` 不会自动启用。

## 常见问题

- **浏览器连接被拒绝 403？** 默认同源校验要求 `Origin` 的 host 与请求 `Host` 一致；跨域页面需配置 `WEBSOCKET_ALLOWED_ORIGINS` 精确来源或用 `CheckOrigin`。
- **`curl` 看到 101 后退出/超时正常吗？** 正常；101 表示升级成功，`curl` 不是完整 WebSocket 客户端，随后断开会产生一次连接关闭日志。
- **HTTP 服务停了 WebSocket 连接还活着？** 升级后的连接不受 `http.Server.Shutdown` 管理，必须显式 `hub.Close()`；示例已接入。
- **能给 WebSocket 路由挂 `web.Timeout` 吗？** 不建议；连接上下文剥离了请求 deadline，`web.Timeout` 不会取消连接，但超时后会产生误导性的超时日志。连接存活性由心跳/读超时控制。
- **慢客户端会怎样？** 发送队列达到 `WEBSOCKET_SEND_BUFFER` 时 `Send`/`SendMessage` 返回 `ErrSendQueueFull`，连接以 `1013` 关闭并在广播时跳过。
- **消息会持久化/离线补发/跨实例广播吗？** 不会；本包只负责单进程连接与房间广播，持久化/多实例同步需结合 `queue`/`redis` 自行实现。
- **为什么不用 gorilla 类型？** 框架封装了连接读写与心跳，业务只使用 `*websocket.Conn`/`Hub`；关闭码等常量由本包导出。
- **`app` 不启用 `Modules.WebSocket` 时会有 `App.WebSocket` 吗？** 不会，且不读取/校验 `WEBSOCKET_*`。

## 相关链接

- 设计文档：[docs/websocket.md](../websocket.md)、[docs/web.md](../web.md)、[docs/routing.md](../routing.md)、[docs/configuration.md](../configuration.md)
- 示例：[examples/websocket/](../../examples/websocket/)、[examples/websocket/main.go](../../examples/websocket/main.go)、[examples/websocket/.env.example](../../examples/websocket/.env.example)
- 手册：[用户开发者使用手册](README.md)
