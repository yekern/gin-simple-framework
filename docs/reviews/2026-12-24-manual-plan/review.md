# 用户开发者使用手册规划审查：设计文档与阶段 33 任务表

> 状态：已确认｜日期：2026-12-24
> 审查对象：[`docs/manual.md`](../../manual.md)（已确认）、[`docs/tasks.md`](../../tasks.md) §4 阶段 33（T159–T165）、[`docs/README.md`](../../README.md) 索引行、`examples/*` 实际运行行为
> 基线：提交 `c9841fe`（`docs(manual): add developer manual design and phase 33 task plan`）；阶段 0–32（T01–T158）已完成归档
> 结论：发现 6 项 P1、5 项 P2 规划缺陷，已直接修订 `docs/manual.md` 与 `docs/tasks.md`；修订后任务链无环、依赖均指向更小 ID、验收命令与实际示例行为一致，可开始 T159。本快照只读。

## 1. 总评

| 维度 | 判定 | 说明 |
|---|---|---|
| 目标与范围 | 合理 | 以 `examples/` 为依据写 `docs/manual/`（Q1），每模块一页完整教程（Q3），缺口同步补示例（Q2），按阶段 33 逐任务推进（Q4） |
| 单一事实源 | 合理 | 手册不复制配置键/默认值/错误码，链接 `docs/<module>.md` 与 `docs/configuration.md`；任务状态只在 `docs/tasks.md` |
| 任务切片 | 合理 | T159 骨架+基础 → T160/T161/T162/T163/T164 按模块组 → T165 工具与骨架+收尾；依赖均为 T159 或 T159–T164，无环 |
| 任务验收（修订前） | 有缺陷 | 示例运行 cwd/`.env` 不正确、只断言退出码 0 掩盖失败、`examples/database` 自身运行失败、`page_check`/覆盖检查不完整、T165 门禁过宽且漏 `scaffold` 模板同步 |
| 任务验收（修订后） | 合理 | 示例按目录内 `.env` 运行并断言输出/无 `level=ERROR`；服务示例固定端口 + curl + 停进程；Redis 依赖用 `redis-cli ping` 判定并标注 SKIP；`coverage_check`/`all_pages_check` 补齐覆盖与路径校验 |
| 设计状态 | 已确认 | `manual.md` 状态 `已确认`，AC 表与任务表验收一一对应 |

## 2. 审查发现与修订

