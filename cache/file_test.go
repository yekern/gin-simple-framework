package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func openTestFileCache(t *testing.T, prefix string) (*Cache, *FileStore, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := NewFile(dir)
	if err != nil {
		t.Fatalf("NewFile = %v", err)
	}
	return New(store, prefix, slog.New(slog.DiscardHandler)), store, dir
}

func fileKeyPath(t *testing.T, store *FileStore, key string) string {
	t.Helper()
	return filepath.Join(store.root, sha256HexForTest(key))
}

func sha256HexForTest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func TestFile(t *testing.T) {
	ctx := t.Context()

	t.Run("creates nested directory and rejects invalid paths", func(t *testing.T) {
		nested := filepath.Join(t.TempDir(), "a", "b", "cache")
		store, err := NewFile(nested)
		if err != nil {
			t.Fatalf("NewFile nested = %v", err)
		}
		info, err := os.Stat(nested)
		if err != nil || !info.IsDir() {
			t.Fatalf("cache directory stat = %v, %v", info, err)
		}
		if err := store.Put(ctx, "k", []byte("v"), 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if _, ok, err := store.Get(ctx, "k"); err != nil || !ok {
			t.Fatalf("Get = %v, %v", ok, err)
		}

		if _, err := NewFile(""); err == nil {
			t.Fatal("NewFile empty dir returned nil error")
		}
		filePath := filepath.Join(t.TempDir(), "regular-file")
		if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
			t.Fatalf("seed file: %v", err)
		}
		if _, err := NewFile(filePath); err == nil {
			t.Fatal("NewFile on regular file returned nil error")
		}

		if os.Geteuid() != 0 {
			readonlyDir := t.TempDir()
			if err := os.Chmod(readonlyDir, 0o500); err != nil {
				t.Fatalf("chmod: %v", err)
			}
			defer os.Chmod(readonlyDir, 0o755)
			roStore, err := NewFile(readonlyDir)
			if err != nil {
				t.Fatalf("NewFile existing dir = %v", err)
			}
			if err := roStore.Put(ctx, "k", []byte("v"), 0); err == nil {
				t.Fatal("Put in read-only directory returned nil error")
			}
		}
	})

	t.Run("Put Get Delete with prefix, hash filename, mode 0600", func(t *testing.T) {
		c, store, _ := openTestFileCache(t, "cache")
		want := cacheTestProfile{Name: "tom", Age: 18}
		if err := Put(ctx, c, "user:1", want, 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		got, ok, err := Get[cacheTestProfile](ctx, c, "user:1")
		if err != nil || !ok || got != want {
			t.Fatalf("Get = %+v, %v, %v", got, ok, err)
		}
		path := fileKeyPath(t, store, "cache:user:1")
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("cache file missing: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("cache file mode = %o, want 600", perm)
		}
		record, err := readFileRecord(path, false)
		if err != nil {
			t.Fatalf("readFileRecord = %v", err)
		}
		if record.key != "cache:user:1" || !record.expiresAt.IsZero() {
			t.Fatalf("record = %+v", record)
		}

		if _, ok, err := Get[cacheTestProfile](ctx, c, "missing"); err != nil || ok {
			t.Fatalf("Get missing = %v, %v", ok, err)
		}
		if err := store.Delete(ctx, "missing"); err != nil {
			t.Fatalf("Delete missing = %v", err)
		}
		if err := c.Forget(ctx, "user:1"); err != nil {
			t.Fatalf("Forget = %v", err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cache file still exists after Forget: %v", err)
		}
	})

	t.Run("TTL lazy expiration deletes file", func(t *testing.T) {
		c, store, _ := openTestFileCache(t, "cache")
		if err := Put(ctx, c, "short", "v", 25*time.Millisecond); err != nil {
			t.Fatalf("Put = %v", err)
		}
		path := fileKeyPath(t, store, "cache:short")
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("short file missing: %v", err)
		}
		if _, ok, err := Get[string](ctx, c, "short"); err != nil || !ok {
			t.Fatalf("immediate Get = %v, %v", ok, err)
		}
		time.Sleep(45 * time.Millisecond)
		if _, ok, err := Get[string](ctx, c, "short"); err != nil || ok {
			t.Fatalf("expired Get = %v, %v, want miss", ok, err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired file was not deleted: %v", err)
		}

		if err := Put(ctx, c, "pull-expire", "v", 20*time.Millisecond); err != nil {
			t.Fatalf("Put pull-expire = %v", err)
		}
		time.Sleep(40 * time.Millisecond)
		if _, ok, err := Pull[string](ctx, c, "pull-expire"); err != nil || ok {
			t.Fatalf("Pull expired = %v, %v, want miss", ok, err)
		}
		if _, err := os.Stat(fileKeyPath(t, store, "cache:pull-expire")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expired Pull file was not deleted: %v", err)
		}
	})

	t.Run("atomic writes keep concurrent readers whole", func(t *testing.T) {
		_, store, _ := openTestFileCache(t, "cache")
		valueA := strings.Repeat("A", 4096)
		valueB := strings.Repeat("B", 4096)
		if err := store.Put(ctx, "blob", []byte(valueA), 0); err != nil {
			t.Fatalf("seed Put = %v", err)
		}

		stop := make(chan struct{})
		errs := make(chan error, 8)
		var readers sync.WaitGroup
		for range 4 {
			readers.Add(1)
			go func() {
				defer readers.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					got, ok, err := store.Get(ctx, "blob")
					if err != nil {
						errs <- err
						return
					}
					if !ok || (string(got) != valueA && string(got) != valueB) {
						errs <- errors.New("reader observed partial or missing value")
						return
					}
				}
			}()
		}

		for i := range 40 {
			value := valueA
			if i%2 == 1 {
				value = valueB
			}
			if err := store.Put(ctx, "blob", []byte(value), 0); err != nil {
				close(stop)
				readers.Wait()
				t.Fatalf("Put = %v", err)
			}
		}
		close(stop)
		readers.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent reader error = %v", err)
		}
	})

	t.Run("Pull Increment and ClearPrefix semantics", func(t *testing.T) {
		c, store, dir := openTestFileCache(t, "cache")

		if err := Put(ctx, c, "user:1", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		got, ok, err := Pull[string](ctx, c, "user:1")
		if err != nil || !ok || got != "v" {
			t.Fatalf("Pull = %q, %v, %v", got, ok, err)
		}
		if _, err := os.Stat(fileKeyPath(t, store, "cache:user:1")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Pull did not delete file: %v", err)
		}
		if _, ok, err := Pull[string](ctx, c, "missing"); err != nil || ok {
			t.Fatalf("Pull missing = %v, %v", ok, err)
		}

		n, err := c.Increment(ctx, "hits", 5, time.Minute)
		if err != nil || n != 5 {
			t.Fatalf("Increment new = %d, %v", n, err)
		}
		record, err := readFileRecord(fileKeyPath(t, store, "cache:hits"), true)
		if err != nil {
			t.Fatalf("read hits = %v", err)
		}
		if string(record.value) != "5" || record.expiresAt.IsZero() {
			t.Fatalf("hits record = %+v", record)
		}
		expiry := record.expiresAt
		n, err = c.Increment(ctx, "hits", -2, time.Hour)
		if err != nil || n != 3 {
			t.Fatalf("Increment existing = %d, %v", n, err)
		}
		record, err = readFileRecord(fileKeyPath(t, store, "cache:hits"), true)
		if err != nil {
			t.Fatalf("read hits after = %v", err)
		}
		if string(record.value) != "3" || !record.expiresAt.Equal(expiry) {
			t.Fatalf("hits record after = %+v", record)
		}

		n, err = c.Increment(ctx, "forever", -3, 0)
		if err != nil || n != -3 {
			t.Fatalf("Increment forever = %d, %v", n, err)
		}
		record, err = readFileRecord(fileKeyPath(t, store, "cache:forever"), true)
		if err != nil || !record.expiresAt.IsZero() || string(record.value) != "-3" {
			t.Fatalf("forever record = %+v, %v", record, err)
		}

		if err := store.Put(ctx, "cache:bad", []byte("abc"), 0); err != nil {
			t.Fatalf("seed bad: %v", err)
		}
		if _, err := c.Increment(ctx, "bad", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("non-integer Increment error = %v", err)
		}
		if err := store.Put(ctx, "cache:max", []byte(strconv.FormatInt(math.MaxInt64, 10)), 0); err != nil {
			t.Fatalf("seed max: %v", err)
		}
		if _, err := c.Increment(ctx, "max", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("overflow Increment error = %v", err)
		}

		if err := Put(ctx, c, "a", "v", 0); err != nil {
			t.Fatalf("Put a = %v", err)
		}
		if err := Put(ctx, c, "b", "v", 0); err != nil {
			t.Fatalf("Put b = %v", err)
		}
		if err := store.Put(ctx, "other:x", []byte("keep"), 0); err != nil {
			t.Fatalf("seed other: %v", err)
		}
		unrelated := map[string]string{
			".tmp-untouched": "tmp",
			"notes.txt":      "notes",
		}
		for name, content := range unrelated {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatalf("seed %s: %v", name, err)
			}
		}
		if err := c.ClearPrefix(ctx); err != nil {
			t.Fatalf("ClearPrefix = %v", err)
		}
		for _, key := range []string{"cache:a", "cache:b"} {
			if _, err := os.Stat(fileKeyPath(t, store, key)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("%q file still exists after ClearPrefix: %v", key, err)
			}
		}
		if got, ok, err := store.Get(ctx, "other:x"); err != nil || !ok || string(got) != "keep" {
			t.Fatalf("other:x after ClearPrefix = %q, %v, %v", got, ok, err)
		}
		for name := range unrelated {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Fatalf("ClearPrefix removed unrelated file %s: %v", name, err)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, ".lock")); err != nil {
			t.Fatalf("ClearPrefix removed .lock: %v", err)
		}
	})

	t.Run("two stores concurrent Increment does not lose updates", func(t *testing.T) {
		dir := t.TempDir()
		storeA, err := NewFile(dir)
		if err != nil {
			t.Fatalf("NewFile A = %v", err)
		}
		storeB, err := NewFile(dir)
		if err != nil {
			t.Fatalf("NewFile B = %v", err)
		}
		const workers = 20
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for i := range workers {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				store := storeA
				if i%2 == 1 {
					store = storeB
				}
				if _, err := store.Increment(ctx, "counter", 1, time.Hour); err != nil {
					errs <- err
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent Increment error = %v", err)
		}
		got, ok, err := storeA.Get(ctx, "counter")
		if err != nil || !ok || string(got) != strconv.Itoa(workers) {
			t.Fatalf("counter = %q, %v, %v, want %d", got, ok, err, workers)
		}
	})

	t.Run("context cancellation while waiting for lock returns error", func(t *testing.T) {
		dir := t.TempDir()
		holder, err := NewFile(dir)
		if err != nil {
			t.Fatalf("NewFile holder = %v", err)
		}
		waiter, err := NewFile(dir)
		if err != nil {
			t.Fatalf("NewFile waiter = %v", err)
		}
		if err := holder.lock.Lock(); err != nil {
			t.Fatalf("Lock = %v", err)
		}
		defer holder.lock.Unlock()

		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		if err := waiter.Put(canceled, "k", []byte("v"), 0); err == nil {
			t.Fatal("Put with canceled context succeeded")
		} else if !errors.Is(err, context.Canceled) {
			t.Fatalf("Put canceled error = %v, want context.Canceled", err)
		}

		timeout, cancelTimeout := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancelTimeout()
		if err := waiter.Put(timeout, "k", []byte("v"), 0); err == nil {
			t.Fatal("Put waiting for lock succeeded")
		} else if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Put timeout error = %v, want context.DeadlineExceeded", err)
		}
	})

	t.Run("corrupted file returns error", func(t *testing.T) {
		_, store, _ := openTestFileCache(t, "cache")
		path := fileKeyPath(t, store, "bad")
		if err := os.WriteFile(path, []byte("not-a-cache-record"), 0o600); err != nil {
			t.Fatalf("seed corrupt: %v", err)
		}
		if _, _, err := store.Get(ctx, "bad"); err == nil || !strings.Contains(err.Error(), "corrupt") {
			t.Fatalf("Get corrupt = %v, want corrupt error", err)
		}
		if _, _, err := store.Pull(ctx, "bad"); err == nil || !strings.Contains(err.Error(), "corrupt") {
			t.Fatalf("Pull corrupt = %v, want corrupt error", err)
		}
		if _, err := store.Increment(ctx, "bad", 1, 0); err == nil || !strings.Contains(err.Error(), "corrupt") {
			t.Fatalf("Increment corrupt = %v, want corrupt error", err)
		}
		if err := store.ClearPrefix(ctx, ""); err == nil || !strings.Contains(err.Error(), "corrupt") {
			t.Fatalf("ClearPrefix corrupt = %v, want corrupt error", err)
		}
	})

	t.Run("Open file driver creates directory and rejects bad path", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "nested", "filecache")
		env := cacheTestEnv(t, map[string]string{
			"CACHE_DRIVER":    "file",
			"CACHE_PREFIX":    "app",
			"CACHE_FILE_PATH": dir,
		})
		cfg := ConfigFromEnv(env)
		c, err := Open(cfg, Dependencies{Env: env, Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatalf("Open file driver = %v", err)
		}
		if err := Put(ctx, c, "k", "v", 0); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if got, ok, err := Get[string](ctx, c, "k"); err != nil || !ok || got != "v" {
			t.Fatalf("Get = %q, %v, %v", got, ok, err)
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("file cache directory stat = %v, %v", info, err)
		}

		badPath := filepath.Join(t.TempDir(), "regular-file")
		if err := os.WriteFile(badPath, []byte("x"), 0o600); err != nil {
			t.Fatalf("seed regular file: %v", err)
		}
		cfg.FilePath = badPath
		if _, err := Open(cfg, Dependencies{Env: env, Logger: slog.New(slog.DiscardHandler)}); err == nil {
			t.Fatal("Open file driver with regular-file path succeeded")
		}
	})
}

