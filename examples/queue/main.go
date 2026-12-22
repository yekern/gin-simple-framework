// queue 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 queue 包还没实现，这个文件暂时不能编译；看的是写法风格。
//
// 本示例使用 QUEUE_DRIVER=redis，main 只负责构造并注入 Redis 连接管理器，
// 不判断驱动类型（驱动由 queue.Open 按 QUEUE_DRIVER 从注册表解析）。
// 使用 database 驱动时，把 redis.Open 换成 database.Open，传给 Dependencies.DB 即可（见 docs/queue.md）。
//
// 生产环境通常拆成两个进程：
//   - 生产者：go run ./examples/queue
//   - worker：go run ./examples/queue -worker
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/examples/queue/jobs"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/redis"
)

func main() {
	worker := flag.Bool("worker", false, "运行 worker 而不是派发示例作业")
	flag.Parse()

	env := config.NewEnv(".env")
	queueCfg := queue.ConfigFromEnv(env)
	redisCfg := redis.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 显式注入依赖：queue 包不负责创建/关闭连接
	redisMgr, err := redis.Open(ctx, redisCfg, logger)
	if err != nil {
		appLog.Error("Redis 连接失败", "err", err)
		os.Exit(1)
	}
	defer redisMgr.Close()

	// Open 按 QUEUE_DRIVER 查驱动注册表（内置 redis/database 或自定义 RegisterDriver），并登记作业类型
	q, err := queue.Open(queueCfg, queue.Dependencies{
		Env:    env,
		Redis:  redisMgr,
		Logger: logger,
	}, jobs.All()...)
	if err != nil {
		appLog.Error("队列初始化失败", "err", err)
		os.Exit(1)
	}

	// 生命周期回调（返回新的 Queue 副本；要在创建 Worker 之前设置）
	q = q.
		OnSuccess(func(ctx context.Context, e queue.JobSucceeded) {
			logging.From(ctx).Info("任务成功", "job", e.Job, "id", e.ID, "duration", e.Duration)
		}).
		OnFailure(func(ctx context.Context, e queue.JobFailed) {
			logging.From(ctx).Warn("任务失败", "job", e.Job, "id", e.ID, "attempt", e.Attempt, "err", e.Err)
		}).
		OnRetry(func(ctx context.Context, e queue.JobRetrying) {
			logging.From(ctx).Warn("任务重试", "job", e.Job, "id", e.ID, "attempt", e.Attempt, "delay", e.Delay)
		}).
		OnDeadLetter(func(ctx context.Context, e queue.JobDeadLettered) {
			logging.From(ctx).Error("任务进入死信", "job", e.Job, "id", e.ID, "dlq", e.DLQ, "err", e.Err)
		})

	if *worker {
		appLog.Info("worker 启动", "queues", []string{"high", "default"})
		// 队列按顺序取：high 优先，再 default；不传参数用 QUEUE_NAME
		// WithOptions 只覆盖当前 worker：重试次数/单次超时/重试间隔/轮询间隔；
		// 优先级 WorkerOptions > 作业 JobOptions() > 全局 QUEUE_* 配置。
		w, err := q.Worker("high", "default").WithOptions(queue.WorkerOptions{
			MaxAttempts: 5,               // 覆盖作业/全局的尝试次数
			Timeout:     2 * time.Minute, // 覆盖作业/全局的单次超时
		})
		if err != nil {
			appLog.Error("worker 配置错误", "err", err)
			os.Exit(1)
		}
		if err := w.Run(ctx); err != nil {
			appLog.Error("worker 退出", "err", err)
			os.Exit(1)
		}
		return
	}

	// 派发到默认队列；返回 job ID
	id, err := q.Dispatch(ctx, jobs.SendWelcomeEmail{
		UserID: 1001,
		Email:  "tom@example.com",
	})
	if err != nil {
		appLog.Error("派发失败", "err", err)
		os.Exit(1)
	}
	appLog.Info("已派发", "id", id, "queue", queueCfg.Queue)

	// OnQueue / Delay 返回 Queue 的副本，不改原来的 q；可链式组合
	id, err = q.OnQueue("high").Delay(10*time.Second).Dispatch(ctx, jobs.SendWelcomeEmail{
		UserID: 1002,
		Email:  "jerry@example.com",
	})
	if err != nil {
		appLog.Error("延迟派发失败", "err", err)
		os.Exit(1)
	}
	appLog.Info("已延迟派发", "id", id, "queue", "high")
}
