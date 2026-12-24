# 分片实现任务计划

> 状态：已确认｜日期：2026-12-24
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（阶段 0–28 模块均为 `已实现`；`captcha` 已确认（T147–T149 已完成，T150 收尾），`apidoc` 已确认待开发；T01–T146 全部完成）
> 已完成任务归档：[`archive/tasks-completed.md`](archive/tasks-completed.md)（T01–T146，阶段 0–28，只读）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> websocket 规划审查：[`reviews/2026-12-24-websocket-plan/review.md`](reviews/2026-12-24-websocket-plan/review.md)
> captcha/apidoc 规划审查：[`reviews/2026-12-24-captcha-apidoc-plan/review.md`](reviews/2026-12-24-captcha-apidoc-plan/review.md)
> 当前阶段：阶段 29 captcha（T147–T149 已完成，T150 待开始）与阶段 30 apidoc（T151–T156）待开始；阶段 0–28 全部完成并归档；新阶段按依赖顺序追加到本文 §3 / §4，阶段完成后整段迁入归档
> websocket 审查整改：T136–T146 已完成并迁入归档；P1-1、P2-1～P2-3 已修复
> 执行方式：一次只推进一个任务；完成并实际运行验收命令后停下，等待确认，不自动进入下一片
> 设计前置：每个模块的首个任务开工前，对应 `docs/<module>.md` 必须已从「草稿」确认到「已确认」（含默认值）；未确认不开始实现

## 1. 目的与范围

本任务文档把新需求的模块设计（`docs/<module>.md`）拆成可独立开发、可独立测试、可独立审查的行为切片。已完成阶段的任务表与历史进度记录归档在 [`archive/tasks-completed.md`](archive/tasks-completed.md)，只读；本文只保留执行规则、最终验收命令、未立项项与未完成任务。遵循：

- 一次构建一个小任务，禁止把多个模块/多个行为合成一个无法定位问题的大提交；
- 每个任务开工前先读本行行为、对应设计文档章节和验收命令；
- 每个任务完成后必须实际运行验收命令，把输出贴出来再停下；
- 验收命令统一带 `-count=1 -v`；`-run` 正则必须至少命中一个真实存在的测试（输出出现 `=== RUN`），**0 个匹配测试视为失败**，测试名不存在或不匹配同样视为失败；
- 外部环境集成用例（MySQL/PostgreSQL/Redis Sentinel/Cluster/S3/MinIO 等）仍需列入验收命令，未设环境变量时按设计文档 `Skip`，并在报告中逐条注明跳过；
- 设计文档要求的并发用例必须在对应任务验收中运行 `go test -race -count=1`；
- 依赖列中 `Txx–Tyy` 表示该区间内全部任务；`无` 表示无前置；
- 每个示例目录必须在任务验收中出现一次 `go build`（挂在它依赖的最后一个模块任务）；示例统一使用项目 logging 组件，不使用标准库 `log`；示例构建失败回到对应模块任务修复；
- 发现设计文档与实现不一致时，先修文档并确认，不在实现里静默改契约；
- 设计文档评审前置：每个模块的首个任务开始前，对应 `docs/<module>.md` 必须处于 `已确认`（含“待确认（默认值）”已确认）；实现完成时改 `已实现`；不得在草稿或未确认默认值上实现；
- 不顺手重构无关代码、不顺手升级依赖、不夹带未列入本任务的功能；
- 前一个任务未收口不并行开始下一个任务；需要扩大范围时先在本文件追加/拆分任务；
- 默认不执行 `git commit` / `git push`，除非用户明确要求；提交时只提交当前任务涉及的文件；
- 测试默认不依赖外部 MySQL/PostgreSQL/Redis：单元测试使用 SQLite（纯 Go）、miniredis、`httptest`、内存实现或 fake driver；真实服务集成测试用环境变量显式开启，未开启时允许 `Skip` 并在报告中注明“跳过”；
- 示例与实现同步收敛：模块任务收口时其覆盖的示例必须可编译。

## 2. 状态与完成定义（DoD）

