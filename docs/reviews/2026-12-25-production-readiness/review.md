# 生产就绪度全面审查：配置、并发与生命周期、安全、性能、CLI/Scaffold 与文档

> 补注（2026-12-25）：本报告已做独立复核；H-02、H-04 复核为已文档化的设计取舍，H-03 降为 P2，H-01 范围收窄，并新增 N-01～N-05。正式复核清单与更正见 [`reviews/2026-12-25-production-readiness-recheck/review.md`](../2026-12-25-production-readiness-recheck/review.md)。

> 状态：已确认｜日期：2026-12-25
> 审查对象：全仓工作区（v1.28.0；35+ 包、356 个 Go 文件、32 份设计文档、28 个示例、`cmd/gsf` 与 `scaffold`）
> 基线：`CHANGELOG.md` 1.28.0；`docs/README.md`（阶段 0–35，T01–T172 已归档）
> 审查方式：6 个并行只读切片（并发与生命周期、配置与运行期、安全、性能与可靠性、CLI 与 Scaffold、文档一致性）+ 主审对核心装配与全部高严重度发现的源码复核；实测命令见 §2
> 结论：**没有阻塞级（不可生产）缺陷；可以作为生产框架使用，但“默认即生产安全”不成立**。核心架构、并发协议、错误与资源回滚扎实，认证/加密/CSRF 实现可信；但存在 4 项高严重度缺口，集中在默认 HTTP 防护、内存缓存无界增长、Redis Lua 批量回收与脚手架默认调试开关，需要在默认装配/脚手架/文档侧收紧，或由业务逐项补齐。本快照只读，不修改代码；问题修复按仓库流程先改设计文档与任务表再实现。

## 1. 总评

| 维度 | 判定 | 说明 |
|---|---|---|
| 生产可用性 | 基本可用，需加固 | 单二进制装配、优雅停机骨架、队列租约/DLQ、调度锁、迁移均实现完整；默认 HTTP 无读超时/无请求体上限、无健康检查/指标、内存缓存无驱逐（H-01/H-02/M-16） |
| 安全性 | 实现扎实，默认面有缺口 | JWT 固定 HS256 + `WithValidMethods`、refresh token 哈希与一次性原子消费、CSRF 常量时间比较、Cookie AES-GCM/HMAC 轮换、路径与模板转义、CSPRNG 使用正确；缺口在脚手架默认 `APP_DEBUG=true`、DB 默认明文（PG `sslmode=disable`、MySQL 无 TLS）、Cookie `Secure=false` 默认、`httpclient` 响应体无上限与非法 URL 泄漏原文（H-04/M-14/M-15/L-10） |
| 性能与可靠性 | 整体可控，存在无界增长点 | 未发现死锁或 goroutine 泄漏；无界点为 memory store 过期条目不回收、Redis Reserve 回收过期租约 Lua 无 LIMIT、`cache.DatabaseStore` 乐观重试无上限、SQLite 默认无 WAL 且池 25（H-02/H-03/M-11/M-12/M-13） |
| 配置加载/优先级/校验 | 加载语义正确，校验阶段与文档不符 | 真实 env 优先、多文件后者覆盖、显式空值、Group 共享与错误去重、错误不含值、显式 Modules 不读残留键、APP_DEBUG 唯一调试开关、时区一致，均已验证；语义错误多在 `env.Err()` 之后由 `New/Open` 返回，`*_TIMEOUT=0s` 被静默替换、空列表项语义不一致（M-07/M-08/M-09） |
| 组件依赖关系 | 清晰且显式 | Cache/Queue 驱动 → Redis/Database 依赖校验、Seeders → Database、Jobs/QueueEvents → Queue 均显式报错；装配顺序 Database→Redis→Cache→Queue→Filesystem→WebSocket 正确；关闭顺序在 WebSocket 在途 handler 与自定义包资源上存在缺口（M-02） |
| 并发与生命周期 | 总体良好 | `-race` 测试全绿；驱动注册表、Hub、队列心跳、调度锁续租、失败回滚、结算 `WithoutCancel` 均正确；问题为停机等待语义与并发 `Close`（M-01/M-02/M-04） |
| CLI 与 Scaffold | 主链路完整可运行 | `gsf new`（完整版 21 文件 / `--mini` 5 文件）均可构建运行；`gsf make` 11 种类型与子包可编译、迁移自注册；`gsf build` 多目标与 ldflags 正常；缺陷为并发生成覆盖、symlink 子目录定位、模板 seeder 非幂等（M-17/M-18/L-06/L-07） |
| 文档与需求 | 索引与状态完整，局部过时 | `docs/README.md` 与全部相对链接可达、32 份设计文档均为 `已实现`、28 个手册页覆盖矩阵一致；`AGENTS.md` 严重滞后且记录了已被拒绝的配置前缀装配；若干旧规则/字段描述残留（M-19/L-01~L-05） |

