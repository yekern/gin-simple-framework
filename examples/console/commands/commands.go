package commands

import "github.com/yekern/gin-simple-framework/console"

// All 列出要注册的全部自定义命令；新增命令文件后在这里加一行。
// 有依赖的命令（数据库、队列、定时任务）在 main 里构造后加入，或使用 console/commands 的构造函数。
func All() []console.Command {
	return []console.Command{
		&Greet{},
	}
}
