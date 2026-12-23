package scaffold

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func readModulePath(dir string) (string, error) {
	file, err := os.Open(filepath.Join(dir, "go.mod"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("找不到 go.mod（%s）；请在 gsf 项目目录内运行", dir)
		}
		return "", fmt.Errorf("读取 go.mod 失败: %w", err)
	}
	defer file.Close()
	sc := bufio.NewScanner(file)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if rest, ok := strings.CutPrefix(line, "module "); ok {
			module := strings.Trim(strings.TrimSpace(rest), `"`)
			if module == "" {
				return "", errors.New("go.mod 的 module 行为空")
			}
			return module, nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("读取 go.mod 失败: %w", err)
	}
	return "", errors.New("go.mod 没有声明 module")
}

func writeNewFile(full string, data []byte) error {
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}
	file, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("文件已存在，不覆盖: %s", filepath.ToSlash(full))
		}
		return fmt.Errorf("创建文件失败: %w", err)
	}
	_, werr := file.Write(data)
	cerr := file.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(full)
		return errors.Join(werr, cerr)
	}
	return nil
}
