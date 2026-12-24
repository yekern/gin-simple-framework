package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/database"
	"gorm.io/gorm"
)

const (
	defaultListLimit = 20
	maxListLimit     = 100
)

// Dependencies are the external components injected into the inbox.
type Dependencies struct {
	DB     *database.Manager // required
	Logger *slog.Logger      // optional; nil uses slog.Default()
}

// Inbox stores in-app messages in a SQL table and reads them per recipient.
// It is safe for concurrent use once constructed.
type Inbox struct {
	db     *gorm.DB
	table  string
	logger *slog.Logger
	now    func() time.Time
}

// StoredMessage is one persisted inbox message.
type StoredMessage struct {
	ID        int64
	Recipient string
	Type      string
	Title     string
	Body      string
	Link      string
	Data      map[string]any // decoded Text.Data; nil when absent
	ReadAt    *time.Time     // nil means unread
	CreatedAt time.Time
}

// ListOptions filters and paginates List.
type ListOptions struct {
	UnreadOnly bool // return unread messages only
	Limit      int  // <= 0 uses 20; capped at 100
	Offset     int  // must be >= 0
}

// NewInbox validates the table name and database manager and resolves the
// configured connection (empty selects the manager default).
func NewInbox(cfg Config, deps Dependencies) (*Inbox, error) {
	table, err := normalizeTableName(cfg.DBTable)
	if err != nil {
		return nil, err
	}
	if deps.DB == nil {
		return nil, errors.New("notification: inbox requires a database manager")
	}
	db, err := deps.DB.DB(cfg.DBConnection)
	if err != nil {
		return nil, fmt.Errorf("notification: inbox connection %q: %w", cfg.DBConnection, err)
	}
	return newInbox(db, table, deps.Logger), nil
}

func newInbox(db *gorm.DB, table string, logger *slog.Logger) *Inbox {
	if logger == nil {
		logger = slog.Default()
	}
	return &Inbox{
		db:     db,
		table:  table,
		logger: logger.With("component", "notification"),
		now:    time.Now,
	}
}

func (i *Inbox) resolve() (*gorm.DB, database.Dialect, error) {
	if i == nil || i.db == nil {
		return nil, "", errors.New("notification: inbox db is nil")
	}
	if !tableNamePattern.MatchString(i.table) {
		return nil, "", fmt.Errorf("notification: invalid table name %q", i.table)
	}
	name := database.DialectorName(i.db)
	dialect, ok := database.ParseDialect(name)
	if !ok {
		return nil, "", fmt.Errorf("notification: unsupported database dialect %q", name)
	}
	return i.db, dialect, nil
}

func normalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (i *Inbox) currentTime() time.Time {
	if i.now != nil {
		return i.now()
	}
	return time.Now()
}

// writeMessage inserts one message for recipient with read_at NULL.
func (i *Inbox) writeMessage(ctx context.Context, recipient string, msg Text) error {
	db, dialect, err := i.resolve()
	if err != nil {
		return err
	}
	var data any
	if msg.Data != nil {
		encoded, err := json.Marshal(msg.Data)
		if err != nil {
			return fmt.Errorf("notification: encode data: %w", err)
		}
		data = string(encoded)
	}
	now := i.currentTime()
	query := "INSERT INTO " + dialect.QuoteIdentifier(i.table) + " (" +
		dialect.QuoteIdentifier("recipient") + ", " +
		dialect.QuoteIdentifier("type") + ", " +
		dialect.QuoteIdentifier("title") + ", " +
		dialect.QuoteIdentifier("body") + ", " +
		dialect.QuoteIdentifier("link") + ", " +
		dialect.QuoteIdentifier("data") + ", " +
		dialect.QuoteIdentifier("read_at") + ", " +
		dialect.QuoteIdentifier("created_at") + ", " +
		dialect.QuoteIdentifier("updated_at") +
		") VALUES (?, ?, ?, ?, ?, ?, NULL, ?, ?)"
	if err := db.WithContext(normalizeContext(ctx)).Exec(
		dialect.RebindPlaceholders(query),
		recipient, msg.Type, msg.Title, msg.Body, msg.Link, data, now, now,
	).Error; err != nil {
		return fmt.Errorf("notification: write inbox message: %w", err)
	}
	return nil
}