状态只使用：`待开始` / `进行中` / `已完成` / `阻塞` / `取消`。

一个任务标记 `已完成` 必须同时满足：

1. 本任务行为已经实现，且没有超出该行范围；
2. 本行验收命令实际运行通过：命令带 `-count=1 -v`，输出中每个声明的测试名至少出现一次 `=== RUN` 且对应测试 PASS；跳过的外部环境用例以 `SKIP` 出现并在报告中逐条列出；**0 个匹配测试、测试名不存在或未实际运行，一律不算通过**（`go test` 退出 0 不代表通过）；
3. 本任务验收列中的示例构建命令 `go build` 通过；
4. 对应设计文档已同步（实现中发现需要修订时先改文档并确认）；对应模块设计文档状态与代码一致；
5. 已把状态改为 `已完成`，并在回复里贴出改动文件、实际执行的命令与关键输出（含 `PASS`/`SKIP` 行）；
6. 等待用户确认后再进入下一任务。

## 3. 阶段总览

已完成阶段：阶段 0–28（T01–T146），任务表与总览见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。

未完成阶段：阶段 29 captcha（T147–T149 已完成，T150 待开始）、阶段 30 apidoc（T151–T156），任务表见 §4。

## 4. 任务清单

待开始阶段按顺序追加如下，列固定为：

```text
| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
```

阶段全部完成后，把该阶段的标题、说明与任务表整段迁入 [`archive/tasks-completed.md`](archive/tasks-completed.md)，§3 只保留一行完成记录。

### 阶段 29：captcha（一次性人机验证：图片 + 行为验证码，T147–T150）

> 设计依据：[`captcha.md`](captcha.md)（`已确认`）。基于 `base64Captcha` + `go-captcha`，挑战答案存当前 `cache.Cache`（`Pull` 原子一次性消费）；不进入 `app` 装配；`CAPTCHA_*` 仅在 `captcha.ConfigFromEnv` 读取。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T147 | 配置、接口与图片模式：`Config`/`DefaultConfig`/`ConfigFromEnv`（8 个 `CAPTCHA_*` 键；枚举空串取默认、非空非法记 `env.Err()` 回退；类型化键空串/解析失败/非正记 `env.Err()` 回退；全部 8 字段校验）；`Captcha` 接口与带 JSON tag 的 `Payload`；`New(cfg, *cache.Cache)` 校验（nil cache、未知 mode/type/behavior_type、负值报错；空串/零值取默认；behavior 构造随 T148 接入）与 image 模式（digit/char/math/audio、driver 直接生成、答案存 `captcha:image:<id>`、去空白+大小写不敏感+常量时间比较、错误包装）；`go.mod`/`go.sum` 新增直接依赖 `base64Captcha`、`go-captcha/v2`、`go-captcha-assets` | `captcha/captcha.go`、`captcha/image.go`、`captcha/*_test.go`、`go.mod`、`go.sum` | 无 | `go test -count=1 -v ./captcha -run '^(TestConfig\|TestImage)$'`；`go list -m github.com/mojocn/base64Captcha github.com/wenlng/go-captcha/v2 github.com/wenlng/go-captcha-assets` | 已完成 |
| T148 | 行为模式：`go-captcha-assets` 背景/拼图/字体资源 `sync.Once` 加载（失败返回错误、不联网）；slide（纵向随机）/drag/click/rotate 构造；`Generate` 生成 16 字节 hex id、返回 `Background`+`Puzzle`/`Thumb` data URI 并以 `cache.Put[behaviorAnswer]` 存答案；`Verify` 接入 `cache.Pull[behaviorAnswer]` 原子消费（答案格式与容差用例在 T149） | `captcha/behavior.go`、`captcha/*_test.go` | T147 | `go test -count=1 -v ./captcha -run '^TestBehavior$'` | 已完成 |
| T149 | 校验协议、一次性、并发与 TTL：image 答案去空白+大小写不敏感+常量时间比较；slide 裸 x 与 x,y、drag 必须 x,y、click 有序坐标数量与目标范围、rotate 角度，容差内通过/超容差拒绝；未知 id、畸形/空答案失败且任何尝试消费挑战；重放失败；memory 与 redis（miniredis）并发 16 次校验仅 1 次成功；TTL 过期（miniredis `FastForward`）失败 | `captcha/image.go`、`captcha/behavior.go`、`captcha/*_test.go` | T147、T148 | `go test -count=1 -v ./captcha -run '^(TestVerify\|TestOneTime\|TestTTL)$'`；`go test -race -count=1 -v ./captcha -run '^TestAtomic$'` | 已完成 |
| T150 | 收尾：`examples/captcha` 编译通过（获取挑战 + 登录一次性校验）；`docs/captcha.md` 状态改 `已实现`；`docs/configuration.md` 新增 `CAPTCHA_*` 汇总与「仅在业务代码手动接入」清单；`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md`（1.22.0）同步；全包测试与静态检查 | `examples/captcha/**`、`docs/captcha.md`、`docs/configuration.md`、`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md` | T147–T149 | `go test -count=1 -v ./captcha -run '^(TestConfig\|TestImage\|TestBehavior\|TestVerify\|TestOneTime\|TestTTL)$'`；`go test -race -count=1 -v ./captcha -run '^TestAtomic$'`；`go build -o /dev/null ./examples/captcha`；`go vet ./captcha ./examples/captcha`；`test -z "$(gofmt -l captcha examples/captcha)"` | 待开始 |

