# 文档索引

> 当前阶段：阶段 0–42（T01–T186、T202–T209、T210–T213）已完成并归档，包括阶段 33 用户开发者使用手册（[`manual.md`](manual.md)，T159–T165，内容见 [`manual/README.md`](manual/README.md)）、阶段 34 轻量出站 HTTP 客户端（[`httpclient.md`](httpclient.md)，T166–T169）、阶段 35 资源级授权（[`policy.md`](policy.md)，T170–T172）、阶段 36 生产就绪整改（T173–T186）、阶段 37 routing 路由权限码（T202）、阶段 38 routing 组级文档隐藏与 apidoc 路由过滤（T203）、阶段 39 apidoc 二进制响应与可选请求体（T204）、阶段 40 captcha 图片验证码可读字体与干扰参数（T205）、阶段 41 apidoc 多文档（T206–T209，设计见 [`apidoc.md`](apidoc.md)「多文档」）与阶段 42 schedule 秒级调度（T210–T213，设计见 [`schedule.md`](schedule.md)「Cron 表达式与频率」）。任务状态见 [`tasks.md`](tasks.md)，已完成阶段归档见 [`archive/tasks-completed.md`](archive/tasks-completed.md)
> 任务状态来源：未完成任务/预留事项在 [`tasks.md`](tasks.md)；已完成阶段（0–42，T01–T186、T202–T209、T210–T213）在 [`archive/tasks-completed.md`](archive/tasks-completed.md)（只读）

## 设计文档

按模块划分，每个模块一份；需求、设计、验收约定和默认值都在同一份文档内，不拆成多份互抄。

| 文档 | 主题 |
|---|---|
| [config.md](config.md) | 环境变量 / `.env`、`APP_*`、配置分组、最小化 `.env` |
| [logging.md](logging.md) | 标准库 slog、文本/JSON、console/文件、daily/single |
| [i18n.md](i18n.md) | 翻译消息表、回退、Accept-Language、占位符 |
| [validation.md](validation.md) | go-playground/validator 封装、`binding` tag、错误翻译 |
| [web.md](web.md) | gin 增强 Context、Wrap、中间件、CORS、HTTP Server |
| [routing.md](routing.md) | gin 路由增强：Route 链式、命名路由、路由权限码 Code、组级文档隐藏 Hidden、二进制响应/可选请求体文档、约束、Resource、Without、Build |
| [apidoc.md](apidoc.md) | API 文档：路由链文档元数据（二进制响应/可选请求体）、路由过滤（IncludePrefixes/ExcludePrefixes/组级 Hidden）、DTO 反射生成 OpenAPI 3.0.3、Scalar UI、docs:generate；`app.Options.Modules.APIDoc` 非 nil 时由 `app` 装配（已实现）；多文档（`Options.Docs` 多份 spec + Scalar 左上角切换，见文内「多文档」） |
| [database.md](database.md) | GORM 连接管理器、DSN、日志、迁移、Factory/Faker/Seeder |
| [schema.md](schema.md) | 自研 Schema 构建器（MySQL/PostgreSQL/SQLite） |
| [sql-dialect.md](sql-dialect.md) | 跨模块 SQL 方言适配器：`database.Dialect` 方言识别、标识符引用、占位符重写、能力判断（已实现） |
| [redis.md](redis.md) | go-redis v9 封装、连接管理器、锁、Lua/Script |
| [cache.md](cache.md) | Memory/Redis/File/Database 缓存驱动与驱动注册表 |
| [captcha.md](captcha.md) | 一次性人机验证：图片验证码（可读字体、可调干扰字符/干扰线）与行为验证码，答案存 cache（已实现） |
| [queue.md](queue.md) | Redis/Database 队列、Worker、重试、DLQ、事件回调 |
| [schedule.md](schedule.md) | cron 定时任务（6/5 段，秒级/分钟级）、Call/Job/Exec、分布式锁、同步/异步 |
| [auth.md](auth.md) | 可选 JWT Guard、Provider、Refresh Token、多 Guards（含数据库 `refresh_tokens` RefreshStore） |
| [policy.md](policy.md) | 可选资源级授权：`Policy` 策略 + `Gate` 判定、`Before` 全局钩子、HTTP `Require`/`RequireType` 中间件（已实现，阶段 35，T170–T172） |
| [cookie.md](cookie.md) | Cookie 普通/签名/加密读写、安全属性默认值、密钥轮换与服务端过期校验（已实现） |
| [session.md](session.md) | 可选服务端会话：Session ID Cookie、Memory/Database/Redis Store、Flash、ID 轮换（已实现） |
| [csrf.md](csrf.md) | 可选 CSRF 保护：基于签名 Cookie 的双提交校验、表单/请求头 token、Rotate（已实现） |
| [view.md](view.md) | 可选 html/template 视图引擎：点分视图名、独立编译布局 block、Render/Write（已实现） |
| [notification.md](notification.md) | 可选消息通知：频道化投递、站内消息收件箱（未读/已读/删除）、log 频道（已实现） |
| [event.md](event.md) | 可选事件分发：泛型监听、接口事件、顺序派发、ContinueOnError、队列监听（已实现） |
| [websocket.md](websocket.md) | 可选 WebSocket 连接与房间广播：基于 gorilla/websocket 的连接封装、心跳、慢客户端策略、Hub 房间广播（已实现） |
| [httpclient.md](httpclient.md) | 轻量出站 HTTP 客户端：net/http 便利封装、默认 10s 超时/可选幂等重试、JSON 便捷方法、Header/Query/Body 构建器、非 2xx `*Error` 与 debug 日志；不读 .env、不进入 app 装配（已实现，阶段 34，T166–T169） |
| [filesystem.md](filesystem.md) | 本地/S3 文件系统、多磁盘管理器、驱动注册表 |
| [console.md](console.md) | 自定义命令行与框架自带命令 |
| [app.md](app.md) | 单二进制应用骨架、框架 `app` 包的装配（`Options`/`App`/`Modules`/`New`/`Run`/`Package`）、示例结构（示例默认 SQLite/memory/database queue，无 Redis；可选模块由 `Options.Modules` 显式启用，`Packages` 仅自定义扩展；T84–T86 已实现） |
| [scaffold.md](scaffold.md) | 新项目脚手架：`gsf new`（默认完整版，`--mini` 最小骨架）、内置模板与生成规则（T84–T86 框架 `app` 装配改版已实现） |
| [make.md](make.md) | `gsf make` 代码生成（cobra CLI，已实现）：handler/service/repo/model/migration/job/task/command/seeder/factory/middleware |
| [build.md](build.md) | `gsf build` 编译与版本注入：项目根定位、`CGO_ENABLED=0`、交叉/多目标编译、产物命名、`-ldflags -X main.version`（已实现） |
| [utils.md](utils.md) | 业务工具包：`str` 字符串、`collection` 切片与 map、`cast` 类型转换、`datetime` 时间 |
| [manual.md](manual.md) | 用户开发者使用手册（设计，已实现）：以 `examples/` 为基础按模块、分功能编写教程与示例代码；全部内容页见 [`manual/README.md`](manual/README.md)（阶段 33，T159–T165 已完成） |

