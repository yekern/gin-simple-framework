# 分片实现任务计划

> 状态：已确认｜日期：2026-12-24
> 设计依据：[`docs/README.md`](README.md) 列出的模块设计文档（阶段 0–32 模块均为 `已实现`；T01–T158 全部完成）
> 已完成任务归档：[`archive/tasks-completed.md`](archive/tasks-completed.md)（T01–T158，阶段 0–32，只读）
> 审查记录：[`reviews/2026-12-22-tasks-review/review.md`](reviews/2026-12-22-tasks-review/review.md)
> websocket 规划审查：[`reviews/2026-12-24-websocket-plan/review.md`](reviews/2026-12-24-websocket-plan/review.md)
> captcha/apidoc 规划审查：[`reviews/2026-12-24-captcha-apidoc-plan/review.md`](reviews/2026-12-24-captcha-apidoc-plan/review.md)
> 当前阶段：阶段 34 轻量出站 HTTP 客户端（T166–T169，[`httpclient.md`](httpclient.md) 已确认，先执行）与阶段 33 用户开发者使用手册（T159–T165，[`manual.md`](manual.md) 已确认，含 httpclient 手册页，阶段 34 完成后开始）已立项；阶段 0–32 已全部完成并归档；新阶段按依赖顺序追加到本文 §3 / §4，阶段完成后整段迁入归档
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

已完成阶段：阶段 0–32（T01–T158），任务表与总览见 [`archive/tasks-completed.md`](archive/tasks-completed.md)。

待开始阶段（按执行顺序）：阶段 34 轻量出站 HTTP 客户端（T166–T169，先于阶段 33 执行），设计见 [`httpclient.md`](httpclient.md)；阶段 33 用户开发者使用手册（T159–T165，含 `docs/manual/httpclient.md`），设计见 [`manual.md`](manual.md)。

## 4. 任务清单

待开始阶段按顺序追加如下，列固定为：

```text
| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
```

阶段全部完成后，把该阶段的标题、说明与任务表整段迁入 [`archive/tasks-completed.md`](archive/tasks-completed.md)，§3 只保留一行完成记录。

### 阶段 34 轻量出站 HTTP 客户端（T166–T169，先于阶段 33 执行）

