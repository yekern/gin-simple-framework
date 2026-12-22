package seeders

import (
	"context"

	"github.com/yekern/gin-simple-framework/auth"
	"github.com/yekern/gin-simple-framework/examples/app/factories"
	"github.com/yekern/gin-simple-framework/examples/app/internal/model"
	"gorm.io/gorm"
)

type UserSeeder struct{}

func (UserSeeder) Name() string { return "users" }

func (UserSeeder) Run(ctx context.Context, db *gorm.DB) error {
	// 固定演示账号 demo@example.com / secret123,方便按文档走登录→/me 流程;已存在则不重复创建。
	hash, err := auth.HashPassword("secret123")
	if err != nil {
		return err
	}
	demo := factories.NewUserFactory().WithSeed(1).State(func(u model.User) model.User {
		u.Name = "Demo"
		u.Email = "demo@example.com"
		u.PasswordHash = hash
		return u
	}).Make()
	var existing int64
	if err := db.WithContext(ctx).Model(&model.User{}).Where("email = ?", demo.Email).Count(&existing).Error; err != nil {
		return err
	}
	if existing == 0 {
		if err := db.WithContext(ctx).Create(&demo).Error; err != nil {
			return err
		}
	}

	_, err = factories.NewUserFactory().WithSeed(42).CreateMany(ctx, db, 10)
	return err
}
