# 生产就绪度审查复核：正式问题清单

> 状态：已确认｜日期：2026-12-25
> 复核对象：[`reviews/2026-12-25-production-readiness/review.md`](../2026-12-25-production-readiness/review.md)（v1.28.0 工作区，H-01..H-04 / M-01..M-19 / L-01..L-12）
> 方法：逐条源码重查 + 独立探针复现 + 历史任务验收扫描；三个并行复核切片（报告挑战、历史任务审计、遗漏风险扫描）
> 结论：**无 P0；真正必须修复的 P1 为 4 项**（HTTP 默认读超时/请求体上限、schedule Exec 超时失效、queue:work 取消中止在途作业、WebSocket 停机不等 handler）。原报告 4 项高中有 2 项属于已文档化的设计取舍（H-02 内存存储惰性过期、H-04 `.env.example` 本地调试默认），H-03 降为 P2；新增 5 项遗漏风险（1 项确认的中间件顺序绕过、1 项日志凭据泄漏等）。未发现历史任务“虚假完成”，但存在验收口径缺口（最终门禁清单、seeder 幂等验收、T161 部分修复）。本快照只读。

## 1. 复核结论摘要

| 类别 | 数量 | 要点 |
|---|---|---|
| P0（阻塞） | 0 | 未发现立即不可上线的缺陷 |
| P1（必须修复） | 4 | H-01（收窄为无 ReadTimeout + 默认无请求体上限）、M-01、M-02、M-03 |
| P2（应修复/文档承诺不一致/安全加固） | 11 | 含新增 N-01、N-02，以及原 L-10 中确认为真实缺陷的 httpclient URL 泄漏 |
| P3（建议/文档/已知边界） | 14 组 | 多数为文档滞后、性能优化、声明边界 |
| 设计取舍/非问题 | 10+ | H-02、H-04、M-14、M-16 等，不应计为缺陷 |
| 待验证 | — | Redis Cluster Scan 行为、真实 MySQL/PG/Redis/S3 集成、依赖 CVE |

严重度口径：P1 = 真 Bug 或默认生产防护缺口，影响正确性/安全/优雅停机且已有可复现证据；P2 = 明确的契约不一致、安全加固或条件性绕过；P3 = 文档滞后、低概率边界、性能优化或已声明的设计边界。

## 2. 原报告逐项复核

### 2.1 高严重度

| 原编号 | 复核结论 | 现定级 | 依据与更正 |
|---|---|---|---|
| H-01 | **确认，但收窄范围** | **P1** | 真正问题是 `web/server.go:90-96` 未设 `ReadTimeout`，且 `app/app.go:368-373` 默认中间件链无 `BodyLimit`、脚手架 JSON 路由未挂载（`web/middleware.go:151-169` 的 `BodyLimit` 可用但非默认）。`WriteTimeout` 不设默认是 `docs/web.md:291` 明确取舍；`MaxHeaderBytes` 可通过嵌入的 `*http.Server` 设置（只是无 env/`ServerConfig` 入口）。探针：`ReadHeaderTimeout=100ms`、请求体延迟 800ms → handler 803ms 后才读到 body（§3 P1-1） |
| H-02 | **非 Bug（设计取舍）** | P3 建议 | 行为属实，但 `docs/cache.md:289,291,382`、`docs/session.md:175,232`、`docs/auth.md:365` 明确“惰性过期/不启后台 goroutine/仅单实例开发测试降级”。原报告行号 `session/store.go:317-355`、`auth/refresh.go:357-400` 不存在（两文件 76/279 行），实际 `session/store.go:25-76`、`auth/refresh.go:48-107` |
| H-03 | **确认（代码不一致）** | **P2** | `queue/redis.go:55-60` 过期租约回收无 `LIMIT`（延迟分支 `:49` 有 `LIMIT 0 100`）；需同窗口大量租约同时过期才放大，一行可修，定为 P2 |
| H-04 | **非 Bug（设计取舍）** | P3 建议 | 模板 `.env.example` 均为 `APP_ENV=local` + `APP_DEBUG=true`，`docs/config.md:157` 明列为本地开发开关，`docs/app.md:417-425` 作为本地示例，框架未设置时默认 `false`（`config/env.go:46`）。只需补“上线前关闭”提醒，不列 P1 |

### 2.2 中严重度

