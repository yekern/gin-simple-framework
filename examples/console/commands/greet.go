package commands

import (
	"context"
	"flag"
	"strings"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/logging"
)

// Greet 示例命令：一个命令一个文件。
type Greet struct {
	times int
	upper bool
}

func (c *Greet) Name() string { return "greet" }

func (c *Greet) Description() string {
	return "打印问候语：greet [--times N] [--upper] [name]"
}

// Flags 可选：用标准库 flag 定义本命令的 flag，值绑定到命令字段。
func (c *Greet) Flags(fs *flag.FlagSet) {
	fs.IntVar(&c.times, "times", 1, "重复次数")
	fs.BoolVar(&c.upper, "upper", false, "转成大写")
}

func (c *Greet) Run(ctx context.Context, cmd *console.Context) error {
	name := cmd.Arg(0)
	if name == "" {
		name = "world"
	}
	if cmd.NArg() > 1 {
		return console.Usagef("最多接收一个名字参数")
	}
	if c.times <= 0 {
		return console.Usagef("--times 必须大于 0")
	}

	msg := "Hello, " + name + "!"
	if c.upper {
		msg = strings.ToUpper(msg)
	}
	for range c.times {
		cmd.Line(msg)
	}

	logging.From(ctx).Info("greet", "name", name, "times", c.times)
	return nil
}
