// Package factories 一个模型一个工厂文件：定义工厂类型 + Definition 方法。
package factories

import (
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/examples/database/models"
)

type UserFactory struct{}

// Definition 只描述默认字段；Faker 由 database.Factory 传进来。
func (UserFactory) Definition(f *database.Faker) models.User {
	return models.User{
		Name:  f.Name(),
		Email: f.Email(),
		Phone: f.Mobile(),
	}
}

// NewUserFactory 每次返回一个新工厂（独立 Faker）；测试/可复现数据用 WithSeed。
func NewUserFactory() *database.Factory[models.User] {
	return database.NewFactory(UserFactory{}.Definition)
}
