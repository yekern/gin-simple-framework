# 配置总览（示例配置与配置说明书）

> 状态：已实现｜日期：2026-12-24
> 模块装配：核心模块始终装配；可选模块由 `app.Options.Modules` 显式声明（`Database`/`Redis`/`Cache`/`Queue`/`Filesystem` 布尔开关，`APIDoc`/`WebSocket` 非 nil），启用后才读取对应 `*_*` 环境变量（详见 [app.md](app.md)「显式模块装配（Options.Modules）」）
> 作用：汇总全部可配置环境变量，提供一份可直接复制的示例配置与逐项说明
> 权威来源：各键的详细行为、校验与验收以对应模块设计文档为准（每节附链接）

## 1. 加载规则

- 配置来自真实环境变量与 `.env` 文件：**真实环境变量优先于 `.env`**；`NewEnv` 传入多个文件时后传覆盖先传；文件不存在忽略。
- 显式空串算「已设置」：字符串键得到 `""`；类型化键（bool/int/duration）解析失败会记入 `env.Err()` 并回退默认值。
- 校验分两阶段：**读取/解析与 `ConfigFromEnv` 语义错误**（类型解析失败、`HTTP_*_TIMEOUT` 非正、`HTTP_BODY_LIMIT` 负值、`CORS_*` 负 `MaxAge`/`*`+credentials/非法来源、开启 `CORS_ALLOW_WILDCARD` 时的多通配、`WEBSOCKET_*` 非法来源/非正时长、`API_DOCS_*` 非法路径或 UI、缺失必填键等）记入 `env.Err()`（回退默认值或保留值供校验拒绝）；**其余 `Open`/`New`/`Validate` 语义错误**（未知驱动、连接缺失、跨字段冲突、表名/队列名约束等）由组件返回 error，在装配阶段让启动失败或首次使用时返回。
- 所有阶段一错误在启动时通过 `env.Err()` 统一检查（`app.New` 检查；其中 `CORS_*` 语义错误在 `Options.Packages.Configure` 与内置模块装配之前即失败）；阶段二错误由对应组件返回 error。错误消息只含键名，不含敏感值。
- 类型格式：
  - `bool`：`true`/`false`（也接受 `1/0`、`t/f` 等 Go `strconv.ParseBool` 形式）
  - `int`：十进制整数
  - `duration`：Go duration 字符串，如 `500ms`、`10s`、`2m`、`1h`、`168h`（**没有 `d` 单位**）
  - `list`：逗号分隔，自动去空白与空项
- `APP_DEBUG` 是唯一调试开关（gin 模式/错误详情、gorm SQL/参数值、redis 命令 debug）；`LOG_LEVEL` 是独立的最低日志级别，不随 `APP_DEBUG` 改变。
- 可选模块按 `Options.Modules` 显式启用：未启用的模块不读取、不校验对应 env（残留 `DB_*`/`REDIS_*`/`CACHE_*`/`QUEUE_*`/`FILESYSTEM_*`/`API_DOCS_*`/`WEBSOCKET_*` 键被忽略），`App` 字段为 nil 且不注册对应命令；启用后读取对应 env（缺失键取默认值，非法值或缺失必填项启动失败）。依赖不隐式启用：Cache/Queue 选 `redis` 驱动要求 `Modules.Redis`，选 `database` 驱动要求 `Modules.Database`。`JWT_*`、`COOKIE_*`、`SESSION_*`、`VIEW_PATH`、`NOTIFICATION_*`、`CAPTCHA_*` 仅在业务代码手动接入 `auth`/`cookie`/`session`/`view`/`notification`/`captcha` 时读取；判定规则见 [app.md](app.md)「显式模块装配（Options.Modules）」。
- 独立出站客户端 `httpclient` 只使用代码选项（`WithTimeout`/`WithRetry`/`WithLogger`），不读取任何 `HTTP_CLIENT_*` 配置环境变量（无 `ConfigFromEnv`），也不进入 `app.Options.Modules` 装配；底层 `net/http` 的代理环境变量（`HTTP_PROXY`/`HTTPS_PROXY` 等）行为见 [httpclient.md](httpclient.md) 手动接入说明。
- 多连接/多磁盘（DB/Redis/Filesystem）：不设 `*_CONNECTIONS`/`FILESYSTEM_DISKS` 时为单个 `default`；设置后列表第一项为默认，每个命名实例继承公共 `*_*` 再应用 `*_<NAME>_*` 覆盖。
- 旧键 `HTTP_ADDR` 已在 1.3.0 拆分为 `HTTP_HOST` + `HTTP_PORT`，不再读取。

## 2. 汇总示例配置

可直接复制为 `.env`，按需修改；完整键说明见第 3 节。env 键本身不再启用模块：可选模块须在 `app.Options.Modules` 显式启用，未启用时残留旧键会被忽略。

> 注释说明：`CACHE_DRIVER`/`FILESYSTEM_DRIVER` 只选择驱动；这些配置只在 `app.Options.Modules` 启用对应模块后才被读取；选 `redis` 驱动须同时启用 `Modules.Redis`，选 `database` 驱动须同时启用 `Modules.Database`（不隐式启用）。

