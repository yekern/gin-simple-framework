package main

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yekern/gin-simple-framework/scaffold"
)

type makeSpec struct {
	kind        scaffold.MakeKind
	description string
}

// newMakeCommand 实现 `gsf make <kind> <Name>` 父命令与生成器子命令。
func newMakeCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "make",
		Short: "按项目约定生成单个文件",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return &usageError{msg: fmt.Sprintf("未知生成类型 %q", args[0]), cmd: cmd}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	for _, spec := range makeSpecs() {
		cmd.AddCommand(newMakeKindCommand(spec.kind, spec.description))
	}
	cmd.AddCommand(newMakeMigrationCommand())
	return cmd
}

func makeSpecs() []makeSpec {
	return []makeSpec{
		{scaffold.MakeModel, "生成模型（internal/model/）"},
		{scaffold.MakeRepo, "生成应用层数据访问（internal/repo/）"},
		{scaffold.MakeService, "生成业务服务（internal/service/）"},
		{scaffold.MakeHandler, "生成 HTTP 处理器（internal/handler/）"},
		{scaffold.MakeJob, "生成队列作业（jobs/）"},
		{scaffold.MakeTask, "生成定时任务（tasks/）"},
		{scaffold.MakeCommand, "生成 console 命令（commands/）"},
		{scaffold.MakeFactory, "生成模型工厂（factories/）"},
		{scaffold.MakeSeeder, "生成数据填充器（seeders/）"},
		{scaffold.MakeMiddleware, "生成业务中间件（internal/middleware/）"},
	}
}

func newMakeKindCommand(kind scaffold.MakeKind, description string) *cobra.Command {
	arg := "<Name>"
	if kind == scaffold.MakeCommand {
		arg = "<name>"
	}
	use := fmt.Sprintf("%s %s", kind, arg)
	return &cobra.Command{
		Use:   use,
		Short: description,
		Args:  exactArgs("gsf make " + use),
		RunE: func(cmd *cobra.Command, args []string) error {
			return wrapRun(runMake(cmd, kind, args[0], "", ""))
		},
	}
}

func runMake(cmd *cobra.Command, kind scaffold.MakeKind, name, create, table string) error {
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
	fmt.Fprintf(cmd.OutOrStdout(), "created %s\n", res.Path)
	if res.Next != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "next: %s\n", res.Next)
	}
	return nil
}
