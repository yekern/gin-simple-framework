// policy 包用法示例：资源级权限判定、Before 全局钩子与路由授权中间件。
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"

	"github.com/yekern/gin-simple-framework/auth"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/policy"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

// User 是登录用户；管理员不是单独类型，由 Role=="admin" 触发 Gate 的 Before 钩子。
type User struct {
	ID           uint64
	Email        string
	Role         string
	PasswordHash string
}

func (u User) AuthIdentifier() string { return strconv.FormatUint(u.ID, 10) }
func (u User) AuthPassword() string   { return u.PasswordHash }

// Post 是被授权资源。策略按 policy.Policy[User, *Post] 注册，
// 因此 nil *Post 可以表示“创建”这类没有实例的动作。
type Post struct {
	ID        uint64 `json:"id"`
	Title     string `json:"title"`
	AuthorID  uint64 `json:"author_id"`
	Published bool   `json:"published"`
}

// postPolicy 是 Post 的资源策略：公开文章访客可读，草稿仅作者可读；
// 更新/删除仅作者（管理员由 Before 钩子直接放行）。
type postPolicy struct{}

var _ policy.Policy[User, *Post] = postPolicy{}

func (postPolicy) Allow(_ context.Context, user *User, action string, post *Post) bool {
	switch action {
	case "view":
		if post == nil {
			return false
		}
		if post.Published {
			return true
		}
		return user != nil && user.ID == post.AuthorID
	case "create":
		return user != nil
	case "update", "delete":
		return post != nil && user != nil && user.ID == post.AuthorID
	default:
		return false
	}
}

// adminBypass 是 Gate 的全局 Before 钩子：管理员跳过资源策略直接放行。
func adminBypass(_ context.Context, user *User) (allowed, decided bool) {
	if user != nil && user.Role == "admin" {
		return true, true
	}
	return false, false
}

// userStore 是示例用的内存 Provider；真实项目用 auth.GORMProvider[User]{DB: db}。
type userStore struct {
	byID    map[string]*User
	byLogin map[string]*User
}

func newUserStore() (*userStore, error) {
	hash, err := auth.HashPassword("secret")
	if err != nil {
		return nil, err
	}
	users := []*User{
		{ID: 1, Email: "alice@example.com", Role: "user", PasswordHash: hash},
		{ID: 2, Email: "bob@example.com", Role: "user", PasswordHash: hash},
		{ID: 3, Email: "admin@example.com", Role: "admin", PasswordHash: hash},
	}
	s := &userStore{
		byID:    make(map[string]*User, len(users)),
		byLogin: make(map[string]*User, len(users)),
	}
	for _, u := range users {
		s.byID[u.AuthIdentifier()] = u
		s.byLogin[u.Email] = u
	}
	return s, nil
}

func (s *userStore) Find(_ context.Context, id string) (*User, error) {
	if u, ok := s.byID[id]; ok {
		return u, nil
	}
	return nil, auth.ErrUserNotFound
}

func (s *userStore) FindByLogin(_ context.Context, login string) (*User, error) {
	if u, ok := s.byLogin[login]; ok {
		return u, nil
	}
	return nil, auth.ErrUserNotFound
}

// postStore 是示例用的内存文章存储；Find/Update 返回副本避免调用方与存储共享可变指针。
type postStore struct {
	mu   sync.RWMutex
	seq  uint64
	byID map[uint64]*Post
}

func newPostStore() *postStore {
	return &postStore{
		seq: 2,
		byID: map[uint64]*Post{
			1: {ID: 1, Title: "公开文章", AuthorID: 1, Published: true},
			2: {ID: 2, Title: "Alice 的草稿", AuthorID: 1, Published: false},
		},
	}
}

func (s *postStore) Find(_ context.Context, id uint64) (*Post, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.byID[id]
	if !ok {
		return nil, web.NewBizError(40400, "文章不存在")
	}
	cp := *p
	return &cp, nil
}

func (s *postStore) Create(_ context.Context, authorID uint64, title string) *Post {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	p := &Post{ID: s.seq, Title: title, AuthorID: authorID}
	s.byID[p.ID] = p
	cp := *p
	return &cp
}

func (s *postStore) Update(_ context.Context, id uint64, title string) (*Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byID[id]
	if !ok {
		return nil, web.NewBizError(40400, "文章不存在")
	}
	p.Title = title
	cp := *p
	return &cp, nil
}

func (s *postStore) Delete(_ context.Context, id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byID[id]; !ok {
		return web.NewBizError(40400, "文章不存在")
	}
	delete(s.byID, id)
	return nil
}

const postContextKey = "policy.example.post"

// loadPost 由 Require 中间件调用：按路径参数加载资源并把实例放进上下文供 Handler 复用。
func loadPost(posts *postStore) policy.ResourceFunc {
	return func(c *web.Context) (any, error) {
		id, err := strconv.ParseUint(c.Param("id"), 10, 64)
		if err != nil {
			return nil, web.NewBizError(40400, "文章不存在")
		}
		post, err := posts.Find(c.Request.Context(), id)
		if err != nil {
			return nil, err
		}
		c.Set(postContextKey, post)
		return post, nil
	}
}

func postFromContext(c *web.Context) *Post {
	value, _ := c.Get(postContextKey)
	post, _ := value.(*Post)
	return post
}

