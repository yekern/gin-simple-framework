// logging 包的用法示例：console + 文件输出、组件 logger 与 context 传递。
package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/logging"
)

func main() {
	env := config.NewEnv(".env")
	logCfg := logging.ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		return
	}

	// console + 文件：默认 daily（app-YYYY-MM-DD.log 按日切割）；LOG_MODE=single 写单一文件
	// 初始化只在启动时做这一次；之后业务代码里不再设置日志输出
	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		return
	}
	defer closeLog()

	// 可选：其余直接用 slog.Info 的代码/第三方库也会写到同一个 logger
	slog.SetDefault(logger)

	// 下面的 With 只在「组件创建时」或「每个请求入口」做一次，不是每条日志都写
	httpLog := logger.With("component", "http")
	dbLog := logger.With("component", "gorm") // 实际由 database 包接收 logger 后内部 With 一次

	// 请求级字段在中间件里每个请求 With 一次并放进 context，后续用 From(ctx) 直接取
	ctx := logging.Into(context.Background(), httpLog.With("request_id", "req-123"))

	// 业务日志正常写即可
	httpLog.Info("服务启动", "addr", ":8080")
	logging.From(ctx).Warn("慢请求",
		"method", "GET",
		"path", "/api/v1/users",
		"latency", 350*time.Millisecond,
	)
	// 失败重试场景用 Warn 记录；需要 error 级别时改用 dbLog.Error(...)
	dbLog.Warn("查询失败",
		"sql", "SELECT * FROM users WHERE id = ?",
		"err", errors.New("connection refused"),
	)
}
