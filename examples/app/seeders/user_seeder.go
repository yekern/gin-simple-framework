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

// Run is idempotent: the fixed demo account and the deterministic factory users
// are inserted only when their email is not present yet, so repeated runs keep
// the first seed's rows unchanged.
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
	users := append([]model.User{demo}, factories.NewUserFactory().WithSeed(42).MakeMany(10)...)

	// Check existence DB-side per email so the column's collation (for example
	// MySQL's case-insensitive default) matches the unique-index semantics.
	seen := make(map[string]struct{}, len(users))
	missing := make([]model.User, 0, len(users))
	for _, user := range users {
		if _, ok := seen[user.Email]; ok {
			continue
		}
		seen[user.Email] = struct{}{}
		var existing int64
		if err := db.WithContext(ctx).Model(&model.User{}).Where("email = ?", user.Email).Count(&existing).Error; err != nil {
			return err
		}
		if existing == 0 {
			missing = append(missing, user)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return db.WithContext(ctx).Create(&missing).Error
}
