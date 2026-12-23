package handler

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/yekern/gin-simple-framework/auth"
	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/examples/app/internal/model"
	"github.com/yekern/gin-simple-framework/examples/app/jobs"
	"github.com/yekern/gin-simple-framework/filesystem"
	"github.com/yekern/gin-simple-framework/i18n"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/web"
	"gorm.io/gorm"
)

type Handler struct {
	db         *gorm.DB
	cache      *cache.Cache
	queue      *queue.Queue
	fs         *filesystem.Manager // 文件上传/下载等处理器使用；本示例未用到
	translator *i18n.Translator
}

func New(db *gorm.DB, cacheStore *cache.Cache, q *queue.Queue, fs *filesystem.Manager, tr *i18n.Translator) *Handler {
	return &Handler{db: db, cache: cacheStore, queue: q, fs: fs, translator: tr}
}

type CreateUserReq struct {
	Name     string `json:"name" binding:"required"`
	Email    string `json:"email" binding:"required,email"`
	Mobile   string `json:"mobile" binding:"required,mobile"`
	Password string `json:"password" binding:"required,min=8"`
}

type UserResp struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Mobile string `json:"mobile"`
}

func toUserResp(u model.User) UserResp {
	return UserResp{ID: u.ID, Name: u.Name, Email: u.Email, Mobile: u.Mobile}
}

func (h *Handler) CreateUser(c *web.Context) (any, error) {
	var req CreateUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		return nil, err
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}

	ctx := c.Request.Context()
	u := model.User{Name: req.Name, Email: req.Email, Mobile: req.Mobile, PasswordHash: hash}
	if err := h.db.WithContext(ctx).Create(&u).Error; err != nil {
		return nil, err
	}

	if _, err := h.queue.Dispatch(ctx, jobs.SendWelcomeEmail{UserID: u.ID, Email: u.Email}); err != nil {
		// 队列失败只记录，不把已创建的用户当成失败
		logging.From(ctx).Warn("派发欢迎邮件失败", "user_id", u.ID, "err", err)
	}

	return toUserResp(u), nil
}

func (h *Handler) GetUser(c *web.Context) (any, error) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		return nil, web.NewBizError(40000, "无效的用户 ID")
	}

	ctx := c.Request.Context()
	u, err := cache.Remember(ctx, h.cache, fmt.Sprintf("user:%d", id), time.Minute,
		func(ctx context.Context) (model.User, error) {
			var u model.User
			err := h.db.WithContext(ctx).First(&u, id).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				msg := h.translator.TranslateContext(ctx, "user.not_found", nil)
				return model.User{}, web.NewBizError(40400, msg)
			}
			return u, err
		})
	if err != nil {
		return nil, err
	}
	return toUserResp(u), nil
}

func (h *Handler) Me(c *web.Context) (any, error) {
	u := auth.User[model.User](c)
	if u == nil {
		return nil, web.NewBizError(40100, "未登录")
	}
	return toUserResp(*u), nil
}
