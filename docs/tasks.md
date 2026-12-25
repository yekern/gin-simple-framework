# 分片实现任务计划

> 状态：已确认｜日期：2026-12-25
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（阶段 0–35 模块均为 `已实现`，`manual.md` 为 `已实现`）
> 已完成任务归档：[`archive/tasks-completed.md`](archive/tasks-completed.md)（T01–T172，阶段 0–35，只读）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> websocket 规划审查：[`reviews/2026-12-24-websocket-plan/review.md`](reviews/2026-12-24-websocket-plan/review.md)
> captcha/apidoc 规划审查：[`reviews/2026-12-24-captcha-apidoc-plan/review.md`](reviews/2026-12-24-captcha-apidoc-plan/review.md)
> policy 规划审查：[`reviews/2026-12-25-policy-plan/review.md`](reviews/2026-12-25-policy-plan/review.md)
> 生产就绪复核：[`reviews/2026-12-25-production-readiness-recheck/review.md`](reviews/2026-12-25-production-readiness-recheck/review.md)
> 当前阶段：阶段 0–35（T01–T172）已完成并归档；阶段 36 生产就绪整改（T173–T186，含发布阻塞项 T173–T176）进行中（T173–T185 已完成，其余待开始）；新阶段按依赖顺序追加到本文 §3 / §4，阶段完成后整段迁入归档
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

已完成阶段：阶段 0–35（T01–T172），任务表与总览见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。

进行中阶段：阶段 36 生产就绪整改（T173–T186；发布阻塞项 T173–T176；T173–T185 已完成，其余待开始），任务表见 §4；阶段完成后整段迁入归档。

## 4. 任务清单

待开始阶段按顺序追加如下，列固定为：

```text
| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
```

阶段全部完成后，把该阶段的标题、说明与任务表整段迁入 [`archive/tasks-completed.md`](archive/tasks-completed.md)，§3 只保留一行完成记录。

### 阶段 36：生产就绪整改（T173–T186，进行中）

> 依据：[`reviews/2026-12-25-production-readiness-recheck/review.md`](reviews/2026-12-25-production-readiness-recheck/review.md)（独立复核后的正式清单：P0 无，P1 4 项，P2 11 项，P3/设计边界其余）。
> 范围原则：只纳入有源码与探针证据的问题；P1 先行，P2 按实际影响安排；P3 架构优化、性能调优与已文档化设计边界不混入本阶段（见下方暂缓表与不纳入说明）；不重开已完成的历史任务（T01–T172），不推翻稳定公共 API（只做必要修复与加法）。
> 设计前置：T173–T184 涉及既有模块行为/配置/文档修订，开工前先按任务修订对应 `docs/<module>.md` 并经确认后再实现；每个任务验收通过后停下等待用户确认，不自动进入下一任务。
> 状态：T173–T185 已完成（发布阻塞项 T173–T176 全部完成），其余 `待开始`。

#### 发布阻塞项（P0 / P1）

- P0：无。
- 发布阻塞项（必须全部完成后方可宣称“默认生产可用”，单独列出）：**T173、T174、T175、T176**（对应复核 P1-1～P1-4）。
- 非阻塞但建议本版本内完成：T177–T185（P2，按实际影响排序）；T186（P3 文档一致性与阶段收尾）。

#### 任务表