## 使用手册

- [用户开发者使用手册](manual/README.md)：按模块、按功能组织的开发者教程，包含快速开始、全部模块页面与 28 个示例/32 份设计文档的覆盖矩阵（阶段 33，T159–T165；阶段 35 后覆盖范围更新）。

## 配置参考

| 文档 | 用途 |
|---|---|
| [configuration.md](configuration.md) | 全部环境变量汇总：可复制的示例 `.env` 与逐项配置说明书 |

## 任务与验收

| 文档 | 用途 |
|---|---|
| [tasks.md](tasks.md) | 任务计划：执行规则、预留事项与最终验收门禁（阶段 0–42，T01–T186、T202–T209、T210–T213 已全部归档；当前无待开始/进行中任务） |
| [archive/tasks-completed.md](archive/tasks-completed.md) | 已完成阶段（0–42，T01–T186、T202–T209、T210–T213）的阶段总览、任务表与历史进度记录（只读） |
| [reviews/2026-12-22-tasks-review/review.md](reviews/2026-12-22-tasks-review/review.md) | `tasks.md` 任务规划、依赖链、周期与验收审查（只读快照） |
| [reviews/2026-12-24-websocket-plan/review.md](reviews/2026-12-24-websocket-plan/review.md) | websocket 模块设计与阶段 27 任务规划审查（只读快照） |
| [reviews/2026-12-24-websocket-review-fixes/review.md](reviews/2026-12-24-websocket-review-fixes/review.md) | 阶段 28 websocket 审查整改（T136–T146）修复结果复审（只读快照） |
| [reviews/2026-12-24-captcha-apidoc-plan/review.md](reviews/2026-12-24-captcha-apidoc-plan/review.md) | captcha 与 apidoc 模块设计、阶段 29–30 任务规划审查（只读快照） |
| [reviews/2026-12-24-manual-plan/review.md](reviews/2026-12-24-manual-plan/review.md) | 用户开发者使用手册设计、阶段 33 任务规划审查与修订（只读快照） |
| [reviews/2026-12-25-policy-plan/review.md](reviews/2026-12-25-policy-plan/review.md) | policy 模块设计、示例与阶段 35 任务规划审查（只读快照） |
| [reviews/2026-12-25-production-readiness/review.md](reviews/2026-12-25-production-readiness/review.md) | 全仓生产就绪度审查：配置、并发/生命周期、安全、性能、CLI/Scaffold 与文档一致性（只读快照） |
| [reviews/2026-12-25-production-readiness-recheck/review.md](reviews/2026-12-25-production-readiness-recheck/review.md) | 生产就绪度审查独立复核：正式问题清单、误报排除、新增遗漏风险与历史任务验收复核（只读快照） |

## 使用约定

- **一个事实只在上述文档中的一处维护**：未完成任务的顺序与状态只在 `tasks.md`，已完成阶段归档在 `archive/tasks-completed.md`（只读，阶段完成后整段迁入，`tasks.md` 不保留已完成任务表）；配置键/默认值的权威定义在对应模块的 `*.md`，`configuration.md` 仅作面向使用者的汇总速查（可复制示例与导航，逐项语义以模块文档为准）。
- 设计文档按 `tasks.md` 逐模块确认：首个任务开工前改为 `已确认`，模块实现完成后改为 `已实现`。
- 新文档/新模块完成后，先挂到本索引，再在 `tasks.md` 增加稳定 ID 的任务；除 `reviews/<YYYY-MM-DD>-<主题>/` 只读快照外，不新建按日期/批次命名的目录。
