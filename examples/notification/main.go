// notification 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 notification 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/notification"
)

type User struct {
	ID   string
	Name string
}

// Welcome 通知：按频道返回消息；缺少的频道跳过。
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

func main() {
	env := config.NewEnv(".env")
	dbCfg := database.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	notifCfg := notification.ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		return
	}

	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		return
	}
	defer closeLog()

	ctx := context.Background()
	dbm, err := database.Open(ctx, dbCfg, logger)
	if err != nil {
		logger.Error("数据库连接失败", "err", err)
		return
	}
	defer dbm.Close()

	// 示例自己建表：使用站内消息配置指定的连接，存在则不再创建
	db, err := dbm.DB(notifCfg.DBConnection)
	if err != nil {
		logger.Error("获取数据库连接失败", "err", err)
		return
	}
	if !db.Migrator().HasTable(notifCfg.DBTable) {
		if err := notification.CreateInboxTable(ctx, database.NewSchema(ctx, db), notifCfg.DBTable); err != nil {
			logger.Error("创建站内消息表失败", "err", err)
			return
		}
	}

	inbox, err := notification.NewInbox(notifCfg, notification.Dependencies{DB: dbm, Logger: logger})
	if err != nil {
		logger.Error("初始化收件箱失败", "err", err)
		return
	}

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
	if err != nil {
		logger.Error("初始化通知器失败", "err", err)
		return
	}

	users := []*User{{ID: "user:1", Name: "Alice"}, {ID: "user:2", Name: "Bob"}}
	if err := notifier.Send(ctx, Welcome{Greeting: "欢迎来到示例应用"}, users...); err != nil {
		logger.Error("发送通知失败", "err", err)
		return
	}

	// 站内消息：未读列表、未读数、标记已读
	messages, err := inbox.List(ctx, "user:1", notification.ListOptions{UnreadOnly: true, Limit: 20})
	if err != nil {
		logger.Error("读取站内消息失败", "err", err)
		return
	}
	unread, err := inbox.UnreadCount(ctx, "user:1")
	if err != nil {
		logger.Error("统计未读消息失败", "err", err)
		return
	}
	logger.Info("站内消息", "recipient", "user:1", "unread", unread, "returned", len(messages))
	for _, m := range messages {
		logger.Info("消息", "id", m.ID, "type", m.Type, "title", m.Title, "read", m.ReadAt != nil)
	}
	if len(messages) > 0 {
		if _, err := inbox.MarkRead(ctx, "user:1", messages[0].ID); err != nil {
			logger.Error("标记已读失败", "err", err)
			return
		}
	}
}