```dotenv
# ===== 全局 APP =====
APP_NAME=my-app
APP_ENV=production
APP_DEBUG=false
APP_TIMEZONE=Asia/Shanghai
APP_LOCALE=zh-CN
APP_FALLBACK_LOCALE=en

# ===== HTTP 服务 =====
HTTP_HOST=
HTTP_PORT=8080
HTTP_READ_HEADER_TIMEOUT=10s
HTTP_READ_TIMEOUT=30s
HTTP_IDLE_TIMEOUT=2m
HTTP_SHUTDOWN_TIMEOUT=10s
HTTP_BODY_LIMIT=1048576
HTTP_TRUSTED_PROXIES=

# ===== CORS（CORS_ALLOWED_ORIGINS 为空即关闭） =====
CORS_ALLOWED_ORIGINS=
CORS_ALLOWED_METHODS=GET,POST,PUT,PATCH,DELETE,OPTIONS,HEAD
CORS_ALLOWED_HEADERS=Origin,Content-Type,Accept,Authorization,X-Request-ID
CORS_EXPOSED_HEADERS=
CORS_ALLOW_CREDENTIALS=false
CORS_MAX_AGE=12h
CORS_ALLOW_WILDCARD=false

# ===== 日志 =====
LOG_LEVEL=info
LOG_FORMAT=text
LOG_CONSOLE=true
LOG_MODE=daily
LOG_FILE=storage/logs/app.log
LOG_RETENTION_DAYS=14

# ===== 数据库（在 Options.Modules.Database=true 时读取；mysql/postgres 必须设置 DB_DATABASE） =====
DB_DRIVER=mysql
DB_HOST=127.0.0.1
DB_PORT=3306
DB_USER=root
DB_PASSWORD=
DB_DATABASE=app
DB_CHARSET=utf8mb4
# DB_SSLMODE=disable
DB_MAX_OPEN_CONNS=25
DB_MAX_IDLE_CONNS=5
DB_CONN_MAX_LIFETIME=30m
DB_SLOW_THRESHOLD=200ms

# ===== Redis（在 Options.Modules.Redis=true 时读取；sentinel/cluster 用 REDIS_ADDRS / REDIS_MASTER_NAME） =====
REDIS_MODE=standalone
REDIS_HOST=127.0.0.1
REDIS_PORT=6379
REDIS_USERNAME=
REDIS_PASSWORD=
REDIS_DB=0
REDIS_PREFIX=
REDIS_POOL_SIZE=10
REDIS_DIAL_TIMEOUT=5s
REDIS_READ_TIMEOUT=3s
REDIS_WRITE_TIMEOUT=3s
REDIS_SLOW_THRESHOLD=50ms

# ===== 缓存 =====
CACHE_DRIVER=memory
# 不设置 CACHE_PREFIX 时取 APP_NAME；显式留空表示不加前缀
# CACHE_PREFIX=
# 未设置或留空时使用对应管理器默认连接
CACHE_REDIS_CONNECTION=
CACHE_FILE_PATH=storage/cache
CACHE_DB_CONNECTION=
CACHE_DB_TABLE=cache_entries

# ===== 队列 =====
QUEUE_DRIVER=redis
QUEUE_NAME=default
# 未设置或留空时使用对应管理器默认连接
QUEUE_REDIS_CONNECTION=
QUEUE_DB_CONNECTION=
QUEUE_DB_TABLE=queue_jobs
QUEUE_MAX_ATTEMPTS=3
QUEUE_TIMEOUT=60s
QUEUE_BACKOFF=10s
QUEUE_DLQ=failed
QUEUE_POLL_INTERVAL=1s

# ===== 定时任务 =====
SCHEDULE_TIMEOUT=0s
SCHEDULE_WORK_DIR=.
SCHEDULE_LOCK_PREFIX=schedule

# ===== 认证 JWT（仅业务手动接入 auth 时读取） =====
JWT_SECRET=change-me-to-a-long-random-secret-at-least-32-bytes
JWT_ISSUER=my-app
JWT_TTL=2h
JWT_REFRESH_TTL=168h

# ===== Cookie（仅业务手动接入 cookie 时读取） =====
COOKIE_KEY=change-me-to-a-long-random-secret-at-least-32-bytes
COOKIE_PREVIOUS_KEYS=
COOKIE_PATH=/
COOKIE_DOMAIN=
COOKIE_SECURE=false
COOKIE_HTTP_ONLY=true
COOKIE_SAMESITE=lax

# ===== Session（仅业务手动接入 session 时读取；不进入 app 装配） =====
SESSION_DRIVER=database
SESSION_LIFETIME=2h
SESSION_COOKIE=session
SESSION_DB_CONNECTION=
SESSION_DB_TABLE=sessions
SESSION_REDIS_CONNECTION=

# ===== 视图（仅业务手动接入 view 时读取；不进入 app 装配） =====
VIEW_PATH=resources/views

# ===== 通知站内消息（仅业务手动接入 notification 时读取；不进入 app 装配） =====
NOTIFICATION_DB_CONNECTION=
NOTIFICATION_DB_TABLE=notifications

# ===== WebSocket（app.Options.Modules.WebSocket 非 nil 时装配；也可手动接入） =====
WEBSOCKET_ALLOWED_ORIGINS=
WEBSOCKET_READ_LIMIT=65536
WEBSOCKET_HANDSHAKE_TIMEOUT=10s
WEBSOCKET_WRITE_TIMEOUT=10s
WEBSOCKET_PING_INTERVAL=30s
WEBSOCKET_PONG_WAIT=60s
WEBSOCKET_SEND_BUFFER=64
WEBSOCKET_SHUTDOWN_TIMEOUT=5s

# ===== 验证码（仅业务手动接入 captcha 时读取；不进入 app 装配） =====
CAPTCHA_MODE=image
CAPTCHA_TYPE=digit
CAPTCHA_LENGTH=4
CAPTCHA_WIDTH=120
CAPTCHA_HEIGHT=40
CAPTCHA_NOISE_COUNT=0
CAPTCHA_LINES=none
CAPTCHA_BEHAVIOR_TYPE=slide
CAPTCHA_TOLERANCE=5
CAPTCHA_TTL=120s

# ===== API 文档（在 Options.Modules.APIDoc 非 nil 时读取并装配；未启用不读取） =====
API_DOCS_PATH=/docs
API_DOCS_SPEC_PATH=/openapi.json
API_DOCS_UI=scalar
API_DOCS_SCALAR_JS_URL=https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.88.2/dist/browser/standalone.js

# ===== 文件系统 =====
FILESYSTEM_DRIVER=local
FILESYSTEM_ROOT=storage/app
FILESYSTEM_URL=
FILESYSTEM_PREFIX=
FILESYSTEM_BUCKET=
FILESYSTEM_REGION=us-east-1
FILESYSTEM_ENDPOINT=
FILESYSTEM_ACCESS_KEY_ID=
FILESYSTEM_SECRET_ACCESS_KEY=
FILESYSTEM_PATH_STYLE=false

# ===== 多连接/多磁盘示例（默认注释；需要时取消注释并补齐每个命名实例） =====
# DB_CONNECTIONS=main,read
# DB_MAIN_DRIVER=mysql
# DB_MAIN_DATABASE=app
# DB_MAIN_HOST=127.0.0.1
# DB_READ_DRIVER=mysql
# DB_READ_DATABASE=app_read
# DB_READ_HOST=127.0.0.1
#
# REDIS_CONNECTIONS=cache,queue
# REDIS_CACHE_DB=1
# REDIS_QUEUE_DB=2
#
# FILESYSTEM_DISKS=public,s3
# FILESYSTEM_PUBLIC_DRIVER=local
# FILESYSTEM_PUBLIC_ROOT=storage/public
# FILESYSTEM_S3_DRIVER=s3
# FILESYSTEM_S3_BUCKET=my-bucket
# FILESYSTEM_S3_REGION=us-east-1
#
# 按 guard 覆盖 JWT（示例 guard 名 admin）：
# JWT_ADMIN_SECRET=change-me-to-another-secret-at-least-32-bytes
# JWT_ADMIN_TTL=1h
```