设计依据：[`httpclient.md`](httpclient.md)（已确认，2026-12-24；Q-01～Q-04 按默认决策确认）。编号排在阶段 33 之后（T166–T169），但按依赖关系先于阶段 33 执行（T159 依赖 T169）。独立可选包：不读 `.env`、不进入 `app` 装配、不新增第三方依赖、不修改 `logging`/`web`；`examples/httpclient` 无 `.env.example`，直接在示例目录 `go run .`。

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T166 | 核心客户端与 JSON 便捷方法：`client.go` 定义 `Option`/`WithLogger`（默认 `slog.Default()`）/`New`、`Client` 与 `Get`/`Post`/`Put`/`Patch`/`Delete`（请求 JSON 编码 + `Content-Type: application/json`、2xx 自动解码、空响应成功、`result=nil` 丢弃响应体、JSON 序列化/解码失败包装）、非 2xx `*Error`（`Method`/展示 URL/`StatusCode`/`Status`/`Body` 保留前 512 rune、截断追加 `...`）、展示 URL（去 userinfo/query/fragment，畸形返回 `<invalid-url>`）与 `*url.Error` URL 替换、debug 日志 `httpclient request`（method/展示 URL/status/duration/attempt/err，不记请求头/请求体/响应体） | `httpclient/client.go`、`httpclient/client_test.go` | 无 | `go test -count=1 -v ./httpclient -run '^(TestJSON|TestLogging)$'`；`go vet ./httpclient`；`test -z "$(gofmt -l httpclient)"` | 待开始 |
| T167 | `Request` 构建器（`request.go`）：`NewRequest(ctx, method, url)`、`Header`（Set 覆盖）、`Query`（追加并保留原 query）、`JSON`/`Body`（互斥，后调用生效；`Body` 不自动设置 `Content-Type`）、`Do(result)`；复用核心发送/解码/`*Error`/日志；非法/相对 URL 返回错误；`nil` Request 链式方法 no-op、`Do` 返回错误 | `httpclient/request.go`、`httpclient/client.go`、`httpclient/request_test.go` | T166 | `go test -count=1 -v ./httpclient -run '^TestRequest$'`；`go vet ./httpclient`；`test -z "$(gofmt -l httpclient)"` | 待开始 |
| T168 | 超时、重试与并发：`WithTimeout(d)` 与 `WithRetry(n)` 选项；`Timeout` 默认 10s、整次调用总超时覆盖全部重试、保留调用方更短 ctx deadline、`nil` ctx 按 `context.Background()`、`<=0` 保持默认；`WithRetry(n)>0` 时仅幂等 GET/HEAD/PUT/DELETE 对 408/429/5xx 与可重试传输错误重试（POST/PATCH 不重试），退避 `min(200ms*2^(n-1), 2s)`、ctx 取消停止、重试前关闭响应体，`GetBody` 可重放时重放（JSON 与 bytes/strings reader）、不可重放流式 `Body(io.Reader)` 只发送一次；`nil` Client/`nil` Request 语义（`NewRequest` 返回非 nil 空构建器、链式方法 no-op、`Do`/便捷方法返回错误、`HTTPClient()` 返回 nil、`CloseIdleConnections` 幂等）；`Client` 并发安全 | `httpclient/client.go`、`httpclient/request.go`、`httpclient/*_test.go` | T166、T167 | `go test -count=1 -v ./httpclient -run '^(TestTimeout|TestRetry)$'`；`go test -race -count=1 -v ./httpclient -run '^TestConcurrent$'`；`go vet ./httpclient`；`test -z "$(gofmt -l httpclient)"` | 待开始 |
| T169 | 示例与文档收尾：`examples/httpclient` 编译与运行；`docs/httpclient.md` 状态改 `已实现`、验收表头改「验收」、回填实际结果；`docs/configuration.md` 手动接入说明补充 httpclient 不读环境变量；`docs/README.md` 行改已实现；`CHANGELOG.md`（1.26.0）；`docs/tasks.md` 阶段 34 迁入 `docs/archive/tasks-completed.md` 并更新 §3/§7 | `examples/httpclient/main.go`、`docs/httpclient.md`、`docs/configuration.md`、`docs/README.md`、`CHANGELOG.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md` | T166–T168 | `go build -o /dev/null ./examples/httpclient`；`(cd examples/httpclient && go run .)` 输出含 `GET 成功`、`POST 成功`、`自定义请求成功`、`重试后成功`、`非 2xx 响应`、`示例完成`，日志含脱敏 URL（不含 `?token=`）且不出现 `top-secret`、无 `level=ERROR`；`go test -count=1 -v ./httpclient -run '^(TestJSON|TestRequest|TestRetry|TestTimeout|TestLogging)$'`；`go test -race -count=1 -v ./httpclient -run '^TestConcurrent$'`；`go vet ./httpclient ./examples/httpclient`；`test -z "$(gofmt -l httpclient examples/httpclient)"`；`! grep -l '^> 状态：草稿' docs/*.md`；§6 文档链接检查脚本 0 坏链 | 待开始 |

### 阶段 33 用户开发者使用手册（T159–T165）

设计依据：[`manual.md`](manual.md)（已确认，2026-12-24）与审查记录 [`reviews/2026-12-24-manual-plan/review.md`](reviews/2026-12-24-manual-plan/review.md)。按模块组逐页编写 `docs/manual/`，同步补齐示例缺口（Q2），每页按 `manual.md` §7 模板；示例运行与 `.env` 约定见 `manual.md` §7「运行约定」（在示例目录内 `cp .env.example .env` 后运行，用后删除；不能只以退出码 0 判定成功，必须断言预期输出且无 `level=ERROR`）。`docs/manual/README.md` 覆盖矩阵在各任务中增量补齐：只链接已创建页面，未写行先留纯文本，避免中间任务 `link_check` 失败。阶段 34（httpclient，T166–T169）先执行；本阶段覆盖 27 个示例与 31 份设计文档（`docs/manual/httpclient.md` 由 T160 编写，`examples/httpclient` 无 `.env.example` 直接运行）。

