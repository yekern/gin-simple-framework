# utils 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/utils/`
> 设计文档：[docs/utils.md](../utils.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- `str`：命名风格转换（`Snake`/`Kebab`/`Camel`/`LowerCamel`）、按 rune 截断（`Limit`/`Words`）、空白判断、脱敏 `Mask`、随机串 `Random`、ASCII slug；
- `collection`：泛型切片工具（保序去重、差集/交集、分块、过滤/映射、分组、按 key 索引、提取列、拼接/展开、首尾取值）与 map 操作（`Keys`/`Values`/`Pick`/`Omit`/`Merge`）；
- `cast`：严格类型转换（`ToString`/`ToInt`/`ToInt64`/`ToFloat64`/`ToBool`/`ToDuration`/`ToStringSlice`/`ToIntSlice`），失败返回 `cast.ErrConvert` 包装的错误，不静默返回零值；
- `datetime`：日期/时间/时刻格式化、按显式 `*time.Location` 解析、日/周/月边界计算（周一为一周起点）；
- 四个包只依赖标准库、无包级可变状态、不修改入参；完整 API 与行为规则见 [docs/utils.md](../utils.md)。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 示例没有 `.env.example`，直接运行；时间解析使用全局 `APP_TIMEZONE`（默认 `Asia/Shanghai`，可用环境变量覆盖，也可在同目录准备 `.env`）。

```bash
cd examples/utils
```

## 快速开始

```bash
cd examples/utils
go run .
```

预期输出一行 `INFO utils 示例`（使用标准库 `slog` 默认输出；无 `level=ERROR`），字段示例如下（`day` 随当前日期变化）：

```text
... INFO utils 示例 day=2026-12-24 day_end="2026-12-23 23:59:59" week_start=2026-12-21 field=userProfile column=http_server route=user-profile summary=这是一段很长… phone=138****8000 code_len=6 slug=hello-gin-framework blank=true ids="[1 2 3]" ... port=8080 ratio=0.75 enabled=true timeout=10s nums="[1 2]"
```

## 功能：str 字符串工具

示例 [`examples/utils/main.go`](../../examples/utils/main.go) 中的用法：

```go
field := str.LowerCamel("user_profile")       // userProfile
column := str.Snake("HTTPServer")             // http_server
route := str.Kebab("UserProfile")             // user-profile
summary := str.Limit("这是一段很长的业务摘要文本", 6, "…") // 这是一段很长…
phone := str.Mask("13800138000", 3, 4, "*")   // 138****8000
code := str.Random(6)
slug := str.Slug("Hello, Gin Framework!") // hello-gin-framework
blank := str.IsBlank(" \t\n ")
```

- 命名转换按词切分（非字母数字为分隔符；小写/数字后接大写、连续大写后接小写视为词边界，`HTTPServer` → `http_server`）；
- `Limit` 按 rune 计数，未超长不追加结尾；`Words` 按空白分词取前 N 个；`IsBlank` 覆盖 Unicode 空白；
- `Mask` 保留左右 rune，中间每个 rune 替换为掩码（空掩码按 `*`）；`Random` 使用 `crypto/rand` 生成 `A-Za-z0-9`（非密码哈希/口令存储）；`Slug` 只保留 ASCII 字母数字并小写。

## 功能：collection 切片与 map

切片：

```go
ids := collection.Unique([]int{1, 2, 2, 3}) // [1 2 3]
byRole := collection.GroupBy(users, func(u User) string { return u.Role })
index := collection.KeyBy(users, func(u User) int { return u.ID })
names := collection.Pluck(users, func(u User) int { return u.ID }, func(u User) string { return u.Name })
admins := collection.Filter(users, func(u User) bool { return u.Role == "admin" })
adminNames := collection.Map(admins, func(u User) string { return u.Name })
```

还提供 `Diff`/`Intersect`/`Chunk`/`Concat`/`Flatten`/`First`/`Last`（签名与 nil/空语义见 [docs/utils.md](../utils.md)）。map：

```go
cfg := map[string]string{"host": "127.0.0.1", "port": "8080", "debug": "true"}
hostPort := collection.Pick(cfg, "host", "port")
noDebug := collection.Omit(cfg, "debug")
merged := collection.Merge(noDebug, map[string]string{"port": "9090"})
```

- 所有函数是纯函数，不修改入参；nil 入 nil 出、非 nil 空入非 nil 空出；`GroupBy` 分组内保持原顺序，`KeyBy`/`Pluck` 重复 key 后者覆盖；
- 回调为 nil 时 panic（编程错误）；`Chunk` 的 `size <= 0` 返回 nil；`Flatten` 只展开一层；
- 不重复标准库已有能力（`Contains`/`Index`/`Sort`/`Clone`/`Equal` 直接用 `slices`/`maps`）。

## 功能：cast 严格类型转换

```go
port, err := cast.ToInt("8080")               // 8080
ratio, err := cast.ToFloat64("0.75")          // 0.75
enabled, err := cast.ToBool("true")           // true
timeout, err := cast.ToDuration("10s")        // 10s
nums, err := cast.ToIntSlice([]any{"1", float64(2)}) // [1 2]
```

- 失败统一返回可 `errors.Is(err, cast.ErrConvert)` 判断的 error，文本只含源/目标类型，**不含原始值**；nil 一律报错；
- `ToString` 支持 string/[]byte/Stringer/bool/整数/浮点/`json.Number`；`ToInt`/`ToInt64`/`ToFloat64` 支持数字、字符串（trim 后解析）与 `json.Number`，拒绝溢出、带小数浮点（转整数）、NaN/Inf 与 bool；
- `ToBool` 只接受 bool 与 `strconv.ParseBool` 兼容字符串，不接受数字；`ToDuration` 只接受 `time.Duration` 或带单位字符串，不接受数字（避免单位歧义）；
- `ToStringSlice`/`ToIntSlice` 接受 `[]string` 与 `[]any`（如 JSON 解码结果），任一元素失败即整体失败；map/struct 转换直接用 `encoding/json`。

## 功能：datetime 时间工具

```go
loc, _ := time.LoadLocation(appCfg.Timezone) // APP_TIMEZONE，默认 Asia/Shanghai
dayText := datetime.FormatDate(time.Now().In(loc))
dayStart, err := datetime.ParseDate("2026-12-23", loc)
dayEnd := datetime.EndOfDay(dayStart)       // 2026-12-23 23:59:59.999999999 +08:00
weekStart := datetime.StartOfWeek(dayStart) // 2026-12-21（周一）00:00:00 +08:00
```

- `FormatDate`/`FormatDateTime`/`FormatClock` 使用 `t` 自身 location，不隐式切换时区；跨时区展示先 `t.In(loc)`；
- `ParseDate`/`ParseDateTime`/`ParseIn` 用 `time.ParseInLocation` 按传入 `loc` 解释；`loc == nil` 返回错误（不回落 UTC/本地）；
- `StartOfDay`/`EndOfDay`/`StartOfWeek`/`EndOfWeek`/`StartOfMonth`/`EndOfMonth` 保留 `t` 的 location，周一为一周起点；结束时间等于下一个边界减 1ns，跨 DST 不假设每天 24 小时；
- 自定义格式直接使用 Go reference layout（`2006-01-02` 等）或常量 `LayoutDate`/`LayoutDateTime`/`LayoutClock`。

## 常见问题

- **有第三方依赖吗？** 没有；四个包只依赖标准库，无全局可变状态，可并发调用。
- **`cast` 为什么返回 error 而不是零值？** 严格转换避免把非法配置/输入静默变成零值；错误不含原始值，便于安全记录日志。
- **`ToDuration("10")` 为什么不支持？** 数字无法表达单位；请写成 `"10s"` 或 `time.Duration(10) * time.Second`。
- **`datetime.ParseDate` 能用默认时区吗？** 必须显式传入 `*time.Location`（应用时区来自 `APP_TIMEZONE`）；`nil` 直接报错。
- **一周从周日还是周一开始？** 固定周一（ISO/国内习惯）。
- **`collection` 会修改传入切片/map 吗？** 不会；输出是新分配的切片/map（nil 入 nil 出），回调函数为 nil 会 panic。
- **`Random` 能用于密码/token 吗？** 它使用 `crypto/rand` 生成随机字符，但不是密码哈希或口令方案；认证 token 请使用 `auth`/安全随机方案。
- **有相对时间（“3 分钟前”）或 cron 解析吗？** 没有；相对时间文案用 `i18n` 拼装，cron 解析属于 `schedule`。

## 相关链接

- 设计文档：[docs/utils.md](../utils.md)、[docs/config.md](../config.md)、[docs/i18n.md](../i18n.md)、[docs/schedule.md](../schedule.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/utils/](../../examples/utils/)、[examples/utils/main.go](../../examples/utils/main.go)
- 手册：[用户开发者使用手册](README.md)