| ID | 行为切片（实施步骤） | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T173 | 【P1-发布阻塞】HTTP 默认防护：① `web.ServerConfig` 增加 `ReadTimeout`（`HTTP_READ_TIMEOUT`，默认 30s），`NewServer` 写入 `http.Server.ReadTimeout`；② `ServerConfigFromEnv` 对 `HTTP_READ_HEADER_TIMEOUT`、`HTTP_IDLE_TIMEOUT`、`HTTP_SHUTDOWN_TIMEOUT`、`HTTP_READ_TIMEOUT` 的 0 或负值记 `env.Err()`（`must be positive`）并回退默认，`NewServer` 不再把显式 0 静默替换为默认；③ `web.Config` 增加 `BodyLimit`（`HTTP_BODY_LIMIT`，默认 1048576 字节，0 禁用，负数记错回退默认），`app.New` 默认根链挂 `web.BodyLimit`；④ 更新 `docs/web.md`、`docs/configuration.md`、`docs/app.md` 的键、默认值、0 语义与 `WriteTimeout` 说明；⑤ 新增 `TestServerReadTimeout`（慢请求体）、`TestServerTimeoutSemantics`、`TestBodyLimitConfig`、`TestDefaultHTTPProtection`。 | `web/server.go`、`web/config.go`、`web/server_test.go`、`web/middleware_test.go`、`app/app.go`、`app/app_test.go`、`docs/web.md`、`docs/configuration.md`、`docs/app.md` | 无 | `go test -count=1 -v ./web -run '^(TestServer\|TestServerReadTimeout\|TestServerTimeoutSemantics\|TestBodyLimitConfig)$'`；`go test -count=1 -v ./app -run '^(TestDefaultHTTPProtection\|TestModulesAssembly\|TestOptionsWiring)$'`；`go test -count=1 ./web ./app`（回归）；`go vet ./web ./app`；`test -z "$(gofmt -l web app)"` | 已完成 |
| T174 | 【P1-发布阻塞】`schedule` Exec 子进程超时与输出上限：① `runExec` 设置 `cmd.WaitDelay`（如 2s）并在 Unix 用进程组取消杀整组（Windows 回退 WaitDelay）；② 取消/超时后 `RunAt` 在任务超时阈值附近返回，不再等待孙进程持有管道；③ stdout/stderr 改为流式/带上限：`Config.Output` 非 nil 时直接写入（保持 `outputMu` 串行），否则仅保留末尾 `maxExecOutput`（4KiB）供失败错误，不再 `CombinedOutput` 全量入内存；④ 更新 `docs/schedule.md`（Exec 超时/取消、输出上限、文件布局若新增平台文件）；⑤ 新增 `TestExecProcessTree`（`sh -c 'sleep 2; echo done'` 超时 200ms，总耗时 <1s，Windows skip）、`TestExecOutputBounded`，保留 `TestExec`。 | `schedule/run.go`、`schedule/exec_unix.go`、`schedule/exec_other.go`、`schedule/run_test.go`、`docs/schedule.md` | 无 | `go test -count=1 -v ./schedule -run '^(TestExec\|TestExecProcessTree\|TestExecOutputBounded)$'`；`go test -race -count=1 ./schedule`（回归）；`go vet ./schedule`；`test -z "$(gofmt -l schedule)"`；`go build -o /dev/null ./examples/schedule` | 已完成 |
| T175 | 【P1-发布阻塞】`queue:work` 优雅停机：① `runAttempt` 的 job ctx 从 `context.WithoutCancel(ctx)` 派生（保留 logger/value）后套 job timeout，worker 取消不再取消在途 handler；② `Worker.Run` 取消时停止 `Reserve` 新任务、等待当前 job settle（保留现有 `WithoutCancel` + `settleTimeout`）后返回 nil；③ job timeout/panic 仍按失败重试；④ 更新 `docs/queue.md`、`docs/app.md` 停机语义（取消后不再领取新任务，在途 job 按自身 timeout 完成，settle 不受取消影响）；⑤ 更新 `TestWorkerCancellation` 为新契约并新增 `TestWorkerGracefulShutdown`（取消后当前 job 完成、无新 Reserve；job timeout 仍取消）。 | `queue/worker.go`、`queue/worker_test.go`、`docs/queue.md`、`docs/app.md` | 无 | `go test -count=1 -v ./queue -run '^(TestWorker\|TestWorkerRun\|TestWorkerCancellation\|TestWorkerGracefulShutdown)$'`；`go test -race -count=1 ./queue`（回归）；`go vet ./queue`；`test -z "$(gofmt -l queue)"`；`go build -o /dev/null ./examples/app/cmd/app` | 已完成 |
| T176 | 【P1-发布阻塞】WebSocket 停机等待 handler 与关闭顺序：① `websocket.Config` 增加 `ShutdownTimeout`（`WEBSOCKET_SHUTDOWN_TIMEOUT`，默认 5s，<=0 记 `env.Err` 回退），文档同步；② `Hub.Handler` 用 `sync.WaitGroup` 跟踪 `runHandler`，`Hub.Close` 关闭连接后等待 handler 退出，超时记录 warn 并返回；③ `app.New`/`App.Close` 保证 hub 在 `Options.Packages`/`Configure` 登记资源与 DB/Redis/Filesystem 之前关闭（失败回滚同序），保持 `Close` 幂等；④ 更新 `docs/websocket.md`、`docs/configuration.md`、`docs/app.md`；⑤ 新增 `TestHubCloseWaitsHandlers`（阻塞 handler：释放后 Close 返回；忽略 ctx：超时返回）与 `TestCloseWebSocketBeforePackages`（包 closer 观察到 hub 已关闭，如 `Broadcast` 返回 `ErrClosed`）。 | `websocket/config.go`、`websocket/hub.go`、`websocket/hub_test.go`、`websocket/config_test.go`、`app/app.go`、`app/app_test.go`、`docs/websocket.md`、`docs/configuration.md`、`docs/app.md` | 无 | `go test -count=1 -v ./websocket -run '^(TestHub\|TestConfig\|TestHubCloseWaitsHandlers)$'`；`go test -count=1 -v ./app -run '^(TestClose\|TestCloseWebSocketBeforePackages\|TestModulesAssembly)$'`；`go test -race -count=1 ./websocket ./app`（回归）；`go vet ./websocket ./app`；`test -z "$(gofmt -l websocket app)"` | 已完成 |
| T177 | 【P2】routing 入口修复：① `routing.Engine` 显式覆写 `Run`/`RunTLS`（或等价入口）先 `Build()` 再委托 `gin.Engine`，Build 失败直接返回错误且不监听；② `docs/routing.md` 明确原生 gin 路由（`r.Static`、`r.Engine.*`）不执行 routing 根/组中间件，需自行挂认证/日志或改用 routing 方法；③ 新增 `TestEngineRunBuildsRoutes`（以无效监听地址调用 `r.Run` 后验证 Build 已执行/lateErr，或本地监听后请求路由非 404）；保留 `TestEngineMethods`、`TestBuild`。 | `routing/engine.go`、`routing/engine_test.go`、`docs/routing.md` | 无 | `go test -count=1 -v ./routing -run '^(TestEngineMethods\|TestBuild\|TestEngineRunBuildsRoutes)$'`；`go test -race -count=1 ./routing`（回归）；`go vet ./routing`；`test -z "$(gofmt -l routing)"` | 已完成 |
| T178 | 【P2】routing 中间件链注册顺序：① 路由与 Fallback 的中间件在 `Build` 时按最终根/组状态解析：根 `Use`/`UseNamed` 始终应用于所有 routing 路由与 fallback，同组后续 `Use`/`UseNamed` 对已注册路由生效；路径/名称/约束/超时仍保持注册时快照；② `buildNoRouteChain` 统一根/组链组合，自定义 fallback 不再跳过根中间件且不重复执行；③ `docs/routing.md` 明确 `Use` 在 `Build` 前生效及 fallback 继承顺序；④ 新增 `TestMiddlewareRegistrationOrder` 覆盖先 fallback 后根 Use、先组路由后组 Use、fallback 根+组链顺序；现有 `TestResource`/`TestWithout`/`TestNotFound` 回归通过。 | `routing/engine.go`、`routing/group.go`、`routing/route.go`、`routing/engine_test.go`、`routing/scope_test.go`、`routing/resource_test.go`、`docs/routing.md` | T177 | `go test -count=1 -v ./routing -run '^(TestMiddlewareRegistrationOrder\|TestResource\|TestNotFound\|TestWithout)$'`；`go test -race -count=1 ./routing`（回归）；`go vet ./routing`；`test -z "$(gofmt -l routing)"` | 已完成 |
| T179 | 【P2】auth 中间件错误分类与日志：① `JWT.Middleware` 区分预期认证失败（`ErrUnauthenticated`、`ErrTokenInvalid`、`ErrTokenExpired`、`ErrUserNotFound`）与内部错误（Provider DB/其他）；预期失败保持固定 40100 + Abort；内部错误调用 `c.Fail` 包装 err 走 50000 并记录原始错误原因（不含 token）；② 新增 `TestMiddlewareErrorClassification`：Provider 返回 DB 错误 → 50000 且日志含原因，token 错误 → 40100；③ `docs/auth.md` 说明固定 40100 仅限预期认证失败。 | `auth/jwt.go`、`auth/flow_test.go`、`docs/auth.md` | 无 | `go test -count=1 -v ./auth -run '^(TestMiddleware\|TestMiddlewareErrorClassification)$'`；`go test -race -count=1 ./auth`（回归）；`go vet ./auth`；`test -z "$(gofmt -l auth)"` | 已完成 |
| T180 | 【P2】`httpclient` 非法 URL 脱敏：① `parseAbsoluteURL`/`parseURL` 错误经 `sanitizeError` 或等价脱敏（移除 `*url.Error.URL` 的 query/userinfo/fragment），`send` 与 `Request.Do` 均返回脱敏错误；② 新增 `TestInvalidURLSanitized`：`Get` 与 `Request.Do` 传 `http://[::1]bad?token=secret`，断言错误不含 `token=secret`，并保持 `errors.Is`/`errors.As` 识别；③ `docs/httpclient.md` 补充非法 URL 错误脱敏验收行。 | `httpclient/client.go`、`httpclient/request.go`、`httpclient/client_test.go`、`httpclient/request_test.go`、`docs/httpclient.md` | 无 | `go test -count=1 -v ./httpclient -run '^(TestInvalidURLSanitized\|TestRequest\|TestLogging)$'`；`go test -race -count=1 ./httpclient`（回归）；`go vet ./httpclient`；`test -z "$(gofmt -l httpclient)"` | 已完成 |
| T181 | 【P2】Session Redis key 不暴露 ID：① `session/redis.go` 的存储 key 改为 `session:` + SHA-256 hex（Cookie 仍保存原始 ID），`Load`/`Save`/`Delete` 一致；② 更新 `docs/session.md`、`docs/manual/session.md` 的 Redis key 说明与升级提示（旧 key 自然过期，不兼容读取）；③ 新增 `TestStoreRedisHidesSessionID`（miniredis 断言 key 不含原始 ID、CRUD 正常、旧 key 不读取）；回归 `TestStoreRedis`/`TestRedisCluster`（集群按 env skip）。 | `session/redis.go`、`session/redis_test.go`、`docs/session.md`、`docs/manual/session.md` | 无 | `go test -count=1 -v ./session -run '^(TestStoreRedis\|TestStoreRedisHidesSessionID\|TestRedisCluster)$'`；`go test -race -count=1 ./session`（回归）；`go vet ./session`；`test -z "$(gofmt -l session)"` | 已完成 |
| T182 | 【P2】Queue Redis 过期租约分批回收：① `queue/redis.go` 过期租约分支 `ZRANGEBYSCORE ... LIMIT 0 100`（延迟分支保持）；② 新增 `TestRedisReserveExpiredLeaseBatch`（miniredis 构造 >100 条过期 reserved zset，断言单次 Reserve 最多回收 100 且多轮后全部回队列并可领取）；③ `docs/queue.md` 说明分批回收；回归 `TestRedisDriver`。 | `queue/redis.go`、`queue/redis_test.go`、`docs/queue.md` | 无 | `go test -count=1 -v ./queue -run '^(TestRedisDriver\|TestRedisReserveExpiredLeaseBatch)$'`；`go test -race -count=1 ./queue`（回归）；`go vet ./queue`；`test -z "$(gofmt -l queue)"` | 已完成 |
| T183 | 【P2】配置校验口径与 CORS 前置校验：① `web.CORSConfigFromEnv` 对负 `MaxAge`、`*` + credentials 等语义错误写入 `env.AddError`，使 `app.New` 在模块装配前失败；保持 `CORSConfig.Validate`/`web.CORS` 校验不变；② 修正 `docs/configuration.md`、`docs/app.md`、`docs/queue.md` 为真实两阶段：类型/解析与 `ConfigFromEnv` 语义错误进 `env.Err`，其余 `Open`/`New` 语义错误按组件返回并启动失败；③ 新增 `TestCORSConfigFromEnvValidation` 与 `TestAppCORSValidationBeforeModules`（非法 CORS 时不调用 Package.Configure/Init、不创建模块资源，错误含键名）；④ 回归 `TestCORS`、`TestConfigErrors`。 | `web/cors.go`、`web/cors_test.go`、`app/app_test.go`、`docs/configuration.md`、`docs/app.md`、`docs/queue.md` | T173 | `go test -count=1 -v ./web -run '^(TestCORS\|TestCORSConfigFromEnvValidation)$'`；`go test -count=1 -v ./app -run '^(TestAppCORSValidationBeforeModules\|TestConfigErrors)$'`；`go test -count=1 ./web ./app`（回归）；`go vet ./web ./app`；`test -z "$(gofmt -l web app)"` | 已完成 |
| T184 | 【P2】模板/示例 seeder 幂等：① `examples/app/seeders/user_seeder.go` 与 `scaffold/_template/app/seeders/user_seeder.go` 同步：固定 seed 生成演示用户后对已存在邮箱跳过（或已有演示数据时整体跳过），首次生成数量与内容不变；② 新增 `TestSeedIdempotent`（`examples/app`）：连续执行两次 `db:seed users`/Seeder 均成功且用户数不重复增长；③ 扩展 scaffold 生成项目验收覆盖二次 `db:seed`（`TestGeneratedProject` 子测试或新测试）；④ `docs/scaffold.md` 验收更新，保持 `TestTemplate` 字节一致。 | `examples/app/seeders/user_seeder.go`、`scaffold/_template/app/seeders/user_seeder.go`、`examples/app/app_test.go`、`scaffold/e2e_test.go`、`docs/scaffold.md` | 无 | `go test -count=1 -v ./examples/app -run '^(TestSeedIdempotent\|TestDBCommands)$'`；`go test -count=1 -v ./scaffold -run '^(TestTemplate\|TestGeneratedProject)$'`；`go test -count=1 ./examples/app ./scaffold`（回归）；`go vet ./examples/app ./scaffold`；`test -z "$(gofmt -l examples/app scaffold)"` | 已完成 |
| T185 | 【P2】规则与门禁同步：① 重写 `AGENTS.md` 的装配/模块/任务/版本/包列表/配置前缀/最终门禁内容：删除已被拒绝的配置前缀自动装配，明确 `Options.Modules`，更新 32 份模块设计文档 + `manual.md`（共 33 份设计文档）、T01–T172 + 阶段 36、版本以 `CHANGELOG.md` 为准；② 更新 `docs/tasks.md` §6 最终验收 `-race` 列表（加入 `policy`、`websocket`、`notification`、`view`、`session`、`event`、`captcha`、`httpclient`、`validation`、`database`、`scaffold`、`app` 等有 `-race` 承诺的包）与 CGO 列表（加入 `cache`、`session`、`console/commands`、`scaffold` 等纯 Go 数据库测试包）；③ `README.md` 验证段补齐 `test -s CHANGELOG.md`、草稿检查、文档链接检查或直接引用 §6；④ 文档链接检查通过。 | `AGENTS.md`、`docs/tasks.md`、`README.md` | 无 | `test -z "$(rg -n 'Activation by config prefix' AGENTS.md)"`；`rg -n 'Options\.Modules' AGENTS.md` 命中；`for p in policy websocket notification view session event captcha httpclient validation database scaffold app; do rg -q "\\./$p" docs/tasks.md README.md AGENTS.md \|\| exit 1; done`；`test -s CHANGELOG.md`；执行 §6 文档链接检查（输出 `[]` 且退出 0） | 已完成 |
| T186 | 【P3/收尾】文档一致性修正与阶段收尾：① 修正已确认的文档项：`docs/configuration.md` WebSocket 装配注释与 list 规则冲突、`docs/queue.md`/`docs/configuration.md` 表名规则、`docs/make.md` 的 `gsf new --mini` 与 next 提示、`docs/console.md` Table 宽度与 130 退出码说明、`docs/manual.md` 过期的 `examples/database` 失败说明、`docs/README.md` cache 描述补 database 驱动、`README.md` 示例计数、`docs/tasks.md` 旧阶段说明（标注已被 T158 取代）、`docs/config.md` 验收证据、`docs/scaffold.md` 上线前 `APP_DEBUG=false` 提醒；② `CHANGELOG.md` 新增 1.29.0（列 T173–T185 的行为/配置/升级须知：HTTP 新键与 0 语义、worker 停机语义、WebSocket ShutdownTimeout、session Redis key 变化、routing 中间件顺序等）；③ 同步 `docs/README.md`、`AGENTS.md` 版本/任务计数；阶段 36 完成后将本阶段标题、说明与任务表整段迁入 `docs/archive/tasks-completed.md`，更新 `docs/tasks.md` §3/§7；④ 执行更新后的 §6 全量最终验收。 | `docs/configuration.md`、`docs/web.md`、`docs/queue.md`、`docs/make.md`、`docs/console.md`、`docs/manual.md`、`docs/README.md`、`README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`、`docs/config.md`、`docs/scaffold.md`、`AGENTS.md`、`CHANGELOG.md` | T173–T185 | `go test -count=1 ./...`；`go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth ./validation ./database ./scaffold ./app ./session ./view ./notification ./event ./websocket ./captcha ./httpclient ./policy`；`CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth ./cache ./session`；`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`；`go vet ./...`；`test -z "$(gofmt -l .)"`；`test -s CHANGELOG.md`；`! grep -l '^> 状态：草稿' docs/*.md`；§6 文档链接检查（输出 `[]` 且退出 0）；`go build ./examples/...`；`go test -count=1 ./examples/...`；`rg` 确认 `docs/tasks.md`、`docs/configuration.md`、`docs/manual.md`、`docs/console.md`、`docs/README.md`、`README.md` 中上述旧描述已清除或标注取代 | 待开始 |

