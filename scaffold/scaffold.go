// Package scaffold 从内嵌的完整版/最小版应用模板生成新的 gin-simple-framework 项目。
//
// 默认使用完整版模板；Mini 为 true 时使用最小版模板。生成时重写 Go 模块路径与应用名，
// 并写入 go.mod；目标目录必须不存在或为空。
package scaffold

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	templateRootApp  = "_template/app"
	templateRootMini = "_template/mini"
	templateModule   = "github.com/yekern/gin-simple-framework/examples/app"
	frameworkModule  = "github.com/yekern/gin-simple-framework"
	goVersion        = "1.27.3"
	defaultAppName   = "my-app"
)

//go:embed all:_template/app all:_template/mini
var templateFS embed.FS

// Options 控制一次项目生成。
type Options struct {
	// Dir 是目标目录；必须不存在或为空目录。
	Dir string
	// Module 是新项目的 Go 模块路径；为空时用目录名。
	Module string
	// AppName 写入 .env.example 的 APP_NAME；为空时用目录名。
	AppName string
	// FrameworkVersion 是写入 go.mod 的框架版本；为空时不写 require（交给 go mod tidy 解析）。
	FrameworkVersion string
	// Tidy 为 true 时生成后执行 go mod tidy；失败保留已生成文件。
	Tidy bool
	// Mini 为 true 时使用 _template/mini 最小版；默认 false 使用 _template/app 完整版。
	Mini bool
}

// Result 是生成结果。
type Result struct {
	Dir   string
	Files []string // 相对目标目录的生成文件列表
}

// Generate 从内置模板生成新项目。目标目录不存在或为空才写入，不覆盖已有内容。
func Generate(ctx context.Context, opts Options) (*Result, error) {
	if strings.TrimSpace(opts.Dir) == "" {
		return nil, errors.New("目标目录不能为空")
	}
	dir := filepath.Clean(opts.Dir)
	base := dir
	if abs, err := filepath.Abs(dir); err == nil {
		base = abs
	}
	module := opts.Module
	if module == "" {
		module = filepath.Base(base)
	}
	appName := opts.AppName
	if appName == "" {
		appName = filepath.Base(base)
	}

	if err := ensureEmptyDir(dir); err != nil {
		return nil, err
	}

	templateRoot := templateRootApp
	if opts.Mini {
		templateRoot = templateRootMini
	}

	res := &Result{Dir: dir}
	err := fs.WalkDir(templateFS, templateRoot, func(name string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if name == templateRoot {
			return nil
		}
		rel := strings.TrimPrefix(name, templateRoot+"/")
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := templateFS.ReadFile(name)
		if err != nil {
			return err
		}
		content := rewriteFile(rel, string(data), module, appName)
		if strings.HasSuffix(rel, ".go") {
			formatted, err := format.Source([]byte(content))
			if err != nil {
				return fmt.Errorf("格式化生成文件 %s 失败: %w", rel, err)
			}
			content = string(formatted)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
			return err
		}
		res.Files = append(res.Files, rel)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("生成项目文件失败: %w", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod(module, opts.FrameworkVersion)), 0o644); err != nil {
		return nil, fmt.Errorf("写入 go.mod 失败: %w", err)
	}
	res.Files = append(res.Files, "go.mod")

	if opts.Tidy {
		cmd := exec.CommandContext(ctx, "go", "mod", "tidy")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			return res, fmt.Errorf("go mod tidy 失败: %w\n%s", err, strings.TrimSpace(string(out)))
		}
	}
	return res, nil
}

// ensureEmptyDir 校验目标目录可用：不存在则创建，存在则必须为空目录。
func ensureEmptyDir(dir string) error {
	info, err := os.Stat(dir)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("目标路径已存在且不是目录: %s", dir)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return fmt.Errorf("读取目标目录失败: %w", err)
		}
		if len(entries) > 0 {
			return fmt.Errorf("目标目录已存在且非空: %s", dir)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查目标目录失败: %w", err)
	}
	return os.MkdirAll(dir, 0o755)
}

// rewriteFile 替换模板文件中的模块前缀；.env.example 额外改写 APP_NAME。
func rewriteFile(rel, content, module, appName string) string {
	content = strings.ReplaceAll(content, templateModule, module)
	if rel == ".env.example" {
		content = strings.ReplaceAll(content, "APP_NAME="+defaultAppName, "APP_NAME="+appName)
	}
	return content
}

// goMod 生成 go.mod；FrameworkVersion 为空时不写 require。
func goMod(module, frameworkVersion string) string {
	var b strings.Builder
	b.WriteString("module ")
	b.WriteString(module)
	b.WriteString("\n\ngo ")
	b.WriteString(goVersion)
	b.WriteString("\n")
	if frameworkVersion != "" {
		b.WriteString("\nrequire ")
		b.WriteString(frameworkModule)
		b.WriteString(" ")
		b.WriteString(frameworkVersion)
		b.WriteString("\n")
	}
	return b.String()
}
