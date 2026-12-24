# notification 设计（消息通知 + 站内消息）

> 状态：已确认｜日期：2026-12-24
> 用法示例：`examples/notification/main.go`、`examples/notification/.env.example`（目标用法，包实现后可编译）
> 包路径：`github.com/yekern/gin-simple-framework/notification`
> 模块装配：不进入 `app` 装配（无 `App.Notification`）；业务手动构造 `notification.New` 与 `notification.NewInbox` 并注入；`NOTIFICATION_*` 仅在 `notification.ConfigFromEnv` 中读取。
> 关联文档：[database.md](database.md)、[schema.md](schema.md)、[queue.md](queue.md)、[event.md](event.md)

## 一句话

`notification` 是**可选的消息通知包**：一条通知按收件人构建「频道 → 消息」，`Notifier` 按注册的频道顺序投递；内置**站内消息**（`inbox` 频道，落库并提供未读/已读查询）与 **日志**（`log` 频道，开发/示例用），其他频道（邮件、短信等）由业务通过 `NewChannel` 注册。不进入 `app` 装配；不内置邮件/短信传输、模板渲染、队列任务或实时广播。

## 怎么用

```go
type User struct {
    ID   string
    Name string
}

// 一条通知按收件人返回各频道的消息；缺少的频道跳过。
type Welcome struct{}

func (Welcome) Messages(u *User) (notification.Messages, error) {
    text := notification.Text{
        Type:  "welcome",
        Title: "欢迎加入",
        Body:  fmt.Sprintf("你好 %s，欢迎来到示例应用", u.Name),
        Data:  map[string]any{"user_id": u.ID},
    }
    return notification.Messages{
        notification.ChannelInbox: text,
        notification.ChannelLog:   text,
    }, nil
}

inbox, err := notification.NewInbox(notifCfg, notification.Dependencies{
    DB:     dbMgr,
    Logger: logger,
})
if err != nil {
    return err
}

notifier, err := notification.New(notification.Options{
    Channels: []notification.Channel{
        // 站内消息频道：route 返回收件人存储键（如 "user:1"）；false 表示该收件人不接收
        notification.InboxChannel(inbox, func(u *User) (string, bool) {
            return u.ID, u.ID != ""
        }),
        // 日志频道：开发/示例用，不落库
        notification.LogChannel(logger, func(u *User) (string, bool) {
            return u.ID, u.ID != ""
        }),
    },
})
if err != nil {
    return err
}

if err := notifier.Send(ctx, Welcome{}, &User{ID: "user:1", Name: "Alice"}); err != nil {
    return err
}

// 站内消息读取（均按 recipient 隔离）
unread, err := inbox.List(ctx, "user:1", notification.ListOptions{UnreadOnly: true, Limit: 20})
if err != nil {
    return err
}
count, err := inbox.UnreadCount(ctx, "user:1")
_, err = inbox.MarkRead(ctx, "user:1", unread[0].ID)
```

表由业务迁移创建（或示例中 `CreateInboxTable` 直接建表）：

```go
func (CreateNotifications) Up(ctx context.Context, s *database.Schema) error {
    return notification.CreateInboxTable(ctx, s, "notifications")
}
func (CreateNotifications) Down(ctx context.Context, s *database.Schema) error {
    return notification.DropInboxTable(ctx, s, "notifications")
}
```

完整示例见 `examples/notification/main.go`、`examples/notification/.env.example`。

## 配置

| 配置键 | 默认 | 说明 |
|---|---|---|
| `NOTIFICATION_DB_CONNECTION` | 空 | 站内消息使用的 `database.Manager` 连接名；空串选择默认连接 |
| `NOTIFICATION_DB_TABLE` | `notifications` | 站内消息表名；必须匹配 `^[A-Za-z_][A-Za-z0-9_]*$`，空串归一默认值。仅在 `notification.ConfigFromEnv` 读取 |

```go
type Config struct {
    DBConnection string // NOTIFICATION_DB_CONNECTION；空 = 默认连接
    DBTable      string // NOTIFICATION_DB_TABLE，默认 notifications
}

func ConfigFromEnv(env *config.Env) Config
```

- `ConfigFromEnv` 读取上述两个键；非法表名记入 `env.Err()` 并回退默认值。
- 频道与通知器不读环境变量：频道由业务代码显式注册（不使用 `*_DRIVER` 开关）；`NOTIFICATION_*` 只服务内置站内消息存储。

## 类型与 API