| 原编号 | 复核结论 | 现定级 | 依据与更正 |
|---|---|---|---|
| M-01 | **确认** | **P1** | `queue/worker.go:135-145,303,495-516`；`TestWorkerCancellation`（`queue/worker_test.go:1206-1252`）固定 `OutcomeRetrying` + `context.Canceled`；运行日志见 §3 P1-3。与 `docs/app.md:460`、`docs/queue.md:135,351` 相反 |
| M-02 | **确认** | **P1** | 探针：`Hub.Close` 1ms 返回时 handler 仍阻塞（§3 P1-4）；`websocket/hub.go:92-105,233-256`；hijack 连接不受 `http.Server.Shutdown` 等待；`app/app.go:318-333,463-476` 关闭顺序 |
| M-03 | **确认** | **P1** | 探针：`schedule.Exec("sh","-c","sleep 2; echo done").Timeout(200ms)` 实际耗时 2.018–2.028s（§3 P1-2）；`schedule/run.go:218-240` 未设 `WaitDelay`/进程组，`CombinedOutput` 全量入内存 |
| M-04 | **确认但降级** | P3 | `app/app.go:456-466` 无锁；顺序调用幂等成立，`OnClose` 仅 `New` 阶段使用，无内部并发调用；文档未承诺并发安全 |
| M-05 | **确认（修正措辞）** | P2 | 原报告说“既未写日志”不准确：`web.Fail` 会写一条通用 `request failed`（40100/固定 msg，Warn）；真正的缺陷是 `auth/jwt.go:283-293` 新建 BizError 未带 `Cause`，`Provider.Find` 的 DB 错误被丢弃，`web/error.go:96-107` 无法记录原因。响应固定 40100 是 `docs/auth.md:353` 的设计取舍 |
| M-06 | **确认（区分设计）** | P2 | 探针：`r.Engine.ServeHTTP` 对 `r.GET` 路由返回 404（即 `r.Run()` 路径），经 `r.ServeHTTP` 返回 200；原生 gin 路由经 routing 中间件 → 200 但根中间件未执行（mw=false）。逃生口本身是文档化设计，但 `docs/routing.md:25,157,285` 称 `r.Run` “仍可用”且未警示中间件绕过，属真实陷阱/文档缺陷，定 P2 |
| M-07 | **确认** | P2 | 探针：`APP_DEBUG=maybe` + `LOG_LEVEL=verbose` + `CORS_MAX_AGE=-1h` → `env.Err()` 仅有 `APP_DEBUG`，其余由 `logging.New`/`web.CORS.Validate` 分阶段报。`docs/configuration.md:12`、`docs/app.md:450`、`docs/queue.md:599` 与实现矛盾；`web.CORS` 在模块/扩展 `Init` 之后（`app/app.go:364-367`） |
| M-08 | **确认** | P3 | 探针：环境 `HTTP_*_TIMEOUT=0s` → `env.Err()=nil`，`ServerConfig` 为 0，`NewServer` 后变回 `10s/2m/10s`（`web/server.go:49-61,77-85`）。文档未约定 0 的含义，属配置校验缺口 |
| M-09 | **确认（文档冲突）** | P3 | 探针：`DB_CONNECTIONS=default,` → `env.Err()=nil`、`Open` 报 `connection name must not be empty`；`REDIS_CONNECTIONS=` 回退 default。`docs/configuration.md:17` 与 `docs/database.md:153`/`docs/filesystem.md:123` 冲突；模块文档已固定该行为，建议修总览文档而非改代码契约 |
| M-10 | **确认（设计取舍边缘）** | P3 | `cache/cache.go:323-330` 用首个调用方 ctx 做 loader；`docs/cache.md:281-283` 只承诺等待同一结果，未约定取消语义 |
| M-11 | **确认（已声明重试策略）** | P3 | `cache/database.go:292-321,374-447` 无重试上限/退避（`docs/cache.md:378` 已写“ctx 取消返回错误”）；`:466-480` 全量载入 hash |
| M-12 | **确认事实，降级并更正描述** | P3 | SQLite 无 WAL、池 25 属实；但默认脚手架是 `CACHE_DRIVER=memory`、`QUEUE_DRIVER=database`，`session` 不在 `app` 装配内，原报告“同时启用 DB 队列/session/cache database 驱动”不准确；`docs/database.md:190` 已明示 SQLite 面向开发/中小流量 |
| M-13 | **确认（性能）** | P3 | `queue/schema.go:34-39` 单列索引；`queue/database.go:167-210` 冲突立即重试 |
| M-14 | **非 Bug（设计边界）** | P3 建议 | `httpclient/client.go:249` 全量读；`docs/httpclient.md:153,199` 明确不设响应体上限并提供 `HTTPClient()` 流式入口 |
| M-15 | **部分确认** | P2/P3 | PG 默认 `sslmode=disable` 是文档化默认（`docs/database.md:173`）；MySQL 无 TLS 配置入口是真实功能缺口（`database/config.go:41-54`、`database/open.go:314-331` 无 TLS 字段）。PG 默认保留，MySQL 补入口 |
| M-16 | **功能缺口，非 Bug** | P3 路线图 | 无 healthz/metrics、HTTP 200 封套是 `docs/web.md:246` 设计；缺部署运维手册属覆盖缺口 |
| M-17 | **确认（边缘竞态）** | P3 | `scaffold/scaffold.go:107-112,136-156` TOCTOU；并发写同一目标非文档承诺场景；`gsf make` 已用 `O_EXCL` |
| M-18 | **确认** | P2 | `scaffold/_template/app/seeders/user_seeder.go:38`（与 `examples/app` 同步）固定 `WithSeed(42).CreateMany(...,10)`；第二次 `db:seed users` 唯一约束失败（前次切片在生成项目实测；可用确定性 Faker + `users.email` 唯一约束复核）。`docs/database.md:445` 要求 seeder 自行保证幂等；`docs/scaffold.md:209` 只验收一次 `db:seed` |
| M-19 | **确认（文档债务）** | P2 | `AGENTS.md:9-10,15,17-18,23,29-30,57,79` 仍描述已废弃的配置前缀自动装配、20 份文档/T01–T102/1.13.0；实际 32 份/T01–T172/1.28.0（`CHANGELOG.md:5`） |

