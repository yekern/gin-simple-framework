# captcha 设计（图片验证码 + 行为验证码）

> 状态：已实现｜日期：2026-12-25
> 用法示例：`examples/captcha/main.go`、`examples/captcha/.env.example`
> 包路径：`github.com/yekern/gin-simple-framework/captcha`
> 底层依赖：`github.com/mojocn/base64Captcha`、`github.com/wenlng/go-captcha/v2`、`github.com/wenlng/go-captcha-assets`（仅 `captcha` 包内部使用；业务代码不直接 import）
> 模块装配：不进入 `app` 装配（无 `App.Captcha`）；业务手动 `captcha.New(cfg, app.Cache)` 并把生成/校验挂到路由；`CAPTCHA_*` 仅在 `captcha.ConfigFromEnv` 中读取。示例见 `examples/captcha/`。
> 关联文档：[cache.md](cache.md)、[web.md](web.md)、[routing.md](routing.md)、[configuration.md](configuration.md)

## 一句话

`captcha` 是**可选的人机验证包**：统一 `Captcha` 接口下提供两种一次性挑战——`image`（`base64Captcha`：数字/字符/算术/音频图片）与 `behavior`（`go-captcha`：滑动/拖拽/点选/旋转），挑战答案存放在框架 `cache` 中，`Verify` 以 `cache.Pull` 原子取出并删除，任何一次校验尝试都会消耗挑战。不进入 `app` 装配；不做限流/防刷、前端交互组件、SaaS 验证码或自动登录流程。

## 怎么用

```go
env := config.NewEnv(".env")
webCfg := web.ConfigFromEnv(env)
logCfg := logging.ConfigFromEnv(env)
cacheCfg := cache.ConfigFromEnv(env)
capCfg := captcha.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}

logger, closeLog, err := logging.New(logCfg)
if err != nil {
    return err
}
defer closeLog()

// 验证码存储复用 cache：示例默认 memory；切到 redis/database 需在 Dependencies 注入对应管理器
c, err := cache.Open(cacheCfg, cache.Dependencies{Env: env, Logger: logger})
if err != nil {
    return err
}

cp, err := captcha.New(capCfg, c)
if err != nil {
    return err // 未知 mode/type/behavior_type、非法数值、nil cache
}

r, err := routing.New(webCfg)
if err != nil {
    return err
}
r.Use(web.RequestID())

// 1) 下发挑战：返回 id 与 base64 图片数据
r.GET("/api/captcha", func(ctx *web.Context) (any, error) {
    id, payload, err := cp.Generate(ctx.Request.Context())
    if err != nil {
        return nil, err
    }
    return captchaResponse{ID: id, Payload: payload}, nil
})

// 2) 登录/注册时校验：答案错误或已过期返回业务错误
r.POST("/api/login", func(ctx *web.Context) (any, error) {
    var req loginRequest
    if err := ctx.ShouldBindJSON(&req); err != nil {
        return nil, err
    }
    if !cp.Verify(ctx.Request.Context(), req.CaptchaID, req.CaptchaAnswer) {
        return nil, web.NewBizError(40001, "验证码错误或已过期")
    }
    return loginResponse{Token: "demo-token"}, nil
})
```

响应载荷（`Payload` 带 JSON tag）：

```json
{
  "id": "8f0c...",
  "payload": {
    "mode": "image",
    "image": "data:image/png;base64,..."
  }
}
```

`image` 模式只填 `image`（图片或 `audio` 的音频 data URI）；`behavior` 模式填 `background` 与 `puzzle`（slide/drag）或 `background` 与 `thumb`（click/rotate）。

完整示例见 `examples/captcha/main.go`、`examples/captcha/.env.example`。

## 配置（已确认）

`Config` 零值字段取默认值；`ConfigFromEnv` 读取下列 `CAPTCHA_*` 键。枚举字符串（`CAPTCHA_MODE`/`CAPTCHA_TYPE`/`CAPTCHA_LINES`/`CAPTCHA_BEHAVIOR_TYPE`）去空白并转小写：空串按默认值（不记错），非空非法值记入 `env.Err()` 并回退默认。类型化键（`CAPTCHA_LENGTH`/`CAPTCHA_WIDTH`/`CAPTCHA_HEIGHT`/`CAPTCHA_NOISE_COUNT`/`CAPTCHA_TOLERANCE`/`CAPTCHA_TTL`）的显式空串、解析失败或非正/非法值（`CAPTCHA_NOISE_COUNT` 允许 `0`，负数非法）记入 `env.Err()` 并回退默认。`New` 对直接构造的 `Config` 做同一套校验：空串/零值取默认，未知枚举或负值返回含字段名的错误。

