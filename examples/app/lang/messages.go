package lang

// Messages 供 application.Options.Messages 使用：locale → 消息表。
func Messages() map[string]map[string]string {
	return map[string]map[string]string{
		"zh-CN": ZHCN,
		"en":    EN,
	}
}