| 级别 | 发现 | 依据（实测/代码） | 修订（已改文档） |
|---|---|---|---|
| P1 | 示例验收 cwd 错误：任务行用 `go run ./examples/<module>`（仓库根运行），与手册将教用户的 `cd examples/<module> && cp .env.example .env` 不一致；`cookie`/`csrf` 缺 `COOKIE_KEY`、`auth` 缺 `JWT_SECRET`、`notification`/`database` 缺 `DB_DRIVER` 等 `.env.example` 配置 | 实测仓库根 `go run ./examples/notification` 输出 `数据库连接失败 err="database: no connections configured"`；`examples/cookie/.env.example`、`examples/auth/.env.example`、`examples/notification/.env.example` 均含必需键 | `docs/manual.md` 新增 §7「运行约定」；任务表 T159–T165 全部改为示例目录内 `cp .env.example .env` 后运行用后删除；无 `.env.example` 的 `event`/`utils`/`make` 直接运行 |
| P1 | 只断言退出码 0 掩盖失败：示例对配置/运行错误多以日志 `ERROR` 后 `return`（退出码 0） | 实测 `notification` 缺配置输出 `level=ERROR` 仍退出 0；`database` 填充失败仍退出 0 | `manual.md` FR-05/AC-06 与阶段 33 说明要求断言预期输出且无 `level=ERROR`；各行改为基于输出断言 |
| P1 | `examples/database` 自身运行失败：`main.go` 以 `WithSeed(42)` 创建用户后，`seeders.UserSeeder` 用同一 seed 再生成 20 条，首条 email 与前面用户冲突 | 实测 `(cd examples/database && cp .env.example .env && go run .)` 输出 `填充失败 err="database: seeder \"users\": constraint failed: UNIQUE constraint failed: users.email (2067)"`；`examples/database/main.go` 与 `examples/database/seeders/user_seeder.go` 均 `WithSeed(42)` | T161 切片明确修复该示例，验收断言输出含 `用户总数` 与 `count=21` 且无 `level=ERROR`；`manual.md` §8 记录已知缺陷与归属 |
| P1 | T165 最终门禁过宽且漏模板同步：直接跑 `docs/tasks.md` §6 全仓最终验收（全量测试/race/交叉编译等，超出文档与示例改动面）；Q2 允许改 `examples/app`，而 `scaffold/_template/app` 与 `TestTemplate` 要求非测试文件一致 | `docs/tasks.md` 阶段 33 原 T165 行；`scaffold/scaffold_test.go:291-330`（`TestTemplate` 对比 `examples/app`）；阶段 33 仅改文档与示例 | T165 验收改为与改动面匹配的检查（`go build ./examples/...`、`go vet ./examples/...`、`go test -count=1 -v ./examples/app/... -run '^Test'`、`coverage_check`、`all_pages_check`、`link_check`、`gofmt`、无根目录草稿）；改动 `examples/app` 时同步 `scaffold/_template/app` 并跑 `go test -count=1 -v ./scaffold -run '^TestTemplate$'`；`manual.md` AC-07 同步 |
| P1 | `page_check` 弱校验、缺覆盖检查：原 `page_check` 只查页面出现 `examples/` 字符串，不验证引用的示例路径存在；覆盖只查 examples 目录，未检查 30 份设计文档映射 | `docs/tasks.md` 原通用检查块；`docs/` 现有 30 份模块设计文档 | `page_check` 提取 `examples/...` 路径逐条 `test -e`；新增 `coverage_check`（26 个 `examples/*` + 30 份模块设计文档，列表与现有 `docs/` 一致）与 `all_pages_check`；`manual.md` FR-02/AC-02/AC-03 同步 |
| P1 | 测试验收命令不符合任务规则：T164 `go test -count=1 ./examples/view`、T165 `go test -count=1 ./examples/app/...` 缺 `-v` 与 `-run` 正则 | `docs/tasks.md` §2 验收规则（命令带 `-count=1 -v` 与 `-run`，0 匹配视为失败）；测试名 `examples/view/main_test.go:11 TestTemplatesRender`、`examples/app` 8 个 `Test*` | T164 改 `go test -count=1 -v ./examples/view -run '^TestTemplatesRender$'`；T165 改 `go test -count=1 -v ./examples/app/... -run '^Test'`；`manual.md` AC-05 同步 |
| P2 | README 覆盖矩阵若一次性链接全部未来页面，中间任务 `link_check` 会因目标不存在失败 | 阶段 33 跨 7 个任务，`docs/manual/` 页面逐步创建 | 阶段 33 说明明确：矩阵只链接已创建页面，未写行先留纯文本；`coverage_check` 到 T165 才要求完整 |
| P2 | `getting-started.md` 是否套用固定模板不明确，可能导致 `page_check` 失败 | 页面模板为模块页设计，`getting-started.md` 是引导页 | `manual.md` §6 明确 `getting-started.md` 也使用 §7 同一模板（能做什么 = 安装/新建/构建/运行示例/单二进制角色） |
| P2 | Redis 依赖判定不可执行：原行只写“需本机 Redis 6379（不可用则标注 SKIP）”，未定义判定方式 | 本机 `redis-cli` 可用，实测 `redis-cli -h 127.0.0.1 -p 6379 ping` 返回 `PONG`；需统一判定手段（不能依赖 `/dev/tcp` 等 shell 特性） | 通用检查新增 `redis_up`（`redis-cli -h 127.0.0.1 -p 6379 ping`）；T161–T163 按结果运行或标注 SKIP；`manual.md` §7/FR-05 同步 |
| P2 | T162 缺口描述模糊（“如 queue 的 database 驱动示例，至少指向 examples/app”），无法判定完成 | 原 T162 行；`examples/queue/main.go` 固定 `redis.Open`，`examples/app` 默认 database queue | T162 明确：`queue` 示例保持 Redis 驱动，页面给出 database 接线并指向 `examples/app`；缺口审计（cache 驱动矩阵、queue worker/DLQ、schedule 模式）结果补示例或记录不适用理由 |
| P2 | “无 `level=ERROR`”一刀切会误杀 `examples/queue`：Redis Lua 脚本缓存首次回退（NOSCRIPT→EVAL）由框架记录 `level=ERROR`，但派发/消费成功 | 实测 `(cd examples/queue && cp .env.example .env && go run .)` 与 `-worker` 输出 `level=ERROR msg="redis command error" ... err="NOSCRIPT No matching script. Please use EVAL."`，随后 `已派发`/`任务成功` | `manual.md` §7 增加已知例外与页面说明要求；T162 验收改为“除 `NOSCRIPT No matching script` 外无 `level=ERROR`”，断言 `已派发`/`worker 启动`/`任务成功` |