### 2.3 低严重度

| 原编号 | 复核结论 | 现定级 | 说明 |
|---|---|---|---|
| L-01 | 确认 | P2/P3 | 最终门禁 `docs/tasks.md:104-105`、`README.md:325-326` 的 `-race`/CGO 列表缺 `policy/websocket/notification/view/session/event/captcha/httpclient/validation/database/scaffold/app` 等文档承诺包（见 §6） |
| L-02 | 确认 | P3 | `docs/configuration.md:150` WebSocket 注释仍称“不进入 app 装配”，与 `:4/:426`、`app/app.go:151-153` 矛盾 |
| L-03 | 确认 | P3 | `docs/tasks.md:123` 旧 `API_DOCS_*` 启用规则/`Options.APIDoc`；`:85` README websocket 描述已过期 |
| L-04 | 确认 | P3 | `docs/web.md:291` 称 `ServerConfig` 可设 `WriteTimeout`（无字段）；`docs/queue.md:172`/`docs/configuration.md:338` 表名规则漏首字符 |
| L-05 | **部分确认（更正）** | P3 | `docs/make.md:26,217,234,261` 缺 `--mini`/完整版 next 的 `cp .env.example .env`；`docs/console.md:281`（Table 实际按 rune）、`:338`（130 仅命令返回 error 时）；`docs/manual.md:116` 过期失败说明。原报告称 `docs/manual.md:40` 过期不成立（当前与 28 示例/32 文档一致） |
| L-06 | 确认 | P3 | console 内置命令未校验 `NArg()`；`gsf help nope` 退出 0（已实测） |
| L-07 | 确认 | P3 | `cmd/gsf/project.go:10-26` 未 `EvalSymlinks` |
| L-08 | 确认（行号更正） | P3 | `routing/engine.go:658-671` 每请求 Build 取锁、`web/middleware.go:203-216` 每请求排序 locales、`websocket` 每连接复制 payload、`apidoc/mount.go:45-62`（原报告 `:280-304` 不存在）失败每请求 error |
| L-09 | 确认 | P3 | `cache/file.go:134-150` 进程内 `s.mu.Lock()` 不可取消，与 `docs/cache.md:309` 不符 |
| L-10 | **部分确认，其中 2 项升级** | P2/P3 | **确认并升 P2**：`httpclient` 非法 URL 错误含原始 query/userinfo（探针见 §3，违背 `docs/httpclient.md:199,212`）；**P2**：session ID 进 Redis key 后写日志（新增 N-02）。**P3/设计取舍**：Cookie `Secure=false` 默认（`docs/cookie.md:101,191` 已说明生产应设 true）、apidoc 无内置认证/CDN（`docs/apidoc.md:119,381` 明示）、auth 文档“禁用用户立即失效”默认 Provider 不成立（`docs/auth.md:349,361` 与 `auth/provider.go:70-86`）、日志 0644/0755 |
| L-11 | **部分确认** | P3 | `RetryDeadLetters` 重复已由 `docs/queue.md:432` 明示至少一次；session 登出与在途保存竞态（新增 N-03，文档未明示）；notification 无自动清理已声明（`docs/notification.md:248,272`） |
| L-12 | 确认 | P3 | 子包迁移 ID 碰撞（`scaffold/make_migration.go:52`、`database/migrate.go:66-68`）；`gsf build` 取外层 git tag；子包 handler/middleware next 提示缺 import |

## 3. 正式问题清单

### 3.1 P0（阻塞发布）

无。

### 3.2 P1（真正必须修复，4 项）

#### P1-1 默认 HTTP 服务无读超时、默认无请求体上限（原 H-01）

- **定位**：`web/server.go:27-33,90-96`；`app/app.go:368-373`；`scaffold/_template/app/internal/routes/routes.go`、`internal/handler/user.go:54`；`docs/web.md:291`
- **证据**：`http.Server` 只设 `ReadHeaderTimeout`（10s）与 `IdleTimeout`（2m），没有任何 `ReadTimeout`；`ServerConfig`/env 无 `ReadTimeout`/`BodyLimit` 入口；默认链为 `RequestID/AccessLog/CORS/Locale`，`web.BodyLimit`（`web/middleware.go:151-169`）需业务逐路由挂载；脚手架 JSON 端点直接 `ShouldBindJSON`。
- **复现**：临时程序构造 `web.NewServer(handler, web.ServerConfig{ReadHeaderTimeout: 100ms})`，TCP 客户端只发请求头，延迟 800ms 再发 4 字节 body；结果 `handler read after 803ms, response="HTTP/1.1 200 OK"`。说明请求头之后的慢请求体完全不受 `ReadHeaderTimeout` 约束。
- **影响**：默认 `HTTP_HOST` 为空监听所有网卡时，慢速请求体可长期占用连接/goroutine；未挂 `BodyLimit` 的路由单请求可耗尽内存。
- **修复**：增加 `HTTP_READ_TIMEOUT`（0 表示关闭）并传入 `http.Server`；在 `app` 根链默认挂可配置的 `BodyLimit`（或至少在脚手架 JSON 路由挂载并在文档强制要求反代超时）。`WriteTimeout` 维持“默认不设”的设计并在文档修正 `ServerConfig` 可设的表述；`MaxHeaderBytes` 可经嵌入 `Server.Server` 设置，按需补 env。
- **证据级别**：已复现（探针）。

