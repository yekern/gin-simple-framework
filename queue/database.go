package queue

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

const databaseBulkBatchSize = 500

var errDatabaseDBNil = errors.New("queue: database db is nil")

func init() {
	if err := registerBuiltinDriver("database", func(dc DriverContext) (Driver, error) {
		if dc.DB == nil {
			return nil, errors.New("queue: database driver requires a database manager")
		}
		name := dc.Config.DBConnection
		db, err := dc.DB.DB(name)
		if err != nil {
			return nil, fmt.Errorf("queue: database connection %q: %w", name, err)
		}
		table := dc.Config.DBTable
		if table == "" {
			table = defaultTable
		}
		return NewDatabaseDriver(db, table), nil
	}); err != nil {
		panic(err)
	}
}

// DatabaseDriver stores queue jobs in a SQL table using conditional UPDATEs for
// atomic reservation and lease checks. It supports MySQL, PostgreSQL, and
// SQLite and shares its connection lifecycle with database.Manager.
type DatabaseDriver struct {
	db                 *gorm.DB
	table              string
	afterReserveSelect func() // test hook; nil outside tests
}

// NewDatabaseDriver wraps db as a queue driver using table. An empty table name
// uses queue_jobs.
func NewDatabaseDriver(db *gorm.DB, table string) *DatabaseDriver {
	if table == "" {
		table = defaultTable
	}
	return &DatabaseDriver{db: db, table: table}
}

var (
	_ BulkPusher = (*DatabaseDriver)(nil)
	_ Sizer      = (*DatabaseDriver)(nil)
)

func (d *DatabaseDriver) resolve() (*gorm.DB, string, string, error) {
	if d == nil || d.db == nil {
		return nil, "", "", errDatabaseDBNil
	}
	if d.table == "" || !tableNamePattern.MatchString(d.table) {
		return nil, "", "", fmt.Errorf("queue: invalid table name %q", d.table)
	}
	dialect := ""
	if d.db.Dialector != nil {
		dialect = d.db.Dialector.Name()
	}
	switch dialect {
	case "mysql", "postgres", "sqlite":
		return d.db, d.table, dialect, nil
	default:
		return nil, "", "", fmt.Errorf("queue: unsupported database dialect %q", dialect)
	}
}

func databaseDelayMillis(delay time.Duration) int64 {
	if delay <= 0 {
		return 0
	}
	ms := delay.Milliseconds()
	if ms == 0 {
		return 1
	}
	return ms
}

func rebindPlaceholders(dialect, query string) string {
	if dialect != "postgres" {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 1
	for i := 0; i < len(query); i++ {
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

func normalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// Push inserts one job row. The ID is supplied by Queue and used unchanged.
func (d *DatabaseDriver) Push(ctx context.Context, queue, id string, payload []byte, delay time.Duration) error {
	db, table, dialect, err := d.resolve()
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	availableAt := now + databaseDelayMillis(delay)
	query := rebindPlaceholders(dialect,
		"INSERT INTO "+table+
			" (id, queue, payload, attempts, available_at, reserved_until, created_at)"+
			" VALUES (?, ?, ?, ?, ?, NULL, ?)")
	return db.WithContext(normalizeContext(ctx)).Exec(query,
		id, queue, string(payload), 0, availableAt, now).Error
}

// PushBulk inserts items in transactions of at most 500 rows per batch. A
// failing batch rolls back its transaction and returns the error.
func (d *DatabaseDriver) PushBulk(ctx context.Context, queue string, items []PushItem) error {
	db, table, dialect, err := d.resolve()
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	ctx = normalizeContext(ctx)
	now := time.Now().UnixMilli()
	for start := 0; start < len(items); start += databaseBulkBatchSize {
		end := start + databaseBulkBatchSize
		if end > len(items) {
			end = len(items)
		}
		batch := items[start:end]

		var sb strings.Builder
		sb.WriteString("INSERT INTO " + table +
			" (id, queue, payload, attempts, available_at, reserved_until, created_at) VALUES ")
		args := make([]any, 0, len(batch)*6)
		for i, item := range batch {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?, ?, ?, ?, ?, NULL, ?)")
			args = append(args,
				item.ID,
				queue,
				string(item.Payload),
				0,
				now+databaseDelayMillis(item.Delay),
				now,
			)
		}
		query := rebindPlaceholders(dialect, sb.String())

		if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return tx.Exec(query, args...).Error
		}); err != nil {
			return err
		}
	}
	return nil
}

