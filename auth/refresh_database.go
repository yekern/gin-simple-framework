package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yekern/gin-simple-framework/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const refreshTokensTable = "refresh_tokens"

// NewDatabaseRefreshStore returns a RefreshStore backed by the refresh_tokens table.
// The table is defined by CreateRefreshTokensTable; callers own migrations.
func NewDatabaseRefreshStore(db *gorm.DB) RefreshStore {
	return &databaseRefreshStore{db: db, now: time.Now}
}

// CreateRefreshTokensTable creates refresh_tokens and its indexes using the
// existing database schema builder.
func CreateRefreshTokensTable(ctx context.Context, s *database.Schema) error {
	if s == nil {
		return errors.New("auth: schema must not be nil")
	}
	return database.NewSchema(ctx, s.DB()).Create(refreshTokensTable, func(t *database.Table) {
		t.Comment("refresh tokens")
		t.ID()
		t.String("guard", 64).NotNull().Comment("guard name")
		t.Char("token_hash", 64).NotNull().Comment("SHA-256 hex of the refresh token")
		t.String("user_id", 64).NotNull().Comment("authenticatable identifier")
		t.DateTime("expires_at").NotNull().Comment("expiry time")
		t.Timestamp("created_at").NotNull().Comment("creation time")
		t.Unique("refresh_tokens_guard_token_hash_unique", "guard", "token_hash")
		t.Index("refresh_tokens_expires_at_index", "expires_at")
	})
}

// DropRefreshTokensTable drops refresh_tokens.
func DropRefreshTokensTable(ctx context.Context, s *database.Schema) error {
	if s == nil {
		return errors.New("auth: schema must not be nil")
	}
	return database.NewSchema(ctx, s.DB()).DropTable(refreshTokensTable)
}

type databaseRefreshStore struct {
	db  *gorm.DB
	now func() time.Time
}

type refreshTokenRow struct {
	UserID string `gorm:"column:user_id"`
}

func (s *databaseRefreshStore) check() error {
	if s == nil || s.db == nil {
		return fmt.Errorf("%w: database refresh store requires a database", ErrInvalidConfig)
	}
	return nil
}

func (s *databaseRefreshStore) currentTime() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func normalizeRefreshContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (s *databaseRefreshStore) Put(ctx context.Context, guard, hash string, record RefreshRecord, ttl time.Duration) error {
	if err := s.check(); err != nil {
		return err
	}
	ctx = normalizeRefreshContext(ctx)
	now := s.currentTime()
	expiresAt := now.Add(effectiveRefreshTTL(ttl))
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM "+refreshTokensTable+" WHERE guard = ? AND token_hash = ?", guard, hash).Error; err != nil {
			return err
		}
		return tx.Exec(
			"INSERT INTO "+refreshTokensTable+" (guard, token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?, ?)",
			guard, hash, record.UserID, expiresAt, now,
		).Error
	})
	if err != nil {
		return fmt.Errorf("auth: store database refresh token: %w", err)
	}
	return nil
}

func (s *databaseRefreshStore) Consume(ctx context.Context, guard, hash string) (RefreshRecord, bool, error) {
	if err := s.check(); err != nil {
		return RefreshRecord{}, false, err
	}
	ctx = normalizeRefreshContext(ctx)
	now := s.currentTime()
	dialect := ""
	if s.db.Dialector != nil {
		dialect = s.db.Dialector.Name()
	}
	switch dialect {
	case "sqlite", "postgres":
		return s.consumeReturning(ctx, guard, hash, now)
	case "mysql":
		return s.consumeLocked(ctx, guard, hash, now)
	default:
		return RefreshRecord{}, false, fmt.Errorf("auth: consume database refresh token: unsupported dialect %q", dialect)
	}
}

// consumeReturning deletes the matching row in a single statement. SQLite and
// PostgreSQL return the deleted row via RETURNING, avoiding SQLite's deferred
// transaction read-to-write lock upgrade.
func (s *databaseRefreshStore) consumeReturning(ctx context.Context, guard, hash string, now time.Time) (RefreshRecord, bool, error) {
	var rows []refreshTokenRow
	if err := s.db.WithContext(ctx).Raw(
		"DELETE FROM "+refreshTokensTable+" WHERE guard = ? AND token_hash = ? AND expires_at > ? RETURNING user_id",
		guard, hash, now,
	).Scan(&rows).Error; err != nil {
		return RefreshRecord{}, false, fmt.Errorf("auth: consume database refresh token: %w", err)
	}
	if len(rows) == 0 {
		return RefreshRecord{}, false, nil
	}
	return RefreshRecord{UserID: rows[0].UserID}, true, nil
}

// consumeLocked uses SELECT ... FOR UPDATE for MySQL, which has no DELETE
// RETURNING support.
func (s *databaseRefreshStore) consumeLocked(ctx context.Context, guard, hash string, now time.Time) (RefreshRecord, bool, error) {
	var row refreshTokenRow
	var found bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Table(refreshTokensTable).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("user_id").
			Where("guard = ? AND token_hash = ? AND expires_at > ?", guard, hash, now).
			Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		result := tx.Exec(
			"DELETE FROM "+refreshTokensTable+" WHERE guard = ? AND token_hash = ? AND expires_at > ?",
			guard, hash, now,
		)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			found = true
		}
		return nil
	})
	if err != nil {
		return RefreshRecord{}, false, fmt.Errorf("auth: consume database refresh token: %w", err)
	}
	if !found {
		return RefreshRecord{}, false, nil
	}
	return RefreshRecord{UserID: row.UserID}, true, nil
}

func (s *databaseRefreshStore) Delete(ctx context.Context, guard, hash string) error {
	if err := s.check(); err != nil {
		return err
	}
	ctx = normalizeRefreshContext(ctx)
	if err := s.db.WithContext(ctx).Exec(
		"DELETE FROM "+refreshTokensTable+" WHERE guard = ? AND token_hash = ?",
		guard, hash,
	).Error; err != nil {
		return fmt.Errorf("auth: delete database refresh token: %w", err)
	}
	return nil
}

var _ RefreshStore = (*databaseRefreshStore)(nil)