#### 阶段 36 暂缓事项（预留未来任务编号）

| 预留 ID | 事项 | 暂缓原因 |
|---|---|---|
| T187 | MySQL TLS 配置入口（`DB_TLS_MODE` 与 CA/cert/key 映射 `gomysql.Config.TLSConfig`） | 属 P2 功能扩展，需先确认新配置键与证书校验语义；非本轮发布阻塞；使用私有网络 MySQL 可暂缓 |
| T188 | `App.Close` 并发安全（锁/once 与错误聚合） | P3；当前无内部并发调用，公共契约未承诺并发 `Close`，需确认 API 语义后再做 |
| T189 | `cache.Remember` singleflight 的 leader ctx/等待者取消语义 | P3；`docs/cache.md` 未约定取消语义，改 `WithoutCancel`/`DoChan` 属并发契约变更 |
| T190 | `cache.DatabaseStore` 乐观重试上限/退避与 `ClearPrefix` 分批 | P3；文档已声明重试策略，属大规模性能优化 |
| T191 | Queue database 复合索引与冲突重试退避 | P3；需索引迁移与真实 MySQL/PostgreSQL `EXPLAIN` 验证 |
| T192 | SQLite 文件库 WAL / busy_timeout / 连接池默认 | P3；文档定位开发与中小流量；DSN pragma 与已有 `file:` URI 兼容需单独设计 |
| T193 | `scaffold.Generate` 并发同目录 `O_EXCL`/原子占位 | P3；并发写同一目标非文档承诺场景 |
| T194 | Session 登出与在途请求保存竞态（CAS/墓碑） | P3；需跨 Store 的删除/保存一致性设计，`docs/session.md` 只约定最后写入覆盖 |
| T195 | `AccessLog` panic 请求日志与 `Recovery` 对 `http.ErrAbortHandler` 的处理 | P3；低概率可观测性边界，需核对标准库中止约定 |
| T196 | `cache.FileStore` 进程内互斥锁等待的 ctx 取消 | P3；低频路径，需改为可取消信号量 |
| T197 | CLI 边缘项批次：console 多余位置参数、`gsf help` 退出码、符号链接项目根、`gsf build` 外层 git tag、子包迁移 ID 碰撞、next 提示补子包 import | P3；非生产阻塞，随 CLI 整理批次处理 |
| T198 | 热路径性能优化：routing `ServeHTTP` Build 锁快路、`web.Locale` 缓存、`BroadcastMessage` 共享 payload、`apidoc` 失败日志限频 | P3；性能优化，不与正确性修复混用 |
| T199 | Redis Cluster `Client.Scan` 集群遍历修复与验证（影响 `cache.ClearPrefix`） | 待验证；需真实 Redis Cluster 或集群模拟环境，先确认 go-redis 集群遍历 API 行为 |
| T200 | 健康检查/就绪探针、指标与部署运维手册 | P3 路线图功能缺口；需产品确认范围与暴露面 |
| T201 | 真实 MySQL/PostgreSQL/Redis Sentinel/Cluster/S3 集成验证与 `govulncheck` 依赖扫描 | 需要外部环境与网络；本轮未覆盖，留待发布前专项 |

