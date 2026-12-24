package main

import (
	"context"
	"os/exec"
	"strings"
	"unicode"
)

const fallbackBuildVersion = "dev"

// detectVersion 在项目根执行 git describe；失败返回空串，由调用方回退 dev。
var detectVersion = func(ctx context.Context, root string) string {
	cmd := exec.CommandContext(ctx, "git", "describe", "--tags", "--always", "--dirty")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func validBuildVersion(v string) bool {
	return v != "" && !strings.ContainsFunc(v, unicode.IsSpace)
}

func selectBuildVersion(ctx context.Context, root, flagValue string, flagSet bool) string {
	if flagSet {
		return flagValue
	}
	if v := strings.TrimSpace(detectVersion(ctx, root)); validBuildVersion(v) {
		return v
	}
	return fallbackBuildVersion
}