#### P1-2 `schedule` Exec 超时/取消无法约束孙进程，且输出全量入内存（原 M-03）

- **定位**：`schedule/run.go:218-240`；`docs/schedule.md:359,379`
- **证据**：`exec.CommandContext(ctx, ...)` + `cmd.CombinedOutput()`，未设置 `WaitDelay`，未使用进程组；`CommandContext` 只杀直接子进程，孙进程继承 stdout/stderr 管道时 Wait 要等管道全部关闭。
- **复现**：临时程序 `s.Exec("sh","-c","sleep 2; echo done").EveryMinute().Timeout(200*time.Millisecond)`，`s.RunAt(ctx, now)` 实测耗时 **2.018s / 2.028s**（两次运行），错误 `schedule: exec "sh" failed: context deadline exceeded`。预期应约 200ms 返回。
- **影响**：`schedule:run`（cron 每分钟进程）和 `schedule:work` 在 SIGTERM 时被包装脚本/后台子进程拖住；`RunAt` 的 `WaitGroup` 与 overlap 锁释放延迟；大输出命令内存随输出线性增长（仅失败时截断 4KB）。
- **修复**：设置 `cmd.WaitDelay`，在支持平台将子进程放入独立进程组并在取消时 kill 整组；输出改为带上限的流式写入（保留失败尾部用于错误）。
- **证据级别**：已复现（探针）。

#### P1-3 `queue:work` 取消信号中止在途作业并消耗 attempt，与文档“处理完当前任务退出”相反（原 M-01）

- **定位**：`queue/worker.go:135-145,303,495-516`；`queue/worker_test.go:1206-1252`；`docs/app.md:460`、`docs/queue.md:135,351`
- **证据**：`Worker.Run(ctx)` 把 worker ctx 原样传给 `Work(ctx)` → `runAttempt(ctx,...)` → `context.WithTimeout(logging.Into(ctx,...), timeout)`；取消后 handler 返回 `context.Canceled`，`Work` 走失败分支：`OutcomeRetrying`、`Release(backoff)`（`queue/worker.go:314-337`），满额进 DLQ（`:340-341`）。现有测试 `TestWorkerCancellation` 明确断言 `OutcomeRetrying && errors.Is(res.Err, context.Canceled)`。
- **复现**：`go test -count=1 -run '^TestWorkerCancellation$' -v ./queue` 通过，日志输出：
  `WARN queue job failed, retrying component=queue job=coreHookJob id=id-cancel-release queue=default attempt=1 max_attempts=3 retry_in=2s err="queue: job canceled: context canceled"`。
- **影响**：滚动发布/重启 worker 会中断在途作业并消耗一次 attempt；只剩最后一次尝试的作业会被推进 DLQ，同时产生误导性的 failure/retry 事件。与 `web.Server` 等待在途请求的停机会话不一致。
- **修复**：二选一并统一代码、测试与文档：在途 job 使用与 worker 取消解耦的上下文（`context.WithoutCancel(ctx)` + job 自身 timeout）完成后再退出；或把 `docs/app.md`/`docs/queue.md` 改为“取消即中止并消耗 attempt/可能进 DLQ”，并说明已知代价。
- **证据级别**：已复现（现有测试 + 运行输出）。

#### P1-4 WebSocket 停机不等待在途 handler，资源关闭顺序存在缺口（原 M-02）

- **定位**：`websocket/hub.go:92-105,233-256`；`app/app.go:318-333,463-476`；`docs/websocket.md:249`
- **证据**：`Hub` 的 `Handler` 在升级请求的 goroutine 内同步执行 `h.runHandler`；`Hub.Close` 只对每条连接 `conn.Close` 并等待关闭动作，不跟踪/等待 `runHandler`。WebSocket 连接已 hijack，`http.Server.Shutdown` 不等待 hijacked 连接（标准库语义）；`Serve` 返回后 `app.Close` 依次关闭自定义包/Configure 资源 → WebSocket → Filesystem → Redis → Database → 日志（closers 逆序），在途 handler 可能在资源关闭后仍执行。
- **复现**：临时程序注册一个阻塞在 channel 上的 `hub.Handler`，通过真实 ws 连接进入 handler 后调用 `hub.Close()`；结果 `Hub.Close returned in 1ms while handler is STILL BLOCKED`。
- **影响**：滚动停机时正在写 DB/Redis/调用包服务的 WS handler 会得到 `database is closed` 等错误或静默丢写；包资源先于 hub 关闭进一步放大。
- **修复**：Hub 用 `sync.WaitGroup` 跟踪 `runHandler`，`Close` 在关闭连接后等待 handler 退出（可设上限并在超时记录日志）；把 hub 的关闭放到自定义包资源关闭之前（`App.Close` 显式顺序或调整登记顺序）。
- **证据级别**：已复现（探针）+ 代码路径。

### 3.3 P2（应修复，11 项）

