# manual 设计（用户开发者使用手册）

> 状态：已实现｜日期：2026-12-24
> 关联代码：`examples/`（28 个示例目录：27 个含 `main.go` 可运行，`examples/make` 为生成物汇总，`examples/app` 为单二进制应用骨架）
> 契约：配置键/默认值/错误码仍以各 `docs/<module>.md` 与 [`configuration.md`](configuration.md) 为唯一来源，手册只引用不抄写
> 已确认决策：2026-12-24 用户确认 Q1–Q4（见 §9）
> 追加确认：2026-12-24 用户确认阶段 34 httpclient 先于阶段 33 执行；覆盖范围更新为 27 个示例与 31 份设计文档，新增 `docs/manual/httpclient.md`（见 [`httpclient.md`](httpclient.md) Q-04）
> 追加确认：2026-12-25 阶段 35 policy 纳入手册；覆盖范围更新为 28 个示例与 32 份设计文档，新增 `docs/manual/policy.md`（见 [`policy.md`](policy.md)）
> 审查记录：[`reviews/2026-12-24-manual-plan/review.md`](reviews/2026-12-24-manual-plan/review.md)（发现 6 项 P1、5 项 P2 并已修订本文与任务表）

## 1. 背景与问题

- 现有文档以模块设计文档（面向实现与验收）和配置汇总为主；根 [`README.md`](../README.md) 只有快速开始与特性表。
- `examples/` 下有 28 个示例目录（27 个可运行），但没有面向使用者的说明；新开发者要把设计文档、`.env.example`、示例源码拼起来，才知道某功能「怎么跑、代码怎么写、预期看到什么」。
- 示例目录没有 README，模块文档与示例之间只有零星路径引用，缺少「按模块、按功能」的教程入口。

## 2. 目标 / 非目标

目标：

- 在 `docs/manual/` 提供用户开发者使用手册（总入口 + 每模块一页、页内按功能分节），内容以 `examples/` 的现有代码为依据。
- 每页可独立照做：功能清单 → 运行前准备 → 最小可运行步骤 → 关键代码（摘自示例，可复制）→ 预期输出/验证 → 常见问题 → 关联设计文档与示例路径。
- 示例未覆盖的功能同步补齐示例代码与手册章节（Q2 已确认：extend_examples）。
- 手册入口从 `docs/README.md` 与根 `README.md` 可达。

非目标：

- 不重写模块设计文档的契约、配置表与默认值（不产生第二份事实源）。
- 不为每个示例目录单独加 README（Q1 已确认：只写 `docs/manual/`）。
- 不做静态站点、不引入文档生成器；默认中文（仓库文档语言）。

## 3. 读者

- 第一次使用本框架或第一次接入某模块的 Go 开发者。
- 需要按示例照抄最小可用代码、并知道如何验证结果的开发者。

## 4. 需求

- **FR-01 入口与索引**：新增 `docs/manual/README.md` 作为手册总入口（按类别的模块导航 + 页面索引 + 覆盖矩阵），从 `docs/README.md` 与根 `README.md` 链接。
- **FR-02 覆盖**：每个 `examples/*` 目录（28 个）与每个模块设计文档（32 份，不含 `manual.md` 自身与 `configuration.md`）都在覆盖矩阵中有归属；`examples/make`（生成物）与 `examples/app`（骨架）明确归属；`web.md`→`http.md`+`routing.md`、`schema.md`/`sql-dialect.md`→`database.md`、`scaffold.md`/`build.md`→`getting-started.md`+`make.md` 在矩阵中写明映射。核对由任务表定义的 `coverage_check` 执行。
- **FR-03 页面结构**：每个手册页（`README.md` 除外）包含固定章节：`## 能做什么`／`## 运行前准备`／`## 快速开始`／至少一个 `## 功能：<名称>`／`## 常见问题`／`## 相关链接`，并链接到至少一个 `examples/` 路径。
- **FR-04 代码一致**：手册中的代码片段与 `examples/` 当前代码一致且可编译；每页至少引用一个可编译示例路径。
- **FR-05 命令可验证**：每页给出的运行命令在任务验收时实际执行并记录关键输出，且断言预期输出（不能只看退出码 0，因为示例在配置/运行失败时以日志报错并返回 0）；统一按 §7「运行约定」在示例目录内准备 `.env` 运行；需要外部服务的示例（`auth`/`redis`/`queue`）明确标出所需环境与默认免外部服务替代路径（如 `examples/app` 的 database queue），验收时以 `redis-cli ping` 判断，不可用则标注 SKIP。
- **FR-06 单一事实源**：配置键、默认值与接口契约不抄进手册，改为链接 `docs/<module>.md` 与 `docs/configuration.md`。
- **FR-07 命名与状态**：文件小写 kebab-case（`README.md` 例外）、无数字前缀；手册页首行写 `> 状态：已实现｜日期：YYYY-MM-DD`。
- **FR-08 示例缺口**：对照模块设计文档功能清单检查示例覆盖；缺口补示例代码并纳入手册（Q2 已确认）。无法合理演示的功能写进页面「常见问题/限制」并记入 `docs/tasks.md` 不立项项。
- **FR-09 任务化推进**：在 `docs/tasks.md` 追加阶段 34（httpclient，T166–T169，先执行）与阶段 33（T159–T165，手册），按模块组切片，每片验收后停下等待确认。

