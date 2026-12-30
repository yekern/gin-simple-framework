# Changelog

本项目的所有重要变更记录于此。

## 1.35.0 - 2026-12-30

### 新增

- **schedule 秒级调度（阶段 42，T210–T213）**：
  - `Task.Cron` 支持 6 段 cron `second minute hour day-of-month month day-of-week`（秒 0–59 在最前，每段支持 `*`/`*/n`/`a-b`/`a-b/n`/`a,b,c`）；5 段写法继续可用并等价于在最前补 `0`（即每分钟第 0 秒触发）；`TaskInfo.Expression` 输出归一后的 6 段表达式；默认频率 `0 * * * * *`。
  - 新增 `Task.EverySecond()` 与 `Task.EverySeconds(n int)`（1–59，秒数能被 n 整除时触发；非法 n 在 `Check` 报错）；已有分钟级频率方法与 `At("HH:MM")` 固定秒=0；`At`/`DailyAt`/`WeeklyOn`/`MonthlyOn`/`Between`/`UnlessBetween` 仍为 `HH:MM` 分钟精度。
  - `Schedule.RunAt` 按秒精确匹配（秒字段参与 cron 求值）；多实例抢占锁改为 `<LockPrefix>:second:<taskName>:<UTC YYYYMMDDHHMMSS>`、TTL 2s 不释放（替换原 `:minute:` key，fail-closed 与钩子语义不变）。
  - `Console` 命令：`schedule:work` 改为按整秒循环（对齐每个整秒调用 `Run`，秒级任务的长驻运行器；单 tick 任务/钩子错误记录 error 日志后继续下一整秒，启动 `Check` 失败或 `ctx` 取消才退出），`schedule:run` 执行当前秒到期任务（任务失败返回非 0 退出码）。
  - 示例与模板：`examples/schedule` 新增 `EverySeconds(5)` 秒级任务并以 `RunAt(ctx, time.Now().Truncate(time.Minute))` 触发；`examples/app` 与完整模板的 heartbeat 改为 `EverySecond()`；mini 模板注释同步。

### 变更与升级须知

- 5 段 cron 现在等价于 `0 ...`（仅在第 0 秒触发）：外部 crontab 需在每分钟第 0 秒触发 `schedule:run`（标准 `* * * * *` 即可）；不再存在“整分钟内任意秒都命中”的行为，手动在任意秒调用 `Run`/`schedule:run` 时需使用 6 段表达式。进程启动/环境加载延迟跨过第 0 秒时该分钟任务会跳过且不补跑，分钟级调度需保证及时进入第 0 秒或改用 `schedule:work`。
- 分布式抢占锁 key 从 `<prefix>:minute:<task>:<YYYYMMDDHHMM>`（TTL 2 分钟）变为 `<prefix>:second:<task>:<YYYYMMDDHHMMSS>`（TTL 2 秒）。多实例调度升级时需同步切换所有调度实例，避免新旧版本同时运行造成重复执行；秒级任务的跨实例时钟偏差由 `WithoutOverlapping*` 兜底，建议启用 NTP。
- `schedule:work` 不再是“仅本地开发”的分钟循环，而是按整秒循环的秒级任务运行器（多实例防重依赖共享 `Locker`）；单 tick 任务错误记录日志后继续下一整秒，不再因单个任务失败退出进程；分钟级任务仍可用 crontab + `schedule:run`。
- 不支持亚秒粒度；`At`/`DailyAt`/`WeeklyOn`/`MonthlyOn`/`Between`/`UnlessBetween` 不提供秒级精度，精确秒使用 6 段 `Cron`。
- `docs/tasks.md` §6 最终验收全部通过；阶段 42 任务表已迁入 `docs/archive/tasks-completed.md`。

### 验证

- `go test -count=1 ./...`、`go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth ./validation ./database ./scaffold ./app ./session ./view ./notification ./event ./websocket ./captcha ./httpclient ./policy`、`CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth ./cache ./session ./console/commands ./scaffold` 全部通过。
- `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`、`go vet ./...`、`gofmt -l .`（空）、`go build ./examples/...`、`go test -count=1 ./examples/...`、文档链接检查（`[]`）、无草稿检查、`test -s CHANGELOG.md` 全部通过。

## 1.34.1 - 2026-12-28

### 修复

- **apidoc DTO Schema 识别 `json.RawMessage`（Go 1.27 jsonv2）**：Go 1.27 中 `encoding/json.RawMessage` 是 `jsontext.Value` 的别名，反射包路径/名称为 `encoding/json/jsontext.Value`，原实现按 `encoding/json.RawMessage` 匹配失败并落入 `[]byte` 分支输出 `string`/`byte`。现改为与 `json.RawMessage` 类型直接比较，并同时识别 `jsontext.Value`；`json.Number` 同样改为直接类型比较。DTO 中 `json.RawMessage`/`jsontext.Value` 字段的 `example` tag 按 JSON 解析为对应 JSON 值（如对象/数组，数字保留字面量，`example:"null"` 输出显式 `example: null`），非法 JSON 回退原字符串；query 参数的 `example` 保持原字符串（查询值按字符串传输）。`docs/apidoc.md` Schema 表补充该类型及 `example` 行为。

### 验证

- `go test -count=1 -v ./apidoc/internal/schema -run '^TestSchema$'` 通过；`go test -count=1 ./apidoc/internal/schema ./apidoc` 通过；`GOEXPERIMENT=nojsonv2 go test -count=1 ./apidoc/internal/schema` 通过。

## 1.34.0 - 2026-12-25

### 新增

