// 新项目入口：单二进制，子命令决定角色。
//
//	./app                  启动 HTTP（等同 ./app serve）
//	./app serve            启动 HTTP
//	./app route:list       列出路由
//	./app schedule:run     执行当前分钟到期任务
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/yekern/gin-simple-framework/app"
	"github.com/yekern/gin-simple-framework/examples/app/internal/routes"
)

// version 由构建时 -ldflags "-X main.version=..." 注入；未注入时为默认值。
var version = "0.1.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 内置模块按配置自动装配：未配置 DB_*/QUEUE_* 时只装配核心 + 默认 memory cache/local filesystem；
	// 需要数据库/Redis/队列时配置对应 DB_*/QUEUE_*/REDIS_* 环境变量即可。
	os.Exit(app.Run(ctx, os.Args[1:], app.Options{
		Version: version,
		Routes:  routes.Register,
	}))
}
