package cache

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yekern/gin-simple-framework/database"
	"gorm.io/gorm"
)

const (
	databaseKeyMaxLength    = 255
	databasePayloadMaxBytes = 65535
	databaseClearBatchSize  = 500
)

var (
	errDatabaseDBNil      = errors.New("cache: database db is nil")
	cacheTableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func init() {
	if err := registerBuiltinDriver("database", func(dc DriverContext) (Store, error) {
		if dc.DB == nil {
			return nil, errors.New("cache: database driver requires a database manager")
		}
		name := dc.Config.DBConnection
		db, err := dc.DB.DB(name)
		if err != nil {
			return nil, fmt.Errorf("cache: database connection %q: %w", name, err)
		}
		table, err := cacheTableName(dc.Config.DBTable)
		if err != nil {
			return nil, err
		}
		return NewDatabase(db, table), nil
	}); err != nil {
		panic(err)
	}
}

func cacheTableName(table string) (string, error) {
	if table == "" {
		return defaultDBTable, nil
	}
	if !cacheTableNamePattern.MatchString(table) {
		return "", fmt.Errorf("cache: invalid table name %q", table)
	}
	return table, nil
}

// CreateTable creates the cache table and its indexes using the existing
// database schema builder. An empty table name uses cache_entries.
func CreateTable(ctx context.Context, s *database.Schema, table string) error {
	if s == nil {
		return errors.New("cache: schema must not be nil")
	}
	name, err := cacheTableName(table)
	if err != nil {
		return err
	}
	return database.NewSchema(ctx, s.DB()).Create(name, func(t *database.Table) {
		t.Comment("缓存条目表")
		t.String("key_hash", 64).Primary().Comment("完整 key 的 SHA-256 小写十六进制")
		t.String("cache_key", 255).NotNull().Index().Comment("原始完整 key（含缓存前缀）")
		t.Binary("payload").NotNull().Comment("序列化后的缓存值字节；计数器为十进制整数字符串")
		t.BigInteger("expires_at").Nullable().Index().Comment("过期时间（Unix 毫秒）；NULL 表示不过期")
		t.String("token", 32).NotNull().Comment("行版本随机串，用于条件更新")
	})
}

// DropTable drops the cache table using the existing schema builder. An empty
// table name uses cache_entries.
func DropTable(ctx context.Context, s *database.Schema, table string) error {
	if s == nil {
		return errors.New("cache: schema must not be nil")
	}
	name, err := cacheTableName(table)
	if err != nil {
		return err
	}
	return database.NewSchema(ctx, s.DB()).DropTable(name)
}

// DatabaseStore stores cache entries in a SQL table using dialect-aware SQL
// and token-based optimistic concurrency. It supports MySQL, PostgreSQL, and
// SQLite and shares its connection lifecycle with database.Manager.
type DatabaseStore struct {
	db          *gorm.DB
	table       string
	now         func() time.Time
	afterSelect func() // test hook; nil outside tests
}

// NewDatabase wraps db as a cache Store using table. An empty table name uses
// cache_entries. A nil db makes every operation return an error.
func NewDatabase(db *gorm.DB, table string) *DatabaseStore {
	if table == "" {
		table = defaultDBTable
	}
	return &DatabaseStore{db: db, table: table, now: time.Now}
}

var _ Store = (*DatabaseStore)(nil)

func (s *DatabaseStore) resolve() (*gorm.DB, string, string, error) {
	if s == nil || s.db == nil {
		return nil, "", "", errDatabaseDBNil
	}
	if !cacheTableNamePattern.MatchString(s.table) {
		return nil, "", "", fmt.Errorf("cache: invalid table name %q", s.table)
	}
	dialect := ""
	if s.db.Dialector != nil {
		dialect = s.db.Dialector.Name()
	}
	switch dialect {
	case "mysql", "postgres", "sqlite":
		return s.db, s.table, dialect, nil
	default:
		return nil, "", "", fmt.Errorf("cache: unsupported database dialect %q", dialect)
	}
}

func cacheQuoteIdentifier(dialect, name string) string {
	if dialect == "mysql" {
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func cacheRebindPlaceholders(dialect, query string) string {
	if dialect != "postgres" {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 1
	for i := range len(query) {
		if query[i] == '?' {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			n++
		} else {
			b.WriteByte(query[i])
		}
	}
	return b.String()
}

func cacheNormalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func cacheKeyHash(key string) (string, error) {
	if utf8.RuneCountInString(key) > databaseKeyMaxLength {
		return "", fmt.Errorf("cache: key exceeds %d characters", databaseKeyMaxLength)
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:]), nil
}

func newCacheToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("cache: generate token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

func (s *DatabaseStore) nowMillis() int64 {
	n := s.now
	if n == nil {
		n = time.Now
	}
	return n().UnixMilli()
}

func (s *DatabaseStore) expiresAt(ttl time.Duration) any {
	if ttl <= 0 {
		return nil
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

func (s *DatabaseStore) tableRef(dialect string) string {
	return cacheQuoteIdentifier(dialect, s.table)
}

func (s *DatabaseStore) selectSQL(dialect, columns string) string {
	return cacheRebindPlaceholders(dialect,
		"SELECT "+columns+" FROM "+s.tableRef(dialect)+" WHERE "+cacheQuoteIdentifier(dialect, "key_hash")+" = ?")
}

func (s *DatabaseStore) putSQL(dialect string) string {
	table := s.tableRef(dialect)
	kh := cacheQuoteIdentifier(dialect, "key_hash")
	ck := cacheQuoteIdentifier(dialect, "cache_key")
	payload := cacheQuoteIdentifier(dialect, "payload")
	expires := cacheQuoteIdentifier(dialect, "expires_at")
	token := cacheQuoteIdentifier(dialect, "token")
	insert := "INSERT INTO " + table + " (" + kh + ", " + ck + ", " + payload + ", " + expires + ", " + token + ") VALUES (?, ?, ?, ?, ?)"
	switch dialect {
	case "mysql":
		return cacheRebindPlaceholders(dialect, insert+" ON DUPLICATE KEY UPDATE "+
			ck+"=VALUES("+ck+"), "+payload+"=VALUES("+payload+"), "+expires+"=VALUES("+expires+"), "+token+"=VALUES("+token+")")
	case "postgres":
		return cacheRebindPlaceholders(dialect, insert+" ON CONFLICT ("+kh+") DO UPDATE SET "+
			ck+"=EXCLUDED."+ck+", "+payload+"=EXCLUDED."+payload+", "+expires+"=EXCLUDED."+expires+", "+token+"=EXCLUDED."+token)
	default:
		return cacheRebindPlaceholders(dialect, insert+" ON CONFLICT ("+kh+") DO UPDATE SET "+
			ck+"=excluded."+ck+", "+payload+"=excluded."+payload+", "+expires+"=excluded."+expires+", "+token+"=excluded."+token)
	}
}

func (s *DatabaseStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	db, _, dialect, err := s.resolve()
	if err != nil {
		return nil, false, err
	}
	hash, err := cacheKeyHash(key)
	if err != nil {
		return nil, false, err
	}
	ctx = cacheNormalizeContext(ctx)
	kh := cacheQuoteIdentifier(dialect, "key_hash")
	tokenCol := cacheQuoteIdentifier(dialect, "token")
	row := db.WithContext(ctx).Raw(s.selectSQL(dialect, "payload, expires_at, token"), hash).Row()
	var (
		payload   []byte
		expiresAt sql.NullInt64
		token     string
	)
	if scanErr := row.Scan(&payload, &expiresAt, &token); errors.Is(scanErr, sql.ErrNoRows) {
		return nil, false, nil
	} else if scanErr != nil {
		return nil, false, scanErr
	}
	if expiresAt.Valid && expiresAt.Int64 <= s.nowMillis() {
		del := cacheRebindPlaceholders(dialect,
			"DELETE FROM "+s.tableRef(dialect)+" WHERE "+kh+" = ? AND "+tokenCol+" = ?")
		if err := db.WithContext(ctx).Exec(del, hash, token).Error; err != nil {
			return nil, false, err
		}
		return nil, false, nil
	}
	return payload, true, nil
}

func (s *DatabaseStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	db, _, dialect, err := s.resolve()
	if err != nil {
		return err
	}
	hash, err := cacheKeyHash(key)
	if err != nil {
		return err
	}
	if len(value) > databasePayloadMaxBytes {
		return fmt.Errorf("%w: %d bytes exceeds %d", ErrValueTooLarge, len(value), databasePayloadMaxBytes)
	}
	token, err := newCacheToken()
	if err != nil {
		return err
	}
	return db.WithContext(cacheNormalizeContext(ctx)).Exec(
		s.putSQL(dialect), hash, key, value, s.expiresAt(ttl), token,
	).Error
}

func (s *DatabaseStore) Delete(ctx context.Context, key string) error {
	db, _, dialect, err := s.resolve()
	if err != nil {
		return err
	}
	hash, err := cacheKeyHash(key)
	if err != nil {
		return err
	}
	query := cacheRebindPlaceholders(dialect,
		"DELETE FROM "+s.tableRef(dialect)+" WHERE "+cacheQuoteIdentifier(dialect, "key_hash")+" = ?")
	return db.WithContext(cacheNormalizeContext(ctx)).Exec(query, hash).Error
}

// Pull loops until it deletes the exact row version it read. A version change
// triggers a re-read instead of reporting a false miss.
func (s *DatabaseStore) Pull(ctx context.Context, key string) ([]byte, bool, error) {
	db, _, dialect, err := s.resolve()
	if err != nil {
		return nil, false, err
	}
	hash, err := cacheKeyHash(key)
	if err != nil {
		return nil, false, err
	}
	ctx = cacheNormalizeContext(ctx)
	kh := cacheQuoteIdentifier(dialect, "key_hash")
	tokenCol := cacheQuoteIdentifier(dialect, "token")
	del := cacheRebindPlaceholders(dialect,
		"DELETE FROM "+s.tableRef(dialect)+" WHERE "+kh+" = ? AND "+tokenCol+" = ?")
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		row := db.WithContext(ctx).Raw(s.selectSQL(dialect, "payload, expires_at, token"), hash).Row()
		var (
			payload   []byte
			expiresAt sql.NullInt64
			token     string
		)
		if scanErr := row.Scan(&payload, &expiresAt, &token); errors.Is(scanErr, sql.ErrNoRows) {
			return nil, false, nil
		} else if scanErr != nil {
			return nil, false, scanErr
		}
		if hook := s.afterSelect; hook != nil {
			hook()
		}
		res := db.WithContext(ctx).Exec(del, hash, token)
		if res.Error != nil {
			return nil, false, res.Error
		}
		if res.RowsAffected == 0 {
			continue
		}
		if expiresAt.Valid && expiresAt.Int64 <= s.nowMillis() {
			return nil, false, nil
		}
		return payload, true, nil
	}
}

// isCacheUniqueViolation reports whether err is a unique-constraint conflict
// for the supported cache database dialects. Other INSERT failures are not
// retryable and must be returned to the caller.
func isCacheUniqueViolation(dialect string, err error) bool {
	if err == nil {
		return false
	}
	var sqlState interface{ SQLState() string }
	if errors.As(err, &sqlState) && sqlState.SQLState() == "23505" {
		return true
	}
	var sqliteCode interface{ Code() int }
	if errors.As(err, &sqliteCode) {
		code := sqliteCode.Code()
		if code == 1555 || code == 2067 || code%256 == 19 {
			message := strings.ToLower(err.Error())
			if strings.Contains(message, "unique") || strings.Contains(message, "primary key") {
				return true
			}
		}
	}
	message := strings.ToLower(err.Error())
	switch dialect {
	case "sqlite":
		return strings.Contains(message, "unique constraint") ||
			strings.Contains(message, "primary key constraint")
	case "mysql":
		return strings.Contains(message, "duplicate entry") ||
			strings.Contains(message, "error 1062")
	case "postgres":
		return strings.Contains(message, "duplicate key value") ||
			strings.Contains(message, "unique constraint")
	default:
		return false
	}
}

// Increment updates counters with an optimistic CAS loop keyed by token.
func (s *DatabaseStore) Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	db, _, dialect, err := s.resolve()
	if err != nil {
		return 0, err
	}
	hash, err := cacheKeyHash(key)
	if err != nil {
		return 0, err
	}
	ctx = cacheNormalizeContext(ctx)
	insertSQL, replaceSQL, updateSQL, existsSQL := s.incrementSQLs(dialect)

	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		row := db.WithContext(ctx).Raw(s.selectSQL(dialect, "payload, expires_at, token"), hash).Row()
		var (
			payload   []byte
			expiresAt sql.NullInt64
			token     string
		)
		scanErr := row.Scan(&payload, &expiresAt, &token)
		if errors.Is(scanErr, sql.ErrNoRows) {
			newToken, err := newCacheToken()
			if err != nil {
				return 0, err
			}
			res := db.WithContext(ctx).Exec(insertSQL,
				hash, key, strconv.FormatInt(delta, 10), s.expiresAt(ttl), newToken)
			if res.Error == nil {
				return delta, nil
			}
			if !isCacheUniqueViolation(dialect, res.Error) {
				return 0, res.Error
			}
			var exists int
			probeErr := db.WithContext(ctx).Raw(existsSQL, hash).Row().Scan(&exists)
			if probeErr != nil && !errors.Is(probeErr, sql.ErrNoRows) {
				return 0, probeErr
			}
			// Unique conflict with the row still present, or the conflicting
			// row was removed between INSERT and probe: retry the loop.
			continue
		}
		if scanErr != nil {
			return 0, scanErr
		}

		if expiresAt.Valid && expiresAt.Int64 <= s.nowMillis() {
			newToken, err := newCacheToken()
			if err != nil {
				return 0, err
			}
			res := db.WithContext(ctx).Exec(replaceSQL,
				strconv.FormatInt(delta, 10), s.expiresAt(ttl), newToken, hash, token)
			if res.Error != nil {
				return 0, res.Error
			}
			if res.RowsAffected == 1 {
				return delta, nil
			}
			continue
		}

		current, parseErr := strconv.ParseInt(string(payload), 10, 64)
		if parseErr != nil {
			return 0, fmt.Errorf("%w: %v", ErrInvalidCounter, parseErr)
		}
		if (delta > 0 && current > math.MaxInt64-delta) || (delta < 0 && current < math.MinInt64-delta) {
			return 0, fmt.Errorf("%w: int64 overflow", ErrInvalidCounter)
		}
		next := current + delta
		newToken, err := newCacheToken()
		if err != nil {
			return 0, err
		}
		res := db.WithContext(ctx).Exec(updateSQL,
			strconv.FormatInt(next, 10), newToken, hash, token)
		if res.Error != nil {
			return 0, res.Error
		}
		if res.RowsAffected == 1 {
			return next, nil
		}
	}
}

// ClearPrefix deletes every row whose original key starts with prefix. LIKE
// only selects candidates (it may over-match under case-insensitive
// collations); strings.HasPrefix enforces exact case-sensitive matching.
func (s *DatabaseStore) ClearPrefix(ctx context.Context, prefix string) error {
	if prefix == "" {
		return ErrEmptyPrefix
	}
	db, _, dialect, err := s.resolve()
	if err != nil {
		return err
	}
	ctx = cacheNormalizeContext(ctx)
	table := s.tableRef(dialect)
	kh := cacheQuoteIdentifier(dialect, "key_hash")
	selectSQL := s.clearPrefixSelectSQL(dialect)
	escaped := escapeCachePrefix(prefix)
	rows, err := db.WithContext(ctx).Raw(selectSQL, escaped).Rows()
	if err != nil {
		return err
	}
	var hashes []string
	for rows.Next() {
		var hash, key string
		if err := rows.Scan(&hash, &key); err != nil {
			_ = rows.Close()
			return err
		}
		if strings.HasPrefix(key, prefix) {
			hashes = append(hashes, hash)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for start := 0; start < len(hashes); start += databaseClearBatchSize {
		end := start + databaseClearBatchSize
		if end > len(hashes) {
			end = len(hashes)
		}
		batch := hashes[start:end]
		var sb strings.Builder
		sb.WriteString("DELETE FROM " + table + " WHERE " + kh + " IN (")
		args := make([]any, 0, len(batch))
		for i, hash := range batch {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteByte('?')
			args = append(args, hash)
		}
		sb.WriteByte(')')
		if err := db.WithContext(ctx).Exec(cacheRebindPlaceholders(dialect, sb.String()), args...).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *DatabaseStore) clearPrefixSelectSQL(dialect string) string {
	kh := cacheQuoteIdentifier(dialect, "key_hash")
	ck := cacheQuoteIdentifier(dialect, "cache_key")
	return cacheRebindPlaceholders(dialect,
		"SELECT "+kh+", "+ck+" FROM "+s.tableRef(dialect)+" WHERE "+ck+" LIKE ? ESCAPE '!'")
}

func (s *DatabaseStore) incrementSQLs(dialect string) (insertSQL, replaceSQL, updateSQL, existsSQL string) {
	table := s.tableRef(dialect)
	kh := cacheQuoteIdentifier(dialect, "key_hash")
	ck := cacheQuoteIdentifier(dialect, "cache_key")
	payloadCol := cacheQuoteIdentifier(dialect, "payload")
	expiresCol := cacheQuoteIdentifier(dialect, "expires_at")
	tokenCol := cacheQuoteIdentifier(dialect, "token")
	insertSQL = cacheRebindPlaceholders(dialect,
		"INSERT INTO "+table+" ("+kh+", "+ck+", "+payloadCol+", "+expiresCol+", "+tokenCol+") VALUES (?, ?, ?, ?, ?)")
	replaceSQL = cacheRebindPlaceholders(dialect,
		"UPDATE "+table+" SET "+payloadCol+" = ?, "+expiresCol+" = ?, "+tokenCol+" = ? WHERE "+kh+" = ? AND "+tokenCol+" = ?")
	updateSQL = cacheRebindPlaceholders(dialect,
		"UPDATE "+table+" SET "+payloadCol+" = ?, "+tokenCol+" = ? WHERE "+kh+" = ? AND "+tokenCol+" = ?")
	existsSQL = cacheRebindPlaceholders(dialect,
		"SELECT 1 FROM "+table+" WHERE "+kh+" = ?")
	return insertSQL, replaceSQL, updateSQL, existsSQL
}

func escapeCachePrefix(prefix string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(prefix) + "%"
}
