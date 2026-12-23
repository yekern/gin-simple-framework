package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
)

// usageError 表示用法错误：退出码 2，输出 error 和出错命令的 usage。
type usageError struct {
	msg string
	cmd *cobra.Command
}

func (e *usageError) Error() string { return e.msg }

// runError 表示运行错误：退出码 1，只输出 error，不打印 usage。
type runError struct {
	err error
}

func (e *runError) Error() string { return e.err.Error() }

func (e *runError) Unwrap() error { return e.err }

// wrapRun 把 RunE 返回的错误统一归为运行错误；nil 保持 nil。
func wrapRun(err error) error {
	if err == nil {
		return nil
	}
	var re *runError
	if errors.As(err, &re) {
		return err
	}
	return &runError{err: err}
}

// exactArgs 校验恰好一个位置参数；不满足时返回带中文提示的用法错误。
func exactArgs(usage string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != 1 {
			return &usageError{msg: "用法: " + usage, cmd: cmd}
		}
		return nil
	}
}

// execute 运行 root 命令并统一映射输出与退出码：帮助/版本 0，运行错误 1，用法错误 2。
func execute(ctx context.Context, root *cobra.Command, args []string) int {
	if args == nil {
		args = []string{}
	}
	root.SetArgs(args)
	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}
	var ue *usageError
	if errors.As(err, &ue) {
		return reportUsage(root.ErrOrStderr(), ue.cmd, cmd, err)
	}
	var re *runError
	if errors.As(err, &re) {
		fmt.Fprintf(root.ErrOrStderr(), "error: %s\n", err)
		return 1
	}
	// cobra 自身的解析/未知命令/flag 错误按用法错误处理。
	return reportUsage(root.ErrOrStderr(), nil, cmd, err)
}

func reportUsage(w io.Writer, target, fallback *cobra.Command, err error) int {
	if target == nil {
		target = fallback
	}
	fmt.Fprintf(w, "error: %s\n", err)
	if target != nil {
		fmt.Fprint(w, target.UsageString())
	}
	return 2
}