## 2. 验证基线

主审实际运行（均在最终代码状态下）：

| 命令 | 结果 |
|---|---|
| `go test -count=1 ./...` | 退出 0，全部有测试包通过（含 `scaffold` 15.99s、`examples/app`、`examples/view`） |
| `go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth` | 退出 0，全部通过 |
| `go vet ./...` | 退出 0，无输出（并发切片与性能切片各自执行） |
| `go test -race -count=1` 对 `app event websocket database web filesystem notification session console console/commands cmd/gsf scaffold` 等 | 全部通过（并发切片执行；单包 1.4s–11s） |
| `go build ./examples/...`、`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` | 均通过（CLI 切片执行） |
| `go test ./examples/...` | 通过（`examples/app` 10.10s、`examples/app/internal/routes`、`examples/view`） |
| `gsf new` 完整版与 `--mini`（默认 tidy 与 `--no-tidy`） | 生成 21/5 文件，`go build ./...`、`go test ./...` 通过；完整版 `db:migrate`/`db:seed`/`user:count`/`queue:work --once`/`route:list`/`schedule:run`、登录与 refresh token 落库均成功 |
| `gsf make` 全部 11 种 kind（含子包、迁移自注册、互斥 flag、已存在目标拒绝） | 成功；生成项目 `go build ./...` 与 `go vet ./...` 通过 |
| `gsf build` 宿主/交叉/多目标/版本注入 | 产物名、`.exe`、`--version` 注入与错误退出码符合文档 |
| 临时探针（均在 `/tmp`，已删除） | HTTP 超时 `0s` 静默覆盖；`DB_CONNECTIONS=`/`FILESYSTEM_DISKS=` 报错而 `REDIS_CONNECTIONS=` 回退；`APP_DEBUG=maybe` 掩盖 `LOG_LEVEL=verbose`；`schedule` Exec 200ms 超时实测 3s；SQLite 并发写延迟尖刺 1.15s、事务下 5.05s `SQLITE_BUSY`；`url.Parse` 畸形 URL 错误含 `token=secret`；`scaffold.Generate` 12 协程并发 5 轮每轮 4–6 个成功 |

未覆盖/限制：未连接真实 MySQL/PostgreSQL/Redis Sentinel/Cluster/S3；外部集成测试按 `TEST_*` 未设置跳过；未做 HTTP 压测与基准量化；未联网做依赖 CVE 扫描（`govulncheck`）；`examples/app` 真实子进程优雅停机测试仅阅读确认未运行。所有临时产物已清理，工作区保持干净。

## 3. 高严重度问题（P1，4 项）

