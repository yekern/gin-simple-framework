package database_test

import (
	"path/filepath"
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/yekern/gin-simple-framework/database"
	_ "github.com/yekern/gin-simple-framework/examples/database/migrations"
)

func TestSchemaMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migration.sqlite")
	db, err := gorm.Open(sqlitedriver.Open(path), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Fatalf("close sqlite: %v", err)
		}
	})

	ctx := t.Context()
	if err := database.Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	var createSQL string
	if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'users'").Scan(&createSQL).Error; err != nil {
		t.Fatalf("read users schema: %v", err)
	}
	if createSQL == "" {
		t.Fatal("users table not created by example migrations")
	}
	var columns []string
	if err := db.Raw("SELECT name FROM pragma_table_info('users')").Scan(&columns).Error; err != nil {
		t.Fatalf("pragma_table_info: %v", err)
	}
	foundPhone := false
	for _, column := range columns {
		if column == "phone" {
			foundPhone = true
		}
	}
	if !foundPhone {
		t.Fatalf("users missing phone column after example migrations: %v", columns)
	}

	status, err := database.MigrateStatus(ctx, db)
	if err != nil {
		t.Fatalf("MigrateStatus: %v", err)
	}
	if len(status) != 2 {
		t.Fatalf("status len = %d, want 2", len(status))
	}
	if status[0].ID != "20261222_create_users" || status[1].ID != "20261223_add_phone_to_users" {
		t.Fatalf("status ids = %+v", status)
	}
	for _, item := range status {
		if !item.Applied || item.Batch != 1 || item.AppliedAt.IsZero() {
			t.Fatalf("status item = %+v, want applied in batch 1", item)
		}
	}

	if err := database.Rollback(ctx, db); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	var tableCount int64
	if err := db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'users'").Scan(&tableCount).Error; err != nil {
		t.Fatalf("count users table: %v", err)
	}
	if tableCount != 0 {
		t.Fatalf("users table still exists after rollback")
	}
	var migrationCount int64
	if err := db.Raw("SELECT COUNT(*) FROM schema_migrations").Scan(&migrationCount).Error; err != nil {
		t.Fatalf("count schema_migrations: %v", err)
	}
	if migrationCount != 0 {
		t.Fatalf("schema_migrations rows after rollback = %d, want 0", migrationCount)
	}
	status, err = database.MigrateStatus(ctx, db)
	if err != nil {
		t.Fatalf("MigrateStatus after rollback: %v", err)
	}
	for _, item := range status {
		if item.Applied || item.Batch != 0 || !item.AppliedAt.Equal(time.Time{}) {
			t.Fatalf("status after rollback = %+v", item)
		}
	}
}
