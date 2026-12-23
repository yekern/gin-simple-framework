// 示例：生成新项目目录——把内置应用模板复制到目标目录，
// 重写 Go 模块路径与应用名，并生成 go.mod。
// 对应需求草案：docs/scaffold.md。
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// templateModule 是模板文件里写死的示例模块前缀，生成时替换为用户模块路径。
const templateModule = "github.com/yekern/gin-simple-framework/examples/app"

//go:embed all:_template/app
var templates embed.FS

// Options 控制一次项目生成。
type Options struct {
	// Dir 是目标目录；必须不存在或为空目录。
	Dir string
	// Module 是新项目的 Go 模块路径；为空时用目录名。
	Module string
	// FrameworkVersion 是写入 go.mod 的框架版本；为空时不写 require（交给 go mod tidy 解析）。
	FrameworkVersion string
	// AppName 写入 .env.example 的 APP_NAME；为空时用目录名。
	AppName string
	// Tidy 为 true 时生成后执行 go mod tidy。
	Tidy bool
}

// Result 是生成结果。
type Result struct {
	Dir   string
	Files []string
}

// Generate 从内置模板生成新项目。目标目录非空时返回错误，不覆盖已有内容。
func Generate(ctx context.Context, opts Options) (*Result, error) {
	if opts.Dir == "" {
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

	res := &Result{Dir: dir}
	err := fs.WalkDir(templates, "_template/app", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel("_template/app", path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := templates.ReadFile(path)
		if err != nil {
			return err
		}
		content := rewrite(string(data), module, appName)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
			return err
		}
		res.Files = append(res.Files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("生成项目文件失败: %w", err)
	}

	goMod := "module " + module + "\n\ngo 1.27.3\n"
	if opts.FrameworkVersion != "" {
		goMod += "\nrequire github.com/yekern/gin-simple-framework " + opts.FrameworkVersion + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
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

func rewrite(content, module, appName string) string {
	content = strings.ReplaceAll(content, templateModule, module)
	content = strings.Replace(content, "APP_NAME=my-app\n", "APP_NAME="+appName+"\n", 1)
	return content
}
