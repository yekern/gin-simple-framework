# validation 设计（表单/结构体校验 + 错误翻译）

> 状态：草稿｜日期：2026-12-22
> 用法示例：`examples/validation/main.go`
> 包路径：`github.com/yekern/gin-simple-framework/validation`
> 关联文档：[web.md](web.md)、[i18n.md](i18n.md)、[config.md](config.md)

## 一句话

基于 `go-playground/validator/v10` 的结构体校验封装：使用 gin 相同的 `binding` tag，内置 `mobile`（中国大陆手机号）、`id_card`（18 位身份证）规则，支持 `Register` 自定义规则；错误按 json 字段名输出（嵌套 `a.b`、数组 `items[0].name`），通过注入的 `i18n.Translator` + 内置 zh-CN/en 默认消息翻译；既可独立 `v.Validate(ctx, &req)` 用在非 HTTP 场景，也通过 `InstallGin` 把引擎挂到 gin 的 `binding.Validator`，web 的 `ShouldBindJSON` / `BindAndValid` 自动走同一套规则与翻译（替代原 `web.InitValidator`）。

## 怎么用

### 业务结构体（与 gin 绑定共用）

```go
type CreateUserReq struct {
    Username string `json:"username" binding:"required,username_safe"`
    Email    string `json:"email" binding:"required,email"`
    Mobile   string `json:"mobile" binding:"required,mobile"`
    Password string `json:"password" binding:"required,min=8"`
    Age      int    `json:"age" binding:"gte=18,lte=120"`
}
```

### 独立校验（非 HTTP：console / queue / service）

```go
tr, err := i18n.New(appCfg.Locale, appCfg.FallbackLocale)
if err != nil {
    return err
}

v, err := validation.New(validation.WithTranslator(tr)) // 不传 translator 时用内置 zh-CN/en 消息
if err != nil {
    return err
}

// 自定义规则 + 兜底消息（翻译器里 validation.<tag> 存在时优先）
if err := v.Register("username_safe", func(fl validator.FieldLevel) bool {
    s, ok := fl.Field().Interface().(string)
    return ok && usernameRe.MatchString(s)
}, "用户名只能包含字母、数字和下划线"); err != nil {
    return err
}

ctx := i18n.WithLocale(context.Background(), "zh-CN")
err = v.Validate(ctx, &CreateUserReq{
    Username: "tom_123",
    Email:    "tom@example.com",
    Mobile:   "12345",
    Password: "12345678",
    Age:      20,
})
var verrs *validation.Errors
if errors.As(err, &verrs) {
    // verrs.Error() == "mobile: 手机号格式不正确"
    // verrs.Fields[0] == {Field:"mobile", Rule:"mobile", Param:"", Message:"手机号格式不正确"}
}

// 同一份数据切英文
err = v.Validate(i18n.WithLocale(context.Background(), "en"), req)
// err.Error() == "mobile: must be a valid mobile number"
```

### Web 接入

```go
tr, err := i18n.New(appCfg.Locale, appCfg.FallbackLocale)
if err != nil {
    return err
}
// 应用自定义消息（可选；覆盖 validation 内置消息或补充 validation.attributes.<field>）
_ = tr.Add("zh-CN", "validation.custom.mobile.required", "手机号不能为空")
_ = tr.Add("zh-CN", "validation.attributes.mobile", "手机号")

v, err := validation.New(validation.WithTranslator(tr))
if err != nil {
    return err
}
if err := v.Register("username_safe", validateUsername, "用户名只能包含字母、数字和下划线"); err != nil {
    return err
}

webCfg := web.ConfigFromEnv(env)
webCfg.Validator = v // routing.New 会把它挂到 gin binding.Validator；nil 时 routing.New 创建一个默认 validator
r, err := routing.New(webCfg)
if err != nil {
    return err
}
r.Use(web.Locale(tr)) // 按 Accept-Language 设置请求 locale（可选；不挂则始终用默认 locale）

// 控制器两种写法都自动翻译：
func CreateUser(c *web.Context) (any, error) {
    var req CreateUserReq
    if err := c.ShouldBindJSON(&req); err != nil {
        return nil, err // Wrap → Fail：ValidationErrors → 42200 + 翻译后的 msg
    }
    // 或 if !c.BindAndValid(&req) { return nil, nil } （BindAndValid 已写响应）
    return UserResp{UserID: 1001, Username: req.Username}, nil
}
```

