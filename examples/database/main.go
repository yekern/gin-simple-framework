// database 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 database 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"log/slog"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/examples/database/factories"
	_ "github.com/yekern/gin-simple-framework/examples/database/migrations" // 触发各迁移文件的 init 注册
	"github.com/yekern/gin-simple-framework/examples/database/models"
	"github.com/yekern/gin-simple-framework/examples/database/seeders"
	"github.com/yekern/gin-simple-framework/logging"
)

func main() {
	env := config.NewEnv(".env")
	dbCfg := database.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		return
	}

	// 和 logging 设计一致：启动时初始化一次 logger，之后所有组件共用同一个输出
	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		return
	}
	defer closeLog()
	slog.SetDefault(logger) // 可选：让直接用 slog.Default() 的代码也走同一输出

	// 业务自己的日志带 component；gorm SQL 日志由 database 内部带 component=gorm + connection=<名字>
	appLog := logger.With("component", "app")

	ctx := context.Background()

	// Open 接收的就是 logging.New 出来的同一个 *slog.Logger；database 不另建日志输出
	dbm, err := database.Open(ctx, dbCfg, logger)
	if err != nil {
		appLog.Error("数据库连接失败", "err", err)
		return
	}
	defer dbm.Close()

	// 默认连接；多数据源时可按名字取：readDB, err := dbm.DB("read")
	db := dbm.Default()

	// 迁移：每个迁移一个文件（Up/Down 两个方法），首次导入 migrations 包时 init 自动登记
	if err := database.Migrate(ctx, db); err != nil {
		appLog.Error("迁移失败", "err", err)
		return
	}

	// 工厂：每个模型一个文件（examples/database/factories/user_factory.go）
	// WithSeed 只为测试/可复现数据；正常演示可以直接 NewUserFactory().Create(ctx, db)
	user, err := factories.NewUserFactory().WithSeed(42).State(func(u models.User) models.User {
		u.Name = "tom"
		return u
	}).Create(ctx, db)
	if err != nil {
		appLog.Error("创建用户失败", "err", err)
		return
	}
	appLog.Info("用户已创建", "id", user.ID, "email", user.Email)

	// 填充：每个 seeder 一个文件，All() 按顺序返回（examples/database/seeders/）
	if err := database.Seed(ctx, db, seeders.All()...); err != nil {
		appLog.Error("填充失败", "err", err)
		return
	}

	// 迁移状态查询（migrate / migrate:status CLI 复用同一函数）
	status, err := database.MigrateStatus(ctx, db)
	if err != nil {
		appLog.Error("读取迁移状态失败", "err", err)
		return
	}
	for _, m := range status {
		appLog.Info("迁移状态", "id", m.ID, "applied", m.Applied, "batch", m.Batch)
	}

	// 之后就是原生 gorm 查询
	var count int64
	if err := db.WithContext(ctx).Model(&models.User{}).Count(&count).Error; err != nil {
		appLog.Error("统计失败", "err", err)
		return
	}
	appLog.Info("用户总数", "count", count)

	// 多数据源示例（需要在 .env 配置 DB_CONNECTIONS=main,read）
	// readDB, err := dbm.DB("read")
	// if err != nil { ... }
	// _ = readDB
}