## 3. 配置说明书

### 3.1 全局 `APP_*`

权威细节见 [config.md](config.md)。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `APP_NAME` | string | `app` | 应用名；console 显示、`JWT_ISSUER` 回退、`CACHE_PREFIX` 回退 |
| `APP_ENV` | string | `production` | 环境名；`schedule` 的 `Environments` 约束匹配 |
| `APP_DEBUG` | bool | `false` | 唯一调试开关：gin 模式/错误详情、gorm SQL 与参数、redis 命令 debug；不改变 `LOG_LEVEL` |
| `APP_TIMEZONE` | string | `Asia/Shanghai` | 全局时区（`PRC` 归一为 `Asia/Shanghai`）；日志切割、gorm `NowFunc`/会话时区、schedule 调度均使用它 |
| `APP_LOCALE` | string | `zh-CN` | i18n 默认语言 |
| `APP_FALLBACK_LOCALE` | string | `en` | i18n 回退语言 |

### 3.2 HTTP 服务 `HTTP_*`

权威细节见 [web.md](web.md)。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `HTTP_HOST` | string | 空（所有网卡） | 监听主机；IPv6 直接写 `::1`，框架用 `net.JoinHostPort` 自动加方括号 |
| `HTTP_PORT` | int | `8080` | 监听端口，范围 `0–65535`；`0` 由系统分配；非法值记入 `env.Err()` 并回退 `8080` |
| `HTTP_READ_HEADER_TIMEOUT` | duration | `10s` | 读取请求头超时；`0` 或负值记入 `env.Err()`（`must be positive`）并回退默认 |
| `HTTP_READ_TIMEOUT` | duration | `30s` | 读取完整请求（含请求体）超时；`0` 或负值记入 `env.Err()`（`must be positive`）并回退默认 |
| `HTTP_IDLE_TIMEOUT` | duration | `2m` | keep-alive 空闲超时；`0` 或负值记入 `env.Err()`（`must be positive`）并回退默认 |
| `HTTP_SHUTDOWN_TIMEOUT` | duration | `10s` | 优雅停机等待在途请求的最长时间；超时强制关闭；`0` 或负值记入 `env.Err()`（`must be positive`）并回退默认 |
| `HTTP_BODY_LIMIT` | int64 | `1048576` | 请求体上限（字节）；`0` 禁用，负值/非法值记入 `env.Err()` 并回退默认；`app.New` 默认根链挂 `web.BodyLimit` |
| `HTTP_TRUSTED_PROXIES` | list | 空（不信任代理） | gin `TrustedProxies`，如 `10.0.0.0/8,127.0.0.1/32` |

> 监听地址 = `HTTP_HOST` + `HTTP_PORT` 拼接（默认 `:8080`）。`HTTP_ADDR` 已移除。四个超时键的 `0` 或负值都会被 `ServerConfigFromEnv` 记为 `must be positive` 并回退默认；直接构造 `web.ServerConfig` 传给 `NewServer` 时原样写入、不再静默替换零值：`ReadHeaderTimeout`/`ReadTimeout`/`IdleTimeout` 的 `0` 表示该超时不启用，`ShutdownTimeout` 的 `0` 表示停机时立即强制关闭。`WriteTimeout` 无配置键，需要时通过嵌入的 `http.Server` 字段设置。

### 3.3 CORS `CORS_*`

权威细节见 [web.md](web.md)。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `CORS_ALLOWED_ORIGINS` | list | 空（关闭 CORS） | 允许的来源；`*` 表示所有来源（不能与 `CORS_ALLOW_CREDENTIALS=true` 同用）；非法来源、`*`+credentials 或开启 `CORS_ALLOW_WILDCARD` 时的多个通配记入 `env.Err()`（键名 `CORS_ALLOWED_ORIGINS`） |
| `CORS_ALLOWED_METHODS` | list | `GET,POST,PUT,PATCH,DELETE,OPTIONS,HEAD` | 允许的方法，自动转大写 |
| `CORS_ALLOWED_HEADERS` | list | `Origin,Content-Type,Accept,Authorization,X-Request-ID` | 允许的请求头 |
| `CORS_EXPOSED_HEADERS` | list | 空 | 暴露给浏览器的响应头 |
| `CORS_ALLOW_CREDENTIALS` | bool | `false` | 是否允许携带凭据 |
| `CORS_MAX_AGE` | duration | `12h` | 预检结果缓存时间；`0` 不缓存；负数记入 `env.Err()`（键名 `CORS_MAX_AGE`）并保留该值供 `Validate`/`CORS` 拒绝 |
| `CORS_ALLOW_WILDCARD` | bool | `false` | 允许 `https://*.example.com` 这类子域通配 |

> `CORSConfigFromEnv` 把上述语义错误写入 `env.Err()`（错误文本带 `CORS_*` 键名）并保留非法配置供 `CORSConfig.Validate`/`web.CORS` 继续拒绝；`Validate`/`web.CORS` 对直接构造配置的校验行为不变。`app.New` 在调用 `Options.Packages.Configure`/`Init` 与装配内置模块之前因这些 `env.Err` 错误返回，不会创建模块资源。