`validation.InstallGin(v)` 也可以在 `routing.New` 之外单独调用（例如只用 gin 不用 routing 包）：

```go
if err := validation.InstallGin(v); err != nil { ... }
```

响应示例：

```json
{"code":42200,"msg":"username: 不能为空; mobile: 手机号格式不正确","data":null}
```

## 配置

validation 没有自己的环境变量：

- 默认语言判定顺序：请求 context 的 locale（`web.Locale`/`i18n.WithLocale`）→ 显式 `WithDefaultLocale(loc)`（若设置）→ `Translator.DefaultLocale()`（即 `APP_LOCALE`，传入 `i18n.New`）→ `zh-CN`；
- 回退语言：`APP_FALLBACK_LOCALE`（默认 `en`）由 `i18n.Translator` 处理；
- `examples/http`、`examples/validation`、`examples/app` 统一接线：`AppFromEnv(env)` 取 locale → `i18n.New(app.Locale, app.FallbackLocale)` → `validation.New(WithTranslator(tr), WithDefaultLocale(app.Locale))`（两者值一致；只传 Translator 时也等价于使用 `APP_LOCALE`）；
- 校验规则和消息在启动阶段注册完成（`New` / `Register` / `Translator.Add`）；服务运行期间不增减规则。

## 类型与 API

```go
type Validator struct { /* validator/v10 引擎、translator、defaultLocale、自定义规则兜底消息 */ }

type Option func(*options)
func WithTranslator(t *i18n.Translator) Option // 错误消息走 Translator；nil 等价不传
func WithDefaultLocale(locale string) Option   // 显式设置无请求 locale 时的默认语言；未设置时取 Translator.DefaultLocale()，再缺省 zh-CN；空串用 zh-CN

func New(opts ...Option) (*Validator, error)
// 创建引擎：tag name = "binding"（与 gin 一致）；内置 mobile / id_card；TagNameFunc 取 json tag

func (v *Validator) Register(tag string, fn validator.Func, fallbackMessage string) error
// 注册自定义规则；tag 匹配 ^[a-z][a-z0-9_]*$；不能与内置/已注册 tag 重名；fn nil 报错；
// fallbackMessage 为翻译器/内置消息都缺失时的兜底说明（可为空）

func (v *Validator) Validate(ctx context.Context, value any) error
// 执行校验：成功返回 nil；校验失败返回 *Errors（按 ctx locale 翻译后的消息）；
// 非法用法（nil、非 struct/指向 struct 的指针、非法 tag 等 validator.InvalidValidationError）返回普通 error

func (v *Validator) Struct(value any) error
// 只执行规则，不翻译：返回原始 validator.ValidationErrors（内部 / 高级用法）

func (v *Validator) Errors(ctx context.Context, err error) (*Errors, bool)
// 把校验错误翻译成 *Errors；接受 validator.ValidationErrors 或已是 *Errors；其它 error 返回 (nil,false)

// 挂到 gin binding.Validator（实现 binding.StructValidator）；进程全局，只能有一个生效
func InstallGin(v *Validator) error

// 包级便捷：使用 InstallGin 安装的 validator；尚未安装时懒创建默认 validator
func Translate(ctx context.Context, err error) (*Errors, bool)

type Errors struct {
    Fields []FieldError
}
type FieldError struct {
    Field   string // json 字段名路径：address.city、items[0].name；无 json tag 用 Go 字段名
    Rule    string // binding 规则名，如 required、email、mobile、min
    Param   string // 规则参数值，如 min=8 → "8"；oneof → "a b"；无参数为空
    Message string // 当前 locale 的说明（不含字段前缀）
}
func (e *Errors) Error() string // 逐条 "Field: Message"，用 "; " 连接（按字段/规则顺序）
```

说明：

- **tag 名固定为 `binding`**，与 gin 默认绑定一致，同一个结构体既能给 `ShouldBindJSON`/`ShouldBind` 用，也能给 `v.Validate` 用；不读 `validate` tag。
- **字段名**：`TagNameFunc` 取 `json` tag 名（逗号前；`-` 或空则用 Go 字段名）；嵌套/数组路径由字段路径转换而来，数组元素用 `[i]`。
- **错误消息结构**：`FieldError.Message` 是纯说明（如 `不能为空`、`手机号格式不正确`），`Errors.Error()` 拼接为 `字段: 说明`，与 web 现有响应格式兼容。
- **`Translate` 的 active validator**：`InstallGin` 是全球生效的（gin 的 `binding.Validator` 是包级变量），因此进程内只保留一个 active validator；`validation.Translate` 用它翻译。直接使用 `v.Validate`/`v.Errors` 不依赖 active。

