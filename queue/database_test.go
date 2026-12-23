package queue

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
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

type queueSQLCapture struct {
	mu         sync.Mutex
	statements []string
}

func (c *queueSQLCapture) LogMode(gormlogger.LogLevel) gormlogger.Interface { return c }
func (c *queueSQLCapture) Info(context.Context, string, ...any)             {}
func (c *queueSQLCapture) Warn(context.Context, string, ...any)             {}
func (c *queueSQLCapture) Error(context.Context, string, ...any)            {}

func (c *queueSQLCapture) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sqlText, _ := fc()
	if strings.TrimSpace(sqlText) == "" {
		return
	}
	c.mu.Lock()
	c.statements = append(c.statements, sqlText)
	c.mu.Unlock()
}

func (c *queueSQLCapture) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.statements...)
}

func (c *queueSQLCapture) reset() {
	c.mu.Lock()
	c.statements = nil
	c.mu.Unlock()
}

func openQueueSQLiteManager(t *testing.T) *database.Manager {
	t.Helper()
	cfg := database.Config{
		Default:  "default",
		Timezone: "Asia/Shanghai",
		Connections: map[string]database.ConnectionConfig{
			"default": {Driver: "sqlite", Database: ":memory:"},
		},
	}
	mgr, err := database.Open(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr
}

func openQueueSQLiteMultiManager(t *testing.T) *database.Manager {
	t.Helper()
	cfg := database.Config{
		Default:  "default",
		Timezone: "Asia/Shanghai",
		Connections: map[string]database.ConnectionConfig{
			"default": {Driver: "sqlite", Database: ":memory:"},
			"queue":   {Driver: "sqlite", Database: ":memory:"},
		},
	}
	mgr, err := database.Open(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr
}

func newDatabaseQueueTestDriver(t *testing.T, table string) (*DatabaseDriver, *gorm.DB) {
	t.Helper()
	mgr := openQueueSQLiteManager(t)
	db := mgr.Default()
	if err := CreateTable(context.Background(), database.NewSchema(context.Background(), db), table); err != nil {
		t.Fatalf("CreateTable: %v", err)
	}
	return NewDatabaseDriver(db, table), db
}

func newDryRunQueueDB(t *testing.T, dialect string) (*gorm.DB, *queueSQLCapture) {
	t.Helper()
	capture := &queueSQLCapture{}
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

func dbScalarInt(t *testing.T, db *gorm.DB, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.Raw(query, args...).Row().Scan(&n); err != nil {
		t.Fatalf("scan scalar %q: %v", query, err)
	}
	return n
}

func databaseReservedUntil(t *testing.T, db *gorm.DB, table, id string) sql.NullInt64 {
	t.Helper()
	var value sql.NullInt64
	query := "SELECT reserved_until FROM " + table + " WHERE id = ?"
	if err := db.Raw(query, id).Row().Scan(&value); err != nil {
		t.Fatalf("scan reserved_until: %v", err)
	}
	return value
}

func setDatabaseReservedUntil(t *testing.T, db *gorm.DB, table, id string, value any) {
	t.Helper()
	query := "UPDATE " + table + " SET reserved_until = ? WHERE id = ?"
	if err := db.Exec(query, value, id).Error; err != nil {
		t.Fatalf("update reserved_until: %v", err)
	}
}

func setDatabaseAvailableAt(t *testing.T, db *gorm.DB, table, id string, value int64) {
	t.Helper()
	query := "UPDATE " + table + " SET available_at = ? WHERE id = ?"
	if err := db.Exec(query, value, id).Error; err != nil {
		t.Fatalf("update available_at: %v", err)
	}
}

func TestDatabaseReserveReleaseInterleaving(t *testing.T) {
	ctx := context.Background()

	t.Run("released job is reserved with consistent attempts", func(t *testing.T) {
		driver, db := newDatabaseQueueTestDriver(t, "")
		if err := driver.Push(ctx, "default", "id-interleave", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		var hookErr error
		driver.afterReserveSelect = func() {
			driver.afterReserveSelect = nil
			second, err := driver.Reserve(ctx, []string{"default"})
			if err != nil {
				hookErr = fmt.Errorf("interleaved Reserve: %w", err)
				return
			}
			if second == nil {
				hookErr = fmt.Errorf("interleaved Reserve returned nil")
				return
			}
			if second.Attempts() != 1 {
				hookErr = fmt.Errorf("interleaved Attempts = %d, want 1", second.Attempts())
				return
			}
			released, err := second.Release(ctx, 0)
			if err != nil || !released {
				hookErr = fmt.Errorf("interleaved Release = (%v, %v)", released, err)
			}
		}

		reserved, err := driver.Reserve(ctx, []string{"default"})
		if hookErr != nil {
			t.Fatalf("hook: %v", hookErr)
		}
		if err != nil {
			t.Fatalf("Reserve = %v", err)
		}
		if reserved == nil {
			t.Fatal("Reserve returned nil after interleaved Release")
		}
		if reserved.Attempts() != 2 {
			t.Fatalf("Reserved.Attempts() = %d, want 2", reserved.Attempts())
		}
		if n := dbScalarInt(t, db, "SELECT attempts FROM queue_jobs WHERE id = ?", "id-interleave"); n != 2 {
			t.Fatalf("db attempts = %d, want 2", n)
		}
		if deleted, err := reserved.Delete(ctx); err != nil || !deleted {
			t.Fatalf("Delete = (%v, %v)", deleted, err)
		}
	})

	t.Run("released with delay is not claimed before available_at", func(t *testing.T) {
		driver, db := newDatabaseQueueTestDriver(t, "")
		if err := driver.Push(ctx, "default", "id-delay", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		var hookErr error
		driver.afterReserveSelect = func() {
			driver.afterReserveSelect = nil
			second, err := driver.Reserve(ctx, []string{"default"})
			if err != nil {
				hookErr = fmt.Errorf("interleaved Reserve: %w", err)
				return
			}
			if second == nil {
				hookErr = fmt.Errorf("interleaved Reserve returned nil")
				return
			}
			released, err := second.Release(ctx, time.Hour)
			if err != nil || !released {
				hookErr = fmt.Errorf("interleaved Release = (%v, %v)", released, err)
			}
		}

		reserved, err := driver.Reserve(ctx, []string{"default"})
		if hookErr != nil {
			t.Fatalf("hook: %v", hookErr)
		}
		if err != nil {
			t.Fatalf("Reserve = %v", err)
		}
		if reserved != nil {
			t.Fatalf("Reserve claimed job before available_at: %+v", reserved)
		}
		if n := dbScalarInt(t, db, "SELECT attempts FROM queue_jobs WHERE id = ?", "id-delay"); n != 1 {
			t.Fatalf("db attempts = %d, want 1", n)
		}
		var reservedUntil sql.NullInt64
		if err := db.Raw("SELECT reserved_until FROM queue_jobs WHERE id = ?", "id-delay").Row().Scan(&reservedUntil); err != nil {
			t.Fatalf("scan reserved_until: %v", err)
		}
		if reservedUntil.Valid {
			t.Fatalf("reserved_until = %+v, want NULL", reservedUntil)
		}
	})
}

func TestDatabaseDriver(t *testing.T) {
	ctx := context.Background()

	t.Run("built-in driver Open uses named connection and table", func(t *testing.T) {
		mgr := openQueueSQLiteMultiManager(t)
		queueDB, err := mgr.DB("queue")
		if err != nil {
			t.Fatalf("DB(queue): %v", err)
		}
		if err := CreateTable(ctx, database.NewSchema(ctx, queueDB), "custom_jobs"); err != nil {
			t.Fatalf("CreateTable: %v", err)
		}

		cfg := coreBaseConfig("database")
		cfg.DBConnection = "queue"
		cfg.DBTable = "custom_jobs"
		q, err := Open(cfg, Dependencies{DB: mgr}, corePlainJob{})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, ok := q.driver.(*DatabaseDriver); !ok {
			t.Fatalf("driver type = %T, want *DatabaseDriver", q.driver)
		}

		id, err := q.Dispatch(ctx, corePlainJob{Name: "alice"})
		if err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
		if !coreIDPattern.MatchString(id) {
			t.Fatalf("id = %q", id)
		}
		if n := dbScalarInt(t, queueDB, "SELECT COUNT(*) FROM custom_jobs WHERE id = ?", id); n != 1 {
			t.Fatalf("stored rows = %d, want 1", n)
		}
		if sizes, err := q.Sizes(ctx, "default"); err != nil || sizes.Pending != 1 || sizes.Total() != 1 {
			t.Fatalf("Sizes = (%+v, %v), want pending 1", sizes, err)
		}
		if cleared, err := q.Clear(ctx, "default"); err != nil || cleared != 1 {
			t.Fatalf("Clear = (%d, %v), want (1, nil)", cleared, err)
		}

		ids, err := q.Bulk(ctx, corePlainJob{Name: "b1"}, corePlainJob{Name: "b2"})
		if err != nil || len(ids) != 2 {
			t.Fatalf("Bulk = (%v, %v), want 2 ids", ids, err)
		}
		if n := dbScalarInt(t, queueDB, "SELECT COUNT(*) FROM custom_jobs"); n != 2 {
			t.Fatalf("after Bulk rows = %d, want 2", n)
		}
		if cleared, err := q.Clear(ctx, "default"); err != nil || cleared != 2 {
			t.Fatalf("second Clear = (%d, %v), want (2, nil)", cleared, err)
		}

		if _, err := q.Dispatch(ctx, corePlainJob{Name: "worker"}); err != nil {
			t.Fatalf("Dispatch worker: %v", err)
		}
		res, err := q.Worker().Work(ctx)
		if err != nil || !res.Processed || res.Outcome != OutcomeSucceeded {
			t.Fatalf("Work res=%+v err=%v", res, err)
		}
		if n := dbScalarInt(t, queueDB, "SELECT COUNT(*) FROM custom_jobs"); n != 0 {
			t.Fatalf("after Work rows = %d, want 0", n)
		}
	})

	t.Run("built-in driver reports missing manager and unknown connection", func(t *testing.T) {
		cfg := coreBaseConfig("database")
		_, err := Open(cfg, Dependencies{})
		assertErrorContains(t, err, "database manager", "database")

		mgr := openQueueSQLiteManager(t)
		cfg.DBConnection = "missing"
		_, err = Open(cfg, Dependencies{DB: mgr})
		assertErrorContains(t, err, "database connection", "missing")
	})

	t.Run("CreateTable and DropTable generate dialect DDL", func(t *testing.T) {
		type dialectExpect struct {
			dialect    string
			createHead string
			dropStmt   string
			indexStmt  string
			comment    string
		}
		cases := []dialectExpect{
			{
				dialect:    "mysql",
				createHead: "CREATE TABLE `queue_jobs` (",
				dropStmt:   "DROP TABLE `queue_jobs`",
				indexStmt:  "CREATE INDEX `queue_jobs_queue_index`",
				comment:    "COMMENT=",
			},
			{
				dialect:    "postgres",
				createHead: `CREATE TABLE "queue_jobs" (`,
				dropStmt:   `DROP TABLE "queue_jobs"`,
				indexStmt:  `CREATE INDEX "queue_jobs_queue_index"`,
				comment:    `COMMENT ON TABLE "queue_jobs" IS`,
			},
			{
				dialect:    "sqlite",
				createHead: `CREATE TABLE "queue_jobs" (`,
				dropStmt:   `DROP TABLE "queue_jobs"`,
				indexStmt:  `CREATE INDEX "queue_jobs_queue_index"`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.dialect, func(t *testing.T) {
				db, capture := newDryRunQueueDB(t, tc.dialect)
				schema := database.NewSchema(ctx, db)
				if err := CreateTable(ctx, schema, ""); err != nil {
					t.Fatalf("CreateTable: %v", err)
				}
				statements := capture.snapshot()
				if len(statements) == 0 {
					t.Fatal("no statements captured")
				}
				joined := strings.Join(statements, "\n")
				for _, want := range []string{
					tc.createHead,
					"id", "queue", "payload", "attempts", "available_at", "reserved_until", "created_at",
					"PRIMARY KEY",
					tc.indexStmt,
					"queue_jobs_available_at_index",
					"queue_jobs_reserved_until_index",
				} {
					if !strings.Contains(joined, want) {
						t.Fatalf("CREATE DDL missing %q:\n%s", want, joined)
					}
				}
				if tc.comment != "" && !strings.Contains(joined, tc.comment) {
					t.Fatalf("CREATE DDL missing comment %q:\n%s", tc.comment, joined)
				}

				capture.reset()
				if err := DropTable(ctx, schema, ""); err != nil {
					t.Fatalf("DropTable: %v", err)
				}
				dropStatements := capture.snapshot()
				if len(dropStatements) != 1 || dropStatements[0] != tc.dropStmt {
					t.Fatalf("DropTable statements = %#v, want [%q]", dropStatements, tc.dropStmt)
				}

				capture.reset()
				if err := CreateTable(ctx, schema, "jobs_2"); err != nil {
					t.Fatalf("CreateTable custom: %v", err)
				}
				if !strings.Contains(strings.Join(capture.snapshot(), "\n"), "jobs_2") {
					t.Fatalf("custom table DDL missing jobs_2")
				}
			})
		}

		db, _ := newDryRunQueueDB(t, "sqlite")
		schema := database.NewSchema(ctx, db)
		if err := CreateTable(ctx, schema, "bad-name"); err == nil {
			t.Fatal("CreateTable invalid table succeeded")
		}
		if err := DropTable(ctx, schema, "bad-name"); err == nil {
			t.Fatal("DropTable invalid table succeeded")
		}
		if err := CreateTable(ctx, nil, ""); err == nil {
			t.Fatal("CreateTable nil schema succeeded")
		}
		if err := DropTable(ctx, nil, ""); err == nil {
			t.Fatal("DropTable nil schema succeeded")
		}
	})

	t.Run("push reserve renew delete and delay", func(t *testing.T) {
		driver, db := newDatabaseQueueTestDriver(t, "")
		before := time.Now().UnixMilli()
		if err := driver.Push(ctx, "high", "id-1", []byte(`{"n":1}`), 0); err != nil {
			t.Fatalf("Push id-1: %v", err)
		}
		if err := driver.Push(ctx, "high", "id-2", []byte(`{"n":2}`), time.Hour); err != nil {
			t.Fatalf("Push id-2: %v", err)
		}
		after := time.Now().UnixMilli()

		var (
			id, queueName, payload string
			attempts               int64
			availableAt, created   int64
			reservedUntil          sql.NullInt64
		)
		row := db.Raw("SELECT id, queue, payload, attempts, available_at, reserved_until, created_at FROM queue_jobs WHERE id = ?", "id-1").Row()
		if err := row.Scan(&id, &queueName, &payload, &attempts, &availableAt, &reservedUntil, &created); err != nil {
			t.Fatalf("scan id-1: %v", err)
		}
		if id != "id-1" || queueName != "high" || payload != `{"n":1}` || attempts != 0 || reservedUntil.Valid {
			t.Fatalf("id-1 row = id=%q queue=%q payload=%q attempts=%d reserved=%+v", id, queueName, payload, attempts, reservedUntil)
		}
		if availableAt < before || availableAt > after {
			t.Fatalf("available_at = %d, want within [%d, %d]", availableAt, before, after)
		}
		if created < before || created > after {
			t.Fatalf("created_at = %d, want within [%d, %d]", created, before, after)
		}
		var delayedAt int64
		if err := db.Raw("SELECT available_at FROM queue_jobs WHERE id = ?", "id-2").Row().Scan(&delayedAt); err != nil {
			t.Fatalf("scan id-2: %v", err)
		}
		if delayedAt < after+int64(time.Hour/time.Millisecond)-1000 || delayedAt > after+int64(time.Hour/time.Millisecond)+1000 {
			t.Fatalf("delayed available_at = %d, want about %d", delayedAt, after+int64(time.Hour/time.Millisecond))
		}

		reserved, err := driver.Reserve(ctx, []string{"default", "high"})
		if err != nil || reserved == nil {
			t.Fatalf("Reserve = (%v, %v)", reserved, err)
		}
		if reserved.Queue() != "high" || reserved.Attempts() != 1 || string(reserved.Payload()) != `{"n":1}` {
			t.Fatalf("reserved queue=%q attempts=%d payload=%q", reserved.Queue(), reserved.Attempts(), reserved.Payload())
		}
		if got := databaseReservedUntil(t, db, "queue_jobs", "id-1"); !got.Valid || got.Int64 <= time.Now().UnixMilli() {
			t.Fatalf("reserved_until = %+v, want future", got)
		}
		if n := dbScalarInt(t, db, "SELECT attempts FROM queue_jobs WHERE id = ?", "id-1"); n != 1 {
			t.Fatalf("attempts = %d, want 1", n)
		}

		if renewed, err := reserved.Renew(ctx); err != nil || !renewed {
			t.Fatalf("Renew = (%v, %v)", renewed, err)
		}
		setDatabaseReservedUntil(t, db, "queue_jobs", "id-1", 0)
		if renewed, err := reserved.Renew(ctx); err != nil || renewed {
			t.Fatalf("Renew expired = (%v, %v), want false", renewed, err)
		}
		if deleted, err := reserved.Delete(ctx); err != nil || deleted {
			t.Fatalf("Delete expired = (%v, %v), want false", deleted, err)
		}
		if released, err := reserved.Release(ctx, 0); err != nil || released {
			t.Fatalf("Release expired = (%v, %v), want false", released, err)
		}

		// Expired reservation is reclaimed and attempts increments.
		reclaimed, err := driver.Reserve(ctx, []string{"high"})
		if err != nil || reclaimed == nil || reclaimed.Attempts() != 2 || string(reclaimed.Payload()) != `{"n":1}` {
			t.Fatalf("reclaimed = (%v, %v)", reclaimed, err)
		}
		if deleted, err := reclaimed.Delete(ctx); err != nil || !deleted {
			t.Fatalf("reclaimed Delete = (%v, %v)", deleted, err)
		}

		// Delayed job is only visible once available_at is due.
		if none, err := driver.Reserve(ctx, []string{"high"}); err != nil || none != nil {
			t.Fatalf("Reserve before due = (%v, %v), want nil", none, err)
		}
		setDatabaseAvailableAt(t, db, "queue_jobs", "id-2", 0)
		due, err := driver.Reserve(ctx, []string{"high"})
		if err != nil || due == nil || string(due.Payload()) != `{"n":2}` {
			t.Fatalf("Reserve due = (%v, %v)", due, err)
		}
		if deleted, err := due.Delete(ctx); err != nil || !deleted {
			t.Fatalf("due Delete = (%v, %v)", deleted, err)
		}

		// Release keeps attempts and schedules available_at by delay.
		if err := driver.Push(ctx, "high", "id-rel", []byte("rel"), 0); err != nil {
			t.Fatalf("Push id-rel: %v", err)
		}
		first, err := driver.Reserve(ctx, []string{"high"})
		if err != nil || first == nil || first.Attempts() != 1 {
			t.Fatalf("first reserve = (%v, %v)", first, err)
		}
		if released, err := first.Release(ctx, 2*time.Second); err != nil || !released {
			t.Fatalf("Release delayed = (%v, %v)", released, err)
		}
		if got := databaseReservedUntil(t, db, "queue_jobs", "id-rel"); got.Valid {
			t.Fatalf("reserved_until after release = %+v, want NULL", got)
		}
		var releasedAvailable int64
		if err := db.Raw("SELECT available_at FROM queue_jobs WHERE id = ?", "id-rel").Row().Scan(&releasedAvailable); err != nil {
			t.Fatalf("scan released available_at: %v", err)
		}
		if releasedAvailable <= time.Now().UnixMilli() {
			t.Fatalf("released available_at = %d, want future", releasedAvailable)
		}
		if n := dbScalarInt(t, db, "SELECT attempts FROM queue_jobs WHERE id = ?", "id-rel"); n != 1 {
			t.Fatalf("attempts after release = %d, want 1", n)
		}
		setDatabaseAvailableAt(t, db, "queue_jobs", "id-rel", 0)
		second, err := driver.Reserve(ctx, []string{"high"})
		if err != nil || second == nil || second.Attempts() != 2 {
			t.Fatalf("second reserve = (%v, %v)", second, err)
		}
		if deleted, err := second.Delete(ctx); err != nil || !deleted {
			t.Fatalf("second Delete = (%v, %v)", deleted, err)
		}
	})

	t.Run("concurrent reserve leases once", func(t *testing.T) {
		driver, db := newDatabaseQueueTestDriver(t, "")
		if err := driver.Push(ctx, "default", "id-once", []byte("payload"), 0); err != nil {
			t.Fatalf("Push: %v", err)
		}
		const workers = 8
		results := make(chan Reserved, workers)
		errs := make(chan error, workers)
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				reserved, err := driver.Reserve(ctx, []string{"default"})
				if err != nil {
					errs <- err
					return
				}
				results <- reserved
			}()
		}
		wg.Wait()
		close(results)
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent Reserve: %v", err)
		}
		var winners []Reserved
		for reserved := range results {
			if reserved != nil {
				winners = append(winners, reserved)
			}
		}
		if len(winners) != 1 {
			t.Fatalf("reserve winners = %d, want 1", len(winners))
		}
		if winners[0].Attempts() != 1 || string(winners[0].Payload()) != "payload" {
			t.Fatalf("winner attempts=%d payload=%q", winners[0].Attempts(), winners[0].Payload())
		}
		if deleted, err := winners[0].Delete(ctx); err != nil || !deleted {
			t.Fatalf("winner Delete = (%v, %v)", deleted, err)
		}
		if n := dbScalarInt(t, db, "SELECT COUNT(*) FROM queue_jobs"); n != 0 {
			t.Fatalf("rows after delete = %d, want 0", n)
		}
	})

	t.Run("bulk pusher batches in transactions", func(t *testing.T) {
		driver, db := newDatabaseQueueTestDriver(t, "")
		items := make([]PushItem, 1201)
		for i := range items {
			items[i] = PushItem{ID: fmt.Sprintf("bulk-%04d", i), Payload: []byte("p")}
			if i%2 == 1 {
				items[i].Delay = time.Hour
			}
		}
		if err := driver.PushBulk(ctx, "bulk", items); err != nil {
			t.Fatalf("PushBulk: %v", err)
		}
		if n := dbScalarInt(t, db, "SELECT COUNT(*) FROM queue_jobs WHERE queue = ?", "bulk"); n != 1201 {
			t.Fatalf("rows = %d, want 1201", n)
		}
		if n := dbScalarInt(t, db, "SELECT COUNT(*) FROM queue_jobs WHERE queue = ? AND available_at > ?", "bulk", time.Now().UnixMilli()); n != 600 {
			t.Fatalf("delayed rows = %d, want 600", n)
		}

		// A failure in the second batch rolls back that batch; the first batch stays.
		brokenDriver, brokenDB := newDatabaseQueueTestDriver(t, "")
		broken := make([]PushItem, 600)
		for i := range broken {
			broken[i] = PushItem{ID: fmt.Sprintf("item-%04d", i), Payload: []byte("p")}
		}
		broken[550].ID = broken[10].ID
		if err := brokenDriver.PushBulk(ctx, "bulk", broken); err == nil {
			t.Fatal("PushBulk with duplicate ID succeeded")
		}
		if n := dbScalarInt(t, brokenDB, "SELECT COUNT(*) FROM queue_jobs"); n != 500 {
			t.Fatalf("rows after failed second batch = %d, want 500", n)
		}
		if n := dbScalarInt(t, brokenDB, "SELECT COUNT(*) FROM queue_jobs WHERE id = ?", "item-0500"); n != 0 {
			t.Fatalf("rolled-back batch row item-0500 present")
		}
		if n := dbScalarInt(t, brokenDB, "SELECT COUNT(*) FROM queue_jobs WHERE id = ?", "item-0010"); n != 1 {
			t.Fatalf("first batch row item-0010 missing")
		}
	})

	t.Run("clear and sizes count queue state", func(t *testing.T) {
		driver, db := newDatabaseQueueTestDriver(t, "")
		if err := driver.Push(ctx, "q1", "j0", []byte("0"), 0); err != nil {
			t.Fatalf("Push j0: %v", err)
		}
		if err := driver.Push(ctx, "q1", "j2", []byte("2"), time.Hour); err != nil {
			t.Fatalf("Push j2: %v", err)
		}
		if err := driver.Push(ctx, "q1", "j3", []byte("3"), 0); err != nil {
			t.Fatalf("Push j3: %v", err)
		}
		if err := driver.Push(ctx, "q2", "other", []byte("o"), 0); err != nil {
			t.Fatalf("Push other: %v", err)
		}
		first, err := driver.Reserve(ctx, []string{"q1"})
		if err != nil || first == nil || string(first.Payload()) != "0" {
			t.Fatalf("Reserve j0 = (%v, %v)", first, err)
		}

		sizes, err := driver.Sizes(ctx, "q1")
		if err != nil || sizes != (Sizes{Pending: 1, Delayed: 1, Reserved: 1}) || sizes.Total() != 3 {
			t.Fatalf("Sizes = (%+v, %v), want pending1 delayed1 reserved1", sizes, err)
		}
		setDatabaseAvailableAt(t, db, "queue_jobs", "j2", 0)
		sizes, err = driver.Sizes(ctx, "q1")
		if err != nil || sizes != (Sizes{Pending: 2, Delayed: 0, Reserved: 1}) {
			t.Fatalf("Sizes due delayed = (%+v, %v)", sizes, err)
		}
		setDatabaseReservedUntil(t, db, "queue_jobs", "j0", 0)
		sizes, err = driver.Sizes(ctx, "q1")
		if err != nil || sizes != (Sizes{Pending: 3, Delayed: 0, Reserved: 0}) {
			t.Fatalf("Sizes expired reserved = (%+v, %v)", sizes, err)
		}

		cleared, err := driver.Clear(ctx, "q1")
		if err != nil || cleared != 3 {
			t.Fatalf("Clear = (%d, %v), want (3, nil)", cleared, err)
		}
		if n := dbScalarInt(t, db, "SELECT COUNT(*) FROM queue_jobs WHERE queue = ?", "q1"); n != 0 {
			t.Fatalf("q1 rows after Clear = %d, want 0", n)
		}
		if cleared, err := driver.Clear(ctx, "q1"); err != nil || cleared != 0 {
			t.Fatalf("second Clear = (%d, %v), want (0, nil)", cleared, err)
		}
		if n := dbScalarInt(t, db, "SELECT COUNT(*) FROM queue_jobs WHERE queue = ?", "q2"); n != 1 {
			t.Fatalf("Clear affected q2 rows = %d, want 1", n)
		}
	})

	t.Run("nil db and invalid table return errors", func(t *testing.T) {
		nilDriver := NewDatabaseDriver(nil, "")
		if err := nilDriver.Push(ctx, "q", "id", []byte("p"), 0); err == nil {
			t.Fatal("Push with nil db succeeded")
		}
		if err := nilDriver.PushBulk(ctx, "q", []PushItem{{ID: "id", Payload: []byte("p")}}); err == nil {
			t.Fatal("PushBulk with nil db succeeded")
		}
		if _, err := nilDriver.Reserve(ctx, []string{"q"}); err == nil {
			t.Fatal("Reserve with nil db succeeded")
		}
		if _, err := nilDriver.Clear(ctx, "q"); err == nil {
			t.Fatal("Clear with nil db succeeded")
		}
		if _, err := nilDriver.Sizes(ctx, "q"); err == nil {
			t.Fatal("Sizes with nil db succeeded")
		}

		db, _ := newDryRunQueueDB(t, "sqlite")
		badDriver := NewDatabaseDriver(db, "bad-name")
		if err := badDriver.Push(ctx, "q", "id", []byte("p"), 0); err == nil {
			t.Fatal("Push with invalid table succeeded")
		}
		if _, err := badDriver.Reserve(ctx, []string{"q"}); err == nil {
			t.Fatal("Reserve with invalid table succeeded")
		}
		if _, err := badDriver.Clear(ctx, "q"); err == nil {
			t.Fatal("Clear with invalid table succeeded")
		}
		if _, err := badDriver.Sizes(ctx, "q"); err == nil {
			t.Fatal("Sizes with invalid table succeeded")
		}
	})
}