| 编号 | 问题 | 定位 | 证据/影响 | 建议 |
|---|---|---|---|---|
| P2-1（原 M-06） | `r.Run()` 提升自 gin，不触发 `Build` → routing 路由全部 404；原生 gin 路由绕过 routing 根中间件 | `routing/engine.go:96,109-116,510-535,658-671`；`docs/routing.md:25,157,285` | 探针：`r.Engine.ServeHTTP` 请求 `r.GET` 路由 → 404；`r.ServeHTTP` → 200；`r.Engine.GET` 经 `r.ServeHTTP` → 200 但根中间件未执行（mw=false）。`r.Run` 被文档称为“仍可用” | 覆写 `Run/RunTLS` 在监听前调用 `Build()`；根中间件安装到 gin 全局链或文档明确“原生 gin 路由不会执行根中间件”；`Build` 后 `.Static/.Handle` 等直连 gin 路由需自行保证认证/日志 |
| P2-2（新增 N-01） | 路由/Fallback 在注册时快照组中间件；先注册路由/fallback、后加根/组中间件，后者不生效；自定义 fallback 会跳过根中间件 | `routing/group.go:254-263`；`routing/engine.go:198-214,592-644`；`docs/routing.md:158-159,246` | 探针：先 `r.Fallback` 后 `r.UseNamed("auth")` → fallback `rootMiddlewareCalled=false`；先 `api.GET` 后 `api.UseNamed("auth")` → 早注册路由 `groupMiddlewareCalled=false`。`app.New` 先装根中间件再注册路由，默认路径安全；直接使用 routing 时可通过顺序漏认证/审计 | 中间件链在 `Build` 时按最终组状态生成（或文档强制“中间件必须在注册路由/fallback 前添加”）；fallback 链统一走根/组当前中间件。已复现 |
| P2-3（原 M-05） | auth 中间件丢弃底层错误：DB 故障被 40100 掩盖，日志只记通用 msg | `auth/jwt.go:245-251,283-293`；`web/context.go:35-65`；`web/error.go:96-107` | 中间件 `c.Fail(web.NewBizError(CodeUnauthenticated, ...))` 无 `Cause`，`web.Fail` 只记录 `request failed code=40100`（Warn），不记录 `Provider.Find` 的 DB 错误；客户端清 token/重试放大 DB 压力，监控无法区分 401 与基础设施故障 | 区分预期 token 失败与内部错误：预期保持 40100；内部错误记录原始 err（不含 token）并返回 50000/503；响应固定 40100 本身保留为设计 |
| P2-4（原 L-10 升级） | `httpclient` 非法 URL 错误泄漏原始 query/userinfo | `httpclient/client.go:197-200,371-378,414-425`；`request.go:123-125`；`docs/httpclient.md:199,212` | 探针：`httpclient.New().Get(ctx, "http://[::1]bad?token=secret", nil)` 返回 `httpclient: GET <invalid-url>: invalid URL: parse URL: parse "http://[::1]bad?token=secret": invalid port "bad" after host`；`sanitizeError` 只在传输/读取阶段调用，未覆盖解析阶段；违反文档“query、userinfo、fragment 不出现在日志与错误中” | 解析错误也经 `sanitizeError`/自定义错误处理，移除 `*url.Error.URL` 中的原始 URL；补测试（非法 URL 带 token） |
| P2-5（新增 N-02） | Session 驱动将 Session ID 原样放进 Redis key，Redis 慢/错日志记录完整 key，可能泄漏会话凭据 | `session/redis.go:36-75`；`redis/hook.go:55-76`；`redis/config.go:21`；`docs/redis.md:418-426` | `redisSessionKey(id)="session:"+id`；hook 在错误/慢于 50ms（默认）时以 WARN/ERROR 记录 `key`，`APP_DEBUG=true` 时所有命令 DEBUG；文档称不记录 value/密码/完整参数但 key 本身含 bearer 会话 ID。有日志读取权限者可在 `SESSION_LIFETIME` 内劫持会话（静态确认） | 对敏感前缀的 key 脱敏/哈希后记录；或 `session.RedisStore` 对 ID 做 SHA-256 作为 Redis key（Cookie 仍保存原始 ID）；补日志不含 session id 的测试 |
| P2-6（原 H-03） | Queue Redis Reserve 回收过期租约 Lua 无 LIMIT | `queue/redis.go:49,55-60` | 延迟分支有 `LIMIT 0 100`，过期分支无；大量 worker 同时失联后租约集中到期时单脚本 O(N) 次 ZREM+RPUSH，阻塞共享 Redis 的 cache/session/锁 | 与延迟分支对齐加 `LIMIT 0 100`；补“批量过期租约”测试 |
| P2-7（原 M-07） | 配置语义校验在 `env.Err()` 之后，文档承诺“一次检查一次列全”不成立 | `docs/configuration.md:12`、`docs/app.md:450`、`docs/queue.md:599`；`logging/logging.go:41-60`、`web/cors.go:118-120`、`queue/queue.go:155-182`、`schedule/config.go:70-77`、`database/open.go`、`redis/manager.go:301-315`；`app/app.go:176,259-275,364-367` | 探针：`APP_DEBUG=maybe`+`LOG_LEVEL=verbose`+`CORS_MAX_AGE=-1h` → `env.Err()` 只有 `APP_DEBUG`；其余分别由 `logging.New`、`web.CORS` 返回（错误可不含键名）。CORS 校验在 DB/Redis/文件系统/包 Init 之后，失败前可能已产生文件等副作用 | 二选一：语义校验前移到 `ConfigFromEnv` 用 `env.AddError`（与 session/captcha/websocket 一致）；或修改三处文档明确两阶段与只报首个组件错误，并将 `web.CORS` 校验前移 |
| P2-8（原 M-18） | 完整版模板 `UserSeeder` 非幂等，第二次 `db:seed` 失败；T161/脚手架验收只覆盖一次 | `scaffold/_template/app/seeders/user_seeder.go:38`、`examples/app/seeders/user_seeder.go:38`；`docs/database.md:445`、`docs/scaffold.md:209`；`docs/archive/tasks-completed.md:496` | 固定 `WithSeed(42).CreateMany(...,10)` 生成相同邮箱；第二次运行触发 `UNIQUE constraint failed: users.email`（前次切片在生成项目实测；确定性 Faker + 唯一约束静态可确认）。T161 只改了 `examples/database/main.go:58-63`，seeder 仍固定 seed，`docs/manual/database.md:186` 把它记为“重复运行前删库”的已知限制 | 模板 seeder 按存在性跳过/`FirstOrCreate`/每次随机邮箱；补“连续两次 `db:seed` 成功”验收；`examples/database` 与 `examples/app` 同步 |
| P2-9（原 M-19） | `AGENTS.md` 严重滞后且描述已被拒绝的配置前缀装配 | `AGENTS.md:9-10,15,17-18,23,29-30,57,79` | 断言 `any DB_* enables Database ... Cache/Filesystem always assembled`，与 `app/modules.go`/`app/app.go` 和已确认决策相反；20 份文档/T01–T102/1.13.0 vs 32 份/T01–T172/1.28.0；包/前缀清单缺新模块 | 按 `Options.Modules` 重写装配说明，更新规模、版本、包/前缀、`-race` 门禁列表 |
| P2-10（原 M-15 部分） | MySQL 无 TLS 配置入口 | `database/config.go:41-54`；`database/open.go:314-331` | `ConnectionConfig` 无 TLS 字段，`mysqlConnectionConfig` 未映射 `TLSConfig`；跨主机 MySQL 只能在代码侧替换 dialector。PG `sslmode=disable` 默认是 `docs/database.md:173` 文档化默认，不算缺陷 | 增加 MySQL TLS 配置（枚举/证书路径）映射到 `gomysql.Config.TLSConfig`；文档给出 PG/MySQL 生产 TLS 指引 |
| P2-11（原 L-01 / 历史 F1） | 最终验收门禁的 `-race` 与 CGO 列表未覆盖新模块 | `docs/tasks.md:104-105`、`README.md:325-326` | 仍只有 `logging i18n redis cache queue schedule auth`；各模块文档/归档承诺 `validation/database/scaffold/app/session/view/notification/event/websocket/captcha/httpclient/policy` 的 `-race`；README 缺 `CHANGELOG`/草稿/链接检查 | 三处同步补齐，或直接引用 `docs/tasks.md` §6 作为唯一门禁来源 |

