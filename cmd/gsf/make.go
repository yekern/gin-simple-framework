package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/scaffold"
)

type makeCommand struct {
	kind        scaffold.MakeKind
	description string
	usage       string
}

func (c *makeCommand) Name() string        { return "make:" + string(c.kind) }
func (c *makeCommand) Description() string { return c.description }

func (c *makeCommand) Run(_ context.Context, cmd *console.Context) error {
	if cmd.NArg() != 1 {
		return console.Usagef("用法: %s", c.usage)
	}
	return runMake(c.kind, cmd.Arg(0), "", "", cmd)
}

type makeMigrationCommand struct {
	create string
	table  string
}

func (*makeMigrationCommand) Name() string        { return "make:migration" }
func (*makeMigrationCommand) Description() string { return "生成数据库迁移（migrations/）" }

func (c *makeMigrationCommand) Flags(fs *flag.FlagSet) {
	fs.StringVar(&c.create, "create", "", "要新建的表名")
	fs.StringVar(&c.table, "table", "", "要修改的表名")
}

func (c *makeMigrationCommand) Run(_ context.Context, cmd *console.Context) error {
	if cmd.NArg() != 1 {
		return console.Usagef("用法: gsf make:migration [--create table|--table table] <name>")
	}
	if c.create != "" && c.table != "" {
		return console.Usagef("--create 与 --table 不能同时使用")
	}
	return runMake(scaffold.MakeMigration, cmd.Arg(0), c.create, c.table, cmd)
}

func runMake(kind scaffold.MakeKind, name, create, table string, cmd *console.Context) error {
	root, err := findProjectRoot(".")
	if err != nil {
		return err
	}
	res, err := scaffold.Make(scaffold.MakeOptions{
		Dir:    root,
		Kind:   kind,
		Name:   name,
		Create: create,
		Table:  table,
	})
	if err != nil {
		return err
	}
	cmd.Linef("created %s", res.Path)
	if res.Next != "" {
		cmd.Linef("next: %s", res.Next)
	}
	return nil
}

func findProjectRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("找不到 go.mod；请在 gsf 项目目录内运行")
		}
		dir = parent
	}
}

func makeCommands() []console.Command {
	return []console.Command{
		&makeCommand{kind: scaffold.MakeModel, description: "生成模型（internal/model/）", usage: "gsf make:model <Name>"},
		&makeMigrationCommand{},
		&makeCommand{kind: scaffold.MakeRepo, description: "生成应用层数据访问（internal/repo/）", usage: "gsf make:repo <Name>"},
		&makeCommand{kind: scaffold.MakeService, description: "生成业务服务（internal/service/）", usage: "gsf make:service <Name>"},
		&makeCommand{kind: scaffold.MakeHandler, description: "生成 HTTP 处理器（internal/handler/）", usage: "gsf make:handler <Name>"},
		&makeCommand{kind: scaffold.MakeJob, description: "生成队列作业（jobs/）", usage: "gsf make:job <Name>"},
		&makeCommand{kind: scaffold.MakeTask, description: "生成定时任务（tasks/）", usage: "gsf make:task <Name>"},
		&makeCommand{kind: scaffold.MakeCommand, description: "生成 console 命令（commands/）", usage: "gsf make:command <name>"},
		&makeCommand{kind: scaffold.MakeFactory, description: "生成模型工厂（factories/）", usage: "gsf make:factory <Name>"},
		&makeCommand{kind: scaffold.MakeSeeder, description: "生成数据填充器（seeders/）", usage: "gsf make:seeder <Name>"},
		&makeCommand{kind: scaffold.MakeMiddleware, description: "生成业务中间件（internal/middleware/）", usage: "gsf make:middleware <Name>"},
	}
}
