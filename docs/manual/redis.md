# redis 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/redis/`
> 设计文档：[docs/redis.md](../redis.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `redis.Open` 从 `REDIS_*` 创建连接管理器：支持 standalone / sentinel / cluster 与多命名连接，构造时不 Ping、首次命令才连接；
- 通过 `*redis.Client` 使用常用字符串/Hash/Set/ZSet/List/Scan 命令、泛型 JSON 助手和自动 key 前缀；
- 用 `Lock`（SET NX PX + Lua 校验 token）实现分布式锁，用 `Eval`/`Script` 执行通用 Lua；
- 未封装命令通过 `Raw()` 调用原生 go-redis；日志 Hook 统一记录错误、慢命令与 debug 命令。

完整配置键、默认值、命令签名与错误语义见 [docs/redis.md](../redis.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上。
- **需要可访问的 Redis 服务**；默认连接 `127.0.0.1:6379`、standalone、DB 0、无密码。示例不需要 `.env` 即可运行，但按统一约定先复制 `.env.example` 并在示例目录执行：

```bash
cd examples/redis
cp .env.example .env
```

- 检查本机 Redis 是否可用：

```bash
redis-cli -h 127.0.0.1 -p 6379 ping
# 预期: PONG
```

- 没有 Redis 时的替代路径：项目默认运行不需要 Redis；可改用 `examples/app` 的 memory 缓存 + database 队列，或在业务代码里不启用 `Options.Modules.Redis`；本示例无法运行时应标注 SKIP 并说明原因。

## 快速开始

```bash
cd examples/redis
cp .env.example .env
go run .
rm .env
```

预期输出包含以下内容且无 `level=ERROR`（`counter` 每次运行递增）：

```text
time=... level=INFO msg=读取成功 component=app name=tom
time=... level=INFO msg=SetNX component=app ok=true
time=... level=INFO msg=拿到锁 component=app
time=... level=INFO msg=Lua component=app value=hello
time=... level=INFO msg=profile component=app name=tom age=18
time=... level=INFO msg=counter component=app n=<数字>
```

## 功能：连接管理与多连接

```go
env := config.NewEnv(".env")
redisCfg := redis.ConfigFromEnv(env)
if err := env.Err(); err != nil {
	return
}

redisMgr, err := redis.Open(ctx, redisCfg, logger)
if err != nil {
	return
}
defer redisMgr.Close()

rdb := redisMgr.Default()
// cacheRdb, err := redisMgr.Client("cache")
// queueRdb, err := redisMgr.Client("queue")
```

- `Open` 校验配置并创建全部连接，**不调用 Ping**；不可达/认证失败在首次命令时返回；`Client.Ping(ctx)` 可用于显式健康检查；
- 多连接通过 `REDIS_CONNECTIONS=cache,queue` 声明，公共 `REDIS_*` 是基配置，`REDIS_<NAME>_*` 只覆盖差异项，列表第一个是默认连接：

  ```dotenv
  REDIS_CONNECTIONS=cache,queue
  REDIS_HOST=127.0.0.1
  REDIS_PORT=6379
  REDIS_CACHE_DB=1
  REDIS_QUEUE_DB=2
  ```

- 模式由 `REDIS_MODE` 选择：standalone 使用 `REDIS_HOST`/`REDIS_PORT`；sentinel 使用 `REDIS_ADDRS` + `REDIS_MASTER_NAME`；cluster 使用 `REDIS_ADDRS` 且 DB 必须为 0。连接名只允许 `[a-z0-9_]`，重复/非法名在 `Open` 报错；
- cache/queue 的 Redis 驱动不自己建连接：在 main 里从同一个 `redisMgr` 取命名连接注入（`cache.Open(..., cache.Dependencies{Env: env, Redis: redisMgr, Logger: logger})` 等），示例末尾注释给出接线方式。

## 功能：客户端命令与 key 前缀

示例演示字符串、Hash 与 JSON 助手：

```go
if err := rdb.Set(ctx, "user:1:name", "tom", time.Hour); err != nil {
	return
}
name, err := rdb.Get(ctx, "user:1:name")
if errors.Is(err, redis.ErrNotFound) {
	appLog.Info("缓存未命中", "key", "user:1:name")
}

ok, err := rdb.SetNX(ctx, "lock:key", "1", 10*time.Second)
if err := rdb.HSet(ctx, "user:1", map[string]any{"name": "tom", "age": 18}); err != nil {
	return
}

if err := redis.SetJSON(ctx, rdb, "user:1:profile", Profile{Name: "tom", Age: 18}, time.Hour); err != nil {
	return
}
profile, ok, err := redis.GetJSON[Profile](ctx, rdb, "user:1:profile")

n, err := rdb.Raw().Incr(ctx, "global-counter").Result()
```

- 封装命令的 key 自动加本连接前缀（`REDIS_PREFIX` 归一为末尾带 `:`）；始终叠加一层，不做“已带前缀”判断；`Raw()` 发出的命令**不加前缀**；
- 除字符串外还封装 Hash、Set、ZSet、List、`Scan` 迭代器以及 `GetJSON[T]`/`SetJSON[T]`；未命中返回 `redis.ErrNotFound`（`TTL` 保持 go-redis 的 `-2`/`-1, nil` 语义；`GetJSON` 未命中返回 `ok=false, err=nil`）；
- 不提供 `Keys` 包装，遍历使用 `Scan(ctx, "user:*", 100)`（返回的 key 已去前缀）；其它命令（Pub/Sub、Pipeline、事务、Stream、Geo 等）用 `Raw()`，需要前缀时用 `rdb.Key(...)`（完整命令列表见 [docs/redis.md](../redis.md)）。

## 功能：分布式锁

```go
lock, err := rdb.Lock("report:lock", 30*time.Second)
if err != nil {
	return
}
if acquired, err := lock.Acquire(ctx); err != nil {
	return
} else if acquired {
	appLog.Info("拿到锁")
	defer func() { _, _ = lock.Release(ctx) }()
}
```

`Acquire` 使用 `SET key token NX PX ttl` 原子抢锁；`Extend` 与 `Release` 用 Lua 校验 token 后再续期/删除，非持有者或已过期的调用返回 `(false, nil)`，不会误删别人的锁。没有等待/自旋与 watchdog，长任务由调用方定时 `Extend`；key 自动加连接前缀，cluster 下单 key 锁可用。

## 功能：Lua（Eval 与 Script）

示例用 `Eval` 执行一段 Lua，`KEYS` 自动加本连接前缀：

```go
if result, err := rdb.Eval(ctx,
	"redis.call('SET', KEYS[1], ARGV[1]); return redis.call('GET', KEYS[1])",
	[]string{"lua:greeting"}, "hello",
); err != nil {
	return
} else {
	appLog.Info("Lua", "value", result)
}
```

需要复用脚本缓存时使用 `redis.NewScript(src)` 创建可复用的 `*redis.Script`，再调用 `rdb.RunScript(ctx, script, keys, args...)`：先尝试 `EVALSHA`，服务端无缓存时自动回退 `EVAL` 并缓存（首次回退可能产生一次 `NOSCRIPT` 错误日志）；`script` 为 nil 或源码为空返回错误。cluster 下脚本涉及的 key 必须位于同一 slot（或使用 hash tag），否则由 go-redis/服务端返回错误。`lock` 内部的校验脚本就是通用 `Eval`/`Script` 的典型用法，业务专用脚本留在业务/cache/queue 模块。

## 功能：日志 Hook

`Open` 为每个连接注册 go-redis Hook（`Raw()` 命令同样经过）：

- 日志带 `component=redis`、`connection=<连接名>`、`command`、`duration`、`key`（可取到时）与错误时的 `err`；
- 错误命令记录 `error`（`redis.ErrNotFound` 除外），耗时达到慢阈值记录 `warn`；
- `APP_DEBUG=false` 时正常且不慢的命令不记录；`APP_DEBUG=true` 时每条命令额外以 `debug` 级别记录，但不记录 value、密码或完整参数；
- `SlowThreshold` 是慢命令阈值，不是调试开关；`LOG_LEVEL` 独立控制最低日志级别。

## 常见问题

- **示例没有 Redis 能运行吗？** 不能；请启动本机 Redis 或用配置连接可用服务；无 Redis 时项目默认栈（memory cache + database queue）不需要 Redis，见 [docs/app.md](../app.md)。
- **`Open` 时会验证 Redis 可用吗？** 不会；`Open` 只校验配置并创建客户端，首次命令才建立连接；可用 `rdb.Ping(ctx)` 显式检查。
- **key 为什么多了一层前缀？** 封装命令会对传入 key 再叠加一层连接前缀；如果传入已带前缀的 key 会重复叠加。`Raw()` 不加前缀，需要时用 `rdb.Key(...)`。
- **cluster 模式为什么要求 DB=0？** Redis Cluster 只支持 DB 0；多业务隔离请使用不同 `PREFIX` 或不同集群，多 key 命令/脚本要求 key 同 slot。
- **锁会自动续期或重试等待吗？** 不会；`Acquire` 只抢一次，长任务需自行 `Extend`，释放失败/过期持有者返回 false。
- **日志会打印密码或 value 吗？** 不会；错误与日志只包含命令、key、耗时等元信息，不打印密码、value 与完整参数。
- **为什么 `Script` 首次执行会看到一条 `NOSCRIPT` 错误日志？** `RunScript` 首次 `EVALSHA` 未命中会回退 `EVAL`；这是已知回退日志，脚本随后执行成功。

## 相关链接

- 设计文档：[docs/redis.md](../redis.md)、[docs/cache.md](../cache.md)、[docs/queue.md](../queue.md)、[docs/app.md](../app.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/redis/](../../examples/redis/)、[examples/redis/main.go](../../examples/redis/main.go)、[examples/redis/.env.example](../../examples/redis/.env.example)
- 手册：[用户开发者使用手册](README.md)