func testFileAtomic(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	c, store, _ := openTestFileCache(t, "cache")

	t.Run("Pull returns and deletes", func(t *testing.T) {
		want := cacheTestProfile{Name: "tom"}
		if err := Put(ctx, c, "user:1", want, time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		got, ok, err := Pull[cacheTestProfile](ctx, c, "user:1")
		if err != nil || !ok || got != want {
			t.Fatalf("Pull = %+v, %v, %v", got, ok, err)
		}
		if _, err := os.Stat(fileKeyPath(t, store, "cache:user:1")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Pull did not delete file: %v", err)
		}
		got, ok, err = Pull[cacheTestProfile](ctx, c, "missing")
		if err != nil || ok || got != (cacheTestProfile{}) {
			t.Fatalf("Pull missing = %+v, %v, %v", got, ok, err)
		}
		if err := store.Put(ctx, "cache:bad", []byte("{bad"), 0); err != nil {
			t.Fatalf("seed bad: %v", err)
		}
		if _, ok, err := Pull[cacheTestProfile](ctx, c, "bad"); err == nil || ok {
			t.Fatalf("Pull bad json = %v, %v, want error", ok, err)
		}
	})

	t.Run("concurrent Pull succeeds once", func(t *testing.T) {
		if err := Put(ctx, c, "once", "v", time.Minute); err != nil {
			t.Fatalf("Put = %v", err)
		}
		const workers = 8
		var wg sync.WaitGroup
		var wins atomic.Int32
		errs := make(chan error, workers)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, ok, err := Pull[string](ctx, c, "once")
				if err != nil {
					errs <- err
					return
				}
				if ok {
					wins.Add(1)
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent Pull error = %v", err)
		}
		if wins.Load() != 1 {
			t.Fatalf("Pull successes = %d, want 1", wins.Load())
		}
	})

	t.Run("Increment TTL rules and errors", func(t *testing.T) {
		n, err := c.Increment(ctx, "hits", 5, time.Minute)
		if err != nil || n != 5 {
			t.Fatalf("Increment new = %d, %v", n, err)
		}
		record, err := readFileRecord(fileKeyPath(t, store, "cache:hits"), true)
		if err != nil {
			t.Fatalf("read hits = %v", err)
		}
		if string(record.value) != "5" || record.expiresAt.IsZero() {
			t.Fatalf("hits record = %+v", record)
		}
		expiry := record.expiresAt

		n, err = c.Increment(ctx, "hits", -2, time.Hour)
		if err != nil || n != 3 {
			t.Fatalf("Increment existing = %d, %v", n, err)
		}
		record, err = readFileRecord(fileKeyPath(t, store, "cache:hits"), true)
		if err != nil || !record.expiresAt.Equal(expiry) {
			t.Fatalf("existing ttl changed: %+v, %v", record, err)
		}

		n, err = c.Increment(ctx, "forever", 7, 0)
		if err != nil || n != 7 {
			t.Fatalf("Increment ttl=0 = %d, %v", n, err)
		}
		record, err = readFileRecord(fileKeyPath(t, store, "cache:forever"), true)
		if err != nil || !record.expiresAt.IsZero() {
			t.Fatalf("ttl=0 record = %+v, %v", record, err)
		}

		n, err = c.Increment(ctx, "neg", -3, 0)
		if err != nil || n != -3 {
			t.Fatalf("Increment negative delta = %d, %v", n, err)
		}

		if err := store.Put(ctx, "cache:bad", []byte("not-an-int"), 0); err != nil {
			t.Fatalf("seed bad: %v", err)
		}
		if _, err := c.Increment(ctx, "bad", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("non-integer Increment error = %v, want ErrInvalidCounter", err)
		}
		if err := store.Put(ctx, "cache:max", []byte(strconv.FormatInt(math.MaxInt64, 10)), 0); err != nil {
			t.Fatalf("seed max: %v", err)
		}
		if _, err := c.Increment(ctx, "max", 1, 0); !errors.Is(err, ErrInvalidCounter) {
			t.Fatalf("overflow Increment error = %v, want ErrInvalidCounter", err)
		}
	})

	t.Run("concurrent Increment is accurate", func(t *testing.T) {
		const workers = 20
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := c.Increment(ctx, "counter", 1, time.Hour); err != nil {
					errs <- err
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent Increment error = %v", err)
		}
		record, err := readFileRecord(fileKeyPath(t, store, "cache:counter"), true)
		if err != nil || string(record.value) != strconv.Itoa(workers) {
			t.Fatalf("counter record = %+v, %v, want %d", record, err, workers)
		}
	})
}