### 阶段 30：apidoc（OpenAPI 3.0 文档 + Scalar UI，T151–T156）

> 设计依据：[`apidoc.md`](apidoc.md)（`已确认`）。路由链文档元数据在 `routing`（不 import `apidoc`），生成器在 `apidoc/internal/{schema,openapi}`；不进入 `app` 装配；`API_DOCS_*` 仅在 `apidoc.ConfigFromEnv` 读取；`docs:generate` 由 `apidoc.Command` 提供。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T151 | 路由文档元数据：`routing.RouteDocs`/`RouteResponseDoc`/`RouteErrorDoc` 与 `Route` 链式 `.Summary/.Description/.Tags/.Deprecated/.Hidden/.Query/.Request/.Response/.Error/.Security/.SecurityOptional/.Doc`；`RouteInfo` 增加 `Raw`/`Docs`；`Routes()` 返回 `Docs` 拷贝（Tags/ErrorCodes slice、Response 指针）；`docs/routing.md` 同步 RouteInfo 与链式方法；不 import `apidoc` | `routing/docs.go`、`routing/route.go`、`routing/engine.go`、`routing/*_test.go`、`docs/routing.md` | 无 | `go test -count=1 -v ./routing -run '^TestRouteDocs$'` | 待开始 |
| T152 | DTO Schema 反射：`internal/schema` Builder（ModelSchema/TypeSchema/QueryParameters；基本类型/指针/时间/byte/slice/array/map/TextMarshaler、匿名 struct 内联、命名 struct `$ref` 与重名消歧、递归安全、嵌入提升与消歧、`json:"-"`、`doc`/`example`、`binding` 规则映射、query tag 优先级 `query`>`form`>`json`>字段名、保留名 `ErrorEnvelope` 重命名、非法 query/不支持类型报错） | `apidoc/internal/schema/schema.go`、`apidoc/internal/schema/schema_test.go` | 无 | `go test -count=1 -v ./apidoc/internal/schema -run '^TestSchema$'` | 待开始 |
| T153 | OpenAPI 文档生成：`Options`/`SecurityScheme`、`Generate([]routing.RouteInfo, Options)`、`MarshalJSON`；OpenAPI 3.0.3 结构（info/servers/tags/paths/components）；path 参数转换、query 参数、requestBody、HTTP 200 成功封套（data 引用 DTO）、`ErrorEnvelope` 组件、`x-error-codes`（空描述省略、code<=0 报错）；`.Security`/`.SecurityOptional` 与只输出被引用 scheme、未知/非法 scheme 报错；operationId（单方法 Name/多方法 `Name_method`/未命名冲突 `_2`/显式预留/重复报错）；Raw/Hidden/ANY 跳过、重复 method+path 报错、空路由有效文档；`.Query(nil)`/`.Request(nil)`/`.Tags` 规整 | `apidoc/apidoc.go`、`apidoc/internal/openapi/openapi.go`、`apidoc/*_test.go` | T151、T152 | `go test -count=1 -v ./apidoc -run '^(TestGenerate\|TestOperationID)$'` | 待开始 |
| T154 | 配置、Scalar 与运行时挂载：`Config`/`DefaultConfig`/`ConfigFromEnv`（`API_DOCS_PATH`/`SPEC_PATH`/`UI`/`SCALAR_JS_URL`；空串默认、非空非法记 `env.Err()` 回退、四键全量校验）；`ScalarHTML`（html/template 转义、空标题回退 `API Documentation`、空 JS URL 报错）；`Mount` 校验路径/UI/JS URL（站内路径或 http(s)、拒绝 `//`/反斜杠/空白）、注册隐藏原始路由 GET spec 与 Scalar（`UI=scalar`）、保留全局中间件、首次请求懒生成缓存、`Options.Title` 页面标题一致、生成失败记 error 日志返回 500、`UI=none` 不注册 UI 路由 | `apidoc/config.go`、`apidoc/scalar.go`、`apidoc/mount.go`、`apidoc/*_test.go` | T151、T153 | `go test -count=1 -v ./apidoc -run '^(TestConfig\|TestScalarHTML\|TestMount)$'` | 待开始 |
| T155 | CLI `docs:generate`：`apidoc.Command(r, opts)` 返回 `console.Command`（命令名 `docs:generate`，`--out` 自动建父目录写文件、默认 stdout，`--format` 仅 `json` 其他报错）；运行先 `engine.Build()`（错误透传），nil 引擎报错；复用 `Generate` + `MarshalJSON`；命令位于 `apidoc` 包内，不放入 `console/commands` | `apidoc/command.go`、`apidoc/command_test.go` | T153 | `go test -count=1 -v ./apidoc -run '^TestDocsGenerate$'` | 待开始 |
| T156 | 收尾：`examples/apidoc` 编译通过（路由链文档元数据 + `Mount`）；`docs/apidoc.md` 状态改 `已实现`；`docs/configuration.md` 新增 `API_DOCS_*` 汇总与手动接入清单；`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md`（1.23.0）同步；全量测试与静态检查 | `examples/apidoc/**`、`docs/apidoc.md`、`docs/configuration.md`、`docs/README.md`、`docs/tasks.md`、`CHANGELOG.md` | T151–T155 | `go test -count=1 -v ./apidoc ./routing -run '^(TestConfig\|TestRouteDocs\|TestGenerate\|TestOperationID\|TestScalarHTML\|TestMount\|TestDocsGenerate)$'`；`go test -count=1 -v ./apidoc/internal/schema -run '^TestSchema$'`；`go build -o /dev/null ./examples/apidoc`；`go vet ./apidoc/... ./routing ./examples/apidoc`；`test -z "$(gofmt -l apidoc routing examples/apidoc)"` | 待开始 |

