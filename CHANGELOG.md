# Changelog

本项目的所有重要变更记录于此。

## 1.0.0 - 2026-12-22

首个完整版本：16 个框架模块与单二进制 app 示例全部实现。

### 新增

- **配置**：`config.Env` 读取真实环境变量与 `.env`（真实环境变量优先、后传文件覆盖先传、缺失忽略）、类型化取值、`Require`、`List`、`Group` 前缀视图、错误聚合且不泄露值；`config.AppFromEnv` 读取 `APP_*` 全局配置并归一 `PRC`→`Asia/Shanghai`。
- **日志**：基于 `slog` 的 `logging` 配置、`New`、console/file 输出、`daily`/`single` 模式、按配置时区跨天切分与保留清理、`Into`/`From` 上下文传递。
- **国际化与校验**：`i18n.Translator` 消息注册、回退、`Accept-Language` 解析与占位符；`validation.Validator` 集成 go-playground/validator、`binding` tag、json 字段名、内置 `mobile`/`id_card`、自定义规则与中英文错误消息、`InstallGin`/`Translate`。
- **Web 与路由**：`web.Context`、`BizError`、`Wrap`/`WrapWith`/`WrapMiddleware` 统一响应封套与错误分类；内置 `Recovery`/`RequestID`/`AccessLog`/`BodyLimit`/`Timeout`/`Locale` 中间件、CORS 与 `web.Server` 优雅停机；`routing.New`/`Engine`/`RouterGroup`/`Route` 链式注册、命名路由、参数约束、`Timeout`/`Without`、`Resource`、`Fallback`、404/405 与 `URL` 生成。
- **数据库**：多连接 `database.Manager`、统一 `DB_*` 配置与 DSN 生成、纯 Go SQLite、gorm slog 日志适配、`APP_DEBUG` 参数规则、时区 `NowFunc`/会话时区；三方言 `database.Schema` 建表与变更校验、`database.Migrate`/`Rollback`/`MigrateStatus`；Faker、泛型 `Factory[T]` 与 `Seeder`。
- **Redis / Cache**：`redis.Manager` 多连接与 standalone/sentinel/cluster 模式、客户端封装、`ErrNotFound`、`Scan`、`GetJSON`/`SetJSON`、`Lock`/Lua `Eval`/`Script`；`cache.Cache` 驱动注册表、Memory/Redis/File 驱动、泛型 `Get/Put/Pull/Remember`、singleflight、原子能力与前缀清理。
- **队列**：驱动注册表（内置 Redis/Database）、作业注册与 `Envelope`/32hex ID、`Dispatch`/`Bulk`、Worker 重试/超时/DLQ/心跳/租约、成功失败重试死信事件回调、Redis Lua 驱动与 Database 条件更新驱动、`RetryDeadLetters`。
- **定时任务**：5 段 cron 解析与快捷频率、环境/条件约束、`Call`/`Job`/`Exec`、异步/同步执行、钩子、超时/panic 恢复、Redis 分钟抢占与 `WithoutOverlapping` 分布式锁。
- **认证**：可选 `auth.JWT[U]`（HS256 access token）、`Provider`/`GORMProvider`、bcrypt 密码 Helper、一次性 refresh token 与 Memory/Redis `RefreshStore`、`IssuePair`/`Refresh`/`Revoke`、多 Guards claim 隔离与鉴权中间件。
- **文件系统**：多磁盘 `filesystem.Manager`、local 驱动原子写与路径校验、列表/目录操作、S3 驱动上传/下载/流/复制/移动/删除与临时 URL、驱动注册表。
- **命令行**：`console.Application` 注册校验、`help`/`list`/`--version`、flag 解析与退出码映射、表格输出；`console/commands` 提供 `serve`、`route:list`、`db:migrate`/`db:migrate:rollback`/`db:migrate:status`/`db:seed`、`queue:work`、`schedule:run`/`schedule:work`。
- **应用装配**：`examples/app` 单二进制示例与 `application.Options`/`Package`/`CommandPackage` 装配、显式外部模块列表、手动 JWT 注入示例、最小 `.env.example`、HTTP/DB/Queue/Schedule/认证可选集成测试与真实二进制 E2E 测试。

### 修复

- `routing.New` 在创建 gin 引擎前设置 gin 模式，避免 `APP_DEBUG=false` 时 CLI 输出混入 `[GIN-debug]` 警告。

### 升级须知

- 初始版本，无需从旧版本迁移。
- 需要 Go 1.27.3；SQLite 使用纯 Go 驱动，`CGO_ENABLED=0` 可构建和测试。
- 配置遵循最小化原则：真实环境变量优先于 `.env`，其余键使用默认值；完整键与默认值见 `docs/` 对应模块文档。
- `JWT_*` 仅在业务代码手动接入 `auth` 时读取；不需要认证的系统无需配置 `JWT_SECRET`。
- 部署前请替换示例中的 `JWT_SECRET` 等占位值。
