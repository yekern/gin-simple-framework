package database

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

const migrationsTable = "schema_migrations"

// ErrIrreversible marks a migration whose Down cannot undo its Up.
var ErrIrreversible = errors.New("database: migration is irreversible")

// Migration is one versioned schema change. Up applies the change and Down
// reverts it.
type Migration interface {
	Up(ctx context.Context, s *Schema) error
	Down(ctx context.Context, s *Schema) error
}

// MigrationStatus reports one registered migration and its applied state.
type MigrationStatus struct {
	ID        string
	Applied   bool
	Batch     int
	AppliedAt time.Time
}

type migrationEntry struct {
	id        string
	migration Migration
}

var (
	migrationRegistryMu sync.Mutex
	migrationRegistry   []migrationEntry
)

// Register adds m under id. Migration files call it from init(). The registry
// is validated by Migrate, Rollback and MigrateStatus before any SQL runs.
func Register(id string, m Migration) {
	migrationRegistryMu.Lock()
	defer migrationRegistryMu.Unlock()
	migrationRegistry = append(migrationRegistry, migrationEntry{id: id, migration: m})
}

func registeredMigrations() ([]migrationEntry, error) {
	migrationRegistryMu.Lock()
	entries := append([]migrationEntry(nil), migrationRegistry...)
	migrationRegistryMu.Unlock()

	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if strings.TrimSpace(entry.id) == "" {
			return nil, errors.New("database: migration: id must not be empty")
		}
		if entry.migration == nil {
			return nil, fmt.Errorf("database: migration %q: migration is nil", entry.id)
		}
		if _, exists := seen[entry.id]; exists {
			return nil, fmt.Errorf("database: migration: duplicate id %q", entry.id)
		}
		seen[entry.id] = struct{}{}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].id < entries[j].id })
	return entries, nil
}

type migrationRecord struct {
	ID        string    `gorm:"column:id;primaryKey"`
	Batch     int       `gorm:"column:batch"`
	AppliedAt time.Time `gorm:"column:applied_at"`
}

func prepareMigrations(ctx context.Context, db *gorm.DB) (*Schema, []migrationEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	entries, err := registeredMigrations()
	if err != nil {
		return nil, nil, err
	}
	if db == nil {
		return nil, nil, errors.New("database: migration: gorm db is nil")
	}
	s := NewSchema(ctx, db)
	if err := s.validateDialect(); err != nil {
		return nil, nil, err
	}
	if err := ensureMigrationsTable(ctx, s); err != nil {
		return nil, nil, err
	}
	return s, entries, nil
}

func ensureMigrationsTable(ctx context.Context, s *Schema) error {
	if s.db.WithContext(ctx).Migrator().HasTable(migrationsTable) {
		return nil
	}
	if err := s.Create(migrationsTable, func(t *Table) {
		t.String("id", 255).Primary()
		t.Integer("batch").NotNull()
		t.Timestamp("applied_at").NotNull()
	}); err != nil {
		return fmt.Errorf("database: migration: create %s table: %w", migrationsTable, err)
	}
	return nil
}

func loadMigrationRecords(ctx context.Context, db *gorm.DB) ([]migrationRecord, error) {
	var records []migrationRecord
	if err := db.WithContext(ctx).Table(migrationsTable).Find(&records).Error; err != nil {
		return nil, fmt.Errorf("database: migration: load %s: %w", migrationsTable, err)
	}
	return records, nil
}

func migrationNow(db *gorm.DB) time.Time {
	if db != nil && db.Config != nil && db.Config.NowFunc != nil {
		return db.Config.NowFunc()
	}
	return time.Now()
}

// Migrate applies every registered migration that has not been applied yet in
// ascending ID order. All migrations that succeed in this call share the next
// batch number. The first failure stops the run and keeps already-applied
// records.
func Migrate(ctx context.Context, db *gorm.DB) error {
	s, entries, err := prepareMigrations(ctx, db)
	if err != nil {
		return err
	}
	ctx = s.ctx
	records, err := loadMigrationRecords(ctx, db)
	if err != nil {
		return err
	}
	applied := make(map[string]struct{}, len(records))
	maxBatch := 0
	for _, record := range records {
		applied[record.ID] = struct{}{}
		if record.Batch > maxBatch {
			maxBatch = record.Batch
		}
	}
	batch := maxBatch + 1

	for _, entry := range entries {
		if _, exists := applied[entry.id]; exists {
			continue
		}
		if err := entry.migration.Up(ctx, s); err != nil {
			return fmt.Errorf("database: migration %q up: %w", entry.id, err)
		}
		record := migrationRecord{ID: entry.id, Batch: batch, AppliedAt: migrationNow(db)}
		if err := db.WithContext(ctx).Table(migrationsTable).Create(&record).Error; err != nil {
			return fmt.Errorf("database: migration %q: record applied: %w", entry.id, err)
		}
	}
	return nil
}

// Rollback reverts the last batch of applied migrations in descending ID order,
// deleting each record after its Down succeeds. The first failure stops the run.
func Rollback(ctx context.Context, db *gorm.DB) error {
	s, entries, err := prepareMigrations(ctx, db)
	if err != nil {
		return err
	}
	ctx = s.ctx
	records, err := loadMigrationRecords(ctx, db)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}
	maxBatch := 0
	for _, record := range records {
		if record.Batch > maxBatch {
			maxBatch = record.Batch
		}
	}

	lastBatch := make([]migrationRecord, 0, len(records))
	for _, record := range records {
		if record.Batch == maxBatch {
			lastBatch = append(lastBatch, record)
		}
	}
	sort.Slice(lastBatch, func(i, j int) bool { return lastBatch[i].ID > lastBatch[j].ID })

	byID := make(map[string]Migration, len(entries))
	for _, entry := range entries {
		byID[entry.id] = entry.migration
	}
	for _, record := range lastBatch {
		migration, ok := byID[record.ID]
		if !ok {
			return fmt.Errorf("database: migration %q: recorded migration is not registered", record.ID)
		}
		if err := migration.Down(ctx, s); err != nil {
			return fmt.Errorf("database: migration %q down: %w", record.ID, err)
		}
		if err := db.WithContext(ctx).Table(migrationsTable).Where("id = ?", record.ID).Delete(&migrationRecord{}).Error; err != nil {
			return fmt.Errorf("database: migration %q: delete record: %w", record.ID, err)
		}
	}
	return nil
}

// MigrateStatus returns every registered migration in ascending ID order with
// its applied state. Unapplied migrations have Batch 0 and a zero AppliedAt.
func MigrateStatus(ctx context.Context, db *gorm.DB) ([]MigrationStatus, error) {
	s, entries, err := prepareMigrations(ctx, db)
	if err != nil {
		return nil, err
	}
	records, err := loadMigrationRecords(s.ctx, db)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]migrationRecord, len(records))
	for _, record := range records {
		byID[record.ID] = record
	}
	status := make([]MigrationStatus, 0, len(entries))
	for _, entry := range entries {
		item := MigrationStatus{ID: entry.id}
		if record, ok := byID[entry.id]; ok {
			item.Applied = true
			item.Batch = record.Batch
			item.AppliedAt = record.AppliedAt
		}
		status = append(status, item)
	}
	return status, nil
}
