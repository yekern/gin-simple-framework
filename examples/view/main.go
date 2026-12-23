// view 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 view 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"embed"
	"html/template"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/view"
	"github.com/yekern/gin-simple-framework/web"
)

//go:embed templates
var templateFiles embed.FS

type HomePage struct {
	Title   string
	Message string
	Items   []string
}

func home(views *view.Engine) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		page := HomePage{
			Title:   "首页",
			Message: "欢迎使用 view 示例",
			Items:   []string{"a", "b"},
		}
		if err := views.Write(c, "home", page); err != nil {
			return nil, err
		}
		return nil, nil // HTML 已直接写出，不再进入 Success 封套
	}
}

func main() {
	env := config.NewEnv(".env")
	webCfg := web.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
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

	// 示例从 go:embed 加载模板；磁盘目录可改为 view.ConfigFromEnv(env)（VIEW_PATH）
	views, err := view.New(view.Config{
		FS:   templateFiles,
		Root: "templates",
		Funcs: template.FuncMap{
			"upper": strings.ToUpper,
		},
	})
	if err != nil {
		appLog.Error("模板初始化失败", "err", err)
		os.Exit(1)
	}

	r, err := routing.New(webCfg)
	if err != nil {
		appLog.Error("HTTP 初始化失败", "err", err)
		os.Exit(1)
	}
	r.GET("/", home(views))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := web.NewServer(r, webCfg.Server)
	if err := srv.Run(ctx); err != nil {
		appLog.Error("服务退出", "err", err)
		os.Exit(1)
	}
}
