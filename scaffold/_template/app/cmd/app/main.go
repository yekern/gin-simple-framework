// 应用骨架示例：唯一入口（单二进制）。
//
//	./app                              启动 HTTP（等同 ./app serve）
//	./app serve                        启动 HTTP
//	./app queue:work --queue=high,default
//	./app schedule:run / schedule:work
//	./app db:migrate / db:migrate:rollback / db:migrate:status / db:seed [name]
//	./app user:count                   业务自定义命令
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/yekern/gin-simple-framework/app"
	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/examples/app/commands"
	"github.com/yekern/gin-simple-framework/examples/app/internal/routes"
	"github.com/yekern/gin-simple-framework/examples/app/jobs"
	"github.com/yekern/gin-simple-framework/examples/app/lang"
	_ "github.com/yekern/gin-simple-framework/examples/app/migrations" // init 注册迁移
	"github.com/yekern/gin-simple-framework/examples/app/seeders"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/schedule"
)

// version 由构建时 -ldflags "-X main.version=..." 注入；未注入时为默认值。
var version = "1.0.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// main 只填 Options；装配流程全部在框架 app 包。
	// Run 内部 defer 关闭资源后再返回，所以这里 os.Exit 不会跳过清理。
	os.Exit(app.Run(ctx, os.Args[1:], app.Options{
		Version:  version,
		Messages: lang.Messages(),
		// 核心模块始终装配；可选模块通过 Options.Modules 显式启用，启用后读取对应 env 配置。
		// 本示例启用 Database/Cache/Queue/Filesystem（SQLite + memory cache + database queue + local filesystem）；
		// 不需要的模块保持零值即可（不读取、不校验对应 env），如简单 API 只填 Routes。
		// 需要 Redis 缓存/队列时需要同时启用 Modules.Redis 并把驱动切到 redis。
		// 认证（JWT）不在框架装配里：需要时由业务在 routes.Register 中手动构造并注入。
		Modules: app.Modules{
			Database:   true,
			Cache:      true,
			Queue:      true,
			Filesystem: true,
		},
		Routes:      routes.Register,
		Jobs:        jobs.All(),
		Seeders:     seeders.All(),
		QueueEvents: registerQueueEvents,
		Schedule:    registerSchedule,
		Commands: func(a *app.App) []console.Command {
			if a.DB == nil {
				return nil // 未启用 Database 时没有依赖 DB 的业务命令
			}
			return commands.All(a.DB.Default())
		},
	}))
}

// registerQueueEvents 注册队列生命周期回调（可选）。
func registerQueueEvents(q *queue.Queue) *queue.Queue {
	return q.OnFailure(func(ctx context.Context, e queue.JobFailed) {
		logging.From(ctx).Warn("队列任务失败",
			"job", e.Job, "id", e.ID, "queue", e.Queue,
			"attempt", e.Attempt, "max_attempts", e.MaxAttempts, "err", e.Err)
	})
}

// registerSchedule 定义定时任务（可选）。
func registerSchedule(s *schedule.Schedule, _ *app.App) {
	s.Call("heartbeat", func(ctx context.Context) error {
		logging.From(ctx).Info("心跳")
		return nil
	}).EveryMinute()
}
