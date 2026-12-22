package cache

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
)

const (
	fileRecordMagic      = "CFS1"
	fileRecordHeaderSize = 4 + 4 + 8
	maxFileRecordKeyLen  = 1 << 20
)

func init() {
	if err := registerBuiltinDriver("file", func(dc DriverContext) (Store, error) {
		dir := dc.Config.FilePath
		if dir == "" {
			dir = defaultFilePath
		}
		return NewFile(dir)
	}); err != nil {
		panic(err)
	}
}

// FileStore persists each cache entry as one file in a directory. Writes use a
// temporary file plus rename under a global file lock.
type FileStore struct {
	root string
	lock *flock.Flock
	mu   sync.Mutex
}

// NewFile creates the cache directory if needed and returns a FileStore rooted
// there.
func NewFile(dir string) (*FileStore, error) {
	if dir == "" {
		return nil, errors.New("cache: file cache directory must not be empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("cache: create file cache directory: %w", err)
	}
	return &FileStore{
		root: dir,
		lock: flock.New(filepath.Join(dir, ".lock")),
	}, nil
}

type fileRecord struct {
	key       string
	expiresAt time.Time
	value     []byte
}

func (s *FileStore) filePath(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(s.root, hex.EncodeToString(sum[:]))
}

func encodeFileRecord(key string, expiresAt time.Time, value []byte) []byte {
	data := make([]byte, fileRecordHeaderSize+len(key)+len(value))
	copy(data[0:4], fileRecordMagic)
	binary.BigEndian.PutUint32(data[4:8], uint32(len(key)))
	var expiresNano int64
	if !expiresAt.IsZero() {
		expiresNano = expiresAt.UnixNano()
	}
	binary.BigEndian.PutUint64(data[8:16], uint64(expiresNano))
	copy(data[fileRecordHeaderSize:], key)
	copy(data[fileRecordHeaderSize+len(key):], value)
	return data
}

func readFileRecord(path string, withValue bool) (fileRecord, error) {
	file, err := os.Open(path)
	if err != nil {
		return fileRecord{}, err
	}
	defer file.Close()

	var header [fileRecordHeaderSize]byte
	if _, err := io.ReadFull(file, header[:]); err != nil {
		return fileRecord{}, corruptFileError(path, err)
	}
	if string(header[0:4]) != fileRecordMagic {
		return fileRecord{}, corruptFileError(path, errors.New("invalid magic"))
	}
	keyLen := binary.BigEndian.Uint32(header[4:8])
	if keyLen > maxFileRecordKeyLen {
		return fileRecord{}, corruptFileError(path, errors.New("key too large"))
	}
	expiresNano := int64(binary.BigEndian.Uint64(header[8:16]))
	keyBytes := make([]byte, keyLen)
	if _, err := io.ReadFull(file, keyBytes); err != nil {
		return fileRecord{}, corruptFileError(path, err)
	}
	record := fileRecord{key: string(keyBytes)}
	if expiresNano != 0 {
		record.expiresAt = time.Unix(0, expiresNano)
	}
	if withValue {
		value, err := io.ReadAll(file)
		if err != nil {
			return fileRecord{}, corruptFileError(path, err)
		}
		record.value = value
	}
	return record, nil
}

func corruptFileError(path string, err error) error {
	return fmt.Errorf("cache: corrupt file cache %s: %w", filepath.Base(path), err)
}

func fileExpired(expiresAt, now time.Time) bool {
	return !expiresAt.IsZero() && !now.Before(expiresAt)
}

func (s *FileStore) withLock(ctx context.Context, fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	locked, err := s.lock.TryLockContext(ctx, 10*time.Millisecond)
	if err != nil {
		return fmt.Errorf("cache: acquire file lock: %w", err)
	}
	if !locked {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("cache: acquire file lock: %w", err)
		}
		return errors.New("cache: acquire file lock failed")
	}
	defer func() { _ = s.lock.Unlock() }()
	return fn()
}

func (s *FileStore) writeRecord(key string, value []byte, expiresAt time.Time) error {
	target := s.filePath(key)
	data := encodeFileRecord(key, expiresAt, value)

	tmp, err := os.CreateTemp(s.root, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (s *FileStore) Get(ctx context.Context, key string) ([]byte, bool, error) {
	path := s.filePath(key)

	record, err := readFileRecord(path, true)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if !fileExpired(record.expiresAt, time.Now()) {
		return record.value, true, nil
	}

	var value []byte
	var found bool
	err = s.withLock(ctx, func() error {
		record, err := readFileRecord(path, true)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if fileExpired(record.expiresAt, time.Now()) {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}
		value = record.value
		found = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}
	return value, true, nil
}

func (s *FileStore) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return s.withLock(ctx, func() error {
		var expiresAt time.Time
		if ttl > 0 {
			expiresAt = time.Now().Add(ttl)
		}
		return s.writeRecord(key, value, expiresAt)
	})
}

func (s *FileStore) Delete(ctx context.Context, key string) error {
	return s.withLock(ctx, func() error {
		err := os.Remove(s.filePath(key))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	})
}

func (s *FileStore) Pull(ctx context.Context, key string) ([]byte, bool, error) {
	path := s.filePath(key)
	var value []byte
	var found bool
	err := s.withLock(ctx, func() error {
		record, err := readFileRecord(path, true)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if fileExpired(record.expiresAt, time.Now()) {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		value = record.value
		found = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}
	return value, true, nil
}

func (s *FileStore) Increment(ctx context.Context, key string, delta int64, ttl time.Duration) (int64, error) {
	var result int64
	err := s.withLock(ctx, func() error {
		path := s.filePath(key)
		now := time.Now()
		var current int64
		var expiresAt time.Time

		record, err := readFileRecord(path, true)
		switch {
		case err == nil:
			if fileExpired(record.expiresAt, now) {
				if ttl > 0 {
					expiresAt = now.Add(ttl)
				}
			} else {
				parsed, parseErr := strconv.ParseInt(string(record.value), 10, 64)
				if parseErr != nil {
					return fmt.Errorf("%w: %v", ErrInvalidCounter, parseErr)
				}
				current = parsed
				expiresAt = record.expiresAt
			}
		case errors.Is(err, fs.ErrNotExist):
			if ttl > 0 {
				expiresAt = now.Add(ttl)
			}
		default:
			return err
		}

		if (delta > 0 && current > math.MaxInt64-delta) || (delta < 0 && current < math.MinInt64-delta) {
			return fmt.Errorf("%w: int64 overflow", ErrInvalidCounter)
		}
		next := current + delta
		if err := s.writeRecord(key, []byte(strconv.FormatInt(next, 10)), expiresAt); err != nil {
			return err
		}
		result = next
		return nil
	})
	if err != nil {
		return 0, err
	}
	return result, nil
}

func (s *FileStore) ClearPrefix(ctx context.Context, prefix string) error {
	return s.withLock(ctx, func() error {
		entries, err := os.ReadDir(s.root)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !isCacheFileName(name) {
				continue
			}
			path := filepath.Join(s.root, name)
			record, err := readFileRecord(path, false)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					continue
				}
				return err
			}
			if !strings.HasPrefix(record.key, prefix) {
				continue
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		return nil
	})
}

func isCacheFileName(name string) bool {
	if len(name) != 64 {
		return false
	}
	for _, char := range name {
		switch {
		case char >= '0' && char <= '9':
		case char >= 'a' && char <= 'f':
		default:
			return false
		}
	}
	return true
}
