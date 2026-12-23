// Package scaffold also generates single application files for gsf make:*.
package scaffold

import (
	"bufio"
	"bytes"
	"embed"
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/yekern/gin-simple-framework/str"
	"gorm.io/gorm/schema"
)

// MakeKind 是 gsf make:<kind> 的生成类型。
type MakeKind string

const (
	MakeModel      MakeKind = "model"
	MakeMigration  MakeKind = "migration"
	MakeRepo       MakeKind = "repo"
	MakeService    MakeKind = "service"
	MakeHandler    MakeKind = "handler"
	MakeJob        MakeKind = "job"
	MakeTask       MakeKind = "task"
	MakeCommand    MakeKind = "command"
	MakeFactory    MakeKind = "factory"
	MakeSeeder     MakeKind = "seeder"
	MakeMiddleware MakeKind = "middleware"
)

// MakeOptions 控制一次单文件生成。
type MakeOptions struct {
	// Dir 是项目根目录（必须含 go.mod）；为空用当前目录。
	Dir string
	// Kind 选择生成器。
	Kind MakeKind
	// Name 是类型名或带子包路径的名字，如 User、admin/user。
	Name string
	// Create 对应 make:migration --create：要新建的表。
	Create string
	// Table 对应 make:migration --table：要修改的表。
	Table string
	// Now 是迁移日期来源；零值用 time.Now。
	Now time.Time
}

// MakeResult 是生成结果。
type MakeResult struct {
	// Path 是相对项目根目录的文件路径（/ 分隔）。
	Path string
	// Next 是可选的下一步提示；空表示无需手工注册。
	Next string
}

//go:embed all:_template/make
var makeTemplateFS embed.FS