### 3.4 日志 `LOG_*`

权威细节见 [logging.md](logging.md)；时区读 `APP_TIMEZONE`。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `LOG_LEVEL` | string | `info` | `debug`/`info`/`warn`/`error`，大小写不敏感；独立于 `APP_DEBUG` |
| `LOG_FORMAT` | string | `text` | `text` 或 `json` |
| `LOG_CONSOLE` | bool | `true` | 输出到 stdout |
| `LOG_MODE` | string | `daily` | `daily` 按天切割；`single` 单一日志文件 |
| `LOG_FILE` | string | `storage/logs/app.log` | `daily` 为文件名前缀（生成 `app-YYYY-MM-DD.log`）；`single` 为完整路径；设空串关闭文件输出 |
| `LOG_RETENTION_DAYS` | int | `14` | `daily` 保留天数；`0` 不清理；负数报错 |

### 3.5 数据库 `DB_*`

权威细节见 [database.md](database.md)；时区与调试读 `APP_TIMEZONE`/`APP_DEBUG`。仅在 `app.Options.Modules.Database=true` 时由 `app.New` 读取；启用后无任何 `DB_*` 键会因无可打开连接而启动失败。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `DB_CONNECTIONS` | list | 空（单连接 `default`） | 要初始化的命名连接列表；第一个为默认连接 |
| `DB_DRIVER` | string | `mysql` | `mysql` / `postgres` / `sqlite` |
| `DB_HOST` | string | `127.0.0.1` | mysql/postgres 主机 |
| `DB_PORT` | int | `3306`（mysql）/ `5432`（postgres） | 连接端口 |
| `DB_USER` | string | `root`（mysql）/ `postgres`（postgres） | 用户名 |
| `DB_PASSWORD` | string | 空 | 密码；不出现在错误与日志中 |
| `DB_DATABASE` | string | mysql/postgres 必填；sqlite 单连接默认 `storage/database.sqlite` | 数据库名；sqlite 为文件路径或 `:memory:`/URI |
| `DB_CHARSET` | string | `utf8mb4` | 仅 mysql |
| `DB_SSLMODE` | string | `disable` | 仅 postgres |
| `DB_MAX_OPEN_CONNS` | int | `25` | 最大打开连接数 |
| `DB_MAX_IDLE_CONNS` | int | `5` | 最大空闲连接数 |
| `DB_CONN_MAX_LIFETIME` | duration | `30m` | 连接最长存活时间 |
| `DB_SLOW_THRESHOLD` | duration | `200ms` | 慢 SQL 阈值；普通 SQL 仅在 `APP_DEBUG=true` 时以 debug 记录 |

> 多连接：设置 `DB_CONNECTIONS=main,read` 后，每个连接用 `DB_<NAME>_<KEY>` 覆盖，例如 `DB_MAIN_HOST`、`DB_READ_DATABASE`；未显式设置的项继承公共 `DB_*`。`mysql`/`postgres` 的 `DB_DATABASE` 为必填（缺失记入 `env.Err()`），`sqlite` 默认 `storage/database.sqlite`。

### 3.6 Redis `REDIS_*`

权威细节见 [redis.md](redis.md)；调试读 `APP_DEBUG`。仅在 `app.Options.Modules.Redis=true` 时由 `app.New` 读取（无键时使用默认 standalone 配置）。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `REDIS_CONNECTIONS` | list | 空（单连接 `default`） | 命名连接列表；第一个为默认连接 |
| `REDIS_MODE` | string | `standalone` | `standalone` / `sentinel` / `cluster` |
| `REDIS_HOST` | string | `127.0.0.1` | 仅 standalone |
| `REDIS_PORT` | int | `6379` | 仅 standalone |
| `REDIS_ADDRS` | list | 空 | sentinel/cluster 必填，`host:port` 列表 |
| `REDIS_MASTER_NAME` | string | 空 | sentinel 必填 |
| `REDIS_USERNAME` | string | 空 | ACL 用户名 |
| `REDIS_PASSWORD` | string | 空 | 密码；不出现在错误与日志中 |
| `REDIS_DB` | int | `0` | 逻辑库；cluster 必须为 `0` |
| `REDIS_PREFIX` | string | 空 | 该连接 key 前缀 |
| `REDIS_POOL_SIZE` | int | `10` | 连接池大小 |
| `REDIS_DIAL_TIMEOUT` | duration | `5s` | 建连超时 |
| `REDIS_READ_TIMEOUT` | duration | `3s` | 读超时 |
| `REDIS_WRITE_TIMEOUT` | duration | `3s` | 写超时 |
| `REDIS_SLOW_THRESHOLD` | duration | `50ms` | 慢命令阈值；普通命令仅在 `APP_DEBUG=true` 时以 debug 记录 |

> 多连接：`REDIS_CONNECTIONS=cache,queue` 后使用 `REDIS_<NAME>_<KEY>` 覆盖（如 `REDIS_CACHE_DB=1`、`REDIS_QUEUE_DB=2`），其余继承公共 `REDIS_*`。

### 3.7 缓存 `CACHE_*`

权威细节见 [cache.md](cache.md)。仅在 `app.Options.Modules.Cache=true` 时由 `app.New` 读取；默认 memory 无需额外配置，`redis`/`database` 驱动分别要求同时启用 `Modules.Redis`/`Modules.Database`。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `CACHE_DRIVER` | string | `memory` | `memory` / `redis` / `file` / `database` 或通过 `cache.RegisterDriver` 注册的自定义驱动名 |
| `CACHE_PREFIX` | string | 未设置时取 `APP_NAME`（为空再回退 `app`）；显式空串不加前缀 | 缓存 key 前缀；空前缀时 `ClearPrefix` 拒绝执行 |
| `CACHE_REDIS_CONNECTION` | string | 未设置或空串时取 `redis.Manager` 默认连接 | 仅 `driver=redis`：使用的 Redis 命名连接，显式非空名称按名称解析 |
| `CACHE_FILE_PATH` | string | `storage/cache` | 仅 `driver=file`：缓存目录，不存在自动创建 |
| `CACHE_DB_CONNECTION` | string | 未设置或空串时取 `database.Manager` 默认连接 | 仅 `driver=database`：使用的 database 命名连接（需先迁移缓存表），显式非空名称按名称解析 |
| `CACHE_DB_TABLE` | string | `cache_entries` | 仅 `driver=database`：缓存表名（只允许字母/数字/下划线且以字母或下划线开头） |