| 编号 | 问题 | 定位 | 证据与影响 | 建议 |
|---|---|---|---|---|
| H-01 | HTTP 服务器无 `ReadTimeout`/`WriteTimeout`/`MaxHeaderBytes`，默认装配与脚手架无全局请求体上限 | `web/server.go:27-33,90-96`；`app/app.go:368-373`；`scaffold/_template/app/internal/routes/routes.go`、`internal/handler/user.go:54`；`docs/web.md:288-291` | `http.Server` 只设 `ReadHeaderTimeout`（10s）与 `IdleTimeout`（2m）；请求头之后请求体读取无时间上限（slow-body DoS），`ShouldBindJSON` 全量读入且默认中间件链只有 `RequestID/AccessLog/CORS/Locale`，`web.BodyLimit` 需业务逐路由挂载；`MaxHeaderBytes` 不可配。`docs/web.md:291` 还声称 `ServerConfig` 可设 `WriteTimeout`，但结构体无此字段（静态核对） | 增加 `HTTP_READ_TIMEOUT`/`HTTP_WRITE_TIMEOUT`/`HTTP_MAX_HEADER_BYTES`（0 表示关闭）并传入 `http.Server`；在 `app` 根链默认挂全景可配置 `HTTP_BODY_LIMIT`，或至少在脚手架 JSON 路由挂 `web.BodyLimit`；同步修正 `docs/web.md` |
| H-02 | `cache.MemoryStore`（默认 memory 驱动）无过期驱逐与容量上限；`session.MemoryStore`、`auth` 内存 refresh store 同构 | `cache/memory.go:37-59`（仅访问同 key 时删除过期项）；`session/store.go:317-355`；`auth/refresh.go:357-400` | 无 Ticker、无 LRU、无容量上限。真实路径：`captcha/behavior.go:215` 每个挑战写入唯一 key（默认 TTL 120s），未提交的挑战永不回收；默认 `CACHE_DRIVER=memory`，内存随未访问 TTL key 单调增长直至 OOM。`session`/`auth` 内存 store 的过期条目同理（静态推断，代码路径确定） | 增加写入触发或周期 sweep 的过期清理与可选容量上限；内存驱动在文档/启动校验上标注“单进程/开发或小流量”，生产引导使用 Redis/DB；三类内存 store 统一策略 |
| H-03 | Queue Redis Reserve 回收过期租约的 Lua 无 `LIMIT` | `queue/redis.go:55-60`（对比 delayed 分支 `:49` 有 `LIMIT 0 100`） | worker 被 SIGKILL/OOM 批量失联后，租约集中到期时单次 `Reserve` 在 Lua 内对全部过期 id 执行 `ZREM+RPUSH`；Redis 单线程执行，万级积压即数万次调用，阻塞共享同一实例的 cache/session/schedule 锁 | 与 delayed 对齐加 `LIMIT 0 100`，由后续 Reserve 分批吸收；补“批量过期租约”测试 |
| H-04 | 脚手架与示例 `.env.example` 默认 `APP_DEBUG=true`，且 `gsf new` 提示 `cp .env.example .env` | `scaffold/_template/app/.env.example:4-5`、`scaffold/_template/mini/.env.example:2-3`、`examples/app/.env.example:4-5`、`cmd/gsf/new.go`（next 提示） | `web/error.go:109-111` 在 debug 下把 `err.Error()` 回显给客户端，gorm logger 展开 SQL 参数；新生成项目按官方提示启动即处于调试模式，沿用上线会泄漏内部错误/SQL/路径，与 `APP_DEBUG` 默认 `false` 的生产安全口径不一致 | 模板改为 `APP_ENV=local` + `APP_DEBUG=false`（或注释掉），文档明确上线前检查；同步 `examples/app` 与 `scaffold` 模板测试 |

## 4. 中严重度问题（P2，19 项）

### 4.1 并发、停机与生命周期

| 编号 | 问题 | 定位 | 证据与影响 | 建议 |
|---|---|---|---|---|
| M-01 | `queue:work` 收到取消信号会立即取消在途作业，与“处理完当前任务退出”文档矛盾 | `queue/worker.go:135-145,303,495-496`；`docs/app.md:460`、`docs/queue.md:135` | `Worker.Run(ctx)` 把 ctx 原样传入 `runAttempt`；handler 返回 `context.Canceled` 后按失败处理：消耗 attempt、触发 failure/retry 事件，满额则进 DLQ。与 `web.Server` 等待在途请求的语义不一致；现有 `TestWorkerCancellation` 已固定该行为 | 二选一并写进文档：在途 job 用 `context.WithoutCancel(ctx)` + 自身 timeout 跑完；或明确“取消即中止并消耗 attempt” |
| M-02 | WebSocket 停机不等待在途 handler；且 hub 关闭晚于自定义包/Configure 资源关闭 | `websocket/hub.go:90-110,233-254`；`app/app.go:318-333,463-476` | `Hub.Close` 只等 `conn.Close`，不等 `runHandler` 返回；升级后 hijack 的连接不受 `http.Server.Shutdown` 管理，`Serve` 返回后 `app.Close` 关 Filesystem/Redis/DB，仍在执行业务 handler 的 goroutine 会遇 `database is closed`。closers 逆序执行时 Packages/Configure 登记的资源先于 hub 关闭，进一步放大该问题（静态推导） | Hub 用 WaitGroup 跟踪 handler，`Close` 等待其退出（可设上限并记日志）；调整 closer 登记顺序或 `App.Close` 显式先关 hub 再关包资源 |
| M-03 | `schedule` Exec 未设 `WaitDelay`/进程组，超时或 SIGTERM 会被孙进程拖住；`CombinedOutput` 无上限缓冲 | `schedule/run.go:218-233`；`docs/schedule.md:359,379` | `exec.CommandContext` 只杀直接子进程，管道被孙进程继承时 `CombinedOutput` 等到全部关闭才返回（临时程序实测 200ms 超时实际 3s）；`Schedule.RunAt` 的 `WaitGroup` 与锁释放被拖住，`schedule:work` 无法及时退出；成功路径也全量读入内存仅在失败时截断 4KB | 设置 `cmd.WaitDelay`，支持平台用进程组 kill；输出改流式/带上限写入 |
| M-04 | `App.Close` 不是并发安全的，“幂等”只在顺序调用成立 | `app/app.go:456-466` | `OnClose` append 与 `Close` 读后置空无锁；并发调用产生数据竞争，且可能各自拿到同一列表并发执行两次用户 closer。现有 `TestClose` 只覆盖顺序两次调用 | 加 `sync.Mutex` 或 `sync.Once`：持锁快照并置空，锁外执行并缓存错误聚合 |

