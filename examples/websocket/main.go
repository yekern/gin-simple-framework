// websocket 包用法示例：echo 端点（原始文本/二进制）与房间广播。
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
	"github.com/yekern/gin-simple-framework/websocket"
)

type ChatMessage struct {
	Room string    `json:"room,omitempty"`
	From string    `json:"from"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// connClosed 判断读错误是否表示连接已结束：对端 Close 帧或传输/心跳/本端关闭。
func connClosed(err error) bool {
	var closed *websocket.CloseError
	return errors.As(err, &closed) || errors.Is(err, websocket.ErrClosed)
}

// echo 原样返回每条文本/二进制消息；返回 nil 表示正常关闭（1000）。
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

// chatRoom 把同一房间内的消息广播给所有连接（JSON 文本）。
func chatRoom(hub *websocket.Hub) websocket.HandlerFunc {
	return func(c *web.Context, conn *websocket.Conn) error {
		room := c.Param("room")
		name := c.Query("name")
		if name == "" {
			name = "匿名"
		}
		logger := logging.From(conn.Context()).With("room", room, "name", name)

		hub.Join(room, conn)
		defer hub.Leave(room, conn)

		if _, err := hub.Broadcast(room, ChatMessage{
			Room: room,
			From: "system",
			Text: name + " 加入了房间",
			At:   time.Now(),
		}); err != nil {
			return err
		}
		logger.Info("进入房间", "online", hub.Count(room))

		for {
			var in ChatMessage
			if err := conn.ReadJSON(&in); err != nil {
				if connClosed(err) {
					logger.Info("聊天连接关闭", "err", err)
					return nil
				}
				// JSON 解码失败不关闭连接；记录后继续等待下一条
				logger.Warn("消息解析失败", "err", err)
				continue
			}
			if in.Text == "" {
				continue
			}
			if _, err := hub.Broadcast(room, ChatMessage{
				Room: room,
				From: name,
				Text: in.Text,
				At:   time.Now(),
			}); err != nil {
				return err
			}
		}
	}
}

func main() {
	env := config.NewEnv(".env")
	webCfg := web.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	wsCfg := websocket.ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		os.Exit(1)
	}

	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		os.Exit(1)
	}
	defer closeLog()
	slog.SetDefault(logger)
	appLog := logger.With("component", "app")

	hub, err := websocket.New(wsCfg)
	if err != nil {
		appLog.Error("WebSocket 初始化失败", "err", err)
		os.Exit(1)
	}

	r, err := routing.New(webCfg)
	if err != nil {
		appLog.Error("HTTP 初始化失败", "err", err)
		os.Exit(1)
	}
	r.Use(web.RequestID())

	// 原始 echo：Read + SendMessage
	r.GET("/ws/echo", hub.Handler(echo))
	// 房间广播：路由参数/查询参数在升级后仍可从 *web.Context 读取
	r.GET("/ws/rooms/:room", hub.Handler(chatRoom(hub)))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 已升级的连接不受 http.Server.Shutdown 管理，停机时显式关闭
	go func() {
		<-ctx.Done()
		if err := hub.Close(); err != nil {
			appLog.Warn("关闭 WebSocket 连接失败", "err", err)
		}
	}()

	srv := web.NewServer(r, webCfg.Server)
	if err := srv.Run(ctx); err != nil {
		appLog.Error("服务退出", "err", err)
		os.Exit(1)
	}
	if err := hub.Close(); err != nil {
		appLog.Warn("关闭 WebSocket 连接失败", "err", err)
	}
}
