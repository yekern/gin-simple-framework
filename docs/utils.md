# utils 设计（str 字符串 / collection 切片与 map / cast 类型转换 / datetime 时间）

> 状态：已确认｜日期：2026-12-23
> 用法示例：`examples/utils/main.go`
> 包路径：`github.com/yekern/gin-simple-framework/str`、`github.com/yekern/gin-simple-framework/collection`、`github.com/yekern/gin-simple-framework/cast`、`github.com/yekern/gin-simple-framework/datetime`
> 阶段：按默认决策确认（Q-01～Q-06 全部采用默认值）；任务见 [`docs/tasks.md`](tasks.md) T56–T59

## 一句话

给业务代码补一组标准库没有、但写业务天天要用的纯函数工具：`str` 做命名风格转换、按 rune 截断、脱敏、随机串与 slug；`collection` 在泛型 `slices`/`maps` 基础上补保序去重、差集/交集、分块、过滤/映射、分组/索引/提取与 map 挑选/合并；`cast` 做严格类型转换，失败返回 `ErrConvert` 包装的 error，不静默返回零值；`datetime` 做常用日期时间格式化、按显式时区解析与日/周/月边界计算。四个包全部只依赖标准库，无包级可变状态，函数不修改入参。

## 怎么用

```go
// 命名风格：接口字段 camel、数据库列 snake、URL kebab
field := str.LowerCamel("user_profile") // userProfile
column := str.Snake("HTTPServer")       // http_server
route := str.Kebab("UserProfile")       // user-profile

// 展示与安全：按 rune 截断、脱敏、随机码、URL slug
summary := str.Limit("这是一段很长的业务摘要文本", 6, "…")
phone := str.Mask("13800138000", 3, 4, "*") // 138****8000
code := str.Random(6)
slug := str.Slug("Hello, Gin Framework!") // hello-gin-framework

// 切片：保序去重、分组、按 key 索引、提取列
users := []User{{1, "Tom", "admin"}, {2, "Jerry", "member"}, {3, "Spike", "member"}}
ids := collection.Unique([]int{1, 2, 2, 3})                // [1 2 3]
byRole := collection.GroupBy(users, func(u User) string { return u.Role })
index := collection.KeyBy(users, func(u User) int { return u.ID })
names := collection.Pluck(users, func(u User) int { return u.ID }, func(u User) string { return u.Name })

// map：挑选/剔除/合并，返回新 map，不修改入参
hostPort := collection.Pick(cfg, "host", "port")
merged := collection.Merge(collection.Omit(cfg, "debug"), map[string]string{"port": "9090"})

// 类型转换：严格返回 (值, error)，失败用 errors.Is(err, cast.ErrConvert) 判断
port, err := cast.ToInt("8080")               // 8080
timeout, err := cast.ToDuration("10s")        // 10s
nums, err := cast.ToIntSlice([]any{"1", 2.0}) // [1 2]

// 时间：解析必须显式传应用时区；格式化使用 t 自身 location（跨时区展示先 t.In(loc)）
loc, _ := time.LoadLocation(appCfg.Timezone) // APP_TIMEZONE，默认 Asia/Shanghai
dayStart, err := datetime.ParseDate("2026-12-23", loc)
dayEnd := datetime.EndOfDay(dayStart)               // 2026-12-23 23:59:59.999999999 +08:00
weekStart := datetime.StartOfWeek(dayStart)         // 2026-12-21（周一）00:00:00 +08:00
text := datetime.FormatDate(dayStart)               // 2026-12-23
```

完整示例见 `examples/utils/main.go`（模块实现前该示例不可编译，属于本仓先示例后实现的流程）。

## 类型与 API

### `str`（`str/str.go`）

```go
func Snake(s string) string      // UserProfile / userProfile / user-profile → user_profile；HTTPServer → http_server
func Kebab(s string) string      // 同 Snake 分词，用 - 连接
func Camel(s string) string      // user_profile / user-profile → UserProfile
func LowerCamel(s string) string // UserProfile / user_profile → userProfile
func Limit(s string, limit int, end string) string // 按 rune 截断，超长追加 end；limit <= 0 返回 ""
func Words(s string, limit int, end string) string // 按空白分词取前 limit 个词，超长追加 end
func IsBlank(s string) bool      // 空串或仅空白（Unicode 空白）
func Mask(s string, keepLeft, keepRight int, mask string) string // 保留左右 rune，中间重复 mask
func Random(n int) string        // crypto/rand 生成 n 位字母数字；n <= 0 返回 ""
func Slug(s string) string       // 小写 ASCII slug：非字母数字折叠为 -，去首尾 -
```

