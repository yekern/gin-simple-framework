package handler

import (
	"errors"
	"strconv"

	"github.com/yekern/gin-simple-framework/examples/make/internal/service"
	"github.com/yekern/gin-simple-framework/web"
	"gorm.io/gorm"
)

// UserHandler 处理 users 的 HTTP 请求；依赖通过构造注入。
type UserHandler struct {
	svc *service.UserService
}

func NewUserHandler(svc *service.UserService) *UserHandler {
	return &UserHandler{svc: svc}
}

// Get 处理 GET /users/:id。
func (h *UserHandler) Get(c *web.Context) (any, error) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		return nil, web.NewBizError(40000, "无效的 ID")
	}
	item, err := h.svc.Get(c.Request.Context(), id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, web.NewBizError(40400, "记录不存在")
	}
	if err != nil {
		return nil, err
	}
	return item, nil
}
