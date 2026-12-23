package admin

import (
	"context"

	model "github.com/yekern/gin-simple-framework/examples/make/internal/model/admin"
	"gorm.io/gorm"
)

// RoleRepo 是 roles 的应用层数据访问；复杂查询直接使用 *gorm.DB。
type RoleRepo struct {
	db *gorm.DB
}

func NewRoleRepo(db *gorm.DB) *RoleRepo {
	return &RoleRepo{db: db}
}

func (r *RoleRepo) Get(ctx context.Context, id uint64) (model.Role, error) {
	var m model.Role
	err := r.db.WithContext(ctx).First(&m, id).Error
	return m, err
}