### 内置规则

| 规则 | 说明 |
|---|---|
| `mobile` | 中国大陆手机号：`^1[3-9]\d{9}$` |
| `id_card` | 18 位身份证：前 17 位数字 + 校验位（数字或 `X`/`x`，ISO 7064:1983.MOD 11-2 校验），出生日期合法（1900-01-01 到当前日期） |
| 其它 | 直接使用 validator/v10 内置规则（`required`、`email`、`min`、`max`、`len`、`oneof`、`gt`/`gte`/`lt`/`lte`、`numeric`、`url`、`uuid` 等） |

### 自定义规则

```go
func validateUsername(fl validator.FieldLevel) bool {
    s, ok := fl.Field().Interface().(string)
    if !ok {
        return false
    }
    return usernameRe.MatchString(s)
}

err := v.Register("username_safe", validateUsername, "用户名只能包含字母、数字和下划线")
```

- `fn` 为 go-playground 的 `validator.Func`（`validator.FieldLevel`），可使用规则参数（如 `username_safe=6` 通过 `fl.Param()` 读）；
- `Register` 失败情况：空 tag、tag 不以小写字母开头、含非法字符、与内置（含 `mobile`/`id_card`）或已注册规则重名、fn 为 nil；
- 注册应在启动阶段完成；之后并发调用 `Validate` 安全，运行期间不要 `Register`。

### 消息查找顺序

对每个字段错误（字段 `field` = json 路径，规则 `rule`，规则参数 `param`）：

1. `Translator`（如果注入）中 `validation.custom.<field>.<rule>`（字段级、规则级自定义消息）；
2. `Translator` 中 `validation.<rule>`；
3. validator 内置默认消息表（按请求 locale；`zh-CN` / `en`）：`validation.<rule>`；
4. `Register` 时给该自定义规则传的 `fallbackMessage`（内置规则为空）；
5. 通用兜底 `validation.invalid`（中文 `格式不正确` / 英文 `is invalid`）。

字段显示名（用于 `:attribute` 占位符和可选的自定义消息）：

1. `Translator` 中 `validation.attributes.<field>`；
2. 字段本身（json 字段名 / 路径）。

- 查 `Translator` 用 `Lookup(locale, key)`，先 requested locale 再 fallback locale；找不到才进入下一层，因此内置默认表和 `fallbackMessage` 始终能兜底；
- 占位符：`:attribute` = 字段显示名；`:param` = `FieldError.Param`；规则参数名占位符（如 `:min`、`:max`、`:len`、`:gte`、`:lte`、`:gt`、`:lt`）对对应规则也会提供，值同 `param`；
- 内置默认消息（zh-CN）：`required` → `不能为空`；`email` → `邮箱格式不正确`；`min` → `长度不能少于 :min`；`max` → `长度不能超过 :max`；`len` → `长度必须为 :len`；`oneof` → `必须是 :param 之一`；`gt`/`gte`/`lt`/`lte` → `必须大于/大于等于/小于/小于等于 :param`；`numeric` → `必须是数字`；`url` → `URL 格式不正确`；`uuid` → `UUID 格式不正确`；`mobile` → `手机号格式不正确`；`id_card` → `身份证号格式不正确`；`invalid` → `格式不正确`；
- 内置英文（en）：`required` → `is required`；`email` → `must be a valid email address`；`min` → `must be at least :min characters`；`max` → `must be at most :max characters`；`len` → `must be exactly :len characters`；`oneof` → `must be one of :param`；`gt`/`gte`/`lt`/`lte` → `must be greater than/… :param`；`numeric` → `must be a number`；`url` → `must be a valid URL`；`uuid` → `must be a valid UUID`；`mobile` → `must be a valid mobile number`；`id_card` → `must be a valid ID card number`；`invalid` → `is invalid`；
- 自定义规则没有内置消息，按上述 1→2→4→5 查找；如果 `Translator` 中没有 `validation.<tag>` 且有 `fallbackMessage`，返回它。

### 非校验错误（格式 / 绑定失败）

`validation.Translate`/`v.Errors` 只处理校验错误（`validator.ValidationErrors` / `*Errors`）；以下错误返回 `(nil, false)`，由 web 的绑定错误分类映射为业务码 `40000`（`请求参数格式错误`）：

