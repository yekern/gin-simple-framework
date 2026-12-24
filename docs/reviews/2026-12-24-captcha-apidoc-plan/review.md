# captcha / apidoc 规划审查：设计文档与阶段 29–30 任务表

> 状态：已确认｜日期：2026-12-24
> 审查对象：[`docs/captcha.md`](../../captcha.md)（已确认）、[`docs/apidoc.md`](../../apidoc.md)（已确认）、[`docs/tasks.md`](../../tasks.md) §4 阶段 29（T147–T150）与阶段 30（T151–T156）、`examples/captcha/main.go`、`examples/apidoc/main.go`
> 基线：`docs/README.md` 模块索引（阶段 0–28 已归档，T01–T146 完成）；参考实现 `/Users/maple/Code/axon-framework`（captcha、apidoc）
> 结论：发现 8 项规划缺陷（P1 4 项、P2 4 项），已直接修订设计文档与示例，并在任务表中落实对应切片/验收；修订后任务链无环、依赖均指向更小 ID、验收命令与设计验收表逐一对应，可开始 T147。本快照只读。

## 1. 总评

| 维度 | 判定 | 说明 |
|---|---|---|
| 复用评估 | 合理 | captcha 逻辑复用 axon 实现但缓存/配置/装配按本仓库适配；apidoc 复用 schema 反射与 Scalar 渲染，生成器按当前 HTTP 200 封套与 `routing.RouteInfo` 重写；无直接复制即用的错觉 |
| 模块边界 | 合理 | 两个包均不进入 `app` 装配；`apidoc` 命令放在包内而非 `console/commands`，避免 `app` 传递依赖可选包；`routing` 不反向 import `apidoc` |
| 冲突 | 已修订 | 删除 `console/commands.DocsGenerate` 方案；修正 raw 路由中间件表述；补齐配置空串/校验语义与元数据边界语义；汇总手册同步写入收尾任务 |
| 规划覆盖 | 合理 | captcha 4 个任务（T147–T150）+ apidoc 6 个任务（T151–T156）覆盖配置、实现、边界用例、CLI、示例、文档与版本收尾 |
| 任务链条 | 合理 | 依赖均指向更小 ID：T147 → T148 → T149 → T150；T151、T152 → T153 → T154/T155 → T156；无孤立任务 |
| 任务验收 | 合理 | 每条验收命令带 `-count=1 -v`，并发用例带 `-race -count=1 -v`，示例构建分别挂在 T150/T156；测试名与设计验收表一致 |
| 设计状态 | 已确认 | `captcha.md`/`apidoc.md` 状态为 `已确认`，Q 决策小节标题与正文一致；验收表保持「验收（计划）」直至实现完成 |

## 2. 审查发现与修订

| 级别 | 发现 | 依据 | 修订（已改文档/示例/任务表） |
|---|---|---|---|
| P1 | 可选包依赖边界：原方案把 `docs:generate` 放在 `console/commands`，会使 `app`（import `console/commands`）传递 import `apidoc`，可选包进入默认装配链 | `app/app.go` import `console/commands`；可选模块约定 | 命令改为 `apidoc.Command(r, opts)`（`apidoc/command.go`），`apidoc` import `console`，`console` 不 import `apidoc`；文档依赖说明、文件布局、Q-08 与 T155 验收同步 |
| P1 | `Mount` 原始路由“绕过中间件”表述失实：`routing` 的 raw 路由仍拼接全局/组/路由中间件链，仅跳过 `web.Wrap` 封套 | `routing/route.go` `buildChain`、`routing/group.go` `Handle` | 文档改为“不经过封套但保留中间件，可用 `.Without` 排除”；`TestMount` 验收补全局中间件用例 |
| P1 | 配置空串语义未定义：captcha 8 键与 apidoc 4 键在显式空串时是默认还是报错不明确；`New`/`Mount` 与 `ConfigFromEnv` 校验范围（是否含非活动字段）未写死 | 仓库配置约定（显式空串算已设置、类型化键解析失败记 `env.Err()`） | 明确：枚举/字符串空串取默认不记错；类型化键空串/解析失败/非正值记 `env.Err()` 回退；`New`/`Mount` 空串/零值取默认、未知枚举/负值报错；两入口校验全部字段；两文档配置与 Q-03/Q-07 及 `TestConfig` 同步 |
| P1 | 示例缓存驱动注释误导：示例只注入 `Env`/`Logger`，按注释切 `CACHE_DRIVER=redis/database` 会因缺 Redis/DB 管理器失败 | `cache/redis.go`、`cache/database.go` driver 工厂要求 `dc.Redis`/`dc.DB` 非 nil | `examples/captcha/main.go` 与 `.env.example` 注明示例默认 memory，切换需在 `cache.Dependencies` 注入对应管理器；`captcha.md` 同步（链接 cache.md） |
| P2 | 元数据边界未定义：`Routes()` 返回的 `Docs` 别名会暴露内部 slice/指针；`.Query(nil)`/`.Request(nil)`、`.Tags` 去重、`.Security`/`.SecurityOptional` 覆盖、`.Error` 空描述行为缺失 | `routing` 现有 `Routes()` 拷贝约定；OpenAPI 生成稳定性 | 文档补齐语义（`Routes()` 拷贝 Tags/ErrorCodes slice 与 Response 指针；nil 清除元数据；Tags 去空白按首次去重；Security 两方法共用槽位最后生效；空描述省略）；`TestRouteDocs`/`TestGenerate` 验收补充 |
| P2 | Scalar 页面标题与文档标题不一致：`Generate` 空标题默认 `API`，`ScalarHTML` 空标题回退 `API Documentation` | axon `scalar.go` 与本设计默认值 | `Mount` 使用解析后的 `Options.Title`（空则 `API`）渲染页面，与 `info.title` 一致；独立 `ScalarHTML` 保留空标题回退；Q-07 与 `TestScalarHTML`/`TestMount` 同步 |
| P2 | 依赖说明错误：原写 `apidoc` 在命令文件依赖 `console`，但文件布局把命令放在 `console/commands` | 与 P1 同一修订 | 改为 `apidoc` 依赖 `routing`、`config`、`console` 与标准库；`console/commands` 不再涉及 apidoc |
| P2 | 文档同步与任务落点缺失：新增 `CAPTCHA_*`/`API_DOCS_*` 未进 `configuration.md` 手动接入清单；`routing.md` 未写 `RouteInfo`/链式文档方法；任务表需含 CHANGELOG 版本（1.22.0/1.23.0）与示例构建 | 仓库文档治理与既有阶段收尾惯例（T135） | T150 明确 `CAPTCHA_*` 汇总与手动接入清单、`docs/captcha.md` 改 `已实现`、CHANGELOG 1.22.0；T151 更新 `docs/routing.md`；T156 明确 `API_DOCS_*`、`docs/apidoc.md`、`docs/README.md`、`docs/tasks.md`、CHANGELOG 1.23.0 |

