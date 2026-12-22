// console 用法示例：Application 注册命令、内置 help/list/--version 与自定义 greet 命令。
// 框架自带命令（serve/route:list/db:*/queue:work/schedule:*）按需注册，见下方注释。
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
	//   consolecommands.DBRollback(dbMgr.Default())
	//   consolecommands.DBMigrateStatus(dbMgr.Default())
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
