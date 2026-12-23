package session

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	mysqldriver "gorm.io/driver/mysql"
	postgresdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/yekern/gin-simple-framework/database"
)

type sessionSQLCapture struct {
	mu         sync.Mutex
	statements []string
}

func (c *sessionSQLCapture) LogMode(gormlogger.LogLevel) gormlogger.Interface { return c }
func (c *sessionSQLCapture) Info(context.Context, string, ...any)             {}
func (c *sessionSQLCapture) Warn(context.Context, string, ...any)             {}
func (c *sessionSQLCapture) Error(context.Context, string, ...any)            {}

func (c *sessionSQLCapture) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	text, _ := fc()
	if strings.TrimSpace(text) == "" {
		return
	}
	c.mu.Lock()
	c.statements = append(c.statements, text)
	c.mu.Unlock()
}

func (c *sessionSQLCapture) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.statements...)
}

func (c *sessionSQLCapture) reset() {
	c.mu.Lock()
	c.statements = nil
	c.mu.Unlock()
}

func openSessionSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlitedriver.Open(filepath.Join(t.TempDir(), "session.db")), &gorm.Config{
		Logger: gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("gorm.Open(sqlite): %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func openSessionDatabaseStore(t *testing.T) (*DatabaseStore, *gorm.DB) {
	t.Helper()
	db := openSessionSQLite(t)
	if err := CreateTable(context.Background(), database.NewSchema(context.Background(), db), ""); err != nil {
		t.Fatalf("CreateTable: %v", err)
	}
	return NewDatabaseStore(db, ""), db
}

func newDryRunSessionDB(t *testing.T, dialect string) (*gorm.DB, *sessionSQLCapture) {
	t.Helper()
	capture := &sessionSQLCapture{}
	var dialector gorm.Dialector
	switch dialect {
	case "mysql":
		dialector = mysqldriver.New(mysqldriver.Config{
			DSN:                       "user:pass@tcp(127.0.0.1:3306)/app",
			SkipInitializeWithVersion: true,
		})
	case "postgres":
		dialector = postgresdriver.Open("postgres://user:pass@127.0.0.1:5432/app?sslmode=disable")
	case "sqlite":
		dialector = sqlitedriver.Open(":memory:")
	default:
		t.Fatalf("unsupported dialect %q", dialect)
	}
	db, err := gorm.Open(dialector, &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
		Logger:               capture,
	})
	if err != nil {
		t.Fatalf("gorm.Open(%s): %v", dialect, err)
	}
	return db, capture
}

type namedSessionDialector struct {
	gorm.Dialector
	name string
}

func (d namedSessionDialector) Name() string { return d.name }

var _ gorm.Dialector = namedSessionDialector{}

func sessionRowCount(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM " + table).Row().Scan(&n); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func sqliteObjectCount(t *testing.T, db *gorm.DB, kind, name string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = ? AND name = ?", kind, name).Row().Scan(&n); err != nil {
		t.Fatalf("sqlite_master count %s %s: %v", kind, name, err)
	}
	return n
}

func sessionExpiresAt(t *testing.T, db *gorm.DB, table, id string) int64 {
	t.Helper()
	var expiresAt int64
	if err := db.Raw(`SELECT "expires_at" FROM "`+table+`" WHERE "id" = ?`, id).Row().Scan(&expiresAt); err != nil {
		t.Fatalf("select expires_at: %v", err)
	}
	return expiresAt
}

