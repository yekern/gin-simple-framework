// Package app 是应用唯一的装配点：Options 列出注册项和自定义扩展 Packages，
// New 读取配置、按配置自动装配内置模块，Run 按子命令决定进程角色。
//
// 核心（config/logging/i18n/validation/web/console/schedule）不依赖任何外部服务；
// Database/Redis/Queue 由对应配置前缀是否存在决定是否装配，Cache/Filesystem 始终装配默认
// memory/local；Options.Packages 仅用于自定义扩展。
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/yekern/gin-simple-framework/apidoc"
	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/console"
	consolecommands "github.com/yekern/gin-simple-framework/console/commands"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/filesystem"
	"github.com/yekern/gin-simple-framework/i18n"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/redis"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/schedule"
	"github.com/yekern/gin-simple-framework/validation"
	"github.com/yekern/gin-simple-framework/web"
)

// Options 是应用的装配清单。main 只填这张表，不写装配流程。
type Options struct {
	Version string
	// Env 为空时从 ".env" 和进程环境读取；测试可注入自己的 Env。
	Env *config.Env
	// Packages 是自定义扩展包：Configure 在内置模块配置读取之后、统一 env.Err() 之前执行，
	// Init 在内置模块装配完成之后按列表顺序执行。内置模块不再通过 Packages 开关启用。
	Packages []Package

	// Messages 是 i18n 消息表：locale -> key -> 文本，如 {"zh-CN": lang.ZHCN, "en": lang.EN}。
	Messages map[string]map[string]string
	// Validation 在默认 validator 创建后调用，用于注册自定义规则或消息。
	Validation func(v *validation.Validator) error

	// Routes 注册 HTTP 路由与中间件；只有已启用模块在 App 上非 nil。
	// 返回 error 时应用启动失败（例如业务自行构造的 auth guard 校验失败）。
	Routes func(r *routing.Engine, a *App) error
	// Schedule 定义定时任务（由 schedule:run / schedule:work 执行）。
	Schedule func(s *schedule.Schedule, a *App)
	// QueueEvents 链式注册队列回调（需要配置 Queue：任意 QUEUE_* 键）。
	QueueEvents func(q *queue.Queue) *queue.Queue
	// Jobs 是队列作业类型列表（jobs.All()，需要配置 Queue）。
	Jobs []any
	// Seeders 是填充器列表（seeders.All()，需要配置 Database：任意 DB_* 键）。
	Seeders []database.Seeder
	// APIDoc 定制 OpenAPI 文档信息与安全方案（Title/Version/Description/BaseURL/SecuritySchemes）。
	// 仅在配置任意 API_DOCS_* 键时生效；nil 使用 apidoc 默认值（Title "API"、Version "dev"）。
	APIDoc *apidoc.Options
	// Commands 返回业务自定义命令（依赖从 App 取）。
	Commands func(a *App) []console.Command
	// Configure 在所有组件和命令装配完成后调用，用于最后的校验或调整。
	Configure func(a *App) error
}

// App 是装配完成的应用。Cache 与 Filesystem 始终非 nil；DB/Redis/Queue 仅在对应配置存在时非 nil。
type App struct {
	Env        *config.Env
	Config     config.App
	Logger     *slog.Logger
	Translator *i18n.Translator
	Validator  *validation.Validator

	DB         *database.Manager   // 配置了任意 DB_* 键时非 nil
	Redis      *redis.Manager      // 配置了任意 REDIS_* 键，或 cache/queue 选择 redis 驱动时非 nil
	Cache      *cache.Cache        // 始终装配（默认 memory）
	Queue      *queue.Queue        // 配置了任意 QUEUE_* 键时非 nil
	Filesystem *filesystem.Manager // 始终装配（默认 local）
	Schedule   *schedule.Schedule  // 核心模块，始终可用
	APIDoc     *apidoc.Config      // 配置了任意 API_DOCS_* 键时非 nil（已挂载文档端点并注册 docs:generate）

	Engine  *routing.Engine
	Server  *web.Server
	Console *console.Application

	// 内部：按初始化顺序登记的关闭函数。
	closers []func() error
}