### 3.8 队列 `QUEUE_*`

权威细节见 [queue.md](queue.md)。仅在 `app.Options.Modules.Queue=true` 时由 `app.New` 读取；默认驱动 `redis` 要求同时启用 `Modules.Redis`，`database` 驱动要求同时启用 `Modules.Database`。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `QUEUE_DRIVER` | string | `redis` | `redis` / `database` 或通过 `queue.RegisterDriver` 注册的自定义驱动名 |
| `QUEUE_NAME` | string | `default` | 默认队列名（未指定队列且作业未设置队列时使用） |
| `QUEUE_REDIS_CONNECTION` | string | 未设置或空串时取 `redis.Manager` 默认连接 | 仅 `driver=redis`：使用的 Redis 命名连接，显式非空名称按名称解析 |
| `QUEUE_DB_CONNECTION` | string | 未设置或空串时取 `database.Manager` 默认连接 | 仅 `driver=database`：使用的数据库命名连接，显式非空名称按名称解析 |
| `QUEUE_DB_TABLE` | string | `queue_jobs` | 仅 `driver=database`：队列表名，只允许 `[A-Za-z_][A-Za-z0-9_]*`（字母或下划线开头，其余字母/数字/下划线） |
| `QUEUE_MAX_ATTEMPTS` | int | `3` | 默认最大尝试次数（含首次）；必须 ≥1 |
| `QUEUE_TIMEOUT` | duration | `60s` | 默认单次执行超时；必须 >0 |
| `QUEUE_BACKOFF` | duration | `10s` | 默认重试前等待；必须 ≥0 |
| `QUEUE_DLQ` | string | `failed` | 死信队列名；空串关闭死信；不能与 `QUEUE_NAME` 相同 |
| `QUEUE_POLL_INTERVAL` | duration | `1s` | worker 空闲轮询间隔；必须 >0 |

### 3.9 定时任务 `SCHEDULE_*`

权威细节见 [schedule.md](schedule.md)；时区与环境读 `APP_TIMEZONE`/`APP_ENV`。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `SCHEDULE_TIMEOUT` | duration | `0s` | 默认任务超时；`0` 不限制；负数报错 |
| `SCHEDULE_WORK_DIR` | string | `.` | `Exec` 任务工作目录；空回退 `.` |
| `SCHEDULE_LOCK_PREFIX` | string | `schedule` | 分布式锁 key 前缀；空回退 `schedule`；多应用共用锁存储时用于隔离 |

### 3.10 认证 JWT `JWT_*`（可选）

权威细节见 [auth.md](auth.md)。仅在业务代码手动接入 `auth` 时读取；没有用户系统可以不配置。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `JWT_SECRET` | string | 无（使用 guard 时必填，至少 32 字节） | 全局 HS256 签名密钥；缺失通过 `env.Require` 记入 `env.Err()` |
| `JWT_ISSUER` | string | `APP_NAME`（再回退 `gin-simple-framework`） | 全局 `iss` claim |
| `JWT_TTL` | duration | `2h` | access token 有效期；负值记错并回退默认 |
| `JWT_REFRESH_TTL` | duration | `168h` | refresh token 有效期；负值记错并回退默认 |
| `JWT_<NAME>_SECRET` | string | 继承 `JWT_SECRET` | 单个 guard 的签名密钥，如 `JWT_ADMIN_SECRET` |
| `JWT_<NAME>_ISSUER` | string | 继承 `JWT_ISSUER` | 单个 guard 的 issuer |
| `JWT_<NAME>_TTL` | duration | 继承 `JWT_TTL` | 单个 guard 的 access TTL |
| `JWT_<NAME>_REFRESH_TTL` | duration | 继承 `JWT_REFRESH_TTL` | 单个 guard 的 refresh TTL |

> `<NAME>` 为 guard 名转大写（guard 名归一化为小写，如 `user` → `JWT_USER_*`，默认 guard 为 `JWT_DEFAULT_*`）。各 guard 都配置独立 secret 时可以不设全局 `JWT_SECRET`。

### 3.11 Cookie `COOKIE_*`（可选）

权威细节见 [cookie.md](cookie.md)。仅在业务代码手动构造 `cookie.Jar` 时读取；`cookie` 不进入 `app` 装配，未配置 `COOKIE_KEY` 时普通 Cookie 仍可用。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `COOKIE_KEY` | string | 无 | 当前签名/加密密钥；任意字符串，至少 32 字节；不配置时签名/加密返回 `ErrKeyMissing` |
| `COOKIE_PREVIOUS_KEYS` | list | 空 | 旧密钥列表（逗号分隔，每把至少 32 字节），只用于校验/解密旧 Cookie；设置时必须同时设置 `COOKIE_KEY`，否则记入 `env.Err()` 并忽略 |
| `COOKIE_PATH` | string | `/` | 默认 Cookie Path；显式空串归一为 `/` |
| `COOKIE_DOMAIN` | string | 空 | 默认 Domain；空表示 host-only |
| `COOKIE_SECURE` | bool | `false` | 是否只在 HTTPS 发送；`SameSite=None` 时必须为 `true` |
| `COOKIE_HTTP_ONLY` | bool | `true` | 默认 HttpOnly；前端需读取时在构造后单独设 `HttpOnly=false` |
| `COOKIE_SAMESITE` | string | `lax` | `lax`/`strict`/`none`（大小写不敏感）；空串按 `lax`；非法值记入 `env.Err()` 并回退 `lax` |

> `cookie.New` 校验密钥长度、SameSite 合法性及 `SameSite=None` 必须 `Secure=true`；错误信息不包含密钥值。

