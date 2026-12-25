# 分片实现任务计划

> 状态：已确认｜日期：2026-12-25
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（阶段 0–34 模块均为 `已实现`，`manual.md` 为 `已实现`；`policy.md` 已确认待开发）
> 已完成任务归档：[`archive/tasks-completed.md`](archive/tasks-completed.md)（T01–T169，阶段 0–34，只读）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> websocket 规划审查：[`reviews/2026-12-24-websocket-plan/review.md`](reviews/2026-12-24-websocket-plan/review.md)
> captcha/apidoc 规划审查：[`reviews/2026-12-24-captcha-apidoc-plan/review.md`](reviews/2026-12-24-captcha-apidoc-plan/review.md)
> policy 规划审查：[`reviews/2026-12-25-policy-plan/review.md`](reviews/2026-12-25-policy-plan/review.md)
> 当前阶段：阶段 35 policy（T170–T172）进行中（T170、T171 已完成，T172 待开始）；阶段 0–34（T01–T169）已全部完成并归档；新阶段按依赖顺序追加到本文 §3 / §4，阶段完成后整段迁入归档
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

已完成阶段：阶段 0–34（T01–T169），任务表与总览见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。

进行中阶段：阶段 35 policy（T170、T171 已完成，T172 待开始），任务表见 §4；新阶段按依赖顺序追加到 §4，阶段完成后整段迁入归档。

## 4. 任务清单

待开始阶段按顺序追加如下，列固定为：

```text
| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
```

阶段全部完成后，把该阶段的标题、说明与任务表整段迁入 [`archive/tasks-completed.md`](archive/tasks-completed.md)，§3 只保留一行完成记录。

### 阶段 35：policy（资源级权限：Policy + Gate，T170–T172）

> 设计依据：[`policy.md`](policy.md)（`已确认`，Q-01～Q-06 按默认决策确认）与审查记录 [`reviews/2026-12-25-policy-plan/review.md`](reviews/2026-12-25-policy-plan/review.md)。独立可选包：不进入 `app` 装配、无配置键、无全局默认 Gate；`Policy[U, R]` 精确反射类型注册；HTTP 中间件依赖 `auth`/`web`；不新增第三方依赖，不修改 `go.mod`/`configuration.md`/`app`。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T170 | 核心 Gate 与策略判定：`policy.go` 定义 `Policy[U,R]{Allow(ctx,*U,action,R) bool}`、`BeforeFunc[U]`、`Gate[U]`、`New[U]`、`Register[U,R]`（nil gate/policy 与接口 R → `ErrInvalidRegistration`；同资源类型重复 → `ErrAlreadyRegistered`；按 `reflect.TypeFor[R]()` 精确注册不归一化；nil/类型化 nil 策略拒绝）、`Before[U]`（追加不覆盖；nil gate/hook 报错）、`Allow`/`Authorize`（Before 顺序与首个 decided 生效、放行可跳过未注册/未类型化 nil、拒绝 → `*DeniedError{Action,Resource}` 且未类型化 nil Resource 为 `""`、无 Before 裁决时未注册/未类型化 nil/nil Gate → `ErrNoPolicy`、nil user 透传、`errors.Is ErrDenied`）、并发安全（RWMutex 快照、回调锁外、回调内再调 Gate 不死锁） | `policy/policy.go`、`policy/policy_test.go` | 无 | `go test -count=1 -v ./policy -run '^(TestRegister\|TestGate\|TestBefore)$'`；`go test -race -count=1 -v ./policy -run '^TestConcurrent$'`；`go vet ./policy`；`test -z "$(gofmt -l policy)"` | 已完成 |
| T171 | HTTP 中间件：`middleware.go` 定义 `CodeForbidden=40300`、`ResourceFunc`、`Require[U]`（认证→加载→授权；`auth.User[U]` 空 → `web.NewBizError(auth.CodeUnauthenticated, "未登录或登录已过期")` + Abort；loader 错误 `c.Fail` 透传；`ErrDenied`/`ErrNoPolicy` → `web.NewBizError(CodeForbidden, "无权限执行此操作")` + Abort；其他错误 `c.Fail` 透传；成功 `c.Next()`）与 `RequireType[R,U]`（传 R 零值，`policy.RequireType[*Post](gate, "create")` 由 gate 推导 U）；测试覆盖 Before 放行（含未注册/未类型化 nil 资源）、Before 拒绝、`load=nil` 且无 Before 放行、loader 写入上下文供 Handler 读取 | `policy/middleware.go`、`policy/middleware_test.go` | T170 | `go test -count=1 -v ./policy -run '^TestMiddleware$'`；`go vet ./policy`；`test -z "$(gofmt -l policy)"` | 已完成 |
| T172 | 收尾：`examples/policy` 编译并运行冒烟（guest 公开 view、guest 草稿 40300、作者 view、管理员 Before view/delete、非作者 update 40300、无 token create 40100、作者 create/update 成功、404 透传）；`docs/policy.md` 状态改 `已实现`、验收表头改「验收」并回填实际结果；`docs/README.md` 索引/阶段记录、`docs/auth.md` 与 `docs/web.md` 授权指引指向 policy；手册新增 `docs/manual/policy.md`、`docs/manual/README.md` 覆盖矩阵与计数（28 个示例 / 32 份设计文档）、`docs/manual.md` 计数同步；根 `README.md` 包列表/手动接入清单/示例数；`CHANGELOG.md`（1.28.0）；`docs/tasks.md` 阶段 35 迁入 `docs/archive/tasks-completed.md` 并更新 §3/§7 | `examples/policy/**`、`docs/policy.md`、`docs/README.md`、`docs/auth.md`、`docs/web.md`、`docs/manual/policy.md`、`docs/manual/README.md`、`docs/manual.md`、`README.md`、`CHANGELOG.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md` | T170、T171 | `go build -o /dev/null ./examples/policy`；`go test -count=1 -v ./policy -run '^(TestRegister\|TestGate\|TestBefore\|TestMiddleware)$'`；`go test -race -count=1 ./policy -run '^TestConcurrent$'`；`go vet ./policy ./examples/policy`；`test -z "$(gofmt -l policy examples/policy)"`；示例冒烟：`cd examples/policy && cp .env.example .env && go run .` 后按手册 curl 断言上述 40100/40300/40400/成功路径并贴输出（无 `level=ERROR`），用后删除 `.env` 与 `storage/`；文档链接检查 | 待开始 |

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

