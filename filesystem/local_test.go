package filesystem

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func openLocalDisk(t *testing.T, cfg DiskConfig) (*Manager, *Disk) {
	t.Helper()
	if cfg.Name == "" {
		cfg.Name = "local"
	}
	if cfg.Driver == "" {
		cfg.Driver = "local"
	}
	mgr, err := Open(t.Context(), Config{Disks: []DiskConfig{cfg}}, nil, discardLogger())
	if err != nil {
		t.Fatalf("Open = %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr, mgr.Default()
}

func assertNoTempFiles(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), ".filesystem-tmp-") {
			t.Fatalf("leftover temp file: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk root: %v", err)
	}
}

type failingReader struct {
	sent bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, "partial"), nil
	}
	return 0, errors.New("read boom")
}

func TestLocal(t *testing.T) {
	ctx := t.Context()

	t.Run("put get stream stat exists size last modified", func(t *testing.T) {
		root := t.TempDir()
		_, disk := openLocalDisk(t, DiskConfig{Root: root})

		if err := disk.Put(ctx, "notes/hello.txt", []byte("hello"), ContentType("text/plain")); err != nil {
			t.Fatalf("Put = %v", err)
		}
		target := filepath.Join(root, "notes", "hello.txt")
		onDisk, err := os.ReadFile(target)
		if err != nil || string(onDisk) != "hello" {
			t.Fatalf("physical file = %q, %v", onDisk, err)
		}
		info, err := os.Stat(target)
		if err != nil {
			t.Fatalf("stat physical file = %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o644 {
			t.Fatalf("file mode = %o, want 644", perm)
		}

		data, err := disk.Get(ctx, "notes/hello.txt")
		if err != nil || string(data) != "hello" {
			t.Fatalf("Get = %q, %v", data, err)
		}
		rc, err := disk.GetStream(ctx, "notes/hello.txt")
		if err != nil {
			t.Fatalf("GetStream = %v", err)
		}
		streamed, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || string(streamed) != "hello" {
			t.Fatalf("read stream = %q, %v", streamed, err)
		}

		exists, err := disk.Exists(ctx, "notes/hello.txt")
		if err != nil || !exists {
			t.Fatalf("Exists = %v, %v", exists, err)
		}
		missing, err := disk.Exists(ctx, "notes/missing.txt")
		if err != nil || missing {
			t.Fatalf("Exists missing = %v, %v", missing, err)
		}
		if _, err := disk.Exists(ctx, "../bad"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Exists invalid = %v, want ErrInvalidPath", err)
		}

		stat, err := disk.Stat(ctx, "notes/hello.txt")
		if err != nil {
			t.Fatalf("Stat = %v", err)
		}
		if stat.Size != 5 || stat.IsDir || stat.ContentType != "" || stat.LastModified.IsZero() {
			t.Fatalf("Stat = %+v", stat)
		}
		size, err := disk.Size(ctx, "notes/hello.txt")
		if err != nil || size != 5 {
			t.Fatalf("Size = %d, %v", size, err)
		}
		modified, err := disk.LastModified(ctx, "notes/hello.txt")
		if err != nil || !modified.Equal(stat.LastModified) {
			t.Fatalf("LastModified = %v, %v (stat %v)", modified, err, stat.LastModified)
		}

		if _, err := disk.Get(ctx, "notes/missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get missing = %v, want ErrNotFound", err)
		}
		if _, err := disk.GetStream(ctx, "notes/missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("GetStream missing = %v, want ErrNotFound", err)
		}
		if _, err := disk.Stat(ctx, "notes/missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Stat missing = %v, want ErrNotFound", err)
		}
		if _, err := disk.Size(ctx, "notes/missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Size missing = %v, want ErrNotFound", err)
		}
		if _, err := disk.LastModified(ctx, "notes/missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("LastModified missing = %v, want ErrNotFound", err)
		}

		if err := disk.Put(ctx, "empty.bin", nil); err != nil {
			t.Fatalf("Put empty = %v", err)
		}
		empty, err := disk.Get(ctx, "empty.bin")
		if err != nil || len(empty) != 0 {
			t.Fatalf("Get empty = %q, %v", empty, err)
		}
		if err := disk.Put(ctx, "notes/hello.txt", []byte("world!")); err != nil {
			t.Fatalf("Put overwrite = %v", err)
		}
		overwritten, err := disk.Get(ctx, "notes/hello.txt")
		if err != nil || string(overwritten) != "world!" {
			t.Fatalf("Get overwritten = %q, %v", overwritten, err)
		}
		assertNoTempFiles(t, root)
	})

	t.Run("stream roundtrip and failed stream preserves existing target", func(t *testing.T) {
		root := t.TempDir()
		_, disk := openLocalDisk(t, DiskConfig{Root: root})

		if err := disk.PutStream(ctx, "stream/data.bin", strings.NewReader("stream-data")); err != nil {
			t.Fatalf("PutStream = %v", err)
		}
		data, err := disk.Get(ctx, "stream/data.bin")
		if err != nil || string(data) != "stream-data" {
			t.Fatalf("Get streamed = %q, %v", data, err)
		}

		if err := disk.Put(ctx, "existing.txt", []byte("original")); err != nil {
			t.Fatalf("Put existing = %v", err)
		}
		err = disk.PutStream(ctx, "existing.txt", &failingReader{})
		if err == nil {
			t.Fatal("PutStream with failing reader succeeded")
		}
		assertErrorContains(t, err, "read boom")
		got, err := disk.Get(ctx, "existing.txt")
		if err != nil || string(got) != "original" {
			t.Fatalf("existing content after failed PutStream = %q, %v", got, err)
		}
		assertNoTempFiles(t, root)
	})

	t.Run("concurrent Put always exposes a complete payload", func(t *testing.T) {
		root := t.TempDir()
		_, disk := openLocalDisk(t, DiskConfig{Root: root})

		const writers = 8
		payloads := make(map[string]struct{}, writers)
		var wg sync.WaitGroup
		errs := make(chan error, writers)
		for i := range writers {
			payload := strings.Repeat(fmt.Sprintf("%02d", i), 512)
			payloads[payload] = struct{}{}
			wg.Add(1)
			go func(payload string) {
				defer wg.Done()
				errs <- disk.Put(ctx, "shared.bin", []byte(payload))
			}(payload)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent Put = %v", err)
			}
		}
		data, err := disk.Get(ctx, "shared.bin")
		if err != nil {
			t.Fatalf("Get shared = %v", err)
		}
		if _, ok := payloads[string(data)]; !ok {
			t.Fatalf("shared content is not one of the complete payloads (len=%d)", len(data))
		}
		assertNoTempFiles(t, root)
	})

	t.Run("URL and TemporaryURL", func(t *testing.T) {
		root := t.TempDir()
		_, disk := openLocalDisk(t, DiskConfig{Root: root})

		if _, err := disk.URL(ctx, "a.txt"); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("URL without config = %v, want ErrUnsupported", err)
		}
		if _, err := disk.TemporaryURL(ctx, "a.txt", time.Minute); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("TemporaryURL = %v, want ErrUnsupported", err)
		}

		_, public := openLocalDisk(t, DiskConfig{
			Root:   t.TempDir(),
			URL:    "https://cdn.example.com/assets/",
			Prefix: "/uploads/",
		})
		u, err := public.URL(ctx, "reports/2026 a.pdf")
		if err != nil {
			t.Fatalf("URL = %v", err)
		}
		if want := "https://cdn.example.com/assets/uploads/reports/2026%20a.pdf"; u != want {
			t.Fatalf("URL = %q, want %q", u, want)
		}
		u, err = public.URL(ctx, "dir/a#b.txt")
		if err != nil {
			t.Fatalf("URL hash = %v", err)
		}
		if want := "https://cdn.example.com/assets/uploads/dir/a%23b.txt"; u != want {
			t.Fatalf("URL hash = %q, want %q", u, want)
		}
		if _, err := public.TemporaryURL(ctx, "a.txt", time.Minute); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("TemporaryURL with URL config = %v, want ErrUnsupported", err)
		}

		_, slashURL := openLocalDisk(t, DiskConfig{Root: t.TempDir(), URL: "/storage"})
		u, err = slashURL.URL(ctx, "notes/a b.txt")
		if err != nil || u != "/storage/notes/a%20b.txt" {
			t.Fatalf("URL slash prefix = %q, %v", u, err)
		}
		if _, err := public.URL(ctx, "../escape"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("URL invalid path = %v, want ErrInvalidPath", err)
		}
		if _, err := public.TemporaryURL(ctx, "../escape", time.Minute); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("TemporaryURL invalid path = %v, want ErrInvalidPath", err)
		}
	})

	t.Run("delete removes files and rejects directories", func(t *testing.T) {
		root := t.TempDir()
		_, disk := openLocalDisk(t, DiskConfig{Root: root})

		if err := disk.Put(ctx, "to-delete.txt", []byte("x")); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if err := disk.Delete(ctx, "to-delete.txt"); err != nil {
			t.Fatalf("Delete = %v", err)
		}
		if _, err := disk.Get(ctx, "to-delete.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get deleted = %v, want ErrNotFound", err)
		}
		if err := disk.Delete(ctx, "to-delete.txt"); err != nil {
			t.Fatalf("Delete missing = %v, want nil", err)
		}
		if err := disk.MakeDirectory(ctx, "dir"); err != nil {
			t.Fatalf("MakeDirectory = %v", err)
		}
		if err := disk.Delete(ctx, "dir"); err == nil {
			t.Fatal("Delete directory succeeded")
		}
		if _, err := disk.Stat(ctx, "dir"); err != nil {
			t.Fatalf("directory removed by Delete: %v", err)
		}
		if err := disk.DeleteDirectory(ctx, "dir"); err != nil {
			t.Fatalf("DeleteDirectory = %v", err)
		}
	})
}