### 3.4 P3（建议、文档滞后、已知边界）

| 编号 | 内容 | 依据 |
|---|---|---|
| P3-1 | `App.Close` 并发调用非线程安全 | `app/app.go:456-466`；无内部并发调用，文档未承诺并发安全；可加 mutex/once |
| P3-2 | HTTP `*_TIMEOUT=0s` 被接受后静默替换默认值 | 探针确认（`web/server.go:49-61,77-85`）；建议 ConfigFromEnv 拒绝 0 或区分未设置 |
| P3-3 | `DB_CONNECTIONS=`/`FILESYSTEM_DISKS=` 空项保留、Open 报错；Redis 丢弃 | 探针确认；`docs/configuration.md:17` 与模块文档冲突；建议统一或改总览文档 |
| P3-4 | `cache.Remember` singleflight 使用 leader ctx | `cache/cache.go:323-330`；建议 `WithoutCancel` + 内部超时或 `DoChan` 尊重等待者 ctx |
| P3-5 | `cache.DatabaseStore` 乐观重试无上限、`ClearPrefix` 全量载入 | `cache/database.go:292-321,374-447,466-480`；`docs/cache.md:378` 已说明重试直到 ctx；建议上限/退避/分批 |
| P3-6 | Queue database 驱动缺复合索引、冲突重试无退避 | `queue/schema.go:34-39`、`queue/database.go:167-210`；建议 `(queue, available_at, created_at)` 与退避 |
| P3-7 | SQLite 文件库默认无 WAL、池 25 | `database/open.go:307-308,422-430`；文档定位开发/中小流量；建议默认 pragma 与提示 |
| P3-8 | `scaffold.Generate` 并发同目录 TOCTOU 覆盖 | `scaffold/scaffold.go:107-112,136-156`；建议 `O_EXCL`/原子占位 |
| P3-9（新增 N-03） | Session 登出 `Destroy` 删除可被并发在途请求 `Save` 覆盖，会话“复活” | `session/middleware.go:68-83,112-124`；`session/session.go:328-338`；`docs/session.md:209` 只写最后写入覆盖；建议文档明示或墓碑/CAS |
| P3-10（新增 N-05） | `AccessLog` 在 handler panic 时无访问日志；`Recovery` 未特判 `http.ErrAbortHandler` | `web/middleware.go:55-100,115-149`；建议 AccessLog 用 defer、Recovery 对 `ErrAbortHandler` 重新 panic |
| P3-11 | `cache.FileStore` 进程内 `s.mu` 等待不可取消 | `cache/file.go:134-150`；`docs/cache.md:309`；改 channel 信号量 |
| P3-12 | 文档滞后与不一致：`configuration.md:150`、`tasks.md:123,85`、`web.md:291`、`queue.md:172`、`configuration.md:338`、`make.md:26,217,234,261`、`console.md:281,338`、`manual.md:116`、`docs/README.md:23`（cache 缺 database 驱动）、`README.md:194`（“28 个可运行示例” vs 实际 27 个可运行目录）、`docs/config.md:215-217`（`TestConfigDebug` 证据不准确） | 逐项静态核对；见 §5 |
| P3-13 | CLI 观察：console 内置命令忽略多余位置参数；`gsf help <unknown>` 退出 0；符号链接子目录找不到 `go.mod`；`gsf build` 取外层 git tag；子包迁移 ID 碰撞；handler/middleware next 提示缺子包 import | `console/commands/*`、`cmd/gsf/project.go:10-26`、`cmd/gsf/build_version.go:13-21`、`scaffold/make_migration.go:52`、`scaffold/make_guide.go:45-65`；前两项已实测，其余静态 |
| P3-14 | 性能/日志放大：`routing.ServeHTTP` 每请求取锁 Build、`web.Locale` 每请求排序 locales、`websocket.BroadcastMessage` 每连接复制 payload、`apidoc` 生成失败每请求记 error | `routing/engine.go:658-671,510-535`；`web/middleware.go:203-216`；`websocket/conn.go:169-181`、`hub.go:190-207`；`apidoc/mount.go:45-62` |

