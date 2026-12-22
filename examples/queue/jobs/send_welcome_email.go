// Package jobs 存放示例作业；每个作业一个文件，All() 列出可被 worker 反序列化的作业零值。
package jobs

import (
	"context"
	"time"

	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/queue"
)

type SendWelcomeEmail struct {
	UserID uint64 `json:"user_id"`
	Email  string `json:"email"`
}

// JobName 可选：给作业一个稳定名字；不写时默认用结构体类型名。
func (SendWelcomeEmail) JobName() string { return "send_welcome_email" }

// JobOptions 可选：该作业自己的队列、重试次数、单次超时、重试间隔。
func (SendWelcomeEmail) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "default",
		Tries:   3,
		Timeout: 30 * time.Second,
		Backoff: 10 * time.Second,
	}
}

func (j SendWelcomeEmail) Handle(ctx context.Context) error {
	// worker 会把带 job/id/queue/attempt 字段的 logger 放进 ctx
	logging.From(ctx).Info("发送欢迎邮件", "user_id", j.UserID, "email", j.Email)
	return nil
}