### 3.12 Session `SESSION_*`（可选）

权威细节见 [session.md](session.md)。仅在业务代码手动调用 `session.ConfigFromEnv` 并 `session.Open` 时读取；`session` 不进入 `app` 装配。Session Cookie 的属性继承传入的 `cookie.Jar`（`COOKIE_PATH`/`COOKIE_DOMAIN`/`COOKIE_SECURE`/`COOKIE_SAMESITE`），`HttpOnly` 始终强制为 `true`。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `SESSION_DRIVER` | string | `database` | `database` / `memory` / `redis`（大小写不敏感，归一为小写）；非法值记入 `env.Err()` 并回退 `database` |
| `SESSION_LIFETIME` | duration | `2h` | 会话空闲有效期，必须 >0；同时用作 Store TTL 与 Session Cookie 的 `MaxAge`/`Expires`；非法或非正值记入 `env.Err()` 并回退 `2h` |
| `SESSION_COOKIE` | string | `session` | Session ID Cookie 名；只允许 `[A-Za-z0-9_-]+`；非法值记入 `env.Err()` 并回退 `session` |
| `SESSION_DB_CONNECTION` | string | 空（取 `database.Manager` 默认连接） | 仅 `driver=database`：使用的数据库命名连接 |
| `SESSION_DB_TABLE` | string | `sessions` | 仅 `driver=database`：会话表名；只允许字母/数字/下划线且以字母或下划线开头；非法值记入 `env.Err()` 并回退 `sessions` |
| `SESSION_REDIS_CONNECTION` | string | 空（取 `redis.Manager` 默认连接） | 仅 `driver=redis`：使用的 Redis 命名连接 |

> `database` 驱动需先调用 `session.CreateTable`（挂到迁移）；Redis 键为 `<Redis 连接前缀>session:<SHA-256(id) hex>`（不暴露原始 Session ID，旧 `session:<id>` 键不兼容读取、随 TTL 自然过期），TTL 由 Redis 自动过期；手动构造 `Config` 时 `Lifetime <= 0`、非法 Cookie/表名或未知驱动由 `session.New`/`Open` 返回错误。

### 3.13 视图 `VIEW_PATH`（可选）

权威细节见 [view.md](view.md)。仅在业务代码手动调用 `view.ConfigFromEnv` 并 `view.New` 时读取；`view` 不进入 `app` 装配，模板也可通过 `Config.FS`（如 `go:embed`）加载而不读取 `VIEW_PATH`。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `VIEW_PATH` | string | `resources/views` | 模板根目录；显式空串归一为默认值；`Config.FS` 非 nil 时 `Config.Root` 作为 FS 内目录前缀 |

> `view.New` 在启动时加载并编译全部 `.html` 模板；目录不存在/不可读、模板语法错误、视图名冲突、缺失模板引用都会返回含文件/视图名的错误。只收集 `.html` 文件，文件/目录名除扩展名外不允许出现 `.`。

### 3.14 通知 `NOTIFICATION_*`（可选）

权威细节见 [notification.md](notification.md)。仅在业务代码手动调用 `notification.ConfigFromEnv` 并 `notification.NewInbox` 时读取；`notification` 不进入 `app` 装配，频道由代码显式注册，不读取环境变量。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `NOTIFICATION_DB_CONNECTION` | string | 空（取 `database.Manager` 默认连接） | 站内消息使用的数据库命名连接 |
| `NOTIFICATION_DB_TABLE` | string | `notifications` | 站内消息表名；只允许字母/数字/下划线且以字母或下划线开头；空串归一默认值；非法值记入 `env.Err()` 并回退 `notifications` |

> 站内消息表由业务迁移调用 `notification.CreateInboxTable` 创建（或 `DropInboxTable` 删除）；消息按收件人隔离，`List` 按 `id DESC` 返回，`Limit` 默认 20、上限 100。

### 3.15 WebSocket `WEBSOCKET_*`（可选）

权威细节见 [websocket.md](websocket.md)。使用框架 `app` 时在 `app.Options.Modules.WebSocket` 非 nil（`&websocket.Options{...}`）时读取 `WEBSOCKET_*` 并构造 `App.WebSocket *websocket.Hub`（关闭应用时自动关闭）；未启用时不读取也不校验。业务在 `Options.Routes` 中把 `a.WebSocket.Handler(...)` 挂到路由。非 `app` 项目或需要多个 Hub 时仍可手动 `websocket.ConfigFromEnv` + `websocket.New`。`Subprotocols`、`CheckOrigin`、`Logger` 通过 `websocket.Options`（或手动 `Config`）代码字段配置，不读环境变量。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `WEBSOCKET_ALLOWED_ORIGINS` | list | 空（仅同源） | 允许的浏览器来源，逗号分隔的精确 `http://host[:port]` / `https://host[:port]`；空 = 仅同源（Origin host == 请求 Host，无 Origin 放行）；不支持 `*` 通配符；非法条目记入 `env.Err()` 并忽略，合法条目保留 |
| `WEBSOCKET_READ_LIMIT` | int | `65536` | 单条消息最大字节数（64 KiB）；必须大于 0；超过以 `1009` 关闭连接 |
| `WEBSOCKET_HANDSHAKE_TIMEOUT` | duration | `10s` | 握手超时；必须大于 0 |
| `WEBSOCKET_WRITE_TIMEOUT` | duration | `10s` | 单次写（数据帧、Ping、Close）超时；必须大于 0 |
| `WEBSOCKET_PING_INTERVAL` | duration | `30s` | 服务端 Ping 间隔；必须大于 0 且小于 `WEBSOCKET_PONG_WAIT` |
| `WEBSOCKET_PONG_WAIT` | duration | `60s` | 读/心跳空闲超时（上次读取到下一次读取的最长等待）；必须大于 `WEBSOCKET_PING_INTERVAL` |
| `WEBSOCKET_SEND_BUFFER` | int | `64` | 每连接发送队列容量；满队以 `1013` 断开慢客户端；必须大于 0 |
| `WEBSOCKET_SHUTDOWN_TIMEOUT` | duration | `5s` | `Hub.Close()` 等待在途 handler 退出的上限；`0` 或负值记 `env.Err()`（`must be positive`）并回退默认；超时记 warn 后返回 |

