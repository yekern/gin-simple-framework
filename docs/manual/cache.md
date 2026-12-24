# cache 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/cache/`
> 设计文档：[docs/cache.md](../cache.md)｜[docs/redis.md](../redis.md)｜[docs/database.md](../database.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 通过 `cache.Open` 按 `CACHE_DRIVER` 从驱动注册表选择后端：内置 `memory` / `redis` / `file` / `database`，也可用 `cache.RegisterDriver` 接入自定义记录；
- 用包级泛型函数 `Put` / `Get` / `PutForever` / `Remember` / `RememberForever` / `Pull` 读写 JSON 值；
- 用 `Increment` / `Pull` 做原子计数与原子取出，用 `ClearPrefix` 只清除当前缓存前缀下的 key；
- `Remember` 在单个 `Cache` 实例内合并同 key 并发加载（singleflight），loader 失败不写缓存；
- 缓存层统一加 key 前缀，错误日志带 `component=cache` 且不记录 value。

完整配置键、默认值、各驱动行为与边界见 [docs/cache.md](../cache.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上。
- 默认 `memory` 驱动无需外部服务；最小 `.env` 见 [`examples/cache/.env.example`](../../examples/cache/.env.example)（默认 `APP_NAME` 兼作缓存前缀）。
- 其他驱动按需准备：`redis` 需可访问 Redis；`database` 需 `DB_*` 配置并先创建缓存表（示例会自动调用 `cache.CreateTable` 演示建表）；`file` 写到本地目录，无需外部服务。

```bash
cd examples/cache
cp .env.example .env
```

## 快速开始

```bash
cd examples/cache
cp .env.example .env
go run .
rm .env
```

预期输出（无 `level=ERROR`）：

```text
time=... level=INFO msg=缓存命中 component=app id=1 name=tom
time=... level=INFO msg=Remember component=app name=jerry
time=... level=INFO msg=Pull component=app ok=true name=jerry
time=... level=INFO msg=hits component=app n=1
time=... level=INFO msg=已清除缓存前缀 component=app
```

## 功能：驱动选择与注册

`cache.Open(cfg, deps)` 按 `CACHE_DRIVER` 查注册表，不写死 `switch`；`Dependencies` 只在对应驱动时提供依赖：

```go
c, err := cache.Open(cacheCfg, cache.Dependencies{
	Env:    env,
	Redis:  redisMgr, // CACHE_DRIVER=redis 时需要
	DB:     dbMgr,    // CACHE_DRIVER=database 时需要
	Logger: logger,
})
```

| 驱动 | 选择方式 | 依赖 / 说明 |
|---|---|---|
| `memory`（默认） | 不配置或 `CACHE_DRIVER=memory` | 进程内 map，惰性过期，重启丢失 |
| `redis` | `CACHE_DRIVER=redis` | 需 `redis.Manager`；按 `CACHE_REDIS_CONNECTION` 取命名连接，可配 `REDIS_*` |
| `file` | `CACHE_DRIVER=file` | 写到 `CACHE_FILE_PATH`（默认 `storage/cache`），单机持久化、全局文件锁串行写 |
| `database` | `CACHE_DRIVER=database` | 需 `database.Manager` 与已迁移的 `cache_entries` 表；payload 上限 65535 字节 |
| 自定义 | `cache.RegisterDriver(name, factory)` 后写 `CACHE_DRIVER=<name>` | 实现 `cache.Store` 六个方法；名字只允许 `[a-z0-9_]` |

示例注册了一个最小的自定义驱动（复用内置 `MemoryStore`）：

```go
if err := cache.RegisterDriver("demo_memory", func(dc cache.DriverContext) (cache.Store, error) {
	return cache.NewMemory(), nil
}); err != nil {
	return
}
```

其余驱动可直接用环境变量覆盖运行（`redis` 需要本机 Redis；`database` 示例会自动建演示表，用后可删除 `storage/`）：

```bash
cd examples/cache
cp .env.example .env

CACHE_DRIVER=file CACHE_FILE_PATH=storage/cache go run .
CACHE_DRIVER=redis go run .
CACHE_DRIVER=database DB_DRIVER=sqlite DB_DATABASE=storage/cache-demo.sqlite go run .
CACHE_DRIVER=demo_memory go run .

rm -f .env
```

## 功能：泛型读写与 Remember

Go 方法不能带类型参数，因此读写使用包级泛型函数：

```go
if err := cache.Put(ctx, c, "user:1", User{ID: 1, Name: "tom"}, 10*time.Minute); err != nil {
	return
}
user, ok, err := cache.Get[User](ctx, c, "user:1")

if err := cache.PutForever(ctx, c, "site:config", map[string]string{"site": "demo"}); err != nil {
	return
}
if _, err := cache.RememberForever(ctx, c, "site:config2", func(ctx context.Context) (map[string]string, error) {
	return map[string]string{"site": "demo2"}, nil
}); err != nil {
	return
}

user, err = cache.Remember(ctx, c, "user:2", time.Minute, func(ctx context.Context) (User, error) {
	return User{ID: 2, Name: "jerry"}, nil
})
```

- `ttl <= 0` 表示不过期；`PutForever` / `RememberForever` 只是 TTL 为 0 的别名；
- `Put` 使用 `encoding/json`，序列化失败不写 Store；`Get`/`Pull` 反序列化失败返回零值、`ok=false` 与 error；
- `Remember` 先 `Get`，未命中时同一 `Cache` 实例内对同一 key 的并发调用只执行一次 loader（按结果类型隔离），loader 错误不写缓存、loader panic 被 recover 为 error；跨进程不合并；
- `Has` 只判断是否存在（不反序列化）；`Forget` 删除 key（不存在不报错）。

## 功能：原子操作与前缀清理

```go
// 原子取出并删除（未命中 ok=false）
user, ok, err = cache.Pull[User](ctx, c, "user:2")

// 原子计数：新建 key 时设置 TTL；已有 key 保持原 TTL
n, err := c.Increment(ctx, "hits", 1, time.Hour)

// 清除本缓存前缀下的全部 key；CACHE_PREFIX 为空时返回 cache.ErrEmptyPrefix
if err := c.ClearPrefix(ctx); err != nil {
	return
}
```

`Pull` 与 `Increment` 由底层 Store 保证原子（Memory 用锁、Redis 用 Lua、Database 用 token 乐观并发重试）；已有值不是十进制 `int64` 时 `Increment` 返回 `cache.ErrInvalidCounter`。缓存前缀默认取 `APP_NAME`（也为空时回退 `app`），显式 `CACHE_PREFIX=` 为空串表示不加前缀，此时 `ClearPrefix` 拒绝执行；不提供 `FlushAll`。

## 功能：Database 驱动与迁移

`CACHE_DRIVER=database` 使用 `database.Manager` 的命名连接与单表 `cache_entries`（`key_hash` 主键、`cache_key` 原始 key、`token` 乐观并发），所有操作前校验 key 长度 ≤ 255、payload ≤ 65535 字节。表需提前通过迁移创建：

```go
// 迁移 Up/Down 调用 cache.CreateTable / cache.DropTable
func (CreateCacheEntries) Up(ctx context.Context, s *database.Schema) error {
	return cache.CreateTable(ctx, s, "cache_entries")
}

func (CreateCacheEntries) Down(ctx context.Context, s *database.Schema) error {
	return cache.DropTable(ctx, s, "cache_entries")
}
```

单二进制应用（[`examples/app/`](../../examples/app/)）已内置 `cache_entries` 默认迁移，切换 `CACHE_DRIVER=database` 且启用 `Options.Modules.Database` 即可使用（详见 [docs/cache.md](../cache.md) 与 [docs/database.md](../database.md)）。示例为便于演示，在 `CACHE_DRIVER=database` 时检查 `HasTable` 并按需调用 `cache.CreateTable`。

## 功能：日志与错误

Cache 遇到 Store 错误、编解码错误或 loader 错误时返回给调用方，并以注入 logger 记录 `component=cache`、`op`、`key`、`err`（不记录 value）；Redis 命令另由 Redis Hook 记录（`component=redis`）。`logger == nil` 时回退 `slog.Default()`。

## 常见问题

- **默认需要 Redis 或数据库吗？** 不需要；默认 `memory` 驱动零依赖，`file` 也可离线使用。
- **各驱动的取舍是什么？** `memory` 单进程最快、重启丢失；`file` 单机持久化但写操作串行；`redis` 多实例共享、性能高；`database` 复用已有数据库、无需 Redis，但每次操作访问数据库；`database` 需先迁移 `cache_entries`。
- **`Remember` 会跨进程合并 loader 吗？** 不会；singleflight 只在单个 `Cache` 实例内合并，跨进程仍可能各自执行 loader。
- **`ClearPrefix` 为什么报 `ErrEmptyPrefix`？** 当前缓存前缀为空时会拒绝执行，避免清空整个存储；配置非空 `CACHE_PREFIX` 后再清理。
- **缓存 key 为什么多了一层前缀？** `Cache` 会先拼接 `CACHE_PREFIX`；若 Redis 连接自身还配了 `REDIS_PREFIX`，Redis 客户端会再叠加一层。不想叠加就把对应 Redis 连接的 `PREFIX` 留空。
- **为什么数据库缓存返回 `ErrValueTooLarge`？** DatabaseStore 的 payload 上限为 65535 字节，超限直接报错；请拆分或换用其他驱动。
- **过期数据会自动清理吗？** Memory/File/Database 为惰性过期，未访问的过期条目可能留在存储中；Redis 由 Redis 自身过期策略处理。

## 相关链接

- 设计文档：[docs/cache.md](../cache.md)、[docs/redis.md](../redis.md)、[docs/database.md](../database.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/cache/](../../examples/cache/)、[examples/cache/main.go](../../examples/cache/main.go)、[examples/cache/.env.example](../../examples/cache/.env.example)
- 手册：[用户开发者使用手册](README.md)