func TestStoreDatabase(t *testing.T) {
	ctx := context.Background()

	t.Run("create and drop table", func(t *testing.T) {
		db := openSessionSQLite(t)
		schema := database.NewSchema(ctx, db)

		if err := CreateTable(ctx, schema, ""); err != nil {
			t.Fatalf("CreateTable: %v", err)
		}
		if n := sqliteObjectCount(t, db, "table", "sessions"); n != 1 {
			t.Fatalf("sessions table count = %d", n)
		}
		if n := sqliteObjectCount(t, db, "index", "sessions_expires_at_index"); n != 1 {
			t.Fatalf("sessions_expires_at_index count = %d", n)
		}

		rows, err := db.Raw(`PRAGMA table_info("sessions")`).Rows()
		if err != nil {
			t.Fatalf("PRAGMA table_info: %v", err)
		}
		columns := map[string]struct {
			typ     string
			notNull int
			pk      int
		}{}
		for rows.Next() {
			var (
				cid     int
				name    string
				typ     string
				notNull int
				dflt    sql.NullString
				pk      int
			)
			if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
				_ = rows.Close()
				t.Fatalf("scan table_info: %v", err)
			}
			columns[name] = struct {
				typ     string
				notNull int
				pk      int
			}{typ: typ, notNull: notNull, pk: pk}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			t.Fatalf("table_info rows: %v", err)
		}
		_ = rows.Close()

		idCol, ok := columns["id"]
		if !ok || idCol.pk != 1 || !strings.Contains(strings.ToUpper(idCol.typ), "CHAR(64)") {
			t.Fatalf("id column = %+v", idCol)
		}
		payloadCol, ok := columns["payload"]
		if !ok || payloadCol.notNull != 1 || !strings.Contains(strings.ToUpper(payloadCol.typ), "BLOB") {
			t.Fatalf("payload column = %+v", payloadCol)
		}
		expiresCol, ok := columns["expires_at"]
		if !ok || expiresCol.notNull != 1 || !strings.Contains(strings.ToUpper(expiresCol.typ), "INT") {
			t.Fatalf("expires_at column = %+v", expiresCol)
		}

		if err := CreateTable(ctx, schema, "user_sessions"); err != nil {
			t.Fatalf("CreateTable custom: %v", err)
		}
		if n := sqliteObjectCount(t, db, "table", "user_sessions"); n != 1 {
			t.Fatalf("user_sessions table count = %d", n)
		}
		if err := DropTable(ctx, schema, "user_sessions"); err != nil {
			t.Fatalf("DropTable custom: %v", err)
		}
		if n := sqliteObjectCount(t, db, "table", "user_sessions"); n != 0 {
			t.Fatalf("user_sessions still exists: %d", n)
		}
		if err := DropTable(ctx, schema, ""); err != nil {
			t.Fatalf("DropTable: %v", err)
		}
		if n := sqliteObjectCount(t, db, "table", "sessions"); n != 0 {
			t.Fatalf("sessions still exists: %d", n)
		}

		if err := CreateTable(ctx, schema, "bad-name"); err == nil || !strings.Contains(err.Error(), "invalid table name") {
			t.Fatalf("CreateTable bad name error = %v", err)
		}
		if err := DropTable(ctx, schema, "bad-name"); err == nil || !strings.Contains(err.Error(), "invalid table name") {
			t.Fatalf("DropTable bad name error = %v", err)
		}
		if err := CreateTable(ctx, nil, ""); err == nil {
			t.Fatal("CreateTable nil schema succeeded")
		}
		if err := DropTable(ctx, nil, ""); err == nil {
			t.Fatal("DropTable nil schema succeeded")
		}
	})

	t.Run("crud expiration upsert and purge", func(t *testing.T) {
		store, db := openSessionDatabaseStore(t)
		base := time.Unix(1_700_000_000, 0).UTC()
		store.now = func() time.Time { return base }

		if payload, found, err := store.Load(ctx, "missing"); err != nil || found || payload != nil {
			t.Fatalf("Load missing = %q, %v, %v", payload, found, err)
		}

		if err := store.Save(ctx, "id-1", []byte("first"), 2*time.Hour); err != nil {
			t.Fatalf("Save first: %v", err)
		}
		if got, found, err := store.Load(ctx, "id-1"); err != nil || !found || string(got) != "first" {
			t.Fatalf("Load first = %q, %v, %v", got, found, err)
		}
		if got := sessionExpiresAt(t, db, "sessions", "id-1"); got != base.Add(2*time.Hour).UnixMilli() {
			t.Fatalf("expires_at = %d, want %d", got, base.Add(2*time.Hour).UnixMilli())
		}

		base = base.Add(time.Hour)
		if err := store.Save(ctx, "id-1", []byte("second"), 2*time.Hour); err != nil {
			t.Fatalf("Save overwrite: %v", err)
		}
		if n := sessionRowCount(t, db, "sessions"); n != 1 {
			t.Fatalf("row count after upsert = %d", n)
		}
		if got := sessionExpiresAt(t, db, "sessions", "id-1"); got != base.Add(2*time.Hour).UnixMilli() {
			t.Fatalf("refreshed expires_at = %d, want %d", got, base.Add(2*time.Hour).UnixMilli())
		}
		if got, found, err := store.Load(ctx, "id-1"); err != nil || !found || string(got) != "second" {
			t.Fatalf("Load overwritten = %q, %v, %v", got, found, err)
		}

		if err := store.Save(ctx, "id-1", []byte("third"), 30*time.Second); err != nil {
			t.Fatalf("Save short ttl: %v", err)
		}
		base = base.Add(30 * time.Second)
		if _, found, err := store.Load(ctx, "id-1"); err != nil || found {
			t.Fatalf("Load at expiry = %v, %v", found, err)
		}
		if n := sessionRowCount(t, db, "sessions"); n != 1 {
			t.Fatalf("expired row should remain until purge, count = %d", n)
		}
		if err := store.PurgeExpired(ctx); err != nil {
			t.Fatalf("PurgeExpired: %v", err)
		}
		if n := sessionRowCount(t, db, "sessions"); n != 0 {
			t.Fatalf("row count after purge = %d", n)
		}

		if err := store.Save(ctx, "live", []byte("live"), time.Hour); err != nil {
			t.Fatalf("Save live: %v", err)
		}
		if err := store.Save(ctx, "old", []byte("old"), time.Second); err != nil {
			t.Fatalf("Save old: %v", err)
		}
		base = base.Add(2 * time.Second)
		if err := store.Save(ctx, "fresh", []byte("fresh"), time.Hour); err != nil {
			t.Fatalf("Save fresh: %v", err)
		}
		if err := store.PurgeExpired(ctx); err != nil {
			t.Fatalf("PurgeExpired mixed: %v", err)
		}
		if n := sessionRowCount(t, db, "sessions"); n != 2 {
			t.Fatalf("row count after mixed purge = %d", n)
		}
		if _, found, err := store.Load(ctx, "old"); err != nil || found {
			t.Fatalf("old after purge = %v, %v", found, err)
		}
		for _, id := range []string{"live", "fresh"} {
			got, found, err := store.Load(ctx, id)
			if err != nil || !found || string(got) != id {
				t.Fatalf("Load %s = %q, %v, %v", id, got, found, err)
			}
		}

		if err := store.Delete(ctx, "live"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, found, err := store.Load(ctx, "live"); err != nil || found {
			t.Fatalf("Load deleted = %v, %v", found, err)
		}
		if err := store.Delete(ctx, "missing"); err != nil {
			t.Fatalf("Delete missing: %v", err)
		}
		if n := sessionRowCount(t, db, "sessions"); n != 1 {
			t.Fatalf("row count after delete = %d", n)
		}

		base = base.Add(time.Hour)
		if err := store.Save(ctx, "sub-ms", []byte("v"), 500*time.Microsecond); err != nil {
			t.Fatalf("Save sub-ms: %v", err)
		}
		if got := sessionExpiresAt(t, db, "sessions", "sub-ms"); got != base.UnixMilli()+1 {
			t.Fatalf("sub-ms expires_at = %d, want %d", got, base.UnixMilli()+1)
		}
		if err := store.Save(ctx, "sub-ms2", []byte("v"), 1500*time.Microsecond); err != nil {
			t.Fatalf("Save 1.5ms: %v", err)
		}
		if got := sessionExpiresAt(t, db, "sessions", "sub-ms2"); got != base.UnixMilli()+2 {
			t.Fatalf("1.5ms expires_at = %d, want %d", got, base.UnixMilli()+2)
		}
	})

	t.Run("nil db invalid table and dialect", func(t *testing.T) {
		if _, _, err := (*DatabaseStore)(nil).Load(ctx, "id"); err == nil {
			t.Fatal("nil store Load succeeded")
		}

		nilStore := NewDatabaseStore(nil, "")
		if _, _, err := nilStore.Load(ctx, "id"); err == nil || !strings.Contains(err.Error(), "db is nil") {
			t.Fatalf("nil db Load error = %v", err)
		}
		if err := nilStore.Save(ctx, "id", []byte("v"), time.Hour); err == nil || !strings.Contains(err.Error(), "db is nil") {
			t.Fatalf("nil db Save error = %v", err)
		}
		if err := nilStore.Delete(ctx, "id"); err == nil || !strings.Contains(err.Error(), "db is nil") {
			t.Fatalf("nil db Delete error = %v", err)
		}
		if err := nilStore.PurgeExpired(ctx); err == nil || !strings.Contains(err.Error(), "db is nil") {
			t.Fatalf("nil db PurgeExpired error = %v", err)
		}

		db := openSessionSQLite(t)
		badTable := NewDatabaseStore(db, "bad-name")
		if _, _, err := badTable.Load(ctx, "id"); err == nil || !strings.Contains(err.Error(), "invalid table name") {
			t.Fatalf("bad table Load error = %v", err)
		}
		if err := badTable.Save(ctx, "id", []byte("v"), time.Hour); err == nil || !strings.Contains(err.Error(), "invalid table name") {
			t.Fatalf("bad table Save error = %v", err)
		}
		if err := badTable.Delete(ctx, "id"); err == nil || !strings.Contains(err.Error(), "invalid table name") {
			t.Fatalf("bad table Delete error = %v", err)
		}
		if err := badTable.PurgeExpired(ctx); err == nil || !strings.Contains(err.Error(), "invalid table name") {
			t.Fatalf("bad table PurgeExpired error = %v", err)
		}

		oracle, err := gorm.Open(namedSessionDialector{Dialector: sqlitedriver.Open(":memory:"), name: "oracle"}, &gorm.Config{
			DisableAutomaticPing: true,
			Logger:               gormlogger.Default.LogMode(gormlogger.Silent),
		})
		if err != nil {
			t.Fatalf("gorm.Open(oracle): %v", err)
		}
		badDialect := NewDatabaseStore(oracle, "")
		if _, _, err := badDialect.Load(ctx, "id"); err == nil || !strings.Contains(err.Error(), "unsupported database dialect") {
			t.Fatalf("bad dialect Load error = %v", err)
		}
		if err := badDialect.Save(ctx, "id", []byte("v"), time.Hour); err == nil || !strings.Contains(err.Error(), "unsupported database dialect") {
			t.Fatalf("bad dialect Save error = %v", err)
		}
	})

	t.Run("dialect DDL and SQL", func(t *testing.T) {
		type dialectCase struct {
			dialect    string
			createHead string
			dropStmt   string
			indexStmt  string
			comment    string
			payload    string
			expires    string
			upsert     string
		}
		cases := []dialectCase{
			{
				dialect:    "mysql",
				createHead: "CREATE TABLE `sessions` (",
				dropStmt:   "DROP TABLE `sessions`",
				indexStmt:  "CREATE INDEX `sessions_expires_at_index`",
				comment:    "COMMENT='服务端会话表'",
				payload:    "`payload` BLOB",
				expires:    "`expires_at` BIGINT",
				upsert:     "ON DUPLICATE KEY UPDATE",
			},
			{
				dialect:    "postgres",
				createHead: `CREATE TABLE "sessions" (`,
				dropStmt:   `DROP TABLE "sessions"`,
				indexStmt:  `CREATE INDEX "sessions_expires_at_index"`,
				comment:    `COMMENT ON TABLE "sessions" IS`,
				payload:    `"payload" BYTEA`,
				expires:    `"expires_at" BIGINT`,
				upsert:     `ON CONFLICT ("id") DO UPDATE SET`,
			},
			{
				dialect:    "sqlite",
				createHead: `CREATE TABLE "sessions" (`,
				dropStmt:   `DROP TABLE "sessions"`,
				indexStmt:  `CREATE INDEX "sessions_expires_at_index"`,
				payload:    `"payload" BLOB`,
				expires:    `"expires_at" INTEGER`,
				upsert:     `ON CONFLICT ("id") DO UPDATE SET`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.dialect, func(t *testing.T) {
				db, capture := newDryRunSessionDB(t, tc.dialect)
				schema := database.NewSchema(ctx, db)
				if err := CreateTable(ctx, schema, ""); err != nil {
					t.Fatalf("CreateTable: %v", err)
				}
				joined := strings.Join(capture.snapshot(), "\n")
				if joined == "" {
					t.Fatal("no statements captured")
				}
				for _, want := range []string{
					tc.createHead,
					"id", "payload", "expires_at",
					"CHAR(64)",
					tc.payload,
					tc.expires,
					"PRIMARY KEY",
					tc.indexStmt,
				} {
					if !strings.Contains(joined, want) {
						t.Fatalf("CREATE DDL missing %q:\n%s", want, joined)
					}
				}
				if tc.dialect != "sqlite" {
					if !strings.Contains(joined, "服务端会话表") {
						t.Fatalf("CREATE DDL missing table comment:\n%s", joined)
					}
					if !strings.Contains(joined, "JSON 编码的会话数据与 Flash 标记") {
						t.Fatalf("CREATE DDL missing column comment:\n%s", joined)
					}
				}

				capture.reset()
				if err := DropTable(ctx, schema, ""); err != nil {
					t.Fatalf("DropTable: %v", err)
				}
				dropStatements := capture.snapshot()
				if len(dropStatements) != 1 || dropStatements[0] != tc.dropStmt {
					t.Fatalf("DropTable statements = %#v, want [%q]", dropStatements, tc.dropStmt)
				}

				store := NewDatabaseStore(db, "")
				dialect := database.Dialect(tc.dialect)
				saveSQL := store.saveSQL(dialect)
				if !strings.Contains(saveSQL, tc.upsert) || !strings.Contains(saveSQL, "expires_at") {
					t.Fatalf("saveSQL(%s) = %s", tc.dialect, saveSQL)
				}
				if tc.dialect == "postgres" && (!strings.Contains(saveSQL, "$1") || !strings.Contains(saveSQL, "$3")) {
					t.Fatalf("postgres saveSQL placeholders: %s", saveSQL)
				}
				loadSQL := store.loadSQL(dialect)
				if !strings.Contains(loadSQL, "expires_at") || !strings.Contains(loadSQL, "id") {
					t.Fatalf("loadSQL(%s) = %s", tc.dialect, loadSQL)
				}
				if tc.dialect == "postgres" && (!strings.Contains(loadSQL, "$1") || !strings.Contains(loadSQL, "$2")) {
					t.Fatalf("postgres loadSQL placeholders: %s", loadSQL)
				}
				deleteSQL := store.deleteSQL(dialect)
				if !strings.Contains(deleteSQL, "DELETE FROM") || !strings.Contains(deleteSQL, "id") {
					t.Fatalf("deleteSQL(%s) = %s", tc.dialect, deleteSQL)
				}
				purgeSQL := store.purgeSQL(dialect)
				if !strings.Contains(purgeSQL, "DELETE FROM") || !strings.Contains(purgeSQL, "expires_at") {
					t.Fatalf("purgeSQL(%s) = %s", tc.dialect, purgeSQL)
				}
				if tc.dialect == "postgres" && !strings.Contains(purgeSQL, "$1") {
					t.Fatalf("postgres purgeSQL placeholders: %s", purgeSQL)
				}
			})
		}
	})
}

