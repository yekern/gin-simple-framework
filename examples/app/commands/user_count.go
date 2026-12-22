package commands

import (
	"context"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/examples/app/internal/model"
	"gorm.io/gorm"
)

type UserCount struct {
	DB *gorm.DB
}

func (c *UserCount) Name() string { return "user:count" }

func (c *UserCount) Description() string { return "输出用户表记录数" }

func (c *UserCount) Run(ctx context.Context, cmd *console.Context) error {
	var n int64
	if err := c.DB.WithContext(ctx).Model(&model.User{}).Count(&n).Error; err != nil {
		return err
	}
	cmd.Linef("users: %d", n)
	return nil
}
