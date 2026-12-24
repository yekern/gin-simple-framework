# notification 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/notification/`
> 设计文档：[docs/notification.md](../notification.md)｜[docs/database.md](../database.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `Notification[N]` 为收件人按「频道 → 消息」构建通知，`Notifier.Send` 按频道注册顺序投递；
- 内置站内消息频道（`inbox`，落库 `notifications` 表）与日志频道（`log`，开发/示例用）；
- 站内消息收件箱按 `recipient` 隔离：`List`（未读/分页）、`UnreadCount`、`MarkRead`、`MarkAllRead`、`Delete`；
- 业务可通过 `NewChannel[N, R, M]` 注册自定义频道（邮件、短信等）；
- 整个发送是同步的，不内置队列/重试/模板渲染；需要异步时在队列任务或事件监听器里调用 `Send`。

`notification` 是独立可选包，不进入 `app` 装配；完整配置键、频道与收件箱规则见 [docs/notification.md](../notification.md)。

## 运行前准备

- Go 1.27.3 及以上。
- 示例使用 SQLite（纯 Go，无需外部服务）；最小 `.env` 见 [`examples/notification/.env.example`](../../examples/notification/.env.example)（`DB_DRIVER=sqlite`、`DB_DATABASE=storage/notification.sqlite`、`NOTIFICATION_DB_TABLE=notifications`）。
- 生产可切换到 MySQL/PostgreSQL（按 [docs/database.md](../database.md) 配置 `DB_*`），并用迁移创建 `notifications` 表（`notification.CreateInboxTable`）。

```bash
cd examples/notification
cp .env.example .env
```

## 快速开始

```bash
cd examples/notification
cp .env.example .env
go run .
rm .env
```

预期输出（无 `level=ERROR`）：

```text
time=... level=INFO msg=notification component=notification channel=log recipient=user:1 type=welcome title=欢迎加入 body="你好 Alice，欢迎来到示例应用" link=""
time=... level=INFO msg=notification component=notification channel=log recipient=user:2 type=welcome title=欢迎加入 body="你好 Bob，欢迎来到示例应用" link=""
time=... level=INFO msg=站内消息 recipient=user:1 unread=1 returned=1
time=... level=INFO msg=消息 id=1 type=welcome title=欢迎加入 read=false
```

示例会在 `storage/notification.sqlite` 建表并写入数据；重复演示前删除该库文件（或整个 `storage/` 目录），否则新消息会继续累积、未读数不再为 1。

## 功能：通知与消息

示例 [`examples/notification/main.go`](../../examples/notification/main.go) 定义通知类型，按频道返回 `notification.Text`：

```go
type Welcome struct {
	Greeting string
}

func (n Welcome) Messages(u *User) (notification.Messages, error) {
	text := notification.Text{
		Type:  "welcome",
		Title: "欢迎加入",
		Body:  fmt.Sprintf("你好 %s，%s", u.Name, n.Greeting),
		Data:  map[string]any{"user_id": u.ID},
	}
	return notification.Messages{
		notification.ChannelInbox: text,
		notification.ChannelLog:   text,
	}, nil
}
```

- `Text` 字段：`Type`、`Title`、`Body`、可选 `Link` 与 `Data`（JSON 可编码）；
- `Messages` 中缺省的频道、值为 `nil` 的频道、`route` 返回 false 或收件人类型不匹配的频道会被跳过；所有频道跳过的收件人为 no-op；
- `Send` 先为全部收件人准备消息并校验（频道已注册、载荷类型匹配等），任一准备错误时不投递任何消息；之后按收件人顺序、频道注册顺序投递，某个频道发送失败立即停止并返回包装错误（含频道名与收件人键，不含正文/数据），已成功投递不补偿不回滚；
- `recipients` 为空返回 nil；`notification` 为 nil 返回错误。

## 功能：频道注册

```go
notifier, err := notification.New(notification.Options{
	Channels: []notification.Channel{
		notification.InboxChannel(inbox, func(u *User) (string, bool) {
			return u.ID, u.ID != ""
		}),
		notification.LogChannel(logger, func(u *User) (string, bool) {
			return u.ID, u.ID != ""
		}),
	},
})
```

- `Options.Channels` 的顺序就是同一通知的频道投递顺序；`Notifier.Channels()` 按注册顺序返回频道名；
- 频道名必须匹配 `^[a-z][a-z0-9_]*$` 且不能重复；`route`/`send` 不能为 nil；`NewChannel[N, R, M](name, route, send)` 用于自定义频道，载荷类型按注册类型精确匹配（`Text` 与 `*Text` 不同）；
- 频道由代码显式注册，不按环境变量自动选择；`NOTIFICATION_*` 只配置站内消息存储。

## 功能：站内消息（inbox）

示例先按需建表，再构造 `Inbox` 并读取未读：

```go
if !db.Migrator().HasTable(notifCfg.DBTable) {
	if err := notification.CreateInboxTable(ctx, database.NewSchema(ctx, db), notifCfg.DBTable); err != nil {
		return
	}
}

inbox, err := notification.NewInbox(notifCfg, notification.Dependencies{DB: dbm, Logger: logger})

messages, err := inbox.List(ctx, "user:1", notification.ListOptions{UnreadOnly: true, Limit: 20})
unread, err := inbox.UnreadCount(ctx, "user:1")
_, err = inbox.MarkRead(ctx, "user:1", messages[0].ID)
```

- `Config.DBConnection`/`DBTable` 来自 `NOTIFICATION_DB_CONNECTION`/`NOTIFICATION_DB_TABLE`（默认 `notifications`）；示例使用站内消息配置指定的连接建表；
- 表结构由 `CreateInboxTable` 创建（`id`/`recipient`/`type`/`title`/`body`/`link`/`data`/`read_at`/时间戳），生产迁移中在 `Up`/`Down` 调用 `CreateInboxTable`/`DropInboxTable`；
- `List` 按 `id DESC` 返回最新在前，`Limit<=0` 默认 20、最大 100，`Offset<0` 返回错误；`ReadAt` 为 nil 表示未读；`Data` 为解码后的 JSON；
- `MarkRead` 只更新当前 `recipient` 下未读的指定 ID 并返回受影响行数，重复调用幂等返回 0；`MarkAllRead` 作用于该收件人全部未读；`Delete` 只删除当前 `recipient` 下的指定 ID；
- 所有查询都带 `recipient` 过滤，不能跨收件人读写；`ids` 为空为 no-op 返回 0；过期/清理不自动进行，可由业务定时调用 `Delete`。

## 功能：日志频道

`notification.LogChannel(logger, route)` 不访问数据库，按 Info 记录 `component=notification`、`channel=log`、`recipient`、`type`、`title`、`body`、`link`。示例中两位收件人各输出一条日志；`logger` 为 nil 时回退 `slog.Default()`。

## 功能：自定义频道与异步发送

业务自定义频道使用 `notification.NewChannel`：

```go
notification.NewChannel[*User, string, notification.Text](
	"mail",
	func(u *User) (string, bool) { return u.Email, u.Email != "" },
	func(ctx context.Context, email string, msg notification.Text) error {
		return sendMail(ctx, email, msg)
	},
)
```

`Send` 是同步调用；需要后台执行/重试时，在队列任务（`queue.Handler`）或 `event.ListenQueued` 的任务里调用 `Send`，由队列负责重试与死信，见 [queue.md](queue.md) 与 [event.md](event.md)。

## 常见问题

- **`notification` 会自动进入 `app` 装配或按环境变量选频道吗？** 不会；没有 `App.Notification`，频道全部由代码注册，`NOTIFICATION_*` 只配置站内消息存储。
- **示例第二次运行未读数为什么不是 1？** 消息追加写入持久化 SQLite 库；重复演示前删除 `storage/notification.sqlite`（或整个 `storage/`）。
- **为什么显示“表不存在”或数据库错误？** 站内消息需要先创建表；示例自动按需建表，生产请在迁移中调用 `notification.CreateInboxTable`，并核对 `NOTIFICATION_DB_TABLE` 与连接配置。
- **支持邮件/短信/模板吗？** 不内置邮件/短信传输与模板渲染；用 `Text` 传现成文本，自定义频道实现具体发送，模板渲染由业务在调用 `Send` 前完成。
- **会发送到一半失败吗？** 准备阶段出错不会投递任何消息；投递阶段某频道失败会立即停止，之前已成功投递不会回滚，也不自动重试。
- **未读数会缓存吗？** 不会；`UnreadCount` 直接查库，量大时由业务结合 `cache` 自行缓存。
- **能跨收件人标记已读/删除吗？** 不能；`MarkRead`/`MarkAllRead`/`Delete` 都限定当前 `recipient`，不匹配的 ID 影响 0 行且不报错。
- **错误会泄露消息正文吗？** 准备/发送错误包含频道名与收件人键，不包含正文/数据；数据库驱动错误按原样透传。

## 相关链接

- 设计文档：[docs/notification.md](../notification.md)、[docs/database.md](../database.md)、[docs/schema.md](../schema.md)、[docs/queue.md](../queue.md)、[docs/event.md](../event.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/notification/](../../examples/notification/)、[examples/notification/main.go](../../examples/notification/main.go)、[examples/notification/.env.example](../../examples/notification/.env.example)
- 手册：[用户开发者使用手册](README.md)、[database.md](database.md)、[queue.md](queue.md)、[event.md](event.md)
