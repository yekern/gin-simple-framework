package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
)

const buildUsage = "gsf build [--package path] [-o path] [--version string]"

type buildOptions struct {
	pkg     string
	output  string
	version string
}

// goBuildSpec 描述一次 go build 调用的输入。
type goBuildSpec struct {
	Root    string
	Package string
	Output  string
	Version string
	Target  buildTarget
}

// goBuild 执行真实的 go build；单元测试可替换。
var goBuild = func(ctx context.Context, spec goBuildSpec, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, "go", "build",
		"-ldflags", "-X main.version="+spec.Version,
		"-o", spec.Output,
		spec.Package,
	)
	cmd.Dir = spec.Root
	cmd.Env = goBuildEnv(spec.Target)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

// goBuildEnv 固定 CGO_ENABLED=0 并设置目标平台变量。
func goBuildEnv(target buildTarget) []string {
	return append(os.Environ(), "CGO_ENABLED=0", "GOOS="+target.OS, "GOARCH="+target.Arch)
}

// newBuildCommand 实现 `gsf build [--package path] [-o path] [--version string]`。
func newBuildCommand() *cobra.Command {
	opts := &buildOptions{}
	cmd := &cobra.Command{
		Use:   "build [--package path] [-o path] [--version string]",
		Short: "编译应用（纯 Go，支持版本注入）",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return &usageError{msg: "用法: " + buildUsage, cmd: cmd}
			}
			return nil
		},
		PreRunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("version") && !validBuildVersion(opts.version) {
				return &usageError{msg: "版本号不能为空或包含空白/换行", cmd: cmd}
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return wrapRun(runBuild(cmd, opts))
		},
	}
	cmd.Flags().StringVar(&opts.pkg, "package", "./cmd/app", "要编译的 main 包路径（相对项目根）")
	cmd.Flags().StringVarP(&opts.output, "output", "o", "", "输出路径（仅单目标；相对项目根解析）")
	cmd.Flags().StringVar(&opts.version, "version", "", "注入应用版本（默认取 git describe，失败回退 dev）")
	return cmd
}

func runBuild(cmd *cobra.Command, opts *buildOptions) error {
	root, err := findProjectRoot(".")
	if err != nil {
		return err
	}
	name, err := projectBinaryName(root)
	if err != nil {
		return err
	}
	target := hostBuildTarget()
	version := selectBuildVersion(cmd.Context(), root, opts.version, cmd.Flags().Changed("version"))
	out, err := resolveBuildOutput(root, name, opts.output)
	if err != nil {
		return err
	}
	display := displayBuildPath(root, out)
	stdout := cmd.OutOrStdout()
	stderr := cmd.ErrOrStderr()
	fmt.Fprintf(stdout, "build %s: %s\n", target, formatBuildCommand(opts.pkg, display, version))
	if err := goBuild(cmd.Context(), goBuildSpec{
		Root:    root,
		Package: opts.pkg,
		Output:  out,
		Version: version,
		Target:  target,
	}, stdout, stderr); err != nil {
		return fmt.Errorf("构建 %s 失败: %w", target, err)
	}
	fmt.Fprintf(stdout, "built %s\n", display)
	return nil
}

func formatBuildCommand(pkg, output, version string) string {
	args := []string{
		"go", "build",
		"-ldflags", "-X main.version=" + version,
		"-o", output,
		pkg,
	}
	for i, arg := range args {
		args[i] = shellQuoteArg(arg)
	}
	return strings.Join(args, " ")
}

func shellQuoteArg(arg string) string {
	if arg != "" && !strings.ContainsFunc(arg, unicode.IsSpace) {
		return arg
	}
	replacer := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + replacer.Replace(arg) + `"`
}

// displayBuildPath 位于项目根内时显示相对路径，否则显示绝对路径；统一用 `/` 分隔。
func displayBuildPath(root, target string) string {
	rel, err := filepath.Rel(root, target)
	if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(target)
}