> 非法值记入 `env.Err()` 并回退默认值；`WEBSOCKET_PING_INTERVAL >= WEBSOCKET_PONG_WAIT` 时两者一并回退默认值。`websocket.New(cfg)` 对直接构造的 `Config` 做同一套校验（零值取默认、负时长/非正 limit 与 buffer/负 `ShutdownTimeout`/跨字段约束/非法来源返回含字段名的错误）。WebSocket 路由不要挂 `web.Timeout`；已升级连接不受 `http.Server.Shutdown` 管理。`Hub.Close()` 以 `1001` 关闭全部连接并等待在途 handler（≤ `WEBSOCKET_SHUTDOWN_TIMEOUT`），超时记 warn；`app` 装配下 `App.Close()` / `New` 失败回滚最先关闭 Hub（先于 `Options.Packages`/`Configure` 登记资源与 DB/Redis/Filesystem）。

### 3.16 验证码 `CAPTCHA_*`（可选）

权威细节见 [captcha.md](captcha.md)。仅在业务代码手动调用 `captcha.ConfigFromEnv` 并 `captcha.New(cfg, app.Cache)` 时读取；`captcha` 不进入 `app` 装配，也不会因出现 `CAPTCHA_*` 自动启用；业务手动 `captcha.New` 并把生成/校验挂到路由。验证码存储复用 `cache` 的驱动与前缀，不单独配置；多实例部署必须使用共享后端（`redis` 或 `database`），并在 `cache.Dependencies` 注入对应管理器。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `CAPTCHA_MODE` | string | `image` | 挑战模式：`image` \| `behavior` |
| `CAPTCHA_TYPE` | string | `digit` | image 模式图片类型：`digit` \| `char` \| `math` \| `audio` |
| `CAPTCHA_LENGTH` | int | `4` | image 模式字符数（audio 为朗读字符数）；必须大于 0 |
| `CAPTCHA_WIDTH` | int | `120` | image 模式图片宽度（像素）；必须大于 0 |
| `CAPTCHA_HEIGHT` | int | `40` | image 模式图片高度（像素）；必须大于 0 |
| `CAPTCHA_NOISE_COUNT` | int | `0` | image 模式干扰字符数；`0` 关闭；必须为非负整数 |
| `CAPTCHA_LINES` | string | `none` | image 模式干扰线：`none` \| `hollow` \| `slime` \| `sine` \| `all` |
| `CAPTCHA_BEHAVIOR_TYPE` | string | `slide` | behavior 类型：`slide` \| `drag` \| `click` \| `rotate` |
| `CAPTCHA_TOLERANCE` | int | `5` | behavior 校验容差（像素/角度，`rotate` 按角度）；必须大于 0 |
| `CAPTCHA_TTL` | duration | `120s` | 挑战在 cache 中的有效期；必须大于 0 |

> 枚举字符串去空白并转小写：空串取默认（不记错），非空非法值记入 `env.Err()` 并回退默认；类型化键的显式空串、解析失败或非正/负值记入 `env.Err()` 并回退默认（`CAPTCHA_NOISE_COUNT` 允许 `0`）。`captcha.New(cfg, cache)` 对直接构造的 `Config` 做同一套校验（空串/零值取默认，未知枚举或负值返回含字段名的错误，全部 10 个字段都校验）。答案存于 `captcha:image:<id>`/`captcha:behavior:<id>`（自动叠加 `CACHE_PREFIX`），校验以 `cache.Pull` 原子一次性消费；任何一次校验尝试都会消耗挑战。

### 3.17 API 文档 `API_DOCS_*`（可选）

权威细节见 [apidoc.md](apidoc.md)。使用框架 `app` 时**显式装配**：`app.Options.Modules.APIDoc` 非 nil（`&apidoc.Options{...}`）时，`app.New` 调用 `apidoc.ConfigFromEnv`（缺失键取默认值）、在 `opts.Routes` 之后调用 `apidoc.Mount` 挂载运行时端点并注册 `docs:generate`，`App.APIDoc` 非 nil；`Modules.APIDoc == nil` 时不读取、不校验、不挂载、不注册命令（仅配置 `API_DOCS_*` 不会启用）。文档信息/安全方案与多文档列表（`Options.Docs`）经 `Modules.APIDoc` 传入；`Config.Logger` 仅代码字段，不读环境变量（`app` 装配使用应用 logger）。非 `app` 项目或需自定义挂载位置时，在业务代码手动调用 `apidoc.ConfigFromEnv`、在 `Build` 前调用 `apidoc.Mount` 并在 `console` 或 `app.Options.Commands` 注册 `apidoc.Command`（未启用 `Modules.APIDoc`，不要重复注册）。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `API_DOCS_PATH` | string | `/docs` | Scalar UI 路径；必须以 `/` 开头、不含空白、且不等于 `API_DOCS_SPEC_PATH`；`UI=none` 时仍校验 |
| `API_DOCS_SPEC_PATH` | string | `/openapi.json` | OpenAPI JSON 路径；单文档模式为精确路径，多文档模式（`Options.Docs` 非空）作为推导基路径（去尾 `/`、去 `.json` 后追加 `/<slug>.json`）；必须以 `/` 开头、不含空白、且不等于 `API_DOCS_PATH` |
| `API_DOCS_UI` | string | `scalar` | `scalar` \| `none`；`none` 只注册 JSON 端点，不注册 UI 路由 |
| `API_DOCS_SCALAR_JS_URL` | string | `https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.88.2/dist/browser/standalone.js` | Scalar standalone 脚本地址；站内路径（以 `/` 开头、非 `//`、不含 `\` 与空白）或绝对 `http(s)://` URL（host 非空）；`UI=none` 时仍校验 |

