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

	"github.com/yekern/gin-simple-framework/examples/app/internal/application"
	"github.com/yekern/gin-simple-framework/examples/app/internal/routes"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 默认只启用核心（web/console/schedule），不连接外部服务。
	// 需要数据库/Redis/缓存/队列/文件系统时，按顺序把对应包加入 Packages：
	//   Packages: []application.Package{
	//       application.Database(), application.Redis(), application.Cache(), application.Queue(), application.Filesystem(),
	//   },
	os.Exit(application.Run(ctx, os.Args[1:], application.Options{
		Version: "0.1.0",
		Routes:  routes.Register,
	}))
}
