package admin

import (
	"errors"
	"strconv"

	service "github.com/yekern/gin-simple-framework/examples/make/internal/service/admin"
	"github.com/yekern/gin-simple-framework/web"
	"gorm.io/gorm"
)

// RoleHandler 处理 roles 的 HTTP 请求；依赖通过构造注入。
type RoleHandler struct {
	svc *service.RoleService
}

func NewRoleHandler(svc *service.RoleService) *RoleHandler {
	return &RoleHandler{svc: svc}
}

// Get 处理 GET /roles/:id。
func (h *RoleHandler) Get(c *web.Context) (any, error) {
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
