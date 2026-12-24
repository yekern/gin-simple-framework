package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"
)

type buildTarget struct {
	OS   string
	Arch string
}

func (t buildTarget) String() string {
	return t.OS + "/" + t.Arch
}

func hostBuildTarget() buildTarget {
	return buildTarget{OS: runtime.GOOS, Arch: runtime.GOARCH}
}

// projectBinaryName 返回默认二进制名：module 路径最后一段；无法作为文件名时回退项目根目录名。
func projectBinaryName(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("读取 go.mod 失败: %w", err)
	}
	modulePath, ok := parseModulePath(string(data))
	if !ok {
		return "", errors.New("go.mod 缺少 module 行")
	}
	if name := moduleBinaryName(modulePath); name != "" {
		return name, nil
	}
	name := filepath.Base(filepath.Clean(root))
	if !isUsableBinaryName(name) {
		return "", errors.New("无法确定二进制名称")
	}
	return name, nil
}

func parseModulePath(content string) (string, bool) {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			modulePath := fields[1]
			if unquoted, err := strconv.Unquote(modulePath); err == nil {
				modulePath = unquoted
			}
			return modulePath, true
		}
	}
	return "", false
}

func moduleBinaryName(modulePath string) string {
	modulePath = strings.TrimSpace(modulePath)
	if i := strings.LastIndex(modulePath, "/"); i >= 0 {
		modulePath = modulePath[i+1:]
	}
	if !isUsableBinaryName(modulePath) {
		return ""
	}
	return modulePath
}

func isUsableBinaryName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	if strings.ContainsFunc(name, unicode.IsSpace) {
		return false
	}
	return true
}

func defaultBuildOutput(root, name string, target buildTarget) string {
	if target.OS == "windows" {
		name += ".exe"
	}
	return filepath.Join(root, "build", name)
}

func resolveBuildOutput(root, name, output string) (string, error) {
	var out string
	switch {
	case output == "":
		out = defaultBuildOutput(root, name, hostBuildTarget())
	case filepath.IsAbs(output):
		out = filepath.Clean(output)
	default:
		out = filepath.Join(root, output)
	}
	if info, err := os.Stat(out); err == nil {
		if info.IsDir() {
			return "", fmt.Errorf("输出路径不能是目录: %s", out)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("检查输出路径失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", fmt.Errorf("创建输出目录失败: %w", err)
	}
	return out, nil
}