## 5. 边界与失败

- **外部依赖示例**：`examples/auth`（Redis RefreshStore）、`examples/redis`、`examples/queue`（固定 Redis 连接）需要本机 Redis；手册在页面中标注，并给出无 Redis 时可用 `examples/app` 或配置说明的替代路径。验收时无 Redis 按仓库规则标注跳过并说明。
- **示例与设计文档冲突**：以设计文档为准，按流程修示例/文档，不在手册里静默掩盖。
- **服务型示例的验证**：手工请求需要进程存活；页面给出后台启动 + `curl` 断言 + 停止进程的完整命令，验收时逐条执行。

## 6. 目录与页面设计（已确认，Q1/Q3）

```text
docs/manual/
├── README.md              # 总入口：分组导航 + 页面索引 + 覆盖矩阵
├── getting-started.md     # 安装 gsf、gsf new、gsf build、运行示例、单二进制角色
├── config.md logging.md i18n.md validation.md
├── http.md routing.md apidoc.md httpclient.md
├── database.md redis.md cache.md queue.md schedule.md filesystem.md
├── auth.md policy.md cookie.md session.md csrf.md captcha.md
├── websocket.md event.md notification.md view.md
├── console.md make.md utils.md
└── app.md                 # examples/app 单二进制骨架与显式模块装配
```

分组：基础（config/logging/i18n/validation）／HTTP（http/routing/apidoc/httpclient）／数据（database/redis/cache/queue/schedule/filesystem）／安全（auth/policy/cookie/session/csrf/captcha）／扩展（websocket/event/notification/view）／工具与骨架（console/make/utils/app）。

页面粒度：每模块一页、页内按功能分节，含运行步骤 + 关键代码 + 预期输出（Q3 已确认）。`getting-started.md` 也使用 §7 同一模板（能做什么 = 安装 gsf/新建项目/构建/运行示例/单二进制角色）。

### 运行约定（FR-05，页面与任务验收共用）

- 有 `.env.example` 的示例：在示例目录内运行，`cd examples/<module> && cp .env.example .env`（`.env` 已被 `.gitignore` 忽略），用后删除临时 `.env`；不要从仓库根目录用 `go run ./examples/<module>`（cwd 不同会漏读 `.env.example`、相对路径落到根目录）。
- 无 `.env.example` 的示例（`event`、`utils`、`make`、`httpclient`）：直接 `cd examples/<module> && go run .`（或 `go build`/`go test`）。
- 服务型示例：`HTTP_PORT=180xx` 独立端口后台启动 → 按页面 `curl` 断言（状态码与封套/输出片段）→ 发送中断信号停止并删除 `.env`。
- 外部依赖：`redis-cli -h 127.0.0.1 -p 6379 ping` 成功才运行 `examples/auth`、`examples/redis`、`examples/queue`；否则任务报告逐条标注 SKIP 并写明原因。
- 日志断言：成功判定为预期输出存在且无异常 `level=ERROR`。已知例外：`examples/queue` 首次执行 Redis Lua 脚本缓存回退会输出 `NOSCRIPT No matching script` 的 `level=ERROR`，随后 EVAL 成功、任务继续；验收按成功日志（`已派发`/`worker 启动`/`任务成功`）判定，并在 `queue.md`「常见问题」说明。

## 7. 页面模板（FR-03）

```markdown
# <模块> 使用手册

> 状态：已实现｜日期：YYYY-MM-DD
> 示例：`examples/<module>/`
> 设计文档：[docs/<module>.md](../<module>.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么
（功能点列表，每项指向对应功能小节）

## 运行前准备
（`.env` 最小项 / 可选外部服务 / 启动命令）

## 快速开始
（最小可运行步骤，命令可复制）

## 功能：<名称>
（场景 → 关键代码，标注 `examples/...` 来源路径 → 预期输出/验证）

## 常见问题
（限制、外部依赖、常见坑）

## 相关链接
（设计文档、配置汇总、示例目录）
```

## 8. 示例缺口补齐约定（Q2）