### 4.2 配置与运行期

| 编号 | 问题 | 定位 | 证据与影响 | 建议 |
|---|---|---|---|---|
| M-05 | auth 中间件把所有错误（含 Provider 的 DB 故障）统一吞成 40100 且不记录原因 | `auth/jwt.go:283-292`（`Authenticate` → `Parse` → `Provider.Find` 包装错误 `:245-251`） | DB 抖动/连接池耗尽时所有有效 token 请求返回“未登录或登录已过期”，既无 error 日志也非 500；客户端清 token/反复刷新放大 DB 压力，监控无法区分真实 401 与基础设施故障；与 `session.Middleware` 对 Store 错误记 error 不一致 | 按 `errors.Is` 区分预期 token 失败与内部错误：预期失败保持 40100；内部错误记录原因（不含 token）并返回 50000/503 |
| M-06 | 原生 gin 逃生口绕过 routing 根中间件；提升的 `r.Run()` 不触发 `Build` | `routing/engine.go:96,109-111,510-535,658-671`；`docs/routing.md:25,157,285` | 根 `Use`/`UseNamed` 只记录在 routing 组链，`Build` 才生成链；`r.Static`/`r.Engine.GET` 等直接注册 gin，完全不执行根中间件（认证/审计可绕过）；`r.Run()` 走 gin `http.ListenAndServe(engine)`，绕过 `routing.Engine.ServeHTTP` 的惰性 Build，routing 路由全部 404（fail-closed）。文档只说“不进入名称/约束体系”，未警示中间件与 Build 后果（静态推断） | 覆写 `Run/Static/StaticFS/StaticFile/RunTLS` 使 `r.Run()` 先 `Build()`；根中间件安装到 gin 全局链或明确返回错误；文档标注逃生口不执行根中间件 |
| M-07 | 配置语义校验在统一 `env.Err()` 之后的两阶段行为与文档承诺矛盾 | `docs/configuration.md:12`、`docs/app.md:450`、`docs/queue.md:599`；`app/app.go:176-184,259-275,364-367`；`logging/logging.go:41-60`、`schedule/config.go:70-77`、`queue/queue.go:155-182`、`database/open.go:225-265`、`redis/manager.go:301-315`、`web/cors.go:49-58,95-120` | 临时探针：`APP_DEBUG=maybe` + `LOG_LEVEL=verbose` 只报 `APP_DEBUG`；`CORS_MAX_AGE=-1h`、queue/schedule/database/redis 语义错误不进 `env.Err()`，错误文本可不含键名；CORS 错误在 DB/Redis/文件系统/扩展 Init 之后才暴露（虽有回滚，但已有文件等副作用）。启动仍会失败，但违反“一次检查、一次列全”承诺 | 推荐把枚举/范围/跨字段校验前移到 `ConfigFromEnv` 用 `env.AddError`（与 session/captcha/websocket/apidoc 一致）；若保留两阶段则改文档明确“解析进 env.Err，语义由组件 Open 报第一个失败” |
| M-08 | HTTP `*_TIMEOUT=0s` 被接受但静默替换为默认值 | `web/server.go:49-61,77-85` | `nonNegativeDuration` 接受 0；`NewServer` 把 0 当“未配置”改回 10s/2m/10s。显式想关闭空闲超时或设 0 立即关闭的运维配置无报错地失效（临时探针已验证） | 统一口径：在 `ConfigFromEnv` 把 `<= 0` 判非法并记键名错误，或区分“未配置”与显式 0，让 `NewServer` 不覆盖显式 0 |
| M-09 | `DB_CONNECTIONS=` / `FILESYSTEM_DISKS=` 空项/尾随逗号保留空名并在 Open 失败；Redis 丢弃空项 | `database/config.go:68-80`、`filesystem/config.go:48-57`、`redis/config.go:78-84`；`docs/configuration.md:17,275,476` | 临时探针：`DB_CONNECTIONS=`/`default,` → `openErr: connection name must not be empty`（env.Err 为 nil、错误不含键名）；`FILESYSTEM_DISKS=` 同理；`REDIS_CONNECTIONS=` 回退单 `default` 成功。`configuration.md` 称 list 自动去空项、空=单实例；`database.md`/`filesystem.md` 又写明空名由 Open 拒绝，三方不一致 | 统一为丢弃空项并在过滤后为空时回退单实例默认（与 env.List 和 Redis 一致），或统一文档声明空名非法并由配置阶段报带键名错误 |
| M-10 | `cache.Remember` 的 singleflight 使用 leader ctx，取消/超时传染全部等待者 | `cache/cache.go:305-360`（`Do` 无 ctx，`loader(ctx)` 用首个调用方 ctx） | leader 客户端断开或路由超时会让同一 key 的所有等待者收到 `context.Canceled/DeadlineExceeded`；等待者也无法按自身 ctx 提前退出（静态推断） | loader 使用 `context.WithoutCancel(ctx)` + 内部超时执行；等待路径用 `DoChan` + `select` 尊重各自 ctx |
| M-11 | `cache.DatabaseStore` 的 `Increment`/`Pull` 乐观重试无上限无退避；`ClearPrefix` 全量载入 hash | `cache/database.go:292-321,374-447,466-509` | 热点 key 持续并发写时每轮消耗 SELECT+UPDATE，`ctx` 无 deadline 即无限自旋占用连接池；`ClearPrefix` 先收集全部匹配 hash 再分批删，百万级前缀占用百 MB 级内存；过期行无批量清理 | 设最大重试次数 + 小随机退避，超限返回冲突错误；ClearPrefix 分批查询删除；提供/调度过期清理 |
| M-12 | SQLite 文件库默认无 WAL pragma、连接池 25，实测高并发写延迟尖刺与 `SQLITE_BUSY` | `database/open.go:307-308,422-430`；`database/config.go:22-24`；脚手架默认 SQLite | 临时实验（`replace` 引入仓库 `database.Open`）：`busy_timeout=5000`、`journal_mode=delete`；20 协程×100 INSERT 慢 SQL 最高 1.146s；显式事务持写锁时另一连接 INSERT 等 5.051s 后 `database is locked (5)`。默认脚手架同时启用 DB 队列/session/cache database 驱动会并发写同一文件 | 文件型 SQLite 自动追加默认 pragma（`busy_timeout` + `journal_mode(WAL)`，兼容已有 query/`file:` URI）；提供更保守默认池或在启动/文档中提示生产限制 |
| M-13 | Queue database 驱动 Reserve 查询缺少复合索引；`RowsAffected=0` 冲突循环无退避 | `queue/schema.go:34-39`、`queue/database.go:161-213` | `queue`/`available_at`/`reserved_until` 仅单列索引，`created_at` 无索引；查询按 `queue = ? AND available_at <= ? AND (reserved_until IS NULL OR reserved_until <= ?) ORDER BY created_at, id`，MySQL/PG 只能选单列索引后过滤排序；多 worker 争抢头部行时立即重试 SELECT+UPDATE，放大 DB 负载 | 增加 `(queue, available_at, created_at)` 等复合索引；冲突重试加短暂退避/上限 |