行为规则：

- 大小写转换按词切分：非字母数字字符视为分隔符；小写/数字后接大写、连续大写后接小写视为驼峰边界（`HTTPServer` 切成 `HTTP`、`Server`）；字母与数字保留在同一词内；只有分隔符的输入返回 `""`。
- `Camel` 每个词首字母大写其余小写后拼接；`LowerCamel` 首词全小写。空词输入返回 `""`。
- `Limit` 统计 rune 数，不按字节；未超过时原样返回（`end` 不追加）；`limit <= 0` 返回 `""`；被截断才追加 `end`。
- `Words` 用 `strings.Fields` 分词；未超过时原样返回 `s`；`limit <= 0` 返回 `""`。中文等无空格语言用 `Limit`。
- `Mask` 按 rune 计数；`keepLeft`/`keepRight` 为负按 0 处理；`keepLeft+keepRight >= 长度` 时原样返回；中间每个 rune 替换为一个 `mask` 串，`mask == ""` 时按 `"*"`；空输入返回 `""`。
- `Random` 字符集固定 `ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789`，均匀取样、无模偏差；使用 `crypto/rand`（Go 1.24+ 随机源不可用时直接终止进程，不返回 error）；不是密码哈希，不用于口令存储。
- `Slug` 仅保留 ASCII 字母数字并转小写，其余字符视为分隔符；不转拼音；没有 ASCII 字母数字时返回 `""`。

### `collection`（`collection/slice.go`、`collection/map.go`）

切片（泛型）：

```go
func Unique[T comparable](items []T) []T                  // 保序去重，保留首次出现
func Diff[T comparable](a, b []T) []T                     // a 中存在、b 中不存在的项；保序，保留 a 的重复
func Intersect[T comparable](a, b []T) []T                // a 中也在 b 中的项；按 a 顺序
func Chunk[T any](items []T, size int) [][]T              // 每块 size 个；size <= 0 返回 nil
func Filter[T any](items []T, keep func(T) bool) []T
func Map[T, R any](items []T, fn func(T) R) []R
func GroupBy[K comparable, T any](items []T, key func(T) K) map[K][]T
func KeyBy[K comparable, T any](items []T, key func(T) K) map[K]T
func Pluck[T any, K comparable, V any](items []T, key func(T) K, val func(T) V) map[K]V
func Concat[T any](lists ...[]T) []T                      // 拼接为新切片
func Flatten[T any](lists [][]T) []T                      // 只展开一层；跳过 nil 内层
func First[T any](items []T) (T, bool)                    // 空/ nil → 零值, false
func Last[T any](items []T) (T, bool)                     // 空/ nil → 零值, false
```

map（泛型）：

```go
func Keys[K comparable, V any](m map[K]V) []K             // 顺序不保证（Go map 迭代顺序）
func Values[K comparable, V any](m map[K]V) []V           // 与 Keys 同序一次遍历，但整体顺序不保证
func Pick[K comparable, V any](m map[K]V, keys ...K) map[K]V // 只保留存在的键；不存在的键忽略
func Omit[K comparable, V any](m map[K]V, keys ...K) map[K]V // 去掉指定键
func Merge[K comparable, V any](maps ...map[K]V) map[K]V  // 后者覆盖前者；nil map 跳过；无参数返回 nil
```

行为规则：

