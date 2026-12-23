package tasks

import (
	"context"

	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/schedule"
)

// RegisterSendDigest 注册定时任务 send_digest；在 cmd/app 的 registerSchedule 中调用。
func RegisterSendDigest(s *schedule.Schedule) {
	s.Call("send_digest", func(ctx context.Context) error {
		logging.From(ctx).Info("send_digest")
		return nil
	}).Daily()
}