## 3. 复核与实测证据

| 检查 | 命令 | 结果 |
|---|---|---|
| 示例构建基线 | `go build ./examples/config ./examples/logging ./examples/i18n ./examples/validation ./examples/cookie ./examples/csrf ./examples/session ./examples/captcha ./examples/view ./examples/websocket ./examples/console ./examples/utils ./examples/event ./examples/notification ./examples/database ./examples/filesystem ./examples/cache ./examples/schedule ./examples/http ./examples/routing ./examples/apidoc ./examples/auth ./examples/redis ./examples/queue` | 全部通过（BUILD_OK） |
| 无 `.env` 错误被退出码掩盖 | 仓库根 `go run ./examples/notification` | 输出 `数据库连接失败` 且退出码 0 → 修订验收断言 |
| 示例目录 + `.env` 运行 | `(cd examples/notification && cp .env.example .env && go run .)` | 输出 `站内消息 recipient=user:1 unread=1` 等、退出码 0 |
| `examples/database` 缺陷 | `(cd examples/database && cp .env.example .env && go run .)` | 输出 `填充失败 ... UNIQUE constraint failed: users.email`、退出码 0 → T161 修复 |
| 其余一次性示例 | `(cd examples/filesystem|cache|schedule && cp .env.example .env && go run .)` | 分别输出 `全部文件`、`缓存命中`、`schedule task succeeded`，退出码 0 |
| 服务示例运行方式 | `(cd examples/cookie && cp .env.example .env && HTTP_PORT=18083 go run .)` + `curl GET /theme`；`examples/apidoc` + `curl GET /openapi.json` 与 `/docs` | cookie 返回 `{"code":0,"msg":"success","data":{"theme":"light"}}`；apidoc 返回 OpenAPI 3.0.3 JSON 与 `/docs` 200；中断后日志含 `http server stopped` |
| 控制台命令参数 | `go run ./examples/console list`、`go run ./examples/console greet Alice` | 输出含 `greet`、`Hello, Alice!`，退出码 0 |
| Redis 可用性 | `redis-cli -h 127.0.0.1 -p 6379 ping` | 返回 `PONG`（exit 0），本机 Redis 可用；验收仍由 `redis_up` 判定 |
| Redis 示例 | `(cd examples/redis && cp .env.example .env && go run .)` | 输出 `SetNX`/`拿到锁`/`profile`/`counter`，退出码 0、无 `level=ERROR` |
| 队列示例 | `(cd examples/queue && cp .env.example .env && go run .)` 与 `go run . -worker` | 输出 `已派发`、`worker 启动`、`任务成功`；伴随已知 `NOSCRIPT` 回退 `level=ERROR` → T162 加例外说明 |
| 认证示例启动 | `(cd examples/auth && cp .env.example .env && HTTP_PORT=18090 go run .)` + `curl GET /api/v1/user/profile` | 返回 HTTP 200 与 `code=40100` 封套（未带 token），服务正常停止、日志无 `level=ERROR` |
| 文档链接 | `link_check`（§6 同脚本，含本快照） | `[]`（通过） |
| 任务表列数 | `awk -F'|'` 检查 T159–T165 | 每行 8 个切分字段（6 列 + 首尾），无未转义 `|` |
| 通用检查函数语法 | 从 `docs/tasks.md` 提取阶段 33 bash 块执行 `bash -n` | 通过 |

## 4. 结论

修订后阶段 33 任务目标明确、依赖无环、验收与 `manual.md` AC 逐一对应，且以实测示例行为为依据；可以开始 T159。本快照只读，后续实现不修改本文件。
