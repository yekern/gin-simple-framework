package commands

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/database"
)

var (
	consoleMigrationsOnce sync.Once
	testMigrations        = []string{
		"20261222_000001_console_widgets",
		"20261222_000002_console_notes",
	}
)

type consoleTestMigration struct{}

func (consoleTestMigration) Up(context.Context, *database.Schema) error   { return nil }
func (consoleTestMigration) Down(context.Context, *database.Schema) error { return nil }

func registerConsoleTestMigrations() {
	consoleMigrationsOnce.Do(func() {
		for _, id := range testMigrations {
			database.Register(id, consoleTestMigration{})
		}
	})
}

func openCommandTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlitedriver.Open(":memory:"), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func runDBCommand(t *testing.T, cmd console.Command, args ...string) (int, string, string) {
	t.Helper()
	app, out, errBuf := newCommandsApp(t, cmd)
	code := app.Run(context.Background(), append([]string{cmd.Name()}, args...))
	return code, out.String(), errBuf.String()
}

type statusRow struct {
	ID        string
	Status    string
	Batch     string
	AppliedAt string
}

func parseStatusOutput(t *testing.T, output string) ([]string, []statusRow) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	if len(lines) == 0 {
		t.Fatalf("empty status output")
	}
	header := strings.Fields(lines[0])
	if len(header) != 4 {
		t.Fatalf("header fields = %v", header)
	}
	rows := make([]statusRow, 0, len(lines)-1)
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			t.Fatalf("row fields = %v (line %q)", fields, line)
		}
		rows = append(rows, statusRow{
			ID:        fields[0],
			Status:    fields[1],
			Batch:     fields[2],
			AppliedAt: fields[3],
		})
	}
	return header, rows
}

