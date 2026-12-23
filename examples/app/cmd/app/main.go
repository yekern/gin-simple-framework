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

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/examples/app/commands"
	"github.com/yekern/gin-simple-framework/examples/app/internal/application"
	"github.com/yekern/gin-simple-framework/examples/app/internal/routes"
	"github.com/yekern/gin-simple-framework/examples/app/jobs"
	"github.com/yekern/gin-simple-framework/examples/app/lang"
	_ "github.com/yekern/gin-simple-framework/examples/app/migrations" // init 注册迁移
	"github.com/yekern/gin-simple-framework/examples/app/seeders"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/schedule"
)

const version = "1.0.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// main 只填 Options；装配流程全部在 internal/application。
	// Run 内部 defer 关闭资源后再返回，所以这里 os.Exit 不会跳过清理。
	os.Exit(application.Run(ctx, os.Args[1:], application.Options{
		Version:  version,
		Messages: lang.Messages(),
		// 内置模块按配置自动装配：DB_* 键存在时装配 Database，QUEUE_* 键存在时装配 Queue，
		// Cache（默认 memory）与 Filesystem（默认 local）始终装配；简单 API 不配置这些键即可。
		// 默认使用 SQLite + memory cache + database queue，不需要 Redis；
		// 需要 Redis 缓存/队列/调度锁时配置 REDIS_* 或把 CACHE_DRIVER/QUEUE_DRIVER 切到 redis。
		// 认证（JWT）不在框架装配里：需要时由业务在 routes.Register 中手动构造并注入。
		Routes:      routes.Register,
		Jobs:        jobs.All(),
		Seeders:     seeders.All(),
		QueueEvents: registerQueueEvents,
		Schedule:    registerSchedule,
		Commands: func(a *application.App) []console.Command {
			if a.DB == nil {
				return nil // 未配置 DB_* 时没有依赖 DB 的业务命令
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
func registerSchedule(s *schedule.Schedule, _ *application.App) {
	s.Call("heartbeat", func(ctx context.Context) error {
		logging.From(ctx).Info("心跳")
		return nil
	}).EveryMinute()
}
