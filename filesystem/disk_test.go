package filesystem

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func collectSeq(seq iter.Seq2[string, error]) (paths []string, errs []error) {
	for p, err := range seq {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		paths = append(paths, p)
	}
	return paths, errs
}

func TestPaths(t *testing.T) {
	ctx := t.Context()

	t.Run("normalizes valid paths and applies prefix", func(t *testing.T) {
		stub := &stubDriver{
			list:     []string{"uploads/a.txt", "uploads/sub/b.txt"},
			getData:  []byte("ok"),
			statInfo: FileInfo{Size: 7, LastModified: time.Unix(100, 0)},
			url:      "https://example.com/a.txt",
			tempURL:  "https://example.com/tmp",
		}
		disk := New("d", stub, "/uploads//", discardLogger())
		if disk.Name() != "d" {
			t.Fatalf("Name() = %q", disk.Name())
		}

		if err := disk.Put(ctx, "dir//./file.txt", []byte("x"), ContentType("text/plain")); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if err := disk.PutStream(ctx, "dir//stream.txt", strings.NewReader("s")); err != nil {
			t.Fatalf("PutStream = %v", err)
		}
		data, err := disk.Get(ctx, "./dir//file.txt")
		if err != nil || string(data) != "ok" {
			t.Fatalf("Get = %q, %v", data, err)
		}
		rc, err := disk.GetStream(ctx, "dir/file.txt")
		if err != nil {
			t.Fatalf("GetStream = %v", err)
		}
		if _, err := io.ReadAll(rc); err != nil {
			t.Fatalf("read stream = %v", err)
		}
		_ = rc.Close()

		exists, err := disk.Exists(ctx, "a.txt")
		if err != nil || !exists {
			t.Fatalf("Exists = %v, %v", exists, err)
		}
		if info, err := disk.Stat(ctx, "a.txt"); err != nil || info.Size != 7 {
			t.Fatalf("Stat = %+v, %v", info, err)
		}
		if size, err := disk.Size(ctx, "a.txt"); err != nil || size != 7 {
			t.Fatalf("Size = %d, %v", size, err)
		}
		if modified, err := disk.LastModified(ctx, "a.txt"); err != nil || !modified.Equal(time.Unix(100, 0)) {
			t.Fatalf("LastModified = %v, %v", modified, err)
		}
		if err := disk.Delete(ctx, "a.txt"); err != nil {
			t.Fatalf("Delete = %v", err)
		}
		if err := disk.Copy(ctx, "a", "b"); err != nil {
			t.Fatalf("Copy = %v", err)
		}
		if err := disk.Move(ctx, "a", "b"); err != nil {
			t.Fatalf("Move = %v", err)
		}
		if u, err := disk.URL(ctx, "a.txt"); err != nil || u != "https://example.com/a.txt" {
			t.Fatalf("URL = %q, %v", u, err)
		}
		if u, err := disk.TemporaryURL(ctx, "a.txt", time.Minute); err != nil || u != "https://example.com/tmp" {
			t.Fatalf("TemporaryURL = %q, %v", u, err)
		}
		if err := disk.MakeDirectory(ctx, "dir"); err != nil {
			t.Fatalf("MakeDirectory = %v", err)
		}
		if err := disk.DeleteDirectory(ctx, "dir"); err != nil {
			t.Fatalf("DeleteDirectory = %v", err)
		}

		paths, errs := collectSeq(disk.Files(ctx, "dir/"))
		if len(errs) != 0 || strings.Join(paths, ",") != "a.txt,sub/b.txt" {
			t.Fatalf("Files = %v, %v", paths, errs)
		}
		paths, errs = collectSeq(disk.AllFiles(ctx, ""))
		if len(errs) != 0 || strings.Join(paths, ",") != "a.txt,sub/b.txt" {
			t.Fatalf("AllFiles = %v, %v", paths, errs)
		}
		paths, errs = collectSeq(disk.Directories(ctx, "dir"))
		if len(errs) != 0 || strings.Join(paths, ",") != "a.txt,sub/b.txt" {
			t.Fatalf("Directories = %v, %v", paths, errs)
		}

		wantCalls := []string{
			"put:uploads/dir/file.txt",
			"put_stream:uploads/dir/stream.txt",
			"get:uploads/dir/file.txt",
			"get_stream:uploads/dir/file.txt",
			"stat:uploads/a.txt",
			"stat:uploads/a.txt",
			"stat:uploads/a.txt",
			"stat:uploads/a.txt",
			"delete:uploads/a.txt",
			"copy:uploads/a->uploads/b",
			"move:uploads/a->uploads/b",
			"url:uploads/a.txt",
			"temporary_url:uploads/a.txt",
			"make_directory:uploads/dir",
			"delete_directory:uploads/dir",
			"files:uploads/dir",
			"all_files:uploads",
			"directories:uploads/dir",
		}
		calls := stub.snapshot()
		if len(calls) != len(wantCalls) {
			t.Fatalf("driver calls = %v, want %v", calls, wantCalls)
		}
		for i := range wantCalls {
			if calls[i] != wantCalls[i] {
				t.Fatalf("driver call %d = %q, want %q", i, calls[i], wantCalls[i])
			}
		}
	})

	t.Run("empty and slash-only prefix passes paths unchanged", func(t *testing.T) {
		for _, prefix := range []string{"", "/"} {
			stub := &stubDriver{list: []string{"a.txt", "dir/b.txt"}}
			disk := New("d", stub, prefix, discardLogger())
			if _, err := disk.Get(ctx, "a//b"); err != nil {
				t.Fatalf("Get = %v", err)
			}
			paths, errs := collectSeq(disk.Files(ctx, "dir/"))
			if len(errs) != 0 || strings.Join(paths, ",") != "a.txt,dir/b.txt" {
				t.Fatalf("Files = %v, %v", paths, errs)
			}
			calls := stub.snapshot()
			if len(calls) != 2 || calls[0] != "get:a/b" || calls[1] != "files:dir" {
				t.Fatalf("calls = %v", calls)
			}
		}
	})

	t.Run("invalid paths rejected before driver", func(t *testing.T) {
		invalid := []string{"", "../x", "a/../b", "/abs", "a\\b", "a\x00b"}
		for _, p := range invalid {
			operations := []struct {
				name string
				fn   func(*Disk) error
			}{
				{"put", func(d *Disk) error { return d.Put(ctx, p, []byte("x")) }},
				{"put_stream", func(d *Disk) error { return d.PutStream(ctx, p, strings.NewReader("x")) }},
				{"get", func(d *Disk) error { _, err := d.Get(ctx, p); return err }},
				{"get_stream", func(d *Disk) error { _, err := d.GetStream(ctx, p); return err }},
				{"exists", func(d *Disk) error { _, err := d.Exists(ctx, p); return err }},
				{"stat", func(d *Disk) error { _, err := d.Stat(ctx, p); return err }},
				{"size", func(d *Disk) error { _, err := d.Size(ctx, p); return err }},
				{"last_modified", func(d *Disk) error { _, err := d.LastModified(ctx, p); return err }},
				{"delete", func(d *Disk) error { return d.Delete(ctx, p) }},
				{"copy source", func(d *Disk) error { return d.Copy(ctx, p, "ok") }},
				{"copy target", func(d *Disk) error { return d.Copy(ctx, "ok", p) }},
				{"move source", func(d *Disk) error { return d.Move(ctx, p, "ok") }},
				{"move target", func(d *Disk) error { return d.Move(ctx, "ok", p) }},
				{"url", func(d *Disk) error { _, err := d.URL(ctx, p); return err }},
				{"temporary_url", func(d *Disk) error { _, err := d.TemporaryURL(ctx, p, time.Minute); return err }},
				{"make_directory", func(d *Disk) error { return d.MakeDirectory(ctx, p) }},
				{"delete_directory", func(d *Disk) error { return d.DeleteDirectory(ctx, p) }},
			}
			for _, op := range operations {
				stub := &stubDriver{}
				disk := New("d", stub, "pre", discardLogger())
				err := op.fn(disk)
				if !errors.Is(err, ErrInvalidPath) {
					t.Fatalf("%s(%q) error = %v, want ErrInvalidPath", op.name, p, err)
				}
				if calls := stub.snapshot(); len(calls) != 0 {
					t.Fatalf("%s(%q) called driver: %v", op.name, p, calls)
				}
			}

			if p == "" {
				continue
			}
			for _, op := range []struct {
				name string
				list func(*Disk, string) iter.Seq2[string, error]
			}{
				{"files", func(d *Disk, dir string) iter.Seq2[string, error] { return d.Files(ctx, dir) }},
				{"all_files", func(d *Disk, dir string) iter.Seq2[string, error] { return d.AllFiles(ctx, dir) }},
				{"directories", func(d *Disk, dir string) iter.Seq2[string, error] { return d.Directories(ctx, dir) }},
			} {
				stub := &stubDriver{}
				disk := New("d", stub, "pre", discardLogger())
				paths, errs := collectSeq(op.list(disk, p))
				if len(paths) != 0 || len(errs) != 1 || !errors.Is(errs[0], ErrInvalidPath) {
					t.Fatalf("%s(%q) = %v, %v, want single ErrInvalidPath", op.name, p, paths, errs)
				}
				if calls := stub.snapshot(); len(calls) != 0 {
					t.Fatalf("%s(%q) called driver: %v", op.name, p, calls)
				}
			}
		}
	})

	t.Run("empty directory lists root but cannot be created or deleted", func(t *testing.T) {
		stub := &stubDriver{}
		disk := New("d", stub, "pre", discardLogger())
		for _, fn := range []func() ([]string, []error){
			func() ([]string, []error) { return collectSeq(disk.Files(ctx, "")) },
			func() ([]string, []error) { return collectSeq(disk.AllFiles(ctx, "")) },
			func() ([]string, []error) { return collectSeq(disk.Directories(ctx, "")) },
		} {
			paths, errs := fn()
			if len(paths) != 0 || len(errs) != 0 {
				t.Fatalf("list empty dir = %v, %v", paths, errs)
			}
		}
		if err := disk.MakeDirectory(ctx, ""); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("MakeDirectory empty = %v, want ErrInvalidPath", err)
		}
		if err := disk.DeleteDirectory(ctx, ""); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("DeleteDirectory empty = %v, want ErrInvalidPath", err)
		}
		calls := stub.snapshot()
		want := []string{"files:pre", "all_files:pre", "directories:pre"}
		if len(calls) != len(want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
		for i := range want {
			if calls[i] != want[i] {
				t.Fatalf("call %d = %q, want %q", i, calls[i], want[i])
			}
		}
	})

	t.Run("invalid New prefix rejects operations", func(t *testing.T) {
		for _, prefix := range []string{"../escape", "a/../b", "a\\b", "a\x00b"} {
			stub := &stubDriver{}
			disk := New("d", stub, prefix, discardLogger())
			if _, err := disk.Get(ctx, "a.txt"); !errors.Is(err, ErrInvalidPath) {
				t.Fatalf("prefix %q: Get error = %v, want ErrInvalidPath", prefix, err)
			}
			if calls := stub.snapshot(); len(calls) != 0 {
				t.Fatalf("prefix %q called driver: %v", prefix, calls)
			}
		}
	})
}

func logLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	trimmed := strings.TrimSpace(buf.String())
	if trimmed == "" {
		return nil
	}
	var lines []map[string]any
	for _, raw := range strings.Split(trimmed, "\n") {
		var line map[string]any
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("decode log line %q: %v", raw, err)
		}
		lines = append(lines, line)
	}
	return lines
}

func TestLogging(t *testing.T) {
	ctx := t.Context()

	t.Run("logs unexpected errors with component disk op path err and no content", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "blocker"), []byte("x"), 0o600); err != nil {
			t.Fatalf("seed blocker: %v", err)
		}
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		mgr, err := Open(ctx, Config{Disks: []DiskConfig{{Name: "logdisk", Driver: "local", Root: root}}}, nil, logger)
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		t.Cleanup(func() { _ = mgr.Close() })
		disk := mgr.Default()

		const secret = "TOP_SECRET_CONTENT_T40"
		err = disk.Put(ctx, "blocker/child.txt", []byte(secret))
		if err == nil {
			t.Fatal("Put under a file parent succeeded")
		}
		assertErrorContains(t, err, "logdisk", "put", "blocker/child.txt")
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaks file content: %v", err)
		}

		lines := logLines(t, &buf)
		if len(lines) != 1 {
			t.Fatalf("log lines = %d, want 1: %s", len(lines), buf.String())
		}
		line := lines[0]
		if line["level"] != "ERROR" {
			t.Fatalf("level = %v", line["level"])
		}
		if line["component"] != "filesystem" || line["disk"] != "logdisk" ||
			line["op"] != "put" || line["path"] != "blocker/child.txt" {
			t.Fatalf("log attrs = %+v", line)
		}
		if line["err"] == nil || line["err"] == "" {
			t.Fatalf("log err attr missing: %+v", line)
		}
		if strings.Contains(buf.String(), secret) {
			t.Fatal("log leaks file content")
		}

		buf.Reset()
		if _, err := disk.Get(ctx, "missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get missing = %v", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("ErrNotFound was logged: %s", buf.String())
		}

		buf.Reset()
		if _, err := disk.Get(ctx, "../bad"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Get invalid = %v", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("ErrInvalidPath was logged: %s", buf.String())
		}

		buf.Reset()
		if _, err := disk.URL(ctx, "missing.txt"); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("URL without config = %v", err)
		}
		if buf.Len() != 0 {
			t.Fatalf("ErrUnsupported was logged: %s", buf.String())
		}

		buf.Reset()
		if exists, err := disk.Exists(ctx, "missing.txt"); err != nil || exists {
			t.Fatalf("Exists missing = %v, %v", exists, err)
		}
		if buf.Len() != 0 {
			t.Fatalf("Exists missing was logged: %s", buf.String())
		}
	})

	t.Run("driver errors are logged once", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))
		stub := &stubDriver{getErr: errors.New("boom")}
		disk := New("stubdisk", stub, "", logger)
		if _, err := disk.Get(ctx, "a.txt"); err == nil {
			t.Fatal("Get succeeded, want error")
		}
		lines := logLines(t, &buf)
		if len(lines) != 1 {
			t.Fatalf("log lines = %d, want 1: %s", len(lines), buf.String())
		}
		if lines[0]["component"] != "filesystem" || lines[0]["disk"] != "stubdisk" || lines[0]["op"] != "get" {
			t.Fatalf("log attrs = %+v", lines[0])
		}
	})

	t.Run("nil logger falls back to slog.Default", func(t *testing.T) {
		var buf bytes.Buffer
		old := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
		t.Cleanup(func() { slog.SetDefault(old) })

		stub := &stubDriver{getErr: errors.New("boom")}
		disk := New("nil-log", stub, "", nil)
		if _, err := disk.Get(ctx, "x"); err == nil {
			t.Fatal("Get succeeded, want error")
		}
		lines := logLines(t, &buf)
		if len(lines) != 1 {
			t.Fatalf("log lines = %d, want 1: %s", len(lines), buf.String())
		}
		line := lines[0]
		if line["component"] != "filesystem" || line["disk"] != "nil-log" ||
			line["op"] != "get" || line["path"] != "x" {
			t.Fatalf("log attrs = %+v", line)
		}
	})
}