func findStatusRow(t *testing.T, rows []statusRow, id string) statusRow {
	t.Helper()
	for _, row := range rows {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("status row %q not found in %v", id, rows)
	return statusRow{}
}

func TestDB(t *testing.T) {
	registerConsoleTestMigrations()

	t.Run("command metadata", func(t *testing.T) {
		db := openCommandTestDB(t)
		cases := []struct {
			cmd  console.Command
			name string
		}{
			{cmd: DBMigrate(db), name: "db:migrate"},
			{cmd: DBRollback(db), name: "db:migrate:rollback"},
			{cmd: DBMigrateStatus(db), name: "db:migrate:status"},
			{cmd: DBSeed(db), name: "db:seed"},
		}
		for _, tc := range cases {
			if tc.cmd.Name() != tc.name {
				t.Fatalf("command name = %q, want %q", tc.cmd.Name(), tc.name)
			}
			if tc.cmd.Description() == "" {
				t.Fatalf("command %q has empty description", tc.name)
			}
		}
	})

	t.Run("migrate status rollback flow", func(t *testing.T) {
		db := openCommandTestDB(t)

		code, out, errBuf := runDBCommand(t, DBMigrateStatus(db))
		if code != 0 || errBuf != "" {
			t.Fatalf("status before migrate: code=%d stderr=%q", code, errBuf)
		}
		header, rows := parseStatusOutput(t, out)
		wantHeader := []string{"ID", "STATUS", "BATCH", "APPLIED_AT"}
		for i, want := range wantHeader {
			if header[i] != want {
				t.Fatalf("header = %v, want %v", header, wantHeader)
			}
		}
		if len(rows) != len(testMigrations) {
			t.Fatalf("row count = %d, want %d", len(rows), len(testMigrations))
		}
		for _, id := range testMigrations {
			row := findStatusRow(t, rows, id)
			if row.Status != "pending" || row.Batch != "-" || row.AppliedAt != "-" {
				t.Fatalf("pending row = %+v", row)
			}
		}

		code, out, errBuf = runDBCommand(t, DBMigrate(db))
		if code != 0 || errBuf != "" {
			t.Fatalf("migrate: code=%d stderr=%q", code, errBuf)
		}
		if out != "migrate: ok\n" {
			t.Fatalf("migrate stdout = %q", out)
		}

		code, out, errBuf = runDBCommand(t, DBMigrate(db))
		if code != 0 || errBuf != "" {
			t.Fatalf("migrate again: code=%d stderr=%q", code, errBuf)
		}
		if out != "migrate: ok\n" {
			t.Fatalf("second migrate stdout = %q", out)
		}

		code, out, errBuf = runDBCommand(t, DBMigrateStatus(db))
		if code != 0 || errBuf != "" {
			t.Fatalf("status after migrate: code=%d stderr=%q", code, errBuf)
		}
		_, rows = parseStatusOutput(t, out)
		for _, id := range testMigrations {
			row := findStatusRow(t, rows, id)
			if row.Status != "applied" {
				t.Fatalf("status = %q, want applied", row.Status)
			}
			if row.Batch != "1" {
				t.Fatalf("batch = %q, want 1", row.Batch)
			}
			if _, err := time.Parse(time.RFC3339, row.AppliedAt); err != nil {
				t.Fatalf("applied_at %q is not RFC3339: %v", row.AppliedAt, err)
			}
		}

		if err := db.Table("schema_migrations").Where("1 = 1").Update("batch", 7).Error; err != nil {
			t.Fatalf("update batch: %v", err)
		}
		code, out, errBuf = runDBCommand(t, DBMigrateStatus(db))
		if code != 0 || errBuf != "" {
			t.Fatalf("status after batch update: code=%d stderr=%q", code, errBuf)
		}
		_, rows = parseStatusOutput(t, out)
		for _, id := range testMigrations {
			row := findStatusRow(t, rows, id)
			if row.Batch != "7" {
				t.Fatalf("batch after update = %q, want 7", row.Batch)
			}
		}

		code, out, errBuf = runDBCommand(t, DBRollback(db))
		if code != 0 || errBuf != "" {
			t.Fatalf("rollback: code=%d stderr=%q", code, errBuf)
		}
		if out != "rollback: ok\n" {
			t.Fatalf("rollback stdout = %q", out)
		}

		code, out, errBuf = runDBCommand(t, DBMigrateStatus(db))
		if code != 0 || errBuf != "" {
			t.Fatalf("status after rollback: code=%d stderr=%q", code, errBuf)
		}
		_, rows = parseStatusOutput(t, out)
		for _, id := range testMigrations {
			row := findStatusRow(t, rows, id)
			if row.Status != "pending" || row.Batch != "-" || row.AppliedAt != "-" {
				t.Fatalf("row after rollback = %+v", row)
			}
		}
	})

	t.Run("database errors propagate", func(t *testing.T) {
		commands := []struct {
			name string
			cmd  console.Command
		}{
			{name: "migrate", cmd: DBMigrate(nil)},
			{name: "rollback", cmd: DBRollback(nil)},
			{name: "status", cmd: DBMigrateStatus(nil)},
		}
		for _, tc := range commands {
			t.Run(tc.name, func(t *testing.T) {
				code, out, errBuf := runDBCommand(t, tc.cmd)
				if code != 1 {
					t.Fatalf("exit code = %d, want 1", code)
				}
				if out != "" {
					t.Fatalf("stdout = %q", out)
				}
				if !strings.Contains(errBuf, "error:") || !strings.Contains(errBuf, "gorm db is nil") {
					t.Fatalf("stderr = %q", errBuf)
				}
			})
		}
	})

	t.Run("seed all and select one", func(t *testing.T) {
		db := openCommandTestDB(t)
		var ran []string
		s1 := &recordingSeeder{name: "users", log: &ran}
		s2 := &recordingSeeder{name: "posts", log: &ran}

		code, out, errBuf := runDBCommand(t, DBSeed(db, s1, s2))
		if code != 0 || errBuf != "" {
			t.Fatalf("seed all: code=%d stderr=%q", code, errBuf)
		}
		if out != "seed: ok (2)\n" {
			t.Fatalf("seed all stdout = %q", out)
		}
		if strings.Join(ran, ",") != "users,posts" {
			t.Fatalf("ran seeders = %v", ran)
		}

		ran = nil
		code, out, errBuf = runDBCommand(t, DBSeed(db, s1, s2), "posts")
		if code != 0 || errBuf != "" {
			t.Fatalf("seed one: code=%d stderr=%q", code, errBuf)
		}
		if out != "seed: ok (1)\n" {
			t.Fatalf("seed one stdout = %q", out)
		}
		if strings.Join(ran, ",") != "posts" {
			t.Fatalf("ran seeders = %v, want only posts", ran)
		}

		ran = nil
		code, out, errBuf = runDBCommand(t, DBSeed(db))
		if code != 0 || errBuf != "" {
			t.Fatalf("seed none: code=%d stderr=%q", code, errBuf)
		}
		if out != "seed: ok (0)\n" {
			t.Fatalf("seed none stdout = %q", out)
		}
		if len(ran) != 0 {
			t.Fatalf("ran seeders = %v", ran)
		}
	})

	t.Run("seed unknown name", func(t *testing.T) {
		db := openCommandTestDB(t)
		var ran []string
		s1 := &recordingSeeder{name: "users", log: &ran}
		code, out, errBuf := runDBCommand(t, DBSeed(db, s1), "missing")
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out != "" {
			t.Fatalf("stdout = %q", out)
		}
		if !strings.Contains(errBuf, "not found") || !strings.Contains(errBuf, `"missing"`) {
			t.Fatalf("stderr = %q", errBuf)
		}
		if len(ran) != 0 {
			t.Fatalf("ran seeders = %v", ran)
		}
	})

	t.Run("seed too many args is usage error", func(t *testing.T) {
		db := openCommandTestDB(t)
		code, out, errBuf := runDBCommand(t, DBSeed(db), "one", "two")
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		if out != "" {
			t.Fatalf("stdout = %q", out)
		}
		if !strings.Contains(errBuf, "error: 最多接收一个 seeder 名称参数") {
			t.Fatalf("stderr = %q", errBuf)
		}
		if !strings.Contains(errBuf, "Usage: app db:seed [flags] [args]") {
			t.Fatalf("stderr missing usage: %q", errBuf)
		}
	})

	t.Run("seed error propagates", func(t *testing.T) {
		db := openCommandTestDB(t)
		var ran []string
		failing := &recordingSeeder{name: "broken", log: &ran, err: errors.New("boom")}
		code, out, errBuf := runDBCommand(t, DBSeed(db, failing))
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out != "" {
			t.Fatalf("stdout = %q", out)
		}
		if !strings.Contains(errBuf, "error:") || !strings.Contains(errBuf, "broken") || !strings.Contains(errBuf, "boom") {
			t.Fatalf("stderr = %q", errBuf)
		}
	})

	t.Run("seed nil seeder with all selection fails", func(t *testing.T) {
		db := openCommandTestDB(t)
		code, out, errBuf := runDBCommand(t, DBSeed(db, nil))
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out != "" {
			t.Fatalf("stdout = %q", out)
		}
		if !strings.Contains(errBuf, "seeder is nil") {
			t.Fatalf("stderr = %q", errBuf)
		}
	})
}

type recordingSeeder struct {
	name string
	log  *[]string
	err  error
}

func (s *recordingSeeder) Name() string { return s.name }

func (s *recordingSeeder) Run(context.Context, *gorm.DB) error {
	if s.log != nil {
		*s.log = append(*s.log, s.name)
	}
	return s.err
}