var (
	namePattern      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
	commandPattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9:_-]*$`)
	dirSegmentRegexp = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	tablePattern     = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	commandNameRegex = regexp.MustCompile(`^[a-z][a-z0-9:_-]*$`)
)

type makeTarget struct {
	sub     []string // 子包路径（如 admin / admin/v1）
	rawName string   // 最后一段原始名字
	base    string   // 去掉后缀后的 Camel 基名（User）
	typ     string   // 完整类型名（UserHandler）
	snake   string   // 文件主名（user）
	pkg     string   // 包名（子包最后一段，无子包时为根包名）
	command string   // make:command 的命令名
}

type makeTemplateData struct {
	Pkg             string
	Base            string
	Type            string
	Snake           string
	Table           string
	Command         string
	MigrationID     string
	ImportModel     string
	ImportRepo      string
	ImportService   string
	ImportFactories string
}

// Make 生成单个文件。只创建新文件，不覆盖已有文件；缺前置文件时报错并提示先运行的命令。
func Make(opts MakeOptions) (*MakeResult, error) {
	dir := opts.Dir
	if dir == "" {
		dir = "."
	}
	module, err := readModulePath(dir)
	if err != nil {
		return nil, err
	}
	target, rootDir, fileName, err := parseMakeTarget(opts.Kind, opts.Name)
	if err != nil {
		return nil, err
	}
	subPath := strings.Join(target.sub, "/")
	if err := checkPrerequisites(dir, opts.Kind, target, subPath); err != nil {
		return nil, err
	}

	data := makeTemplateData{
		Pkg:             target.pkg,
		Base:            target.base,
		Type:            target.typ,
		Snake:           target.snake,
		Table:           schema.NamingStrategy{}.TableName(target.base),
		Command:         target.command,
		ImportModel:     importLine("model", joinImport(module, "internal/model", subPath)),
		ImportRepo:      importLine("repo", joinImport(module, "internal/repo", subPath)),
		ImportService:   importLine("service", joinImport(module, "internal/service", subPath)),
		ImportFactories: importLine("factories", joinImport(module, "factories", subPath)),
	}

	tmplName := string(opts.Kind) + ".go.tmpl"
	if opts.Kind == MakeMigration {
		id, table, tmpl, err := migrationSpec(opts, target)
		if err != nil {
			return nil, err
		}
		data.MigrationID = id
		data.Table = table
		tmplName = tmpl
		fileName = id + ".go"
	}
	rel := path.Join(rootDir, strings.Join(target.sub, "/"), fileName)

	source, err := renderMake(tmplName, data)
	if err != nil {
		return nil, err
	}

	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := writeNewFile(full, source); err != nil {
		return nil, err
	}
	return &MakeResult{
		Path: rel,
		Next: nextHint(opts.Kind, target, module, subPath, rel),
	}, nil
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

func renderMake(name string, data makeTemplateData) ([]byte, error) {
	raw, err := makeTemplateFS.ReadFile("_template/make/" + name)
	if err != nil {
		return nil, fmt.Errorf("读取模板 %s 失败: %w", name, err)
	}
	tpl, err := template.New(name).Parse(string(raw))
	if err != nil {
		return nil, fmt.Errorf("解析模板 %s 失败: %w", name, err)
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("渲染模板 %s 失败: %w", name, err)
	}
	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("格式化模板 %s 失败: %w", name, err)
	}
	return formatted, nil
}

// migrationSpec 决定迁移文件的 ID、表名与模板。
func migrationSpec(opts MakeOptions, target makeTarget) (id, table, tmpl string, err error) {
	if opts.Create != "" && opts.Table != "" {
		return "", "", "", errors.New("--create 与 --table 不能同时使用")
	}
	snake := target.snake
	create := strings.TrimSpace(opts.Create)
	table = strings.TrimSpace(opts.Table)
	switch {
	case create != "":
		table = str.Snake(create)
		tmpl = "migration_create.go.tmpl"
	case table != "":
		table = str.Snake(table)
		tmpl = "migration_alter.go.tmpl"
	default:
		if m := createTablePattern.FindStringSubmatch(snake); m != nil {
			table = strings.TrimSuffix(m[1], "_table")
			tmpl = "migration_create.go.tmpl"
		} else if m := alterTablePattern.FindStringSubmatch(snake); m != nil {
			table = strings.TrimSuffix(m[1], "_table")
			tmpl = "migration_alter.go.tmpl"
		} else {
			tmpl = "migration_empty.go.tmpl"
		}
	}
	if tmpl != "migration_empty.go.tmpl" && !tablePattern.MatchString(table) {
		return "", "", "", fmt.Errorf("表名 %q 非法：需匹配 [a-z][a-z0-9_]*", table)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	return now.Format("20060102") + "_" + snake, table, tmpl, nil
}

var (
	createTablePattern = regexp.MustCompile(`^create_(.+)$`)
	alterTablePattern  = regexp.MustCompile(`^.*_(?:to|from|in)_(.+)$`)
)

func checkPrerequisites(dir string, kind MakeKind, target makeTarget, subPath string) error {
	var prereqKind MakeKind
	var prereqRel string
	switch kind {
	case MakeRepo, MakeFactory:
		prereqKind = MakeModel
		prereqRel = path.Join("internal/model", subPath, target.snake+".go")
	case MakeService:
		prereqKind = MakeRepo
		prereqRel = path.Join("internal/repo", subPath, target.snake+".go")
	case MakeHandler:
		prereqKind = MakeService
		prereqRel = path.Join("internal/service", subPath, target.snake+".go")
	case MakeSeeder:
		prereqKind = MakeFactory
		prereqRel = path.Join("factories", subPath, target.snake+"_factory.go")
	default:
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(prereqRel))); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			display := target.rawName
			if subPath != "" {
				display = subPath + "/" + target.rawName
			}
			return fmt.Errorf("缺少前置文件 %s；请先运行 gsf make:%s %s", prereqRel, prereqKind, display)
		}
		return fmt.Errorf("检查前置文件 %s 失败: %w", prereqRel, err)
	}
	return nil
}

func nextHint(kind MakeKind, target makeTarget, module, subPath, rel string) string {
	pkg := target.pkg
	imp := func(root string) string { return joinImport(module, root, subPath) }
	switch kind {
	case MakeHandler:
		return fmt.Sprintf("在 internal/routes/routes.go 注册 h.Get（如 api.GET(\"/%s/:id\", h.Get).Where(\"id\", routing.Number)）", schema.NamingStrategy{}.TableName(target.base))
	case MakeMigration:
		return fmt.Sprintf("确保 cmd/app/main.go 导入 _ %q", imp("migrations"))
	case MakeJob:
		return fmt.Sprintf("将 %s.%s{} 加入 jobs.All()，并在 cmd/app/main.go 传 Jobs: jobs.All()%s", pkg, target.typ, subImportNote(subPath, imp("jobs")))
	case MakeTask:
		return fmt.Sprintf("在 cmd/app/main.go 的 registerSchedule 中调用 %s.Register%s(s)%s", pkg, target.typ, subImportNote(subPath, imp("tasks")))
	case MakeCommand:
		return fmt.Sprintf("将 &%s.%s{} 加入 commands.All()，并在 cmd/app/main.go 传 Commands%s", pkg, target.typ, subImportNote(subPath, imp("commands")))
	case MakeSeeder:
		return fmt.Sprintf("将 %s.%s{} 加入 seeders.All()%s", pkg, target.typ, subImportNote(subPath, imp("seeders")))
	case MakeMiddleware:
		return fmt.Sprintf("在 internal/routes/routes.go 用 web.WrapMiddleware(%s.%s) 挂载", pkg, target.typ)
	default:
		return ""
	}
}

func subImportNote(subPath, importPath string) string {
	if subPath == "" {
		return ""
	}
	return fmt.Sprintf("（import %q）", importPath)
}

func joinImport(module, root, subPath string) string {
	if subPath == "" {
		return module + "/" + root
	}
	return module + "/" + root + "/" + subPath
}

func importLine(alias, importPath string) string {
	if path.Base(importPath) == alias {
		return fmt.Sprintf("%q", importPath)
	}
	return fmt.Sprintf("%s %q", alias, importPath)
}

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