### 审查整改不立项项（暂不修改 / 未来版本再考虑）

| 项目 | 分类 | 说明 |
|---|---|---|
| C9 `app.New` 失败路径丢弃 close 错误（`app/app.go:174-177`） | **暂时不需要修改** | 资源仍被关闭、无泄漏；仅影响启动失败时的关闭错误可观测性。未来可按需 `errors.Join` 并补错误文本断言。 |
| D6 `QUEUE_DB_TABLE` 校验范围（`queue/queue.go:177-179` vs `docs/queue.md:172`） | **暂时不需要修改** | `queue/queue_test.go` 已固化所有驱动均校验非法表名，避免改变既有行为；未来可按需调整文档措辞。 |
| P2 `env.Err()` 单点检查后的回调错误（`app/app.go:154-159,263-268,313-317,352-356`） | **暂时不需要修改** | 文档定义为统一检查一次，回调通过返回 error 表达配置失败（示例已检查 `a.Env.Err()`）；未来如需强制二次检查再调整 API/文档。 |
| P3 `Options.QueueEvents` 返回 nil（`app/app.go:251-254`） | **暂时不需要修改** | 属回调返回值契约防御，无现有实际故障；未来可加非 nil 校验。 |
| P10 Routing `Route` 链式配置与 `Routes/URL` 并发读写（`routing/route.go:30-90`、`routing/engine.go:438-470`） | **暂时不需要修改** | 文档约定配置阶段单线程；未来如支持并发配置再冻结或加锁。 |
| P1 多 `app.New` 的 gin mode/validation 全局状态（`routing/engine.go:68-92`、`validation/validation.go:227-250`） | **需要未来版本再考虑** | 需要把 validator 与 gin mode 纳入 App/Engine 实例级隔离并调整 `web.Fail` 翻译路径，属架构级 API 变更。 |
| P4 `web.BodyLimit`/`Timeout`/`WrapMiddleware` 嵌入模式 logger 默认值（`web/middleware.go:161-197`） | **需要未来版本再考虑** | 生产 `Run` 下默认 logger 已被替换；嵌入模式注入 logger/debug 需扩展中间件工厂签名。 |
| P7 Schedule 重叠锁续租依赖 `Locker.Extend` 响应取消（`schedule/lock.go:90-122`） | **需要未来版本再考虑** | 自定义 `Locker` 契约问题，需补充超时/取消设计，不在本轮改变接口。 |
| P8 本地 Filesystem 忽略 context 取消（`filesystem/local.go:112-217`） | **需要未来版本再考虑** | 本地同步 IO 的取消与部分写入语义需单独设计，当前无测试契约要求。 |
| P9 `ClearPrefix`/`DeleteDirectory` 全量 key 入内存（`cache/database.go:446-490`、`filesystem/s3.go:444-510`） | **需要未来版本再考虑** | 属大规模清理的可扩展性优化，需要分页游标/流式删除设计。 |
| P11 Validation 内置 tag 清单手工维护（`validation/rules.go:104-121`） | **需要未来版本再考虑** | 当前 validator/v10.30.6 除内部 `validateFn` 外清单完整；下次升级 validator 时必须补回归检查。 |
| 第一轮：Named connection 继承解析三处重复（`database/config.go`、`redis/config.go`、`filesystem/config.go`） | **需要未来版本再考虑** | 结构性收敛，按“不进行没有必要的大规模重构”延后；本期仅处理 T88/T89 的默认连接语义。 |
| D5 本地 `gsf` pseudo-version 代码策略（`cmd/gsf/main.go:48-62`） | **需要未来版本再考虑** | 涉及发布模块版本检测与 `go install` 语义；本轮仅由 T99 修正文档并明确本地 `replace` 验证路径。 |
| P3-5 `Conn.Close` 幂等措辞（`docs/websocket.md:241`） | **暂时不需要修改** | 参数校验优先、相同合法参数重复调用返回 `nil` 是合理契约；仅措辞可细化，不阻塞；未来若要求“已关闭后任意参数均返回 nil”再改代码/文档。 |
| `originAllowed` 对 `Origin` 的 userinfo/path 解析加固（`websocket/config.go:236-262`） | **暂时不需要修改** | 浏览器不会发送含 userinfo/path 的 `Origin`，且无 `Origin` 本就按设计放行（非浏览器客户端不受同源保护）；不构成本阶段可利用漏洞；未来可复用 `parseOrigin` 严格校验作加固。 |
| `Send` 与并发 `Close` 的线性化语义 | **暂时不需要修改** | 文档只承诺并发安全、未承诺线性化顺序；无泄漏/死锁或数据损坏，竞争下的返回值差异不改变安全性；未来若需严格顺序再定义并发契约。 |
| 非承诺边界测试（`BroadcastMessage` 跳过已关闭连接、`ReadJSON` 连接结束后错误等） | **暂时不需要修改** | 不属于 T132/T134 明确承诺的验收点；现有测试覆盖契约主路径，未来按需补测。 |
| 根 `README.md` 特性表/目录未列 `websocket` | **暂时不需要修改** | 非阶段 27 T135 验收范围，属历史文档口径；待统一文档整理时同步。 |
| 协商子协议结果访问器 `Conn.Subprotocol()` | **需要未来版本再考虑** | 当前文档只承诺 `Subprotocols` 透传协商列表，未承诺暴露协商结果；新增 API 属功能扩展，需单独设计/确认后再立项。 |
| 连接级错误日志（心跳超时、读写失败、慢客户端 1013 记录 error 日志） | **需要未来版本再考虑** | T141 仅收窄文档并删除死字段，不新增日志行为；若运维需要连接级日志，需另行设计字段、级别与脱敏策略后再实现。 |