func TestLocalDirectory(t *testing.T) {
	ctx := t.Context()

	t.Run("make copy move delete directory", func(t *testing.T) {
		root := t.TempDir()
		_, disk := openLocalDisk(t, DiskConfig{Root: root})

		if err := disk.MakeDirectory(ctx, "nested/deep"); err != nil {
			t.Fatalf("MakeDirectory = %v", err)
		}
		info, err := disk.Stat(ctx, "nested/deep")
		if err != nil || !info.IsDir {
			t.Fatalf("Stat dir = %+v, %v", info, err)
		}
		if err := disk.MakeDirectory(ctx, "nested/deep"); err != nil {
			t.Fatalf("MakeDirectory idempotent = %v", err)
		}
		if err := disk.MakeDirectory(ctx, ""); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("MakeDirectory empty = %v, want ErrInvalidPath", err)
		}

		if err := disk.Put(ctx, "blocker", []byte("x")); err != nil {
			t.Fatalf("Put blocker = %v", err)
		}
		if err := disk.MakeDirectory(ctx, "blocker"); err == nil {
			t.Fatal("MakeDirectory on existing file succeeded")
		}
		if err := disk.MakeDirectory(ctx, "blocker/child"); err == nil {
			t.Fatal("MakeDirectory under file succeeded")
		}

		if err := disk.Put(ctx, "src/a.txt", []byte("alpha")); err != nil {
			t.Fatalf("Put src = %v", err)
		}
		if err := disk.Copy(ctx, "src/a.txt", "copy/deep/b.txt"); err != nil {
			t.Fatalf("Copy = %v", err)
		}
		if got, err := disk.Get(ctx, "copy/deep/b.txt"); err != nil || string(got) != "alpha" {
			t.Fatalf("Get copied = %q, %v", got, err)
		}
		if got, err := disk.Get(ctx, "src/a.txt"); err != nil || string(got) != "alpha" {
			t.Fatalf("source after Copy = %q, %v", got, err)
		}
		if err := disk.Copy(ctx, "src/missing.txt", "copy/x.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Copy missing = %v, want ErrNotFound", err)
		}
		if err := disk.Copy(ctx, "src/a.txt", "../escape.txt"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Copy invalid target = %v, want ErrInvalidPath", err)
		}

		if err := disk.Move(ctx, "copy/deep/b.txt", "archive/moved.txt"); err != nil {
			t.Fatalf("Move = %v", err)
		}
		if got, err := disk.Get(ctx, "archive/moved.txt"); err != nil || string(got) != "alpha" {
			t.Fatalf("Get moved = %q, %v", got, err)
		}
		if _, err := disk.Get(ctx, "copy/deep/b.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("source after Move = %v, want ErrNotFound", err)
		}
		if err := disk.Move(ctx, "copy/deep/b.txt", "archive/again.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Move missing = %v, want ErrNotFound", err)
		}
		if err := disk.Move(ctx, "archive/moved.txt", "../escape.txt"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Move invalid target = %v, want ErrInvalidPath", err)
		}

		if err := disk.Put(ctx, "nested/deep/file.txt", []byte("nested")); err != nil {
			t.Fatalf("Put nested = %v", err)
		}
		if err := disk.DeleteDirectory(ctx, "nested"); err != nil {
			t.Fatalf("DeleteDirectory nested = %v", err)
		}
		if _, err := disk.Stat(ctx, "nested/deep"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Stat deleted dir = %v, want ErrNotFound", err)
		}
		if err := disk.DeleteDirectory(ctx, "nested"); err != nil {
			t.Fatalf("DeleteDirectory missing = %v, want nil", err)
		}
		if err := disk.DeleteDirectory(ctx, "archive"); err != nil {
			t.Fatalf("DeleteDirectory archive = %v", err)
		}
		if err := disk.DeleteDirectory(ctx, "archive"); err != nil {
			t.Fatalf("DeleteDirectory missing archive = %v, want nil", err)
		}
		if err := disk.DeleteDirectory(ctx, ""); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("DeleteDirectory empty = %v, want ErrInvalidPath", err)
		}
		if err := disk.Delete(ctx, "archive"); err != nil {
			t.Fatalf("Delete missing directory = %v, want nil", err)
		}
		if err := disk.Delete(ctx, "src"); err == nil {
			t.Fatal("Delete on directory succeeded")
		}
	})

	t.Run("lists direct and recursive paths", func(t *testing.T) {
		root := t.TempDir()
		_, disk := openLocalDisk(t, DiskConfig{Root: root})

		for path, content := range map[string]string{
			"root.txt":      "r",
			"dir/b.txt":     "b",
			"dir/sub/c.txt": "c",
			"other/e.txt":   "e",
		} {
			if err := disk.Put(ctx, path, []byte(content)); err != nil {
				t.Fatalf("Put %s = %v", path, err)
			}
		}
		for _, dir := range []string{"emptyroot", "dir/empty"} {
			if err := disk.MakeDirectory(ctx, dir); err != nil {
				t.Fatalf("MakeDirectory %s = %v", dir, err)
			}
		}

		paths, errs := collectSeq(disk.Files(ctx, ""))
		if len(errs) != 0 || strings.Join(paths, ",") != "root.txt" {
			t.Fatalf("Files root = %v, %v", paths, errs)
		}
		paths, errs = collectSeq(disk.Directories(ctx, ""))
		if len(errs) != 0 || strings.Join(paths, ",") != "dir,emptyroot,other" {
			t.Fatalf("Directories root = %v, %v", paths, errs)
		}
		paths, errs = collectSeq(disk.Files(ctx, "dir"))
		if len(errs) != 0 || strings.Join(paths, ",") != "dir/b.txt" {
			t.Fatalf("Files dir = %v, %v", paths, errs)
		}
		paths, errs = collectSeq(disk.Directories(ctx, "dir"))
		if len(errs) != 0 || strings.Join(paths, ",") != "dir/empty,dir/sub" {
			t.Fatalf("Directories dir = %v, %v", paths, errs)
		}
		all, errs := collectSeq(disk.AllFiles(ctx, ""))
		if len(errs) != 0 || strings.Join(all, ",") != "dir/b.txt,dir/sub/c.txt,other/e.txt,root.txt" {
			t.Fatalf("AllFiles root = %v, %v", all, errs)
		}
		allDir, errs := collectSeq(disk.AllFiles(ctx, "dir"))
		if len(errs) != 0 || strings.Join(allDir, ",") != "dir/b.txt,dir/sub/c.txt" {
			t.Fatalf("AllFiles dir = %v, %v", allDir, errs)
		}
		for _, p := range all {
			if _, err := disk.Get(ctx, p); err != nil {
				t.Fatalf("Get listed path %q = %v", p, err)
			}
		}
		subFiles, errs := collectSeq(disk.Files(ctx, "dir/sub"))
		if len(errs) != 0 || strings.Join(subFiles, ",") != "dir/sub/c.txt" {
			t.Fatalf("Files dir/sub = %v, %v", subFiles, errs)
		}

		for _, list := range []func() ([]string, []error){
			func() ([]string, []error) { return collectSeq(disk.Files(ctx, "missing")) },
			func() ([]string, []error) { return collectSeq(disk.AllFiles(ctx, "missing")) },
			func() ([]string, []error) { return collectSeq(disk.Directories(ctx, "missing")) },
			func() ([]string, []error) { return collectSeq(disk.Files(ctx, "dir/missing")) },
		} {
			paths, errs := list()
			if len(paths) != 0 || len(errs) != 0 {
				t.Fatalf("missing directory list = %v, %v", paths, errs)
			}
		}

		if err := disk.DeleteDirectory(ctx, "dir"); err != nil {
			t.Fatalf("DeleteDirectory dir = %v", err)
		}
		paths, errs = collectSeq(disk.Files(ctx, "dir"))
		if len(paths) != 0 || len(errs) != 0 {
			t.Fatalf("Files deleted dir = %v, %v", paths, errs)
		}
		if exists, err := disk.Exists(ctx, "root.txt"); err != nil || !exists {
			t.Fatalf("root file affected by DeleteDirectory: %v, %v", exists, err)
		}
	})

	t.Run("prefix is applied and stripped in listings", func(t *testing.T) {
		root := t.TempDir()
		_, disk := openLocalDisk(t, DiskConfig{Root: root, Prefix: "/uploads/"})

		if err := disk.Put(ctx, "a.txt", []byte("a")); err != nil {
			t.Fatalf("Put a.txt = %v", err)
		}
		if err := disk.Put(ctx, "nested/b.txt", []byte("b")); err != nil {
			t.Fatalf("Put nested = %v", err)
		}
		if _, err := os.Stat(filepath.Join(root, "uploads", "a.txt")); err != nil {
			t.Fatalf("prefixed file not on disk: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, "outside.txt"), []byte("outside"), 0o600); err != nil {
			t.Fatalf("write outside: %v", err)
		}

		paths, errs := collectSeq(disk.Files(ctx, ""))
		if len(errs) != 0 || strings.Join(paths, ",") != "a.txt" {
			t.Fatalf("Files prefixed root = %v, %v", paths, errs)
		}
		paths, errs = collectSeq(disk.Directories(ctx, ""))
		if len(errs) != 0 || strings.Join(paths, ",") != "nested" {
			t.Fatalf("Directories prefixed root = %v, %v", paths, errs)
		}
		all, errs := collectSeq(disk.AllFiles(ctx, ""))
		if len(errs) != 0 || strings.Join(all, ",") != "a.txt,nested/b.txt" {
			t.Fatalf("AllFiles prefixed root = %v, %v", all, errs)
		}
		paths, errs = collectSeq(disk.Files(ctx, "nested"))
		if len(errs) != 0 || strings.Join(paths, ",") != "nested/b.txt" {
			t.Fatalf("Files prefixed nested = %v, %v", paths, errs)
		}
		if got, err := disk.Get(ctx, all[1]); err != nil || string(got) != "b" {
			t.Fatalf("Get listed prefixed path = %q, %v", got, err)
		}

		if err := disk.DeleteDirectory(ctx, "nested"); err != nil {
			t.Fatalf("DeleteDirectory nested = %v", err)
		}
		if exists, err := disk.Exists(ctx, "a.txt"); err != nil || !exists {
			t.Fatalf("sibling prefixed file affected: %v, %v", exists, err)
		}
		if _, err := os.Stat(filepath.Join(root, "outside.txt")); err != nil {
			t.Fatalf("outside file affected: %v", err)
		}
	})

	t.Run("paths cannot escape root", func(t *testing.T) {
		parent := t.TempDir()
		root := filepath.Join(parent, "root")
		_, disk := openLocalDisk(t, DiskConfig{Root: root})

		if err := disk.Put(ctx, "../escape.txt", []byte("bad")); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Put escape = %v, want ErrInvalidPath", err)
		}
		if _, err := os.Stat(filepath.Join(parent, "escape.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("escape file exists or stat error = %v", err)
		}
		if err := disk.MakeDirectory(ctx, "../escape-dir"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("MakeDirectory escape = %v, want ErrInvalidPath", err)
		}
		if err := disk.Put(ctx, "safe.txt", []byte("ok")); err != nil {
			t.Fatalf("Put safe = %v", err)
		}
		if err := disk.Copy(ctx, "safe.txt", "../copy.txt"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Copy escape = %v, want ErrInvalidPath", err)
		}
		if err := disk.Move(ctx, "safe.txt", "../move.txt"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Move escape = %v, want ErrInvalidPath", err)
		}
		if _, err := os.Stat(filepath.Join(parent, "copy.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("escape copy exists or stat error = %v", err)
		}
		paths, errs := collectSeq(disk.Files(ctx, "../"))
		if len(paths) != 0 || len(errs) != 1 || !errors.Is(errs[0], ErrInvalidPath) {
			t.Fatalf("Files escape = %v, %v, want ErrInvalidPath", paths, errs)
		}
	})

	t.Run("listing honors context cancellation", func(t *testing.T) {
		root := t.TempDir()
		_, disk := openLocalDisk(t, DiskConfig{Root: root})
		if err := disk.Put(ctx, "dir/a.txt", []byte("a")); err != nil {
			t.Fatalf("Put = %v", err)
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()

		for _, seq := range []func() ([]string, []error){
			func() ([]string, []error) { return collectSeq(disk.Files(canceled, "")) },
			func() ([]string, []error) { return collectSeq(disk.AllFiles(canceled, "")) },
			func() ([]string, []error) { return collectSeq(disk.Directories(canceled, "")) },
		} {
			paths, errs := seq()
			if len(paths) != 0 || len(errs) == 0 || !errors.Is(errs[0], context.Canceled) {
				t.Fatalf("canceled listing = %v, %v, want context.Canceled", paths, errs)
			}
		}
	})
}