> 空串按默认值（不记错）；非空非法值记入 `env.Err()` 并回退默认值；四个键无论 `UI` 取值都校验。`apidoc.Mount` 对直接构造的 `Config` 做同一套校验（空串/零值取默认，非法值返回含 `Config.<字段>` 名的错误）。`app` 装配清单：设置 `app.Options.Modules.APIDoc`（可为 `&apidoc.Options{}` 使用默认配置），`app.New` 自动读取 `API_DOCS_*`、挂载 spec 端点（单文档为 `GET <API_DOCS_SPEC_PATH>`；多文档为每份推导出的 `GET <基路径>/<slug>.json`）与（`UI=scalar` 时）`GET <API_DOCS_PATH>`（隐藏原始路由，首次请求懒生成并缓存；生成失败记 error 日志返回 HTTP 500）并自动注册 `docs:generate`（单文档/多文档 `--doc` 时 `--out` 写文件并自动创建父目录；多文档无 `--doc` 时 `--out` 为目录并写 `<slug>.json`；`--format=json`）。多文档模式（`Options.Docs` 非空）下 `API_DOCS_SPEC_PATH` 作为 spec 路径推导基路径（去尾 `/`、去 `.json` 后追加 `/<slug>.json`），`API_DOCS_PATH` 与任一推导路径冲突在 `Mount` 报错。手动接入清单（非 `app` 或自定义挂载）：在 `app.Options.Commands` 或 `main` 中注册 `apidoc.Command(engine, opts)`，并在 `Build` 前调用 `apidoc.Mount(r, cfg, opts)`。

### 3.18 文件系统 `FILESYSTEM_*`

权威细节见 [filesystem.md](filesystem.md)。仅在 `app.Options.Modules.Filesystem=true` 时由 `app.New` 读取；默认 local 磁盘无需额外配置。

| 配置键 | 类型 | 默认值 | 说明 |
|---|---|---|---|
| `FILESYSTEM_DISKS` | list | 空（单磁盘 `default`） | 要初始化的命名磁盘列表；第一个为默认磁盘 |
| `FILESYSTEM_DRIVER` | string | `local` | `local` / `s3` 或通过 `filesystem.RegisterDriver` 注册的自定义驱动名 |
| `FILESYSTEM_ROOT` | string | `storage/app` | 仅 local：根目录，`Open` 自动创建 |
| `FILESYSTEM_URL` | string | 空 | local 的公共访问前缀；s3 的自定义公共 URL（如 CDN） |
| `FILESYSTEM_PREFIX` | string | 空 | 磁盘内 key 前缀（local/s3 均生效） |
| `FILESYSTEM_BUCKET` | string | 空 | 仅 s3：bucket，必填 |
| `FILESYSTEM_REGION` | string | `us-east-1` | 仅 s3：region，必填非空 |
| `FILESYSTEM_ENDPOINT` | string | 空 | 仅 s3：自定义端点（MinIO/R2 等），需为 http(s) URL |
| `FILESYSTEM_ACCESS_KEY_ID` | string | 空 | 仅 s3：静态凭据 ID；与 secret 成对设置或都为空（用 AWS 默认凭据链） |
| `FILESYSTEM_SECRET_ACCESS_KEY` | string | 空 | 仅 s3：静态凭据 secret；不出现在错误与日志中 |
| `FILESYSTEM_PATH_STYLE` | bool | `false` | 仅 s3：是否使用 path-style 访问 |

> 多磁盘：`FILESYSTEM_DISKS=public,s3` 后使用 `FILESYSTEM_<NAME>_<KEY>` 覆盖（如 `FILESYSTEM_S3_BUCKET`），其余继承公共 `FILESYSTEM_*`。

### 3.19 命令行与脚手架

`console` 与 `cmd/gsf` 没有独立的 `CONSOLE_*` 环境变量：控制台名称来自 `APP_NAME` 或代码传入的 `console.New` 参数；内置命令复用对应模块配置（`serve` 用 `HTTP_*`，`db:*` 用 `DB_*`，`queue:work` 用 `QUEUE_*`，`schedule:*` 用 `SCHEDULE_*`）。`gsf new` 的 `--module`/`--no-tidy` 是命令行参数，不是环境变量；`gsf build` 的构建开关（`--package`/`--os`/`--arch`/`--target`/`-o`/`--version`）同样是命令行参数，不是环境变量，详见 [build.md](build.md)。

### 3.20 测试专用环境变量

以下变量只被测试读取，应用运行时不读取：`TEST_MYSQL_DSN`、`TEST_POSTGRES_DSN`、`TEST_REDIS_SENTINEL_ADDRS`、`TEST_REDIS_SENTINEL_MASTER`、`TEST_REDIS_CLUSTER_ADDRS`、`TEST_S3_ENDPOINT`、`TEST_S3_REGION`、`TEST_S3_BUCKET`、`TEST_S3_ACCESS_KEY_ID`、`TEST_S3_SECRET_ACCESS_KEY`、`TEST_S3_PATH_STYLE`。未设置时对应集成测试 `Skip`。

## 4. 相关文档

| 模块 | 文档 |
|---|---|
| 全局 APP 与 Env | [config.md](config.md) |
| HTTP / CORS | [web.md](web.md) |
| 路由 | [routing.md](routing.md) |
| 日志 | [logging.md](logging.md) |
| 数据库 | [database.md](database.md) |
| Redis | [redis.md](redis.md) |
| 缓存 | [cache.md](cache.md) |
| 队列 | [queue.md](queue.md) |
| 定时任务 | [schedule.md](schedule.md) |
| 认证 | [auth.md](auth.md) |
| Cookie | [cookie.md](cookie.md) |
| Session | [session.md](session.md) |
| 视图 | [view.md](view.md) |
| 通知 | [notification.md](notification.md) |
| WebSocket | [websocket.md](websocket.md) |
| 验证码 | [captcha.md](captcha.md) |
| API 文档 | [apidoc.md](apidoc.md) |
| 文件系统 | [filesystem.md](filesystem.md) |
| 出站 HTTP 客户端 | [httpclient.md](httpclient.md) |
| 命令行 | [console.md](console.md) |
| 应用装配 | [app.md](app.md) |
| 脚手架 | [scaffold.md](scaffold.md) |
| 编译与版本注入 | [build.md](build.md) |