| 配置键 | 默认 | 说明 |
|---|---|---|
| `CAPTCHA_MODE` | `image` | 挑战模式：`image` \| `behavior` |
| `CAPTCHA_TYPE` | `digit` | image 模式的图片类型：`digit` \| `char` \| `math` \| `audio` |
| `CAPTCHA_LENGTH` | `4` | image 模式字符数（audio 为朗读字符数）；必须大于 0 |
| `CAPTCHA_WIDTH` | `120` | image 模式图片宽度（像素）；必须大于 0 |
| `CAPTCHA_HEIGHT` | `40` | image 模式图片高度（像素）；必须大于 0 |
| `CAPTCHA_NOISE_COUNT` | `0` | image 模式干扰字符数；`0` 表示关闭（默认），必须为非负整数 |
| `CAPTCHA_LINES` | `none` | image 模式干扰线：`none` \| `hollow` \| `slime` \| `sine` \| `all` |
| `CAPTCHA_BEHAVIOR_TYPE` | `slide` | behavior 类型：`slide` \| `drag` \| `click` \| `rotate` |
| `CAPTCHA_TOLERANCE` | `5` | behavior 校验容差（像素/角度，`rotate` 按角度）；必须大于 0 |
| `CAPTCHA_TTL` | `120s` | 挑战在 cache 中的有效期（Go duration）；必须大于 0 |

```go
type Config struct {
    Mode         string        // CAPTCHA_MODE，默认 image
    Type         string        // CAPTCHA_TYPE，默认 digit
    Length       int           // CAPTCHA_LENGTH，默认 4
    Width        int           // CAPTCHA_WIDTH，默认 120
    Height       int           // CAPTCHA_HEIGHT，默认 40
    NoiseCount   int           // CAPTCHA_NOISE_COUNT，默认 0（关闭干扰字符）
    Lines        string        // CAPTCHA_LINES，默认 none
    BehaviorType string        // CAPTCHA_BEHAVIOR_TYPE，默认 slide
    Tolerance    int           // CAPTCHA_TOLERANCE，默认 5
    TTL          time.Duration // CAPTCHA_TTL，默认 120s
}

func DefaultConfig() Config
func ConfigFromEnv(env *config.Env) Config
```

- `CAPTCHA_*` 不进入 `app` 装配，不因出现任意 `CAPTCHA_*` 自动启用。
- `ConfigFromEnv` 与 `New` 都对全部 10 个字段做校验（即使当前模式不使用的字段也校验），错误只含键名/字段名不含值。
- 存储驱动不单独配置：沿用 `cache` 的驱动与前缀（`CACHE_DRIVER`/`CACHE_PREFIX`）；示例默认 memory，多实例部署必须使用共享后端（`redis` 或 `database`），并在 `cache.Dependencies` 注入对应管理器（见 [cache.md](cache.md)）。

## 类型与 API

```go
// Payload 是返回给客户端的挑战数据（JSON tag 见下）。
type Payload struct {
    Mode       string `json:"mode"`                 // image | behavior
    Image      string `json:"image,omitempty"`      // image：base64 data URI
    Background string `json:"background,omitempty"` // behavior：主图 base64 data URI
    Puzzle     string `json:"puzzle,omitempty"`     // behavior slide/drag：拼图块 base64 data URI
    Thumb      string `json:"thumb,omitempty"`      // behavior click/rotate：缩略图 base64 data URI
}

// Captcha 是一类验证码挑战的生成与一次性校验接口。
type Captcha interface {
    Generate(ctx context.Context) (id string, p Payload, err error)
    Verify(ctx context.Context, id string, answer string) bool
}

// New 按 cfg.Mode 构造 image 或 behavior 实现；cache 为 nil 返回错误。
func New(cfg Config, c *cache.Cache) (Captcha, error)
```

## 行为规则

### 存储与一次性校验

