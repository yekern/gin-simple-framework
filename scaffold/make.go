// Package scaffold also generates single application files for gsf make <kind>.
package scaffold

import (
	"embed"
	"path"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm/schema"
)

// MakeKind 是 gsf make <kind> 的生成类型。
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
	// Create 对应 gsf make migration --create：要新建的表。
	Create string
	// Table 对应 gsf make migration --table：要修改的表。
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
	rel := path.Join(rootDir, subPath, fileName)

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
