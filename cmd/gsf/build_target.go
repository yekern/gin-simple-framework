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

// resolveBuildTargets 解析目标：--target 列表优先，否则 --os/--arch（缺省宿主），保持给出顺序。
func resolveBuildTargets(targets []string, osValue, archValue string, osSet, archSet bool) ([]buildTarget, error) {
	if (osSet || archSet) && len(targets) > 0 {
		return nil, errors.New("--os/--arch 与 --target 不能同时使用")
	}
	if osSet && osValue == "" {
		return nil, errors.New("--os 不能为空")
	}
	if archSet && archValue == "" {
		return nil, errors.New("--arch 不能为空")
	}
	if len(targets) == 0 {
		target := hostBuildTarget()
		if osSet {
			target.OS = osValue
		}
		if archSet {
			target.Arch = archValue
		}
		return []buildTarget{target}, nil
	}
	seen := make(map[buildTarget]bool, len(targets))
	resolved := make([]buildTarget, 0, len(targets))
	for _, raw := range targets {
		target, ok := parseBuildTarget(raw)
		if !ok {
			return nil, fmt.Errorf("无效的目标平台 %q（应为 os/arch）", raw)
		}
		if seen[target] {
			return nil, fmt.Errorf("重复的目标平台: %s", target)
		}
		seen[target] = true
		resolved = append(resolved, target)
	}
	return resolved, nil
}

func parseBuildTarget(raw string) (buildTarget, bool) {
	if strings.Count(raw, "/") != 1 {
		return buildTarget{}, false
	}
	parts := strings.Split(raw, "/")
	if parts[0] == "" || parts[1] == "" {
		return buildTarget{}, false
	}
	return buildTarget{OS: parts[0], Arch: parts[1]}, true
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

// isUsableBinaryName 判断名称能否在各支持平台上作为可执行文件名。
func isUsableBinaryName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, `/\:*?"<>|`) {
		return false
	}
	if strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return false
	}
	if strings.HasSuffix(name, ".") {
		return false
	}
	return !isWindowsReservedName(name)
}

// isWindowsReservedName 判断 Windows 保留设备名（CON、PRN、AUX、NUL、COM1-9、LPT1-9）。
func isWindowsReservedName(name string) bool {
	base := name
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	switch strings.ToUpper(base) {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(base) == 4 {
		prefix := strings.ToUpper(base[:3])
		if (prefix == "COM" || prefix == "LPT") && base[3] >= '1' && base[3] <= '9' {
			return true
		}
	}
	return false
}

func defaultBuildOutput(root, name string, target buildTarget, platformSuffix bool) string {
	if platformSuffix {
		name += "-" + target.OS + "-" + target.Arch
	}
	if target.OS == "windows" {
		name += ".exe"
	}
	return filepath.Join(root, "build", name)
}

// resolveBuildOutputs 解析每个目标的产物路径并创建父目录。
func resolveBuildOutputs(root, name, output string, targets []buildTarget) ([]string, error) {
	if output != "" {
		var out string
		if filepath.IsAbs(output) {
			out = filepath.Clean(output)
		} else {
			out = filepath.Join(root, output)
		}
		if err := prepareBuildOutput(out); err != nil {
			return nil, err
		}
		return []string{out}, nil
	}
	host := hostBuildTarget()
	multi := len(targets) > 1
	outputs := make([]string, 0, len(targets))
	for _, target := range targets {
		out := defaultBuildOutput(root, name, target, multi || target != host)
		if err := prepareBuildOutput(out); err != nil {
			return nil, err
		}
		outputs = append(outputs, out)
	}
	return outputs, nil
}

func prepareBuildOutput(out string) error {
	if info, err := os.Stat(out); err == nil {
		if info.IsDir() {
			return fmt.Errorf("输出路径不能是目录: %s", out)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检查输出路径失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return fmt.Errorf("创建输出目录失败: %w", err)
	}
	return nil
}
