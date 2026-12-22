// i18n 包用法示例：Go map 消息表、回退、占位符、context locale 与 Accept-Language。
package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/examples/i18n/lang"
	"github.com/yekern/gin-simple-framework/i18n"
	"github.com/yekern/gin-simple-framework/logging"
)

func main() {
	env := config.NewEnv(".env")
	appCfg := config.AppFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		return
	}

	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		return
	}
	defer closeLog()
	slog.SetDefault(logger)

	tr, err := i18n.New(appCfg.Locale, appCfg.FallbackLocale) // APP_LOCALE / APP_FALLBACK_LOCALE
	if err != nil {
		logger.Error("翻译器初始化失败", "err", err)
		return
	}

	// 语言消息是 Go map（一个语言一个文件：examples/i18n/lang/zh_cn.go、en.go）
	if err := tr.AddMap("zh-CN", lang.ZHCN); err != nil {
		logger.Error("注册中文消息失败", "err", err)
		return
	}
	if err := tr.AddMap("en", lang.EN); err != nil {
		logger.Error("注册英文消息失败", "err", err)
		return
	}

	// 也可以零散注册/覆盖单条消息
	if err := tr.AddMap("zh-CN", map[string]string{
		"user.created": "用户创建成功",
	}); err != nil {
		logger.Error("注册中文消息失败", "err", err)
		return
	}
	if err := tr.Add("en", "user.created", "User created"); err != nil {
		logger.Error("注册英文消息失败", "err", err)
		return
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
	logging.From(ctx).Info("翻译完成", "locale", "en")

	// 解析 Accept-Language，选出最匹配的已支持语言
	fmt.Println(tr.ResolveAcceptLanguage("fr-FR, en;q=0.8, zh-CN;q=0.7")) // en
	fmt.Println(tr.ResolveAcceptLanguage("zh-CN, en;q=0.5"))              // zh-CN
	fmt.Println(tr.ResolveAcceptLanguage(""))                             // 默认 zh-CN

	if err := tr.Add("zh-CN", "only.zh", "只有中文"); err != nil {
		logger.Error("注册中文消息失败", "err", err)
		return
	}
	fmt.Println(tr.Locales())
}
