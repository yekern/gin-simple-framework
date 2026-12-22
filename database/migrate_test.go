package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func resetRegistryForTest(t *testing.T) {
	t.Helper()
	migrationRegistryMu.Lock()
	saved := migrationRegistry
	migrationRegistry = nil
	migrationRegistryMu.Unlock()
	t.Cleanup(func() {
		migrationRegistryMu.Lock()
		migrationRegistry = saved
		migrationRegistryMu.Unlock()
	})
}

type testMigration struct {
	up   func(context.Context, *Schema) error
	down func(context.Context, *Schema) error
}

func (m testMigration) Up(ctx context.Context, s *Schema) error {
	if m.up != nil {
		return m.up(ctx, s)
	}
	return nil
}

func (m testMigration) Down(ctx context.Context, s *Schema) error {
	if m.down != nil {
		return m.down(ctx, s)
	}
	return nil
}

func sqliteTableExistsWithDB(t *testing.T, db *gorm.DB, table string) bool {
	t.Helper()
	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&count).Error; err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	return count > 0
}

func sqliteColumns(t *testing.T, db *gorm.DB, table string) []string {
	t.Helper()
	var columns []string
	query := fmt.Sprintf("SELECT name FROM pragma_table_info('%s')", strings.ReplaceAll(table, "'", "''"))
	if err := db.Raw(query).Scan(&columns).Error; err != nil {
		t.Fatalf("pragma_table_info(%s): %v", table, err)
	}
	return columns
}

