// i18n 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 i18n 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/examples/i18n/lang"
	"github.com/yekern/gin-simple-framework/i18n"
)

func main() {
	env := config.NewEnv(".env")
	appCfg := config.AppFromEnv(env)
	if err := env.Err(); err != nil {
		log.Fatal(err)
	}

	tr, err := i18n.New(appCfg.Locale, appCfg.FallbackLocale) // APP_LOCALE / APP_FALLBACK_LOCALE
	if err != nil {
		log.Fatal(err)
	}

	// 语言消息是 Go map（一个语言一个文件：examples/i18n/lang/zh_cn.go、en.go）
	if err := tr.AddMap("zh-CN", lang.ZHCN); err != nil {
		log.Fatal(err)
	}
	if err := tr.AddMap("en", lang.EN); err != nil {
		log.Fatal(err)
	}

	// 也可以零散注册/覆盖单条消息
	if err := tr.AddMap("zh-CN", map[string]string{
		"user.created": "用户创建成功",
	}); err != nil {
		log.Fatal(err)
	}
	if err := tr.Add("en", "user.created", "User created"); err != nil {
		log.Fatal(err)
	}

	// 按 locale 翻译，占位符 :name
	fmt.Println(tr.Translate("zh-CN", "greet", map[string]string{"name": "小明"}))
	fmt.Println(tr.Translate("en", "greet", map[string]string{"name": "Tom"}))

	// 未支持的语言 → 回退 fallback locale（en）；两边都没有则返回 key 本身
	fmt.Println(tr.Translate("fr", "greet", map[string]string{"name": "Tom"}))
	fmt.Println(tr.Translate("zh-CN", "missing.key", nil))

	// 消息里的 key 不存在时也会回退 fallback locale
	fmt.Println(tr.Translate("zh-CN", "only.en", nil))

	// context 传 locale（web 里由 web.Locale(tr) 中间件写入）
	ctx := i18n.WithLocale(context.Background(), "en")
	fmt.Println(tr.TranslateContext(ctx, "user.created", nil))

	// 解析 Accept-Language，选出最匹配的已支持语言
	fmt.Println(tr.ResolveAcceptLanguage("fr-FR, en;q=0.8, zh-CN;q=0.7")) // en
	fmt.Println(tr.ResolveAcceptLanguage("zh-CN, en;q=0.5"))              // zh-CN
	fmt.Println(tr.ResolveAcceptLanguage(""))                             // 默认 zh-CN

	_ = tr.Add("zh-CN", "only.zh", "只有中文")
	fmt.Println(tr.Locales())
}