阶段 33 通用检查（任务行中的 `page_check` / `all_pages_check` / `coverage_check` / `redis_up` / `link_check` 先在本节定义后执行）：

```bash
page_check() {
  for f in "$@"; do
    for h in '## 能做什么' '## 运行前准备' '## 快速开始' '## 常见问题' '## 相关链接'; do
      rg -q "^$h" "$f" || { echo "missing heading $h in $f"; return 1; }
    done
    rg -q '^## 功能：' "$f" || { echo "missing feature section in $f"; return 1; }
    rg -q '^> 状态：已实现' "$f" || { echo "missing implemented status in $f"; return 1; }
    local found=0
    while IFS= read -r p; do
      p=${p%/}
      [ -e "$p" ] || { echo "missing example path $p in $f"; return 1; }
      found=1
    done < <(rg -o 'examples/[A-Za-z0-9_./-]+' "$f")
    [ "$found" -eq 1 ] || { echo "missing examples reference in $f"; return 1; }
  done
}
all_pages_check() {
  for f in docs/manual/*.md; do
    [ "$f" = docs/manual/README.md ] && continue
    page_check "$f" || return 1
  done
}
coverage_check() {
  for d in examples/*/; do
    n=$(basename "$d")
    rg -q "examples/$n/" docs/manual/README.md || { echo "matrix missing example $n"; return 1; }
  done
  for m in config logging i18n validation web routing apidoc httpclient database schema sql-dialect redis cache captcha queue schedule auth cookie session csrf view notification event websocket filesystem console app scaffold make build utils; do
    rg -q "$m\.md" docs/manual/README.md || { echo "matrix missing doc $m"; return 1; }
  done
}
redis_up() {
  command -v redis-cli >/dev/null 2>&1 && redis-cli -h 127.0.0.1 -p 6379 ping >/dev/null 2>&1
}
link_check() {
  python3 -c "import os,re,sys; bad=[(p,t) for r,_,fs in os.walk('docs') for f in fs if f.endswith('.md') for p in [os.path.join(r,f)] for s in [re.sub(r'\x60{3}.*?\x60{3}', '', open(p).read(), flags=re.S)] for s in [re.sub(r'\x60[^\x60\n]*\x60', '', s)] for t in re.findall(r'\]\(([^)#]+)', s) if not t.startswith(('http','mailto:')) and not os.path.exists(os.path.normpath(os.path.join(r,t)))]; print(bad); sys.exit(1 if bad else 0)"
}
```