```go
// Text 是内置频道（inbox / log）共用的消息载荷。
type Text struct {
    Type  string         // 消息类型标识，如 "welcome"、"invoice.paid"
    Title string         // 标题
    Body  string         // 正文
    Link  string         // 可选跳转地址
    Data  map[string]any // 可选附加 JSON 数据
}

// Messages 按频道名给出消息载荷；值为 nil 或缺省表示跳过该频道。
type Messages map[string]any

// Notification 为收件人 N 构造消息。
type Notification[N any] interface {
    Messages(notifiable N) (Messages, error)
}

// 内置频道名。
const (
    ChannelInbox = "inbox"
    ChannelLog   = "log"
)

// Channel 是注册到 Notifier 的投递频道（由 NewChannel / InboxChannel / LogChannel 构造）。
type Channel struct{ /* 名称、收件人类型、消息类型、route/send 闭包 */ }

// NewChannel 构造名为 name 的频道：从收件人 N 取路由 R（第二个返回值为 false 表示跳过），
// 把类型为 M 的消息投递到该路由。name 必须匹配 ^[a-z][a-z0-9_]*$。
func NewChannel[N, R, M any](name string, route func(N) (R, bool), send func(ctx context.Context, route R, message M) error) Channel

// InboxChannel 构造内置站内消息频道（名称 ChannelInbox，消息类型 Text）。
func InboxChannel[N any](inbox *Inbox, route func(N) (string, bool)) Channel

// LogChannel 构造内置日志频道（名称 ChannelLog，消息类型 Text）；logger 为 nil 用 slog.Default()。
func LogChannel[N any](logger *slog.Logger, route func(N) (string, bool)) Channel

type Options struct {
    Channels []Channel // 注册顺序即同一通知的频道投递顺序
}

type Notifier struct{ /* 构造后只读的频道表 */ }

// New 校验频道名非空/格式/不重复、route 与 send 非 nil，返回通知器。
func New(opts Options) (*Notifier, error)

// Send 对每个收件人准备消息并投递；详见行为规则。
func (n *Notifier) Send[N any](ctx context.Context, notification Notification[N], recipients ...N) error

// Channels 返回已注册频道名（按注册顺序）。
func (n *Notifier) Channels() []string
```

站内消息存储：

```go
type Dependencies struct {
    DB     *database.Manager // 必填
    Logger *slog.Logger      // 可选；nil 用 slog.Default()
}

// NewInbox 校验表名与 DB 管理器，按 Config.DBConnection 解析连接（空 = 默认连接）。
func NewInbox(cfg Config, deps Dependencies) (*Inbox, error)

type Inbox struct{ /* 解析后的 *gorm.DB、表名、logger */ }

type StoredMessage struct {
    ID        int64
    Recipient string
    Type      string
    Title     string
    Body      string
    Link      string
    Data      map[string]any // 解码后的 Text.Data；无数据为 nil
    ReadAt    *time.Time     // nil 表示未读
    CreatedAt time.Time
}

type ListOptions struct {
    UnreadOnly bool // true 只返回未读
    Limit      int  // <=0 使用 20；最大 100
    Offset     int  // >=0
}

func (i *Inbox) List(ctx context.Context, recipient string, opts ListOptions) ([]StoredMessage, error)
func (i *Inbox) UnreadCount(ctx context.Context, recipient string) (int64, error)
func (i *Inbox) MarkRead(ctx context.Context, recipient string, ids ...int64) (int64, error)
func (i *Inbox) MarkAllRead(ctx context.Context, recipient string) (int64, error)
func (i *Inbox) Delete(ctx context.Context, recipient string, ids ...int64) (int64, error)

// 建表/删表（使用现有 database.Schema 构建器；table 为空用 notifications）。
func CreateInboxTable(ctx context.Context, s *database.Schema, table string) error
func DropInboxTable(ctx context.Context, s *database.Schema, table string) error
```

`notifications` 表结构（`CreateInboxTable`）：

| 列 | 类型/约束 | 说明 |
|---|---|---|
| `id` | `BIGINT` 自增主键 | 消息 ID |
| `recipient` | `VARCHAR(191)` 非空、索引 | 收件人路由键（如 `user:1`） |
| `type` | `VARCHAR(100)` 非空 | 消息类型（如 `welcome`） |
| `title` | `VARCHAR(255)` 非空 | 标题 |
| `body` | `TEXT` 非空 | 正文 |
| `link` | `VARCHAR(255)` 非空、默认空串 | 跳转地址 |
| `data` | `JSON` 可空 | `Text.Data` 的 JSON 编码 |
| `read_at` | `DATETIME` 可空 | 读取时间；NULL 表示未读 |
| `created_at` / `updated_at` | 时间戳 | 由 `t.Timestamps()` 生成 |