- 非法 JSON：`json.SyntaxError`、`json.UnmarshalTypeError`、`io.EOF`、`io.ErrUnexpectedEOF`；
- query/path/form 绑定时的类型转换错误（`strconv` 解析错误等）。

`v.Validate` 遇到 `validator.InvalidValidationError`（比如传 nil、传非结构体、非法的 `binding` tag 语法）时直接返回普通 error（不是 `*Errors`），不当作表单错误。

### 与 web 的集成

- `routing.New(cfg)`（`cfg` 为 `web.Config`）：
  - `cfg.Validator == nil` → 调 `validation.New()` 创建默认 validator（内置规则、zh-CN 默认消息）；
  - 调 `validation.InstallGin(cfg.Validator)`，使 gin 的 `ShouldBindJSON`/`ShouldBind` 使用该引擎（`binding` tag、自定义规则、json 字段名）；
  - 失败（仅 nil 等配置问题）返回 error。
- `web.Context.BindAndValid(req)`：`ShouldBind(req)` 失败 → 校验错误 `validation.Translate` → `BizError{42200, verrs.Error()}`；格式错误 → `BizError{40000, "请求参数格式错误"}`；`Fail` 后返回 false；成功返回 true。
- `Wrap` 返回的 error（包括控制器里 `return nil, err` 的 `ShouldBindJSON` 错误）在 `Fail` 中用同样的分类：校验错误 42200；绑定格式错误 40000；其余走现有 BizError/未知错误逻辑；
- `web.Locale(tr)` 中间件：读 `Accept-Language`，`tr.ResolveAcceptLanguage` 得到 locale，写 `i18n.WithLocale` 到 `c.Request.Context()`；不挂该中间件时用上面“默认语言判定顺序”（`WithDefaultLocale` → `Translator.DefaultLocale()`/APP_LOCALE → zh-CN），不是固定 zh-CN；
- 不再提供 `web.InitValidator` / `web.RegisterValidation` / `web.TranslateValidError`；迁移到 `validation.New` / `validation.InstallGin` / `validation.Translate`（旧入口删除，不留别名）。

## 文件布局

```text
validation/
├── validation.go // Validator、Option、New、Register、Validate、Struct、Errors、InstallGin、Translate
├── messages.go   // 内置 zh-CN / en 消息表、占位符参数、消息查找
├── rules.go      // mobile、id_card 规则
└── *_test.go
```

示例：`examples/validation/main.go`；web 集成示例见 `examples/http/main.go`。

## 边界与不做

- 不重写校验引擎：规则全部基于 `go-playground/validator/v10`；不解析 JSON 树做字段级表单校验，也不提供 Laravel 式 `validate(field, rules)` 运行期 DSL；
- tag 固定 `binding`；不支持同时读取 `validate` tag，不做结构体字段标签以外的规则定义（自定义规则用 `Register`）；
- 不支持跨字段依赖以外的自定义错误对象（validator/v10 自带的 `eqfield`、`required_if` 等仍可用）；
- 不做文件/上传字段校验、条件必填 DSL 扩展、异步校验、数据库唯一性校验（用自定义规则自行查库）；
- 不做多语言消息热更新、不内置除 zh-CN/en 外的语言（其他 locale 通过 `Translator` 提供 `validation.<rule>` 消息即可，否则回退英文）；
- 不做 gin 以外的 HTTP 框架绑定适配（其它框架可直接用 `v.Validate(ctx, &req)`）；
- 不保留旧 `web.InitValidator` 等入口；`web` 只负责把校验错误映射到 42200/40000 响应码。

## 验收