| ID | 行为切片 | 主要文件 | 依赖 | 验收线（必须实际运行） | 状态 |
|---|---|---|---|---|---|
| T159 | 手册骨架与基础模块：`docs/manual/README.md`（分组导航 + 覆盖矩阵骨架 + 写作约定）、`getting-started.md`、`config.md`、`logging.md`、`i18n.md`、`validation.md`；根 `README.md` 与 `docs/README.md` 链接手册入口；对照设计文档补 `examples/{config,logging,i18n,validation}` 缺口；页面按模板写好并实际运行命令 | `docs/manual/README.md`、`docs/manual/getting-started.md`、`docs/manual/config.md`、`docs/manual/logging.md`、`docs/manual/i18n.md`、`docs/manual/validation.md`、`examples/config/**`、`examples/logging/**`、`examples/i18n/**`、`examples/validation/**`、`README.md`、`docs/README.md` | T169 | `go build ./examples/config ./examples/logging ./examples/i18n ./examples/validation`；按运行约定逐个执行并断言输出：`(cd examples/config && cp .env.example .env && go run .)` 含 `配置已加载` 且无 `level=ERROR`；`(cd examples/logging && cp .env.example .env && go run .)`、`(cd examples/i18n && cp .env.example .env && go run .)` 退出 0 且无 `level=ERROR`；`(cd examples/validation && cp .env.example .env && go run .)` 含 `valid: ok` 且无 `level=ERROR`；删除临时 `.env`；`page_check docs/manual/getting-started.md docs/manual/config.md docs/manual/logging.md docs/manual/i18n.md docs/manual/validation.md`；`link_check`；`rg -n 'manual/README\.md' docs/README.md README.md`；`go vet ./examples/config ./examples/logging ./examples/i18n ./examples/validation`；`test -z "$(gofmt -l examples)"` | 待开始 |
| T160 | HTTP 模块手册：`http.md`（web：封套/校验/中间件/CORS/资源路由/Without/Fallback）、`routing.md`（约束/命名路由/URL/Timeout/Match/原生路由）、`apidoc.md`（路由文档元数据/挂载/Scalar/`docs:generate`）、`httpclient.md`（构造选项/JSON 便捷方法/Request 构建器/幂等重试/非 2xx 错误，不读 `.env`）；补 `examples/{http,routing,apidoc}` 缺口并运行示例断言；`examples/httpclient` 无 `.env.example`，直接运行断言 | `docs/manual/http.md`、`docs/manual/routing.md`、`docs/manual/apidoc.md`、`docs/manual/httpclient.md`、`examples/http/**`、`examples/routing/**`、`examples/apidoc/**`、`examples/httpclient/**`、`docs/manual/README.md` | T159 | `go build ./examples/http ./examples/routing ./examples/apidoc ./examples/httpclient`；`(cd examples/httpclient && go run .)` 输出含 `GET 成功`、`POST 成功`、`自定义请求成功`、`重试后成功`、`非 2xx 响应`、`示例完成`，不出现 `top-secret` 且无 `level=ERROR`；服务示例按运行约定逐个在示例目录后台启动（`HTTP_PORT=18081` http、`18082` routing、`18083` apidoc），按页面 curl 断言（http：`POST /api/v1/users` 校验失败返回非 0 code 封套、`GET /api/v1/articles/1` 资源路由；routing：`GET /api/v1/users/abc` 返回 404、`GET /api/v1/ping`；apidoc：`GET /openapi.json` 含 `"openapi": "3.0.3"`、`GET /docs` 返回 200 HTML）后停进程并删除 `.env`；`page_check docs/manual/http.md docs/manual/routing.md docs/manual/apidoc.md docs/manual/httpclient.md`；`link_check`；`go vet ./examples/http ./examples/routing ./examples/apidoc ./examples/httpclient`；`test -z "$(gofmt -l examples)"` | 待开始 |
| T161 | 数据基础手册：`database.md`（连接/迁移/Schema/SQL 方言/Factory/Faker/Seeder/DB 命令）、`redis.md`（连接管理/客户端/锁/Lua）、`filesystem.md`（local/S3/多磁盘/驱动注册）；修复 `examples/database` 重复 seed 导致 `users.email` UNIQUE 冲突的运行缺陷（`main.go` 与 `UserSeeder` 都使用 `WithSeed(42)`）；补对应示例缺口；Redis/S3 外部依赖在页面标明并提供默认路径 | `docs/manual/database.md`、`docs/manual/redis.md`、`docs/manual/filesystem.md`、`examples/database/**`、`examples/redis/**`、`examples/filesystem/**`、`docs/manual/README.md` | T159 | `go build ./examples/database ./examples/redis ./examples/filesystem`；`(cd examples/database && cp .env.example .env && go run .)` 输出含 `用户总数` 与 `count=21` 且无 `level=ERROR`；`(cd examples/filesystem && cp .env.example .env && go run .)` 输出含 `全部文件` 且无 `level=ERROR`；删除临时 `.env`；`redis_up` 成功时运行 `(cd examples/redis && cp .env.example .env && go run .)` 且无 `level=ERROR`，否则任务报告标注 SKIP（原因：本机 `redis-cli -h 127.0.0.1 -p 6379 ping` 失败）；`page_check docs/manual/database.md docs/manual/redis.md docs/manual/filesystem.md`；`link_check`；`go vet ./examples/database ./examples/redis ./examples/filesystem`；`test -z "$(gofmt -l examples)"` | 待开始 |
| T162 | 缓存/队列/调度手册：`cache.md`（驱动/注册/Remember/原子操作/前缀清理）、`queue.md`（派发/Worker/重试/DLQ/事件/驱动）、`schedule.md`（Call/Job/Exec/同步异步/锁/命令）；`queue` 示例保持 Redis 驱动，页面给出 database 驱动接线指向 `examples/app`；对照文档审计缺口（cache 驱动矩阵、queue worker/DLQ、schedule 模式）并补示例或记录不适用理由 | `docs/manual/cache.md`、`docs/manual/queue.md`、`docs/manual/schedule.md`、`examples/cache/**`、`examples/queue/**`、`examples/schedule/**`、`docs/manual/README.md` | T159 | `go build ./examples/cache ./examples/queue ./examples/schedule`；`(cd examples/cache && cp .env.example .env && go run .)` 输出含 `缓存命中` 且无 `level=ERROR`；`(cd examples/schedule && cp .env.example .env && go run .)` 输出含 `schedule task succeeded` 且无 `level=ERROR`；删除临时 `.env`；`redis_up` 成功时 `(cd examples/queue && cp .env.example .env && go run .)` 输出含 `已派发`、后台启动 `go run . -worker` 断言日志含 `worker 启动` 后中断停止、除 `NOSCRIPT No matching script`（Lua 脚本缓存首次回退的已知日志）外无 `level=ERROR`，否则标注 SKIP；`page_check docs/manual/cache.md docs/manual/queue.md docs/manual/schedule.md`；`link_check`；`go vet ./examples/cache ./examples/queue ./examples/schedule`；`test -z "$(gofmt -l examples)"` | 待开始 |
| T163 | 安全模块手册：`auth.md`（JWT Guard/Provider/RefreshStore 三种实现/多 Guard）、`cookie.md`、`session.md`（Store/Flash/轮换）、`csrf.md`、`captcha.md`（image/behavior）；补对应示例缺口；外部依赖（auth 的 Redis RefreshStore）在页面标明 | `docs/manual/auth.md`、`docs/manual/cookie.md`、`docs/manual/session.md`、`docs/manual/csrf.md`、`docs/manual/captcha.md`、`examples/auth/**`、`examples/cookie/**`、`examples/session/**`、`examples/csrf/**`、`examples/captcha/**`、`docs/manual/README.md` | T159 | `go build ./examples/auth ./examples/cookie ./examples/session ./examples/csrf ./examples/captcha`；服务示例按运行约定逐个在示例目录后台启动（cookie 18084、csrf 18085、session 18086、captcha 18087），按页面 curl 断言（Cookie `GET /theme` 返回 `"code":0` 与 `theme`；CSRF `GET /form` 取 token 后 `POST /submit`；Session 登录后带 Cookie `GET /me`；Captcha `GET /api/captcha` 后 `POST /api/login` 一次性校验）后停进程并删除 `.env`；`redis_up` 成功时 `(cd examples/auth && cp .env.example .env && go run .)` 无 `level=ERROR`，否则标注 SKIP；`page_check docs/manual/auth.md docs/manual/cookie.md docs/manual/session.md docs/manual/csrf.md docs/manual/captcha.md`；`link_check`；`go vet ./examples/auth ./examples/cookie ./examples/session ./examples/csrf ./examples/captcha`；`test -z "$(gofmt -l examples)"` | 待开始 |
| T164 | 扩展模块手册：`websocket.md`（连接/心跳/慢客户端/房间广播）、`event.md`（精确/接口监听/ContinueOnError/队列监听）、`notification.md`（频道/收件箱/log）、`view.md`（视图名/布局 block/go:embed）；补对应示例缺口 | `docs/manual/websocket.md`、`docs/manual/event.md`、`docs/manual/notification.md`、`docs/manual/view.md`、`examples/websocket/**`、`examples/event/**`、`examples/notification/**`、`examples/view/**`、`docs/manual/README.md` | T159 | `go build ./examples/websocket ./examples/event ./examples/notification ./examples/view`；`(cd examples/event && go run .)`（无 `.env.example`）输出含 `监听器` 且无 `level=ERROR`；`(cd examples/notification && cp .env.example .env && go run .)` 输出含 `站内消息` 与 `unread=1` 且无 `level=ERROR`；`go test -count=1 -v ./examples/view -run '^TestTemplatesRender$'`；view（18088）/websocket（18089）按运行约定后台启动，curl 断言 `GET /` 返回 200 HTML、`GET /ws/echo` 带 WebSocket Upgrade 头返回 101 后停进程并删除 `.env`；`page_check docs/manual/websocket.md docs/manual/event.md docs/manual/notification.md docs/manual/view.md`；`link_check`；`go vet ./examples/websocket ./examples/event ./examples/notification ./examples/view`；`test -z "$(gofmt -l examples)"` | 待开始 |
| T165 | 工具与骨架手册 + 阶段收尾：`console.md`、`make.md`、`utils.md`、`app.md`（`Options`/`Modules`/单二进制角色/JWT 手动接入）；补 `examples/{console,make,utils,app}` 缺口；若改动 `examples/app` 则同步 `scaffold/_template/app` 与 `TestTemplate` 计数；`docs/manual/README.md` 覆盖矩阵补齐 27 个示例与 31 份设计文档映射；`docs/manual.md` 状态 `已实现`；`docs/README.md` 挂 `docs/manual/README.md`；根 `README.md` 完成链接；`CHANGELOG.md`（1.27.0）；任务表迁入归档 | `docs/manual/console.md`、`docs/manual/make.md`、`docs/manual/utils.md`、`docs/manual/app.md`、`docs/manual/README.md`、`docs/manual.md`、`examples/console/**`、`examples/make/**`、`examples/utils/**`、`examples/app/**`、`scaffold/_template/app/**`、`scaffold/scaffold_test.go`、`README.md`、`docs/README.md`、`docs/tasks.md`、`docs/archive/tasks-completed.md`、`CHANGELOG.md` | T159–T164 | `go build ./examples/...`；`(cd examples/utils && go run .)` 输出含 `utils 示例` 且无 `level=ERROR`；`(cd examples/console && cp .env.example .env && go run . list)` 输出含 `greet`；`(cd examples/console && cp .env.example .env && go run . greet Alice)` 输出含 `Hello, Alice!`；删除临时 `.env`；`go test -count=1 -v ./examples/app/... -run '^Test'`；若改动 `examples/app` 则 `go test -count=1 -v ./scaffold -run '^TestTemplate$'` 通过；`coverage_check`；`all_pages_check`；`link_check`；`! grep -l '^> 状态：草稿' docs/*.md`；`go vet ./examples/...`；`test -z "$(gofmt -l .)"` | 待开始 |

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

- 待开始：阶段 34 httpclient（T166–T169，先执行，设计 [`httpclient.md`](httpclient.md) 已确认）→ 阶段 33 用户开发者使用手册（T159–T165，设计 [`manual.md`](manual.md) 已确认，T159 依赖 T169）。
- 全部任务（T01–T158，阶段 0–32）已完成；任务表与历史进度记录在 [`archive/tasks-completed.md`](archive/tasks-completed.md)。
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
