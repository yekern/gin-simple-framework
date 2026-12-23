// Command gsf 从框架内置模板生成新项目。
//
//	go install github.com/yekern/gin-simple-framework/cmd/gsf@latest
//	gsf new --module github.com/acme/myapp myapp
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/yekern/gin-simple-framework/console"
)

const defaultVersion = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app := console.New("gsf", appVersion(), nil)
	commands := append([]console.Command{&NewCommand{}}, makeCommands()...)
	if err := app.Register(commands...); err != nil {
		fmt.Fprintln(os.Stderr, "register command:", err)
		os.Exit(1)
	}
	os.Exit(app.Run(ctx, os.Args[1:]))
}

// appVersion 返回 CLI 版本：与写入 go.mod 的框架版本同源，本地开发构建回退 "dev"。
func appVersion() string {
	if v := frameworkVersion(); v != "" {
		return v
	}
	return defaultVersion
}

// frameworkVersion 取当前安装的框架模块版本；本地源码/脏工作区运行时返回空，交给 go mod tidy 解析。
func frameworkVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return normalizeVersion(info.Main.Version)
}

// normalizeVersion 过滤 build info 版本：空、(devel) 或含 +dirty 的本地构建不写 require。
func normalizeVersion(v string) string {
	if v == "" || v == "(devel)" || strings.Contains(v, "+dirty") {
		return ""
	}
	return v
}
