package filesystem

import (
	"context"
	"io"
	"iter"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

type stubDriver struct {
	mu    sync.Mutex
	calls []string

	list    []string
	listErr error

	statInfo FileInfo
	statErr  error

	getData []byte
	getErr  error

	putErr       error
	putStreamErr error
	url          string
	urlErr       error
	tempURL      string
	tempURLErr   error
	deleteErr    error
	copyErr      error
	moveErr      error
	makeDirErr   error
	deleteDirErr error
}

func (s *stubDriver) record(call string) {
	s.mu.Lock()
	s.calls = append(s.calls, call)
	s.mu.Unlock()
}

func (s *stubDriver) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

func (s *stubDriver) Put(ctx context.Context, path string, data []byte, opts PutOptions) error {
	s.record("put:" + path)
	return s.putErr
}

func (s *stubDriver) PutStream(ctx context.Context, path string, r io.Reader, opts PutOptions) error {
	s.record("put_stream:" + path)
	return s.putStreamErr
}

func (s *stubDriver) Get(ctx context.Context, path string) ([]byte, error) {
	s.record("get:" + path)
	return s.getData, s.getErr
}

func (s *stubDriver) GetStream(ctx context.Context, path string) (io.ReadCloser, error) {
	s.record("get_stream:" + path)
	if s.getErr != nil {
		return nil, s.getErr
	}
	return io.NopCloser(strings.NewReader(string(s.getData))), nil
}

func (s *stubDriver) Stat(ctx context.Context, path string) (FileInfo, error) {
	s.record("stat:" + path)
	return s.statInfo, s.statErr
}

func (s *stubDriver) Delete(ctx context.Context, path string) error {
	s.record("delete:" + path)
	return s.deleteErr
}

func (s *stubDriver) Copy(ctx context.Context, from, to string) error {
	s.record("copy:" + from + "->" + to)
	return s.copyErr
}

func (s *stubDriver) Move(ctx context.Context, from, to string) error {
	s.record("move:" + from + "->" + to)
	return s.moveErr
}

func (s *stubDriver) URL(ctx context.Context, path string) (string, error) {
	s.record("url:" + path)
	return s.url, s.urlErr
}

func (s *stubDriver) TemporaryURL(ctx context.Context, path string, ttl time.Duration) (string, error) {
	s.record("temporary_url:" + path)
	return s.tempURL, s.tempURLErr
}

func (s *stubDriver) Files(ctx context.Context, directory string) iter.Seq2[string, error] {
	return s.listSeq("files", directory)
}

func (s *stubDriver) AllFiles(ctx context.Context, directory string) iter.Seq2[string, error] {
	return s.listSeq("all_files", directory)
}

func (s *stubDriver) Directories(ctx context.Context, directory string) iter.Seq2[string, error] {
	return s.listSeq("directories", directory)
}

func (s *stubDriver) listSeq(op, directory string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		s.record(op + ":" + directory)
		if s.listErr != nil {
			yield("", s.listErr)
			return
		}
		for _, p := range s.list {
			if !yield(p, nil) {
				return
			}
		}
	}
}

func (s *stubDriver) MakeDirectory(ctx context.Context, path string) error {
	s.record("make_directory:" + path)
	return s.makeDirErr
}

func (s *stubDriver) DeleteDirectory(ctx context.Context, path string) error {
	s.record("delete_directory:" + path)
	return s.deleteDirErr
}

type closeTrackingDriver struct {
	stubDriver

	mu         sync.Mutex
	name       string
	closeLog   *[]string
	closeCalls int
	closeErr   error
}

func (d *closeTrackingDriver) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closeCalls++
	if d.closeLog != nil {
		*d.closeLog = append(*d.closeLog, d.name)
	}
	return d.closeErr
}

func (d *closeTrackingDriver) callsToClose() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closeCalls
}

func filesystemTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()

	type savedValue struct {
		value string
		set   bool
	}
	keys := make(map[string]struct{})
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "FILESYSTEM_") {
			keys[key] = struct{}{}
		}
	}
	for key := range values {
		keys[key] = struct{}{}
	}

	saved := make(map[string]savedValue, len(keys))
	for key := range keys {
		value, ok := os.LookupEnv(key)
		saved[key] = savedValue{value: value, set: ok}
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
	t.Cleanup(func() {
		for key, original := range saved {
			if original.set {
				_ = os.Setenv(key, original.value)
			} else {
				_ = os.Unsetenv(key)
			}
		}
	})

	for key, value := range values {
		if err := os.Setenv(key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	return config.NewEnv(t.TempDir() + "/missing.env")
}

func discardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func deleteTestDriver(name string) {
	normalized := normalizeDriverName(name)
	driversMu.Lock()
	delete(drivers, normalized)
	driversMu.Unlock()
}

func registerTestDriver(t *testing.T, name string, factory DriverFactory) {
	t.Helper()
	if err := RegisterDriver(name, factory); err != nil {
		t.Fatalf("RegisterDriver(%q) = %v", name, err)
	}
	t.Cleanup(func() { deleteTestDriver(name) })
}

func assertErrorContains(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("error %q does not contain %q", err, part)
		}
	}
}