## 行为规则

- **准备全部再投递**：`Send` 先对每个收件人调用一次 `notification.Messages(recipient)` 并完成校验（每个频道名已注册、载荷类型与该频道注册类型一致、收件人类型可由频道路由），全部收件人准备成功后才开始投递。任一准备步骤出错（`Messages` 返回错误、未知频道、载荷类型不匹配、nil 载荷对应的频道无效等）时返回错误且**不投递任何消息**。
- **跳过规则**：`Messages` 中缺省的频道名跳过；载荷值为 `nil` 跳过；频道 `route` 返回 `false` 或收件人动态类型不匹配该频道注册的收件人类型时跳过该频道。所有频道都跳过时该收件人为 no-op。
- **投递顺序与失败**：按 `recipients` 顺序逐个收件人、按频道注册顺序（`Options.Channels`）投递。某个频道 `send` 返回错误时立即停止并返回包装错误（包含频道名与收件人路由键，不含正文/数据内容）；此前已成功的投递保留，不做补偿/回滚/重试。
- **收件人与零参数**：`recipients` 为空时返回 nil（不调用 `Messages`）；`notification` 为 nil 返回错误。频道 `newChannel` 的载荷类型匹配按注册类型 `M` 判定（`Text` 与 `*Text` 视为不同类型）。
- **站内消息**：`InboxChannel` 把 `Text` 写入 `notifications` 表（`Data` 做 JSON 编码，`read_at` 为 NULL）；`List` 按 `id DESC`（最新在前）返回，`Limit<=0` 用 20、上限 100，`Offset<0` 返回错误；`MarkRead` 只把当前 `recipient` 下未读（`read_at IS NULL`）的指定 ID 标记为已读并返回受影响行数（重复调用幂等返回 0）；`MarkAllRead` 同理作用于该收件人全部未读；`Delete` 只删除当前 `recipient` 下的指定 ID；所有查询都带 `recipient` 过滤，不能跨收件人读写（不匹配的 ID 影响 0 行，不报错）。`ids` 为空时为 no-op 返回 0。
- **日志频道**：`LogChannel` 以 Info 级别记录 `component=notification`、`channel=log`、`recipient`、`type`、`title`、`body`、`link`；不访问数据库，日志级别由注入的 logger 决定。
- **并发**：`Notifier`/`Inbox` 构造后只读配置，`Send`/`Inbox` 方法可并发调用；频道 `route`/`send` 函数与数据库连接由调用方保证并发安全。
- **错误文本**：配置/构造错误包含表名/频道名/原因，不含消息正文与数据；`Send` 包装错误包含频道名与收件人键。数据库错误透传驱动上下文信息（不额外转储 `Text.Data`）。

## 文件布局

```text
notification/
├── config.go        // Config、ConfigFromEnv、表名校验
├── notification.go  // Notification、Messages、Text、Notifier、New、Send
├── channel.go       // Channel、NewChannel、InboxChannel、准备/匹配/投递
├── inbox.go         // Inbox、NewInbox、StoredMessage、List/UnreadCount/MarkRead/MarkAllRead/Delete、CreateInboxTable/DropInboxTable
├── log.go           // LogChannel
└── *_test.go
```

示例：`examples/notification/main.go`、`examples/notification/.env.example`。

## 边界与不做

