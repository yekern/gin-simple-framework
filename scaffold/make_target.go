package scaffold

import (
	"errors"
	"fmt"
	"go/token"
	"regexp"
	"strings"

	"github.com/yekern/gin-simple-framework/str"
)

var (
	namePattern      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
	commandPattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9:_-]*$`)
	dirSegmentRegexp = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	commandNameRegex = regexp.MustCompile(`^[a-z][a-z0-9:_-]*$`)
)

type makeTarget struct {
	sub     []string // 子包路径（如 admin / admin/v1）
	rawName string   // 最后一段原始名字
	base    string   // 去掉后缀后的 Camel 基名（User）
	typ     string   // 完整类型名（UserHandler）
	snake   string   // 文件主名（user）
	pkg     string   // 包名（子包最后一段，无子包时为根包名）
	command string   // gsf make command 的命令名
}

func parseMakeTarget(kind MakeKind, raw string) (makeTarget, string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return makeTarget{}, "", "", errors.New("名字不能为空")
	}
	parts := strings.Split(raw, "/")
	sub := parts[:len(parts)-1]
	for _, seg := range sub {
		if !dirSegmentRegexp.MatchString(seg) || token.IsKeyword(seg) || seg == "main" {
			return makeTarget{}, "", "", fmt.Errorf("子包路径 %q 非法：每段必须是合法的小写包名（[a-z][a-z0-9_]*，不能是 Go 关键字或 main）", seg)
		}
	}
	name := parts[len(parts)-1]
	if name == "" {
		return makeTarget{}, "", "", fmt.Errorf("名字 %q 非法：最后一段不能为空", raw)
	}

	pattern := namePattern
	if kind == MakeCommand {
		pattern = commandPattern
	}
	if !pattern.MatchString(name) {
		return makeTarget{}, "", "", fmt.Errorf("名字 %q 非法：需以字母开头，只含字母、数字、分隔符", raw)
	}

	t := makeTarget{sub: sub, rawName: name}
	t.base = str.Camel(name)
	if t.base == "" {
		return makeTarget{}, "", "", fmt.Errorf("名字 %q 非法：无法得到 Go 标识符", raw)
	}

	var rootDir string
	var fileName string
	switch kind {
	case MakeModel:
		t.typ = t.base
		t.snake = str.Snake(t.base)
		t.pkg = pkgName(sub, "model")
		rootDir = "internal/model"
		fileName = t.snake + ".go"
	case MakeRepo, MakeService, MakeHandler, MakeFactory, MakeSeeder:
		suffix, root, pkg, fileSuffix := suffixInfo(kind)
		if strings.HasSuffix(t.base, suffix) && len(t.base) > len(suffix) {
			t.base = strings.TrimSuffix(t.base, suffix)
		}
		t.typ = t.base + suffix
		t.snake = str.Snake(t.base)
		t.pkg = pkgName(sub, pkg)
		rootDir = root
		fileName = t.snake + fileSuffix + ".go"
	case MakeJob, MakeTask, MakeMiddleware:
		t.typ = t.base
		t.snake = str.Snake(t.base)
		switch kind {
		case MakeJob:
			t.pkg, rootDir = pkgName(sub, "jobs"), "jobs"
		case MakeTask:
			t.pkg, rootDir = pkgName(sub, "tasks"), "tasks"
		default:
			t.pkg, rootDir = pkgName(sub, "middleware"), "internal/middleware"
		}
		fileName = t.snake + ".go"
	case MakeCommand:
		t.typ = t.base
		t.snake = str.Snake(t.base)
		if strings.ContainsAny(name, ":-_") {
			t.command = strings.ToLower(name)
		} else {
			t.command = str.Kebab(t.typ)
		}
		if !commandNameRegex.MatchString(t.command) {
			return makeTarget{}, "", "", fmt.Errorf("命令名 %q 非法：需匹配 [a-z][a-z0-9:_-]*", t.command)
		}
		t.pkg, rootDir = pkgName(sub, "commands"), "commands"
		fileName = t.snake + ".go"
	case MakeMigration:
		t.typ = t.base
		t.snake = str.Snake(t.base)
		t.pkg, rootDir = pkgName(sub, "migrations"), "migrations"
		fileName = "" // 迁移文件名带日期，在 Make 中确定
	default:
		return makeTarget{}, "", "", fmt.Errorf("未知生成类型 %q", kind)
	}

	if strings.HasSuffix(t.snake, "_test") {
		return makeTarget{}, "", "", fmt.Errorf("名字 %q 不能以 test 结尾（会生成 _test.go 测试文件）", raw)
	}
	return t, rootDir, fileName, nil
}

func suffixInfo(kind MakeKind) (suffix, rootDir, pkg, fileSuffix string) {
	switch kind {
	case MakeRepo:
		return "Repo", "internal/repo", "repo", ""
	case MakeService:
		return "Service", "internal/service", "service", ""
	case MakeHandler:
		return "Handler", "internal/handler", "handler", ""
	case MakeFactory:
		return "Factory", "factories", "factories", "_factory"
	default: // MakeSeeder
		return "Seeder", "seeders", "seeders", "_seeder"
	}
}

func pkgName(sub []string, rootPkg string) string {
	if len(sub) == 0 {
		return rootPkg
	}
	return sub[len(sub)-1]
}
