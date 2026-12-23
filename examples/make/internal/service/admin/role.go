package admin

import (
	"context"

	model "github.com/yekern/gin-simple-framework/examples/make/internal/model/admin"
	repo "github.com/yekern/gin-simple-framework/examples/make/internal/repo/admin"
)

// RoleService 放跨 handler/command 复用的业务逻辑。
type RoleService struct {
	repo *repo.RoleRepo
}

func NewRoleService(r *repo.RoleRepo) *RoleService {
	return &RoleService{repo: r}
}

func (s *RoleService) Get(ctx context.Context, id uint64) (model.Role, error) {
	return s.repo.Get(ctx, id)
}
