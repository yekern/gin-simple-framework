package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/yekern/gin-simple-framework/database"
	"gorm.io/gorm"
)

var errDatabaseDBNil = errors.New("session: database db is nil")

func sessionTableName(table string) (string, error) {
	if table == "" {
		return defaultDBTable, nil
	}
	if !tableNamePattern.MatchString(table) {
		return "", fmt.Errorf("session: invalid table name %q", table)
	}
	return table, nil
}

// CreateTable creates the sessions table and its expires_at index using the
// existing database schema builder. An empty table name uses sessions.
func CreateTable(ctx context.Context, s *database.Schema, table string) error {
	if s == nil {
		return errors.New("session: schema must not be nil")
	}
	name, err := sessionTableName(table)
	if err != nil {
		return err
	}
	return database.NewSchema(ctx, s.DB()).Create(name, func(t *database.Table) {
		t.Comment("服务端会话表")
		t.Char("id", 64).Primary().Comment("Session ID（32 字节随机值的 base64 RawURL，43 字符）")
		t.Binary("payload").NotNull().Comment("JSON 编码的会话数据与 Flash 标记")
		t.BigInteger("expires_at").NotNull().Index().Comment("过期时间（Unix 毫秒）")
	})
}

// DropTable drops the sessions table using the existing schema builder. An
// empty table name uses sessions.
func DropTable(ctx context.Context, s *database.Schema, table string) error {
	if s == nil {
		return errors.New("session: schema must not be nil")
	}
	name, err := sessionTableName(table)
	if err != nil {
		return err
	}
	return database.NewSchema(ctx, s.DB()).DropTable(name)
}

// DatabaseStore stores session payloads in a SQL table using dialect-aware
// SQL. It supports MySQL, PostgreSQL, and SQLite and shares its connection
// lifecycle with database.Manager.
type DatabaseStore struct {
	db    *gorm.DB
	table string
	now   func() time.Time
}

// NewDatabaseStore wraps db as a session Store using table. An empty table
// name uses sessions. A nil db makes every operation return an error.
func NewDatabaseStore(db *gorm.DB, table string) *DatabaseStore {
	if table == "" {
		table = defaultDBTable
	}
	return &DatabaseStore{db: db, table: table, now: time.Now}
}

var _ Store = (*DatabaseStore)(nil)

func (s *DatabaseStore) resolve() (*gorm.DB, database.Dialect, error) {
	if s == nil || s.db == nil {
		return nil, "", errDatabaseDBNil
	}
	if !tableNamePattern.MatchString(s.table) {
		return nil, "", fmt.Errorf("session: invalid table name %q", s.table)
	}
	name := database.DialectorName(s.db)
	dialect, ok := database.ParseDialect(name)
	if !ok {
		return nil, "", fmt.Errorf("session: unsupported database dialect %q", name)
	}
	return s.db, dialect, nil
}

func databaseContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (s *DatabaseStore) nowMillis() int64 {
	now := s.now
	if now == nil {
		now = time.Now
	}
	return now().UnixMilli()
}

func (s *DatabaseStore) expiresAt(ttl time.Duration) int64 {
	if ttl <= 0 {
		return s.nowMillis()
	}
	ms := int64(ttl / time.Millisecond)
	if ttl%time.Millisecond != 0 {
		ms++
	}
	if ms < 1 {
		ms = 1
	}
	return s.nowMillis() + ms
}

func (s *DatabaseStore) saveSQL(dialect database.Dialect) string {
	table := dialect.QuoteIdentifier(s.table)
	id := dialect.QuoteIdentifier("id")
	payload := dialect.QuoteIdentifier("payload")
	expires := dialect.QuoteIdentifier("expires_at")
	insert := "INSERT INTO " + table + " (" + id + ", " + payload + ", " + expires + ") VALUES (?, ?, ?)"
	switch dialect {
	case database.DialectMySQL:
		return dialect.RebindPlaceholders(insert + " ON DUPLICATE KEY UPDATE " +
			payload + "=VALUES(" + payload + "), " + expires + "=VALUES(" + expires + ")")
	case database.DialectPostgres:
		return dialect.RebindPlaceholders(insert + " ON CONFLICT (" + id + ") DO UPDATE SET " +
			payload + "=EXCLUDED." + payload + ", " + expires + "=EXCLUDED." + expires)
	default:
		return dialect.RebindPlaceholders(insert + " ON CONFLICT (" + id + ") DO UPDATE SET " +
			payload + "=excluded." + payload + ", " + expires + "=excluded." + expires)
	}
}

func (s *DatabaseStore) loadSQL(dialect database.Dialect) string {
	return dialect.RebindPlaceholders(
		"SELECT " + dialect.QuoteIdentifier("payload") +
			" FROM " + dialect.QuoteIdentifier(s.table) +
			" WHERE " + dialect.QuoteIdentifier("id") + " = ?" +
			" AND " + dialect.QuoteIdentifier("expires_at") + " > ?")
}

func (s *DatabaseStore) deleteSQL(dialect database.Dialect) string {
	return dialect.RebindPlaceholders(
		"DELETE FROM " + dialect.QuoteIdentifier(s.table) +
			" WHERE " + dialect.QuoteIdentifier("id") + " = ?")
}

func (s *DatabaseStore) purgeSQL(dialect database.Dialect) string {
	return dialect.RebindPlaceholders(
		"DELETE FROM " + dialect.QuoteIdentifier(s.table) +
			" WHERE " + dialect.QuoteIdentifier("expires_at") + " <= ?")
}

// Load returns the payload for an unexpired id. Missing or expired sessions
// return found=false without an error.
func (s *DatabaseStore) Load(ctx context.Context, id string) ([]byte, bool, error) {
	db, dialect, err := s.resolve()
	if err != nil {
		return nil, false, err
	}
	row := db.WithContext(databaseContext(ctx)).Raw(s.loadSQL(dialect), id, s.nowMillis()).Row()
	var payload []byte
	if scanErr := row.Scan(&payload); errors.Is(scanErr, sql.ErrNoRows) {
		return nil, false, nil
	} else if scanErr != nil {
		return nil, false, fmt.Errorf("session: load: %w", scanErr)
	}
	return payload, true, nil
}

// Save upserts the session payload and refreshes expires_at.
func (s *DatabaseStore) Save(ctx context.Context, id string, payload []byte, ttl time.Duration) error {
	db, dialect, err := s.resolve()
	if err != nil {
		return err
	}
	if err := db.WithContext(databaseContext(ctx)).Exec(
		s.saveSQL(dialect), id, payload, s.expiresAt(ttl),
	).Error; err != nil {
		return fmt.Errorf("session: save: %w", err)
	}
	return nil
}

// Delete removes id. Deleting a missing id succeeds.
func (s *DatabaseStore) Delete(ctx context.Context, id string) error {
	db, dialect, err := s.resolve()
	if err != nil {
		return err
	}
	if err := db.WithContext(databaseContext(ctx)).Exec(s.deleteSQL(dialect), id).Error; err != nil {
		return fmt.Errorf("session: delete: %w", err)
	}
	return nil
}

// PurgeExpired deletes every row whose expires_at is at or before now.
func (s *DatabaseStore) PurgeExpired(ctx context.Context) error {
	db, dialect, err := s.resolve()
	if err != nil {
		return err
	}
	if err := db.WithContext(databaseContext(ctx)).Exec(s.purgeSQL(dialect), s.nowMillis()).Error; err != nil {
		return fmt.Errorf("session: purge expired: %w", err)
	}
	return nil
}
