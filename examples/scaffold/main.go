// 示例：项目脚手架命令 gsf（需求草案 docs/scaffold.md 的样板代码）。
//
//	go install github.com/yekern/gin-simple-framework/cmd/gsf@latest
//	gsf new --module github.com/acme/myapp myapp
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/yekern/gin-simple-framework/console"
)

const version = "dev"

type NewCommand struct {
	module string
	noTidy bool
}

func (c *NewCommand) Name() string { return "new" }

func (c *NewCommand) Description() string {
	return "从内置模板创建新项目：gsf new [--module path] [--no-tidy] <dir>"
}

func (c *NewCommand) Flags(fs *flag.FlagSet) {
	fs.StringVar(&c.module, "module", "", "新项目的 Go 模块路径（默认使用目录名）")
	fs.BoolVar(&c.noTidy, "no-tidy", false, "跳过 go mod tidy")
}

func (c *NewCommand) Run(ctx context.Context, cmd *console.Context) error {
	if cmd.NArg() != 1 {
		return console.Usagef("用法: gsf new [--module path] [--no-tidy] <dir>")
	}
	res, err := Generate(ctx, Options{
		Dir:              cmd.Arg(0),
		Module:           c.module,
		FrameworkVersion: frameworkVersion(),
		Tidy:             !c.noTidy,
	})
	if err != nil {
		return err
	}
	cmd.Linef("created %s (%d files)", res.Dir, len(res.Files))
	cmd.Linef("next: cd %s && go run ./cmd/app", res.Dir)
	return nil
}

// appVersion 取 build info 中的框架版本；本地源码/脏工作区构建回退 "dev"。
func appVersion() string {
	if v := frameworkVersion(); v != "" {
		return v
	}
	return version
}

// frameworkVersion 取当前安装的框架模块版本；本地源码/脏工作区运行时返回空，交给 go mod tidy 解析。
func frameworkVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	v := info.Main.Version
	if v == "" || v == "(devel)" || strings.Contains(v, "+dirty") {
		return ""
	}
	return v
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app := console.New("gsf", appVersion(), nil)
	if err := app.Register(&NewCommand{}); err != nil {
		fmt.Fprintln(os.Stderr, "register command:", err)
		os.Exit(1)
	}
	os.Exit(app.Run(ctx, os.Args[1:]))
}
