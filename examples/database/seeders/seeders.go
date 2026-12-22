package seeders

import "github.com/yekern/gin-simple-framework/database"

// All 按执行顺序返回全部 seeder；新增 seeder 文件后在列表里加一个类型。
func All() []database.Seeder {
	return []database.Seeder{
		UserSeeder{},
	}
}