- 不进入 `app` 装配，不提供 `App.Notification`；不按环境变量自动选择频道（频道由代码注册），`NOTIFICATION_*` 仅配置站内消息存储。
- 不内置邮件（SMTP/API）、短信、Slack 等传输；邮件消息后续可由独立 `mail` 包或业务自定义频道实现（`NewChannel` 已提供扩展点）。不渲染 `view` 模板：`Text` 只带现成文本，业务需要本地化/模板时在调用 `Send` 前生成。
- 不内置队列任务、重试、超时与延迟投递：`Send` 是同步调用；需要异步时在 `queue.Handler` 或 `event.ListenQueued` 的任务里调用 `Send`，由队列负责重试/死信。
- 不做实时广播/WebSocket、通知偏好设置、静音/免打扰、限流/去重、发送状态回执、已读回执统计或未读数缓存（未读数直接查库；量大时由业务用 `cache` 缓存）。
- 不做自动清理/归档（不提供后台 GC；需要时用 `Delete` 或定时任务按 `id`/时间清理）。不做跨库事务：多个收件人/多个频道投递不保证原子性。
- 不做模板变量替换、富文本/HTML 清洗、附件；`Text` 字段按原样存储与记录。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 配置与构造 | `ConfigFromEnv` 读取 `NOTIFICATION_DB_CONNECTION`/`NOTIFICATION_DB_TABLE`（默认 `notifications`、空表名归一、非法表名记入 `env.Err()` 并回退）；`NewInbox` 校验表名、非 nil `DB`、连接存在 | `go test -count=1 -v ./notification -run '^TestConfig$'` |
| 频道注册 | `NewChannel` 自定义频道按类型路由与投递；`InboxChannel` 使用 `inbox` 名称与 `Text` 载荷；`New` 校验频道名格式/重复、`route`/`send` 非 nil；`Channels()` 按注册顺序 | `go test -count=1 -v ./notification -run '^TestChannel$'` |
| 发送语义 | 全部收件人准备成功后才投递；频道按注册顺序；缺省/nil/route=false/收件人类型不匹配跳过；未知频道、载荷类型不匹配、`Messages` 错误时不投递任何消息；`send` 错误立即停止且错误含频道名/收件人键；零收件人 no-op；nil 通知报错；并发 `Send` 通过 `-race` | `go test -count=1 -v ./notification -run '^TestSend$'`；`go test -race -count=1 ./notification -run '^TestSend$'` |
| 站内消息 | SQLite 临时库 `CreateInboxTable`/`DropInboxTable`；经 `InboxChannel` 写入；`List` 最新在前、`UnreadOnly`、分页与 Limit/Offset 规则；`UnreadCount`；`MarkRead`/`MarkAllRead` 幂等与行数；`Delete`；收件人隔离；`Data` JSON 往返与非法值报错；MySQL/PostgreSQL 集成按环境变量跳过 | `go test -count=1 -v ./notification -run '^TestInbox$'`；`go test -count=1 -v ./notification -run '^TestDatabaseIntegration$'`（未设环境变量时 skip） |
| 日志频道 | `LogChannel` 使用 `log` 名称与 `Text` 载荷；按 Info 输出 `component=notification`、`recipient`、`type`、`title`、`body`、`link`；不访问数据库；nil logger 用 `slog.Default()` | `go test -count=1 -v ./notification -run '^TestLogChannel$'` |
| 示例构建 | `examples/notification/main.go` 可编译并能建表、发送、读取未读（包实现后） | `go build -o /dev/null ./examples/notification` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-07 全部采用默认值）。

| ID | 默认决策 |
|---|---|
| Q-01 | “消息”落为独立 `notification` 包（消息通知 + 站内消息）：多频道投递 + 站内收件箱；不进入 `app` 装配、不按环境变量选择频道；`NOTIFICATION_*` 仅配置站内消息存储 |
| Q-02 | 核心模型：`Notification[N]` 泛型 + `Messages`（频道名 → 载荷）+ 显式注册的 `Channel`（`NewChannel[N,R,M]`）；内置 `inbox`（`InboxChannel`）与 `log`（`LogChannel`）频道，载荷均为 `Text`；不使用邮件/短信/Slack 传输 |
| Q-03 | `Send[N](ctx, notification, recipients...)`：先准备全部收件人（校验频道/载荷/路由）再按收件人顺序与频道注册顺序投递；准备错误不投递任何消息；投递首错停止、不回滚不重试；`Send` 同步执行，不内置队列任务 |
| Q-04 | 站内消息：`Config`（`NOTIFICATION_DB_CONNECTION`、`NOTIFICATION_DB_TABLE=notifications`）、`NewInbox`、`CreateInboxTable`/`DropInboxTable`；`List`（`UnreadOnly`、`Limit` 默认 20 上限 100、`Offset`）、`UnreadCount`、`MarkRead`、`MarkAllRead`、`Delete`，全部按 `recipient` 隔离 |
| Q-05 | 站内消息表 `notifications`：`id`/`recipient`/`type`/`title`/`body`/`link`/`data`/`read_at`/时间戳；`Data` 为 JSON；`List` 按 `id DESC`；`MarkRead` 只更新未读行且幂等；不做自动清理 |
| Q-06 | 频道注册：`NewChannel` 名称 `^[a-z][a-z0-9_]*$`、不重名、`route`/`send` 非 nil；载荷类型按注册类型精确匹配；`route` 返回 `false` 或收件人类型不匹配时跳过；未知频道/类型不匹配在准备阶段报错；`Notifier.Channels()` 返回注册顺序 |
| Q-07 | 不做邮件/短信传输、模板渲染、实时广播、通知偏好、限流/去重、发送回执、未读缓存、自动清理、跨库事务；异步发送由业务在 `queue.Handler` / `event.ListenQueued` 中调用 `Send` |
