package commands

import (
	"context"
	"errors"
	"flag"
	"strings"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/routing"
)

type routeListCommand struct {
	engine *routing.Engine
	path   string
	name   string
	method string
}

// RouteList returns the route:list command for the given engine.
func RouteList(r *routing.Engine) console.Command {
	return &routeListCommand{engine: r}
}

func (c *routeListCommand) Name() string { return "route:list" }

func (c *routeListCommand) Description() string { return "列出全部路由" }

func (c *routeListCommand) Flags(fs *flag.FlagSet) {
	fs.StringVar(&c.path, "path", "", "按路径子串过滤")
	fs.StringVar(&c.name, "name", "", "按名称子串过滤")
	fs.StringVar(&c.method, "method", "", "按请求方法精确匹配（大小写不敏感）")
}

func (c *routeListCommand) Run(_ context.Context, cmd *console.Context) error {
	if c.engine == nil {
		return errors.New("route:list: nil engine")
	}
	if err := c.engine.Build(); err != nil {
		return err
	}

	methodFilter := strings.ToUpper(strings.TrimSpace(c.method))
	var rows [][]string
	for _, route := range c.engine.Routes() {
		if c.path != "" && !strings.Contains(route.Path, c.path) {
			continue
		}
		if c.name != "" && !strings.Contains(route.Name, c.name) {
			continue
		}
		methods := route.Methods
		if len(methods) == 0 {
			methods = []string{"*"}
		}
		if methodFilter != "" {
			matched := false
			for _, method := range methods {
				if strings.ToUpper(method) == methodFilter {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		name := route.Name
		if name == "" {
			name = "-"
		}
		middleware := "-"
		if len(route.Middleware) > 0 {
			middleware = strings.Join(route.Middleware, ",")
		}
		rows = append(rows, []string{
			strings.Join(methods, ","),
			route.Path,
			name,
			middleware,
		})
	}
	cmd.Table([]string{"METHOD", "PATH", "NAME", "MIDDLEWARE"}, rows)
	return nil
}
