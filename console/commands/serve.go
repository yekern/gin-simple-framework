package commands

import (
	"context"
	"errors"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/web"
)

type serveCommand struct {
	srv *web.Server
}

// HTTPServe returns the serve command that runs srv.Run(ctx).
func HTTPServe(srv *web.Server) console.Command {
	return &serveCommand{srv: srv}
}

func (c *serveCommand) Name() string { return "serve" }

func (c *serveCommand) Description() string { return "启动 HTTP 服务" }

func (c *serveCommand) Run(ctx context.Context, _ *console.Context) error {
	if c.srv == nil {
		return errors.New("serve: nil server")
	}
	return c.srv.Run(ctx)
}