- 所有函数是纯函数，不修改入参切片/map；输出是新分配的切片/map 或新 map。
- nil 与空：nil 切片输入返回 nil 切片、nil map 输入返回 nil map；非 nil 空输入返回非 nil 空结果（与标准库 `slices.Clone` 语义一致）。`Chunk`/`Diff`/`Intersect`/`Flatten` 的 nil/空输入返回空结果且不 panic。
- 回调函数（`keep`/`fn`/`key`/`val`）为 nil 时 panic（与标准库 `slices.SortFunc` 等一致，属于编程错误）；`Chunk` 的 `size <= 0` 返回 nil，不 panic。
- `GroupBy` 输出的每个分组内保留元素原始顺序；`KeyBy`/`Pluck` 遇到重复 key 时后者覆盖前者；空/nil 输入返回 nil map。
- `Concat` 跳过 nil 列表，始终返回新切片；`Flatten` 只展开一层，不递归。
- 不重复标准库已有能力：`Contains`/`Index`/`Sort`/`Clone`/`Equal` 直接用 `slices`，`Clone`/`DeleteFunc` 等直接用 `maps`（见「边界与不做」）。

### `cast`（`cast/cast.go`）

```go
var ErrConvert = errors.New("cast: 无法转换")

func ToString(v any) (string, error)
func ToInt(v any) (int, error)
func ToInt64(v any) (int64, error)
func ToFloat64(v any) (float64, error)
func ToBool(v any) (bool, error)
func ToDuration(v any) (time.Duration, error)
func ToStringSlice(v any) ([]string, error)
func ToIntSlice(v any) ([]int, error)
```

转换规则：

- 失败统一返回 `fmt.Errorf("%w: %T -> <目标类型>", ErrConvert, v)`；错误信息只含源类型与目标类型，**不含原始值**（避免把配置/用户输入写进错误与日志）。nil 一律返回错误。
- `ToString`：接受 `string`（原样）、`[]byte`、`fmt.Stringer`、`bool`（`true`/`false`）、有/无符号整数（十进制）、浮点（`strconv.FormatFloat` `'g'`，不丢精度）、`json.Number`（原样字符串）。
- `ToInt` / `ToInt64`：接受有/无符号整数（溢出报错）、浮点（必须无小数且在范围内，否则报错）、`json.Number`、`string`（先 `TrimSpace` 再按十进制解析，溢出报错）。不接受 `bool`。
- `ToFloat64`：接受有/无符号整数、浮点、`json.Number`、`string`（`TrimSpace` 后 `ParseFloat`）；拒绝 NaN 与 ±Inf（输入本身或解析结果），避免污染 JSON 输出。不接受 `bool`。
- `ToBool`：接受 `bool` 与字符串（`TrimSpace` 后按 `strconv.ParseBool`：`1/t/T/TRUE/true/True/0/f/F/FALSE/false/False`）；不接受数字，避免把 `2` 静默当成 `true`。
- `ToDuration`：接受 `time.Duration` 与字符串（`TrimSpace` 后 `time.ParseDuration`，必须带单位）；**不接受数字**，避免秒/毫秒歧义；数字请显式写 `time.Duration(n) * time.Second`。
- `ToStringSlice` / `ToIntSlice`：接受 `[]string` 与 `[]any`（Go 解码 JSON 数组的常见结果），逐元素用 `ToString`/`ToInt` 转换，任一元素失败即整体失败；nil 切片输入返回 nil 切片、无错误；其他类型报错。复杂结构（map/struct）转换请直接用 `encoding/json`。

### `datetime`（`datetime/datetime.go`）

```go
const (
    LayoutDate     = "2006-01-02"
    LayoutDateTime = "2006-01-02 15:04:05"
    LayoutClock    = "15:04:05"
)

func FormatDate(t time.Time) string     // LayoutDate
func FormatDateTime(t time.Time) string // LayoutDateTime
func FormatClock(t time.Time) string    // LayoutClock
func ParseDate(s string, loc *time.Location) (time.Time, error)     // LayoutDate，按 loc 解释
func ParseDateTime(s string, loc *time.Location) (time.Time, error) // LayoutDateTime，按 loc 解释
func ParseIn(layout, s string, loc *time.Location) (time.Time, error) // 自定义 Go layout，按 loc 解释
func StartOfDay(t time.Time) time.Time   // 当日 00:00:00.000000000（t 的 location）
func EndOfDay(t time.Time) time.Time     // 当日 23:59:59.999999999（t 的 location）
func StartOfWeek(t time.Time) time.Time  // 周一 00:00:00（t 的 location）
func EndOfWeek(t time.Time) time.Time    // 周日 23:59:59.999999999（t 的 location）
func StartOfMonth(t time.Time) time.Time // 当月 1 日 00:00:00
func EndOfMonth(t time.Time) time.Time   // 当月最后一日 23:59:59.999999999
```

