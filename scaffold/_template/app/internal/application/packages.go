package application

import (
	"context"

	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/console"
	consolecommands "github.com/yekern/gin-simple-framework/console/commands"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/filesystem"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/redis"
)

// Package 是可按需启用的外部子系统装配包。Options.Packages 按列表顺序执行：
// 先校验列表并调用每个包的 Configure 读取配置（错误汇总到 env.Err），
// 再按列表顺序 Init。依赖别的包的包要排在依赖之后（例如 Cache 用到 Redis 时排在 Redis 后面）。
type Package interface {
	Name() string
	Configure(env *config.Env)
	Init(ctx context.Context, a *App) error
}

// CommandPackage 是可选接口：装配包通过它向 console 注册自己的内置命令。
type CommandPackage interface {
	Commands(a *App) []console.Command
}

// Database 返回数据库模块（MySQL/PostgreSQL/SQLite）。
func Database() Package { return &databasePackage{} }

type databasePackage struct {
	cfg database.Config
}

func (m *databasePackage) Name() string              { return "database" }
func (m *databasePackage) Configure(env *config.Env) { m.cfg = database.ConfigFromEnv(env) }
func (m *databasePackage) Init(ctx context.Context, a *App) error {
	mgr, err := database.Open(ctx, m.cfg, a.Logger)
	if err != nil {
		return err
	}
	a.DB = mgr
	a.OnClose(mgr.Close) // 用闭包捕获本次 mgr，不把状态写回 m
	return nil
}
func (m *databasePackage) Commands(a *App) []console.Command {
	db := a.DB.Default()
	return []console.Command{
		consolecommands.DBMigrate(db),
		consolecommands.DBRollback(db),
		consolecommands.DBMigrateStatus(db),
		consolecommands.DBSeed(db, a.seeders...),
	}
}

// Redis 返回 Redis 模块。
func Redis() Package { return &redisPackage{} }

type redisPackage struct {
	cfg redis.Config
}

func (m *redisPackage) Name() string              { return "redis" }
func (m *redisPackage) Configure(env *config.Env) { m.cfg = redis.ConfigFromEnv(env) }
func (m *redisPackage) Init(ctx context.Context, a *App) error {
	mgr, err := redis.Open(ctx, m.cfg, a.Logger)
	if err != nil {
		return err
	}
	a.Redis = mgr
	a.OnClose(mgr.Close)
	return nil
}

// Cache 返回缓存模块（memory/redis/file/database 或其他已注册驱动）。
// 使用 redis 驱动时需把 Redis 模块排在它前面，使用 database 驱动时需把 Database 模块排在它前面。
func Cache() Package { return &cachePackage{} }

type cachePackage struct {
	cfg cache.Config
}

func (m *cachePackage) Name() string              { return "cache" }
func (m *cachePackage) Configure(env *config.Env) { m.cfg = cache.ConfigFromEnv(env) }
func (m *cachePackage) Init(ctx context.Context, a *App) error {
	store, err := cache.Open(m.cfg, cache.Dependencies{
		Env:    a.Env,
		Redis:  a.Redis,
		DB:     a.DB,
		Logger: a.Logger,
	})
	if err != nil {
		return err
	}
	a.Cache = store
	return nil
}

// Queue 返回队列模块。redis 驱动需要 Redis 模块在前，database 驱动需要 Database 模块在前。
func Queue() Package { return &queuePackage{} }

type queuePackage struct {
	cfg queue.Config
}

func (m *queuePackage) Name() string              { return "queue" }
func (m *queuePackage) Configure(env *config.Env) { m.cfg = queue.ConfigFromEnv(env) }
func (m *queuePackage) Init(ctx context.Context, a *App) error {
	q, err := queue.Open(m.cfg, queue.Dependencies{
		Env:    a.Env,
		Redis:  a.Redis,
		DB:     a.DB,
		Logger: a.Logger,
	}, a.jobs...)
	if err != nil {
		return err
	}
	if a.queueEvents != nil {
		q = a.queueEvents(q)
	}
	a.Queue = q
	return nil
}
func (m *queuePackage) Commands(a *App) []console.Command {
	return []console.Command{consolecommands.QueueWork(a.Queue)}
}

// Filesystem 返回文件系统模块（local/s3 或其他已注册驱动）。
func Filesystem() Package { return &filesystemPackage{} }

type filesystemPackage struct {
	cfg filesystem.Config
}

func (m *filesystemPackage) Name() string              { return "filesystem" }
func (m *filesystemPackage) Configure(env *config.Env) { m.cfg = filesystem.ConfigFromEnv(env) }
func (m *filesystemPackage) Init(ctx context.Context, a *App) error {
	fs, err := filesystem.Open(ctx, m.cfg, a.Env, a.Logger)
	if err != nil {
		return err
	}
	a.Filesystem = fs
	a.OnClose(fs.Close)
	return nil
}

// 注意：auth（JWT/用户）不在这里内置。没有用户概念的系统不需要引入；
// 需要认证时由业务在自己的 routes/服务里手动构造 auth.JWT[U]、Validate 并注入路由
// （示例见 examples/app/internal/routes/routes.go）。