// Reserve scans queues in order and atomically claims the earliest available
// row with a conditional UPDATE, retrying when another worker wins the race.
func (d *DatabaseDriver) Reserve(ctx context.Context, queues []string) (Reserved, error) {
	db, table, dialect, err := d.resolve()
	if err != nil {
		return nil, err
	}
	ctx = normalizeContext(ctx)
	selectSQL := rebindPlaceholders(dialect,
		"SELECT id, payload, attempts FROM "+table+
			" WHERE queue = ? AND available_at <= ? AND (reserved_until IS NULL OR reserved_until <= ?)"+
			" ORDER BY created_at ASC, id ASC LIMIT 1")
	updateSQL := rebindPlaceholders(dialect,
		"UPDATE "+table+" SET attempts = attempts + 1, reserved_until = ?"+
			" WHERE id = ? AND attempts = ? AND available_at <= ?"+
			" AND (reserved_until IS NULL OR reserved_until <= ?)")

	for _, queue := range queues {
		for {
			now := time.Now().UnixMilli()
			row := db.WithContext(ctx).Raw(selectSQL, queue, now, now).Row()
			var (
				id       string
				payload  string
				attempts int64
			)
			scanErr := row.Scan(&id, &payload, &attempts)
			if errors.Is(scanErr, sql.ErrNoRows) {
				break
			}
			if scanErr != nil {
				return nil, scanErr
			}
			if hook := d.afterReserveSelect; hook != nil {
				hook()
			}

			res := db.WithContext(ctx).Exec(updateSQL,
				now+Lease.Milliseconds(), id, attempts, now, now)
			if res.Error != nil {
				return nil, res.Error
			}
			if res.RowsAffected == 1 {
				return &databaseReserved{
					driver:   d,
					queue:    queue,
					id:       id,
					payload:  []byte(payload),
					attempts: int(attempts) + 1,
				}, nil
			}
		}
	}
	return nil, nil
}

// Clear deletes every row in queue and returns the number removed.
func (d *DatabaseDriver) Clear(ctx context.Context, queue string) (int64, error) {
	db, table, dialect, err := d.resolve()
	if err != nil {
		return 0, err
	}
	query := rebindPlaceholders(dialect, "DELETE FROM "+table+" WHERE queue = ?")
	res := db.WithContext(normalizeContext(ctx)).Exec(query, queue)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// Sizes counts pending, delayed, and actively reserved rows in one aggregate
// query. Expired reservations count as pending.
func (d *DatabaseDriver) Sizes(ctx context.Context, queue string) (Sizes, error) {
	db, table, dialect, err := d.resolve()
	if err != nil {
		return Sizes{}, err
	}
	now := time.Now().UnixMilli()
	query := rebindPlaceholders(dialect,
		"SELECT "+
			"COALESCE(SUM(CASE WHEN (reserved_until IS NULL OR reserved_until <= ?) AND available_at <= ? THEN 1 ELSE 0 END), 0), "+
			"COALESCE(SUM(CASE WHEN (reserved_until IS NULL OR reserved_until <= ?) AND available_at > ? THEN 1 ELSE 0 END), 0), "+
			"COALESCE(SUM(CASE WHEN reserved_until IS NOT NULL AND reserved_until > ? THEN 1 ELSE 0 END), 0) "+
			"FROM "+table+" WHERE queue = ?")
	row := db.WithContext(normalizeContext(ctx)).Raw(query, now, now, now, now, now, queue).Row()
	var pending, delayed, reserved int64
	if err := row.Scan(&pending, &delayed, &reserved); err != nil {
		return Sizes{}, err
	}
	return Sizes{Pending: pending, Delayed: delayed, Reserved: reserved}, nil
}

type databaseReserved struct {
	driver   *DatabaseDriver
	queue    string
	id       string
	payload  []byte
	attempts int
}

func (r *databaseReserved) Queue() string   { return r.queue }
func (r *databaseReserved) Payload() []byte { return r.payload }
func (r *databaseReserved) Attempts() int   { return r.attempts }

func (r *databaseReserved) Renew(ctx context.Context) (bool, error) {
	db, table, dialect, err := r.driver.resolve()
	if err != nil {
		return false, err
	}
	now := time.Now().UnixMilli()
	query := rebindPlaceholders(dialect,
		"UPDATE "+table+" SET reserved_until = ?"+
			" WHERE id = ? AND attempts = ? AND reserved_until IS NOT NULL AND reserved_until > ?")
	res := db.WithContext(normalizeContext(ctx)).Exec(query,
		now+Lease.Milliseconds(), r.id, r.attempts, now)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *databaseReserved) Delete(ctx context.Context) (bool, error) {
	db, table, dialect, err := r.driver.resolve()
	if err != nil {
		return false, err
	}
	now := time.Now().UnixMilli()
	query := rebindPlaceholders(dialect,
		"DELETE FROM "+table+
			" WHERE id = ? AND attempts = ? AND reserved_until IS NOT NULL AND reserved_until > ?")
	res := db.WithContext(normalizeContext(ctx)).Exec(query, r.id, r.attempts, now)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *databaseReserved) Release(ctx context.Context, delay time.Duration) (bool, error) {
	db, table, dialect, err := r.driver.resolve()
	if err != nil {
		return false, err
	}
	now := time.Now().UnixMilli()
	query := rebindPlaceholders(dialect,
		"UPDATE "+table+" SET reserved_until = NULL, available_at = ?"+
			" WHERE id = ? AND attempts = ? AND reserved_until IS NOT NULL AND reserved_until > ?")
	res := db.WithContext(normalizeContext(ctx)).Exec(query,
		now+databaseDelayMillis(delay), r.id, r.attempts, now)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}
