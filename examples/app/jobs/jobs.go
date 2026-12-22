package jobs

// All 列出要注册到队列的全部作业类型；新增作业文件后在 All() 加一行。
func All() []any {
	return []any{SendWelcomeEmail{}}
}
