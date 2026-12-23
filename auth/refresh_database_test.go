package auth

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/database"
	"gorm.io/gorm"
)

func newDatabaseRefreshStore(t *testing.T) (*gorm.DB, *databaseRefreshStore) {
	t.Helper()
	db := openAuthSQLite(t)
	if err := CreateRefreshTokensTable(context.Background(), database.NewSchema(context.Background(), db)); err != nil {
		t.Fatalf("CreateRefreshTokensTable: %v", err)
	}
	store, ok := NewDatabaseRefreshStore(db).(*databaseRefreshStore)
	if !ok {
		t.Fatal("NewDatabaseRefreshStore returned unexpected type")
	}
	return db, store
}

func TestDatabaseRefreshStore(t *testing.T) {
	t.Run("schema create and drop", func(t *testing.T) {
		db := openAuthSQLite(t)
		schema := database.NewSchema(context.Background(), db)
		if err := CreateRefreshTokensTable(context.Background(), schema); err != nil {
			t.Fatalf("CreateRefreshTokensTable: %v", err)
		}
		if !db.Migrator().HasTable(refreshTokensTable) {
			t.Fatalf("table %s not created", refreshTokensTable)
		}
		for _, column := range []string{"id", "guard", "token_hash", "user_id", "expires_at", "created_at"} {
			if !db.Migrator().HasColumn(refreshTokensTable, column) {
				t.Errorf("missing column %s", column)
			}
		}
		if err := DropRefreshTokensTable(context.Background(), schema); err != nil {
			t.Fatalf("DropRefreshTokensTable: %v", err)
		}
		if db.Migrator().HasTable(refreshTokensTable) {
			t.Fatalf("table %s still exists after drop", refreshTokensTable)
		}
	})

	t.Run("nil database and schema fail closed", func(t *testing.T) {
		store := NewDatabaseRefreshStore(nil)
		ctx := context.Background()
		if err := store.Put(ctx, "user", "hash", RefreshRecord{UserID: "1"}, time.Minute); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Put error = %v, want ErrInvalidConfig", err)
		}
		if _, _, err := store.Consume(ctx, "user", "hash"); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Consume error = %v, want ErrInvalidConfig", err)
		}
		if err := store.Delete(ctx, "user", "hash"); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Delete error = %v, want ErrInvalidConfig", err)
		}
		if err := CreateRefreshTokensTable(ctx, nil); err == nil {
			t.Fatal("CreateRefreshTokensTable(nil) succeeded")
		}
		if err := DropRefreshTokensTable(ctx, nil); err == nil {
			t.Fatal("DropRefreshTokensTable(nil) succeeded")
		}
	})

	t.Run("put consume delete and guard isolation", func(t *testing.T) {
		_, store := newDatabaseRefreshStore(t)
		ctx := context.Background()
		userRecord := RefreshRecord{UserID: "1001"}
		adminRecord := RefreshRecord{UserID: "2002"}

		if err := store.Put(ctx, "user", "same-hash", userRecord, time.Minute); err != nil {
			t.Fatalf("Put user: %v", err)
		}
		if err := store.Put(ctx, "admin", "same-hash", adminRecord, time.Minute); err != nil {
			t.Fatalf("Put admin: %v", err)
		}
		got, ok, err := store.Consume(ctx, "user", "same-hash")
		if err != nil || !ok || got != userRecord {
			t.Fatalf("Consume user = (%+v, %v, %v)", got, ok, err)
		}
		if _, ok, err := store.Consume(ctx, "user", "same-hash"); err != nil || ok {
			t.Fatalf("second Consume user = (%v, %v), want ok=false", ok, err)
		}
		got, ok, err = store.Consume(ctx, "admin", "same-hash")
		if err != nil || !ok || got != adminRecord {
			t.Fatalf("Consume admin = (%+v, %v, %v)", got, ok, err)
		}

		if err := store.Put(ctx, "user", "overwrite", userRecord, time.Minute); err != nil {
			t.Fatalf("Put overwrite first: %v", err)
		}
		replacement := RefreshRecord{UserID: "3003"}
		if err := store.Put(ctx, "user", "overwrite", replacement, time.Minute); err != nil {
			t.Fatalf("Put overwrite second: %v", err)
		}
		got, ok, err = store.Consume(ctx, "user", "overwrite")
		if err != nil || !ok || got != replacement {
			t.Fatalf("Consume overwritten = (%+v, %v, %v)", got, ok, err)
		}

		if err := store.Put(ctx, "user", "delete-me", userRecord, time.Minute); err != nil {
			t.Fatalf("Put delete target: %v", err)
		}
		if err := store.Delete(ctx, "user", "delete-me"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, ok, err := store.Consume(ctx, "user", "delete-me"); err != nil || ok {
			t.Fatalf("Consume after Delete = (%v, %v), want ok=false", ok, err)
		}
		if err := store.Delete(ctx, "user", "missing"); err != nil {
			t.Fatalf("Delete missing = %v, want nil", err)
		}
	})

	t.Run("expiry uses injected clock", func(t *testing.T) {
		_, store := newDatabaseRefreshStore(t)
		now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
		store.now = func() time.Time { return now }
		ctx := context.Background()

		if err := store.Put(ctx, "user", "expired", RefreshRecord{UserID: "1"}, time.Minute); err != nil {
			t.Fatalf("Put: %v", err)
		}
		now = now.Add(61 * time.Second)
		if _, ok, err := store.Consume(ctx, "user", "expired"); err != nil || ok {
			t.Fatalf("Consume expired = (%v, %v), want ok=false", ok, err)
		}
		if err := store.Put(ctx, "user", "zero-ttl", RefreshRecord{UserID: "2"}, 0); err != nil {
			t.Fatalf("Put zero ttl: %v", err)
		}
		got, ok, err := store.Consume(ctx, "user", "zero-ttl")
		if err != nil || !ok || got.UserID != "2" {
			t.Fatalf("Consume zero ttl = (%+v, %v, %v)", got, ok, err)
		}
	})

	t.Run("canceled context propagates", func(t *testing.T) {
		_, store := newDatabaseRefreshStore(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := store.Put(ctx, "user", "hash", RefreshRecord{UserID: "1"}, time.Minute); err == nil {
			t.Fatal("Put with canceled context succeeded")
		}
		if _, _, err := store.Consume(ctx, "user", "hash"); err == nil {
			t.Fatal("Consume with canceled context succeeded")
		}
		if err := store.Delete(ctx, "user", "hash"); err == nil {
			t.Fatal("Delete with canceled context succeeded")
		}
	})

	t.Run("sql errors fail closed", func(t *testing.T) {
		db, store := newDatabaseRefreshStore(t)
		if err := DropRefreshTokensTable(context.Background(), database.NewSchema(context.Background(), db)); err != nil {
			t.Fatalf("DropRefreshTokensTable: %v", err)
		}
		ctx := context.Background()
		if err := store.Put(ctx, "user", "hash", RefreshRecord{UserID: "1"}, time.Minute); err == nil {
			t.Fatal("Put succeeded without table")
		}
		if _, _, err := store.Consume(ctx, "user", "hash"); err == nil {
			t.Fatal("Consume succeeded without table")
		}
		if err := store.Delete(ctx, "user", "hash"); err == nil {
			t.Fatal("Delete succeeded without table")
		}
	})

	t.Run("concurrent consume succeeds once", func(t *testing.T) {
		_, store := newDatabaseRefreshStore(t)
		ctx := context.Background()
		record := RefreshRecord{UserID: "1001"}
		if err := store.Put(ctx, "user", "race", record, time.Minute); err != nil {
			t.Fatalf("Put: %v", err)
		}

		var successes atomic.Int32
		var wg sync.WaitGroup
		errCh := make(chan error, 8)
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, ok, err := store.Consume(ctx, "user", "race")
				if err != nil {
					errCh <- err
					return
				}
				if ok {
					if got.UserID != record.UserID {
						errCh <- errors.New("consumed wrong record")
					}
					successes.Add(1)
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("Consume error: %v", err)
		}
		if successes.Load() != 1 {
			t.Fatalf("successes = %d, want 1", successes.Load())
		}
	})
}
