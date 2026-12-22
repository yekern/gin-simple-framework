package commands

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/database"
)

type dbMigrateCommand struct {
	db *gorm.DB
}

// DBMigrate returns the db:migrate command.
func DBMigrate(db *gorm.DB) console.Command {
	return &dbMigrateCommand{db: db}
}

func (c *dbMigrateCommand) Name() string { return "db:migrate" }

func (c *dbMigrateCommand) Description() string { return "执行数据库迁移" }

func (c *dbMigrateCommand) Run(ctx context.Context, cmd *console.Context) error {
	if err := database.Migrate(ctx, c.db); err != nil {
		return err
	}
	cmd.Line("migrate: ok")
	return nil
}

type dbRollbackCommand struct {
	db *gorm.DB
}

// DBRollback returns the db:migrate:rollback command.
func DBRollback(db *gorm.DB) console.Command {
	return &dbRollbackCommand{db: db}
}

func (c *dbRollbackCommand) Name() string { return "db:migrate:rollback" }

func (c *dbRollbackCommand) Description() string { return "回滚最后一批数据库迁移" }

func (c *dbRollbackCommand) Run(ctx context.Context, cmd *console.Context) error {
	if err := database.Rollback(ctx, c.db); err != nil {
		return err
	}
	cmd.Line("rollback: ok")
	return nil
}

type dbMigrateStatusCommand struct {
	db *gorm.DB
}

// DBMigrateStatus returns the db:migrate:status command.
func DBMigrateStatus(db *gorm.DB) console.Command {
	return &dbMigrateStatusCommand{db: db}
}

func (c *dbMigrateStatusCommand) Name() string { return "db:migrate:status" }

func (c *dbMigrateStatusCommand) Description() string { return "查看数据库迁移状态" }

func (c *dbMigrateStatusCommand) Run(ctx context.Context, cmd *console.Context) error {
	statuses, err := database.MigrateStatus(ctx, c.db)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(statuses))
	for _, item := range statuses {
		status := "pending"
		batch := "-"
		appliedAt := "-"
		if item.Applied {
			status = "applied"
			batch = strconv.Itoa(item.Batch)
			appliedAt = item.AppliedAt.Format(time.RFC3339)
		}
		rows = append(rows, []string{item.ID, status, batch, appliedAt})
	}
	cmd.Table([]string{"ID", "STATUS", "BATCH", "APPLIED_AT"}, rows)
	return nil
}

type dbSeedCommand struct {
	db      *gorm.DB
	seeders []database.Seeder
}

// DBSeed returns the db:seed command; with a positional name it runs only the
// seeder matching that Name.
func DBSeed(db *gorm.DB, seeders ...database.Seeder) console.Command {
	return &dbSeedCommand{db: db, seeders: append([]database.Seeder(nil), seeders...)}
}

func (c *dbSeedCommand) Name() string { return "db:seed" }

func (c *dbSeedCommand) Description() string { return "执行数据填充" }

func (c *dbSeedCommand) Run(ctx context.Context, cmd *console.Context) error {
	switch cmd.NArg() {
	case 0:
		if err := database.Seed(ctx, c.db, c.seeders...); err != nil {
			return err
		}
		cmd.Linef("seed: ok (%d)", len(c.seeders))
		return nil
	case 1:
		name := cmd.Arg(0)
		var selected database.Seeder
		for _, seeder := range c.seeders {
			if seeder == nil {
				continue
			}
			if seeder.Name() == name {
				selected = seeder
				break
			}
		}
		if selected == nil {
			return fmt.Errorf("database: seeder %q not found", name)
		}
		if err := database.Seed(ctx, c.db, selected); err != nil {
			return err
		}
		cmd.Line("seed: ok (1)")
		return nil
	default:
		return console.Usagef("最多接收一个 seeder 名称参数")
	}
}