#### 阶段 36 不纳入说明（不重开/非缺陷）

- 不重开 T01–T172 已完成任务；T184 是模板 seeder 幂等的新缺陷修复（T161 仅修复 `examples/database/main.go` 首次运行碰撞并已记录重复运行限制），T185/T186 是规则与文档同步。
- 复核确认为设计取舍/文档化边界、不作为缺陷立项：H-02 内存 store 惰性过期、H-04 `.env.example` 本地调试默认、M-14 `httpclient` 不设响应体上限、M-16 的 HTTP 200 封套、Cookie `Secure=false` 默认、apidoc 无内置认证/CDN、notification 无自动清理、`RetryDeadLetters` 至少一次重复、event 监听不 recover、schedule overlap 续租仅 warn、filesystem symlink 不检测、migrations 无并发锁；以上仅在 T186 补充必要文档提醒，不改自动行为。
- 不纳入本阶段的 P3 架构/性能优化与功能扩展见上方暂缓表（T187–T201）；`examples/database` 重复运行限制按现有 `docs/manual/database.md` 保留，不追加到本轮。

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
go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth ./validation ./database ./scaffold ./app ./session ./view ./notification ./event ./websocket ./captcha ./httpclient ./policy
CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth ./cache ./session ./console/commands ./scaffold
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
test -z "$(gofmt -l .)"
test -s CHANGELOG.md
! grep -l '^> 状态：草稿' docs/*.md
python3 -c "import os,re,sys; bad=[(p,t) for r,_,fs in os.walk('docs') for f in fs if f.endswith('.md') for p in [os.path.join(r,f)] for s in [re.sub(r'\x60{3}.*?\x60{3}', '', open(p).read(), flags=re.S)] for s in [re.sub(r'\x60[^\x60\n]*\x60', '', s)] for t in re.findall(r'\]\(([^)#]+)', s) if not t.startswith(('http','mailto:')) and not os.path.exists(os.path.normpath(os.path.join(r,t)))]; print(bad); sys.exit(1 if bad else 0)"
go build ./examples/...
go test -count=1 ./examples/...
```

注：`! grep -l '^> 状态：草稿' docs/*.md` 要求最终验收时 `docs/*.md` 中没有草稿；新增设计草稿需在最终验收前完成确认并写入任务，或按文档治理移出 `docs/` 根目录。

## 7. 当前进度

- 阶段 36 生产就绪整改（T173–T186）进行中：依据 [`reviews/2026-12-25-production-readiness-recheck/review.md`](reviews/2026-12-25-production-readiness-recheck/review.md)；发布阻塞项 T173–T176（HTTP 默认防护、schedule Exec、queue worker 停机、WebSocket 停机）；P2 为 T177–T185；P3 文档收尾 T186；暂缓项预留 T187–T201。T173 已完成（HTTP 默认防护：`HTTP_READ_TIMEOUT` 30s、四个超时键 0/负值启动失败、`HTTP_BODY_LIMIT` 默认 1 MiB 并挂入默认根链）；T174 已完成（Exec 进程组取消 + `WaitDelay` 2s、流式输出/末尾 4 KiB 上限、`TestExecProcessTree`/`TestExecOutputBounded`）；T175 已完成（worker 取消不中止在途 job、取消后不再 Reserve、job timeout 仍取消并重试；`TestWorkerGracefulShutdown`）；T176 已完成（`WEBSOCKET_SHUTDOWN_TIMEOUT` 默认 5s、`Hub.Close` 等待在途 handler 超时记 warn、`App.Close`/失败回滚先关 Hub；`TestHubCloseWaitsHandlers`/`TestCloseWebSocketBeforePackages`）；发布阻塞项 T173–T176 全部完成；T177 已完成（`Engine` 显式覆写 `Run`/`RunTLS`/`RunUnix`/`RunFd`/`RunListener`/`RunQUIC` 先 `Build()` 失败不监听；`docs/routing.md` 明确原生 gin 路由不执行 routing 根/组中间件；`TestEngineRunBuildsRoutes`）；T178 已完成（中间件改为 `Build` 时按最终根/组状态解析：根 `Use`/`UseNamed` 对全部 routing 路由与 fallback 生效、同组后续 `Use`/`UseNamed` 对已注册路由生效；自定义 fallback 统一根+组链不跳过不重复；`TestMiddlewareRegistrationOrder`）；T179 已完成（`JWT.Middleware` 区分预期认证失败 40100 与内部错误 50000 并记录原因不含 token；`TestMiddlewareErrorClassification`）；T180 已完成（非法 URL 的 `*url.Error.URL` 文本脱敏 userinfo/query/fragment 并保留 `errors.Is/As`；`TestInvalidURLSanitized`）；T181 已完成（Redis session key 改为 `session:` + SHA-256 hex、旧 key 不读取随 TTL 过期；`TestStoreRedisHidesSessionID`）；T182 已完成（Redis `Reserve` 过期租约分批回收：单次最多 100 条、多轮清空积压；`TestRedisReserveExpiredLeaseBatch`）；T183 已完成（`CORSConfigFromEnv` 将负 `MaxAge`/`*`+credentials/非法来源等语义错误写入 `env.Err`，`app.New` 在 Packages.Configure/Init 与内置模块装配前失败；`TestCORSConfigFromEnvValidation`/`TestAppCORSValidationBeforeModules`）；T184 已完成（示例与模板 `UserSeeder` 按邮箱幂等插入演示账号与 10 个固定 factory 用户；`TestSeedIdempotent`、scaffold E2E 二次 `db:seed` 后 `user:count` 保持 11）；T185 已完成（重写 `AGENTS.md`：删除配置前缀自动装配、明确 `Options.Modules`、更新 32 份模块设计文档 + `manual.md`（33 份设计文档）/包列表/阶段进度/版本以 `CHANGELOG.md` 为准与最终门禁；`docs/tasks.md` §6 扩充 `-race`/CGO 包列表与 examples 门禁；`README.md` 验证段补齐 CHANGELOG、草稿与文档链接检查；文档链接检查通过）；其余任务待开始，当前无进行中任务。
- 阶段 35 policy（T170–T172）已完成并归档：独立可选 `policy` 包（`Policy`/`Gate`/`Before`/`Allow`/`Authorize`、`Require`/`RequireType` 中间件）；`examples/policy` 可编译并冒烟通过；`docs/policy.md` 状态 `已实现`、手册 `docs/manual/policy.md`、覆盖矩阵更新为 28 个示例/32 份设计文档；版本与落地记录见 [`CHANGELOG.md`](../CHANGELOG.md)（1.28.0）；任务表见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
- 阶段 0–35（T01–T172）全部完成并归档，任务表与历史进度记录在 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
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