行为规则：

- 格式化沿用 Go 原生 reference layout（`time.Format`），不另造 PHP 风格格式符；快捷函数输出 `2006-01-02` / `2006-01-02 15:04:05` / `15:04:05`；自定义格式直接 `t.Format(layout)` 或使用上面常量。格式化使用 `t` 自身的 location，不隐式切换时区；按应用时区展示先 `t.In(loc)`。
- 解析统一用 `time.ParseInLocation`，把字符串解释为传入 `loc` 的墙上时间（不是 UTC、不是宿主机时区）；`loc == nil` 返回错误（不回落 `time.Local`/`UTC`）；解析错误包装 `time.ParseError` 返回，不 panic。应用时区来自 `config.AppFromEnv` 的 `APP_TIMEZONE`（`PRC` 已归一为 `Asia/Shanghai`）。
- 边界函数返回的时间保留 `t` 的 location；`EndOfDay`/`EndOfWeek`/`EndOfMonth` 等于下一个边界起点减 1ns；用 `time.Date`/`AddDate` 计算，跨 DST 不假设每天 24 小时；`StartOfWeek` 固定周一（ISO 与国内习惯），不是周日。
- 不做人性化相对时间（"3 分钟前" 属于多语言文案，业务用 `i18n` 消息表拼装）；不做 cron 表达式解析（属 `schedule`）；不做时区猜测/自动识别。

## 文件布局

```text
str/
├── str.go
└── str_test.go
collection/
├── slice.go
├── map.go
└── collection_test.go
cast/
├── cast.go
└── cast_test.go
datetime/
├── datetime.go
└── datetime_test.go
examples/utils/main.go
```

## 边界与不做

- 不引入第三方依赖；不用反射实现通用结构体/map 转换（`map[string]any` ↔ struct 用 `encoding/json`）。
- 不重复标准库：不提供 `Contains`/`Index`/`Sort`/`Clone`/`Equal` 与 `maps` 已有能力；不提供集合类型 `Collection` 之类的链式对象（与仓库偏好的现代 Go 风格冲突）。
- 不做 JSON/YAML 编解码封装、拼音转换、中文分词、手机号/身份证校验（校验规则在 `validation`）、脱敏规则库（只提供通用 `Mask`）、相对时间人性化文案、cron 解析、时区猜测。
- 不做带默认值的静默转换（`ToStringOr` 等）；调用方需要默认值时自行在 error 分支处理。
- 不缓存、不持有全局可变状态；并发调用安全。

## 验收（计划）