- 阶段 35 policy（T170–T172）设计已确认并规划，进行中（T170、T171 已完成，T172 待开始）；设计文档 [`policy.md`](policy.md)，示例 `examples/policy/`，规划审查 [`reviews/2026-12-25-policy-plan/review.md`](reviews/2026-12-25-policy-plan/review.md)。
- 阶段 35 T170 已完成：`policy/policy.go` 核心 `Gate`/策略判定与 `policy/policy_test.go`；`TestRegister`/`TestGate`/`TestBefore`/`TestConcurrent`（`-race`）通过，状态见 §4。
- 阶段 35 T171 已完成：`policy/middleware.go` HTTP 中间件（`CodeForbidden`/`ResourceFunc`/`Require`/`RequireType`）与 `policy/middleware_test.go`；`TestMiddleware` 通过，状态见 §4。
- 阶段 0–34（T01–T169）全部完成并归档，任务表与历史进度记录在 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
- 阶段 33 用户开发者使用手册（T159–T165）已完成并归档：`docs/manual/` 全部模块教程页与覆盖矩阵（27 个示例、31 份设计文档）；手册入口挂入 `docs/README.md` 与根 `README.md`；补齐示例缺口与修复（logging/config/http/apidoc/cache/schedule/database/filesystem/redis/cookie）；`docs/manual.md` 状态 `已实现`；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.27.0）。
- 阶段 34 httpclient（T166–T169）已完成并归档：可选独立 `httpclient` 包（JSON 便捷方法、`Request` 构建器、默认 10s 超时、幂等重试与退避、非 2xx `*Error`、展示 URL 脱敏与 debug 日志；不读环境变量、不进入 `app` 装配）；`examples/httpclient` 可编译并运行；`docs/httpclient.md` 状态 `已实现`；`docs/configuration.md` 补充 httpclient 不读环境变量；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.26.0）。
- 阶段 32 显式模块装配（T158）已完成并归档：`app.Options.Modules` 显式启用 Database/Redis/Cache/Queue/Filesystem（bool）与 APIDoc/WebSocket（指针选项）；未启用不读取/校验对应 env；依赖不隐式启用；`app/modules.go`、`websocket.Options`；examples/app、scaffold 双模板、app/scaffold/routes 测试同步；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.25.0）。
- 阶段 31 apidoc 接入 `app` 装配（T157）已完成并归档：任意 `API_DOCS_*` 键配置即启用（`app.New` 在 `Routes` 后自动 `apidoc.Mount`、自动注册 `docs:generate`、`App.APIDoc` 非 nil）；新增 `app.Options.APIDoc *apidoc.Options`；未配置禁用，非法配置与 `Options.APIDoc` 无配置启动报错；新增 `TestAPIDocAssembly`；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.24.0）。
- 阶段 29 captcha（T147–T150）已完成并归档：可选独立 `captcha` 包（image/behavior 双模式、一次性 `cache.Pull` 校验、8 个 `CAPTCHA_*` 键）；`examples/captcha` 可编译；`docs/captcha.md` 状态 `已实现`；`docs/configuration.md` 新增 `CAPTCHA_*` 汇总；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.22.0）。
- 阶段 30 apidoc（T151–T156）已完成并归档：可选独立 `apidoc` 包（路由链文档元数据、DTO Schema 反射、OpenAPI 3.0.3 生成、Scalar UI 与运行时挂载、`docs:generate` 命令）；`examples/apidoc` 可编译；`docs/apidoc.md` 状态 `已实现`；`docs/configuration.md` 新增 `API_DOCS_*` 汇总与手动接入清单；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.23.0）。
- 阶段 28 websocket 审查整改（T136–T146）已完成（任务表已迁入归档）：修复 1013 关闭码契约、修正 `web.Timeout`/示例/日志/写泵文档、删除未使用的 `Conn.logger`、补齐房间隔离/背压/数据所有权/配置与子协议/Close 超时测试；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.21.1）。
- 阶段 27 websocket（T130–T135）已完成（任务表已迁入归档）；设计文档 [`websocket.md`](websocket.md)，版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.21.0）。
- 阶段 26 event（T127–T129）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 25 notification（T123–T126）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 24（`gsf build`）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 阶段 23（view）已完成（任务表已迁入归档）；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)。
- 新需求流程：先确认设计文档（`docs/<module>.md`）→ 在本文件追加阶段任务 → 逐任务验收 → 阶段完成后迁入归档。