// CreateInboxTable creates the inbox table and its recipient index. An empty
// table name uses notifications.
func CreateInboxTable(ctx context.Context, s *database.Schema, table string) error {
	if s == nil {
		return errors.New("notification: schema must not be nil")
	}
	name, err := normalizeTableName(table)
	if err != nil {
		return err
	}
	return database.NewSchema(ctx, s.DB()).Create(name, func(t *database.Table) {
		t.Comment("站内消息表")
		t.ID().Comment("消息 ID")
		t.String("recipient", 191).NotNull().Index().Comment("收件人路由键")
		t.String("type", 100).NotNull().Comment("消息类型")
		t.String("title", 255).NotNull().Comment("标题")
		t.Text("body").NotNull().Comment("正文")
		t.String("link", 255).NotNull().Default("").Comment("跳转地址")
		t.JSON("data").Nullable().Comment("Text.Data 的 JSON 编码")
		t.DateTime("read_at").Nullable().Comment("读取时间；NULL 表示未读")
		t.Timestamps()
	})
}

// DropInboxTable drops the inbox table. An empty table name uses notifications.
func DropInboxTable(ctx context.Context, s *database.Schema, table string) error {
	if s == nil {
		return errors.New("notification: schema must not be nil")
	}
	name, err := normalizeTableName(table)
	if err != nil {
		return err
	}
	return database.NewSchema(ctx, s.DB()).DropTable(name)
}

type inboxRow struct {
	ID        int64
	Recipient string
	Type      string
	Title     string
	Body      string
	Link      string
	Data      sql.NullString
	ReadAt    sql.NullTime
	CreatedAt sql.NullTime
}

// List returns messages for recipient ordered by id DESC (newest first).
func (i *Inbox) List(ctx context.Context, recipient string, opts ListOptions) ([]StoredMessage, error) {
	db, dialect, err := i.resolve()
	if err != nil {
		return nil, err
	}
	if opts.Offset < 0 {
		return nil, fmt.Errorf("notification: offset must not be negative, got %d", opts.Offset)
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	query := "SELECT " + strings.Join([]string{
		dialect.QuoteIdentifier("id"),
		dialect.QuoteIdentifier("recipient"),
		dialect.QuoteIdentifier("type"),
		dialect.QuoteIdentifier("title"),
		dialect.QuoteIdentifier("body"),
		dialect.QuoteIdentifier("link"),
		dialect.QuoteIdentifier("data"),
		dialect.QuoteIdentifier("read_at"),
		dialect.QuoteIdentifier("created_at"),
	}, ", ") + " FROM " + dialect.QuoteIdentifier(i.table) + " WHERE " +
		dialect.QuoteIdentifier("recipient") + " = ?"
	if opts.UnreadOnly {
		query += " AND " + dialect.QuoteIdentifier("read_at") + " IS NULL"
	}
	query += " ORDER BY " + dialect.QuoteIdentifier("id") + " DESC LIMIT ? OFFSET ?"
	var rows []inboxRow
	if err := db.WithContext(normalizeContext(ctx)).
		Raw(dialect.RebindPlaceholders(query), recipient, limit, opts.Offset).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("notification: list inbox messages: %w", err)
	}
	messages := make([]StoredMessage, 0, len(rows))
	for _, row := range rows {
		msg := StoredMessage{
			ID:        row.ID,
			Recipient: row.Recipient,
			Type:      row.Type,
			Title:     row.Title,
			Body:      row.Body,
			Link:      row.Link,
			CreatedAt: row.CreatedAt.Time,
		}
		if row.ReadAt.Valid {
			readAt := row.ReadAt.Time
			msg.ReadAt = &readAt
		}
		if row.Data.Valid && row.Data.String != "" {
			var data map[string]any
			if err := json.Unmarshal([]byte(row.Data.String), &data); err != nil {
				return nil, fmt.Errorf("notification: decode inbox data: %w", err)
			}
			msg.Data = data
		}
		messages = append(messages, msg)
	}
	return messages, nil
}