// builtinConfigs 保存按配置读取的内置模块配置及启用判定。
type builtinConfigs struct {
	dbConfigured      bool
	db                database.Config
	redisNeeded       bool
	redis             redis.Config
	cache             cache.Config
	queueConfigured   bool
	queue             queue.Config
	filesystem        filesystem.Config
	apiDocsConfigured bool
	apiDocs           apidoc.Config
}

// readBuiltinConfigs 读取内置模块配置。未配置的 DB/Queue 不读取也不校验；
// Cache/Filesystem 始终读取。Redis 在出现 REDIS_* 键，或 cache/queue 选择 redis 驱动时需要。
func readBuiltinConfigs(env *config.Env) builtinConfigs {
	cfg := builtinConfigs{
		dbConfigured:    env.HasPrefix("DB_"),
		queueConfigured: env.HasPrefix("QUEUE_"),
		cache:           cache.ConfigFromEnv(env),
		filesystem:      filesystem.ConfigFromEnv(env),
	}
	cfg.apiDocsConfigured = env.HasPrefix("API_DOCS_")
	if cfg.apiDocsConfigured {
		cfg.apiDocs = apidoc.ConfigFromEnv(env)
	}
	if cfg.dbConfigured {
		cfg.db = database.ConfigFromEnv(env)
	}
	if cfg.queueConfigured {
		cfg.queue = queue.ConfigFromEnv(env)
	}
	cfg.redisNeeded = env.HasPrefix("REDIS_") ||
		cfg.cache.Driver == "redis" ||
		(cfg.queueConfigured && cfg.queue.Driver == "redis")
	if cfg.redisNeeded {
		cfg.redis = redis.ConfigFromEnv(env)
	}
	return cfg
}

