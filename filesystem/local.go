package filesystem

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func init() {
	if err := registerBuiltinDriver("local", newLocal); err != nil {
		panic(err)
	}
}

type localDriver struct {
	root string
	url  string
}

func newLocal(dc DriverContext) (Driver, error) {
	root := dc.Disk.Root
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("filesystem: local: root must not be empty")
	}
	info, err := os.Stat(root)
	switch {
	case err == nil:
		if !info.IsDir() {
			return nil, fmt.Errorf("filesystem: local: root %q is not a directory", root)
		}
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(root, 0o755); err != nil {
			return nil, fmt.Errorf("filesystem: local: create root %q: %w", root, err)
		}
	default:
		return nil, fmt.Errorf("filesystem: local: stat root %q: %w", root, err)
	}
	return &localDriver{root: root, url: dc.Disk.URL}, nil
}

func (l *localDriver) path(p string) (string, error) {
	cleaned, err := normalizePath(p, false)
	if err != nil {
		return "", err
	}
	return filepath.Join(l.root, filepath.FromSlash(cleaned)), nil
}

func (l *localDriver) dirPath(p string) (string, error) {
	if p == "" {
		return l.root, nil
	}
	cleaned, err := normalizePath(p, false)
	if err != nil {
		return "", err
	}
	return filepath.Join(l.root, filepath.FromSlash(cleaned)), nil
}

func localError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

func (l *localDriver) writeAtomic(target string, write func(*os.File) error) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".filesystem-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	removeTemp := func() {
		_ = os.Remove(tmpName)
	}
	if err := write(tmp); err != nil {
		_ = tmp.Close()
		removeTemp()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		removeTemp()
		return err
	}
	if err := tmp.Close(); err != nil {
		removeTemp()
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		removeTemp()
		return err
	}
	return nil
}

func (l *localDriver) Put(ctx context.Context, p string, data []byte, opts PutOptions) error {
	target, err := l.path(p)
	if err != nil {
		return err
	}
	return l.writeAtomic(target, func(f *os.File) error {
		_, err := f.Write(data)
		return err
	})
}

func (l *localDriver) PutStream(ctx context.Context, p string, r io.Reader, opts PutOptions) error {
	target, err := l.path(p)
	if err != nil {
		return err
	}
	return l.writeAtomic(target, func(f *os.File) error {
		_, err := io.Copy(f, r)
		return err
	})
}

func (l *localDriver) Get(ctx context.Context, p string) ([]byte, error) {
	target, err := l.path(p)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return nil, localError(err)
	}
	return data, nil
}

func (l *localDriver) GetStream(ctx context.Context, p string) (io.ReadCloser, error) {
	target, err := l.path(p)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, localError(err)
	}
	return f, nil
}

func (l *localDriver) Stat(ctx context.Context, p string) (FileInfo, error) {
	target, err := l.path(p)
	if err != nil {
		return FileInfo{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return FileInfo{}, localError(err)
	}
	return FileInfo{
		Size:         info.Size(),
		LastModified: info.ModTime(),
		IsDir:        info.IsDir(),
	}, nil
}

func (l *localDriver) Delete(ctx context.Context, p string) error {
	target, err := l.path(p)
	if err != nil {
		return err
	}
	info, err := os.Stat(target)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("filesystem: local: %q is a directory", p)
	}
	if err := os.Remove(target); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return nil
}

func (l *localDriver) Copy(ctx context.Context, from, to string) error {
	src, err := l.path(from)
	if err != nil {
		return err
	}
	dst, err := l.path(to)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return localError(err)
	}
	return l.writeAtomic(dst, func(f *os.File) error {
		_, err := f.Write(data)
		return err
	})
}

func (l *localDriver) Move(ctx context.Context, from, to string) error {
	src, err := l.path(from)
	if err != nil {
		return err
	}
	dst, err := l.path(to)
	if err != nil {
		return err
	}
	if _, err := os.Stat(src); err != nil {
		return localError(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		return localError(err)
	}
	return nil
}

func (l *localDriver) URL(ctx context.Context, p string) (string, error) {
	if _, err := l.path(p); err != nil {
		return "", err
	}
	if l.url == "" {
		return "", fmt.Errorf("%w: local disk URL is not configured", ErrUnsupported)
	}
	return strings.TrimRight(l.url, "/") + "/" + escapePathSegments(p), nil
}

func (l *localDriver) TemporaryURL(ctx context.Context, p string, ttl time.Duration) (string, error) {
	if _, err := l.path(p); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%w: local disk does not support temporary URLs", ErrUnsupported)
}

func (l *localDriver) Files(ctx context.Context, directory string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		l.listDirect(ctx, directory, false, yield)
	}
}

func (l *localDriver) Directories(ctx context.Context, directory string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		l.listDirect(ctx, directory, true, yield)
	}
}

func (l *localDriver) listDirect(ctx context.Context, directory string, wantDirs bool, yield func(string, error) bool) {
	if err := ctx.Err(); err != nil {
		yield("", err)
		return
	}
	dirPath, err := l.dirPath(directory)
	if err != nil {
		yield("", err)
		return
	}
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		yield("", err)
		return
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			yield("", err)
			return
		}
		if entry.IsDir() != wantDirs {
			continue
		}
		if !yield(joinStoragePath(directory, entry.Name()), nil) {
			return
		}
	}
	if err := ctx.Err(); err != nil {
		yield("", err)
	}
}

func (l *localDriver) AllFiles(ctx context.Context, directory string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		l.walkFiles(ctx, directory, yield)
	}
}

func (l *localDriver) walkFiles(ctx context.Context, directory string, yield func(string, error) bool) bool {
	if err := ctx.Err(); err != nil {
		yield("", err)
		return false
	}
	dirPath, err := l.dirPath(directory)
	if err != nil {
		yield("", err)
		return false
	}
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true
		}
		yield("", err)
		return false
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			yield("", err)
			return false
		}
		child := joinStoragePath(directory, entry.Name())
		if entry.IsDir() {
			if !l.walkFiles(ctx, child, yield) {
				return false
			}
			continue
		}
		if !yield(child, nil) {
			return false
		}
	}
	if err := ctx.Err(); err != nil {
		yield("", err)
		return false
	}
	return true
}

func (l *localDriver) MakeDirectory(ctx context.Context, p string) error {
	target, err := l.path(p)
	if err != nil {
		return err
	}
	info, err := os.Stat(target)
	if err == nil {
		if info.IsDir() {
			return nil
		}
		return fmt.Errorf("filesystem: local: %q already exists and is not a directory", p)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.MkdirAll(target, 0o755)
}

func (l *localDriver) DeleteDirectory(ctx context.Context, p string) error {
	if p == "" {
		return fmt.Errorf("%w: disk root cannot be deleted", ErrInvalidPath)
	}
	target, err := l.path(p)
	if err != nil {
		return err
	}
	return os.RemoveAll(target)
}

func joinStoragePath(dir, name string) string {
	if dir == "" {
		return name
	}
	return strings.TrimSuffix(dir, "/") + "/" + name
}

func escapePathSegments(p string) string {
	segments := strings.Split(p, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}