### 3.5 非问题 / 设计取舍（不应计为缺陷）

| 项 | 文档依据 |
|---|---|
| H-02 memory/session/auth 内存 store 惰性过期、无后台清理；`cache.FileStore`/`DatabaseStore` 过期行不自动清理 | `docs/cache.md:289,291,382`；`docs/session.md:175,232,259`；`docs/auth.md:365`；`docs/captcha.md:120` |
| H-04 脚手架/示例 `.env.example` 为 `APP_ENV=local` + `APP_DEBUG=true`（框架未设置默认 `false`） | `docs/config.md:157`；`docs/app.md:417-425`；`config/env.go:46` |
| M-14 `httpclient` 不设响应体大小上限（提供 `HTTPClient()` 流式出口） | `docs/httpclient.md:153,199` |
| M-16 业务错误统一 HTTP 200 封套、无内置健康检查/指标 | `docs/web.md:246`；`docs/apidoc.md` 等 |
| Cookie `Secure=false` 默认、apidoc 默认公开/CDN 无 SRI、notification 无自动清理、`RetryDeadLetters` 可能重复、event 监听 panic 不 recover、schedule overlap 续租失败仅 warn、filesystem symlink 不检测、migrations 无并发锁 | `docs/cookie.md:101,191`；`docs/apidoc.md:119,381`；`docs/notification.md:248,272`；`docs/queue.md:432`；`docs/event.md`；`docs/schedule.md:280`；`docs/filesystem.md:293,401`；`docs/database.md:298,471` |
| auth 不校验 `iat/nbf`、无 leeway、无 refresh family 重用检测、access token 无黑名单 | `docs/auth.md:302,307,350,410` |
| 队列工作函数忽略 ctx 时无法强杀 goroutine | `docs/queue.md:415,590` |
| PG 默认 `sslmode=disable` | `docs/database.md:173` |
| `routing` 原生 gin 方法不进入名称/约束/route:list/Without 体系（逃生口本身） | `docs/routing.md:18,25,157,285` |

## 4. 原报告需要更正的事实

1. **H-02 行号错误**：`session/store.go` 仅 76 行、`auth/refresh.go` 仅 279 行；原引用 `:317-355`、`:357-400` 不存在，实际 `session/store.go:25-76`、`auth/refresh.go:48-107`。且该行为文档已声明，降为设计取舍。
2. **H-04 定级与理由**：`.env.example` 是本地开发示例（`APP_ENV=local`），框架未设置默认为 `false`；不列 P1。
3. **H-01 范围**：`WriteTimeout` 不设默认是文档明确取舍；`MaxHeaderBytes` 可通过嵌入 `*http.Server` 设置；真正 P1 是默认无 `ReadTimeout` + 默认无请求体上限。
4. **M-12 影响描述**：默认脚手架是 `CACHE_DRIVER=memory`、`QUEUE_DRIVER=database`，`session` 不在 `app` 装配；并非“同时启用 DB 队列/session/cache database 驱动”。
5. **L-05 `docs/manual.md:40`**：该行当前描述（28 示例/32 文档）正确，不是过时项；过时的是 `:116`。
6. **L-08 行号**：`apidoc/mount.go:280-304` 不存在（文件 90 行），实际 `:45-62`。
7. **M-05 措辞**：不是“完全不写日志”，而是只写通用 40100 日志、丢失底层错误原因。
8. **M-14 / M-16 / Cookie / apidoc / notification 等**：文档明确声明为边界/取舍，不再计入“缺陷”数量。

