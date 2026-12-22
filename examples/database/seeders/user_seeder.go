// Package seeders 一个 seeder 一个文件：实现 database.Seeder 的 Name/Run 方法。
package seeders

import (
	"context"

	"gorm.io/gorm"

	"github.com/yekern/gin-simple-framework/examples/database/factories"
)

type UserSeeder struct{}

func (UserSeeder) Name() string { return "users" }

func (UserSeeder) Run(ctx context.Context, db *gorm.DB) error {
	_, err := factories.NewUserFactory().WithSeed(42).CreateMany(ctx, db, 20)
	return err
}
