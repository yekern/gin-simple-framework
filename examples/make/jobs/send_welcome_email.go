package jobs

import (
	"context"

	"github.com/yekern/gin-simple-framework/logging"
)

type SendWelcomeEmail struct{}

func (SendWelcomeEmail) JobName() string { return "send_welcome_email" }

func (SendWelcomeEmail) Handle(ctx context.Context) error {
	logging.From(ctx).Info("send_welcome_email")
	return nil
}
