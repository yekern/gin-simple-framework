package application

import (
	"context"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/console"
)

// Package 是自定义扩展包的装配接口。Options.Packages 按列表顺序执行：
// 先校验列表并调用每个包的 Configure（在内置模块配置读取之后、统一 env.Err() 之前），
// 再在内置模块（Database/Redis/Cache/Queue/Filesystem）装配完成之后按列表顺序执行 Init。
// 为内置 cache/queue/filesystem 注册自定义驱动时，必须在 init() 或 Configure(env) 中调用
// 对应 RegisterDriver；Init 执行时内置模块已装配，不能再影响驱动选择。
type Package interface {
	Name() string
	Configure(env *config.Env)
	Init(ctx context.Context, a *App) error
}

// CommandPackage 是可选接口：自定义扩展包通过它向 console 注册自己的命令。
type CommandPackage interface {
	Commands(a *App) []console.Command
}

// 注意：auth（JWT/用户）不在这里内置。没有用户概念的系统不需要引入；
// 需要认证时由业务在自己的 routes/服务里手动构造 auth.JWT[U]、Validate 并注入路由
// （示例见 examples/app/internal/routes/routes.go）。