func TestDatabaseIntegration(t *testing.T) {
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

			table := fmt.Sprintf("session_it_%d", time.Now().UnixNano())
			schema := database.NewSchema(context.Background(), db)
			if err := CreateTable(context.Background(), schema, table); err != nil {
				t.Fatalf("CreateTable: %v", err)
			}
			t.Cleanup(func() {
				if err := database.NewSchema(context.Background(), db).DropTableIfExists(table); err != nil {
					t.Errorf("cleanup drop %s: %v", table, err)
				}
			})

			ctx := context.Background()
			store := NewDatabaseStore(db, table)
			base := time.Unix(1_700_000_000, 0).UTC()
			store.now = func() time.Time { return base }

			if err := store.Save(ctx, "id-1", []byte("first"), time.Hour); err != nil {
				t.Fatalf("Save: %v", err)
			}
			got, found, err := store.Load(ctx, "id-1")
			if err != nil || !found || !bytes.Equal(got, []byte("first")) {
				t.Fatalf("Load = %q, %v, %v", got, found, err)
			}
			if err := store.Save(ctx, "id-1", []byte("second"), time.Hour); err != nil {
				t.Fatalf("Save overwrite: %v", err)
			}
			got, found, err = store.Load(ctx, "id-1")
			if err != nil || !found || !bytes.Equal(got, []byte("second")) {
				t.Fatalf("Load overwrite = %q, %v, %v", got, found, err)
			}
			if n := sessionRowCount(t, db, table); n != 1 {
				t.Fatalf("row count = %d, want 1", n)
			}

			if err := store.Save(ctx, "id-expired", []byte("old"), time.Second); err != nil {
				t.Fatalf("Save expired: %v", err)
			}
			base = base.Add(2 * time.Second)
			if _, found, err := store.Load(ctx, "id-expired"); err != nil || found {
				t.Fatalf("Load expired = %v, %v", found, err)
			}
			if err := store.PurgeExpired(ctx); err != nil {
				t.Fatalf("PurgeExpired: %v", err)
			}
			if err := store.Delete(ctx, "id-1"); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if n := sessionRowCount(t, db, table); n != 0 {
				t.Fatalf("row count after purge/delete = %d", n)
			}
		})
	}
}
