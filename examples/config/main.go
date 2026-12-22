// config 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 config 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"log/slog"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/web"
)

func main() {
	// 配置统一来自环境变量；.env 只作为本地兜底，真实环境变量优先
	env := config.NewEnv(".env")

	// 全局 APP_* 配置：名称/环境/调试/时区（所有子系统共用同一份默认与归一）
	app := config.AppFromEnv(env)

	// 各组件先从 env 读取自己的配置并填默认值（子系统配置分组）
	webCfg := web.ConfigFromEnv(env) // 内部读 HTTP_*，返回传给 routing.New(webCfg)

	// 业务自己的配置用类型化取值 + 默认值
	rateLimit := env.Int("RATE_LIMIT", 100)
	tags := env.List("APP_TAGS")     // 逗号分隔
	apiKey := env.Require("API_KEY") // 必填业务配置示例；缺失记入 env.Err()

	// 也可以按前缀分组读取一组配置
	cacheEnv := env.Group("CACHE_")
	cacheTTL := cacheEnv.Duration("TTL", 10*time.Minute) // 读 CACHE_TTL
	timeout := env.Duration("HTTP_SHUTDOWN_TIMEOUT", 10*time.Second)

	// 所有读取完成后统一检查一次：缺失/非法配置一次列全，消息不含值
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		return
	}

	slog.Info("配置已加载",
		"name", app.Name,
		"env", app.Env,
		"debug", app.Debug,
		"timezone", app.Timezone,
		"locale", app.Locale,
		"fallback_locale", app.FallbackLocale,
		"rate_limit", rateLimit,
		"shutdown_timeout", timeout,
		"cache_ttl", cacheTTL,
		"tags", tags,
	)

	_ = webCfg
	_ = cacheEnv
	_ = apiKey
}