func hasString(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

type migrationRow struct {
	ID        string    `gorm:"column:id"`
	Batch     int       `gorm:"column:batch"`
	AppliedAt time.Time `gorm:"column:applied_at"`
}

func loadMigrationRows(t *testing.T, db *gorm.DB) []migrationRow {
	t.Helper()
	var rows []migrationRow
	if err := db.Raw("SELECT id, batch, applied_at FROM schema_migrations ORDER BY id").Scan(&rows).Error; err != nil {
		t.Fatalf("load schema_migrations: %v", err)
	}
	return rows
}

func TestMigrationRegistry(t *testing.T) {
	t.Run("invalid registry fails before SQL", func(t *testing.T) {
		cases := []struct {
			name    string
			entries []migrationEntry
		}{
			{name: "empty id", entries: []migrationEntry{{id: "", migration: testMigration{}}}},
			{name: "whitespace id", entries: []migrationEntry{{id: "  ", migration: testMigration{}}}},
			{name: "nil migration", entries: []migrationEntry{{id: "m1", migration: nil}}},
			{name: "duplicate id", entries: []migrationEntry{
				{id: "m1", migration: testMigration{}},
				{id: "m1", migration: testMigration{}},
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				resetRegistryForTest(t)
				for _, entry := range tc.entries {
					Register(entry.id, entry.migration)
				}
				recorder := newSchemaRecorder(t, "sqlite")
				recorder.capture.reset()
				checks := []struct {
					name string
					run  func() error
				}{
					{name: "migrate", run: func() error { return Migrate(t.Context(), recorder.schema.db) }},
					{name: "rollback", run: func() error { return Rollback(t.Context(), recorder.schema.db) }},
					{name: "status", run: func() error {
						_, err := MigrateStatus(t.Context(), recorder.schema.db)
						return err
					}},
				}
				for _, check := range checks {
					t.Run(check.name, func(t *testing.T) {
						if err := check.run(); err == nil {
							t.Fatalf("%s should fail for invalid registry", check.name)
						}
						if got := recorder.statements(); len(got) != 0 {
							t.Fatalf("%s executed SQL with invalid registry: %#v", check.name, got)
						}
					})
				}
			})
		}
	})

	t.Run("nil db", func(t *testing.T) {
		resetRegistryForTest(t)
		Register("m1", testMigration{})
		if err := Migrate(t.Context(), nil); err == nil {
			t.Fatal("Migrate with nil db should fail")
		}
		if err := Rollback(t.Context(), nil); err == nil {
			t.Fatal("Rollback with nil db should fail")
		}
		if _, err := MigrateStatus(t.Context(), nil); err == nil {
			t.Fatal("MigrateStatus with nil db should fail")
		}
	})

	t.Run("registration order does not affect execution order", func(t *testing.T) {
		resetRegistryForTest(t)
		var order []string
		Register("m3", testMigration{up: func(context.Context, *Schema) error {
			order = append(order, "m3")
			return nil
		}})
		Register("m1", testMigration{up: func(context.Context, *Schema) error {
			order = append(order, "m1")
			return nil
		}})
		Register("m2", testMigration{up: func(context.Context, *Schema) error {
			order = append(order, "m2")
			return nil
		}})
		_, db := newSQLiteSchemaForTest(t)
		if err := Migrate(t.Context(), db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		want := []string{"m1", "m2", "m3"}
		if strings.Join(order, ",") != strings.Join(want, ",") {
			t.Fatalf("execution order = %v, want %v", order, want)
		}
	})
}

func TestMigrate(t *testing.T) {
	t.Run("creates table applies in order and shares batch", func(t *testing.T) {
		resetRegistryForTest(t)
		Register("20261223_add_extra", testMigration{up: func(ctx context.Context, s *Schema) error {
			return s.Table("items", func(t *Table) {
				t.String("extra", 20).Nullable()
			})
		}})
		Register("20261222_create_items", testMigration{up: func(ctx context.Context, s *Schema) error {
			return s.Create("items", func(t *Table) {
				t.ID()
				t.String("name", 32).NotNull()
			})
		}})
		_, db := newSQLiteSchemaForTest(t)

		ctx := context.WithValue(t.Context(), struct{}{}, "migrate")
		if err := Migrate(ctx, db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		if !sqliteTableExistsWithDB(t, db, "schema_migrations") {
			t.Fatal("schema_migrations table not created")
		}
		migrationColumns := sqliteColumns(t, db, "schema_migrations")
		for _, want := range []string{"id", "batch", "applied_at"} {
			if !hasString(migrationColumns, want) {
				t.Fatalf("schema_migrations missing column %q: %v", want, migrationColumns)
			}
		}
		itemColumns := sqliteColumns(t, db, "items")
		for _, want := range []string{"id", "name", "extra"} {
			if !hasString(itemColumns, want) {
				t.Fatalf("items missing column %q: %v", want, itemColumns)
			}
		}

		rows := loadMigrationRows(t, db)
		if len(rows) != 2 {
			t.Fatalf("migration rows = %d, want 2", len(rows))
		}
		if rows[0].ID != "20261222_create_items" || rows[1].ID != "20261223_add_extra" {
			t.Fatalf("recorded order = %q, %q", rows[0].ID, rows[1].ID)
		}
		for _, row := range rows {
			if row.Batch != 1 {
				t.Fatalf("row %q batch = %d, want 1", row.ID, row.Batch)
			}
			if row.AppliedAt.IsZero() {
				t.Fatalf("row %q applied_at is zero", row.ID)
			}
		}
		firstApplied := rows[0].AppliedAt

		if err := Migrate(t.Context(), db); err != nil {
			t.Fatalf("second Migrate: %v", err)
		}
		rowsAgain := loadMigrationRows(t, db)
		if len(rowsAgain) != 2 {
			t.Fatalf("rows after second Migrate = %d, want 2", len(rowsAgain))
		}
		if !rowsAgain[0].AppliedAt.Equal(firstApplied) {
			t.Fatalf("second Migrate changed applied_at: %v -> %v", firstApplied, rowsAgain[0].AppliedAt)
		}

		Register("20261224_add_note", testMigration{up: func(ctx context.Context, s *Schema) error {
			return s.Table("items", func(t *Table) {
				t.String("note", 64).Nullable()
			})
		}})
		if err := Migrate(t.Context(), db); err != nil {
			t.Fatalf("third Migrate: %v", err)
		}
		rows = loadMigrationRows(t, db)
		if len(rows) != 3 {
			t.Fatalf("rows after third Migrate = %d, want 3", len(rows))
		}
		if rows[2].ID != "20261224_add_note" || rows[2].Batch != 2 {
			t.Fatalf("third migration row = %+v, want batch 2", rows[2])
		}
		if rows[0].Batch != 1 || rows[1].Batch != 1 {
			t.Fatalf("earlier rows changed batch: %+v", rows)
		}
	})

	t.Run("failure stops run and keeps earlier records", func(t *testing.T) {
		resetRegistryForTest(t)
		boom := errors.New("boom")
		var ran []string
		Register("m1", testMigration{up: func(ctx context.Context, s *Schema) error {
			ran = append(ran, "m1")
			return s.Create("first", func(t *Table) { t.ID() })
		}})
		Register("m2", testMigration{up: func(ctx context.Context, s *Schema) error {
			ran = append(ran, "m2")
			return boom
		}})
		Register("m3", testMigration{up: func(ctx context.Context, s *Schema) error {
			ran = append(ran, "m3")
			return s.Create("third", func(t *Table) { t.ID() })
		}})
		_, db := newSQLiteSchemaForTest(t)

		err := Migrate(t.Context(), db)
		if err == nil {
			t.Fatal("Migrate should fail")
		}
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want wrapping boom", err)
		}
		if !strings.Contains(err.Error(), `"m2"`) {
			t.Fatalf("err = %v, want migration id m2", err)
		}
		if strings.Join(ran, ",") != "m1,m2" {
			t.Fatalf("ran = %v, want [m1 m2]", ran)
		}
		if !sqliteTableExistsWithDB(t, db, "first") {
			t.Fatal("first table from successful migration was lost")
		}
		if sqliteTableExistsWithDB(t, db, "third") {
			t.Fatal("migration after failure should not run")
		}
		rows := loadMigrationRows(t, db)
		if len(rows) != 1 || rows[0].ID != "m1" || rows[0].Batch != 1 {
			t.Fatalf("rows after failure = %+v", rows)
		}
	})

	t.Run("callback receives ctx", func(t *testing.T) {
		resetRegistryForTest(t)
		type ctxKey struct{}
		want := "marker"
		got := ""
		Register("m1", testMigration{up: func(ctx context.Context, s *Schema) error {
			got, _ = ctx.Value(ctxKey{}).(string)
			return nil
		}})
		_, db := newSQLiteSchemaForTest(t)
		if err := Migrate(context.WithValue(t.Context(), ctxKey{}, want), db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		if got != want {
			t.Fatalf("Up ctx value = %q, want %q", got, want)
		}
	})
}

func TestMigrateStatus(t *testing.T) {
	resetRegistryForTest(t)
	Register("m2", testMigration{up: func(context.Context, *Schema) error { return nil }})
	Register("m1", testMigration{up: func(context.Context, *Schema) error { return nil }})
	_, db := newSQLiteSchemaForTest(t)

	status, err := MigrateStatus(t.Context(), db)
	if err != nil {
		t.Fatalf("MigrateStatus: %v", err)
	}
	if len(status) != 2 || status[0].ID != "m1" || status[1].ID != "m2" {
		t.Fatalf("status order = %+v", status)
	}
	for _, item := range status {
		if item.Applied || item.Batch != 0 || !item.AppliedAt.IsZero() {
			t.Fatalf("unapplied status = %+v", item)
		}
	}

	if err := Migrate(t.Context(), db); err != nil {
		t.Fatalf("Migrate first: %v", err)
	}
	Register("m3", testMigration{up: func(context.Context, *Schema) error { return nil }})
	if err := Migrate(t.Context(), db); err != nil {
		t.Fatalf("Migrate second: %v", err)
	}
	status, err = MigrateStatus(t.Context(), db)
	if err != nil {
		t.Fatalf("MigrateStatus after migrate: %v", err)
	}
	if len(status) != 3 || status[0].ID != "m1" || status[1].ID != "m2" || status[2].ID != "m3" {
		t.Fatalf("status order after migrate = %+v", status)
	}
	wantBatches := []int{1, 1, 2}
	for i, item := range status {
		if !item.Applied || item.Batch != wantBatches[i] || item.AppliedAt.IsZero() {
			t.Fatalf("applied status %d = %+v, want batch %d", i, item, wantBatches[i])
		}
	}
}

func TestRollback(t *testing.T) {
	tableMigration := func(table string, downOrder *[]string) testMigration {
		return testMigration{
			up: func(ctx context.Context, s *Schema) error {
				return s.Create(table, func(t *Table) { t.ID() })
			},
			down: func(ctx context.Context, s *Schema) error {
				if downOrder != nil {
					*downOrder = append(*downOrder, table)
				}
				return s.DropTable(table)
			},
		}
	}

	t.Run("rolls back last batch in reverse order", func(t *testing.T) {
		resetRegistryForTest(t)
		var downOrder []string
		Register("m1", tableMigration("t1", &downOrder))
		Register("m2", tableMigration("t2", &downOrder))
		_, db := newSQLiteSchemaForTest(t)
		if err := Migrate(t.Context(), db); err != nil {
			t.Fatalf("Migrate batch 1: %v", err)
		}
		Register("m3", tableMigration("t3", &downOrder))
		if err := Migrate(t.Context(), db); err != nil {
			t.Fatalf("Migrate batch 2: %v", err)
		}

		if err := Rollback(t.Context(), db); err != nil {
			t.Fatalf("Rollback batch 2: %v", err)
		}
		if strings.Join(downOrder, ",") != "t3" {
			t.Fatalf("down order = %v, want [t3]", downOrder)
		}
		if !sqliteTableExistsWithDB(t, db, "t1") || !sqliteTableExistsWithDB(t, db, "t2") {
			t.Fatal("rollback touched earlier batch")
		}
		if sqliteTableExistsWithDB(t, db, "t3") {
			t.Fatal("t3 still exists after rollback")
		}
		rows := loadMigrationRows(t, db)
		if len(rows) != 2 || rows[0].ID != "m1" || rows[1].ID != "m2" {
			t.Fatalf("rows after first rollback = %+v", rows)
		}

		if err := Rollback(t.Context(), db); err != nil {
			t.Fatalf("Rollback batch 1: %v", err)
		}
		if strings.Join(downOrder, ",") != "t3,t2,t1" {
			t.Fatalf("down order = %v, want [t3 t2 t1]", downOrder)
		}
		if sqliteTableExistsWithDB(t, db, "t1") || sqliteTableExistsWithDB(t, db, "t2") {
			t.Fatal("tables still exist after full rollback")
		}
		rows = loadMigrationRows(t, db)
		if len(rows) != 0 {
			t.Fatalf("rows after full rollback = %+v", rows)
		}

		if err := Rollback(t.Context(), db); err != nil {
			t.Fatalf("Rollback with nothing applied: %v", err)
		}
	})

	t.Run("down failure stops and keeps record", func(t *testing.T) {
		resetRegistryForTest(t)
		boom := errors.New("down failed")
		var downOrder []string
		Register("a", testMigration{down: func(context.Context, *Schema) error {
			downOrder = append(downOrder, "a")
			return boom
		}})
		Register("b", testMigration{down: func(context.Context, *Schema) error {
			downOrder = append(downOrder, "b")
			return nil
		}})
		_, db := newSQLiteSchemaForTest(t)
		if err := Migrate(t.Context(), db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}

		err := Rollback(t.Context(), db)
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want wrapping boom", err)
		}
		if strings.Join(downOrder, ",") != "b,a" {
			t.Fatalf("down order = %v, want [b a]", downOrder)
		}
		rows := loadMigrationRows(t, db)
		if len(rows) != 1 || rows[0].ID != "a" {
			t.Fatalf("rows after failed rollback = %+v, want only a", rows)
		}
	})

	t.Run("irreversible down wraps ErrIrreversible", func(t *testing.T) {
		resetRegistryForTest(t)
		Register("m1", testMigration{down: func(context.Context, *Schema) error {
			return ErrIrreversible
		}})
		_, db := newSQLiteSchemaForTest(t)
		if err := Migrate(t.Context(), db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		err := Rollback(t.Context(), db)
		if !errors.Is(err, ErrIrreversible) {
			t.Fatalf("err = %v, want ErrIrreversible", err)
		}
		rows := loadMigrationRows(t, db)
		if len(rows) != 1 || rows[0].ID != "m1" {
			t.Fatalf("rows after irreversible rollback = %+v", rows)
		}
	})

	t.Run("unregistered applied migration fails rollback", func(t *testing.T) {
		resetRegistryForTest(t)
		Register("m1", testMigration{})
		_, db := newSQLiteSchemaForTest(t)
		if err := Migrate(t.Context(), db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		resetRegistryForTest(t)
		Register("m2", testMigration{})
		err := Rollback(t.Context(), db)
		if err == nil {
			t.Fatal("Rollback should fail for unregistered applied migration")
		}
		if !strings.Contains(err.Error(), `"m1"`) {
			t.Fatalf("err = %v, want migration id m1", err)
		}
		rows := loadMigrationRows(t, db)
		if len(rows) != 1 || rows[0].ID != "m1" {
			t.Fatalf("rows after rejected rollback = %+v", rows)
		}
	})
}
