package factories

import (
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/examples/app/internal/model"
)

type UserFactory struct{}

func (UserFactory) Definition(f *database.Faker) model.User {
	return model.User{
		Name:         f.Name(),
		Email:        f.Email(),
		Mobile:       f.Mobile(),
		PasswordHash: "placeholder-hash", // 示例占位；需要可登录用户时可在这里调 auth.HashPassword
	}
}

func NewUserFactory() *database.Factory[model.User] {
	return database.NewFactory(UserFactory{}.Definition)
}