| 场景 | 预期 | 测试（计划） |
|---|---|---|
| 规则与标签 | `binding` tag 生效；自定义 `json` 字段名用于错误路径（嵌套 `a.b`、数组 `items[0].name`）；无 json tag 回退 Go 字段名；`mobile`/`id_card` 合法与非法值（校验位、出生日期、大小写 x）；`id_card` 非法日期拒绝 | `go test ./validation -run TestRules` |
| 校验与错误结构 | `Validate` 合法返回 nil；失败返回 `*Errors`，`Fields` 含 Field/Rule/Param/Message；`Errors.Error()` 按 `字段: 说明`、`; ` 连接；多个字段错误顺序稳定；`Struct` 返回原始 `validator.ValidationErrors`；`InvalidValidationError`（nil/非结构体/坏 tag）返回普通 error | `go test ./validation -run TestValidate` |
| 自定义规则 | `Register("username_safe", fn, msg)` 生效；重复注册、覆盖内置规则、非法 tag、nil fn 返回 error；自定义规则消息按 Translator→内置→fallbackMessage→通用兜底 查找；带参数规则 `fl.Param()` 可用 | `go test ./validation -run TestRegister` |
| 消息查找与占位符 | Translator 的 `validation.custom.<field>.<rule>` 优先于 `validation.<rule>` 优先于内置默认；`validation.attributes.<field>` 覆盖 `:attribute`；`:min`/`:max`/`:len`/`:param` 替换；缺 key 回退 fallback locale 再到内置默认/fallbackMessage；zh-CN 与 en 输出正确 | `go test ./validation -run TestMessages` |
| i18n 集成 | 注入 Translator 后 `Validate(i18n.WithLocale(ctx,"en"))` 输出英文；无 Translator 且未设 `WithDefaultLocale` 时默认 zh-CN；注入 Translator 未设 `WithDefaultLocale` 时默认取 `Translator.DefaultLocale()`（`APP_LOCALE`）；显式 `WithDefaultLocale` 覆盖无 ctx 时的默认；Translator 缺 key 不 panic 且回退默认消息；`Lookup` 不到时走内置表 | `go test ./validation -run TestI18n` |
| Gin 集成 | `InstallGin(v)` 后 gin `ShouldBindJSON` 使用该引擎（自定义规则与 `binding` tag、json 字段名）；`Translate` 使用 active validator 输出翻译消息；`InstallGin(nil)` 报错；不安装时 `Translate` 懒创建默认 validator 可用；`routing.New(cfg)` 自动安装配置的 validator（nil 用默认） | `go test ./validation -run TestGin`、`go test ./routing -run TestValidatorWiring` |
| Web 错误映射 | `ShouldBindJSON`/`BindAndValid`：校验失败 42200 + 翻译 msg；非法 JSON/空 body/类型错误 40000；控制器返回 BizError 不受影响；`web.Locale(tr)` 按 `Accept-Language` 切换校验消息；不带 Locale 中间件时按默认判定顺序（WithDefaultLocale → Translator default → zh-CN） | `go test ./web -run TestValidation`、`TestLocale` |

## 待确认（默认值）

| 项 | 默认 |
|---|---|
| 包名/文档 | `validation`（`docs/validation.md`）；校验引擎 `go-playground/validator/v10` |
| tag | `binding`（与 gin 一致）；不读 `validate`；字段名取 `json` tag，回退 Go 字段名 |
| 内置规则 | `mobile`（`^1[3-9]\d{9}$`）、`id_card`（18 位 + 校验位 + 出生日期）；其余用 validator/v10 内置规则 |
| 错误结构 | `*Errors{Fields []FieldError}`；`FieldError{Field, Rule, Param, Message}`；`Error()` = `字段: 说明` 用 `; ` 拼接 |
| 消息来源 | `Translator`（`validation.custom.<field>.<rule>` → `validation.<rule>`）→ 内置 zh-CN/en 默认 → 自定义规则 fallbackMessage → `validation.invalid`；`:attribute` 可取 `validation.attributes.<field>` |
| 默认语言 | 优先级：请求 ctx locale → 显式 `WithDefaultLocale` → `Translator.DefaultLocale()`（APP_LOCALE）→ `zh-CN`；回退语言由 i18n 的 `APP_FALLBACK_LOCALE` 处理；web 提供 `web.Locale(tr)` 中间件 |
| 与 web/routing 关系 | `web.Config.Validator` 可选；`routing.New` 创建默认或安装传入 validator；`web.BindAndValid`/`Wrap`/`Fail` 走 `validation.Translate`；删除 `web.InitValidator`/`RegisterValidation`/`TranslateValidError` |
| 错误分类 | 校验错误 42200（消息为 `Errors.Error()`）；JSON/类型/空 body 格式错误 40000；`InvalidValidationError` 作为普通 error 不进 42200 |
| 自定义规则 | `Register(tag, fn, fallbackMessage)`；启动阶段注册；重名/非法 tag/nil fn 报错；运行期不支持增删 |
| i18n | 通过 `validation.WithTranslator(tr)` 注入；默认内置消息表不写回 Translator，Translator 同名 key 优先；web 提供 `web.Locale(tr)` 中间件 |
| 不做 | 重写规则引擎、validate tag、运行期 DSL、上传/文件校验、数据库唯一性规则、除 zh-CN/en 外的内置语言 |
