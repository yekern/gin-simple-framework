// Package application 是应用唯一的装配点：Options 列出注册项和要启用的 Packages，
// New 读取配置、按 Packages 列表初始化外部子系统，Run 按子命令决定进程角色。
//
// 核心（config/logging/i18n/validation/web/console/schedule）不依赖任何外部服务；
// Packages 为空时只启动核心，不读取也不连接 DB/Redis 等外部依赖。
package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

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
	// Packages 按列表顺序初始化的外部子系统；为空 = 只启动核心，不需要任何外部服务。
	// 推荐顺序：Database(), Redis(), Cache(), Queue(), Filesystem()；auth 不作为 Package 内置。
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
	// QueueEvents 链式注册队列回调（需要启用 Queue）。
	QueueEvents func(q *queue.Queue) *queue.Queue
	// Jobs 是队列作业类型列表（jobs.All()，需要启用 Queue）。
	Jobs []any
	// Seeders 是填充器列表（seeders.All()，需要启用 Database）。
	Seeders []database.Seeder
	// Commands 返回业务自定义命令（依赖从 App 取）。
	Commands func(a *App) []console.Command
	// Configure 在所有组件和命令装配完成后调用，用于最后的校验或调整。
	Configure func(a *App) error
}

// App 是装配完成的应用。只有已启用的模块字段非 nil。
type App struct {
	Env        *config.Env
	Config     config.App
	Logger     *slog.Logger
	Translator *i18n.Translator
	Validator  *validation.Validator

	DB         *database.Manager   // Database 模块
	Redis      *redis.Manager      // Redis 模块
	Cache      *cache.Cache        // Cache 模块
	Queue      *queue.Queue        // Queue 模块
	Filesystem *filesystem.Manager // Filesystem 模块
	Schedule   *schedule.Schedule  // 核心模块，始终可用

	Engine  *routing.Engine
	Server  *web.Server
	Console *console.Application

	// 内部：供 Package 读取的注册项，以及按初始化顺序登记的关闭函数。
	jobs        []any
	seeders     []database.Seeder
	queueEvents func(*queue.Queue) *queue.Queue
	closers     []func() error
}

// New 装配应用。核心组件始终初始化；外部子系统由 opts.Packages 按列表顺序初始化，
// 未启用的模块不读配置、不连接、不注册内置命令。
func New(ctx context.Context, opts Options) (*App, error) {
	env := opts.Env
	if env == nil {
		env = config.NewEnv(".env")
	}

	// 1. 核心配置 + 各启用模块的配置，一次汇总 env.Err()
	appCfg := config.AppFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	webCfg := web.ConfigFromEnv(env)
	corsCfg := web.CORSConfigFromEnv(env)
	schedCfg := schedule.ConfigFromEnv(env)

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
	if len(opts.Seeders) > 0 && !seen["database"] {
		return nil, errors.New("Options.Seeders 需要启用 Database() package")
	}
	if (len(opts.Jobs) > 0 || opts.QueueEvents != nil) && !seen["queue"] {
		return nil, errors.New("Options.Jobs / QueueEvents 需要启用 Queue() package")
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

	a := &App{
		Env:         env,
		Config:      appCfg,
		Logger:      logger,
		jobs:        opts.Jobs,
		seeders:     opts.Seeders,
		queueEvents: opts.QueueEvents,
		closers:     []func() error{closeLog},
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

	// 4. 按列表顺序初始化外部模块；模块自己读取已 Configure 的配置并挂到 App，
	// 打开的资源通过 a.OnClose 登记关闭（不把运行期状态保存在 Package 实例上）。
	for _, m := range opts.Packages {
		if err := m.Init(ctx, a); err != nil {
			return fail(fmt.Errorf("模块 %s 初始化失败: %w", m.Name(), err))
		}
	}

	// 5. 定时任务：不依赖外部服务；有 Redis 才装 Locker，有 Queue 才能派发 Job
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

	// 6. Web：引擎 + 全局中间件 + 路由（不依赖外部服务）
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

	// 7. Console：核心命令 + 各模块通过 CommandPackage 提供的命令 + 业务命令
	c := console.New(appCfg.Name, opts.Version, logger)
	cmds := []console.Command{
		consolecommands.HTTPServe(a.Server),
		consolecommands.RouteList(a.Engine),
		consolecommands.ScheduleRun(s),
		consolecommands.ScheduleWork(s),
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
