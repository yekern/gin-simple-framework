package seeders

import (
	"context"

	"github.com/yekern/gin-simple-framework/examples/make/factories"
	"gorm.io/gorm"
)

type UserSeeder struct{}

func (UserSeeder) Name() string { return "users" }

func (UserSeeder) Run(ctx context.Context, db *gorm.DB) error {
	_, err := factories.NewUserFactory().CreateMany(ctx, db, 10)
	return err
}