## 5. 新增遗漏风险（原报告未覆盖）

| 编号 | 结论 | 定级 | 定位与验证 |
|---|---|---|---|
| N-01 | 路由/Fallback 中间件注册时快照，后加中间件对已注册路由/fallback 不生效；自定义 fallback 跳过根中间件 | P2（已复现） | `routing/group.go:254-263`、`routing/engine.go:198-214,592-644`；探针输出见 §3 P2-2 |
| N-02 | Session 的 Redis key 含原始 Session ID，Redis 慢/错日志记录完整 key | P2（静态确认） | `session/redis.go:36-75`、`redis/hook.go:55-76`、`redis/config.go:21` |
| N-03 | Session `Destroy` 删除可被并发在途请求 `Save` 覆盖（登出会话复活） | P3（静态推演） | `session/middleware.go:68-83,112-124`、`session/session.go:328-338`；`docs/session.md:209` 只说明最后写入覆盖 |
| N-04 | `redis.Client.Scan` 手写 cursor 在 Cluster 下可能丢失 go-redis 集群遍历状态，`cache.ClearPrefix` 可能漏删分片 | 待验证（P3） | `redis/client.go:250-292`；依赖 go-redis v9 `osscluster_scan.go` 行为；需真实集群/miniredis 集群验证 |
| N-05 | `AccessLog` 在 panic 请求下不记录；`Recovery` 未特判 `http.ErrAbortHandler` | P3（静态确认） | `web/middleware.go:55-100,115-149` |

## 6. 历史任务完成度与验收复核

- **虚假完成**：未发现。解析 `docs/archive/tasks-completed.md`、`docs/tasks.md`、`docs/*.md`、`docs/manual/*.md` 共 272 组唯一 `(package, -run)`、779 个正则分支；当前模块文档与手册 0 个缺失测试。归档中 7 个分支今天无匹配，均为 T84/T158 迁移/重命名造成的历史漂移（`examples/app/internal/application` 已删除、`TestConfigDrivenAssembly`→`TestModulesAssembly`、`TestLazyConnections` 迁到 `app/app_test.go:1423`、`TestOptionsRequiresPackage` 已在 T84 前存在），git 历史可证当时存在，不作虚假完成。
- **验收不充分**：
  - 最终门禁 `-race`/CGO 列表未覆盖新模块（P2-11，`docs/tasks.md:104-105`、`README.md:325-326`）。
  - T161 只修复 `examples/database/main.go` 主流程与 seeder 的首次运行内碰撞；`examples/database/seeders/user_seeder.go:19` 仍固定 `WithSeed(42)`，第二次运行仍冲突，后以 `docs/manual/database.md:186`“重复运行前删库”作为已知限制。归档 `:496` 的“修复重复 seed 缺陷”表述偏宽；同一问题延续到模板（P2-8）。
  - T24（`docs/archive/tasks-completed.md:102`）验收未注明 Redis Sentinel/Cluster 集成子测试在无 `TEST_*` 时跳过；T18（`:91`）未列 `TEST_MYSQL_DSN`/`TEST_POSTGRES_DSN` 跳过条件（其余多数任务已注明）。
  - `docs/config.md:215-217` 验收证据引用跨组件不存在的 `TestConfigDebug`（仅 `routing/engine_test.go:74` 存在）及笼统的“各组件测试”，不够可复验。
- **文档滞后（非任务虚假）**：`docs/manual.md:116` 仍写已修复的 examples/database 失败；`docs/tasks.md:123,85`；`docs/README.md:23` cache 描述缺 database 驱动；根 `README.md:194`“28 个可运行示例”与 `docs/manual.md:4,14` 的“27 个可运行”矛盾（实际 27 个目录含 `package main`）；`docs/make.md`/`docs/console.md` 若干行；`AGENTS.md`。
- **无虚假跳过**：全仓 `t.Skip` 均来自 `TEST_*` 外部服务、SQLite 不支持 alter、git/时区不可用等预期条件；并发/持久化关键路径有真实并发测试与 `-race` 验收（`auth/refresh_database_test.go`、`cache/database_test.go`、`cache/file_test.go`、`queue/database_test.go`、`session/store_test.go`、`websocket/hub_test.go`、`policy/policy_test.go` 等）。

## 7. 最终判定

- **可作为生产框架使用，但“默认生产安全”仍不成立。** P0 为 0；剩余 P1 共 4 项，均有可复现证据：默认 HTTP 防护（慢请求体/无请求体上限）、schedule Exec 超时失效、queue worker 取消中止在途作业、WebSocket 停机不等 handler。修复这 4 项后，可认为达到“默认生产可用”。
- P2 中优先处理：P2-1/P2-2（routing 中间件与 `r.Run()`）、P2-4（httpclient URL 泄漏）、P2-5（session ID 日志）、P2-6（Redis Lua LIMIT）、P2-7（配置校验口径）、P2-8（seeder 幂等）、P2-9（AGENTS.md）、P2-11（门禁列表）。
- 其余 P3 与文档问题可随版本推进；`docs/reviews/` 历史快照保持只读，后续修复按仓库流程先修订设计文档与任务表再实现。
