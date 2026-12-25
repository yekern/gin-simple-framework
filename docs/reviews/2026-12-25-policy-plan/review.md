# policy 规划审查：设计文档、示例与阶段 35 任务表

> 状态：已确认｜日期：2026-12-25
> 审查对象：[`docs/policy.md`](../../policy.md)（已确认）、`examples/policy/main.go`、`examples/policy/.env.example`、[`docs/tasks.md`](../../tasks.md) §4 阶段 35（T170–T172）
> 基线：`docs/README.md` 模块索引（阶段 0–34 已归档，T01–T169 完成）；参考实现 `/Users/maple/Code/axon-framework/auth/policy.go`（仅参考 Policy 接口思路，不复制其全局默认注册表、RBAC 权限码回退与 `any` 用户/资源断言）
> 结论：未发现阻塞设计缺陷。审查发现 1 项流程门禁、1 项 P2 语义矛盾与 3 项 P3 改进点，已全部修订到设计文档、示例说明与任务表；示例已用临时 `policy` 桩在 Go 1.27.3 下验证可编译并冒烟关键路径（桩已删除）。修订后可开始 T170。本快照只读。

## 1. 总评

| 维度 | 判定 | 说明 |
|---|---|---|
| 复用评估 | 合理 | 仅参考 axon `auth/policy.go` 的“每资源一个断言策略”思路；按本仓库约定改为独立 `policy` 包、显式 `New[U]()`、无全局注册表、无 RBAC 权限码回退、泛型 `Policy[U,R]` 类型安全 |
| 模块边界 | 合理 | 不进入 `app` 装配、无配置键、无第三方依赖；`policy.go` 只依赖标准库，`middleware.go` 依赖 `auth`/`web`（无反向依赖/环） |
| 冲突 | 已修订 | `docs/policy.md` 状态确认为 `已确认`、默认决策改「（已确认）」；`docs/README.md` 行与阶段记录同步；`auth.md` 原“不做 Policy”与本包并存，收尾任务指向 policy |
| 规划覆盖 | 合理 | 3 个任务覆盖核心 Gate、HTTP 中间件、示例与文档/手册收尾；`go.mod`/`configuration.md`/`app` 装配不在范围 |
| 任务链条 | 合理 | T170 → T171 → T172，依赖均指向更小 ID，无孤立任务 |
| 任务验收 | 合理 | 验收命令带 `-count=1 -v`，并发用例带 `-race -count=1`；示例构建/冒烟与手册页面挂在 T172 |
| 设计状态 | 已确认 | `policy.md` 状态 `已确认`，Q-01～Q-06 全部按默认决策确认；验收表保持「验收（计划）」直至实现完成 |

## 2. 审查发现与修订

| 级别 | 发现 | 依据 | 修订（已改文档/任务表） |
|---|---|---|---|
| P1（流程门禁） | 默认决策已确认，但文档仍为 `草稿`/「默认决策（待确认）」，`docs/README.md` 行仍写「草稿，待确认」 | `docs/tasks.md` 设计前置要求首任务前模块文档为 `已确认`；最终门禁禁止 `docs/*.md` 残留草稿 | `docs/policy.md` 状态改 `已确认`、标题改「默认决策（已确认）」并加确认行；`docs/README.md` 行改「（已确认，T170–T172 待开始）」并更新当前阶段/任务表行 |
| P2 | `Allow`/`Authorize`/`Require` 对“无策略/未注册/nil 资源”的固定描述未考虑 `Before` 钩子先裁决：`Before` 返回 `(true, true)` 时即使未注册类型或未类型化 nil 也允许；`Require` 的 `load=nil` 被写成“必然失败”，与判定顺序矛盾 | `policy.md` §行为规则「判定顺序」先于策略查找执行 `Before`；示例 `adminBypass` 依赖该行为 | `policy.md` API 注释、错误契约与 HTTP 中间件步骤统一改为“在没有任何 Before 裁决时”；`load=nil` 说明改为仍进入 `Authorize`（无 Before 放行才 40300）；明确 `DeniedError.Resource` 未类型化 nil 为 `""`；验收表同步限定条件 |
| P3 | `TestMiddleware` 未覆盖 `Before` 放行/拒绝与 `load=nil` 路径，示例依赖这条链路 | 示例 protected 路由经 `adminBypass` 放行；中间件是独立验收项 | `policy.md` 验收「HTTP 中间件」行补充 Before 放行（含未注册/未类型化 nil 资源）、Before 拒绝、`load=nil` 无 Before 放行 → 40300；T171 任务行同步 |
| P3 | `BeforeFunc[U]` 只收 `ctx`/`user`，无法按 action/resource 区分，放行后跳过全部策略；该全动作/全资源语义未写明 | 已确认默认 Q-03；用户可能误以为可限定动作 | `policy.md` §边界与不做新增明确说明（按动作/资源区分写进 Policy 或不要注册全局放行钩子）；判定顺序补充同一事实 |
| P3 | 收尾同步清单遗漏过期计数与根 README：手册/`manual.md` 的「27 个示例/31 份设计文档」、根 `README.md` 包列表与手动接入清单、`docs/web.md` 授权指引 | 新增 `examples/policy`（第 28 个）与 `docs/policy.md`（第 32 份）；`coverage_check` 会因缺 `examples/policy/` 矩阵行失败 | `policy.md` 收尾清单与 T172 任务行明确列出 `docs/manual/policy.md`、`docs/manual/README.md`、`docs/manual.md`（28/32 计数）、根 `README.md`、`docs/auth.md`、`docs/web.md` 与链接检查 |

## 3. 归属映射（任务 → 测试）

| 任务 | 验收测试/检查 | 关键覆盖 |
|---|---|---|
| T170 | `TestRegister`、`TestGate`、`TestBefore`；`TestConcurrent`（`-race`） | 注册校验与精确类型；Before 顺序/放行/拒绝；Allow/Authorize 错误契约与 nil 语义；回调锁外与并发安全 |
| T171 | `TestMiddleware` | Require 认证→加载→授权顺序；40100/40300/loader 透传；Before 放行/拒绝、`load=nil`、RequireType 零值、c.Next() |
| T172 | `go build -o /dev/null ./examples/policy`、示例冒烟、全包测试/race、`go vet`、`gofmt`、文档链接检查 | 示例编译与 guest/author/admin/create/401/403/404 路径；`policy.md` 已实现；手册与索引/计数/CHANGELOG 同步 |

## 4. 保留风险与边界（不阻塞）

- `BeforeFunc[U]` 不感知 action/resource，裁决为全动作/全资源类型；按动作细化规则放在 Policy 内（已写入设计文档边界）。
- `Register(gate, p)` / `RequireType[*Post](gate, ...)` 依赖 Go 1.27 类型推导；`go.mod` 已要求 Go 1.27.3，类型推导有歧义时可显式写全类型参数。
- Policy 会被并发调用，策略实现需自行保证并发安全（建议无状态）；框架不 recover 策略 panic。
- 不做 RBAC/权限码表、策略 DSL、通配、列表范围过滤、多租户、审计、缓存与 `gsf make policy`；`adminBypass` 示例用 `User.Role` 表达角色。
- 规划阶段 `examples/policy` 引用的 `policy` 包尚未实现，正式实现前按预期不可编译；对应构建验收挂在 T172（与阶段 27/29/30 规划先落示例一致）。
- 设计文档已确认、阶段 35 任务表已追加；实现完成前 `docs/policy.md` 状态保持 `已确认`、验收表保持「验收（计划）」，阶段完成后迁入归档并改 `已实现`。
