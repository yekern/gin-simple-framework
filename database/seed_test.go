package database_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	sqlitedriver "github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/examples/database/models"
	"github.com/yekern/gin-simple-framework/examples/database/seeders"
)

type funcSeeder struct {
	name string
	run  func(ctx context.Context, db *gorm.DB) error
}

func (s funcSeeder) Name() string { return s.name }

func (s funcSeeder) Run(ctx context.Context, db *gorm.DB) error {
	if s.run == nil {
		return nil
	}
	return s.run(ctx, db)
}

type seedRow struct {
	ID   uint `gorm:"primaryKey"`
	Name string
}

func openSeedDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seed.sqlite")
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
	return db
}

func selectSeeder(all []database.Seeder, name string) (database.Seeder, error) {
	for _, seeder := range all {
		if seeder.Name() == name {
			return seeder, nil
		}
	}
	return nil, fmt.Errorf("seeder %q not found", name)
}

func TestSeed(t *testing.T) {
	t.Run("runs in given order with ctx and db", func(t *testing.T) {
		db := openSeedDB(t)
		type ctxKey struct{}
		ctx := context.WithValue(t.Context(), ctxKey{}, "seed-ctx")

		var order []string
		var gotDB *gorm.DB
		var gotCtxVal any
		makeSeeder := func(name string) database.Seeder {
			return funcSeeder{name: name, run: func(ctx context.Context, got *gorm.DB) error {
				order = append(order, name)
				gotDB = got
				gotCtxVal = ctx.Value(ctxKey{})
				return nil
			}}
		}
		seeders := []database.Seeder{makeSeeder("first"), makeSeeder("second"), makeSeeder("third")}
		if err := database.Seed(ctx, db, seeders...); err != nil {
			t.Fatalf("Seed: %v", err)
		}
		if strings.Join(order, ",") != "first,second,third" {
			t.Fatalf("execution order = %v, want first,second,third", order)
		}
		if gotDB != db {
			t.Fatal("Seed did not pass the provided db to seeders")
		}
		if gotCtxVal != "seed-ctx" {
			t.Fatalf("Seed did not propagate ctx, got %v", gotCtxVal)
		}
	})

	t.Run("empty seeders returns nil", func(t *testing.T) {
		if err := database.Seed(t.Context(), nil); err != nil {
			t.Fatalf("Seed() = %v, want nil", err)
		}
	})

	t.Run("nil seeder rejected before any execution", func(t *testing.T) {
		executed := false
		ok := funcSeeder{name: "ok", run: func(context.Context, *gorm.DB) error {
			executed = true
			return nil
		}}
		err := database.Seed(t.Context(), nil, ok, nil)
		if err == nil {
			t.Fatal("Seed with nil seeder should fail")
		}
		if !strings.Contains(err.Error(), "nil") {
			t.Fatalf("error = %v, want mention of nil seeder", err)
		}
		if executed {
			t.Fatal("seeder executed despite invalid later nil seeder")
		}
	})

	t.Run("empty name rejected before any execution", func(t *testing.T) {
		for _, badName := range []string{"", "   "} {
			executed := false
			ok := funcSeeder{name: "ok", run: func(context.Context, *gorm.DB) error {
				executed = true
				return nil
			}}
			bad := funcSeeder{name: badName, run: func(context.Context, *gorm.DB) error {
				executed = true
				return nil
			}}
			err := database.Seed(t.Context(), nil, ok, bad)
			if err == nil {
				t.Fatalf("Seed with empty name %q should fail", badName)
			}
			if !strings.Contains(err.Error(), "name") {
				t.Fatalf("error = %v, want mention of name", err)
			}
			if executed {
				t.Fatalf("seeder executed despite empty name %q", badName)
			}
		}
	})

	t.Run("duplicate names rejected before any execution", func(t *testing.T) {
		executed := false
		makeSeeder := func() database.Seeder {
			return funcSeeder{name: "dup", run: func(context.Context, *gorm.DB) error {
				executed = true
				return nil
			}}
		}
		err := database.Seed(t.Context(), nil, makeSeeder(), makeSeeder())
		if err == nil {
			t.Fatal("Seed with duplicate names should fail")
		}
		if !strings.Contains(err.Error(), "duplicate") || !strings.Contains(err.Error(), "dup") {
			t.Fatalf("error = %v, want duplicate name", err)
		}
		if executed {
			t.Fatal("seeder executed despite duplicate names")
		}
	})

	t.Run("stops at first error and wraps cause", func(t *testing.T) {
		sentinel := errors.New("boom")
		var order []string
		seeders := []database.Seeder{
			funcSeeder{name: "a", run: func(context.Context, *gorm.DB) error {
				order = append(order, "a")
				return nil
			}},
			funcSeeder{name: "b", run: func(context.Context, *gorm.DB) error {
				order = append(order, "b")
				return sentinel
			}},
			funcSeeder{name: "c", run: func(context.Context, *gorm.DB) error {
				order = append(order, "c")
				return nil
			}},
		}
		err := database.Seed(t.Context(), nil, seeders...)
		if !errors.Is(err, sentinel) {
			t.Fatalf("Seed error = %v, want wrapped sentinel", err)
		}
		if !strings.Contains(err.Error(), "b") {
			t.Fatalf("Seed error = %v, want failing seeder name", err)
		}
		if strings.Join(order, ",") != "a,b" {
			t.Fatalf("execution order = %v, want a,b", order)
		}
	})

	t.Run("does not wrap seeders in a transaction", func(t *testing.T) {
		db := openSeedDB(t)
		if err := db.AutoMigrate(&seedRow{}); err != nil {
			t.Fatalf("AutoMigrate: %v", err)
		}
		seeder := funcSeeder{name: "partial", run: func(ctx context.Context, db *gorm.DB) error {
			if err := db.WithContext(ctx).Create(&seedRow{Name: "written"}).Error; err != nil {
				return err
			}
			return errors.New("after insert")
		}}
		if err := database.Seed(t.Context(), db, seeder); err == nil {
			t.Fatal("Seed should propagate seeder error")
		}
		var count int64
		if err := db.Model(&seedRow{}).Count(&count).Error; err != nil {
			t.Fatalf("count: %v", err)
		}
		if count != 1 {
			t.Fatalf("rows after failed seeder = %d, want 1 (no implicit rollback)", count)
		}
	})

	t.Run("does not dedupe across calls", func(t *testing.T) {
		runs := 0
		seeder := funcSeeder{name: "repeat", run: func(context.Context, *gorm.DB) error {
			runs++
			return nil
		}}
		if err := database.Seed(t.Context(), nil, seeder); err != nil {
			t.Fatalf("first Seed: %v", err)
		}
		if err := database.Seed(t.Context(), nil, seeder); err != nil {
			t.Fatalf("second Seed: %v", err)
		}
		if runs != 2 {
			t.Fatalf("seeder runs = %d, want 2", runs)
		}
	})

	t.Run("single seeder selected by name", func(t *testing.T) {
		db := openSeedDB(t)
		if err := db.AutoMigrate(&models.User{}); err != nil {
			t.Fatalf("AutoMigrate: %v", err)
		}
		selected, err := selectSeeder(seeders.All(), "users")
		if err != nil {
			t.Fatalf("selectSeeder(users): %v", err)
		}
		if err := database.Seed(t.Context(), db, selected); err != nil {
			t.Fatalf("Seed(selected): %v", err)
		}
		var count int64
		if err := db.Model(&models.User{}).Count(&count).Error; err != nil {
			t.Fatalf("count users: %v", err)
		}
		if count != 20 {
			t.Fatalf("user count = %d, want 20", count)
		}
		if _, err := selectSeeder(seeders.All(), "missing"); err == nil {
			t.Fatal("selecting an unknown seeder should fail")
		}
	})

	t.Run("example seeders All executes in order", func(t *testing.T) {
		db := openSeedDB(t)
		if err := db.AutoMigrate(&models.User{}); err != nil {
			t.Fatalf("AutoMigrate: %v", err)
		}
		all := seeders.All()
		if len(all) == 0 || all[0].Name() != "users" {
			t.Fatalf("seeders.All() = %v, want users first", all)
		}
		if err := database.Seed(t.Context(), db, all...); err != nil {
			t.Fatalf("Seed(All): %v", err)
		}
		var count int64
		if err := db.Model(&models.User{}).Count(&count).Error; err != nil {
			t.Fatalf("count users: %v", err)
		}
		if count != 20 {
			t.Fatalf("user count = %d, want 20", count)
		}
	})

	t.Run("nil context accepted", func(t *testing.T) {
		called := false
		seeder := funcSeeder{name: "nil-ctx", run: func(ctx context.Context, _ *gorm.DB) error {
			if ctx == nil {
				t.Fatal("seeder received nil context")
			}
			called = true
			return nil
		}}
		//lint:ignore SA1012 nil ctx intentionally exercises the fallback
		if err := database.Seed(nil, nil, seeder); err != nil {
			t.Fatalf("Seed(nil ctx): %v", err)
		}
		if !called {
			t.Fatal("seeder was not executed")
		}
	})
}