// New 装配应用。核心组件始终初始化；内置模块按配置自动装配：
// 任意 DB_* 键装配 Database，任意 REDIS_* 键或 cache/queue 选择 redis 驱动时装配 Redis，
// 任意 QUEUE_* 键装配 Queue，任意 API_DOCS_* 键装配 API 文档（挂载端点并注册 docs:generate）；
// Cache 与 Filesystem 始终装配。Options.Packages 仅用于自定义扩展：
// Configure 先于统一 env.Err()，Init 在内置模块之后按列表顺序执行。
func New(ctx context.Context, opts Options) (*App, error) {
	env := opts.Env
	if env == nil {
		env = config.NewEnv(".env")
	}

	// 1. 核心配置 + 内置模块配置（按配置存在性决定是否读取），再执行自定义扩展 Configure，
	// 统一汇总一次 env.Err()
	appCfg := config.AppFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	webCfg := web.ConfigFromEnv(env)
	corsCfg := web.CORSConfigFromEnv(env)
	schedCfg := schedule.ConfigFromEnv(env)
	builtins := readBuiltinConfigs(env)
	docsOpts := apidoc.Options{}
	if opts.APIDoc != nil {
		docsOpts = *opts.APIDoc
	}

	seen := make(map[string]bool, len(opts.Packages))
	for _, m := range opts.Packages {
		if m == nil {
			return nil, errors.New("Packages 包含 nil")
		}
		name := m.Name()
		if name == "" {
			return nil, errors.New("Packages 包含无名模块")
		}
		if seen[name] {
			return nil, fmt.Errorf("Packages 中模块 %q 重复", name)
		}
		seen[name] = true
	}
	for _, m := range opts.Packages {
		m.Configure(env)
	}
	if err := env.Err(); err != nil {
		return nil, fmt.Errorf("配置错误: %w", err)
	}

	// 2. 日志：只初始化一次，所有组件共用
	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		return nil, fmt.Errorf("日志初始化失败: %w", err)
	}
	webCfg.Logger = logger
	webCfg.Server.Logger = logger

	a := &App{
		Env:     env,
		Config:  appCfg,
		Logger:  logger,
		closers: []func() error{closeLog},
	}
	fail := func(err error) (*App, error) {
		_ = errors.Join(closeAll(a.closers)...)
		a.closers = nil
		return nil, err
	}

	// 3. i18n + validation（routing.New 安装到 gin binding.Validator）
	tr, err := i18n.New(appCfg.Locale, appCfg.FallbackLocale)
	if err != nil {
		return fail(fmt.Errorf("i18n 初始化失败: %w", err))
	}
	for locale, messages := range opts.Messages {
		if err := tr.AddMap(locale, messages); err != nil {
			return fail(fmt.Errorf("i18n 消息 %s 注册失败: %w", locale, err))
		}
	}
	v, err := validation.New(
		validation.WithTranslator(tr),
		validation.WithDefaultLocale(appCfg.Locale),
	)
	if err != nil {
		return fail(fmt.Errorf("validation 初始化失败: %w", err))
	}
	if opts.Validation != nil {
		if err := opts.Validation(v); err != nil {
			return fail(fmt.Errorf("validation 扩展失败: %w", err))
		}
	}
	webCfg.Validator = v
	a.Translator, a.Validator = tr, v

	// 4. 注册项依赖按配置判定：Seeders 需要 DB 已配置，Jobs/QueueEvents 需要 Queue 已配置
	if len(opts.Seeders) > 0 && !builtins.dbConfigured {
		return fail(errors.New("Options.Seeders 需要配置 Database（任意 DB_* 环境变量）"))
	}
	if (len(opts.Jobs) > 0 || opts.QueueEvents != nil) && !builtins.queueConfigured {
		return fail(errors.New("Options.Jobs / QueueEvents 需要配置 Queue（任意 QUEUE_* 环境变量）"))
	}
	if opts.APIDoc != nil && !builtins.apiDocsConfigured {
		return fail(errors.New("Options.APIDoc 需要配置 API 文档（任意 API_DOCS_* 环境变量）"))
	}

	// 5. 按固定顺序装配内置模块：Database → Redis → Cache → Queue → Filesystem，
	// 失败路径逆序关闭已打开资源
	if builtins.dbConfigured {
		mgr, err := database.Open(ctx, builtins.db, logger)
		if err != nil {
			return fail(fmt.Errorf("数据库初始化失败: %w", err))
		}
		a.DB = mgr
		a.OnClose(mgr.Close)
	}
	if builtins.redisNeeded {
		mgr, err := redis.Open(ctx, builtins.redis, logger)
		if err != nil {
			return fail(fmt.Errorf("Redis 初始化失败: %w", err))
		}
		a.Redis = mgr
		a.OnClose(mgr.Close)
	}
	cacheStore, err := cache.Open(builtins.cache, cache.Dependencies{
		Env:    env,
		Redis:  a.Redis,
		DB:     a.DB,
		Logger: logger,
	})
	if err != nil {
		return fail(fmt.Errorf("缓存初始化失败: %w", err))
	}
	a.Cache = cacheStore
	if builtins.queueConfigured {
		q, err := queue.Open(builtins.queue, queue.Dependencies{
			Env:    env,
			Redis:  a.Redis,
			DB:     a.DB,
			Logger: logger,
		}, opts.Jobs...)
		if err != nil {
			return fail(fmt.Errorf("队列初始化失败: %w", err))
		}
		if opts.QueueEvents != nil {
			q = opts.QueueEvents(q)
		}
		a.Queue = q
	}
	fs, err := filesystem.Open(ctx, builtins.filesystem, env, logger)
	if err != nil {
		return fail(fmt.Errorf("文件系统初始化失败: %w", err))
	}
	a.Filesystem = fs
	a.OnClose(fs.Close)

	// 6. 自定义扩展包 Init：此时内置模块已装配，可访问 a.DB/a.Cache 等
	for _, m := range opts.Packages {
		if err := m.Init(ctx, a); err != nil {
			return fail(fmt.Errorf("模块 %s 初始化失败: %w", m.Name(), err))
		}
	}

	// 7. 定时任务：不依赖外部服务；有 Redis 才装 Locker，有 Queue 才能派发 Job
	var locker schedule.Locker
	if a.Redis != nil {
		locker = schedule.NewRedisLocker(a.Redis.Default())
	}
	s, err := schedule.New(schedule.Config{
		Timezone:    appCfg.Timezone,
		Environment: appCfg.Env,
		Timeout:     schedCfg.Timeout,
		WorkDir:     schedCfg.WorkDir,
		LockPrefix:  schedCfg.LockPrefix,
		Locker:      locker,
		Queue:       a.Queue,
		Logger:      logger,
	})
	if err != nil {
		return fail(fmt.Errorf("定时任务初始化失败: %w", err))
	}
	a.Schedule = s
	if opts.Schedule != nil {
		opts.Schedule(s, a)
	}
	if err := s.Check(); err != nil {
		return fail(fmt.Errorf("定时任务定义错误: %w", err))
	}

	// 8. Web：引擎 + 全局中间件 + 路由（不依赖外部服务）
	r, err := routing.New(webCfg)
	if err != nil {
		return fail(fmt.Errorf("web 初始化失败: %w", err))
	}
	corsMW, err := web.CORS(corsCfg)
	if err != nil {
		return fail(fmt.Errorf("CORS 配置错误: %w", err))
	}
	r.Use(
		web.RequestID(),
		web.AccessLog(logger),
		corsMW,
		web.Locale(tr),
	)
	a.Engine = r
	a.Server = web.NewServer(r, webCfg.Server)
	if opts.Routes != nil {
		if err := opts.Routes(r, a); err != nil {
			return fail(fmt.Errorf("路由注册失败: %w", err))
		}
	}
	if builtins.apiDocsConfigured {
		docsCfg := builtins.apiDocs
		docsCfg.Logger = logger
		if err := apidoc.Mount(r, docsCfg, docsOpts); err != nil {
			return fail(fmt.Errorf("API 文档初始化失败: %w", err))
		}
		a.APIDoc = &docsCfg
	}

	// 9. Console：核心命令 + 条件内置命令 + 自定义 CommandPackage 命令 + 业务命令
	c := console.New(appCfg.Name, opts.Version, logger)
	cmds := []console.Command{
		consolecommands.HTTPServe(a.Server),
		consolecommands.RouteList(a.Engine),
		consolecommands.ScheduleRun(s),
		consolecommands.ScheduleWork(s),
	}
	if a.DB != nil {
		db := a.DB.Default()
		cmds = append(cmds,
			consolecommands.DBMigrate(db),
			consolecommands.DBRollback(db),
			consolecommands.DBMigrateStatus(db),
			consolecommands.DBSeed(db, opts.Seeders...),
		)
	}
	if a.Queue != nil {
		cmds = append(cmds, consolecommands.QueueWork(a.Queue))
	}
	if builtins.apiDocsConfigured {
		cmds = append(cmds, apidoc.Command(a.Engine, docsOpts))
	}
	for _, m := range opts.Packages {
		if cm, ok := m.(CommandPackage); ok {
			cmds = append(cmds, cm.Commands(a)...)
		}
	}
	if opts.Commands != nil {
		cmds = append(cmds, opts.Commands(a)...)
	}
	if err := c.Register(cmds...); err != nil {
		return fail(fmt.Errorf("注册命令失败: %w", err))
	}
	a.Console = c

	if opts.Configure != nil {
		if err := opts.Configure(a); err != nil {
			return fail(fmt.Errorf("应用配置错误: %w", err))
		}
	}
	return a, nil
}

