// Package lang 存放示例语言消息（一个语言一个 Go 文件，key 用点分命名）。
package lang

var ZHCN = map[string]string{
	"greet":                        "你好，:name",
	"user.not_found":               "用户不存在",
	"validation.attributes.mobile": "手机号",
	"validation.required":          ":attribute 不能为空",
}
