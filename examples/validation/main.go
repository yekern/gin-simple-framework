// validation 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 validation 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"

	"github.com/go-playground/validator/v10"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/i18n"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/validation"
	"github.com/yekern/gin-simple-framework/web"
)

type CreateUserReq struct {
	Username string `json:"username" binding:"required,username_safe"`
	Email    string `json:"email" binding:"required,email"`
	Mobile   string `json:"mobile" binding:"required,mobile"`
	Password string `json:"password" binding:"required,min=8"`
	Age      int    `json:"age" binding:"gte=18,lte=120"`
}

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func validateUsername(fl validator.FieldLevel) bool {
	s, ok := fl.Field().Interface().(string)
	return ok && usernameRe.MatchString(s)
}

func main() {
	env := config.NewEnv(".env")
	appCfg := config.AppFromEnv(env)
	webCfg := web.ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		log.Fatal(err)
	}

	tr, err := i18n.New(appCfg.Locale, appCfg.FallbackLocale)
	if err != nil {
		log.Fatal(err)
	}

	// 可选：用翻译器覆盖校验消息 / 字段显示名（同名 key 优先于 validation 内置消息）
	_ = tr.Add("zh-CN", "validation.custom.email.email", "请输入正确的邮箱地址")
	_ = tr.Add("zh-CN", "validation.attributes.mobile", "手机号")
	_ = tr.Add("zh-CN", "validation.required", ":attribute 不能为空")

	v, err := validation.New(
		validation.WithTranslator(tr),
		validation.WithDefaultLocale(appCfg.Locale),
	) // 不传 WithTranslator 时用内置 zh-CN/en 消息
	if err != nil {
		log.Fatal(err)
	}

	// 自定义规则：tag、校验函数、兜底消息（翻译器里有 validation.<tag> 时优先）
	if err := v.Register("username_safe", validateUsername, "用户名只能包含字母、数字和下划线"); err != nil {
		log.Fatal(err)
	}

	bad := &CreateUserReq{
		Username: "tom!",
		Email:    "not-an-email",
		Mobile:   "12345",
		Password: "123",
		Age:      16,
	}

	// 校验错误按 ctx 里的 locale 翻译（没有设置 locale 时用默认 zh-CN）
	err = v.Validate(i18n.WithLocale(context.Background(), "zh-CN"), bad)
	var verrs *validation.Errors
	if errors.As(err, &verrs) {
		fmt.Println("zh-CN:", verrs.Error())
		for _, f := range verrs.Fields {
			fmt.Printf("  field=%s rule=%s param=%q message=%s\n", f.Field, f.Rule, f.Param, f.Message)
		}
	} else if err != nil {
		log.Fatal(err) // 非法用法等非校验错误
	}

	// 同一份结构体切英文：内置规则用 en 内置消息；自定义规则没配英文消息时用注册时传入的兜底消息
	err = v.Validate(i18n.WithLocale(context.Background(), "en"), bad)
	if errors.As(err, &verrs) {
		fmt.Println("en:", verrs.Error())
	}

	// 合法数据
	ok := &CreateUserReq{
		Username: "tom_123",
		Email:    "tom@example.com",
		Mobile:   "13800138000",
		Password: "12345678",
		Age:      20,
	}
	if err := v.Validate(context.Background(), ok); err != nil {
		log.Fatal(err)
	}
	fmt.Println("valid: ok")

	// Web 接入：routing.New 会把 validator 挂到 gin binding.Validator；
	// r.Use(web.Locale(tr)) 后 ShouldBindJSON / BindAndValid 按 Accept-Language 翻译。
	webCfg.Validator = v
	r, err := routing.New(webCfg)
	if err != nil {
		log.Fatal(err)
	}
	r.Use(web.Locale(tr))
	_ = r // 业务路由如 api.POST("/users", CreateUser)
}