// UnreadCount returns the number of unread messages for recipient.
func (i *Inbox) UnreadCount(ctx context.Context, recipient string) (int64, error) {
	db, dialect, err := i.resolve()
	if err != nil {
		return 0, err
	}
	query := "SELECT COUNT(*) FROM " + dialect.QuoteIdentifier(i.table) + " WHERE " +
		dialect.QuoteIdentifier("recipient") + " = ? AND " +
		dialect.QuoteIdentifier("read_at") + " IS NULL"
	var count int64
	if err := db.WithContext(normalizeContext(ctx)).
		Raw(dialect.RebindPlaceholders(query), recipient).
		Scan(&count).Error; err != nil {
		return 0, fmt.Errorf("notification: count unread inbox messages: %w", err)
	}
	return count, nil
}

// MarkRead marks the specified unread messages for recipient as read and
// returns the number of affected rows. Repeated calls are idempotent.
func (i *Inbox) MarkRead(ctx context.Context, recipient string, ids ...int64) (int64, error) {
	db, dialect, err := i.resolve()
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	now := i.currentTime()
	query := "UPDATE " + dialect.QuoteIdentifier(i.table) + " SET " +
		dialect.QuoteIdentifier("read_at") + " = ?, " +
		dialect.QuoteIdentifier("updated_at") + " = ? WHERE " +
		dialect.QuoteIdentifier("recipient") + " = ? AND " +
		dialect.QuoteIdentifier("read_at") + " IS NULL AND " +
		dialect.QuoteIdentifier("id") + " IN (" + placeholders(len(ids)) + ")"
	args := make([]any, 0, 3+len(ids))
	args = append(args, now, now, recipient)
	for _, id := range ids {
		args = append(args, id)
	}
	return i.execCount(ctx, db, dialect, "update read", query, args)
}

// MarkAllRead marks every unread message for recipient as read and returns the
// number of affected rows.
func (i *Inbox) MarkAllRead(ctx context.Context, recipient string) (int64, error) {
	db, dialect, err := i.resolve()
	if err != nil {
		return 0, err
	}
	now := i.currentTime()
	query := "UPDATE " + dialect.QuoteIdentifier(i.table) + " SET " +
		dialect.QuoteIdentifier("read_at") + " = ?, " +
		dialect.QuoteIdentifier("updated_at") + " = ? WHERE " +
		dialect.QuoteIdentifier("recipient") + " = ? AND " +
		dialect.QuoteIdentifier("read_at") + " IS NULL"
	return i.execCount(ctx, db, dialect, "mark all read", query, []any{now, now, recipient})
}

// Delete removes the specified messages for recipient and returns the number
// of deleted rows.
func (i *Inbox) Delete(ctx context.Context, recipient string, ids ...int64) (int64, error) {
	db, dialect, err := i.resolve()
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	query := "DELETE FROM " + dialect.QuoteIdentifier(i.table) + " WHERE " +
		dialect.QuoteIdentifier("recipient") + " = ? AND " +
		dialect.QuoteIdentifier("id") + " IN (" + placeholders(len(ids)) + ")"
	args := make([]any, 0, 1+len(ids))
	args = append(args, recipient)
	for _, id := range ids {
		args = append(args, id)
	}
	return i.execCount(ctx, db, dialect, "delete", query, args)
}

func (i *Inbox) execCount(ctx context.Context, db *gorm.DB, dialect database.Dialect, op, query string, args []any) (int64, error) {
	res := db.WithContext(normalizeContext(ctx)).Exec(dialect.RebindPlaceholders(query), args...)
	if res.Error != nil {
		return 0, fmt.Errorf("notification: %s inbox messages: %w", op, res.Error)
	}
	return res.RowsAffected, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?, ", n-1) + "?"
}