## 5. 任务执行时的审查点

每个任务完成后回复必须包含：

1. 本任务 ID 与行为（对应本文件行）；
2. 开工前对应设计文档状态已确认（每个模块首个任务），以及改动文件列表（不夹带无关文件）；
3. 实际执行的验收命令和关键输出（失败也照样贴）：必须包含 `-v` 输出中的 `=== RUN`、`PASS`/`SKIP` 行；0 个匹配测试或未实际运行即失败；
4. 与设计文档不一致的地方以及是否已修文档（设计文档修订先确认再改）；
5. 本任务未覆盖/跳过的用例及原因（例如外部 MySQL/PostgreSQL/Redis 集成测试需要环境变量）；
6. 下一任务建议；**等待用户说继续后才开始下一任务**。

## 6. 最终验收命令（原 T52）

```bash
go test -count=1 ./...
go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth
CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
test -z "$(gofmt -l .)"
test -s CHANGELOG.md
! grep -l '^> 状态：草稿' docs/*.md
python3 -c "import os,re,sys; bad=[(p,t) for r,_,fs in os.walk('docs') for f in fs if f.endswith('.md') for p in [os.path.join(r,f)] for s in [re.sub(r'\x60{3}.*?\x60{3}', '', open(p).read(), flags=re.S)] for s in [re.sub(r'\x60[^\x60\n]*\x60', '', s)] for t in re.findall(r'\]\(([^)#]+)', s) if not t.startswith(('http','mailto:')) and not os.path.exists(os.path.normpath(os.path.join(r,t)))]; print(bad); sys.exit(1 if bad else 0)"
```