type loginReq struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

type loginResp struct {
	Token  string `json:"token"`
	UserID uint64 `json:"user_id"`
}

type postReq struct {
	Title string `json:"title" binding:"required"`
}

func loginHandler(users *userStore, guard auth.JWT[User]) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		var req loginReq
		if err := c.ShouldBindJSON(&req); err != nil {
			return nil, err
		}
		u, err := users.FindByLogin(c.Request.Context(), req.Email)
		if err != nil || auth.CheckPassword(u, req.Password) != nil {
			return nil, web.NewBizError(40100, "邮箱或密码错误")
		}
		token, err := guard.Issue(c.Request.Context(), u)
		if err != nil {
			return nil, err
		}
		return loginResp{Token: token, UserID: u.ID}, nil
	}
}

// showPostHandler 是公开路由：有合法 token 时取当前用户，否则按访客交给 Policy 判断。
func showPostHandler(posts *postStore, guard auth.JWT[User], gate *policy.Gate[User]) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		id, err := strconv.ParseUint(c.Param("id"), 10, 64)
		if err != nil {
			return nil, web.NewBizError(40400, "文章不存在")
		}
		post, err := posts.Find(c.Request.Context(), id)
		if err != nil {
			return nil, err
		}
		user, _ := guard.Authenticate(c) // 未登录或 token 无效时 user 为 nil
		if err := gate.Authorize(c.Request.Context(), user, "view", post); err != nil {
			if errors.Is(err, policy.ErrDenied) || errors.Is(err, policy.ErrNoPolicy) {
				return nil, web.NewBizError(policy.CodeForbidden, "无权查看该文章")
			}
			return nil, err
		}
		return post, nil
	}
}

func createPostHandler(posts *postStore) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		var req postReq
		if err := c.ShouldBindJSON(&req); err != nil {
			return nil, err
		}
		user := auth.User[User](c)
		if user == nil {
			return nil, web.NewBizError(auth.CodeUnauthenticated, "未登录或登录已过期")
		}
		return posts.Create(c.Request.Context(), user.ID, req.Title), nil
	}
}

func updatePostHandler(posts *postStore) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		var req postReq
		if err := c.ShouldBindJSON(&req); err != nil {
			return nil, err
		}
		post := postFromContext(c)
		if post == nil {
			return nil, web.NewBizError(40400, "文章不存在")
		}
		return posts.Update(c.Request.Context(), post.ID, req.Title)
	}
}

func deletePostHandler(posts *postStore) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		post := postFromContext(c)
		if post == nil {
			return nil, web.NewBizError(40400, "文章不存在")
		}
		if err := posts.Delete(c.Request.Context(), post.ID); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	}
}

func main() {
	env := config.NewEnv(".env")
	webCfg := web.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	jwtCfg := auth.JWTConfigFromEnv(env, "user")
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		os.Exit(1)
	}

	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		os.Exit(1)
	}
	defer closeLog()
	slog.SetDefault(logger)
	appLog := logger.With("component", "app")

	users, err := newUserStore()
	if err != nil {
		appLog.Error("初始化用户失败", "err", err)
		os.Exit(1)
	}
	posts := newPostStore()

	userGuard := auth.JWT[User]{
		Name:     "user",
		Secret:   jwtCfg.Secret,
		Issuer:   jwtCfg.Issuer,
		TTL:      jwtCfg.TTL,
		Provider: users,
	}
	if err := userGuard.Validate(); err != nil {
		appLog.Error("user guard 配置错误", "err", err)
		os.Exit(1)
	}

	// 资源级权限：Gate 显式构造、策略显式注册（无全局单例、无反射扫描）
	gate := policy.New[User]()
	if err := policy.Register(gate, postPolicy{}); err != nil {
		appLog.Error("策略注册失败", "err", err)
		os.Exit(1)
	}
	if err := policy.Before(gate, adminBypass); err != nil {
		appLog.Error("Before 钩子注册失败", "err", err)
		os.Exit(1)
	}

	r, err := routing.New(webCfg)
	if err != nil {
		appLog.Error("HTTP 初始化失败", "err", err)
		os.Exit(1)
	}

	api := r.Group("/api")
	api.POST("/login", loginHandler(users, userGuard))
	// 公开读取：Handler 内用 Gate.Authorize 区分访客/作者/管理员并保留细粒度错误文案
	api.GET("/posts/:id", showPostHandler(posts, userGuard, gate))

	// 登录后路由：先认证（auth 中间件），再按动作授权（policy.Require* 中间件）
	protected := api.Group("/posts", web.WrapMiddleware(userGuard.Middleware()))
	protected.POST("", createPostHandler(posts)).
		Middleware(web.WrapMiddleware(policy.RequireType[*Post](gate, "create")))
	protected.PUT("/:id", updatePostHandler(posts)).
		Middleware(web.WrapMiddleware(policy.Require[User](gate, "update", loadPost(posts))))
	protected.DELETE("/:id", deletePostHandler(posts)).
		Middleware(web.WrapMiddleware(policy.Require[User](gate, "delete", loadPost(posts))))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := web.NewServer(r, webCfg.Server)
	if err := srv.Run(ctx); err != nil {
		appLog.Error("服务退出", "err", err)
		os.Exit(1)
	}
}
