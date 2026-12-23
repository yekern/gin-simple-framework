package main

import (
	"github.com/spf13/cobra"
	"github.com/yekern/gin-simple-framework/scaffold"
)

type migrationOptions struct {
	create string
	table  string
}

// newMakeMigrationCommand 实现 `gsf make migration [--create table|--table table] <name>`。
func newMakeMigrationCommand() *cobra.Command {
	opts := &migrationOptions{}
	cmd := &cobra.Command{
		Use:   "migration [--create table|--table table] <name>",
		Short: "生成数据库迁移（migrations/）",
		Args:  exactArgs("gsf make migration [--create table|--table table] <name>"),
		PreRunE: func(cmd *cobra.Command, args []string) error {
			if opts.create != "" && opts.table != "" {
				return &usageError{msg: "--create 与 --table 不能同时使用", cmd: cmd}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return wrapRun(runMake(cmd, scaffold.MakeMigration, args[0], opts.create, opts.table))
		},
	}
	cmd.Flags().StringVar(&opts.create, "create", "", "要新建的表名")
	cmd.Flags().StringVar(&opts.table, "table", "", "要修改的表名")
	return cmd
}
