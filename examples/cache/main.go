// cache 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 cache 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/logging"
	"github.com/yekern/gin-simple-framework/redis"
)

type User struct {
	ID   uint64 `json:"id"`
	Name string `json:"name"`
}

func main() {
	env := config.NewEnv(".env")
	cacheCfg := cache.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)

	// 只有 driver=redis 才需要读 Redis 配置（memory / file 不需要）
	var redisCfg redis.Config
	if cacheCfg.Driver == "redis" {
		redisCfg = redis.ConfigFromEnv(env)
	}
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

	// driver=redis 时创建 Redis 连接管理器；driver=memory / file 不需要
	var redisMgr *redis.Manager
	if cacheCfg.Driver == "redis" {
		redisMgr, err = redis.Open(ctx, redisCfg, logger)
		if err != nil {
			appLog.Error("Redis 连接失败", "err", err)
			return
		}
		defer redisMgr.Close()
	}

	// Open 按 CACHE_DRIVER 查驱动注册表（内置 memory/redis/file 或自定义 RegisterDriver），并套上 CACHE_PREFIX
	c, err := cache.Open(cacheCfg, env, redisMgr, logger)
	if err != nil {
		appLog.Error("缓存初始化失败", "err", err)
		return
	}

	// 泛型读写：Go 方法不能带类型参数，所以是包级函数
	if err := cache.Put(ctx, c, "user:1", User{ID: 1, Name: "tom"}, 10*time.Minute); err != nil {
		appLog.Error("写缓存失败", "err", err)
		return
	}
	user, ok, err := cache.Get[User](ctx, c, "user:1")
	if err != nil {
		appLog.Error("读缓存失败", "err", err)
		return
	}
	if ok {
		appLog.Info("缓存命中", "id", user.ID, "name", user.Name)
	}

	// 永久缓存：PutForever / RememberForever 只是 TTL=0 的别名
	if err := cache.PutForever(ctx, c, "site:config", map[string]string{"site": "demo"}); err != nil {
		appLog.Error("写永久缓存失败", "err", err)
		return
	}
	if _, err := cache.RememberForever(ctx, c, "site:config2", func(ctx context.Context) (map[string]string, error) {
		return map[string]string{"site": "demo2"}, nil
	}); err != nil {
		appLog.Error("RememberForever 失败", "err", err)
		return
	}

	// Remember：未命中调用 loader 并回填；同一个 Cache 实例内并发同 key 只执行一次 loader
	user, err = cache.Remember(ctx, c, "user:2", time.Minute, func(ctx context.Context) (User, error) {
		return User{ID: 2, Name: "jerry"}, nil
	})
	if err != nil {
		appLog.Error("Remember 失败", "err", err)
		return
	}
	appLog.Info("Remember", "name", user.Name)

	// 原子取出并删除
	user, ok, err = cache.Pull[User](ctx, c, "user:2")
	if err != nil {
		appLog.Error("Pull 失败", "err", err)
		return
	}
	appLog.Info("Pull", "ok", ok, "name", user.Name)

	// 原子计数（新建 key 时设置 TTL；已有 key 保持原 TTL）
	n, err := c.Increment(ctx, "hits", 1, time.Hour)
	if err != nil {
		appLog.Error("Increment 失败", "err", err)
		return
	}
	appLog.Info("hits", "n", n)

	// 清除本缓存前缀下的全部 key（CACHE_PREFIX 为空时会拒绝）
	// if err := c.ClearPrefix(ctx); err != nil { ... }
}