注：`! grep -l '^> 状态：草稿' docs/*.md` 要求最终验收时 `docs/*.md` 中没有草稿；新增设计草稿需在最终验收前完成确认并写入任务，或按文档治理移出 `docs/` 根目录。

## 7. 当前进度

- 全部任务（T01–T146，阶段 0–28）已完成；任务表与历史进度记录在 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
- 阶段 29 captcha（T147–T149 已完成，T150 待开始）与阶段 30 apidoc（T151–T156）设计已确认并规划，待开始；设计文档 [`captcha.md`](captcha.md)、[`apidoc.md`](apidoc.md)，规划审查 [`reviews/2026-12-24-captcha-apidoc-plan/review.md`](reviews/2026-12-24-captcha-apidoc-plan/review.md)。
- 阶段 28 websocket 审查整改（T136–T146）已完成（任务表已迁入归档）：修复 1013 关闭码契约、修正 `web.Timeout`/示例/日志/写泵文档、删除未使用的 `Conn.logger`、补齐房间隔离/背压/数据所有权/配置与子协议/Close 超时测试；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.21.1）。
- 阶段 27 websocket（T130–T135）已完成（任务表已迁入归档）；设计文档 [`websocket.md`](websocket.md)，版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.21.0）。
- 阶段 26 event（T127–T129）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 25 notification（T123–T126）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 24（`gsf build`）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 23（view）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 新需求流程：先确认设计文档（`docs/<module>.md`）→ 在本文件追加阶段任务 → 逐任务验收 → 阶段完成后迁入归档。