- 挑战答案写入 `*cache.Cache`（键 `captcha:image:<id>`、`captcha:behavior:<id>`，缓存自身再拼接 `CACHE_PREFIX`），TTL 为 `Config.TTL`；`Generate` 存储失败返回包装错误（不回滚已生成的图片）。
- `Verify` 用 `cache.Pull` 原子取出并删除挑战：
  - 键不存在/已过期/载荷损坏：返回 `false`；
  - 命中后无论答案对错、是否为空或格式畸形，挑战都已删除，不能重试/重放；
  - 并发校验同一 `id` 只有一个成功（`Pull` 原子性保证；`memory`/`redis`/`database`/`file` 的 `Pull` 实现）。
- `id` 为空直接返回 `false`（不访问缓存）。
- 缓存读错误按未命中处理（`cache` 内部记录错误日志），`Verify` 不返回 error。
- 缓存值：image 为答案字符串；behavior 为 `behaviorAnswer` 结构（JSON，由 `cache.Put`/`cache.Pull` 泛型编码，不手写 JSON）。

### 图片模式（image）

- 用 `base64Captcha.Driver` 直接生成：`GenerateIdQuestionAnswer()` 取 id/content/answer，`DrawCaptcha(content)` 取图片，`EncodeB64string()` 得 data URI，然后 `cache.Put(ctx, ...)` 存答案；不使用 `base64Captcha.Captcha` 自带 Store（避免其 `context.Background()` 丢失请求上下文）。
- 可读字体：`digit`/`char`/`math` 统一使用内嵌 `wqy-microhei.ttc` 字体，不使用 `base64Captcha` 的装饰字体集或像素数字字体（`DriverDigit` 的 80 噪点、贯穿线与波浪扭曲会让文字难以辨认）。
- 类型映射：`digit` → `NewDriverString(height, width, NoiseCount, lineOptions, length, "0123456789", nil, nil, imageFonts)`（仅数字，使用完整 0-9 字符集，不由 `base64Captcha.TxtNumbers` 提供，因其缺少 `5`）；`char` → `NewDriverString(height, width, NoiseCount, lineOptions, length, TxtNumbers+TxtAlphabet, nil, nil, imageFonts)`；`math` → `NewDriverMath(height, width, NoiseCount, lineOptions, nil, nil, imageFonts)`；`audio` → `NewDriverAudio(length, "en")`。
- 干扰控制：`NoiseCount` 透传为驱动的文本噪声字符数（默认 `0` 关闭）；`Lines` 映射为 `ShowLineOptions`：`none`=0、`hollow`=空心线、`slime`=粘连线、`sine`=正弦线、`all`=三者组合。默认值保持最清晰，按需调大干扰。
- 答案比较：两侧 `TrimSpace` 后转小写，非空且 `subtle.ConstantTimeCompare` 相等才通过（与 `base64Captcha` 的大小写不敏感语义一致）。

### 行为模式（behavior）

- 资源：`go-captcha-assets` 的 `imagesv2`（背景图）、`tiles`（拼图块）、`fzshengsksjw`（字体）在包内用 `sync.Once` 只加载一次，只读共享；加载失败在 `New` 返回错误（错误含资源名）。不访问网络。
- 按 `BehaviorType` 构造：`slide`（`slide.NewBuilder(slide.WithEnableGraphVerticalRandom(true))` + `Make()`）、`drag`（同 builder + `MakeDragDrop()`）、`click`（`click.NewBuilder`）、`rotate`（`rotate.NewBuilder`）；每次 `Generate` 用 `crypto/rand` 生成 16 字节 hex 作为 `id`，把预期答案写入缓存并返回图片 data URI。
- 答案格式与校验（容差 `Tolerance`）：
  - `slide`：`x` 或 `x,y`；只给 `x` 时 `y` 取预期值；用 `slide.Validate(x, y, targetX, targetY, tolerance)`；
  - `drag`：必须 `x,y` 两个坐标；
  - `click`：有序点击中心 `x0,y0,x1,y1,...`，数量必须等于目标点数；逐点用 `click.Validate(x, y, dot.X, dot.Y, dot.Width, dot.Height, tolerance)`；
  - `rotate`：整数角度；服务端存初始旋转角 `targetAngle`，客户端提交回正角度 `360 - targetAngle` 附近的值；校验调用 `rotate.Validate(angle, targetAngle, tolerance)`，要求 `angle + targetAngle` 落在 `[360 - tolerance, 360 + tolerance]` 内（负角度或取模后的等价角度不被接受）。
- 答案解析失败（非数字、坐标个数不对、空串）均为校验失败并消耗挑战。

## 实现来源（复用 axon-framework 评估）

参考实现：`/Users/maple/Code/axon-framework/captcha/`（`captcha.go`、`image.go`、`behavior.go` 及测试）。