// Run 装配并执行一个子命令；args 为空时默认执行 serve。资源在返回前关闭。
func Run(ctx context.Context, args []string, opts Options) int {
	app, err := New(ctx, opts)
	if err != nil {
		slog.Error("应用初始化失败", "err", err)
		return 1
	}
	slog.SetDefault(app.Logger) // 只在真正运行时修改默认 logger；测试调用 New 不污染全局
	defer func() {
		if err := app.Close(); err != nil {
			app.Logger.Error("关闭资源失败", "err", err)
		}
	}()

	if len(args) == 0 {
		args = []string{"serve"}
	}
	return app.Console.Run(ctx, args)
}

// OnClose 登记一个关闭函数；App.Close 与 New 失败路径按登记逆序调用。
// 模块在 Init 里打开资源后立即登记，不要依赖 Package 实例字段保存资源。
func (a *App) OnClose(fn func() error) {
	if fn != nil {
		a.closers = append(a.closers, fn)
	}
}

// Close 逆序关闭已启用模块和日志；幂等。
func (a *App) Close() error {
	errs := closeAll(a.closers)
	a.closers = nil
	return errors.Join(errs...)
}

// closeAll 逆序关闭已登记的资源。
func closeAll(closers []func() error) []error {
	errs := make([]error, 0, len(closers))
	for i := len(closers) - 1; i >= 0; i-- {
		errs = append(errs, closers[i]())
	}
	return errs
}