- 每个任务先对照对应 `docs/<module>.md` 的「怎么用」「类型与 API」「边界与不做」列出示例覆盖清单。
- 缺口判断标准：设计文档公开的核心 API 在示例中至少有可运行的调用；次要选项可只写手册代码片段并标注来源。
- 补示例遵循既有约定：示例统一使用项目 `logging` 组件、默认免外部服务优先、不改已实现模块行为；若必须改框架代码，先停并回报，不夹带。
- 示例改动后跑对应 `go build` 与 `go vet`；若涉及测试文件改动，再跑对应包测试。
- 已知缺陷：`examples/database` 当前自身运行失败——`main.go` 用 `WithSeed(42)` 创建用户后，`seeders.UserSeeder` 用同一 seed 再生成 20 条，首条 `users.email` 触发 UNIQUE 冲突（`填充失败`），但因示例以日志报错并返回 0 而被退出码掩盖；T161 负责修复并以输出 `用户总数 count=21`、无 `level=ERROR` 作为验收。
- 若补齐缺口改动 `examples/app`，必须同步 `scaffold/_template/app` 并跑 `scaffold` 模板测试（`TestTemplate` 校验两边非测试文件一致）。

## 9. 未决问题（已确认）

| 编号 | 问题 | 决策 | 确认 |
|---|---|---|---|
| Q1 | 手册放哪 | 仅 `docs/manual/<module>.md` + `docs/manual/README.md`；示例目录不加 README | 用户，2026-12-24 |
| Q2 | 示例缺口 | 同步补齐缺口示例代码，并在手册对应章节展示 | 用户，2026-12-24 |
| Q3 | 页面粒度 | 每模块一页 + 页内按功能分节完整教程 | 用户，2026-12-24 |
| Q4 | 推进方式 | `docs/tasks.md` 追加阶段 33，拆 7 个任务按模块组逐任务确认 | 用户，2026-12-24 |

## 10. 验收

| 编号 | 场景 | 预期 | 证据 |
|---|---|---|---|
| AC-01 | 手册入口可达 | `docs/README.md` 与根 `README.md` 均链接 `docs/manual/README.md` | `rg -n 'manual/README\.md' docs/README.md README.md` |
| AC-02 | 模块覆盖完整 | 覆盖矩阵列出全部 28 个 `examples/*` 目录与 32 份模块设计文档，无遗漏 | 当前覆盖检查（§10 末尾定义）通过；阶段 33 `coverage_check`（固定 27 示例/31 文档）保留用于历史核对 |
| AC-03 | 页面结构齐全 | 每个手册页含 FR-03 的固定章节并引用可访问的 `examples/` 路径 | `page_check`（定义在 `docs/archive/tasks-completed.md` 阶段 33 通用检查，含示例路径存在性检查）通过 |
| AC-04 | 链接与文档头 | 相对链接全部可达；手册页状态为 `已实现` | `link_check` + `page_check` 的状态检查 |
| AC-05 | 示例可编译 | 全部示例构建通过；补改示例后 `go vet` 通过；`examples/app`、`examples/view` 测试通过 | `go build ./examples/...`；`go vet ./examples/...`；`go test -count=1 -v ./examples/app/... -run '^Test'`；`go test -count=1 -v ./examples/view -run '^TestTemplatesRender$'` |
| AC-06 | 手册命令可运行 | 每个任务覆盖页面中的运行命令按 §7 运行约定实际执行，断言预期输出且无 `level=ERROR`；需外部服务的命令标注 SKIP 原因 | 任务报告贴出实际命令与输出 |
| AC-07 | 最终门禁 | 与改动面相称的检查通过，无残留草稿，阶段任务迁入归档 | T165：`go build ./examples/...`、`go vet ./examples/...`、`go test -count=1 -v ./examples/app/... -run '^Test'`、`coverage_check`、全页 `page_check`、`link_check`、`test -z "$(gofmt -l .)"`、`! grep -l '^> 状态：草稿' docs/*.md`；`scaffold` 模板测试仅在改动 `examples/app` 时执行 |

阶段 35 新增 `policy.md` 与 `examples/policy/`，归档中的阶段 33 `coverage_check` 设计文档静态清单固定为 31 份；当前完整覆盖检查（28 个示例 + 32 份设计文档）使用：

```bash
for d in examples/*/; do n=$(basename "$d"); rg -q "examples/$n/" docs/manual/README.md || { echo "missing example $n"; exit 1; }; done
for f in docs/*.md; do m=$(basename "$f"); case "$m" in README.md|configuration.md|manual.md|tasks.md) continue;; esac; rg -q "$m" docs/manual/README.md || { echo "missing doc $m"; exit 1; }; done
```

该检查已在阶段 35 收尾执行通过（28 个示例目录、32 份设计文档）。

## 11. 开发任务

阶段 33（用户开发者使用手册，T159–T165）与阶段 34（轻量出站 HTTP 客户端，T166–T169）的任务表均已完成并迁入 [`docs/archive/tasks-completed.md`](archive/tasks-completed.md)；本文件不复制任务状态（单一事实源）。