### 4.3 安全与外部调用

| 编号 | 问题 | 定位 | 证据与影响 | 建议 |
|---|---|---|---|---|
| M-14 | `httpclient` 用 `io.ReadAll` 无上限读取响应体 | `httpclient/client.go:249-250` | 2xx 与非 2xx（错误摘要仅事后再截断 512B）均全量读入；10s 超时只限时间不限字节，上游异常/恶意大响应或重试可打爆内存；文档已声明“不做上限”但仍是外部调用入口的生产风险 | 增加 `WithMaxResponseBytes`（默认 4–16MiB），`io.LimitReader` 超限返回专用错误；保留 `HTTPClient()` 流式逃生口 |
| M-15 | 数据库默认明文传输：Postgres 默认 `sslmode=disable`，MySQL 无 TLS 配置入口 | `database/config.go:20,143`；`database/open.go:295-305,314-329`；`ConnectionConfig` 无 TLS 字段 | `defaultSSLMode = "disable"` 直接拼入 DSN；MySQL 连接配置无 `TLSConfig` 映射（全仓 `TLS` 检索仅见 sslmode），用户无法通过 env 开启 MySQL TLS。跨主机/云 DB 下密码哈希、refresh token 哈希、session 等明文过网 | MySQL 增加 TLS 配置映射到 `gomysql.Config.TLSConfig`；Postgres 生产默认 `require` 或在启动/文档给出告警与强制指引 |
| M-16 | 可观测性生产缺口：无内置健康检查/就绪探针/指标；业务错误统一 HTTP 200 使 `AccessLog` 无法反映失败率；缺部署运维手册 | 全仓无 `healthz/metrics/pprof` 实现；`web/context.go`、`web/middleware.go:114-140`；`docs/manual/` 无部署运维页 | `app` 未注册 `/healthz`、`/readyz`（DB/Redis Ping），K8s/LB 无法探活；无 QPS/延迟/错误率与队列/调度/连接池指标；`AccessLog` 的 `status` 对业务错误恒为 200，只能靠另一条 `request failed` 日志人工关联；按手册上线缺部署拓扑、迁移发布、探针与监控章节 | 提供可选健康检查/指标模块或默认路由模板；AccessLog 增加业务 `code`/失败标记字段；`docs/manual/` 新增部署与运维页（保持配置事实单源，链接模块文档） |

