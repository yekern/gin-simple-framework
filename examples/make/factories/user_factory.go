package factories

import (
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/examples/make/internal/model"
)

type UserFactory struct{}

func (UserFactory) Definition(f *database.Faker) model.User {
	return model.User{}
}

func NewUserFactory() *database.Factory[model.User] {
	return database.NewFactory(UserFactory{}.Definition)
}
