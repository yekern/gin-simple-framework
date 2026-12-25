# 用户开发者使用手册

> 状态：已实现｜日期：2026-12-25
> 设计文档：[docs/manual.md](../manual.md)｜配置参考：[configuration.md](../configuration.md)

按模块、按功能组织的开发者教程：每个模块一页，页内给出可复制代码、运行命令与预期输出。配置键、默认值与接口契约以各模块设计文档和 [`configuration.md`](../configuration.md) 为准，手册只引用、不抄写。

## 分组导航

### 入门

- [快速开始](getting-started.md)：安装 `gsf`、创建项目、编译与版本注入、运行示例、单二进制角色。

### 基础

- [config](config.md)：环境变量与 `.env`、类型化读取、前缀分组、错误聚合、全局 `APP_*`。
- [logging](logging.md)：基于 `slog` 的日志初始化、文本/JSON、console/文件、daily/single 与 context 传递。
- [i18n](i18n.md)：Go map 消息表、占位符、回退、`Accept-Language` 与 context locale。
- [validation](validation.md)：`binding` tag 校验、自定义规则、错误翻译、web/routing 接入。

### HTTP

- [http](http.md)：统一封套、校验、中间件、CORS、资源路由、Without/Fallback、HTTP Server。
- [routing](routing.md)：路由组、约束、命名路由/URL、资源路由、Timeout、Match、原始路由、Build。
- [apidoc](apidoc.md)：路由文档元数据、OpenAPI 3.0.3、Scalar UI、多文档切换（`Options.Docs`）、`docs:generate`。
- [httpclient](httpclient.md)：出站 HTTP 客户端构造选项、JSON 便捷方法、Request 构建器、幂等重试、非 2xx 错误。

### 数据

- [database](database.md)：多连接、迁移、Schema 构建器、SQL 方言适配器、Factory/Faker/Seeder、DB 命令。
- [redis](redis.md)：连接管理（standalone/sentinel/cluster）、常用命令与 key 前缀、分布式锁、Lua、日志 Hook。
- [filesystem](filesystem.md)：local/S3 驱动、多磁盘、流式读写、目录遍历、自定义驱动注册。
- [cache](cache.md)：驱动选择与注册、泛型读写、Remember、原子操作、前缀清理。
- [queue](queue.md)：作业定义与派发、Worker、重试与死信、事件回调、驱动与 database 接线。
- [schedule](schedule.md)：Call/Job/Exec、频率与约束、异步/同步模式、超时钩子、分布式锁。

### 安全

- [auth](auth.md)：JWT Guard、Provider、RefreshStore 三种实现、多 Guard、中间件与当前用户。
- [policy](policy.md)：资源级授权、`Policy[U,R]` 策略、`Gate` 判定、`Before` 全局钩子、`Require`/`RequireType` 路由中间件。
- [cookie](cookie.md)：普通/签名/加密 Cookie、密钥轮换、安全属性与删除。
- [session](session.md)：服务端会话、Memory/Database/Redis Store、Flash、ID 轮换与销毁。
- [csrf](csrf.md)：签名 Cookie 双提交保护、表单/请求头 token、Rotate。
- [captcha](captcha.md)：图片验证码与行为验证码、一次性校验、缓存存储与配置。

### 扩展

- [websocket](websocket.md)：连接升级、文本/JSON 读写、心跳、慢客户端、房间广播与关闭。
- [event](event.md)：精确/接口监听、ContinueOnError、队列监听与监听器元数据。
- [notification](notification.md)：频道注册、站内消息收件箱、日志频道与异步发送。
- [view](view.md)：点分视图名、布局 block 独立编译、go:embed 与直接写 HTML。

### 工具与骨架

- [console](console.md)：命令定义与注册、参数/flag、退出码、内置帮助与框架自带命令。
- [make](make.md)：11 类代码生成器、子包路径、迁移推导、只创建新文件与注册提示。
- [utils](utils.md)：`str` 字符串、`collection` 切片与 map、`cast` 严格转换、`datetime` 时间。
- [app](app.md)：`Options` 装配、显式 `Options.Modules`、单二进制角色、JWT 手动接入与自定义扩展。

## 页面索引与覆盖矩阵

矩阵覆盖全部 28 个示例目录与 32 份模块设计文档。设计文档已存在，直接链接。