### 4.4 CLI、Scaffold 与仓库规则

| 编号 | 问题 | 定位 | 证据与影响 | 建议 |
|---|---|---|---|---|
| M-17 | `scaffold.Generate` 并发写同一目录会互相覆盖 | `scaffold/scaffold.go:106-115,137-156` | 先 `ensureEmptyDir` 再 `os.WriteFile`（非 `O_EXCL`），TOCTOU 窗口；临时程序 12 协程并发 5 轮每轮 4–6 个成功并返回 nil，违反“不覆盖已有内容”契约（`docs/scaffold.md` FR-03）。对比 `gsf make` 已用 `O_EXCL` 安全 | 用 `O_CREATE` + `O_EXCL` 写文件，或先原子占位锁目录，冲突时清理本次创建并报错 |
| M-18 | 完整版模板 `UserSeeder` 非幂等，第二次 `db:seed` 触发唯一约束错误 | `scaffold/_template/app/seeders/user_seeder.go:38`（与 `examples/app/seeders/user_seeder.go` 字节同步） | 演示账号有存在性检查，但 `NewUserFactory().WithSeed(42).CreateMany(ctx, db, 10)` 无检查且固定种子；生成项目首次 `db:seed` 成功、再次 `db:seed users` 报 `UNIQUE constraint failed: users.email (2067)` 退出 1（已实测），与 `docs/database.md:445`“seeder 应自己保证幂等”不一致 | 批量创建前按邮箱/数量跳过或 `FirstOrCreate`，或使用随机/时间戳邮箱；两处同步修改 |
| M-19 | `AGENTS.md` 严重滞后，仍描述已废弃的“配置前缀自动装配”与旧规模/版本 | `AGENTS.md:9-10,15,17-18,23,29-30,57,79` | 写明 `any DB_* enables Database ... Cache/Filesystem always assembled`（已被阶段 32 `Options.Modules` 取代，与 `app/app.go`/`app/modules.go` 相反）；写“20 module design documents / T01–T102 / 1.13.0”，实际 32 份 / T01–T172 / 1.28.0；包与前缀清单缺 policy/cookie/session/csrf/captcha/event/notification/view/websocket/httpclient/apidoc；按 `:17` 开发会重新引入被拒绝设计 | 按当前显式模块装配重写 `:15/:17`，同步模块数、任务范围、版本、包/目录/前缀与 `-race` 门禁列表 |

## 5. 低严重度问题（P3，12 项）

