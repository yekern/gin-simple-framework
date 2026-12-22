package jobs

// All 返回 worker 可能反序列化执行的全部作业零值；新增作业文件后在 All() 加一行。
func All() []any {
	return []any{
		SendWelcomeEmail{},
	}
}