| axon 部分 | 结论 | 本仓库适配 |
|---|---|---|
| `Captcha` 接口、`Payload`、模式分发、默认 TTL | 可直接复用 | 模块路径改为 `github.com/yekern/gin-simple-framework`；`Payload` 增加 JSON tag（示例/封套直接序列化） |
| `image.go` 驱动映射与答案比较 | 逻辑复用 | 缓存依赖 `CacheInterface`/`FetchAndDelete`/`KeyPrefix*` → 当前 `*cache.Cache` + `cache.Put[string]`/`cache.Pull[string]`；改为 driver 直接生成以传递 `ctx`；键常量改为包内 `captcha:` 前缀 |
| `behavior.go` 资产加载、四种行为生成与坐标校验、`parsePoint`/`verifyClick`/`newCaptchaID` | 可直接复用 | 缓存改为 `*cache.Cache` + `cache.Put[behaviorAnswer]`/`cache.Pull[behaviorAnswer]`；资源加载失败错误保留 |
| `captcha_test.go` / `behavior_test.go` / `review_ttl_test.go` | 用例意图复用 | 改依赖当前 `cache`（memory/miniredis）并补 TTL、并发、构造校验用例 |
| `config.CaptchaConfig`（TOML）与 `app_captcha.go`（自动装配） | 不直接复用 | 改为 `captcha.Config` + `CAPTCHA_*` 环境变量；按本仓库约定不进入 `app` 装配 |

新增直接依赖（`go.mod`/`go.sum`）：`github.com/mojocn/base64Captcha v1.3.8`、`github.com/wenlng/go-captcha/v2 v2.0.5`、`github.com/wenlng/go-captcha-assets v1.0.7`（传递依赖 `github.com/golang/freetype`、`golang.org/x/image`）。`go-captcha-assets` 内嵌图片/字体资源，编译产物体积会增加，属行为验证码的既定成本。

## 文件布局

```text
captcha/
├── captcha.go    // Captcha 接口、Payload、Config、DefaultConfig、ConfigFromEnv、New、默认值/校验
├── image.go      // image 模式：driver 映射、Generate、Verify、answersMatch、键前缀
├── behavior.go   // behavior 模式：资产加载、四种类型构造、Generate、Verify、坐标解析与校验、id 生成
└── *_test.go     // 配置/图片/行为/一次性/并发/TTL/构造错误
```

示例：`examples/captcha/main.go`、`examples/captcha/.env.example`。依赖：`go.mod`/`go.sum` 新增上述 3 个直接依赖。

## 边界与不做

- 不进入 `app` 装配，不提供 `App.Captcha`；`CAPTCHA_*` 仅在 `ConfigFromEnv` 中读取，汇总见 [configuration.md](configuration.md)。
- 不做限流/防刷/自动封禁（配合限流中间件由业务实现）；不做挑战 ID 与用户/IP 的绑定。
- 不做 SaaS 验证码（极验/阿里云/腾讯天御等）；接口可扩展但本期不实现第三种模式。
- 不做前端组件/JS SDK；不校验客户端坐标合法性（仅服务端容差判断）；不在服务端日志记录答案或图片 base64。
- 不做多实例状态同步（挑战状态完全在 `cache`，共享后端即共享挑战）；不做自动清理（依赖 cache TTL）。
- 不做“校验失败可重试”：任何一次 `Verify` 尝试都会删除挑战，失败后客户端必须重新获取。

