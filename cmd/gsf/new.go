package main

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yekern/gin-simple-framework/scaffold"
)

type newOptions struct {
	module string
	noTidy bool
}

// newNewCommand 实现 `gsf new [--module path] [--no-tidy] <dir>`。
func newNewCommand() *cobra.Command {
	opts := &newOptions{}
	cmd := &cobra.Command{
		Use:   "new [--module path] [--no-tidy] <dir>",
		Short: "从内置模板创建新项目",
		Args:  exactArgs("gsf new [--module path] [--no-tidy] <dir>"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return wrapRun(runNew(cmd, args[0], opts))
		},
	}
	cmd.Flags().StringVar(&opts.module, "module", "", "新项目的 Go 模块路径（默认使用目录名）")
	cmd.Flags().BoolVar(&opts.noTidy, "no-tidy", false, "跳过 go mod tidy")
	return cmd
}

func runNew(cmd *cobra.Command, dir string, opts *newOptions) error {
	res, err := scaffold.Generate(cmd.Context(), scaffold.Options{
		Dir:              dir,
		Module:           opts.module,
		FrameworkVersion: frameworkVersion(),
		Tidy:             !opts.noTidy,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "created %s (%d files)\n", res.Dir, len(res.Files))
	fmt.Fprintf(cmd.OutOrStdout(), "next: cd %s && go run ./cmd/app\n", res.Dir)
	return nil
}
