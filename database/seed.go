package database

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// Seeder populates demonstration or baseline data. Name must be non-empty and
// unique within a Seed call so callers (for example a db:seed CLI command) can
// select a single seeder by name.
type Seeder interface {
	Name() string
	Run(ctx context.Context, db *gorm.DB) error
}

// Seed validates every seeder, then runs them in the given order. It stops at
// the first error and returns it wrapped with the failing seeder's name. Seed
// does not open a transaction and does not track what has already run, so
// seeders should be idempotent when they may be executed more than once.
func Seed(ctx context.Context, db *gorm.DB, seeders ...Seeder) error {
	names := make([]string, len(seeders))
	seen := make(map[string]struct{}, len(seeders))
	for i, seeder := range seeders {
		if seeder == nil {
			return fmt.Errorf("database: seeder #%d: seeder is nil", i)
		}
		name := seeder.Name()
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("database: seeder #%d: name must not be empty", i)
		}
		if _, exists := seen[name]; exists {
			return fmt.Errorf("database: seeder: duplicate name %q", name)
		}
		seen[name] = struct{}{}
		names[i] = name
	}

	if ctx == nil {
		ctx = context.Background()
	}
	for i, seeder := range seeders {
		if err := seeder.Run(ctx, db); err != nil {
			return fmt.Errorf("database: seeder %q: %w", names[i], err)
		}
	}
	return nil
}