- **apidoc 多文档（阶段 41，T206–T209）**：`apidoc.Options` 新增 `Docs []Doc`（`Doc` 含 `Slug`/`Title`/`Version`/`Description`/`BaseURL`/`IncludePrefixes`/`ExcludePrefixes`/`SecuritySchemes`）；`len(Docs)==0` 保持单文档现状，非空即多文档（单文档顶层字段与 `Docs` 混用报错；`Generate` 对多文档 Options 报错）；`Slug` 必填唯一且以小写字母开头（`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`），`Title` 空默认 `Slug`、`Version` 空默认 `dev`，每份文档独立 info/过滤/安全方案/operationId，允许空文档与文档间路由重叠（T206）。
- **运行时挂载与 Scalar 切换（T207）**：多文档模式 `Mount` 按 `API_DOCS_SPEC_PATH` 推导每份 spec 路径（`API_DOCS_SPEC_PATH` 默认 `/openapi.json`，去尾 `/`、去 `.json` 后追加 `/<slug>.json`；如 slug `admin`/`app` 推导为 `/openapi/admin.json`、`/openapi/app.json`），每份隐藏原始路由独立懒生成缓存与失败隔离（日志带 `doc=<slug>`，单份失败返回 500 不影响其他），`Config.Path` 冲突在 `Mount` 报错；`UI=scalar` 同一 `/docs` 页用 `data-configuration` 的 `sources` 切换（顺序同 `Docs`，第一份默认）；`UI=none` 只注册 spec；新增 `ScalarSource` 与 `ScalarSourcesHTML`，`ScalarHTML` 与单文档 `data-url` 页面不变。
- **CLI（T208）**：`docs:generate` 新增 `--doc <slug>`（多文档生成单份到 stdout 或 `--out <file>`）；多文档不带 `--doc` 时 `--out` 为目录，先全部生成再写 `<slug>.json`（生成失败不产生部分文件）；单文档传 `--doc`、未知 slug、多文档缺 `--out` 报错；`--format` 仍仅 `json`；`app.Options.Modules.APIDoc` 多文档选项无需 app 生产代码改动。
- `examples/apidoc` 演示管理后台与 C 端两份文档（各自标题/安全方案，`/docs` 左上角切换），`.env.example` 注释补充多文档基路径；`docs/apidoc.md`、`docs/manual/apidoc.md`、`docs/manual/README.md`、`docs/configuration.md`、`docs/console.md`、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`、`AGENTS.md`、`README.md` 同步。

### 变更与升级须知

- `apidoc.Options` 由 `openapi.Options` 类型别名改为 `apidoc` 包自有 struct 并新增 `Docs` 字段；`apidoc.Options{Title: ...}` 等键名字面量不变，非键名位置字面量需补全字段。
- 多文档模式共享 `API_DOCS_*` 四键：`API_DOCS_SPEC_PATH` 作为推导基路径（单文档仍为精确路径），不新增环境变量；`API_DOCS_PATH` 与任一推导 spec 路径冲突启动报错。
- 单文档模式默认页面仍使用 `data-url`；多文档页面使用 `data-configuration` 的 `sources`，不升级 Scalar 1.88.2，不写自定义 JS。
- 每份 `Doc` 独立声明 `SecuritySchemes`；引用未在所属文档定义的方案会报错。

### 验证

- `go test -count=1 -v ./apidoc -run '^(TestMultiDocOptions|TestMultiDocGenerate|TestScalarSourcesHTML|TestMultiDocMount|TestDocsGenerate)$'`、`go test -count=1 -v ./app -run '^TestAPIDocAssembly$'` 全部通过；回归 `go test -count=1 -v ./apidoc -run '^(TestGenerate|TestGenerateRouteFilters|TestOperationID|TestConfig|TestScalarHTML|TestMount)$'`、`go test -count=1 ./apidoc` 通过。
- `go build -o /dev/null ./examples/apidoc`、`go vet ./apidoc ./app ./examples/apidoc`、`gofmt -l apidoc app examples/apidoc` 通过；文档链接检查 `[]`、无草稿检查通过；阶段 41 任务表迁入 `docs/archive/tasks-completed.md`。

## 1.33.0 - 2026-12-25

### 新增

- **captcha 图片验证码可读字体（阶段 40，T205）**：`digit`/`char` 改用 `base64Captcha.DriverString`、`math` 改用 `DriverMath`，统一使用内嵌 `wqy-microhei.ttc` 字体，不再使用像素数字字体（原 `DriverDigit` 固定 0.7 倾斜、80 噪点、强制贯穿线与波浪扭曲）或装饰字体集合；默认输出清晰可读。`digit` 使用完整 `0-9` 字符集（`base64Captcha.TxtNumbers` 缺少 `5`，`"012346789"`，故不直接复用）。
- **captcha 干扰参数（T205）**：`Config` 新增 `NoiseCount int`（`CAPTCHA_NOISE_COUNT`，默认 `0` 关闭；必须为非负整数）与 `Lines string`（`CAPTCHA_LINES`，`none`/`hollow`/`slime`/`sine`/`all`，默认 `none`）；`ConfigFromEnv` 与 `New` 校验全部 10 个字段，枚举去空白转小写、空串取默认、非法枚举与负值报错/回退。`NoiseCount` 透传为驱动文本噪声字符数，`Lines` 映射为 `ShowLineOptions`（`all` 为三者组合）。
- `examples/captcha/.env.example` 补充 `CAPTCHA_NOISE_COUNT`、`CAPTCHA_LINES` 注释示例；`docs/captcha.md`、`docs/manual/captcha.md`、`docs/configuration.md` 同步。

### 变更与升级须知

- `captcha.Config` 增加 `NoiseCount` 与 `Lines` 字段（零值仍有效：`0` 与 `"none"` 均为默认，无干扰）；现有 `Config{...}` 字面量无需修改。
- 默认图片观感较 1.32.0 明显更清晰（无噪点/干扰线、可读字体）；需要更强干扰时设置 `CAPTCHA_NOISE_COUNT` 或 `CAPTCHA_LINES`。`Captcha` 接口、`Payload`、答案协议、缓存键与行为验证码不变。
- 不暴露像素字体的倾斜/噪点参数，不支持自定义外部字体文件。

### 验证

- `go test -count=1 -v ./captcha -run '^(TestConfig|TestImage)$'` 全部子测试 `PASS`；`go test -count=1 ./captcha`、`go test -race -count=1 ./captcha` 通过。
- `go build -o /dev/null ./examples/captcha`、`go vet ./captcha ./examples/captcha` 通过；`gofmt -l captcha examples/captcha` 无输出。
- 文档链接检查输出 `[]`；无草稿检查通过；阶段 40 任务表迁入 `docs/archive/tasks-completed.md`。

## 1.32.0 - 2026-12-25

### 新增

- **routing 二进制响应文档（阶段 39，T204）**：新增 `Route.ResponseBinary(description, mediaType string) *Route`，写入 `RouteResponseDoc.MediaType`（去空白，空串默认 `application/octet-stream`）；`Route.Response` 仍为 JSON 信封成功响应并清除 `MediaType`，两者共用同一成功响应槽位（后调用覆盖）。
- **routing 可选请求体文档（T204）**：新增 `Route.RequestOptional(model any) *Route`，写入 `RouteDocs.RequestOptional=true`；`Route.Request` 清除可选标记并保持必填；`nil` 清除请求体（`RequestOptional(nil)` 同时清除可选标记）。零值 `RequestOptional=false` 保持原有必填行为。
- **apidoc 生成**：`RouteResponseDoc.MediaType` 非空时生成 `200` 响应，`content` 仅包含该媒体类型，schema 为 `{"type":"string","format":"binary"}`，不生成 JSON 成功封套、忽略 `Body` 且不为 `Body` 注册 DTO schema；`RouteDocs.RequestOptional` 为 true 时 `requestBody.required` 为 false（JSON 省略 `required`）。
- `examples/apidoc` 新增 `GET /api/v1/users/export`（`ResponseBinary("导出用户 CSV 文件", "text/csv")`，handler 真实写 `Content-Disposition` 与 CSV、返回 `(nil, nil)`）与 `POST /api/v1/users/search`（`RequestOptional(searchUsersRequest{})`）。`docs/apidoc.md`、`docs/routing.md` 与手册同步，新增 `.Doc(RouteDocs{RequestOptional: true})` / `.Doc(RouteDocs{Response: &RouteResponseDoc{MediaType: ...}})` 批量配置说明。

### 变更与升级须知

- `routing.RouteDocs` 增加 `RequestOptional bool` 字段（零值 = 必填），`routing.RouteResponseDoc` 增加 `MediaType string` 字段（非空 = 原始二进制响应）；现有 `.Request`/`.Response` 行为不变。
- 文件下载/导出端点可用 `.ResponseBinary` 显式声明；未声明的普通路由仍按 JSON 信封生成。`r.Handle` 注册的原始 `http.Handler` 路由仍整体跳过文档，导出端点需用 routing 方法注册并返回 `(nil, nil)`。
- 媒体类型不校验格式、不生成 `Content-Disposition` 响应头、不支持多成功响应；这些为显式非目标。

### 验证

- `go test -count=1 -v ./apidoc -run '^TestGenerateBinaryAndOptionalRequest$'` 出现 `=== RUN` + `PASS`；`go test -count=1 -v ./routing -run '^TestRouteDocs$'` 全部子测试 `PASS`。
- `go test -count=1 ./routing ./apidoc`、`go build -o /dev/null ./examples/apidoc`、`go vet ./routing ./apidoc ./examples/apidoc` 通过；`gofmt -l routing apidoc examples/apidoc` 无输出。
- 示例 `APP_DEBUG=false go run . docs:generate` 生成：`/api/v1/users/export` 的 200 为 `content["text/csv"].schema = {"type":"string","format":"binary"}`；`/api/v1/users/search` 的 `requestBody` 无 required 且 schema 引用 `searchUsersRequest`；原有 `/api/v1/users` 的 `requestBody.required` 仍为 true。
- 文档链接检查输出 `[]`；无草稿检查通过；阶段 39 任务表迁入 `docs/archive/tasks-completed.md`。

## 1.31.0 - 2026-12-25

### 新增

- **routing 组级文档隐藏（阶段 38，T203）**：新增 `RouterGroup.Hidden()` 与 `Engine.Hidden()`，返回派生组（原组及其他派生组不受影响，需在注册路由前调用），作用于该组及所有子组/路由；`Routes()` 在返回的 `RouteInfo.Docs` 副本上合并 `route.docs.Hidden || 祖先组 Hidden`，因此 `.Doc(RouteDocs{...})` 整体替换文档元数据后仍保持隐藏；只影响文档生成，路由注册、中间件链与运行时响应不变。
- **apidoc 路由过滤（T203）**：`apidoc.Options` 新增 `IncludePrefixes []string` 与 `ExcludePrefixes []string`（代码配置，不读环境变量；经 `Options.Modules.APIDoc` 传入后对运行时 `/openapi.json`、`/docs` 与 CLI `docs:generate` 同时生效）。前缀规范化去首尾空白、补前导 `/`、去尾部 `/`、空项忽略、`/` 匹配全部；按路径段边界且大小写敏感匹配（`/api/v1/admin` 匹配自身与子路径，不匹配 `/api/v1/administrator`）；先按 `IncludePrefixes` 白名单筛选，再由 `ExcludePrefixes` 排除（Exclude 优先）；含 `:` 或 `*` 的前缀在生成时报错。过滤在 operationId 预留与 DTO/元数据校验之前执行，被排除路由不占 operationId、不校验元数据且不进入 tags/schemas。
- `examples/apidoc` 演示三种排除：`/health` 被 `IncludePrefixes` 白名单排除、`/api/v1/admin/stats` 被 `ExcludePrefixes` 排除、`api.Group("/internal").Hidden()` 整组排除。`docs/apidoc.md` 新增「路由过滤」章节、`docs/routing.md` 新增「组级文档隐藏」章节，`docs/manual/apidoc.md`、`docs/manual/routing.md` 同步用法示例与 FAQ。

### 变更与升级须知

- `apidoc.Options` 新增 `IncludePrefixes`/`ExcludePrefixes` 字段（零值不过滤），现有 `Options` 行为不变；前缀列表为空或只含空项时不过滤。
- `routing.RouterGroup` 新增 `Hidden()` 派生方法，`Engine.Hidden()` 转发到根组；`RouteInfo.Docs.Hidden` 现在同时反映路由 `.Hidden()` 与祖先组 `Hidden()`，其他 `RouteInfo` 字段与行为不变。
- 不支持按分组身份/标签筛选（同路径前缀下不同分组需分别使用组级 `Hidden()`）；前缀过滤不读环境变量。

### 验证

- `go test -count=1 -v ./apidoc -run '^TestGenerateRouteFilters$'` 出现 `=== RUN` + `PASS`；`go test -count=1 -v ./routing -run '^TestGroupHidden$'` 出现 `=== RUN` + `PASS`。
- `go test -count=1 ./apidoc ./routing` 通过；`go build -o /dev/null ./examples/apidoc`、`go vet ./routing ./apidoc ./examples/apidoc` 通过；`gofmt -l routing apidoc examples/apidoc` 无输出。
- `examples/apidoc` 实际执行 `go run . docs:generate` 生成的 paths 仅 `/api/v1/users`，`/api/v1/admin/stats`、`/api/v1/internal/jobs`、`/health` 均被排除。
- 文档链接检查输出 `[]`；无草稿检查通过；阶段 38 任务表迁入 `docs/archive/tasks-completed.md`。

## 1.30.0 - 2026-12-25

### 新增

- **routing 路由权限码（阶段 37，T202）**：新增 `Route.Code(code string) *Route` 链式设置路由权限码（空串清除）；`RouteInfo` 新增 `Code string` 字段，由 `Routes()` 暴露（Build 前后一致）。权限码原样保存（不拼组 `Name` 前缀）、不校验格式、不要求唯一，`Build` 不因 `Code` 报错；`routing` 只保存并暴露权限码，不实现权限判定/授权，由业务中间件读取 `RouteInfo.Code` 后自行判定。`examples/routing` 设置并输出权限码；`docs/routing.md` 新增「路由权限码」章节，`docs/manual/routing.md` 同步用法说明。

### 变更与升级须知

- `RouteInfo` 增加 `Code` 字段（未设置时为空串），现有字段与行为不变；`Route.Code` 仅记录元数据，不影响路由注册、中间件链与 `Build` 校验。

### 验证

- `go test -count=1 -v ./routing -run '^TestRouteCode$'` 出现 `=== RUN` + `PASS`；`go test -count=1 ./routing` 通过。
- `go build -o /dev/null ./examples/routing`、`go vet ./routing ./examples/routing` 通过；`gofmt -l routing examples/routing` 无输出。
- 文档链接检查输出 `[]`；无草稿检查通过；阶段 37 任务表迁入 `docs/archive/tasks-completed.md`。

## 1.29.0 - 2026-12-25

### 新增

- **HTTP 默认防护（阶段 36，T173）**：`HTTP_READ_TIMEOUT`（默认 30s，写入 `http.Server.ReadTimeout`）；`HTTP_BODY_LIMIT`（默认 1048576 字节，`0` 禁用，负值/非法值记 `env.Err()` 并回退默认）经 `web.Config.BodyLimit` 挂入 `app.New` 默认根链；四个 `HTTP_*_TIMEOUT` 键的 `0`/负值记入 `env.Err()`（`must be positive`）并回退默认，无法解析的非法值由解析记为 `invalid duration` 并回退默认；`web.NewServer` 原样写入显式值（含 `0`）不再静默替换为默认。
- **WebSocket 停机等待（T176）**：`WEBSOCKET_SHUTDOWN_TIMEOUT`（默认 5s，`<=0` 记 `env.Err()` 回退默认）；`Hub.Close` 以 `1001` 关闭连接后等待在途 handler 至多该时长（超时记 warn 返回），重复 `Close` 幂等；`App.Close` / `New` 失败回滚最先关闭 Hub（先于 `Options.Packages`/`Configure` 登记资源与 DB/Redis/Filesystem/日志）。
- **CORS 语义错误前置（T183）**：`web.CORSConfigFromEnv` 将负 `MaxAge`、`*`+credentials、开启 `CORS_ALLOW_WILDCARD` 时多通配、非法来源写入 `env.Err()`（键名 `CORS_MAX_AGE`/`CORS_ALLOWED_ORIGINS`）并保留非法值供 `CORSConfig.Validate`/`web.CORS` 拒绝。

### 修复与加固

- **schedule Exec（T174）**：`cmd.WaitDelay=2s`；Unix 独立进程组 + 取消杀整组（新增 `schedule/exec_unix.go`，`ESRCH` 视为 `ErrProcessDone`；非 Unix 回退 `schedule/exec_other.go`）；取消/超时不再被孙进程持有管道拖住。stdout/stderr 改为流式：`Config.Output` 非 nil 时实时写入（`outputMu` 串行，写入错误并入失败原因），为 nil 时仅保留末尾 4 KiB 进失败 error（不再 `CombinedOutput` 全量入内存）。
- **queue worker 优雅停机（T175）**：在途 job ctx 由 `context.WithoutCancel(worker ctx)` 派生并保留 logger/value 后套 job timeout；worker 取消不再取消在途 handler，停止 `Reserve` 新任务并等待当前 job settle 后返回 nil；settle 仍使用 `WithoutCancel`+30s；job timeout/panic 仍按失败重试。
- **routing 入口与中间件顺序（T177–T178）**：`Engine` 覆写 `Run`/`RunTLS`/`RunUnix`/`RunFd`/`RunListener`/`RunQUIC`，先 `Build()`，失败或 lateErr 直接返回错误且不监听；路由/fallback 中间件在 `Build` 时按最终根/组作用域解析（根 `Use`/`UseNamed` 始终生效，同组后续 `Use`/`UseNamed` 对已注册路由生效；路径/名称/约束/超时/排除列表保持注册时快照）；自定义 fallback 执行最终根+组链一次；原生 gin 路由不执行 routing 根/组中间件（文档明确）。
- **auth 中间件错误分类（T179）**：预期认证失败（`ErrUnauthenticated`/`ErrTokenInvalid`/`ErrTokenExpired`/`ErrUserNotFound`）保持固定 40100 + Abort；Provider/数据库故障与配置错误固定 `50000`/系统内部错误并记录原始原因（不含 token），不被 `web` 的 40000/50400 前缀规则改判。
- **httpclient 非法 URL 脱敏（T180）**：`parseAbsoluteURL` 失败时克隆 `*url.Error` 并以文本方式移除 userinfo/query/fragment（含 scheme-relative 与前导空白/控制字节），`Get`/`Request.Do` 均不泄露 `?token=` 且保留 `errors.Is`/`errors.As` 链。
- **session Redis key 脱敏（T181）**：存储 key 改为 `session:<SHA-256(id) hex>`（Cookie 仍保存原始 ID）；旧 `session:<id>` 键不兼容读取、随 TTL 自然过期。
- **queue Redis 过期租约分批回收（T182）**：`Reserve` 的过期租约回收单次最多 100 条（`ZRANGEBYSCORE ... LIMIT 0 100`），积压由多轮 `Reserve` 分批清掉。
- **CORS 前置校验（T183）**：`app.New` 在 `Options.Packages` 校验/`Configure` 与内置模块装配之前因 `CORS_*` 语义错误失败，不调用 `Package.Configure`/`Init`、不创建模块资源；错误带键名。
- **示例/模板 seeder 幂等（T184）**：`examples/app/seeders/user_seeder.go` 与 `scaffold/_template/app/seeders/user_seeder.go` 按 DB 侧邮箱存在性仅插入缺失用户（首次 Demo + 10 个固定 factory 用户共 11 条不变；重复 `db:seed` 不新增、不改写已有行）。

### 变更与升级须知

- `HTTP_*_TIMEOUT` 的 `0` 或负值现在启动失败（记 `must be positive` 并回退默认）；直接构造 `web.ServerConfig` 时 `0` 原样生效。
- `HTTP_BODY_LIMIT` 默认 1 MiB 且已挂入 `app.New` 默认根链：超过上限的请求默认返回 41300；`0` 可禁用。
- `schedule` Exec 在 `Config.Output=nil` 时失败 error 仅保留末尾 4 KiB；`Config.Output` 非 nil 时失败输出写入 Output，不再重复进 error。
- `queue:work` 收到 SIGINT/SIGTERM 后不再中止在途 job：停止领取新任务，等待在途 job 按自身 timeout 完成并 settle 后退出；需要更快停止请调整 job timeout 或使用进程管理等外部手段。
- WebSocket `Hub.Close` 会等待在途 handler（≤ `WEBSOCKET_SHUTDOWN_TIMEOUT`，默认 5s）；`App.Close` 先关 Hub 再关闭其他已登记资源。
- Session Redis 键变更：升级后旧会话不会被读取（随 TTL 过期），用户需重新登录。
- routing：`Use`/`UseNamed` 必须在 `Build` 前调用；此前挂到分组后的中间件现在会作用于已注册路由；原生 gin 路由（`r.Static`、`r.Engine.*`）不经过 routing 中间件。
- auth：Provider/数据库等内部错误改为 50000（不再伪装成 40100）；预期 token 错误仍为固定 40100。
- CORS 非法配置现在启动即失败并带 `CORS_*` 键名（不再等到 `web.CORS` 构造阶段）。
- 示例/模板 `db:seed` 可安全重复执行；既有生产数据的非种子行不受影响。
- 规则与门禁（T185）：`AGENTS.md` 按 `Options.Modules` 显式装配重写（删除配置前缀自动装配，更新 32 份模块设计文档 + `manual.md`、包列表、阶段与版本口径）；`docs/tasks.md` §6 最终验收扩充 `-race` 与 `CGO_ENABLED=0` 包列表，并加入 `go build ./examples/...`、`go test -count=1 ./examples/...`、`test -s CHANGELOG.md`、草稿检查与文档链接检查；`README.md` 验证段同步。

### 文档与收尾（T186）

- 修正已确认文档项：`docs/configuration.md` WebSocket 装配注释与 list 规则、`docs/web.md` `WriteTimeout` 说明、`docs/queue.md`/`docs/configuration.md` `QUEUE_DB_TABLE` 规则（`[A-Za-z_][A-Za-z0-9_]*`）；`docs/make.md` 补齐 `gsf new --mini` 与完整版/最小版 next 提示；`docs/console.md` `Table` 按 rune 对齐与 130 退出码条件；`docs/manual.md` 标注 `examples/database` 失败已由 T161 修复；`docs/README.md` cache 描述补 database 驱动；`README.md` 示例计数；`docs/tasks.md` 阶段 31 旧描述标注已被 T158 取代；`docs/config.md` 验收证据改为可执行测试命令；`docs/scaffold.md` 增加上线前 `APP_DEBUG=false` 提醒。
- 同步 `docs/README.md`、`AGENTS.md`、`README.md` 版本/任务计数；阶段 36 标题、说明与任务表迁入 `docs/archive/tasks-completed.md`，`docs/tasks.md` 仅保留预留事项与门禁。

### 验证

- `go test -count=1 ./...`；`go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth ./validation ./database ./scaffold ./app ./session ./view ./notification ./event ./websocket ./captcha ./httpclient ./policy`；`CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth ./cache ./session ./console/commands ./scaffold`；`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`；`go vet ./...`；`test -z "$(gofmt -l .)"`；`test -s CHANGELOG.md`；无草稿检查；§6 文档链接检查（输出 `[]`）；`go build ./examples/...`；`go test -count=1 ./examples/...`（外部 MySQL/PostgreSQL/Redis Sentinel/Cluster/S3 集成用例未设环境变量时按设计 SKIP）。
- 各任务定向验收见 `docs/archive/tasks-completed.md` 阶段 36 任务表。

## 1.28.0 - 2026-12-25

### 新增

- **`policy` 资源级授权包（阶段 35，T170–T172；可选独立包，不进入 `app` 装配、无配置键）**：
  - `Policy[U, R]{Allow(ctx, *U, action, R) bool}`、`BeforeFunc[U]`、`Gate[U]`、`New[U]`、`Register[U, R]`（按 `reflect.TypeFor[R]()` 精确注册；nil Gate/Policy、类型化 nil 策略与接口 R 返回 `ErrInvalidRegistration`；重复注册返回 `ErrAlreadyRegistered`）、`Before[U]`（追加不覆盖，首个 decided 生效）、`Allow`/`Authorize`（`*DeniedError`/`ErrDenied`/`ErrNoPolicy`；nil user 透传；nil Gate fail-closed）、RWMutex 快照与回调锁外执行。
  - HTTP 中间件：`CodeForbidden=40300`、`ResourceFunc`、`Require[U]`（认证 → 加载 → 授权；未登录 40100；loader 错误经 `c.Fail` 透传；拒绝/无策略 40300；成功 `c.Next()`）与 `RequireType[R, U]`（传 R 零值，`RequireType[*Post](gate, "create")` 由 gate 推导 U）。
  - 示例 `examples/policy`（guest 公开/草稿、作者、管理员 Before 放行、非作者拒绝、无 token 40100、create/update、404 透传）；手册新增 `docs/manual/policy.md`，覆盖矩阵更新为 28 个示例/32 份设计文档；`docs/policy.md` 状态 `已实现`。

### 验证

- `go test -count=1 -v ./policy -run '^(TestRegister|TestGate|TestBefore|TestMiddleware)$'`；`go test -race -count=1 ./policy -run '^TestConcurrent$'`。
- `go build -o /dev/null ./examples/policy`；`go vet ./policy ./examples/policy`；`test -z "$(gofmt -l policy examples/policy)"`。
- 示例冒烟：guest 公开 view 0、guest 草稿 40300、作者 view 0、管理员 Before view/delete 0、非作者 update 40300、无 token create 40100、作者 create/update 0、404 透传 40400，服务日志无 `level=ERROR`。
- 文档同步：`docs/policy.md`、`docs/README.md`、`docs/auth.md`、`docs/web.md`、`docs/manual/policy.md`、`docs/manual/README.md`、`docs/manual.md`、根 `README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`、`CHANGELOG.md`。

## 1.27.1 - 2026-12-24

### 修复

- **脚手架生成文件格式与模板说明**：
  - `scaffold.Generate` 在改写模块路径后对 `.go` 文件执行 `go/format`，修复新项目模块路径不是 `github.com/...` 时生成文件 import 排序不符合 `gofmt` 的问题（如 `gsf-demo` 产生 5 个未格式化文件）。
  - `examples/app/.env.example` 与完整版模板同步修正注释：配置文档链接改为指向框架仓库 `docs/configuration.md` 与各模块文档，不再指向生成项目中不存在的 `docs/*.md` 路径。
  - `README.md` 补充 `gsf make` 前置依赖说明（`repo` 需 `model`、`service` 需 `repo`、`handler` 需 `service`、`seeder` 需 `factory`，子包需同子包前置）。
  - 新增 `scaffold` 测试断言：以显式模块路径生成的所有 `.go` 文件均通过 `go/format`。

### 验证

- `go test -count=1 ./scaffold` 通过（含生成、模板同步与生成项目 E2E）。
- 用本地 `gsf new` 重新生成临时项目后 `gofmt -l .` 无输出；`examples/app/.env.example` 与模板字节一致。
- `/Users/maple/Code/gsf-demo` 验证：`go build ./...`、`go vet ./...`、`gofmt -l .` 通过；迁移、填充、HTTP 接口、队列 Worker、定时任务、`gsf build` 与 `gsf make` 链路实际运行通过。

## 1.27.0 - 2026-12-24

### 新增

- **用户开发者使用手册（阶段 33，T159–T165）**：
  - `docs/manual/README.md` 作为手册入口，提供分组导航、27 个示例与 31 份设计文档覆盖矩阵及写作约定；`docs/README.md` 与根 `README.md` 链接手册入口。
  - 按模块、按功能编写教程页面：`getting-started`、`config`、`logging`、`i18n`、`validation`、`http`、`routing`、`apidoc`、`httpclient`、`database`、`redis`、`filesystem`、`cache`、`queue`、`schedule`、`auth`、`cookie`、`session`、`csrf`、`captcha`、`websocket`、`event`、`notification`、`view`、`console`、`make`、`utils`、`app`；每页包含能做什么、运行前准备、快速开始、功能分节、常见问题与相关链接，代码片段取自 `examples/`。
  - 示例补缺与修复：`examples/config` 改用项目 `logging`；`examples/logging` 失败演示改为 `Warn` 以符合“无 `level=ERROR`”验收；`examples/http` 增加 `RequestID`/`AccessLog`/`BodyLimit`/`Timeout`；`examples/apidoc` 增加 `docs:generate` 命令模式；`examples/cache` 增加自定义驱动注册与 `ClearPrefix` 演示；`examples/schedule` 显式演示异步/同步模式；`examples/database` 修复单条创建与 Seeder 同为 `WithSeed(42)` 导致的邮箱唯一约束冲突；`examples/filesystem` 移除过时未实现注释；`examples/redis` 增加 Lua `Eval` 演示；`examples/cookie` 增加加密 Cookie 读取端点。
  - `docs/manual.md` 状态改为 `已实现`；阶段 33 任务表迁入 `docs/archive/tasks-completed.md`。

### 验证

- `go build ./examples/...`；`go vet ./examples/...`；`test -z "$(gofmt -l .)"`。
- 手册结构/覆盖/链接：`page_check` 全部页面通过、`coverage_check` 通过、`link_check` 无断链、`! grep -l '^> 状态：草稿' docs/*.md`。
- 示例命令与测试按 T159–T165 各任务验收执行并记录：`examples/app` 测试、`examples/view` 模板测试、各服务示例 curl 断言、`examples/event`/`notification`/`utils`/`console` 运行断言。

## 1.26.0 - 2026-12-24

### 新增

- **`httpclient` 轻量出站 HTTP 客户端**（可选独立包，不读 `.env`、不进入 `app` 装配、不新增第三方依赖）：
  - `New` 与代码选项 `WithTimeout`（默认 10s，整次调用覆盖全部重试，保留调用方更短 ctx deadline）、`WithRetry`（默认 0；仅幂等 GET/HEAD/PUT/DELETE 对 408/429/5xx 与可重试传输错误重试，退避 `min(200ms*2^(n-1), 2s)`，ctx 取消停止，重试前关闭响应体）、`WithLogger`（nil 回退 `slog.Default()`）。
  - JSON 便捷方法 `Get`/`Post`/`Put`/`Patch`/`Delete`：请求 JSON 编码 + `Content-Type: application/json`、2xx 自动解码、空响应成功、`result=nil` 丢弃响应体；JSON 序列化/解码失败包装（含 method 与展示 URL）。
  - `Request` 构建器：`NewRequest(ctx, method, url).Header(...).Query(...).JSON(...)/Body(...).Do(result)`；Header 为 Set 语义、Query 追加并保留原 query、JSON/Body 互斥后者生效、`Body` 不自动设置 `Content-Type`；请求体可重放时（JSON、bytes/strings reader、`http.NoBody`）重试重放，流式 body 只发送一次。
  - 非 2xx 返回 `*httpclient.Error`（`Method`/展示 `URL`/`StatusCode`/`Status`/截断 `Body` 512 rune 追加 `...`）；展示 URL 去掉 userinfo/query/fragment，非法/相对返回 `<invalid-url>`，`*url.Error` URL 替换且保留 `errors.Is/As` 链。
  - 每次尝试 debug 日志 `httpclient request`（`method`/展示 `url`/`status`/`duration`/`attempt`/`err`），不记录请求头/请求体/响应体；query、userinfo、fragment 不出现在日志与错误中。
  - `HTTPClient()` 返回底层 `*http.Client`（不注入 `Timeout`）；`CloseIdleConnections` 幂等；nil Client/Request 安全；`Client` 并发安全。
  - 示例 `examples/httpclient`（本地模拟服务，无 `.env.example`，直接在示例目录 `go run .`）。

### 验证

- `go test -count=1 -v ./httpclient -run '^(TestJSON|TestRequest|TestRetry|TestTimeout|TestLogging)$'`；`go test -race -count=1 -v ./httpclient -run '^TestConcurrent$'`。
- `go build -o /dev/null ./examples/httpclient`；`(cd examples/httpclient && go run .)`。
- `go vet ./httpclient ./examples/httpclient`；`test -z "$(gofmt -l httpclient examples/httpclient)"`。
- 文档同步：`docs/httpclient.md`（`已实现`）、`docs/configuration.md`、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`。

## 1.25.0 - 2026-12-24

### 变更（破坏性）

- **`app` 改为显式模块装配（`Options.Modules`）**：核心模块（config/logging/i18n/validation/web/console/schedule）始终装配；可选模块由 `app.Options.Modules` 显式声明，默认零值 = 不装配（不读取、不校验对应 env，`App` 字段为 nil，不注册对应命令）：
  - `Modules.Database` / `Modules.Redis` / `Modules.Cache` / `Modules.Queue` / `Modules.Filesystem` 为 bool 开关；`Modules.APIDoc *apidoc.Options` / `Modules.WebSocket *websocket.Options` 非 nil 启用。
  - 启用后读取对应 env 配置：缺失键取默认值，非空非法值或缺失必填项启动失败（如启用 Database 但无任何 `DB_*`；启用 Queue 默认 redis 驱动但未启用 `Modules.Redis`）。
  - 依赖不隐式启用：`Seeders` → `Modules.Database`；`Jobs`/`QueueEvents` → `Modules.Queue`；Cache/Queue 选 `redis` → `Modules.Redis`，选 `database` → `Modules.Database`。
  - 移除 `app.Options.APIDoc`（改到 `app.Options.Modules.APIDoc`）；仅配置 `API_DOCS_*` 不再启用 apidoc。
  - 新增 `App.WebSocket *websocket.Hub` 与 `websocket.Options`（`Subprotocols`/`CheckOrigin`/`Logger`）；`App.Close()` 自动关闭 Hub。
  - Cache/Filesystem 不再始终装配：未启用时 `App.Cache`/`App.Filesystem` 为 nil。
  - `app/modules.go` 定义 `Modules`；`app.New` 只为启用模块读取配置；相关文档（`docs/app.md`、`docs/configuration.md`、`docs/config.md`、模块文档、`docs/scaffold.md`）与 `examples/app`、双模板、测试同步。

### 升级须知

- 现有 `app` 项目需在 `app.Options.Modules` 显式启用原先依赖的模块（示例：`Modules: app.Modules{Database: true, Cache: true, Queue: true, Filesystem: true}`）；否则 `App.DB/Cache/Queue/Filesystem` 为 nil 且不注册 `db:*`/`queue:work`。
- 启用 `Modules.Queue` 时默认驱动为 `redis`，须同时启用 `Modules.Redis`，或设置 `QUEUE_DRIVER=database` 并启用 `Modules.Database`；Cache 选 `redis`/`database` 驱动同理。
- 仅配置 `API_DOCS_*` 不再启用文档：设置 `Modules.APIDoc`（`&apidoc.Options{}` 使用默认配置）。
- `examples/app` 与完整版脚手架模板已更新为显式 `Modules`；旧 `.env` 中残留的模块键在对应模块未启用时被忽略。

### 验证

- `go test -count=1 -v ./app -run '^(TestModulesAssembly|TestAPIDocAssembly)$'`；`go test -count=1 ./app ./examples/app/... ./scaffold ./websocket ./apidoc/... ./routing`。
- `go build ./examples/app/...`；`go build -o /dev/null ./examples/apidoc`；`go vet ./app ./websocket ./examples/app/...`；`test -z "$(gofmt -l app websocket examples/app scaffold)"`。
- 文档同步：`docs/app.md`、`docs/configuration.md`、`docs/config.md`、`docs/database.md`、`docs/redis.md`、`docs/cache.md`、`docs/queue.md`、`docs/filesystem.md`、`docs/apidoc.md`、`docs/websocket.md`、`docs/console.md`、`docs/scaffold.md`、`docs/auth.md`、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`。

## 1.24.0 - 2026-12-24

### 新增

- **`apidoc` 接入 `app` 装配（配置即启用）**：配置任意 `API_DOCS_*` 键后，`app.New` 在 `opts.Routes` 之后自动调用 `apidoc.Mount` 挂载文档端点（全局中间件生效，隐藏端点不进入自身 spec），自动注册 `docs:generate` 命令，`App.APIDoc` 指向解析后的 `apidoc.Config`；未配置任何 `API_DOCS_*` 键时不读取、不挂载、不注册命令，`App.APIDoc` 为 nil。
  - 新增 `app.Options.APIDoc *apidoc.Options` 定制文档信息与安全方案（Title/Version/Description/BaseURL/SecuritySchemes），同时作用于运行时端点、Scalar 页面与 `docs:generate`；设置 `Options.APIDoc` 但未配置任意 `API_DOCS_*` 键时启动报错；非法 `API_DOCS_*` 值在 `app.New` 统一的 `env.Err()` 检查中报错。
  - 非 `app` 项目或需自定义挂载位置/中间件时仍可手动 `apidoc.Mount` + `apidoc.Command`。
- 新增 `app/app_test.go` `TestAPIDocAssembly`（未配置禁用、前缀启用挂载与命令导出、`Options.APIDoc` 生效、`UI=none`、非法值启动报错、`Options.APIDoc` 依赖配置报错）。

### 升级须知

- 若环境中残留任意 `API_DOCS_*` 键（显式空串也算），升级后 `app.New` 会自动挂载文档端点并注册 `docs:generate`；不需要文档时请删除这些键。
- 已手动在 `Options.Commands` 注册 `apidoc.Command` 且同时配置了 `API_DOCS_*` 的项目会出现同名命令 `docs:generate` 重复注册导致启动失败，请移除手动注册（或删除 `API_DOCS_*` 键改用纯手动装配）。

### 验证

- `go test -count=1 -v ./app -run '^TestAPIDocAssembly$'`；`go test -count=1 ./app ./apidoc/... ./routing`。
- `go build -o /dev/null ./examples/apidoc`；`go vet ./app ./apidoc/... ./routing ./examples/apidoc`；`test -z "$(gofmt -l app apidoc routing examples/apidoc)"`。
- 文档同步：`docs/apidoc.md`、`docs/app.md`、`docs/configuration.md`、`docs/console.md`、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md` 更新。

## 1.23.0 - 2026-12-24

### 新增

- **可选 `apidoc` 包**：新增 `github.com/yekern/gin-simple-framework/apidoc`，从路由链文档元数据与 DTO 反射生成 OpenAPI 3.0.3 JSON，可选挂载隐藏原始端点并提供 Scalar UI 与 `docs:generate` 命令；不进入 `app` 装配，无新增第三方依赖，`API_DOCS_*` 仅在 `apidoc.ConfigFromEnv` 读取。
  - 路由文档元数据（`routing`）：新增 `RouteDocs`/`RouteResponseDoc`/`RouteErrorDoc` 与 `Route` 链式 `.Summary`/`.Description`/`.Tags`/`.Deprecated`/`.Hidden`/`.Query`/`.Request`/`.Response`/`.Error`/`.Security`/`.SecurityOptional`/`.Doc`；`RouteInfo` 新增 `Raw`/`Docs`，`Routes()` 返回 `Docs` 深拷贝（slice 与 `Response` 指针）；`routing` 不 import `apidoc`。
  - DTO Schema 反射（`apidoc/internal/schema`）：`Builder.ModelSchema`/`TypeSchema`/`QueryParameters`；基本类型/指针/`time.Time`/`[]byte`/slice/array/map/`TextMarshaler`；匿名 struct 内联、命名 struct `$ref` 与重名消歧、递归终止、嵌入提升与 encoding/json 消歧；`json:"-"`、`doc`/`example`；`binding` 规则映射（`required`/`min`/`max`/`len`/`gte`/`lte`/`gt`/`lt`/`oneof`/`email`/`url`/`uuid`/`alpha`/`alphanum`/`numeric`，未知规则忽略）；query 字段名优先级 `query`>`form`>`json`>字段名；保留名 `ErrorEnvelope` 自动改名；非法 query/不支持类型返回含字段路径的错误。
  - 文档生成（`apidoc.Generate`/`MarshalJSON`）：OpenAPI 3.0.3 强类型结构与稳定 JSON 输出；路径参数转换（`:id`/`*rest` → `{id}`/`{rest}`）、query 参数、`application/json` 请求体、HTTP 200 成功封套（`code` enum `[0]`/`msg`/`data`）、固定 `ErrorEnvelope` 组件、`x-error-codes`（声明顺序、空描述省略、`code<=0` 报错）；`.Security`/`.SecurityOptional` 仅输出被引用方案并校验方案定义（http/apiKey）；operationId 规则（单方法 `Name`、多方法 `Name_method`、未命名 `method_sanitizedPath` 冲突 `_2`/`_3`、显式名预留与重复报错）；Raw/Hidden/ANY 路由跳过、重复 method+path 报错、空路由生成有效文档；`Options` 默认 Title `API`/Version `dev`、`BaseURL` 去尾斜杠。
  - 配置与运行时挂载（`apidoc.Config`/`DefaultConfig`/`ConfigFromEnv`/`ScalarHTML`/`Mount`）：读取 `API_DOCS_PATH`（默认 `/docs`）、`API_DOCS_SPEC_PATH`（默认 `/openapi.json`）、`API_DOCS_UI`（`scalar`/`none`，默认 `scalar`）、`API_DOCS_SCALAR_JS_URL`（默认固定版本 CDN）；空串取默认且不记错，非空非法值记 `env.Err()` 并回退，四键无论 UI 都校验；`Mount` 拒绝 nil 引擎并校验直接构造的 `Config`，在 `Build` 前注册隐藏原始 GET spec 与（`UI=scalar` 时）Scalar 页面，首次请求懒生成并缓存，生成失败记 error 日志并返回 500 纯文本；页面标题使用解析后的 `Options.Title`（空则 `API`）。
  - CLI（`apidoc.Command`）：返回 `docs:generate`，`--out` 自动创建父目录写文件（默认 stdout）、`--format` 仅支持 `json`；运行先 `engine.Build()`（错误透传），nil 引擎报错；实现位于 `apidoc` 包而非 `console/commands`。
- 新示例 `examples/apidoc` 与 `.env.example`（路由链文档元数据 + `Mount`，`/openapi.json` 与 `/docs`）。
- `docs/configuration.md` 新增 `API_DOCS_*` 汇总与手动接入清单；`docs/console.md` 补充可选 `docs:generate` 命令；`docs/apidoc.md` 状态改为 `已实现`；`docs/routing.md` 同步 `RouteInfo`/`RouteDocs`/链式文档方法。

### 验证

- `go test -count=1 -v ./apidoc ./routing -run '^(TestConfig|TestRouteDocs|TestGenerate|TestOperationID|TestScalarHTML|TestMount|TestDocsGenerate)$'`；`go test -count=1 -v ./apidoc/internal/schema -run '^TestSchema$'`。
- `go build -o /dev/null ./examples/apidoc`；`go vet ./apidoc/... ./routing ./examples/apidoc`；`test -z "$(gofmt -l apidoc routing examples/apidoc)"`。
- 文档同步：`docs/apidoc.md` 状态改为 `已实现`，`docs/configuration.md`、`docs/console.md`、`docs/routing.md`、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`（阶段 30 归档）更新。

## 1.22.0 - 2026-12-24

### 新增

- **可选 `captcha` 包**：新增 `github.com/yekern/gin-simple-framework/captcha`，统一 `Captcha` 接口下提供图片验证码与行为验证码；不进入 `app` 装配，业务代码不直接 import 底层验证码库，`CAPTCHA_*` 仅在 `captcha.ConfigFromEnv` 读取。
  - 配置与接口：`Config`/`DefaultConfig`/`ConfigFromEnv` 读取 8 个 `CAPTCHA_*` 键（`MODE`、`TYPE`、`LENGTH`、`WIDTH`、`HEIGHT`、`BEHAVIOR_TYPE`、`TOLERANCE`、`TTL`）；枚举去空白转小写，空串取默认（不记错），非法枚举记 `env.Err()` 并回退；类型化键显式空串/解析失败/非正值记 `env.Err()` 并回退；`New(cfg, *cache.Cache)` 拒绝 nil cache、未知 mode/type/behavior_type、负值并返回含字段名的错误，空串/零值取默认，全部 8 字段都校验；`Payload` 带 JSON tag（`mode`/`image`/`background`/`puzzle`/`thumb`，`omitempty`）。
  - image 模式：基于 `base64Captcha` 的 `digit`/`char`/`math`/`audio`，driver 直接生成并把答案存到 `captcha:image:<id>`；答案比较去空白+大小写不敏感+常量时间比较；存储失败返回包装错误。
  - behavior 模式：基于 `go-captcha` 的 `slide`/`drag`/`click`/`rotate`，`go-captcha-assets` 背景/拼图/字体资源用 `sync.Once` 只加载一次（失败 `New` 报错、不联网）；`Generate` 生成 16 字节 hex id，返回 `Background`+`Puzzle`（slide/drag）或 `Background`+`Thumb`（click/rotate）data URI，答案以 `cache.Put[behaviorAnswer]` 存到 `captcha:behavior:<id>`。
  - 一次性校验与容差：`Verify` 用 `cache.Pull` 原子取出并删除，任何一次尝试（错误/空/畸形答案）都消耗挑战，重放失败；slide 接受裸 `x` 或 `x,y`，drag 必须 `x,y`，click 需有序坐标且数量一致，rotate 接受整数角度；容差内通过、超容差拒绝；TTL 过期、未知 id、缓存错误按未命中处理。
- 新示例 `examples/captcha` 与 `.env.example`（获取挑战 + 登录一次性校验，默认 memory cache）。
- `docs/configuration.md` 新增 `CAPTCHA_*` 汇总与「仅在业务代码手动接入」清单；`docs/captcha.md` 状态改为 `已实现`。
- 新增直接依赖：`github.com/mojocn/base64Captcha v1.3.8`、`github.com/wenlng/go-captcha/v2 v2.0.5`、`github.com/wenlng/go-captcha-assets v1.0.7`（传递依赖 `github.com/golang/freetype`、`golang.org/x/image`）。

### 验证

- `go test -count=1 -v ./captcha -run '^(TestConfig|TestImage|TestBehavior|TestVerify|TestOneTime|TestTTL)$'`；`go test -race -count=1 -v ./captcha -run '^TestAtomic$'`。
- `go build -o /dev/null ./examples/captcha`；`go vet ./captcha ./examples/captcha`；`test -z "$(gofmt -l captcha examples/captcha)"`。
- 文档同步：`docs/captcha.md` 状态改为 `已实现`，`docs/configuration.md`、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`（阶段 29 归档）更新。

## 1.21.1 - 2026-12-24

### 修复

- **`websocket.Conn.Close` 接受 `1013`（`CloseTryAgainLater`）**：`validCloseCode` 接受 1013，与关闭码常量及文档一致；其余非法码（1004–1006、1012、1014 等）继续返回 `ErrInvalidCloseCode`。
- **文档修正**：`docs/websocket.md` 修正 `web.Timeout` 禁配理由（连接上下文经 `context.WithoutCancel` 剥离请求上下文的 deadline/取消，`web.Timeout` 不会取消已升级的连接，仅可能在连接结束超过超时后记录误导性的 `request timed out` 日志）；示例描述改为实际演示的 `Read`/`ReadJSON`/`SendMessage`/`Broadcast`；收窄 `Config.Logger` 日志说明（仅升级失败与 handler error/panic 由包内记录，连接级读写/心跳/慢客户端错误通过 `Read` 错误与 `Context` 暴露）；写泵并发模型改为写泵负责数据消息与 Ping，Close 帧由终止路径或 `CloseHandler` 通过允许并发调用的 `WriteControl` 写出。
- **内部清理**：删除未使用的 `Conn.logger` 字段及 `newConn` 的 logger 参数，不改变日志行为。
- **补齐回归测试**：房间隔离与 `room==""` 全量广播的区分；接收队列 16 条背压与消息顺序；`Read` 侧 `Message.Data` 所有权；`WEBSOCKET_PONG_WAIT` 非法值回退 60s 与 `Subprotocols` 协商响应；`Conn.Close` 等待 pending 写入且受 `WriteTimeout` 上界约束、返回 `nil`、客户端收到 `1000`。

### 验证

- `go test -count=1 -v ./websocket -run '^(TestConfig|TestUpgrade|TestConn|TestHeartbeat|TestLifecycle|TestHub)$'`；`go test -race -count=1 ./websocket -run '^(TestConn|TestHub|TestLifecycle)$'`。
- `go build -o /dev/null ./examples/websocket`；`go vet ./websocket ./examples/websocket`；`test -z "$(gofmt -l websocket examples/websocket)"`。
- 文档同步：核对 `docs/websocket.md`、`docs/configuration.md` 无失实；`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`（阶段 28 归档）更新。

## 1.21.0 - 2026-12-24

### 新增

- **可选 `websocket` 包**：新增 `github.com/yekern/gin-simple-framework/websocket`，基于 `github.com/gorilla/websocket` 封装 WebSocket 连接与房间广播；不进入 `app` 装配，业务代码不直接 import gorilla，`WEBSOCKET_*` 仅在 `websocket.ConfigFromEnv` 读取。
  - 配置与来源：`Config`/`DefaultConfig`/`ConfigFromEnv` 读取 7 个 `WEBSOCKET_*` 键（`ALLOWED_ORIGINS`、`READ_LIMIT`、`HANDSHAKE_TIMEOUT`、`WRITE_TIMEOUT`、`PING_INTERVAL`、`PONG_WAIT`、`SEND_BUFFER`），非法值记入 `env.Err()` 并回退，`PingInterval >= PongWait` 一并回退；`New` 校验负时长、非正 limit/buffer、跨字段约束与来源并返回含字段错误；默认同源（Origin host == 请求 Host，无 Origin 放行）、`AllowedOrigins` 精确匹配（scheme+host 大小写不敏感，不支持 `*`）、`CheckOrigin` 覆盖。
  - 握手与生命周期：`Hub.Handler` 原始端点（GET + Upgrade 握手、来源拒绝、握手失败明文 HTTP 4xx 不写 JSON 封套、成功升级返回 `(nil,nil)`、nil handle 与已关闭 Hub 升级前报错）；上游中间件鉴权失败不升级；`HandlerFunc` 返回 nil → `1000`、error → `1011` 并记日志（`component=websocket`）、panic → 包内 recover + `1011`；连接上下文保留握手请求值并在关闭时取消，`c.Request.Context()` 同步；`Conn.Close` 写 Close 帧阻塞至写出或 `WriteTimeout`、幂等，拒绝非法关闭码与原因。
  - 读写与心跳：内部读/写泵；`Read`/`ReadJSON`/`Send`/`SendMessage` 支持文本/二进制/JSON、`SendMessage` 复制数据；读限制以 `1009` 关闭并返回 `*CloseError{Code:1009}`，对端 Close 返回 `*CloseError`，断开/写失败/慢客户端 `1013` 返回包装 `ErrClosed`；发送队列容量 `SendBuffer`，满队返回 `ErrSendQueueFull` 并以 `1013` 断开；写泵按 `PingInterval` 发 Ping，读泵按 `PongWait` 续期，超时以 `1001` 关闭；单次写超过 `WriteTimeout` 关闭连接。
  - Hub 房间与停机：`Join`/`Leave`/`Broadcast`/`BroadcastMessage`/`Count`/`Close`；房间名区分大小写、空房间名忽略、`room==""` 针对全部登记连接；`Broadcast` 只做一次 JSON 编码并返回入队数，慢/已关闭连接跳过；经 `Hub.Handler` 升级的连接自动登记、关闭后自动清理；`Hub.Close` 幂等、以 `1001` 关闭全部连接并等待，之后新请求升级前返回 `ErrClosed`、`Broadcast` 返回 `ErrClosed`、`Count` 为 0。
- 新示例 `examples/websocket` 与 `.env.example`（`/ws/echo` 与 `/ws/rooms/:room`、停机关闭）。
- `docs/configuration.md` 新增 `WEBSOCKET_*` 汇总与「仅在业务代码手动接入」清单；`docs/websocket.md` 状态改为 `已实现`。

### 验证

- `go test -count=1 -v ./websocket -run '^(TestConfig|TestUpgrade|TestConn|TestHeartbeat|TestLifecycle|TestHub)$'`；`go test -race -count=1 ./websocket -run '^(TestConn|TestHub)$'`。
- `go build -o /dev/null ./examples/websocket`；`go vet ./websocket ./examples/websocket`；`test -z "$(gofmt -l websocket examples/websocket)"`。
- 文档同步：`docs/websocket.md` 状态改为 `已实现`，`docs/configuration.md`、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`（阶段 27 归档）更新。

## 1.20.0 - 2026-12-24

### 新增

- **可选 `event` 包**：新增 `github.com/yekern/gin-simple-framework/event`，提供可选的进程内泛型事件分发；不进入 `app` 装配、不读环境变量，由业务显式构造 `event.New(...)` 并注入。
  - 监听注册：`Listener`、`Listen[E]`（`E` 为具体类型、接口或 `any`）、`ListenQueued[E,J]`（派发时调用 `queue.Dispatch` 入队并返回队列错误）、`ContinueOnError`（返回副本）；`New` 校验并拒绝 nil handler、零值监听器、nil 队列与 nil job。
  - 派发：`Dispatcher.Dispatch` 按注册顺序在调用方 goroutine 同步执行匹配监听器（精确类型、接口实现或 `any`），默认首错停止，`ContinueOnError` 继续执行并 `errors.Join` 合并错误；`nil` 事件返回 `ErrNilEvent`；`ctx` 原样传递；监听器 panic 不 recover；`Dispatcher` 构造后只读，支持并发 `Dispatch`/`HasListeners`/`Listeners`；nil 分发器安全。
  - 元数据：`Info`、`Dispatcher.HasListeners`、`Dispatcher.Listeners`（按注册顺序返回副本，含事件名、监听函数名、`Queued`、`ContinueOnError`）。
- 新示例 `examples/event`（精确/接口监听、`ContinueOnError`、`Listeners` 元数据）。

### 验证

- `go test -count=1 -v ./event -run '^(TestListen\|TestDispatch\|TestListeners\|TestQueued)$'`；`go test -race -count=1 ./event -run '^TestDispatch$'`；`go test -race -count=1 ./event -run '^(TestDispatch\|TestQueued)$'`。
- `go build -o /dev/null ./examples/event`；`go vet ./event ./examples/event`；`test -z "$(gofmt -l event examples/event)"`。
- 全仓最终验收：`go test -count=1 ./...`；`go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth`；`CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth`；`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`；`go vet ./...`；`gofmt` 与 §6 文档链接/草稿检查。
- 文档同步：`docs/event.md` 状态改为 `已实现`，`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`（阶段 26 归档）更新。

## 1.19.0 - 2026-12-24

### 新增

- **可选 `notification` 包**：新增 `github.com/yekern/gin-simple-framework/notification`，提供频道化消息投递与站内消息收件箱；不进入 `app` 装配，频道由代码注册。
  - 配置与收件箱：`Config`/`ConfigFromEnv` 读取 `NOTIFICATION_DB_CONNECTION` 与 `NOTIFICATION_DB_TABLE`（默认 `notifications`，空表名归一，非法表名记入 `env.Err()` 并回退）；`NewInbox` 校验表名、数据库管理器与连接解析；`CreateInboxTable`/`DropInboxTable` 创建/删除站内消息表（`id`/`recipient`/`type`/`title`/`body`/`link`/`data`/`read_at`/时间戳与 `recipient` 索引）。
  - 站内消息：`StoredMessage`、`List`（按 `id DESC`、`UnreadOnly`、`Limit` 默认 20 上限 100、`Offset` 校验）、`UnreadCount`、`MarkRead`（只更新未读行且幂等）、`MarkAllRead`、`Delete`；所有查询按收件人隔离，`Data` 以 JSON 存取并在非法值时返回错误。
  - 频道与通知器：`Text`、`Messages`、`Notification[N]`、`Channel`、`NewChannel[N,R,M]`（名称 `^[a-z][a-z0-9_]*$`、重名与 nil `route`/`send` 由 `New` 拒绝）、`Notifier`/`New`/`Send`/`Channels`（先准备全部收件人并校验频道/载荷/路由，再按收件人顺序与频道注册顺序投递；缺省/nil/`route=false`/收件人类型不匹配跳过；准备失败不投递任何消息；投递首错停止且错误含频道名与收件人键；零收件人 no-op；nil 通知报错）；`InboxChannel` 写入站内消息，`LogChannel` 以 Info 级别记录结构化字段（nil logger 使用 `slog.Default()`）。
- 新示例 `examples/notification` 与 `.env.example`（建表、发送、未读列表/计数、标记已读）。

### 验证

- `go test -count=1 -v ./notification -run '^(TestConfig\|TestChannel\|TestSend\|TestInbox\|TestLogChannel)$'`；`go test -race -count=1 ./notification -run '^TestSend$'`；`go test -count=1 -v ./notification -run '^TestDatabaseIntegration$'`（未设 `TEST_MYSQL_DSN`/`TEST_POSTGRES_DSN` 时 skip）。
- `go build -o /dev/null ./examples/notification`；`go vet ./notification ./examples/notification`；`test -z "$(gofmt -l notification examples/notification)"`。
- 文档同步：`docs/notification.md` 状态改为 `已实现`，`docs/configuration.md`（新增 `NOTIFICATION_*` 汇总）、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`（阶段 25 归档）更新。

## 1.18.0 - 2026-12-24

### 新增

- **`gsf build` 编译与版本注入命令**：在项目根或任意子目录把 `./cmd/app` 编成目标平台可执行文件；固定 `CGO_ENABLED=0`，默认产物落 `build/<name>[.exe]`；支持 `--package`、`-o/--output`、`--version`、`--os`/`--arch` 与可重复 `--target os/arch` 交叉/多目标编译；版本按 `--version` > `git describe --tags --always --dirty` > `dev` 解析并通过 `-ldflags "-X main.version=<版本>"` 注入；stdout/错误/退出码契约见 `docs/build.md`。
- **可注入版本入口**：`examples/app` 与两套脚手架模板的 `cmd/app/main.go` 改为 `var version`（默认值不变：完整版/示例 `1.0.0`、`--mini` `0.1.0`），完整版模板与示例保持字节一致；生成文件数 21/5 不变。

### 变更

- 根 `.gitignore` 与两套模板 `.gitignore` 增加 `build/` 忽略项。
- `gsf build` 单目标显式空 `-o/--output` 改为用法错误（退出码 2），与多目标行为一致；二进制名回退规则补充拒绝跨平台非法文件名字符、Windows 保留设备名与结尾点号；README 补充 `gsf build` 入口与用法。

### 验证

- `go test -count=1 -v ./cmd/gsf -run '^TestBuild'`；`go test -count=1 -v ./scaffold -run '^(TestTemplate|TestGenerate)$'`；`go test -count=1 -v ./examples/app/...`。
- `go vet ./cmd/gsf ./scaffold ./examples/app`；`test -z "$(gofmt -l .)"`；§6 文档链接检查与草稿检查通过。
- 文档同步：`docs/build.md` 状态改为 `已实现`，`docs/README.md`、`docs/scaffold.md`、`docs/make.md`、`docs/configuration.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md` 更新（阶段 24 完成并归档）。

## 1.17.0 - 2026-12-23

### 新增

- **独立 `view` 包**：新增 `github.com/yekern/gin-simple-framework/view`，基于 `html/template` 的可选视图引擎；不进入 `app` 装配，由业务手动 `view.New` 构造 `*Engine` 并注入 handler；模板可来自本地磁盘或 `fs.FS`（`go:embed`）。
- `view.Config`/`ConfigFromEnv` 读取 `VIEW_PATH`（默认 `resources/views`，显式空串归一默认）；`FS` 非 nil 时 `Root` 为 FS 内前缀；`Funcs` 在解析前注册自定义模板函数。
- `view.New` 递归扫描 `.html`，按相对路径映射点分视图名（`users/index.html` → `users.index`），拒绝非法名称/重名/语法错误；为每个视图独立编译其 `{{template}}`/`{{block}}`/`{{define}}` 引用闭包，布局 block 默认内容可被页面覆盖且不同页面 block 互不泄漏；缺失引用启动时报错，循环引用按已访问集合终止。
- `Engine.Render`（缓冲返回字节，失败返回 `nil+err`；自动转义、`template.HTML` 原样、struct/map/nil 数据）、`Engine.Write`/`WriteStatus`（200/指定状态 + `text/html; charset=utf-8`，渲染失败不写响应体）、`Engine.Exists` 与 `ErrNotFound`；错误文本包含视图名且不转储渲染数据。
- 新示例 `examples/view`（`go:embed` 加载 `templates/`、`layouts/base.html` 与 `home.html` 布局）与 `.env.example`。

### 验证

- `go test -count=1 -v ./view -run '^(TestNew|TestLayouts|TestRender|TestWrite|TestErrors)$'`；`go test -race -count=1 ./view -run '^TestRender$'`；`go test -count=1 ./view`。
- `go test -count=1 -v ./examples/view`；`go build -o /dev/null ./examples/view`；`go vet ./view ./examples/view`；`test -z "$(gofmt -l view examples/view)"`。
- 文档同步：`docs/view.md` 状态改为 `已实现`，`docs/README.md`、`docs/configuration.md`（新增 `VIEW_PATH` 汇总）、`docs/tasks.md`、`docs/archive/tasks-completed.md` 更新（阶段 23 view 完成并归档）。

## 1.16.0 - 2026-12-23

### 新增

- **独立 `csrf` 包**：新增 `github.com/yekern/gin-simple-framework/csrf`，提供基于 `cookie.Jar` 签名 Cookie 的无状态双提交 CSRF 保护；不进入 `app` 装配，不读取 `CSRF_*` 环境变量。
- `csrf.Options`/`Protector`/`New`：默认 `Cookie=XSRF-TOKEN`、`Header=X-CSRF-TOKEN`、`CookieHeader=X-XSRF-TOKEN`、`Field=_token`、`Lifetime=2h`；校验名称、时长与 `cookie.Jar` 可签名（未配置 `COOKIE_KEY` 返回错误）。
- 安全方法 `GET`/`HEAD`/`OPTIONS`/`TRACE` 自动签发/复用签名令牌 Cookie（`HttpOnly=false`、属性继承 Jar、过期/篡改重签）；`Token(c)` 读取上下文原始 token。
- 非安全方法校验有效 Cookie 与匹配 token：`X-CSRF-TOKEN`、`X-XSRF-TOKEN`、表单 `_token`（urlencoded/multipart，1 MiB 上限并完整恢复 body），常量时间比较；失败设置 `X-CSRF-Error: token-mismatch` 并返回 `40300` 封套；拒绝 query/JSON token。
- `Rotate(c)` 生成新 token、立即写新签名 Cookie 并更新上下文 `Token(c)`。
- 新示例 `examples/csrf`（表单提交与令牌轮换）与 `.env.example`。

### 验证

- `go test -count=1 -v ./csrf -run '^(TestOptions|TestIssue|TestErrors|TestProtect|TestFormBody|TestRotate)$'`；`go test -count=1 ./csrf`。
- `go build -o /dev/null ./examples/csrf`；`go vet ./csrf ./examples/csrf`；`test -z "$(gofmt -l csrf examples/csrf)"`。
- 文档同步：`docs/csrf.md` 状态改为 `已实现`，`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md` 更新（阶段 22 csrf 完成并归档）。

## 1.15.0 - 2026-12-23

### 新增

- **独立 `session` 包**：新增 `github.com/yekern/gin-simple-framework/session`，提供可选的服务端会话（Cookie 只保存随机不透明 Session ID，数据存 Memory/Database/Redis Store）；不进入 `app` 装配，由业务代码手动 `session.Open` 并挂载 `Manager.Middleware()`。
- `session.Config`/`ConfigFromEnv` 读取 6 个 `SESSION_*` 键（`SESSION_DRIVER` 默认 `database`、`SESSION_LIFETIME=2h`、`SESSION_COOKIE=session`、`SESSION_DB_CONNECTION`、`SESSION_DB_TABLE=sessions`、`SESSION_REDIS_CONNECTION`）；非法值记入 `env.Err()` 并回退默认，驱动名归一为小写；`Open`/`New` 校验时长、Cookie/表名、`cookie.Jar`、driver 对应 Manager/连接，并支持显式 Store 注入。
- `Manager.Middleware()` 请求生命周期：校验/加载会话、无效或不存在 ID 重新生成、handler 前写 Session Cookie（继承 Jar 属性且 `HttpOnly=true`）、已有会话刷新 TTL、未触碰新会话不落库、加载失败 `c.Fail` 中止、保存失败记录 `component=session` 日志；`session.From(c)` 读取当前会话。
- `Session` 数据 API `Put/Get/Has/Exists/All/Forget/Flush` 与泛型 `Value/ValueOr/Pull`（JSON 存取、不可编码返回错误、`All` 深拷贝）；Flash 生命周期 `Flash`/`Now`/`Reflash`/`Keep`/`Forget` 与保存时 aging；ID 轮换 `Regenerate`/`Invalidate`/`Destroy`（旧 ID 删除、Cookie 立即生效）。
- `Store` 接口与三种内置实现：并发安全惰性过期的 `MemoryStore`；`DatabaseStore`（`sessions` 表 `id`/`payload`/`expires_at` 与索引、SQLite/MySQL/PostgreSQL 方言 upsert、`PurgeExpired`、`CreateTable`/`DropTable`）；`RedisStore`（复用 `*redis.Client`，key `<连接前缀>session:<id>`，TTL 由 Redis 管理）。
- 新示例 `examples/session`（memory 驱动、登录后 ID 轮换、Flash 提示、登出销毁）与 `.env.example`。

### 验证

- `go test -count=1 -v ./session -run '^(TestConfig|TestNew|TestData|TestStoreMemory|TestMiddleware|TestFlash|TestRegenerate|TestStoreDatabase|TestStoreRedis)$'`；`go test -race -count=1 ./session -run '^TestStoreMemory$'`；`go test -count=1 -v ./session -run '^TestDatabaseIntegration$'`（未设环境变量时跳过）；`go test -count=1 -v ./session -run '^TestRedisCluster$'`（未设环境变量时跳过）。
- `go build -o /dev/null ./examples/session`；`go vet ./session ./examples/session`；`test -z "$(gofmt -l session examples/session)"`；`go test -count=1 ./session`。
- 文档同步：`docs/session.md` 状态改为 `已实现`，`docs/README.md`、`docs/configuration.md`（新增 `SESSION_*` 汇总）、`docs/tasks.md`、`docs/archive/tasks-completed.md` 更新（阶段 21 session 完成并归档）。

## 1.14.0 - 2026-12-23

### 新增

- **独立 `cookie` 包**：新增 `github.com/yekern/gin-simple-framework/cookie`（`cookie/config.go`、`cookie/cookie.go`、`cookie/codec.go`），提供普通/签名/加密 Cookie 的显式读写与安全默认属性；不进入 `app` 装配，由业务代码手动构造 `cookie.Jar`。
- `cookie.Config`/`DefaultConfig`/`ConfigFromEnv` 读取 7 个 `COOKIE_*` 键（`COOKIE_KEY`、`COOKIE_PREVIOUS_KEYS`、`COOKIE_PATH`、`COOKIE_DOMAIN`、`COOKIE_SECURE`、`COOKIE_HTTP_ONLY`、`COOKIE_SAMESITE`）；`cookie.New` 校验密钥长度、SameSite 与 `SameSite=None` 需 `Secure=true`，错误不含密钥值。
- `Jar` 构造器 `Plain`/`Session`/`Forever`/`Forget`/`Signed`/`Encrypted` 与读写 `Set`/`Delete`/`Get`/`GetSigned`/`GetEncrypted`；签名使用 HMAC-SHA256、加密使用 AES-256-GCM，`v1` 版本 token 绑定 Cookie 名并支持 `COOKIE_PREVIOUS_KEYS` 轮换与服务端过期校验。
- 错误契约：缺失 Cookie 返回 `http.ErrNoCookie`；`ErrInvalid`/`ErrExpired`/`ErrKeyMissing`；错误文本不含值、密钥或明文。

### 验证

- `go test -count=1 -v ./cookie -run '^(TestConfig|TestNew|TestBuilders|TestPlain|TestSigned|TestEncrypted|TestErrors)$'`；`go test -count=1 ./cookie`；`go build -o /dev/null ./examples/cookie`；`go vet ./cookie ./examples/cookie`；`test -z "$(gofmt -l cookie examples/cookie)"`。
- 文档同步：`docs/cookie.md` 状态改为 `已实现`，`docs/README.md`、`docs/configuration.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md` 更新（阶段 20 cookie 完成并归档）。

## 1.13.0 - 2026-12-23

### 新增

- **SQL 方言适配器 `database.Dialect`**：新增导出类型 `Dialect` 及常量 `DialectMySQL`/`DialectPostgres`/`DialectSQLite`，提供 `ParseDialect`（仅接受小写 `mysql`/`postgres`/`sqlite`）、`DialectorName`（nil 安全）、`QuoteIdentifier`（MySQL 反引号、PostgreSQL/SQLite 双引号并双写转义）、`RebindPlaceholders`（仅 PostgreSQL 将 `?` 依次重写为 `$1`/`$2`…）、`SupportsDeleteReturning`（SQLite/PostgreSQL 为 true）。

### 变更

- `database` Schema 的方言识别与标识符引用改由 `database.Dialect` 提供（`NewSchema` 用 `DialectorName`，`validateDialect` 用 `ParseDialect`，引用委托 `QuoteIdentifier`），DDL 与错误语义不变。
- `cache`/`queue` 数据库驱动删除本地 `cacheQuoteIdentifier`/`cacheRebindPlaceholders`/`queue.rebindPlaceholders`，`resolve()` 返回 `database.Dialect` 并复用其引用/占位符方法；`auth` 数据库 RefreshStore 的 `Consume` 改用 `ParseDialect` + `SupportsDeleteReturning` 分发；现有 SQL、错误文案与业务行为不变。
- 文档同步：新增 `docs/sql-dialect.md`（`已实现`），更新 `docs/database.md`、`docs/schema.md`、`docs/cache.md`、`docs/queue.md`、`docs/auth.md`、`docs/README.md`、`docs/tasks.md`、`AGENTS.md`（T100–T102 完成）。

### 升级须知

- 本版本无破坏性 API 变更；新增的 `database.Dialect` 为可选导出 API，现有调用方无需修改。

### 验证

- `go test -count=1 -v ./database -run '^(TestDialect|TestSchemaSQL|TestSchemaEscaping|TestSchemaComments|TestSchemaValidation|TestSchemaSQLite)$'`；`go test -count=1 -v ./cache -run '^(TestDatabase|TestDatabaseIncrementNonUniqueError|TestAtomic)$'`；`go test -count=1 -v ./queue -run '^(TestDatabaseDriver|TestDatabaseReserveReleaseInterleaving)$'`；`go test -count=1 -v ./auth -run '^(TestDatabaseRefreshStore|TestRefresh)$'`。
- `go vet ./...`；`gofmt -l .`；§6 文档链接检查；`go test -count=1 ./...`。

## 1.12.0 - 2026-12-23

### 新增

- **框架 `app` 装配包**：新增 `github.com/yekern/gin-simple-framework/app`（`app/app.go`、`app/packages.go`），导出 `Options`/`App`/`New`/`Run`/`Close`/`OnClose`/`Package`/`CommandPackage`，内置模块按配置前缀自动装配；原 `examples/app/internal/application` 的装配实现与 7 个装配测试迁入框架 `app/` 包，语义保持不变。

### 变更

- **破坏性：生成项目移除 `internal/application`**：`examples/app` 与 `gsf new` 双模板不再包含本地装配代码；`cmd/app/main.go` 只填 `app.Options` 并调用框架 `app.Run`；`internal/routes` 注册签名为 `func(*routing.Engine, *app.App) error`。
- **破坏性：模板文件数变化**：完整版模板为 `examples/app` 的 19 个非测试文件 + `.gitignore`（20 个内嵌文件，含 `go.mod` 生成 21 个文件）；`--mini` 为 4 个内嵌文件（含 `go.mod` 生成 5 个文件）；`gsf new` 输出计数同步为 `(21 files)` / `(5 files)`。
- 自定义扩展服务保存在 `Package` 实例上并经闭包注入 `Routes`/`Commands`；`App` 字段由框架固定，不提供扩展字段或服务定位器。
- 文档同步：`docs/app.md`、`docs/scaffold.md`、`docs/README.md`、`docs/console.md`、`docs/auth.md`、`docs/tasks.md`、`AGENTS.md`（T84–T86 完成）。

### 升级须知

- 现有项目可保留本地 `internal/application`，但不会获得后续装配修正；切入框架装配需删除本地装配代码、改为导入 `github.com/yekern/gin-simple-framework/app`，并将 `routes.Register` 签名改为 `*app.App`，或直接使用 `gsf new` 重新生成项目。
- 依赖 `gsf new` 输出文件数或模板中 `internal/application` 的脚本/测试需同步更新为完整版 21 个文件、`--mini` 5 个文件。

### 验证

- `go test -count=1 -v ./app -run '^(TestOptionsWiring|TestConfigDrivenAssembly|TestPackages|TestCustomPackages|TestClose|TestLazyConnections|TestConfigErrors)$'`；`go test -count=1 -v ./examples/app/...`；`go build ./examples/app/...`。
- `go test -count=1 -v ./scaffold -run '^(TestGenerate|TestTemplate|TestGeneratedProject|TestMakeGeneratedProject)$'`；`go test -count=1 -v ./cmd/gsf -run '^(TestNewCommand|TestNewErrors|TestVersion)$'`；`go test -race -count=1 ./scaffold -run '^TestGenerate$'`；`go build -o /dev/null ./cmd/gsf`。
- `go vet ./...`；`gofmt -l .`；§6 文档链接检查通过。

## 1.11.0 - 2026-12-23

### 新增

- **内置模块配置即启用**：`application.Options.Packages` 不再用于启用内置模块；Database/Redis/Queue 按配置前缀自动装配（出现任意 `DB_*`/`REDIS_*`/`QUEUE_*` 键即启用，显式空串也算），未配置时 `App.DB`/`Redis`/`Queue` 为 nil 且不注册对应内置命令；Cache（默认 `CACHE_DRIVER=memory`）与 Filesystem（默认 local 磁盘 `storage/app`）始终装配。
- 依赖自动解析：`CACHE_DRIVER=redis` 或已配置 Queue 的 `QUEUE_DRIVER=redis` 自动启用 Redis（未设 `REDIS_*` 时用默认配置）；Cache/Queue 选择 `database` 驱动需要 DB 已配置；Cache/Filesystem 可注册自定义驱动并保持驱动注册表语义。
- 新增 `config.Env.Has(key)` / `HasPrefix(prefix)` 存在性 API（真实环境 + `.env`，显式空串算存在，Group 视图叠加前缀，不解析值、不产生 `env.Err()`）；`database.ConfigFromEnv` 在无任何 `DB_*` 键时返回空 `Config` 且不产生错误。

### 变更

- **破坏性 API**：删除 `application.Database()`、`Redis()`、`Cache()`、`Queue()`、`Filesystem()` 构造函数；`Options.Packages` 仅保留给自定义扩展（`Configure` 在内置模块配置读取之后、统一 `env.Err()` 之前执行，`Init` 在内置模块装配之后按列表顺序执行；自定义驱动须在 `init()` 或 `Configure` 中 `RegisterDriver`）。
- 注册项依赖改为按配置判定：`Options.Seeders` 需要配置 `DB_*`，`Options.Jobs`/`QueueEvents` 需要配置 `QUEUE_*`；`db:*`/`queue:work` 仅在对应模块已配置时注册。
- `examples/app` 与 `gsf new` 完整版模板改用配置驱动装配，`examples/app/cmd/app/main.go` 不再列出内置 Packages；完整版仍 21 个非测试文件/生成 23 个文件、mini 生成 7 个文件。
- 文档同步：`docs/app.md`、`docs/config.md`、`docs/configuration.md`、`docs/database.md`、`docs/redis.md`、`docs/cache.md`、`docs/queue.md`、`docs/filesystem.md`、`docs/scaffold.md`、`docs/auth.md`、`docs/README.md`、`docs/tasks.md`（T78–T83 完成，清理全部「评审中」配置即启用说明）。

### 升级须知

- 使用旧内置构造函数的代码需从 `Options.Packages` 移除 `application.Database()` 等，并改为配置相应环境变量（完整示例默认 `DB_DRIVER=sqlite` + `QUEUE_DRIVER=database` + `CACHE_DRIVER=memory`）。
- 任意残留的 `DB_*`/`REDIS_*`/`QUEUE_*` 键都会启用对应模块并可能触发校验失败；升级时清理不再使用的键。
- 直接调用 `database.ConfigFromEnv` 且未设置任何 `DB_*` 键时现在返回空配置（`Connections` 为空）；需要默认 mysql 连接时须显式设置任意 `DB_*` 键（如 `DB_DRIVER=mysql`）。
- `Options.Seeders` 需要配置 `DB_*`，`Options.Jobs`/`QueueEvents` 需要配置 `QUEUE_*`；未配置时启动直接报错。

### 验证

- `go test -count=1 -v ./config -run '^TestEnvHas$'`；`go test -count=1 -v ./database -run '^TestConfig'`；`go test -count=1 -v ./examples/app/internal/application -run '^(TestConfigDrivenAssembly|TestCustomPackages|TestPackages|TestLazyConnections|TestConfigErrors)$'`；`go test -count=1 ./examples/app/...`。
- `go test -count=1 -v ./scaffold -run '^(TestGenerate|TestTemplate|TestGeneratedProject)$'`；`go test -count=1 -v ./cmd/gsf -run '^(TestNewCommand|TestNewErrors)$'`；`go test -count=1 ./scaffold ./cmd/gsf`。
- `go vet ./config ./database ./examples/app/... ./scaffold ./cmd/gsf`；`gofmt` 与文档链接检查通过。

## 1.10.0 - 2026-12-23

### 变更

- **数据库与 Redis 改为惰性连接**：`database.Open` 对 mysql/postgres 不再调用 `PingContext`，`redis.Open` 不再调用 `Ping`；启动只校验配置并构造句柄/client，连接不可达、鉴权失败与网络错误在首次查询/命令返回。SQLite 例外：`glebarez/sqlite` 的 `Dialector.Initialize` 在 `gorm.Open` 时执行 `select sqlite_version()`，仍在 `Open` 阶段初始化并可能暴露文件/连接错误。
- 配置校验保持启动期失败（非法驱动/字段/连接名/模式、`Cache(database)` 缺 `Database()`、`Cache(redis)`/`Queue(redis)` 缺 `Redis()` 等）；`Packages` 语义不变，仍决定模块是否装配、配置是否读取、`App` 字段是否为 nil 与内置命令是否注册。
- `examples/app` 启用 `Database(mysql)`/`Redis` 且服务指向关闭端口时 `New` 与 `--help` 成功，首次实际查询/命令返回连接错误；`docs/database.md`、`docs/redis.md`、`docs/app.md` 验收与默认值同步。

### 验证

- `go test -count=1 -v ./database -run '^(TestManager|TestManagerFailures|TestOpenDoesNotConnect|TestOpenValidation|TestOpenSQLite)$'`；`go test -count=1 -v ./redis -run '^(TestManager|TestOpenDoesNotConnect|TestStrings|TestJSON|TestLock|TestScript)$'`；`go test -race -count=1 ./database -run '^TestOpenDoesNotConnect$'`；`go test -race -count=1 ./redis -run '^TestOpenDoesNotConnect$'`。
- `go test -count=1 -v ./examples/app/internal/application -run '^(TestLazyConnections|TestPackages|TestConfigErrors)$'`；`go test -count=1 ./database ./redis ./examples/app/...`；`go vet ./database ./redis ./examples/app/... ./examples/redis`；`gofmt` 与文档链接检查通过。

## 1.9.0 - 2026-12-23

### 新增

- **`cache` 内置 `database` 驱动**：`CACHE_DRIVER=database`，新配置键 `CACHE_DB_CONNECTION`（默认 `default`）与 `CACHE_DB_TABLE`（默认 `cache_entries`）；复用 `database.Manager` 命名连接，只当 SQL 执行器用，支持 MySQL / PostgreSQL / SQLite；不支持方言/非法表名/未知连接/缺少 Database manager 在 `Open` 返回错误。
- `DatabaseStore`（`cache.NewDatabase(db, table)`）与迁移辅助 `cache.CreateTable`/`cache.DropTable`：表 `cache_entries`（`key_hash` 主键、`cache_key` 原始 key、`payload` ≤65535 字节、`expires_at` Unix 毫秒、`token` 行版本），表/列带注释；`Put` 方言 upsert；`Get` 惰性清理过期行；`Pull`/`Increment` 用 token 乐观并发（版本冲突重试，不返回虚假 miss）；`ClearPrefix` 用 `LIKE ... ESCAPE '!'` 取候选 + Go 大小写敏感过滤 + 按 `key_hash` 分批删除；新增 `cache.ErrValueTooLarge`。
- `examples/app` 与完整版 `gsf new` 模板新增默认迁移 `20261223_create_cache_entries.go`，完整版模板 21 个非测试文件 / 22 个内嵌文件 / 生成 23 个文件；`examples/cache` 示例与 `.env.example` 增加 database 驱动用法。

### 变更

- **破坏性 API**：`cache.Open(cfg, env, redisMgr, logger)` 改为 `cache.Open(cfg, cache.Dependencies{Env, Redis, DB, Logger})`；`DriverContext` 改为嵌入 `Dependencies` + `Config`；同步更新 `examples/cache`、`examples/app`、`examples/redis`、`scaffold/_template/{app,mini}` 与测试/文档调用点。
- 更新 `docs/cache.md`（database 驱动定稿）、`docs/configuration.md`、`docs/redis.md`、`docs/app.md`、`docs/scaffold.md`、`docs/tasks.md`（T73–T75）。

### 升级须知

- 调用 `cache.Open` 的代码需改为传入 `cache.Dependencies`；只使用 `memory`/`redis`/`file` 驱动时 `DB` 可为 nil。
- 使用 `CACHE_DRIVER=database` 前需确保 `application.Database()` 排在 `application.Cache()` 之前，并先迁移缓存表（应用默认迁移已包含 `cache_entries`，或在自己的迁移中调用 `cache.CreateTable(ctx, schema, "")`）；表名必须与 `CACHE_DB_TABLE` 一致。
- 默认 `CACHE_DRIVER` 仍为 `memory`；新增 `cache_entries` 默认迁移不影响默认行为。DatabaseStore 的 payload 上限为 65535 字节（MySQL `BLOB` 限制），超限返回 `ErrValueTooLarge`。

### 验证

- `go test -count=1 -v ./cache -run '^(TestConfig|TestDriverRegistry|TestDatabase)$'`；`go test -race -count=1 ./cache -run '^TestDatabase$'`；`go test -count=1 ./cache`。
- `go test -count=1 -v ./scaffold -run '^(TestGenerate|TestTemplate|TestGeneratedProject)$'`；`go test -count=1 -v ./cmd/gsf -run '^(TestNewCommand|TestNewErrors)$'`；`go test -count=1 ./examples/app -run '^(TestDBCommands|TestHTTPFlow)$'`；`go build ./examples/cache ./examples/app/... ./examples/redis`；`go vet ./cache ./examples/cache ./examples/app/... ./examples/redis`；`gofmt` 与文档链接检查通过。

## 1.8.0 - 2026-12-23

### 新增

- **`gsf new` 默认生成完整版项目**：模板 `_template/app` = `examples/app` 的 20 个非测试文件 + `.gitignore`（加 `go.mod` 共 22 个文件），包含 user/auth（数据库 `refresh_tokens`）、迁移（users/refresh_tokens/queue_jobs）、seeders、jobs、commands、lang；默认 SQLite + memory cache + database queue + local filesystem，不需要 Redis；`.env.example` 随模板生成但不自动创建 `.env`。
- **`gsf new --mini` 最小骨架**：新增 `scaffold.Options.Mini`（默认 false=完整版）与 `_template/mini`（6 个内嵌文件 + `go.mod` = 7 个生成文件，`Packages` 为空，无 `.env`/DB/Redis 依赖）；`TestMakeGeneratedProject` 显式使用 `Mini: true`。
- `gsf new` 成功输出的 next 按模式区分：完整版 `next: cd <dir> && cp .env.example .env && go run ./cmd/app`；`--mini` `next: cd <dir> && go run ./cmd/app`。

### 变更

- 完整版模板与 `examples/app` 非测试文件由测试做字节级同步；模板模块前缀与 `.env.example` 的 `APP_NAME` 改写保持不变。
- `scaffold` 包 `Generate` 默认使用完整版模板，`--mini` 由 `cmd/gsf new` 透传；`gsf make` 行为不变。
- `docs/scaffold.md` 状态改为 `已实现`，Q-11～Q-15 保持已确认；`docs/README.md`、`docs/app.md`、`docs/tasks.md` 同步。

### 升级须知

- `gsf new <dir>` 默认输出由 7 文件最小骨架变为 22 文件完整版；需要原最小骨架请显式加 `--mini`。
- 完整版运行前需按 `.env.example` 准备 `.env`（默认 SQLite + memory cache + database queue + local filesystem，无 Redis 默认依赖；示例路由手动接入 JWT guard 时需要 `JWT_SECRET`）；默认验收不需要 Redis/miniredis 或外部服务。
- 完整版模板包含 `users`/`refresh_tokens`/`queue_jobs` 迁移与 seeder，`gsf make` 若在完整版项目里生成同名文件会因目标已存在而报错（`TestMakeGeneratedProject` 因此使用 `--mini` 布局）。

### 验证

- `go test -count=1 -v ./scaffold -run '^(TestGenerate|TestTemplate|TestGenerateErrors|TestGeneratedProject|TestMakeGeneratedProject)$'`；`go test -race -count=1 ./scaffold -run '^TestGenerate$'`；`go test -count=1 -v ./cmd/gsf`；`go test -count=1 -v ./cmd/gsf ./scaffold`。
- `go build -o /dev/null ./examples/app/...`；`go build -o /dev/null ./examples/make/...`；`go build -o /dev/null ./cmd/gsf`；`go vet ./scaffold ./cmd/gsf`；`test -z "$(gofmt -l .)"`；`docs/scaffold.md` 无未确认状态残留；文档相对链接检查通过。

## 1.7.0 - 2026-12-23

### 破坏性变更

- **`gsf` CLI 迁至 cobra 并改为子命令树（仅 `cmd/gsf`）**：代码生成命令由扁平的 `gsf make:*` 改为 `gsf make <kind> <Name>`（`<kind>` 为 model/migration/repo/service/handler/job/task/command/factory/seeder/middleware）。
- 移除旧命令 `gsf make:model` 等 `make:*`、`gsf list` 与单横线 `-version`，不保留别名；使用 `gsf --help`/`gsf help`/`gsf completion <shell>`（cobra 内置）与 `--version`（输出 `gsf <version>`）。
- 错误契约保持：用法错误退出码 2（stderr 输出 `error: <消息>` 与出错命令的 usage）；运行错误退出码 1（仅 `error: <消息>`，不打印 usage）；帮助/版本退出码 0。缺/多位置参数、未知命令/子命令、未知 flag 与 `--create`/`--table` 冲突均为用法错误；前置文件缺失提示改为 `gsf make <kind> <Name>`。
- `gsf make migration` 的 `--create`/`--table` 由 cobra/pflag 解析，可写在位置参数前后；两者同时给出返回中文提示 `--create 与 --table 不能同时使用`（退出码 2）。

### 变更

- `scaffold/make.go` 按职责拆分为 `make_target.go`、`make_migration.go`、`make_template.go`、`make_guide.go`、`make_file.go`；`scaffold.Make` 公共 API、错误行为与生成文件内容不变，`examples/make/` 样板字节不变。
- `cmd/gsf` 拆分为 `main.go`、`errors.go`、`project.go`、`new.go`、`make.go`、`make_migration.go`；`go.mod` 增加 `github.com/spf13/cobra v1.10.2`（`pflag`/`mousetrap` 间接依赖），框架 `console`、生成的应用与 `scaffold` 不依赖 cobra。
- `go get` 新增直接依赖 `github.com/spf13/cobra`；`gsf new` 输出与错误前缀保持不变。

### 文档

- `docs/make.md` 状态改为 `已实现`，Q-07～Q-10 确认并回填实现；`docs/scaffold.md` 的 cobra CLI 说明更新为实际实现；`docs/README.md`、`docs/app.md`、`docs/tasks.md` 同步 T65–T67 状态。

### 验证

- `go test -count=1 -v ./cmd/gsf`、`go test -count=1 -v ./scaffold -run '^TestMake'`、`go test -count=1 -v ./scaffold -run '^(TestMakeExamples|TestMakeGeneratedProject)$'`、`go test -count=1 -v ./cmd/gsf ./scaffold` 通过。
- `go build -o /dev/null ./cmd/gsf`、`go build -o /dev/null ./examples/make/...`、`go vet ./scaffold ./cmd/gsf`、`gofmt -l .` 通过；`docs/make.md` 无未确认状态残留，文档相对链接检查通过。

## 1.6.0 - 2026-12-23

### 新增

- **认证数据库 RefreshStore**：`auth.NewDatabaseRefreshStore(db *gorm.DB)` 基于 `refresh_tokens` 表保存 refresh token 哈希；`auth.CreateRefreshTokensTable` / `auth.DropRefreshTokensTable` 提供基于 `database.Schema` 的迁移 helper。`Consume` 在事务内条件删除，仅 `RowsAffected == 1` 成功，保证并发下同一 refresh token 只能消费一次；不保存原始 token，不依赖 Redis。
- **默认 SQLite 开发栈**：`examples/app` 默认启用 `Database/Cache/Queue/Filesystem`（不再默认启用 Redis），默认 SQLite + memory cache + database queue + local filesystem；新增默认迁移 `refresh_tokens` 与 `queue_jobs`；认证路由改用数据库 RefreshStore；`.env.example` 增加 `QUEUE_DRIVER=database`、`CACHE_DRIVER=memory`。

### 变更

- `examples/app` 的 HTTP/DB/命令/E2E 测试改为 SQLite + database queue，无需 Redis/miniredis；Redis 仍作为可选 Package 与独立存储/驱动保留。
- `docs/auth.md` 补充数据库 RefreshStore 设计与验收；`docs/app.md` 默认栈说明更新；`docs/tasks.md` 记录 T71–T72 完成（后续 T65–T67/T68–T70 任务与需求待按新状态重新评估）。

### 验证

- `go test -count=1 -v ./auth -run '^(TestDatabaseRefreshStore|TestRefresh|TestRefreshStore)$'`；`go test -race -count=1 ./auth -run '^TestDatabaseRefreshStore$'` 通过。
- `go test -count=1 ./examples/app/...`、`go test -count=1 -v ./examples/app -run '^(TestHTTPFlow|TestDBCommands|TestMinimalConfig|TestSingleBinaryRoles|TestDefaultCommands|TestShutdown)$'` 通过；`go vet ./auth ./examples/app/...`、`gofmt`、`go build -o /dev/null ./examples/app/...` 通过。

## 1.5.0 - 2026-12-23

### 新增

- **`gsf make:*` 代码生成**：`gsf` CLI 新增 11 个生成命令，在 `gsf` 项目内生成可编译的单文件代码；支持子包路径（`<subpath>/<Name>`，如 `gsf make:handler admin/user` → `internal/handler/admin/user.go`，`package admin`）。
  - `make:model`、`make:migration`（`--create`/`--table`，按名字推导建表/改表/空迁移）、`make:repo`、`make:service`、`make:handler`、`make:job`（队列作业）、`make:task`（定时任务）、`make:command`、`make:factory`、`make:seeder`、`make:middleware`。
  - 生成器 API `scaffold.Make`（`MakeOptions`/`MakeResult`/`MakeKind`）+ 内嵌模板 `scaffold/_template/make/*.go.tmpl`；从当前目录向上找 `go.mod` 读取模块路径；只创建新文件（`O_EXCL`，不覆盖），不修改已有文件，需要注册的地方输出 `next:` 提示。
  - 分层模板链 `model → repo → service → handler`、`model → factory → seeder`；前置文件缺失时返回明确错误并提示先运行的 `make` 命令；子包跨目录引用使用显式 import 别名。
  - 示例样板 `examples/make/`（根包 `user` 与 `admin/role` 子包链）可整体编译。

### 文档

- 新增 [`docs/make.md`](docs/make.md)（状态 `已实现`）；`docs/README.md` 索引与阶段更新；`docs/scaffold.md`、`docs/app.md` 补充 `gsf make:*` 与生成目录约定；`docs/tasks.md` 追加阶段 9（T60–T64，全部已完成）。

### 验证

- `go test -count=1 -v ./scaffold -run '^(TestMakeModel|TestMakeMigration|TestMakeLayered|TestMakeJobsTasksCommands|TestMakeDatabaseMiddleware|TestMakeNames|TestMakeExamples|TestMakeGeneratedProject)$'` 通过。
- `go test -count=1 -v ./cmd/gsf -run '^TestMake'` 通过；`go build -o /dev/null ./examples/make/...`、`go build -o /dev/null ./cmd/gsf` 通过；`go vet ./scaffold ./cmd/gsf`、`gofmt` 通过。

## 1.4.0 - 2026-12-23

### 文档

- 新增 [`docs/configuration.md`](docs/configuration.md)：汇总全部可配置环境变量（`APP_*`、`HTTP_*`、`CORS_*`、`LOG_*`、`DB_*`、`REDIS_*`、`CACHE_*`、`QUEUE_*`、`SCHEDULE_*`、`JWT_*`、`FILESYSTEM_*`），包含可直接复制的汇总示例 `.env` 与逐项配置说明书（类型、默认值、说明、多连接/多磁盘示例），并在 `docs/README.md` 配置参考索引中挂载。

## 1.3.0 - 2026-12-23

### 变更

- **HTTP 监听配置拆分**：`web.ServerConfigFromEnv` 不再读取 `HTTP_ADDR`，改为读取 `HTTP_HOST`（默认空，表示所有网卡）与 `HTTP_PORT`（默认 `8080`，范围 `0–65535`，支持 `0` 由系统分配端口），并通过 `net.JoinHostPort` 拼接 `ServerConfig.Addr`（默认 `":8080"`，IPv6 自动加方括号）。非法端口记录到 `env.Err()` 并回退默认端口。
- 示例 `.env.example` 与 `docs/web.md`、`docs/config.md`、`docs/app.md` 同步改为 `HTTP_HOST`/`HTTP_PORT`。

### 升级须知

- 原先配置 `HTTP_ADDR=127.0.0.1:9090` 改为 `HTTP_HOST=127.0.0.1` + `HTTP_PORT=9090`；只写端口时 `HTTP_PORT=8080` 即可，无需再手写冒号。代码中直接构造 `web.ServerConfig{Addr: ...}` 的用法不变。

## 1.2.0 - 2026-12-23

### 新增

- **utils 工具包**：新增四个只依赖标准库的业务工具包。
  - `str`：`Snake`/`Kebab`/`Camel`/`LowerCamel`（分隔符与驼峰/缩写边界分词）、`Limit`/`Words`（rune/词截断）、`IsBlank`、`Mask`、`Random`（`crypto/rand`、无模偏差）、`Slug`（仅 ASCII）。
  - `collection`：泛型切片 `Unique`/`Diff`/`Intersect`/`Chunk`/`Filter`/`Map`/`GroupBy`/`KeyBy`/`Pluck`/`Concat`/`Flatten`/`First`/`Last` 与 map `Keys`/`Values`/`Pick`/`Omit`/`Merge`；纯函数、nil 进 nil 出、非 nil 空入非 nil 空出。
  - `cast`：严格转换 `ToString`/`ToInt`/`ToInt64`/`ToFloat64`/`ToBool`/`ToDuration`/`ToStringSlice`/`ToIntSlice`，失败包装 `ErrConvert` 且错误不含原值；nil 值报错（nil 切片转换返回 nil 无错误），整数转换拒绝溢出与带小数浮点，`ToFloat64` 拒绝 NaN/Inf，`ToBool`/`ToDuration` 拒绝数字。
  - `datetime`：`LayoutDate`/`LayoutDateTime`/`LayoutClock`、三个格式化快捷函数、显式 `*time.Location` 解析（`ParseDate`/`ParseDateTime`/`ParseIn`）、日/周（周一起始）/月边界，`End = 下一边界 - 1ns`，保留 location 且跨月/闰年/DST 安全。
- `examples/utils` 示例使用四个工具包并可编译。

### 文档

- `docs/utils.md` 状态更新为 `已实现`，验收表头去掉「计划」；`docs/tasks.md` T56–T59 全部标记 `已完成`；`docs/README.md` 当前阶段更新为全部完成。

### 验证

- 四个包测试通过：`TestSlices`/`TestGrouping`/`TestMaps`/`TestInputs`、`TestToString`/`TestNumbers`/`TestBoolDuration`/`TestToSlices`/`TestErrors`、`TestFormat`/`TestParse`/`TestBoundaries`、`TestCase`/`TestLimit`/`TestWords`/`TestIsBlank`/`TestMask`/`TestRandom`/`TestSlug`；`go build -o /dev/null ./examples/utils` 通过。
- T52 §6 最终验收命令全部通过（`go test -count=1 ./...`、race 子集、`CGO_ENABLED=0` 测试、Linux 构建、`go vet ./...`、`gofmt`、CHANGELOG/文档状态与链接检查）。

### 升级须知

- 四个包均为纯函数、无包级可变状态，可直接引入；不引入第三方依赖，不需要迁移既有项目。

## 1.1.0 - 2026-12-23

### 新增

- **新项目脚手架**：新增 `scaffold` 包与 `cmd/gsf` CLI，`gsf new [--module path] [--no-tidy] <dir>` 从内嵌最小模板生成可编译、零外部依赖的新项目（`.env.example`、`.gitignore`、`cmd/app/main.go`、`internal/application/{app,packages}.go`、`internal/routes/routes.go` 与 `GET /ping`、`go.mod`）。
- 生成时重写 Go 模块路径与 `APP_NAME`、写入匹配 CLI 版本的 `go.mod` require（`(devel)`/`+dirty` 不写，交给 `go mod tidy`）；缺省执行 `go mod tidy`，`--no-tidy` 跳过，失败保留已生成文件。
- 目标目录不存在或为空才写入，文件/非空目录报错不覆盖；`gsf` 作为 `console.Application` 提供 `--help`/`--version`，用法错误退出码 2。
- 模板 `internal/application/{app,packages}.go` 与 `examples/app` 同源，由 `scaffold/e2e_test.go` 字节级一致性断言与生成项目编译/运行 E2E（`./app --help`、`serve` 响应 `GET /ping`、SIGTERM 优雅退出）覆盖。

### 修复

- `gsf new .` 在空目录下默认取当前目录名作为模块路径与 `APP_NAME`，不再生成 `module .` / `APP_NAME=.`。
- CLI `new` 的下一步提示改为 `next: cd <dir> && go run ./cmd/app`；`--version` 与写入 `go.mod` 的框架版本同源（`(devel)`/`+dirty` 缺省 `dev`）。

### 文档

- `docs/scaffold.md`、`docs/tasks.md` 状态更新为 `已实现`，`docs/README.md` 当前阶段更新为全部模块已实现（T01–T55 已完成）。
- `docs/tasks.md` §2 示例构建任务枚举补齐 T53，与任务表保持一致。

### 升级须知

- 新增工具无需迁移既有项目；原 `examples/scaffold/` 样板已删除，由 `cmd/gsf` 与 `scaffold/` 替代。
- 生成项目除 `go mod tidy` 拉取依赖外不依赖本机框架源码；本地开发可用 `go run ./cmd/gsf new <dir>`。

## 1.0.0 - 2026-12-22

首个完整版本：16 个框架模块与单二进制 app 示例全部实现。

### 新增

- **配置**：`config.Env` 读取真实环境变量与 `.env`（真实环境变量优先、后传文件覆盖先传、缺失忽略）、类型化取值、`Require`、`List`、`Group` 前缀视图、错误聚合且不泄露值；`config.AppFromEnv` 读取 `APP_*` 全局配置并归一 `PRC`→`Asia/Shanghai`。
- **日志**：基于 `slog` 的 `logging` 配置、`New`、console/file 输出、`daily`/`single` 模式、按配置时区跨天切分与保留清理、`Into`/`From` 上下文传递。
- **国际化与校验**：`i18n.Translator` 消息注册、回退、`Accept-Language` 解析与占位符；`validation.Validator` 集成 go-playground/validator、`binding` tag、json 字段名、内置 `mobile`/`id_card`、自定义规则与中英文错误消息、`InstallGin`/`Translate`。
- **Web 与路由**：`web.Context`、`BizError`、`Wrap`/`WrapWith`/`WrapMiddleware` 统一响应封套与错误分类；内置 `Recovery`/`RequestID`/`AccessLog`/`BodyLimit`/`Timeout`/`Locale` 中间件、CORS 与 `web.Server` 优雅停机；`routing.New`/`Engine`/`RouterGroup`/`Route` 链式注册、命名路由、参数约束、`Timeout`/`Without`、`Resource`、`Fallback`、404/405 与 `URL` 生成。
- **数据库**：多连接 `database.Manager`、统一 `DB_*` 配置与 DSN 生成、纯 Go SQLite、gorm slog 日志适配、`APP_DEBUG` 参数规则、时区 `NowFunc`/会话时区；三方言 `database.Schema` 建表与变更校验、`database.Migrate`/`Rollback`/`MigrateStatus`；Faker、泛型 `Factory[T]` 与 `Seeder`。
- **Redis / Cache**：`redis.Manager` 多连接与 standalone/sentinel/cluster 模式、客户端封装、`ErrNotFound`、`Scan`、`GetJSON`/`SetJSON`、`Lock`/Lua `Eval`/`Script`；`cache.Cache` 驱动注册表、Memory/Redis/File 驱动、泛型 `Get/Put/Pull/Remember`、singleflight、原子能力与前缀清理。
- **队列**：驱动注册表（内置 Redis/Database）、作业注册与 `Envelope`/32hex ID、`Dispatch`/`Bulk`、Worker 重试/超时/DLQ/心跳/租约、成功失败重试死信事件回调、Redis Lua 驱动与 Database 条件更新驱动、`RetryDeadLetters`。
- **定时任务**：5 段 cron 解析与快捷频率、环境/条件约束、`Call`/`Job`/`Exec`、异步/同步执行、钩子、超时/panic 恢复、Redis 分钟抢占与 `WithoutOverlapping` 分布式锁。
- **认证**：可选 `auth.JWT[U]`（HS256 access token）、`Provider`/`GORMProvider`、bcrypt 密码 Helper、一次性 refresh token 与 Memory/Redis `RefreshStore`、`IssuePair`/`Refresh`/`Revoke`、多 Guards claim 隔离与鉴权中间件。
- **文件系统**：多磁盘 `filesystem.Manager`、local 驱动原子写与路径校验、列表/目录操作、S3 驱动上传/下载/流/复制/移动/删除与临时 URL、驱动注册表。
- **命令行**：`console.Application` 注册校验、`help`/`list`/`--version`、flag 解析与退出码映射、表格输出；`console/commands` 提供 `serve`、`route:list`、`db:migrate`/`db:migrate:rollback`/`db:migrate:status`/`db:seed`、`queue:work`、`schedule:run`/`schedule:work`。
- **应用装配**：`examples/app` 单二进制示例与 `application.Options`/`Package`/`CommandPackage` 装配、显式外部模块列表、手动 JWT 注入示例、最小 `.env.example`、HTTP/DB/Queue/Schedule/认证可选集成测试与真实二进制 E2E 测试。

### 修复

- `routing.New` 在创建 gin 引擎前设置 gin 模式，避免 `APP_DEBUG=false` 时 CLI 输出混入 `[GIN-debug]` 警告。

### 升级须知

- 初始版本，无需从旧版本迁移。
- 需要 Go 1.27.3；SQLite 使用纯 Go 驱动，`CGO_ENABLED=0` 可构建和测试。
- 配置遵循最小化原则：真实环境变量优先于 `.env`，其余键使用默认值；完整键与默认值见 `docs/` 对应模块文档。
- `JWT_*` 仅在业务代码手动接入 `auth` 时读取；不需要认证的系统无需配置 `JWT_SECRET`。
- 部署前请替换示例中的 `JWT_SECRET` 等占位值。
