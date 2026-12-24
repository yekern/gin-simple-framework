# validation 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/validation/`
> 设计文档：[docs/validation.md](../validation.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 基于 `go-playground/validator/v10` 校验结构体，使用与 gin 一致的 `binding` tag；
- 内置 `mobile`（中国大陆手机号）与 `id_card` 规则，其余使用 validator/v10 内置规则；
- 通过 `Register` 注册自定义规则及兜底消息，启动阶段完成注册；
- 错误按 json 字段名输出（支持嵌套 `a.b` 与数组 `items[0].name`），通过 `i18n.Translator` 与内置中英文消息翻译；
- 独立用 `v.Validate(ctx, &req)` 校验，或接入 `web`/`routing` 让 `ShouldBindJSON`/`BindAndValid` 自动翻译（校验错误 42200，格式错误 40000）。

配置键与消息查找规则的完整定义见 [docs/validation.md](../validation.md)，本页不重复维护默认消息表。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 无需必填配置；[`examples/validation/.env.example`](../../examples/validation/.env.example) 只列出可选的 `APP_LOCALE` / `APP_FALLBACK_LOCALE` 覆盖项。

```bash
cd examples/validation
cp .env.example .env
```

## 快速开始

```bash
cd examples/validation
cp .env.example .env
go run .
rm .env
```

预期输出包含以下内容且无 `level=ERROR`（`...` 为页面省略的重复行）：

```text
zh-CN: username: 用户名只能包含字母、数字和下划线; email: 请输入正确的邮箱地址; mobile: 手机号格式不正确; password: 长度不能少于 8; age: 必须大于等于 18
  field=username rule=username_safe param="" message=用户名只能包含字母、数字和下划线
  field=email rule=email param="" message=请输入正确的邮箱地址
  field=mobile rule=mobile param="" message=手机号格式不正确
  field=password rule=min param="8" message=长度不能少于 8
  field=age rule=gte param="18" message=必须大于等于 18
en: username: 用户名只能包含字母、数字和下划线; email: must be a valid email address; mobile: must be a valid mobile number; password: must be at least 8 characters; age: must be greater than or equal to 18
valid: ok
```

## 功能：结构体与 binding 规则

与 gin 绑定共用同一结构体，tag 固定为 `binding`（不读取 `validate`），字段错误名取 `json` tag：

```go
type CreateUserReq struct {
	Username string `json:"username" binding:"required,username_safe"`
	Email    string `json:"email" binding:"required,email"`
	Mobile   string `json:"mobile" binding:"required,mobile"`
	Password string `json:"password" binding:"required,min=8"`
	Age      int    `json:"age" binding:"gte=18,lte=120"`
}
```

内置规则包含 `mobile` 与 `id_card`，其余使用 validator/v10 的 `required`、`email`、`min`、`max`、`len`、`oneof`、`gt`/`gte`/`lt`/`lte`、`numeric`、`url`、`uuid` 等。

## 功能：自定义规则与兜底消息

```go
var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

func validateUsername(fl validator.FieldLevel) bool {
	s, ok := fl.Field().Interface().(string)
	return ok && usernameRe.MatchString(s)
}

if err := v.Register("username_safe", validateUsername, "用户名只能包含字母、数字和下划线"); err != nil {
	return
}
```

规则名需匹配 `^[a-z][a-z0-9_]*$`，不能与内置或已注册规则重名，函数不能为 nil；可在函数里用 `fl.Param()` 读取规则参数。消息查找时翻译器里的 `validation.<tag>` 优先于注册时传入的兜底消息。

## 功能：中英文切换与读取错误

创建校验器并注入翻译器与默认语言：

```go
tr, err := i18n.New(appCfg.Locale, appCfg.FallbackLocale)
// ...
v, err := validation.New(
	validation.WithTranslator(tr),
	validation.WithDefaultLocale(appCfg.Locale),
)
```

`Validate` 成功返回 `nil`；失败返回 `*validation.Errors`，按 context locale 翻译：

```go
err = v.Validate(i18n.WithLocale(context.Background(), "zh-CN"), bad)
var verrs *validation.Errors
if errors.As(err, &verrs) {
	fmt.Println("zh-CN:", verrs.Error())
	for _, f := range verrs.Fields {
		fmt.Printf("  field=%s rule=%s param=%q message=%s\n", f.Field, f.Rule, f.Param, f.Message)
	}
}
```

`Errors.Error()` 按 `字段: 说明` 用 `; ` 拼接；`Fields` 含 `Field`/`Rule`/`Param`/`Message`。同一份数据设置 `i18n.WithLocale(ctx, "en")` 即切英文；未设置 locale 时按“请求 ctx → `WithDefaultLocale` → `Translator.DefaultLocale()` → `zh-CN`”确定默认语言。

## 功能：翻译消息与字段显示名

用翻译器覆盖内置校验消息或字段显示名（同名 key 优先）：

```go
_ = tr.Add("zh-CN", "validation.custom.email.email", "请输入正确的邮箱地址")
_ = tr.Add("zh-CN", "validation.attributes.mobile", "手机号")
_ = tr.Add("zh-CN", "validation.required", ":attribute 不能为空")
```

消息按 `validation.custom.<field>.<rule>` → `validation.<rule>` → 内置中英文消息 → 自定义规则兜底消息 → `validation.invalid` 的顺序查找；字段显示名取 `validation.attributes.<field>`，缺省用字段路径。完整顺序与占位符说明见 [docs/validation.md](../validation.md)。

## 功能：接入 web / routing

```go
webCfg.Validator = v
r, err := routing.New(webCfg)
if err != nil {
	return
}
r.Use(web.Locale(tr)) // 按 Accept-Language 设置请求 locale（可选）
```

`routing.New` 会把 `webCfg.Validator` 安装为 gin 的 `binding.Validator`（未传时创建默认校验器）；之后 `ShouldBindJSON`/`BindAndValid` 使用同一套规则与翻译。校验错误映射为 42200 封套，非法 JSON/类型错误映射为 40000，控制器返回的 `BizError` 不受影响。Web 集成示例见 [`examples/http/main.go`](../../examples/http/main.go)。

## 常见问题

- **能用 `validate` tag 吗？** 不能；只读 `binding` tag，与 gin 绑定保持一致。
- **非法用法返回什么？** `Validate` 遇到 nil、非结构体或非法 tag 等 `validator.InvalidValidationError` 时返回普通 error，不是 `*validation.Errors`，不会被当作表单校验错误。
- **自定义规则能在运行期注册吗？** 不支持；在启动阶段完成 `New`/`Register`/`Translator.Add`，之后并发 `Validate` 安全。
- **支持数据库唯一性校验吗？** 不内置；可用自定义规则自行查库。
- **为什么没有挂 `web.Locale` 时语言不是固定中文？** 会按 `WithDefaultLocale` → `Translator.DefaultLocale()`（`APP_LOCALE`）→ `zh-CN` 的顺序选择，不固定为中文。
- **`InstallGin` 可以多处调用吗？** gin 的 `binding.Validator` 是进程级全局变量，进程内只有一个生效；直接使用 `v.Validate`/`v.Errors` 不依赖它。
- **支持除中英文外的内置消息吗？** 不内置；通过 `Translator` 提供对应语言的 `validation.<rule>` 消息即可，否则回退英文/兜底消息。

## 相关链接

- 设计文档：[docs/validation.md](../validation.md)、[docs/i18n.md](../i18n.md)、[docs/web.md](../web.md)、[docs/routing.md](../routing.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/validation/](../../examples/validation/)、[examples/validation/main.go](../../examples/validation/main.go)、[examples/http/main.go](../../examples/http/main.go)
- 手册：[用户开发者使用手册](README.md)、[i18n.md](i18n.md)
