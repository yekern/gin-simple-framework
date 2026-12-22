package queue

import (
	"context"
	"errors"
	"fmt"

	"github.com/yekern/gin-simple-framework/database"
)

func queueTableName(table string) (string, error) {
	if table == "" {
		return defaultTable, nil
	}
	if !tableNamePattern.MatchString(table) {
		return "", fmt.Errorf("queue: invalid table name %q", table)
	}
	return table, nil
}

// CreateTable creates the queue jobs table and its indexes using the existing
// database schema builder. An empty table name uses the default queue_jobs.
func CreateTable(ctx context.Context, s *database.Schema, table string) error {
	if s == nil {
		return errors.New("queue: schema must not be nil")
	}
	name, err := queueTableName(table)
	if err != nil {
		return err
	}
	return database.NewSchema(ctx, s.DB()).Create(name, func(t *database.Table) {
		t.Comment("队列任务表")
		t.String("id", 36).Primary().Comment("作业 ID")
		t.String("queue", 191).NotNull().Index().Comment("队列名")
		t.Text("payload").NotNull().Comment("作业信封 JSON")
		t.Integer("attempts").NotNull().Default(0).Comment("已领取次数")
		t.BigInteger("available_at").NotNull().Index().Comment("可领取时间（Unix 毫秒）")
		t.BigInteger("reserved_until").Nullable().Index().Comment("租约到期时间（Unix 毫秒）")
		t.BigInteger("created_at").NotNull().Comment("入队时间（Unix 毫秒）")
	})
}

// DropTable drops the queue jobs table using the existing schema builder.
// An empty table name uses the default queue_jobs.
func DropTable(ctx context.Context, s *database.Schema, table string) error {
	if s == nil {
		return errors.New("queue: schema must not be nil")
	}
	name, err := queueTableName(table)
	if err != nil {
		return err
	}
	return database.NewSchema(ctx, s.DB()).DropTable(name)
}