## 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 配置与构造 | `DefaultConfig` 默认值；`ConfigFromEnv` 读取 10 个 `CAPTCHA_*` 键：枚举空串取默认，非法枚举报错回退；类型化键空串/解析失败/非正或负值报错回退（`CAPTCHA_NOISE_COUNT` 允许 `0`）；`New` 拒绝 nil cache、未知 mode/type/lines/behavior_type、负值并返回含字段的错误；空串/零值取默认；两种入口都校验全部 10 个字段 | `go test -count=1 -v ./captcha -run '^TestConfig$'` |
| 图片模式 | digit/char/math/audio 均能 `Generate`：返回非空 id、`Payload.Mode=="image"`、`Image` 为 data URI（digit/char/math 为图片，audio 为音频）；答案存入 `captcha:image:<id>`；驱动使用 `wqy-microhei.ttc` 字体，digit 字符集仅数字，`NoiseCount`/`Lines` 透传到驱动 `NoiseCount`/`ShowLineOptions` | `go test -count=1 -v ./captcha -run '^TestImage$'` |
| 行为模式 | slide/drag/click/rotate 均能 `Generate`：`Mode=="behavior"`；slide/drag 返回 `Background`+`Puzzle`，click/rotate 返回 `Background`+`Thumb`；预期答案写入 `captcha:behavior:<id>` | `go test -count=1 -v ./captcha -run '^TestBehavior$'` |
| 校验与答案格式 | 正确答案通过；图片答案大小写不敏感+去空白；slide 接受裸 x、drag 必须 x,y、click 坐标个数与顺序、rotate 角度；容差内通过/超容差拒绝；未知 id、畸形答案、空答案失败；过期（miniredis `FastForward`）失败 | `go test -count=1 -v ./captcha -run '^TestVerify$'`；`go test -count=1 -v ./captcha -run '^TestTTL$'` |
| 一次性与并发 | 同一挑战校验成功一次后重放失败；错误/空答案也消耗挑战；memory 与 redis（miniredis）后端并发 16 次校验只有 1 次成功；并发安全通过 `-race` | `go test -count=1 -v ./captcha -run '^TestOneTime$'`；`go test -race -count=1 ./captcha -run '^TestAtomic$'` |
| 示例构建 | `examples/captcha/main.go` 可编译 | `go build -o /dev/null ./examples/captcha` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-09 全部采用默认值）。

| ID | 默认决策 |
|---|---|
| Q-01 | 独立 `captcha` 包，不进入 `app` 装配；接口 `Captcha{Generate(ctx)(id,Payload,error); Verify(ctx,id,answer)bool}`；入口 `captcha.New(Config, *cache.Cache) (Captcha, error)` |
| Q-02 | 双模式：`image`（base64Captcha：digit/char/math/audio）与 `behavior`（go-captcha：slide/drag/click/rotate）；`Payload` 带 JSON tag（mode/image/background/puzzle/thumb，omitempty） |
| Q-03 | 配置键 `CAPTCHA_MODE`(image)、`CAPTCHA_TYPE`(digit)、`CAPTCHA_LENGTH`(4)、`CAPTCHA_WIDTH`(120)、`CAPTCHA_HEIGHT`(40)、`CAPTCHA_NOISE_COUNT`(0)、`CAPTCHA_LINES`(none)、`CAPTCHA_BEHAVIOR_TYPE`(slide)、`CAPTCHA_TOLERANCE`(5)、`CAPTCHA_TTL`(120s)；枚举空串取默认、非空非法记 `env.Err()` 回退；类型化键空串/解析失败/非正或负值记 `env.Err()` 回退（`NOISE_COUNT` 允许 0）；`New` 同规则校验直接构造的 Config（全部 10 字段都校验） |
| Q-04 | 存储复用 `cache.Cache`，键 `captcha:image:<id>`/`captcha:behavior:<id>`（cache 前缀自动生效）；`Verify` 用 `cache.Pull` 原子取出并删除；任何尝试都消耗挑战；多实例依赖共享 cache 后端 |
| Q-05 | 答案协议：image 去空白+大小写不敏感+常量时间比较；slide `x` 或 `x,y`、drag `x,y`、click `x0,y0,...` 有序、rotate 整数角度；默认容差 5；失败/畸形答案同样消费挑战 |
| Q-06 | behavior 资产由 `go-captcha-assets` 内嵌并 `sync.Once` 只加载一次；加载失败 `New` 报错；不访问网络；不记录答案/图片到日志 |
| Q-07 | 新增直接依赖 `base64Captcha v1.3.8`、`go-captcha/v2 v2.0.5`、`go-captcha-assets v1.0.7`；仅 `captcha` 包内部使用，业务与示例只引用本项目 `captcha` 包 |
| Q-08 | 不做 SaaS 验证码、限流/防刷、挑战与用户/IP 绑定、前端组件、失败重试、自动清理；`CAPTCHA_*` 不触发 `app` 自动装配 |
| Q-09 | 图片模式统一使用内嵌 `wqy-microhei.ttc` 字体（digit 用 `DriverString` 与完整 `0-9` 字符集，char 用 `DriverString` 数字+字母，math 用 `DriverMath`）；干扰由 `CAPTCHA_NOISE_COUNT`（默认 0）与 `CAPTCHA_LINES`（默认 none）控制；不暴露像素字体倾斜/噪点参数，不支持自定义外部字体文件 |
