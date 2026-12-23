package main

import (
	"context"
	"flag"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/scaffold"
)

// NewCommand 实现 `gsf new [--module path] [--no-tidy] <dir>`。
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
	res, err := scaffold.Generate(ctx, scaffold.Options{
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
