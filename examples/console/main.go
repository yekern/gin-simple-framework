// console 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 console 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/examples/console/commands"
	"github.com/yekern/gin-simple-framework/logging"
)

const version = "1.0.0"

func main() {
	env := config.NewEnv(".env")
	logCfg := logging.ConfigFromEnv(env)
	appCfg := config.AppFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		os.Exit(2)
	}

	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		os.Exit(1)
	}
	slog.SetDefault(logger)

	// 由 main 统一处理 SIGINT/SIGTERM：ctx 取消后命令尽快返回，Run 映射为退出码 130
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app := console.New(appCfg.Name, version, logger)
	// 显式注册：一个命令一个文件，commands.All() 里列出全部命令
	// 框架自带命令可按需追加：
	//   consolecommands.HTTPServe(srv)
	//   consolecommands.RouteList(engine)
	//   consolecommands.DBMigrate(dbMgr.Default())
	//   consolecommands.DBSeed(dbMgr.Default(), seeders.All()...)
	//   consolecommands.QueueWork(q, "high", "default")
	//   consolecommands.ScheduleRun(s)
	//   consolecommands.ScheduleWork(s)
	if err := app.Register(commands.All()...); err != nil {
		logger.Error("注册命令失败", "err", err)
		_ = closeLog()
		os.Exit(1)
	}

	// 内置帮助：app、app -h、app list、app help greet、app --version
	code := app.Run(ctx, os.Args[1:])
	_ = closeLog()
	os.Exit(code)
}
