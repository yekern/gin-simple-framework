package service

import (
	"context"

	"github.com/yekern/gin-simple-framework/examples/make/internal/model"
	"github.com/yekern/gin-simple-framework/examples/make/internal/repo"
)

// UserService 放跨 handler/command 复用的业务逻辑。
type UserService struct {
	repo *repo.UserRepo
}

func NewUserService(r *repo.UserRepo) *UserService {
	return &UserService{repo: r}
}

func (s *UserService) Get(ctx context.Context, id uint64) (model.User, error) {
	return s.repo.Get(ctx, id)
}