| 编号 | 问题 | 定位 | 证据与建议 |
|---|---|---|---|
| L-01 | 最终验收门禁未覆盖新模块 `-race` 与文档/CHANGELOG 检查 | `docs/tasks.md:103-111`、`README.md:319-330` | `-race` 行只有 `logging i18n redis cache queue schedule auth`，缺 `policy websocket notification view session event captcha httpclient` 等文档承诺的并发验收包；README 缺 `test -s CHANGELOG.md`、草稿与链接检查命令。补齐三处门禁口径 |
| L-02 | `configuration.md` 示例注释仍称 WebSocket “不进入 app 装配” | `docs/configuration.md:150` | 与同文档 `:4/:426` 及 `app/app.go:151-153` 的 `Modules.WebSocket` 装配矛盾。改为“`Options.Modules.WebSocket` 非 nil 时由 app 装配” |
| L-03 | `tasks.md` 残留旧激活规则与过期描述 | `docs/tasks.md:123,85` | `:123` 写“任意 `API_DOCS_*` 配置即启用”和不存在的 `Options.APIDoc`（现为 `Options.Modules.APIDoc`）；`:85` 称 README 未列 websocket 已过期。更新或标注“已由阶段 32 取代” |
| L-04 | `web.md`/`queue.md`/`configuration.md` 细节与实现不符 | `docs/web.md:291`、`docs/queue.md:172`、`docs/configuration.md:338` | `web.md` 称可由 `ServerConfig` 设 `WriteTimeout`（字段不存在）；表名规则漏写首字符须字母/下划线（代码 `^[A-Za-z_][A-Za-z0-9_]*$`，`queue.md:482` 正确） |
| L-05 | 其他文档滞后 | `docs/make.md:26,217,234,261`、`docs/console.md:281,338`、`docs/manual.md:40,116` | `make.md` 的 `gsf new` 缺 `--mini`、完整版 next 提示含 `cp .env.example .env`；`console.md:281` 称 Table 按字节而实现按 rune、`:338` 的 130 退出码实际只由命令返回 error 触发（实测 serve/queue:work/schedule:work SIGTERM 均退出 0）；`manual.md:116` 仍写已由 T161 修复的 examples/database 失败 |
| L-06 | console 内置命令忽略多余位置参数；`gsf help <unknown>` 退出 0 | `console/commands/{queue,db,route,schedule}.go`；`cmd/gsf/main.go:27-37` | 实测 `queue:work --once extra`、`db:migrate extra`、`route:list extra`、`schedule:run extra` 均退出 0 并照常执行（仅 `db:seed` 拒绝多参）；`gsf help nope` 打印未知主题但退出 0，与用法错误契约不符。统一加 `cmd.NArg()` 校验并覆写 help 命令返回用法错误 |
| L-07 | 符号链接子目录下 `gsf make`/`gsf build` 找不到 `go.mod` | `cmd/gsf/project.go:10-26` | `filepath.Abs` 后沿逻辑路径向上查找，未 `EvalSymlinks`；实测 `cd` 到指向项目子目录的符号链接时两命令均报“找不到 go.mod” |
| L-08 | 热路径与日志放大 | `routing/engine.go:658-671,510-535`；`web/middleware.go:203-216`；`i18n/i18n.go:61-79`；`websocket/conn.go:169-181`、`hub.go:190-207`；`apidoc/mount.go:280-304` | `ServeHTTP` 每请求调 `Build()` 取全局互斥锁（失败时每请求刷 error 日志）；`web.Locale` 每请求重建并排序 locales（空 Accept-Language 也触发）；`BroadcastMessage` 每连接复制 payload；`apidoc` 生成失败每请求记 error。均为静态推断，建议缓存/快路径与限频 |
| L-09 | `cache.FileStore` 进程内互斥等待不可被 ctx 取消 | `cache/file.go:134-150` | 先 `s.mu.Lock()` 再 `TryLockContext`；持锁排队时带短 deadline 的调用无法按 ctx 返回，与 `docs/cache.md:309`“锁等待跟随 ctx”不符。改为带缓冲 channel 信号量 select `ctx.Done()` |
| L-10 | 安全默认与文档边界 | `cookie/config.go:31-38`；`logging/writer.go:67-75`；`apidoc/mount.go:16-78`、`apidoc/config.go:21`；`httpclient/client.go:371-378`；`auth/provider.go:70-86`、`docs/auth.md:349,361` | Cookie `Secure=false` 默认且不随 `APP_ENV=production` 强制/告警；日志 0644/目录 0755；apidoc 端点无内置认证且默认 UI 引第三方 CDN 无 SRI/CSP；`httpclient` 非法 URL 的 `*url.Error` 含原始 URL（实测 `parse "http://[::1]bad?token=secret"` 输出含 token）；auth 文档称“禁用用户旧 token 立即失效”，但默认 `GORMProvider.Find` 只按主键查存在，不做状态过滤 |
| L-11 | 边缘可靠性 | `queue/queue.go` `RetryDeadLetters`；`queue/worker.go:150`；`session/middleware.go:108`；`notification/inbox.go:324-343` | `RetryDeadLetters` 在 Push 成功 Delete 失败时重试会再次入队（依赖业务幂等）；worker Reserve 持续失败每 worker 每秒一条 Warn 无限频；`session.Middleware` 在 `c.Next()` 后 persist，下游 panic 时 Cookie 与存储可能不一致；`notification` 收件箱无保留期/按收件人清理，表无限增长。文档或实现补齐 |
| L-12 | 生成器/构建观察 | `scaffold/make_migration.go`；`cmd/gsf/build_version.go`；`scaffold/make_guide.go:45-65` | 不同子包的 `gsf make migration` 同日同名生成相同 ID（`20261225_create_roles`），编译通过但 `database.Migrate` 因重复 ID 失败；无自身 `.git` 的项目位于外层 git 仓库内时 `gsf build` 会注入外层仓库 tag；子包 handler/middleware 的 next 提示缺子包 import。建议生成期检查/文档提示 |

## 6. 已验证正常（值得保留的部分）

