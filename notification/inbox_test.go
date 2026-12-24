package notification

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mysqldriver "gorm.io/driver/mysql"
	postgresdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/yekern/gin-simple-framework/database"
)

func openSQLiteInbox(t *testing.T) (*Inbox, *gorm.DB) {
	t.Helper()
	cfg := database.Config{
		Default:  "default",
		Timezone: "Asia/Shanghai",
		Connections: map[string]database.ConnectionConfig{
			"default": {Driver: "sqlite", Database: filepath.Join(t.TempDir(), "inbox.sqlite")},
		},
	}
	mgr, err := database.Open(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	db, err := mgr.DB("")
	if err != nil {
		t.Fatalf("mgr.DB: %v", err)
	}
	ctx := context.Background()
	if err := CreateInboxTable(ctx, database.NewSchema(ctx, db), ""); err != nil {
		t.Fatalf("CreateInboxTable: %v", err)
	}
	inbox, err := NewInbox(Config{}, Dependencies{DB: mgr, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("NewInbox: %v", err)
	}
	return inbox, db
}

func TestInbox(t *testing.T) {
	ctx := context.Background()

	t.Run("create table defines columns and recipient index and drop removes it", func(t *testing.T) {
		inbox, db := openSQLiteInbox(t)
		_ = inbox
		var columns []struct {
			Name string
		}
		if err := db.Raw("PRAGMA table_info(`notifications`)").Scan(&columns).Error; err != nil {
			t.Fatalf("PRAGMA table_info: %v", err)
		}
		got := make(map[string]bool, len(columns))
		for _, col := range columns {
			got[col.Name] = true
		}
		for _, name := range []string{"id", "recipient", "type", "title", "body", "link", "data", "read_at", "created_at", "updated_at"} {
			if !got[name] {
				t.Fatalf("missing column %q; columns = %+v", name, columns)
			}
		}
		var indexes []struct {
			Name string
		}
		if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'notifications'").Scan(&indexes).Error; err != nil {
			t.Fatalf("sqlite_master indexes: %v", err)
		}
		foundIndex := false
		for _, idx := range indexes {
			if idx.Name == "notifications_recipient_index" {
				foundIndex = true
			}
		}
		if !foundIndex {
			t.Fatalf("missing recipient index; indexes = %+v", indexes)
		}

		if err := DropInboxTable(ctx, database.NewSchema(ctx, db), ""); err != nil {
			t.Fatalf("DropInboxTable: %v", err)
		}
		if db.Migrator().HasTable("notifications") {
			t.Fatalf("table still exists after DropInboxTable")
		}
	})

	t.Run("inbox channel writes text into storage", func(t *testing.T) {
		inbox, _ := openSQLiteInbox(t)
		notifier, err := New(Options{Channels: []Channel{
			InboxChannel(inbox, func(u *testUser) (string, bool) { return u.ID, u.ID != "" }),
		}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		notif := funcNotification[*testUser]{fn: func(u *testUser) (Messages, error) {
			return Messages{ChannelInbox: Text{
				Type: "welcome", Title: "welcome", Body: "hello", Data: map[string]any{"id": u.ID},
			}}, nil
		}}
		if err := notifier.Send(ctx, notif, &testUser{ID: "user:9"}); err != nil {
			t.Fatalf("Send: %v", err)
		}
		messages, err := inbox.List(ctx, "user:9", ListOptions{})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(messages) != 1 || messages[0].Type != "welcome" || messages[0].Title != "welcome" || messages[0].Body != "hello" {
			t.Fatalf("stored messages = %+v", messages)
		}
		if messages[0].ReadAt != nil {
			t.Fatalf("ReadAt = %v, want nil", messages[0].ReadAt)
		}
		if messages[0].Data["id"] != "user:9" {
			t.Fatalf("stored data = %#v", messages[0].Data)
		}
	})

	t.Run("table helpers validate schema and table name", func(t *testing.T) {
		_, db := openSQLiteInbox(t)
		if err := CreateInboxTable(ctx, nil, ""); err == nil {
			t.Fatalf("CreateInboxTable nil schema = nil error")
		}
		if err := DropInboxTable(ctx, nil, ""); err == nil {
			t.Fatalf("DropInboxTable nil schema = nil error")
		}
		if err := CreateInboxTable(ctx, database.NewSchema(ctx, db), "bad-name"); err == nil || !strings.Contains(err.Error(), "bad-name") {
			t.Fatalf("CreateInboxTable invalid table error = %v", err)
		}
		if err := DropInboxTable(ctx, database.NewSchema(ctx, db), "bad-name"); err == nil || !strings.Contains(err.Error(), "bad-name") {
			t.Fatalf("DropInboxTable invalid table error = %v", err)
		}
		if err := CreateInboxTable(ctx, database.NewSchema(ctx, db), "custom_messages"); err != nil {
			t.Fatalf("CreateInboxTable custom: %v", err)
		}
		if !db.Migrator().HasTable("custom_messages") {
			t.Fatalf("custom table not created")
		}
		if err := DropInboxTable(ctx, database.NewSchema(ctx, db), "custom_messages"); err != nil {
			t.Fatalf("DropInboxTable custom: %v", err)
		}
		if db.Migrator().HasTable("custom_messages") {
			t.Fatalf("custom table still exists after drop")
		}
	})

	t.Run("write and list newest first with data and timestamps", func(t *testing.T) {
		inbox, _ := openSQLiteInbox(t)
		base := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
		inbox.now = func() time.Time { return base }

		for _, title := range []string{"first", "second", "third"} {
			if err := inbox.writeMessage(ctx, "user:1", Text{
				Type:  "notice",
				Title: title,
				Body:  "body-" + title,
				Link:  "/link/" + title,
				Data:  map[string]any{"title": title, "count": 2},
			}); err != nil {
				t.Fatalf("writeMessage %s: %v", title, err)
			}
		}

		messages, err := inbox.List(ctx, "user:1", ListOptions{})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(messages) != 3 {
			t.Fatalf("List len = %d, want 3", len(messages))
		}
		if messages[0].Title != "third" || messages[1].Title != "second" || messages[2].Title != "first" {
			t.Fatalf("List order = %q, %q, %q", messages[0].Title, messages[1].Title, messages[2].Title)
		}
		if messages[0].ID <= messages[1].ID || messages[1].ID <= messages[2].ID {
			t.Fatalf("ids not descending: %d, %d, %d", messages[0].ID, messages[1].ID, messages[2].ID)
		}
		first := messages[2]
		if first.Recipient != "user:1" || first.Type != "notice" || first.Body != "body-first" || first.Link != "/link/first" {
			t.Fatalf("stored message fields = %+v", first)
		}
		if first.ReadAt != nil {
			t.Fatalf("ReadAt = %v, want nil", first.ReadAt)
		}
		if first.Data == nil || first.Data["title"] != "first" || first.Data["count"] != float64(2) {
			t.Fatalf("Data = %#v", first.Data)
		}
		if !first.CreatedAt.Equal(base) {
			t.Fatalf("CreatedAt = %v, want %v", first.CreatedAt, base)
		}

		if err := inbox.writeMessage(ctx, "user:1", Text{Type: "plain", Title: "no-data", Body: "b"}); err != nil {
			t.Fatalf("writeMessage no data: %v", err)
		}
		messages, err = inbox.List(ctx, "user:1", ListOptions{Limit: 1})
		if err != nil {
			t.Fatalf("List latest: %v", err)
		}
		if len(messages) != 1 || messages[0].Data != nil {
			t.Fatalf("no-data message = %+v", messages)
		}
	})

	t.Run("list filters unread and enforces limit and offset", func(t *testing.T) {
		inbox, _ := openSQLiteInbox(t)

		for range 105 {
			if err := inbox.writeMessage(ctx, "bulk", Text{Type: "t", Title: "title", Body: "body"}); err != nil {
				t.Fatalf("writeMessage: %v", err)
			}
		}
		if _, err := inbox.List(ctx, "bulk", ListOptions{Offset: -1}); err == nil {
			t.Fatalf("List negative offset = nil error")
		}

		messages, err := inbox.List(ctx, "bulk", ListOptions{})
		if err != nil {
			t.Fatalf("List default: %v", err)
		}
		if len(messages) != 20 {
			t.Fatalf("default List len = %d, want 20", len(messages))
		}

		messages, err = inbox.List(ctx, "bulk", ListOptions{Limit: 500})
		if err != nil {
			t.Fatalf("List capped: %v", err)
		}
		if len(messages) != 100 {
			t.Fatalf("capped List len = %d, want 100", len(messages))
		}

		messages, err = inbox.List(ctx, "bulk", ListOptions{Limit: 5, Offset: 5})
		if err != nil {
			t.Fatalf("List paged: %v", err)
		}
		if len(messages) != 5 {
			t.Fatalf("paged List len = %d, want 5", len(messages))
		}

		// Mark the newest message read; UnreadOnly must skip it.
		newest, err := inbox.List(ctx, "bulk", ListOptions{Limit: 1})
		if err != nil {
			t.Fatalf("List newest: %v", err)
		}
		if _, err := inbox.MarkRead(ctx, "bulk", newest[0].ID); err != nil {
			t.Fatalf("MarkRead: %v", err)
		}
		unread, err := inbox.List(ctx, "bulk", ListOptions{UnreadOnly: true, Limit: 1})
		if err != nil {
			t.Fatalf("List unread: %v", err)
		}
		if len(unread) != 1 || unread[0].ID == newest[0].ID {
			t.Fatalf("unread newest = %+v, marked id = %d", unread, newest[0].ID)
		}
	})

	t.Run("unread count and mark read rules", func(t *testing.T) {
		inbox, _ := openSQLiteInbox(t)
		for range 3 {
			if err := inbox.writeMessage(ctx, "user:1", Text{Type: "t", Title: "title", Body: "body"}); err != nil {
				t.Fatalf("writeMessage: %v", err)
			}
		}
		if err := inbox.writeMessage(ctx, "user:2", Text{Type: "t", Title: "other", Body: "body"}); err != nil {
			t.Fatalf("writeMessage other: %v", err)
		}

		count, err := inbox.UnreadCount(ctx, "user:1")
		if err != nil {
			t.Fatalf("UnreadCount: %v", err)
		}
		if count != 3 {
			t.Fatalf("UnreadCount = %d, want 3", count)
		}

		user1, err := inbox.List(ctx, "user:1", ListOptions{})
		if err != nil {
			t.Fatalf("List user:1: %v", err)
		}
		user2, err := inbox.List(ctx, "user:2", ListOptions{})
		if err != nil {
			t.Fatalf("List user:2: %v", err)
		}
		if len(user1) != 3 || len(user2) != 1 {
			t.Fatalf("recipient lists: user1=%d user2=%d", len(user1), len(user2))
		}

		if n, err := inbox.MarkRead(ctx, "user:1"); err != nil || n != 0 {
			t.Fatalf("MarkRead no ids = %d, %v; want 0, nil", n, err)
		}
		// Other recipient's id must not be affected.
		if n, err := inbox.MarkRead(ctx, "user:1", user2[0].ID); err != nil || n != 0 {
			t.Fatalf("MarkRead cross recipient = %d, %v; want 0, nil", n, err)
		}
		if n, err := inbox.MarkRead(ctx, "user:1", user1[0].ID, user1[1].ID); err != nil || n != 2 {
			t.Fatalf("MarkRead two = %d, %v; want 2, nil", n, err)
		}
		if n, err := inbox.MarkRead(ctx, "user:1", user1[0].ID, user1[1].ID); err != nil || n != 0 {
			t.Fatalf("MarkRead repeat = %d, %v; want 0, nil", n, err)
		}
		count, err = inbox.UnreadCount(ctx, "user:1")
		if err != nil || count != 1 {
			t.Fatalf("UnreadCount after marks = %d, %v; want 1, nil", count, err)
		}
		count, err = inbox.UnreadCount(ctx, "user:2")
		if err != nil || count != 1 {
			t.Fatalf("UnreadCount user:2 = %d, %v; want 1, nil", count, err)
		}

		if n, err := inbox.MarkAllRead(ctx, "user:1"); err != nil || n != 1 {
			t.Fatalf("MarkAllRead = %d, %v; want 1, nil", n, err)
		}
		if n, err := inbox.MarkAllRead(ctx, "user:1"); err != nil || n != 0 {
			t.Fatalf("MarkAllRead repeat = %d, %v; want 0, nil", n, err)
		}
		unread, err := inbox.List(ctx, "user:1", ListOptions{UnreadOnly: true})
		if err != nil {
			t.Fatalf("List unread: %v", err)
		}
		if len(unread) != 0 {
			t.Fatalf("unread messages after MarkAllRead = %d, want 0", len(unread))
		}
		all, err := inbox.List(ctx, "user:1", ListOptions{})
		if err != nil {
			t.Fatalf("List all: %v", err)
		}
		for _, msg := range all {
			if msg.ReadAt == nil {
				t.Fatalf("message %d ReadAt = nil after MarkAllRead", msg.ID)
			}
		}
		count, err = inbox.UnreadCount(ctx, "user:2")
		if err != nil || count != 1 {
			t.Fatalf("UnreadCount user:2 after MarkAllRead user:1 = %d, %v; want 1, nil", count, err)
		}
	})

	t.Run("delete rules and recipient isolation", func(t *testing.T) {
		inbox, _ := openSQLiteInbox(t)
		for range 2 {
			if err := inbox.writeMessage(ctx, "user:1", Text{Type: "t", Title: "a", Body: "b"}); err != nil {
				t.Fatalf("writeMessage: %v", err)
			}
		}
		if err := inbox.writeMessage(ctx, "user:2", Text{Type: "t", Title: "c", Body: "d"}); err != nil {
			t.Fatalf("writeMessage other: %v", err)
		}
		user1, err := inbox.List(ctx, "user:1", ListOptions{})
		if err != nil {
			t.Fatalf("List user:1: %v", err)
		}
		user2, err := inbox.List(ctx, "user:2", ListOptions{})
		if err != nil {
			t.Fatalf("List user:2: %v", err)
		}

		if n, err := inbox.Delete(ctx, "user:1"); err != nil || n != 0 {
			t.Fatalf("Delete no ids = %d, %v; want 0, nil", n, err)
		}
		if n, err := inbox.Delete(ctx, "user:1", user2[0].ID); err != nil || n != 0 {
			t.Fatalf("Delete cross recipient = %d, %v; want 0, nil", n, err)
		}
		if n, err := inbox.Delete(ctx, "user:1", user1[0].ID); err != nil || n != 1 {
			t.Fatalf("Delete one = %d, %v; want 1, nil", n, err)
		}
		remaining, err := inbox.List(ctx, "user:1", ListOptions{})
		if err != nil {
			t.Fatalf("List remaining: %v", err)
		}
		if len(remaining) != 1 || remaining[0].ID != user1[1].ID {
			t.Fatalf("remaining = %+v, want id %d", remaining, user1[1].ID)
		}
		stillThere, err := inbox.List(ctx, "user:2", ListOptions{})
		if err != nil {
			t.Fatalf("List user:2: %v", err)
		}
		if len(stillThere) != 1 {
			t.Fatalf("user:2 messages = %d, want 1", len(stillThere))
		}
	})

	t.Run("invalid data values fail and invalid stored json errors on list", func(t *testing.T) {
		inbox, db := openSQLiteInbox(t)

		err := inbox.writeMessage(ctx, "user:1", Text{
			Type: "bad", Title: "t", Body: "b",
			Data: map[string]any{"fn": func() {}},
		})
		if err == nil || !strings.Contains(err.Error(), "encode data") {
			t.Fatalf("writeMessage invalid data error = %v", err)
		}
		messages, err := inbox.List(ctx, "user:1", ListOptions{})
		if err != nil {
			t.Fatalf("List after failed write: %v", err)
		}
		if len(messages) != 0 {
			t.Fatalf("failed write stored %d messages", len(messages))
		}

		now := time.Now()
		if err := db.Exec(
			"INSERT INTO notifications (recipient, type, title, body, link, data, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			"user:1", "bad", "t", "b", "", "{not-json", now, now,
		).Error; err != nil {
			t.Fatalf("insert invalid json: %v", err)
		}
		if _, err := inbox.List(ctx, "user:1", ListOptions{}); err == nil || !strings.Contains(err.Error(), "decode inbox data") {
			t.Fatalf("List invalid json error = %v", err)
		}
	})

	t.Run("nil inbox reports errors", func(t *testing.T) {
		var inbox *Inbox
		if _, err := inbox.List(ctx, "user:1", ListOptions{}); err == nil {
			t.Fatalf("nil inbox List = nil error")
		}
		if _, err := inbox.UnreadCount(ctx, "user:1"); err == nil {
			t.Fatalf("nil inbox UnreadCount = nil error")
		}
		if _, err := inbox.MarkAllRead(ctx, "user:1"); err == nil {
			t.Fatalf("nil inbox MarkAllRead = nil error")
		}
		if _, err := inbox.Delete(ctx, "user:1", 1); err == nil {
			t.Fatalf("nil inbox Delete = nil error")
		}
		if err := inbox.writeMessage(ctx, "user:1", Text{}); err == nil {
			t.Fatalf("nil inbox writeMessage = nil error")
		}
	})
}

func TestDatabaseIntegration(t *testing.T) {
	ctx := context.Background()
	type dialectCase struct {
		name string
		env  string
		open func(dsn string) (*gorm.DB, error)
	}
	cases := []dialectCase{
		{
			name: "mysql",
			env:  "TEST_MYSQL_DSN",
			open: func(dsn string) (*gorm.DB, error) {
				return gorm.Open(mysqldriver.Open(dsn), &gorm.Config{
					DisableAutomaticPing: true,
					Logger:               gormlogger.Default.LogMode(gormlogger.Silent),
				})
			},
		},
		{
			name: "postgres",
			env:  "TEST_POSTGRES_DSN",
			open: func(dsn string) (*gorm.DB, error) {
				return gorm.Open(postgresdriver.Open(dsn), &gorm.Config{
					DisableAutomaticPing: true,
					Logger:               gormlogger.Default.LogMode(gormlogger.Silent),
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skipf("%s is not set", tc.env)
			}
			db, err := tc.open(dsn)
			if err != nil {
				t.Fatalf("gorm.Open: %v", err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatalf("db.DB: %v", err)
			}
			t.Cleanup(func() {
				if err := sqlDB.Close(); err != nil {
					t.Fatalf("close %s: %v", tc.name, err)
				}
			})

			table := fmt.Sprintf("notifications_it_%d", time.Now().UnixNano())
			schema := database.NewSchema(ctx, db)
			if err := CreateInboxTable(ctx, schema, table); err != nil {
				t.Fatalf("CreateInboxTable: %v", err)
			}
			t.Cleanup(func() {
				if err := database.NewSchema(ctx, db).DropTableIfExists(table); err != nil {
					t.Errorf("cleanup drop %s: %v", table, err)
				}
			})

			inbox := newInbox(db, table, slog.New(slog.DiscardHandler))
			if err := inbox.writeMessage(ctx, "user:1", Text{
				Type: "notice", Title: "first", Body: "body", Data: map[string]any{"k": "v"},
			}); err != nil {
				t.Fatalf("writeMessage first: %v", err)
			}
			if err := inbox.writeMessage(ctx, "user:1", Text{Type: "notice", Title: "second", Body: "body"}); err != nil {
				t.Fatalf("writeMessage second: %v", err)
			}
			if err := inbox.writeMessage(ctx, "user:2", Text{Type: "notice", Title: "other", Body: "body"}); err != nil {
				t.Fatalf("writeMessage other: %v", err)
			}

			messages, err := inbox.List(ctx, "user:1", ListOptions{})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(messages) != 2 || messages[0].Title != "second" || messages[1].Title != "first" {
				t.Fatalf("List = %+v", messages)
			}
			if messages[1].Data["k"] != "v" {
				t.Fatalf("Data = %#v", messages[1].Data)
			}
			count, err := inbox.UnreadCount(ctx, "user:1")
			if err != nil || count != 2 {
				t.Fatalf("UnreadCount = %d, %v; want 2, nil", count, err)
			}
			if n, err := inbox.MarkRead(ctx, "user:1", messages[0].ID); err != nil || n != 1 {
				t.Fatalf("MarkRead = %d, %v; want 1, nil", n, err)
			}
			if n, err := inbox.MarkRead(ctx, "user:1", messages[0].ID); err != nil || n != 0 {
				t.Fatalf("MarkRead repeat = %d, %v; want 0, nil", n, err)
			}
			if n, err := inbox.MarkAllRead(ctx, "user:1"); err != nil || n != 1 {
				t.Fatalf("MarkAllRead = %d, %v; want 1, nil", n, err)
			}
			user2, err := inbox.List(ctx, "user:2", ListOptions{UnreadOnly: true})
			if err != nil {
				t.Fatalf("List user:2: %v", err)
			}
			if len(user2) != 1 {
				t.Fatalf("user:2 unread = %d, want 1", len(user2))
			}
			if n, err := inbox.Delete(ctx, "user:1", messages[1].ID); err != nil || n != 1 {
				t.Fatalf("Delete = %d, %v; want 1, nil", n, err)
			}
			remaining, err := inbox.List(ctx, "user:1", ListOptions{})
			if err != nil || len(remaining) != 1 {
				t.Fatalf("remaining = %d, %v; want 1, nil", len(remaining), err)
			}
		})
	}
}
