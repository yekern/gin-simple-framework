// redis 包用法示例。
package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/redis"
)

type Profile struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

func main() {
	env := config.NewEnv(".env")
	redisCfg := redis.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		return
	}

	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		return
	}
	defer closeLog()
	slog.SetDefault(logger)

	appLog := logger.With("component", "app")
	ctx := context.Background()

	// Open 返回连接管理器：校验配置、创建连接、注册日志 Hook；不 Ping，首次命令才建连
	redisMgr, err := redis.Open(ctx, redisCfg, logger)
	if err != nil {
		appLog.Error("Redis 初始化失败", "err", err)
		return
	}
	defer redisMgr.Close()

	// 默认连接；多连接时按名字取：cacheRdb, err := redisMgr.Client("cache")
	rdb := redisMgr.Default()

	// 字符串：key 自动加配置的前缀（REDIS_PREFIX）
	if err := rdb.Set(ctx, "user:1:name", "tom", time.Hour); err != nil {
		appLog.Error("写入 Redis 失败", "err", err)
		return
	}
	name, err := rdb.Get(ctx, "user:1:name")
	if errors.Is(err, redis.ErrNotFound) {
		appLog.Info("缓存未命中", "key", "user:1:name")
	} else if err != nil {
		appLog.Error("读取 Redis 失败", "err", err)
		return
	} else {
		appLog.Info("读取成功", "name", name)
	}

	// 其他常用方法
	ok, err := rdb.SetNX(ctx, "lock:key", "1", 10*time.Second)
	if err != nil {
		appLog.Error("SetNX 失败", "err", err)
		return
	}
	appLog.Info("SetNX", "ok", ok)

	// 原子锁：Acquire = SET NX PX；Extend/Release 用 Lua 校验 token 后操作
	lock, err := rdb.Lock("report:lock", 30*time.Second)
	if err != nil {
		appLog.Error("创建锁失败", "err", err)
		return
	}
	if acquired, err := lock.Acquire(ctx); err != nil {
		appLog.Error("抢锁失败", "err", err)
		return
	} else if acquired {
		appLog.Info("拿到锁")
		defer func() { _, _ = lock.Release(ctx) }()
	}

	if err := rdb.HSet(ctx, "user:1", map[string]any{"name": "tom", "age": 18}); err != nil {
		appLog.Error("HSet 失败", "err", err)
		return
	}

	// 通用 Lua：keys 自动加本连接前缀（这里用 Eval；Script 缓存复用见 docs/redis.md）
	if result, err := rdb.Eval(ctx, "redis.call('SET', KEYS[1], ARGV[1]); return redis.call('GET', KEYS[1])", []string{"lua:greeting"}, "hello"); err != nil {
		appLog.Error("Eval 失败", "err", err)
		return
	} else {
		appLog.Info("Lua", "value", result)
	}

	// 泛型 JSON 助手：未命中 ok=false，不报错
	if err := redis.SetJSON(ctx, rdb, "user:1:profile", Profile{Name: "tom", Age: 18}, time.Hour); err != nil {
		appLog.Error("SetJSON 失败", "err", err)
		return
	}
	profile, ok, err := redis.GetJSON[Profile](ctx, rdb, "user:1:profile")
	if err != nil {
		appLog.Error("GetJSON 失败", "err", err)
		return
	}
	if ok {
		appLog.Info("profile", "name", profile.Name, "age", profile.Age)
	}

	// 没封装到的命令用 Raw()：原生 go-redis 客户端，不加 key 前缀
	n, err := rdb.Raw().Incr(ctx, "global-counter").Result()
	if err != nil {
		appLog.Error("原生命令失败", "err", err)
		return
	}
	appLog.Info("counter", "n", n)

	// 后续 cache / queue 初始化时把同一个 redisMgr 注入（在 .env 配置 REDIS_CONNECTIONS=cache,queue）：
	// cacheStore, err := cache.Open(cache.ConfigFromEnv(env), cache.Dependencies{Env: env, Redis: redisMgr, Logger: logger})
	// q, err := queue.Open(queue.ConfigFromEnv(env), queue.Dependencies{Env: env, Redis: redisMgr, Logger: logger}, jobs...)
}