| 示例目录 | 手册页 | 设计文档 | 备注 |
|---|---|---|---|
| `examples/config/` | [config.md](config.md) | [config.md](../config.md) | 基础配置 |
| `examples/logging/` | [logging.md](logging.md) | [logging.md](../logging.md) | 日志 |
| `examples/i18n/` | [i18n.md](i18n.md) | [i18n.md](../i18n.md) | 多语言 |
| `examples/validation/` | [validation.md](validation.md) | [validation.md](../validation.md) | 校验与翻译 |
| `examples/app/` | [getting-started.md](getting-started.md)（骨架入门）、[app.md](app.md) | [app.md](../app.md)、[scaffold.md](../scaffold.md)、[build.md](../build.md) | 单二进制骨架；`scaffold.md`/`build.md` 映射到入门与 `make.md` |
| `examples/make/` | [getting-started.md](getting-started.md)（脚手架）、[make.md](make.md) | [make.md](../make.md)、[scaffold.md](../scaffold.md)、[build.md](../build.md) | 生成物汇总 |
| `examples/http/` | [http.md](http.md) | [web.md](../web.md) | `web.md` 拆为 `http.md` 与 `routing.md` |
| `examples/routing/` | [routing.md](routing.md) | [routing.md](../routing.md)、[web.md](../web.md) | 路由 |
| `examples/apidoc/` | [apidoc.md](apidoc.md) | [apidoc.md](../apidoc.md) | API 文档 |
| `examples/httpclient/` | [httpclient.md](httpclient.md) | [httpclient.md](../httpclient.md) | 出站 HTTP 客户端 |
| `examples/database/` | [database.md](database.md) | [database.md](../database.md)、[schema.md](../schema.md)、[sql-dialect.md](../sql-dialect.md) | `schema.md`/`sql-dialect.md` 映射到 `database.md` |
| `examples/redis/` | [redis.md](redis.md) | [redis.md](../redis.md) | 需要本机 Redis |
| `examples/cache/` | [cache.md](cache.md) | [cache.md](../cache.md) | 缓存 |
| `examples/queue/` | [queue.md](queue.md) | [queue.md](../queue.md) | 需要本机 Redis |
| `examples/schedule/` | [schedule.md](schedule.md) | [schedule.md](../schedule.md) | 定时任务 |
| `examples/filesystem/` | [filesystem.md](filesystem.md) | [filesystem.md](../filesystem.md) | 文件系统 |
| `examples/auth/` | [auth.md](auth.md) | [auth.md](../auth.md) | 需要本机 Redis |
| `examples/policy/` | [policy.md](policy.md) | [policy.md](../policy.md) | 资源级授权（Policy + Gate） |
| `examples/cookie/` | [cookie.md](cookie.md) | [cookie.md](../cookie.md) | Cookie |
| `examples/session/` | [session.md](session.md) | [session.md](../session.md) | 会话 |
| `examples/csrf/` | [csrf.md](csrf.md) | [csrf.md](../csrf.md) | CSRF |
| `examples/captcha/` | [captcha.md](captcha.md) | [captcha.md](../captcha.md) | 人机验证 |
| `examples/websocket/` | [websocket.md](websocket.md) | [websocket.md](../websocket.md) | WebSocket |
| `examples/event/` | [event.md](event.md) | [event.md](../event.md) | 事件 |
| `examples/notification/` | [notification.md](notification.md) | [notification.md](../notification.md) | 通知 |
| `examples/view/` | [view.md](view.md) | [view.md](../view.md) | 视图 |
| `examples/console/` | [console.md](console.md) | [console.md](../console.md) | 命令行 |
| `examples/utils/` | [utils.md](utils.md) | [utils.md](../utils.md) | 工具包 |

## 写作约定

- 每个手册页使用同一模板：`## 能做什么`、`## 运行前准备`、`## 快速开始`、至少一个 `## 功能：<名称>`、`## 常见问题`、`## 相关链接`；页首写 `> 状态：已实现｜日期：YYYY-MM-DD`。
- 每页至少引用一个可访问的 `examples/` 路径；代码片段摘自 `examples/` 当前代码，可复制编译。
- 运行约定：有 `.env.example` 的示例在示例目录内执行 `cp .env.example .env`，运行后删除临时 `.env`；不要在仓库根目录用 `go run ./examples/<module>`。没有 `.env.example` 的示例直接在该目录运行。
- 成功判定同时检查预期输出与无异常 `level=ERROR`，不能只看退出码 0。已知例外：`examples/queue` 首次 Redis Lua 脚本缓存回退的 `NOSCRIPT No matching script` 日志。
- 配置键、默认值、错误码与接口契约只链接到对应设计文档与 [`configuration.md`](../configuration.md)，不在手册重复维护。
