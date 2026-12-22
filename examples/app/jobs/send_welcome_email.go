package jobs

import (
	"context"

	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/queue"
)

type SendWelcomeEmail struct {
	UserID uint64 `json:"user_id"`
	Email  string `json:"email"`
}

func (SendWelcomeEmail) JobName() string { return "send_welcome_email" }

func (SendWelcomeEmail) JobOptions() queue.Options {
	return queue.Options{Queue: "default", Tries: 3}
}

func (j SendWelcomeEmail) Handle(ctx context.Context) error {
	logging.From(ctx).Info("发送欢迎邮件", "user_id", j.UserID, "email", j.Email)
	return nil
}
