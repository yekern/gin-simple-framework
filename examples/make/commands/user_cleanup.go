package commands

import (
	"context"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/logging"
)

type UserCleanup struct{}

func (c *UserCleanup) Name() string { return "user:cleanup" }

func (c *UserCleanup) Description() string { return "执行 user:cleanup" }

func (c *UserCleanup) Run(ctx context.Context, cmd *console.Context) error {
	logging.From(ctx).Info("user:cleanup")
	return nil
}
