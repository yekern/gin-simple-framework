package cache

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	mysqldriver "gorm.io/driver/mysql"
	postgresdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/yekern/gin-simple-framework/database"
)

type cacheSQLCapture struct {
	mu         sync.Mutex
	statements []string
}

func (c *cacheSQLCapture) LogMode(gormlogger.LogLevel) gormlogger.Interface { return c }
func (c *cacheSQLCapture) Info(context.Context, string, ...any)             {}
func (c *cacheSQLCapture) Warn(context.Context, string, ...any)             {}
func (c *cacheSQLCapture) Error(context.Context, string, ...any)            {}

func (c *cacheSQLCapture) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	text, _ := fc()
	if strings.TrimSpace(text) == "" {
		return
	}
	c.mu.Lock()
	c.statements = append(c.statements, text)
	c.mu.Unlock()
}

func (c *cacheSQLCapture) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.statements...)
}

func (c *cacheSQLCapture) reset() {
	c.mu.Lock()
	c.statements = nil
	c.mu.Unlock()
}

func openCacheTestManager(t *testing.T) *database.Manager {
	t.Helper()
	cfg := database.Config{
		Default:  "default",
		Timezone: "Asia/Shanghai",
		Connections: map[string]database.ConnectionConfig{
			"default": {Driver: "sqlite", Database: filepath.Join(t.TempDir(), "cache.db"), MaxOpenConns: 1, MaxIdleConns: 1},
			"cache":   {Driver: "sqlite", Database: filepath.Join(t.TempDir(), "cache-conn.db"), MaxOpenConns: 1, MaxIdleConns: 1},
		},
	}
	mgr, err := database.Open(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr
}

func openTestDatabaseStore(t *testing.T) (*DatabaseStore, *gorm.DB) {
	t.Helper()
	mgr := openCacheTestManager(t)
	db, err := mgr.DB("default")
	if err != nil {
		t.Fatalf("DB(default): %v", err)
	}
	if err := CreateTable(t.Context(), database.NewSchema(t.Context(), db), ""); err != nil {
		t.Fatalf("CreateTable: %v", err)
	}
	return NewDatabase(db, ""), db
}

func newDryRunCacheDB(t *testing.T, dialect string) (*gorm.DB, *cacheSQLCapture) {
	t.Helper()
	capture := &cacheSQLCapture{}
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

type namedDialector struct {
	gorm.Dialector
	name string
}

func (d namedDialector) Name() string { return d.name }

var _ gorm.Dialector = namedDialector{}

func cacheRowCount(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM " + table).Row().Scan(&n); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return n
}

func TestDatabaseIncrementNonUniqueError(t *testing.T) {
	store, db := openTestDatabaseStore(t)
	if err := db.Exec(`CREATE TRIGGER fail_cache_insert BEFORE INSERT ON cache_entries
BEGIN
	SELECT RAISE(ABORT, 'forced insert failure');
END`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	const timeout = time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	start := time.Now()
	_, err := store.Increment(ctx, "app:forced-failure", 1, 0)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("Increment succeeded despite insert trigger")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Increment returned DeadlineExceeded instead of insert error: %v", err)
	}
	if !strings.Contains(err.Error(), "forced insert failure") {
		t.Fatalf("Increment error = %v, want forced insert failure", err)
	}
	if elapsed >= timeout {
		t.Fatalf("Increment took %v, want prompt failure", elapsed)
	}
}

func TestDatabase(t *testing.T) {
	ctx := context.Background()

	t.Run("Open validates manager connection and table", func(t *testing.T) {
		mgr := openCacheTestManager(t)
		env := cacheTestEnv(t, map[string]string{
			"CACHE_DRIVER":        "database",
			"CACHE_DB_CONNECTION": "cache",
			"CACHE_DB_TABLE":      "custom_cache",
			"CACHE_PREFIX":        "app",
		})
		cfg := ConfigFromEnv(env)
		if cfg.DBConnection != "cache" || cfg.DBTable != "custom_cache" {
			t.Fatalf("database config = %+v", cfg)
		}

		if _, err := Open(cfg, Dependencies{Env: env}); err == nil {
			t.Fatal("Open without database manager succeeded")
		} else {
			assertErrorContains(t, err, "database manager")
		}

		cfg.DBConnection = "missing"
		if _, err := Open(cfg, Dependencies{Env: env, DB: mgr}); err == nil {
			t.Fatal("Open with unknown connection succeeded")
		} else {
			assertErrorContains(t, err, "missing", "unknown connection")
		}

		cfg.DBConnection = "cache"
		db, err := mgr.DB("cache")
		if err != nil {
			t.Fatalf("DB(cache): %v", err)
		}
		if err := CreateTable(ctx, database.NewSchema(ctx, db), "custom_cache"); err != nil {
			t.Fatalf("CreateTable: %v", err)
		}
		c, err := Open(cfg, Dependencies{Env: env, DB: mgr, Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatalf("Open database driver: %v", err)
		}
		if _, ok := c.store.(*DatabaseStore); !ok {
			t.Fatalf("store type = %T, want *DatabaseStore", c.store)
		}
		if err := Put(ctx, c, "k", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if got, ok, err := Get[string](ctx, c, "k"); err != nil || !ok || got != "v" {
			t.Fatalf("Get = %q, %v, %v", got, ok, err)
		}
		if n := cacheRowCount(t, db, "custom_cache"); n != 1 {
			t.Fatalf("custom_cache rows = %d, want 1", n)
		}

		cfg.DBTable = "bad-table"
		if _, err := Open(cfg, Dependencies{Env: env, DB: mgr}); err == nil {
			t.Fatal("Open with invalid table succeeded")
		} else {
			assertErrorContains(t, err, "invalid table name")
		}
	})

	t.Run("CRUD through Cache", func(t *testing.T) {
		store, db := openTestDatabaseStore(t)
		c := New(store, "app", slog.New(slog.DiscardHandler))

		want := cacheTestProfile{Name: "tom", Age: 18}
		if err := Put(ctx, c, "user:1", want, time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if got, ok, err := Get[cacheTestProfile](ctx, c, "user:1"); err != nil || !ok || got != want {
			t.Fatalf("Get = %+v, %v, %v", got, ok, err)
		}
		if ok, err := c.Has(ctx, "user:1"); err != nil || !ok {
			t.Fatalf("Has = %v, %v", ok, err)
		}
		if err := c.Forget(ctx, "user:1"); err != nil {
			t.Fatalf("Forget = %v", err)
		}
		if got, ok, err := Pull[cacheTestProfile](ctx, c, "user:1"); err != nil || ok || got != (cacheTestProfile{}) {
			t.Fatalf("Pull after Forget = %+v, %v, %v", got, ok, err)
		}
		if err := Put(ctx, c, "user:2", want, 0); err != nil {
			t.Fatalf("Put user:2 = %v", err)
		}
		if got, ok, err := Pull[cacheTestProfile](ctx, c, "user:2"); err != nil || !ok || got != want {
			t.Fatalf("Pull = %+v, %v, %v", got, ok, err)
		}
		if n := cacheRowCount(t, db, "cache_entries"); n != 0 {
			t.Fatalf("rows after Forget/Pull = %d, want 0", n)
		}

		if err := Put(ctx, c, "a", 1, 0); err != nil {
			t.Fatalf("Put a = %v", err)
		}
		if err := Put(ctx, c, "b", 2, 0); err != nil {
			t.Fatalf("Put b = %v", err)
		}
		if err := c.ClearPrefix(ctx); err != nil {
			t.Fatalf("ClearPrefix = %v", err)
		}
		if n := cacheRowCount(t, db, "cache_entries"); n != 0 {
			t.Fatalf("rows after ClearPrefix = %d, want 0", n)
		}
	})

	t.Run("TTL lazy expiration and sub-millisecond ttl", func(t *testing.T) {
		store, db := openTestDatabaseStore(t)
		base := time.Now()
		store.now = func() time.Time { return base }

		if err := store.Put(ctx, "app:k", []byte("v"), 50*time.Millisecond); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if got, ok, err := store.Get(ctx, "app:k"); err != nil || !ok || string(got) != "v" {
			t.Fatalf("Get at base = %q, %v, %v", got, ok, err)
		}
		base = base.Add(50 * time.Millisecond)
		if _, ok, err := store.Get(ctx, "app:k"); err != nil || ok {
			t.Fatalf("Get expired = %v, %v", ok, err)
		}
		if n := cacheRowCount(t, db, "cache_entries"); n != 0 {
			t.Fatalf("expired row not deleted, rows = %d", n)
		}

		base = time.Now()
		if err := store.Put(ctx, "app:sub", []byte("v"), 500*time.Microsecond); err != nil {
			t.Fatalf("Put sub-ms = %v", err)
		}
		if got, ok, err := store.Get(ctx, "app:sub"); err != nil || !ok || string(got) != "v" {
			t.Fatalf("Get sub-ms at base = %q, %v, %v", got, ok, err)
		}
		base = base.Add(time.Millisecond)
		if _, ok, err := store.Get(ctx, "app:sub"); err != nil || ok {
			t.Fatalf("Get sub-ms expired = %v, %v", ok, err)
		}

		base = time.Now()
		if err := store.Put(ctx, "app:forever", []byte("v"), 0); err != nil {
			t.Fatalf("Put forever = %v", err)
		}
		var expires sql.NullInt64
		hash, err := cacheKeyHash("app:forever")
		if err != nil {
			t.Fatalf("cacheKeyHash: %v", err)
		}
		if err := db.Raw("SELECT expires_at FROM cache_entries WHERE key_hash = ?", hash).Row().Scan(&expires); err != nil {
			t.Fatalf("scan expires_at: %v", err)
		}
		if expires.Valid {
			t.Fatalf("forever expires_at = %v, want NULL", expires)
		}
		base = base.Add(24 * time.Hour)
		if _, ok, err := store.Get(ctx, "app:forever"); err != nil || !ok {
			t.Fatalf("forever Get = %v, %v", ok, err)
		}

		base = time.Now()
		if err := store.Put(ctx, "app:huge", []byte("v"), time.Duration(math.MaxInt64)); err != nil {
			t.Fatalf("Put huge ttl = %v", err)
		}
		hash, err = cacheKeyHash("app:huge")
		if err != nil {
			t.Fatalf("cacheKeyHash huge: %v", err)
		}
		var hugeExpires sql.NullInt64
		if err := db.Raw("SELECT expires_at FROM cache_entries WHERE key_hash = ?", hash).Row().Scan(&hugeExpires); err != nil {
			t.Fatalf("scan huge expires_at: %v", err)
		}
		if !hugeExpires.Valid || hugeExpires.Int64 <= base.AddDate(100, 0, 0).UnixMilli() {
			t.Fatalf("huge ttl expires_at = %+v, want far future (> 100 years from base %d)", hugeExpires, base.UnixMilli())
		}
	})

	t.Run("key and payload limits", func(t *testing.T) {
		store, db := openTestDatabaseStore(t)

		key255 := strings.Repeat("中", 255)
		if err := store.Put(ctx, key255, []byte("v"), 0); err != nil {
			t.Fatalf("Put 255-rune key = %v", err)
		}
		if got, ok, err := store.Get(ctx, key255); err != nil || !ok || string(got) != "v" {
			t.Fatalf("Get 255-rune key = %q, %v, %v", got, ok, err)
		}
		key256 := strings.Repeat("中", 256)
		if err := store.Put(ctx, key256, []byte("v"), 0); err == nil {
			t.Fatal("Put 256-rune key succeeded")
		} else {
			assertErrorContains(t, err, "exceeds 255")
		}
		if _, _, err := store.Get(ctx, key256); err == nil {
			t.Fatal("Get 256-rune key succeeded")
		}

		maxValue := make([]byte, databasePayloadMaxBytes)
		maxValue[0] = 'x'
		if err := store.Put(ctx, "app:max", maxValue, 0); err != nil {
			t.Fatalf("Put max payload = %v", err)
		}
		tooLarge := make([]byte, databasePayloadMaxBytes+1)
		if err := store.Put(ctx, "app:too-large", tooLarge, 0); !errors.Is(err, ErrValueTooLarge) {
			t.Fatalf("Put oversized payload error = %v, want ErrValueTooLarge", err)
		}
		if n := cacheRowCount(t, db, "cache_entries"); n != 2 {
			t.Fatalf("rows = %d, want 2", n)
		}
	})

	t.Run("invalid store configuration", func(t *testing.T) {
		nilStore := NewDatabase(nil, "")
		if _, _, err := nilStore.Get(ctx, "k"); err == nil {
			t.Fatal("Get with nil db succeeded")
		}
		if err := nilStore.Put(ctx, "k", []byte("v"), 0); err == nil {
			t.Fatal("Put with nil db succeeded")
		}
		if err := nilStore.Delete(ctx, "k"); err == nil {
			t.Fatal("Delete with nil db succeeded")
		}
		if _, _, err := nilStore.Pull(ctx, "k"); err == nil {
			t.Fatal("Pull with nil db succeeded")
		}
		if _, err := nilStore.Increment(ctx, "k", 1, 0); err == nil {
			t.Fatal("Increment with nil db succeeded")
		}
		if err := nilStore.ClearPrefix(ctx, "app:"); err == nil {
			t.Fatal("ClearPrefix with nil db succeeded")
		}

		db, _ := newDryRunCacheDB(t, "sqlite")
		badTable := NewDatabase(db, "bad-name")
		if _, _, err := badTable.Get(ctx, "k"); err == nil {
			t.Fatal("Get with invalid table succeeded")
		}
		if err := badTable.Put(ctx, "k", []byte("v"), 0); err == nil {
			t.Fatal("Put with invalid table succeeded")
		}
		if _, err := badTable.Increment(ctx, "k", 1, 0); err == nil {
			t.Fatal("Increment with invalid table succeeded")
		}
		if err := badTable.ClearPrefix(ctx, "app:"); err == nil {
			t.Fatal("ClearPrefix with invalid table succeeded")
		}

		oracleDB, err := gorm.Open(namedDialector{
			Dialector: sqlitedriver.Open(":memory:"),
			name:      "oracle",
		}, &gorm.Config{DryRun: true, DisableAutomaticPing: true})
		if err != nil {
			t.Fatalf("gorm.Open named dialector: %v", err)
		}
		unsupported := NewDatabase(oracleDB, "")
		if _, _, err := unsupported.Get(ctx, "k"); err == nil {
			t.Fatal("Get with unsupported dialect succeeded")
		} else {
			assertErrorContains(t, err, "unsupported database dialect", "oracle")
		}
		if err := unsupported.Put(ctx, "k", []byte("v"), 0); err == nil {
			t.Fatal("Put with unsupported dialect succeeded")
		}
	})

	t.Run("ClearPrefix escapes and is case sensitive", func(t *testing.T) {
		store, db := openTestDatabaseStore(t)
		keys := []string{
			"app:Foo:1", "app:foo:2",
			"app:100%_x", "app:100Ax",
			"app:bang!x", "app:bang!x2", "app:bangX",
			"other:Foo:1",
		}
		for _, key := range keys {
			if err := store.Put(ctx, key, []byte("v"), 0); err != nil {
				t.Fatalf("Put %q = %v", key, err)
			}
		}

		if err := store.ClearPrefix(ctx, "app:Foo:"); err != nil {
			t.Fatalf("ClearPrefix Foo = %v", err)
		}
		assertStoreHas := func(key string, want bool) {
			t.Helper()
			_, ok, err := store.Get(ctx, key)
			if err != nil {
				t.Fatalf("Get %q: %v", key, err)
			}
			if ok != want {
				t.Fatalf("key %q present = %v, want %v", key, ok, want)
			}
		}
		assertStoreHas("app:Foo:1", false)
		assertStoreHas("app:foo:2", true)
		assertStoreHas("other:Foo:1", true)

		if err := store.ClearPrefix(ctx, "app:100%_"); err != nil {
			t.Fatalf("ClearPrefix escaped = %v", err)
		}
		assertStoreHas("app:100%_x", false)
		assertStoreHas("app:100Ax", true)

		if err := store.ClearPrefix(ctx, "app:bang!"); err != nil {
			t.Fatalf("ClearPrefix bang = %v", err)
		}
		assertStoreHas("app:bang!x", false)
		assertStoreHas("app:bang!x2", false)
		assertStoreHas("app:bangX", true)
		assertStoreHas("other:Foo:1", true)

		before := cacheRowCount(t, db, "cache_entries")
		if err := store.ClearPrefix(ctx, ""); !errors.Is(err, ErrEmptyPrefix) {
			t.Fatalf("ClearPrefix empty error = %v, want ErrEmptyPrefix", err)
		}
		if after := cacheRowCount(t, db, "cache_entries"); after != before {
			t.Fatalf("rows after empty ClearPrefix = %d, want %d", after, before)
		}
	})

	t.Run("Pull concurrent only one succeeds", func(t *testing.T) {
		store, db := openTestDatabaseStore(t)
		if err := store.Put(ctx, "app:once", []byte("v"), 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		const workers = 8
		type result struct {
			value []byte
			ok    bool
			err   error
		}
		results := make(chan result, workers)
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				value, ok, err := store.Pull(ctx, "app:once")
				results <- result{value: value, ok: ok, err: err}
			}()
		}
		wg.Wait()
		close(results)
		winners := 0
		for res := range results {
			if res.err != nil {
				t.Fatalf("concurrent Pull error: %v", res.err)
			}
			if res.ok {
				winners++
				if string(res.value) != "v" {
					t.Fatalf("winner value = %q", res.value)
				}
			}
		}
		if winners != 1 {
			t.Fatalf("Pull winners = %d, want 1", winners)
		}
		if n := cacheRowCount(t, db, "cache_entries"); n != 0 {
			t.Fatalf("rows = %d, want 0", n)
		}
	})

	t.Run("Pull retries on version change", func(t *testing.T) {
		store, _ := openTestDatabaseStore(t)
		if err := store.Put(ctx, "app:race", []byte("old"), 0); err != nil {
			t.Fatalf("Put old = %v", err)
		}
		var replaced atomic.Bool
		store.afterSelect = func() {
			if replaced.CompareAndSwap(false, true) {
				if err := store.Put(ctx, "app:race", []byte("new"), 0); err != nil {
					t.Errorf("hook Put = %v", err)
				}
			}
		}
		value, ok, err := store.Pull(ctx, "app:race")
		if err != nil || !ok || string(value) != "new" {
			t.Fatalf("Pull = %q, %v, %v; want new payload (no false miss)", value, ok, err)
		}
		if n := cacheRowCount(t, store.db, "cache_entries"); n != 0 {
			t.Fatalf("rows = %d, want 0", n)
		}
	})

	t.Run("Increment rules", func(t *testing.T) {
		store, db := openTestDatabaseStore(t)
		base := time.Now()
		store.now = func() time.Time { return base }

		n, err := store.Increment(ctx, "app:hits", 5, 50*time.Millisecond)
		if err != nil || n != 5 {
			t.Fatalf("Increment new = (%d, %v), want 5", n, err)
		}
		hash, err := cacheKeyHash("app:hits")
		if err != nil {
			t.Fatalf("cacheKeyHash: %v", err)
		}
		var firstExpires sql.NullInt64
		if err := db.Raw("SELECT expires_at FROM cache_entries WHERE key_hash = ?", hash).Row().Scan(&firstExpires); err != nil {
			t.Fatalf("scan expires_at: %v", err)
		}
		if !firstExpires.Valid || firstExpires.Int64 != base.UnixMilli()+50 {
			t.Fatalf("new expires_at = %+v, want %d", firstExpires, base.UnixMilli()+50)
		}

		base = base.Add(20 * time.Millisecond)
		if n, err := store.Increment(ctx, "app:hits", 2, time.Second); err != nil || n != 7 {
			t.Fatalf("Increment existing = (%d, %v), want 7", n, err)
		}
		var secondExpires sql.NullInt64
		if err := db.Raw("SELECT expires_at FROM cache_entries WHERE key_hash = ?", hash).Row().Scan(&secondExpires); err != nil {
			t.Fatalf("scan expires_at: %v", err)
		}
		if secondExpires != firstExpires {
			t.Fatalf("existing expires_at changed: %+v -> %+v", firstExpires, secondExpires)
		}

		base = base.Add(50 * time.Millisecond)
		if n, err := store.Increment(ctx, "app:hits", 3, 0); err != nil || n != 3 {
			t.Fatalf("Increment expired reset = (%d, %v), want 3", n, err)
		}
		var resetExpires sql.NullInt64
		if err := db.Raw("SELECT expires_at FROM cache_entries WHERE key_hash = ?", hash).Row().Scan(&resetExpires); err != nil {
			t.Fatalf("scan reset expires_at: %v", err)
		}
		if resetExpires.Valid {
			t.Fatalf("reset with ttl=0 expires_at = %+v, want NULL", resetExpires)
		}

		if n, err := store.Increment(ctx, "app:neg", -5, 0); err != nil || n != -5 {
			t.Fatalf("Increment negative = (%d, %v), want -5", n, err)
		}
		if n, err := store.Increment(ctx, "app:neg", 2, 0); err != nil || n != -3 {
			t.Fatalf("Increment negative add = (%d, %v), want -3", n, err)
		}

		if err := store.Put(ctx, "app:bad", []byte("abc"), 0); err != nil {
			t.Fatalf("Put bad = %v", err)
		}
		if _, err := store.Increment(ctx, "app:bad", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("Increment bad error = %v, want ErrInvalidCounter", err)
		}
		if err := store.Put(ctx, "app:max", []byte(strconv.FormatInt(math.MaxInt64, 10)), 0); err != nil {
			t.Fatalf("Put max = %v", err)
		}
		if _, err := store.Increment(ctx, "app:max", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("Increment overflow error = %v, want ErrInvalidCounter", err)
		}
		if err := store.Put(ctx, "app:min", []byte(strconv.FormatInt(math.MinInt64, 10)), 0); err != nil {
			t.Fatalf("Put min = %v", err)
		}
		if _, err := store.Increment(ctx, "app:min", -1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("Increment underflow error = %v, want ErrInvalidCounter", err)
		}
	})

	t.Run("Increment concurrent", func(t *testing.T) {
		store, _ := openTestDatabaseStore(t)
		const workers = 12
		const perWorker = 10
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range perWorker {
					if _, err := store.Increment(ctx, "app:concurrent", 1, 0); err != nil {
						errs <- err
						return
					}
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent Increment: %v", err)
		}
		value, ok, err := store.Get(ctx, "app:concurrent")
		if err != nil || !ok || string(value) != strconv.Itoa(workers*perWorker) {
			t.Fatalf("final counter = %q, %v, %v; want %d", value, ok, err, workers*perWorker)
		}
	})

	t.Run("dialect DDL and SQL", func(t *testing.T) {
		type dialectCase struct {
			dialect    string
			createHead string
			dropStmt   string
			indexStmt  string
			comment    string
			upsert     string
		}
		cases := []dialectCase{
			{
				dialect:    "mysql",
				createHead: "CREATE TABLE `cache_entries` (",
				dropStmt:   "DROP TABLE `cache_entries`",
				indexStmt:  "CREATE INDEX `cache_entries_cache_key_index`",
				comment:    "COMMENT='缓存条目表'",
				upsert:     "ON DUPLICATE KEY UPDATE",
			},
			{
				dialect:    "postgres",
				createHead: `CREATE TABLE "cache_entries" (`,
				dropStmt:   `DROP TABLE "cache_entries"`,
				indexStmt:  `CREATE INDEX "cache_entries_cache_key_index"`,
				comment:    `COMMENT ON TABLE "cache_entries" IS`,
				upsert:     `ON CONFLICT ("key_hash") DO UPDATE SET`,
			},
			{
				dialect:    "sqlite",
				createHead: `CREATE TABLE "cache_entries" (`,
				dropStmt:   `DROP TABLE "cache_entries"`,
				indexStmt:  `CREATE INDEX "cache_entries_cache_key_index"`,
				upsert:     `ON CONFLICT ("key_hash") DO UPDATE SET`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.dialect, func(t *testing.T) {
				db, capture := newDryRunCacheDB(t, tc.dialect)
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
					"key_hash", "cache_key", "payload", "expires_at", "token",
					"PRIMARY KEY",
					tc.indexStmt,
					"cache_entries_expires_at_index",
				} {
					if !strings.Contains(joined, want) {
						t.Fatalf("CREATE DDL missing %q:\n%s", want, joined)
					}
				}
				if tc.dialect != "sqlite" {
					for _, want := range []string{tc.comment, "COMMENT '" + "完整 key 的 SHA-256 小写十六进制" + "'"} {
						if tc.dialect == "postgres" && strings.HasPrefix(want, "COMMENT '") {
							want = `COMMENT ON COLUMN "cache_entries"."key_hash" IS '完整 key 的 SHA-256 小写十六进制'`
						}
						if !strings.Contains(joined, want) {
							t.Fatalf("CREATE DDL missing %q:\n%s", want, joined)
						}
					}
					if !strings.Contains(joined, "缓存条目表") {
						t.Fatalf("CREATE DDL missing table comment:\n%s", joined)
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

				store := NewDatabase(db, "")
				sqlDialect := database.Dialect(tc.dialect)
				putSQL := store.putSQL(sqlDialect)
				if !strings.Contains(putSQL, tc.upsert) {
					t.Fatalf("putSQL(%s) missing %q: %s", tc.dialect, tc.upsert, putSQL)
				}
				if tc.dialect == "postgres" && (!strings.Contains(putSQL, "$1") || !strings.Contains(putSQL, "$5")) {
					t.Fatalf("postgres putSQL placeholders: %s", putSQL)
				}
				clearSQL := store.clearPrefixSelectSQL(sqlDialect)
				likeWant := "LIKE ? ESCAPE '!'"
				if tc.dialect == "postgres" {
					likeWant = "LIKE $1 ESCAPE '!'"
				}
				for _, want := range []string{likeWant, "key_hash", "cache_key"} {
					if !strings.Contains(clearSQL, want) {
						t.Fatalf("clearPrefixSelectSQL(%s) missing %q: %s", tc.dialect, want, clearSQL)
					}
				}
				insertSQL, replaceSQL, updateSQL, _ := store.incrementSQLs(sqlDialect)
				for _, statement := range []string{insertSQL, replaceSQL, updateSQL} {
					if !strings.Contains(statement, "key_hash") {
						t.Fatalf("increment SQL missing key_hash: %s", statement)
					}
				}
				tokenCondition := "AND `token` = ?"
				if tc.dialect != "mysql" {
					tokenCondition = `AND "token" = `
				}
				if !strings.Contains(updateSQL, tokenCondition) {
					t.Fatalf("increment update SQL missing token condition: %s", updateSQL)
				}
				if tc.dialect == "postgres" && !strings.Contains(updateSQL, "$1") {
					t.Fatalf("postgres increment SQL placeholders: %s", updateSQL)
				}
			})
		}

		if got, want := escapeCachePrefix("app:100%_!"), "app:100!%!_!!%"; got != want {
			t.Fatalf("escapeCachePrefix = %q, want %q", got, want)
		}
	})
}