| 场景 | 预期 | 证据 |
|---|---|---|
| 命名风格 | `Snake`/`Kebab`/`Camel`/`LowerCamel` 覆盖驼峰、缩写 `HTTPServer`、分隔符、空串、仅分隔符 | `go test -count=1 -v ./str -run '^TestCase$'` |
| 截断与分词 | `Limit` 按 rune 截断且未超长不追加 `end`、`limit<=0` 返回空；`Words` 未超长原样返回；`IsBlank` 覆盖空白与 Unicode 空白 | `go test -count=1 -v ./str -run '^(TestLimit\|TestWords\|TestIsBlank)$'` |
| 脱敏/随机/slug | `Mask` 保留左右、负数按 0、空掩码按 `*`、超长原样；`Random` 长度/字符集/`n<=0`；`Slug` 折叠分隔符、仅 ASCII | `go test -count=1 -v ./str -run '^(TestMask\|TestRandom\|TestSlug)$'` |
| 切片运算 | `Unique` 保序去重；`Diff`/`Intersect` 保序；`Chunk` 尾块与 `size<=0`；`Filter`/`Map`/`Concat`/`Flatten` 一层展开；`First`/`Last` 空返回 false | `go test -count=1 -v ./collection -run '^TestSlices$'` |
| 分组索引 | `GroupBy` 分组内保序；`KeyBy`/`Pluck` 重复 key 后者覆盖；nil 输入返回 nil map | `go test -count=1 -v ./collection -run '^TestGrouping$'` |
| map 操作 | `Keys`/`Values` 覆盖 nil 与空 map；`Pick` 忽略缺失键；`Omit` 不修改入参；`Merge` 后者覆盖、跳过 nil、无参数返回 nil | `go test -count=1 -v ./collection -run '^TestMaps$'` |
| 入参语义 | nil 入 nil 出、非 nil 空入非 nil 空出；所有函数不修改入参；`Chunk` 负 size 不 panic；回调 nil panic | `go test -count=1 -v ./collection -run '^TestInputs$'` |
| 字符串转换 | `ToString` 覆盖 string/[]byte/Stringer/bool/整数/浮点/`json.Number`；nil 与非支持类型报 `ErrConvert` | `go test -count=1 -v ./cast -run '^TestToString$'` |
| 数值转换 | `ToInt`/`ToInt64`/`ToFloat64` 覆盖溢出、带小数浮点拒绝、字符串空白、NaN/Inf 拒绝、bool 拒绝 | `go test -count=1 -v ./cast -run '^TestNumbers$'` |
| bool 与时长 | `ToBool` 覆盖 `ParseBool` 集合且拒绝数字；`ToDuration` 接受 `time.Duration` 与带单位字符串、拒绝数字/无单位字符串 | `go test -count=1 -v ./cast -run '^TestBoolDuration$'` |
| 切片转换 | `ToStringSlice`/`ToIntSlice` 接受 `[]string`/`[]any`、元素失败整体失败、nil 切片返回 nil、不支持类型报错 | `go test -count=1 -v ./cast -run '^TestToSlices$'` |
| 错误约定 | 所有失败可 `errors.Is(err, cast.ErrConvert)`；错误文本含源/目标类型且不含原始值 | `go test -count=1 -v ./cast -run '^TestErrors$'` |
| 时间格式化 | `FormatDate`/`FormatDateTime`/`FormatClock` 使用 `t` 自身 location；自定义 layout 与常量一致 | `go test -count=1 -v ./datetime -run '^TestFormat$'` |
| 时间解析 | `ParseDate`/`ParseDateTime`/`ParseIn` 按传入 `loc` 解释并保留该 location；`loc == nil` 与非法字符串返回错误；与时区无关的换时区断言 | `go test -count=1 -v ./datetime -run '^TestParse$'` |
| 时间边界 | `StartOfDay`/`EndOfDay`/`StartOfWeek`/`EndOfWeek`/`StartOfMonth`/`EndOfMonth`：周一起始、跨月/闰年、`End = 下一边界 - 1ns`、保留 location（含 DST 时区） | `go test -count=1 -v ./datetime -run '^TestBoundaries$'` |
| 示例构建 | `examples/utils/main.go` 使用四包 API 并可编译 | `go build -o /dev/null ./examples/utils` |

## 默认决策（已确认）

按默认决策确认（Q-01～Q-06 全部采用默认值）。

| ID | 决策 |
|---|---|
| Q-01 | 四个顶层包 `str` / `collection`（切片与 map 合并）/ `cast` / `datetime`，共用 `docs/utils.md` 与 `examples/utils/main.go` |
| Q-02 | `collection` 不薄封装标准库已有的 `Contains`/`Index`/`Sort`/`Clone`、`maps` 已有操作；业务直接用 `slices`/`maps`，只补标准库没有的业务组合 |
| Q-03 | `cast` 严格返回 `(T, error)` + `ErrConvert`，不返回零值；`ToDuration` 拒绝数字、`ToBool` 拒绝数字 |
| Q-04 | `HTTPServer`→`http_server`；`Slug` 仅 ASCII 不转拼音；`Mask` 空掩码按 `*`；`Random` 用 `crypto/rand` + `A-Za-z0-9` |
| Q-05 | 单文档 `docs/utils.md` 覆盖四包；按包追加任务 T56–T59，不并入既有任务 |
| Q-06 | 包名 `datetime`；沿用 Go 原生 layout，提供 3 个常用格式常量/快捷函数、显式 `*time.Location` 解析、日/周/月边界；周一起始；不做相对时间文案与 cron 解析 |
