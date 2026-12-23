package scaffold

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"gorm.io/gorm/schema"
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
			return fmt.Errorf("缺少前置文件 %s；请先运行 gsf make %s %s", prereqRel, prereqKind, display)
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
