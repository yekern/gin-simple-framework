// schedule 用法示例：配置、Call/Exec 任务、异步/同步模式与一次 schedule:run 执行。
//
// 生产环境由系统 cron 每分钟调用一次（单二进制应用的 schedule:run 命令）：
//   - * * * * cd /path/to/app && ./app schedule:run >> /dev/null 2>&1
//
// 本示例直接调用 s.Run(ctx) 模拟一次 schedule:run。
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/schedule"
)

func main() {
	env := config.NewEnv(".env")
	schedCfg := schedule.ConfigFromEnv(env)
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

	ctx := context.Background()

	s, err := schedule.New(schedule.Config{
		Timezone:    schedCfg.Timezone,    // 全局 APP_TIMEZONE，默认 Asia/Shanghai（PRC 归一）
		Environment: schedCfg.Environment, // 全局 APP_ENV
		Timeout:     schedCfg.Timeout,     // SCHEDULE_TIMEOUT，默认 0 不限制
		WorkDir:     schedCfg.WorkDir,     // SCHEDULE_WORK_DIR，Exec 工作目录
		LockPrefix:  schedCfg.LockPrefix,  // SCHEDULE_LOCK_PREFIX，默认 schedule
		Logger:      logger,
		// Queue: q, // 使用 Job 任务时注入 *queue.Queue（见 docs/schedule.md）
		// Locker: schedule.NewRedisLocker(rdb), // 多实例部署必须注入共享 Locker（见 docs/schedule.md）
	})
	if err != nil {
		slog.Error("调度器初始化失败", "err", err)
		os.Exit(1)
	}

	// Go 函数任务：每天凌晨 3 点清理
	s.Call("prune-recent-users", func(ctx context.Context) error {
		// ctx 带 task 字段的 logger 与任务超时/取消
		logging.From(ctx).Info("清理过期数据")
		return nil
	}).DailyAt("03:00")

	// 工作日每 5 分钟同步账单，只在 08:00-17:00 之间运行，超时 2 分钟
	s.Call("sync-invoices", func(ctx context.Context) error {
		logging.From(ctx).Info("同步账单")
		return nil
	}).
		EveryFiveMinutes().
		Weekdays().
		Between("08:00", "17:00").
		Timeout(2 * time.Minute)

	// 外部程序任务（不经过 shell，参数原样传递）；默认异步，与其它到期任务并发执行
	s.Exec("echo", "scheduled task").
		EveryMinute().
		Async().
		Timeout(10 * time.Second).
		OnFailure(func(ctx context.Context, r schedule.Result) error {
			logging.From(ctx).Error("定时任务失败", "task", r.Task.Name, "err", r.Err)
			return nil
		})

	// 同步任务：在 Run 主协程内按注册顺序执行并等待完成，作为后续任务的屏障
	s.Call("sync-marker", func(ctx context.Context) error {
		logging.From(ctx).Info("同步任务执行")
		return nil
	}).EveryMinute().Sync()

	// 可以链式注册 Job 任务（需要 Config.Queue）：
	// s.Job(jobs.SendWeeklyDigest{}).EveryFiveMinutes().OnQueue("reports")

	// 启动前校验全部任务定义；有问题直接退出
	if err := s.Check(); err != nil {
		slog.Error("定时任务定义错误", "err", err)
		os.Exit(1)
	}

	// 生产由 schedule:run 每分钟调用一次；示例直接运行当前分钟到期的任务
	if err := s.Run(ctx); err != nil {
		slog.Error("定时任务执行失败", "err", err)
		os.Exit(1)
	}
}
