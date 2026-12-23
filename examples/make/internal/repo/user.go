package repo

import (
	"context"

	"github.com/yekern/gin-simple-framework/examples/make/internal/model"
	"gorm.io/gorm"
)

// UserRepo 是 users 的应用层数据访问；复杂查询直接使用 *gorm.DB。
type UserRepo struct {
	db *gorm.DB
}

func NewUserRepo(db *gorm.DB) *UserRepo {
	return &UserRepo{db: db}
}

func (r *UserRepo) Get(ctx context.Context, id uint64) (model.User, error) {
	var m model.User
	err := r.db.WithContext(ctx).First(&m, id).Error
	return m, err
}
