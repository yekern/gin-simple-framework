// utils 示例：str 字符串处理、collection 切片与 map 处理、cast 类型转换、datetime 时间。
package main

import (
	"context"
	"time"

	"github.com/yekern/gin-simple-framework/cast"
	"github.com/yekern/gin-simple-framework/collection"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/datetime"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/str"
)

type User struct {
	ID   int
	Name string
	Role string
}

func main() {
	logger := logging.From(context.Background())

	// 应用时区来自全局 APP_TIMEZONE（config.AppFromEnv，PRC 已归一为 Asia/Shanghai）
	env := config.NewEnv(".env")
	appCfg := config.AppFromEnv(env)
	if err := env.Err(); err != nil {
		logger.Error("配置错误", "err", err)
		return
	}
	loc, err := time.LoadLocation(appCfg.Timezone)
	if err != nil {
		logger.Error("时区加载失败", "err", err)
		return
	}

	// datetime：按显式时区解析、格式化与边界计算（格式化使用 t 自身 location）
	dayText := datetime.FormatDate(time.Now().In(loc))
	dayStart, err := datetime.ParseDate("2026-12-23", loc)
	if err != nil {
		logger.Error("日期解析失败", "err", err)
		return
	}
	dayEnd := datetime.EndOfDay(dayStart)
	weekStart := datetime.StartOfWeek(dayStart)

	// str：命名风格转换、按 rune 截断、脱敏、随机串、URL slug
	field := str.LowerCamel("user_profile")       // userProfile
	column := str.Snake("HTTPServer")             // http_server
	route := str.Kebab("UserProfile")             // user-profile
	summary := str.Limit("这是一段很长的业务摘要文本", 6, "…") // 这是一段很长…
	phone := str.Mask("13800138000", 3, 4, "*")   // 138****8000
	code := str.Random(6)
	slug := str.Slug("Hello, Gin Framework!") // hello-gin-framework
	blank := str.IsBlank(" \t\n ")

	// collection：保序去重、分组、按 key 索引、提取列、过滤/映射
	users := []User{
		{ID: 1, Name: "Tom", Role: "admin"},
		{ID: 2, Name: "Jerry", Role: "member"},
		{ID: 3, Name: "Spike", Role: "member"},
	}
	ids := collection.Unique([]int{1, 2, 2, 3}) // [1 2 3]
	byRole := collection.GroupBy(users, func(u User) string { return u.Role })
	index := collection.KeyBy(users, func(u User) int { return u.ID })
	names := collection.Pluck(users, func(u User) int { return u.ID }, func(u User) string { return u.Name })
	admins := collection.Filter(users, func(u User) bool { return u.Role == "admin" })
	adminNames := collection.Map(admins, func(u User) string { return u.Name })

	// collection：map 挑选/剔除/合并，返回新 map，不修改入参
	cfg := map[string]string{"host": "127.0.0.1", "port": "8080", "debug": "true"}
	hostPort := collection.Pick(cfg, "host", "port")
	noDebug := collection.Omit(cfg, "debug")
	merged := collection.Merge(noDebug, map[string]string{"port": "9090"})

	// cast：严格转换，失败返回 error，不静默返回零值
	port, err := cast.ToInt("8080")
	ratio, err := cast.ToFloat64("0.75")
	enabled, err := cast.ToBool("true")
	timeout, err := cast.ToDuration("10s")
	nums, err := cast.ToIntSlice([]any{"1", float64(2)})
	if err != nil {
		logger.Error("类型转换失败", "err", err)
		return
	}

	logger.Info("utils 示例",
		"day", dayText,
		"day_end", datetime.FormatDateTime(dayEnd),
		"week_start", datetime.FormatDate(weekStart),
		"field", field,
		"column", column,
		"route", route,
		"summary", summary,
		"phone", phone,
		"code_len", len(code),
		"slug", slug,
		"blank", blank,
		"ids", ids,
		"by_role", byRole,
		"index", index,
		"names", names,
		"admin_names", adminNames,
		"host_port", hostPort,
		"merged", merged,
		"port", port,
		"ratio", ratio,
		"enabled", enabled,
		"timeout", timeout,
		"nums", nums,
	)
}
