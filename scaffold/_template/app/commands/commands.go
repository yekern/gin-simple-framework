package commands

import (
	"github.com/yekern/gin-simple-framework/console"
	"gorm.io/gorm"
)

// All 列出业务自定义命令；新增命令文件后在 All() 加一行。
// 有依赖的命令由 cmd/app 构造依赖后传入（这里注入 DB）。
func All(db *gorm.DB) []console.Command {
	return []console.Command{
		&UserCount{DB: db},
	}
}