## 3. 归属映射（任务 → 测试）

| 任务 | 验收测试 | 关键覆盖 |
|---|---|---|
| T147 | `TestConfig`、`TestImage` | 8 键配置/默认/空串/非法回退、全部字段校验；`New` nil cache/未知枚举/负值拒绝；image 4 种 driver、data URI、答案存 cache、错误包装；`go list -m` 3 个直接依赖 |
| T148 | `TestBehavior` | 资产 `sync.Once` 加载；slide/drag/click/rotate 构造、Generate 载荷与答案写入、id 生成 |
| T149 | `TestVerify`、`TestOneTime`、`TestTTL`；`TestAtomic`（`-race`） | 图片大小写/去空白；slide 裸 x、drag 需 x,y、click 坐标个数与顺序、rotate 角度、容差；未知/畸形/空答案；一次性与失败消费；memory/miniredis 并发唯一胜者；TTL 过期 |
| T150 | 全包测试 + 示例构建 + 静态检查 | `examples/captcha` 编译、`docs/captcha.md` 已实现、`configuration.md` 汇总、README/tasks/CHANGELOG 1.22.0 |
| T151 | `TestRouteDocs` | Routing.Route 链式文档方法、RouteInfo Raw/Docs、`Routes()` 拷贝（slice/Response/ErrorCodes） |
| T152 | `TestSchema` | 类型/指针/时间/byte/slice/array/map/TextMarshaler、嵌入/递归/重名/匿名内联、`binding` 规则、query tag 优先级、保留名重命名、错误路径 |
| T153 | `TestGenerate`、`TestOperationID` | 信封与 `ErrorEnvelope`、`x-error-codes`、security/可选覆盖、Raw/Hidden/ANY 跳过、重复/未知 scheme 报错、operationId 规则 |
| T154 | `TestConfig`、`TestScalarHTML`、`TestMount` | 4 键配置/全部校验、路径/UI/JS URL 规则；Scalar 渲染与转义；隐藏原始路由、中间件继承、懒缓存、失败 500 + 日志 |
| T155 | `TestDocsGenerate` | `docs:generate`：`--out` 建目录写文件、stdout、非 json 报错、nil 引擎、`Build` 错误透传 |
| T156 | 全量测试 + 示例构建 + 静态检查 | `examples/apidoc` 编译、`docs/apidoc.md` 已实现、`configuration.md` 汇总、README/tasks/CHANGELOG 1.23.0 |

## 4. 保留风险与边界（不阻塞）

- captcha 新增 3 个直接依赖（`base64Captcha`、`go-captcha/v2`、`go-captcha-assets`），其中 behavior 资源内嵌会增加编译产物体积；本期不做 SaaS 验证码、限流/防刷或前端组件。
- captcha 状态完全依赖共享 cache：多实例必须使用 `redis`/`database`，并在 `cache.Dependencies` 注入对应管理器。
- apidoc 覆盖 WebSocket/文件下载/流式路由需显式 `.Hidden()`（`r.Handle` 原始路由自动跳过）；认证/权限/CSRF 不自动推导，需要时显式 `.Security`/`.SecurityOptional` 与 `Options.SecuritySchemes`。
- `Mount` 不按 `APP_ENV` 自动拒绝，生产暴露由业务决定；默认 Scalar JS 走固定版本 CDN，离网环境需自托管同版本 bundle。
- 规划阶段示例引用的 `captcha`/`apidoc` 包与 `routing` 文档方法尚未实现，因此 `go build ./examples/captcha`、`go build ./examples/apidoc` 在对应任务实现前按预期失败（与阶段 27 规划先落示例一致）；对应构建验收挂在 T150/T156。
- 设计文档已确认、任务表已追加；实现完成前两文档状态保持 `已确认`、验收表保持「验收（计划）」，阶段完成后迁入归档并更新 `已实现`。
