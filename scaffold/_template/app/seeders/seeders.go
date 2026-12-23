package seeders

import "github.com/yekern/gin-simple-framework/database"

// All 列出全部 seeder（按执行顺序）；新增 seeder 文件后在这里加一行。
func All() []database.Seeder {
	return []database.Seeder{
		UserSeeder{},
	}
}
