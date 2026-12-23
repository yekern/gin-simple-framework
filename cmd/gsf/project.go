package main

import (
	"errors"
	"os"
	"path/filepath"
)

// findProjectRoot 从 start 向上查找最近的 go.mod 所在的目录。
func findProjectRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("找不到 go.mod；请在 gsf 项目目录内运行")
		}
		dir = parent
	}
}