- **配置核心**：真实 env 优先、多 `.env` 后者覆盖、缺失文件忽略、显式空串语义、`Group` 共享且 key 完整、错误按 key+reason 去重且不含值、`APP_DEBUG` 唯一调试开关、`LOG_LEVEL` 独立、`PRC→Asia/Shanghai` 在 logging/database/schedule 一致、未启用模块残留键忽略（`config/app` 测试与探针均通过）。
- **显式依赖与装配**：Cache/Queue 驱动 → Redis/Database、Seeders → Database、Jobs/QueueEvents → Queue 均有明确错误；`Options.Packages` 顺序为读配置 → Configure → env.Err → 内置模块 → Init；`New` 任一步失败逆序关闭已登记资源。
- **并发原语**：驱动注册表 `RWMutex`、Hub/连接表加锁与广播锁外入队、队列租约/心跳 join、调度锁续租 `sync.Once` 停止、结算 `WithoutCancel`+30s 兜底、`RunAt` 等全部异步任务与钩子结束、`web.Server` 优雅关闭有界；`-race` 全绿，未发现 goroutine 泄漏或死锁。
- **安全实现**：JWT 固定 HS256 与手工 iss/guard/sub/exp 校验；refresh token 32 字节 CSPRNG、仅存 SHA-256、Redis GETDEL / SQLite/PG DELETE RETURNING / MySQL 事务内一次性消费；CSRF 签名双提交 + 常量时间比较；Cookie HMAC/AES-GCM 域分离与密钥轮换；captcha `Pull` 原子消费；filesystem 路径穿越防护；view 用 `html/template`；CORS 拒绝 `*`+credentials；`TrustedProxies` 默认 nil；`crypto/rand` 使用正确。
- **CLI/Scaffold 主链路**：`gsf new` 完整版/`--mini` 构建运行；11 种 `make` 生成器、子包、迁移自注册、已存在目标拒绝；`gsf build` 多目标、版本注入与错误退出码；`docs:generate`；`schedule:run` 短进程等待全部任务与钩子后返回（无 fire-and-forget）；`schedule:work` 对整分钟对齐。
- **测试与文档门禁**：`go test ./...`、race 门禁、`go vet ./...`、交叉编译、示例构建均通过；`docs/README.md` 与全部相对链接可达，32 份模块文档全部 `已实现`，28 个手册页覆盖矩阵与实际示例一致，reviews 快照全部挂索引。

## 7. 建议修复顺序（不改变结论：P1 完成后即可宣称“默认生产可用”）

1. **P1 默认防护**：H-01（HTTP 读/写超时、MaxHeaderBytes、默认 BodyLimit 或脚手架显式挂载）→ H-04（模板 `APP_DEBUG=false`）→ H-03（Redis Lua LIMIT）→ H-02（内存 store 过期回收/容量上限）。
2. **停机语义统一**：M-01（queue worker 在途 job）、M-02（WebSocket handler 等待与 closer 顺序）、M-04（并发 Close）、M-03（Exec WaitDelay/输出上限），并同步 `docs/app.md`/`docs/queue.md`/`docs/websocket.md`。
3. **配置口径收敛**：M-07（校验阶段与文档二选一）、M-08（0s 超时）、M-09（空列表项），同步 `configuration.md` 与各模块文档。
4. **资源上限与安全默认**：M-14（httpclient 响应上限）、M-15（DB TLS）、M-11/M-12/M-13（DB 重试/SQLite/索引）、L-10 中 Cookie Secure/日志权限/apidoc 暴露面。
5. **可观测性与手册**：M-16 健康检查/指标/业务码日志与部署运维手册。
6. **CLI/Scaffold 与文档**：M-17、M-18、M-05、M-06 与 L-01~L-12、M-19（`AGENTS.md`）。按仓库约定：设计文档先修订确认，再追加任务并等待确认后实现。

## 8. 审查边界与残余风险

- 未在真实 MySQL/PostgreSQL/Redis Cluster/Sentinel/S3 上运行集成测试（按 `TEST_*` 跳过）；方言差异、TLS、网络分区下行为未实测。
- SQLite 实验与 schedule Exec 超时、配置探针、并发生成、URL 泄漏均在 `/tmp` 用临时程序验证并已删除；其余中低发现以源码静态推断为主，个别标注了“静态推断”。
- 未做压测/基准量化性能数字；`routing` 每请求锁、`web.Locale` 每请求排序、`BroadcastMessage` 复制属于量级判断。
- 未做依赖 CVE 扫描（`govulncheck`）与前端/文档全量链接之外的外部链接检查。
- 修复建议只给出方向，未修改任何设计文档、任务表或代码；后续是否立项由仓库所有者在 `docs/tasks.md` 确认。
