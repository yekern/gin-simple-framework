package filesystem

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	pathpkg "path"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

var (
	// ErrNotFound is returned when a file or directory does not exist.
	ErrNotFound = errors.New("filesystem: not found")
	// ErrUnsupported is returned when the driver or configuration does not
	// support an operation.
	ErrUnsupported = errors.New("filesystem: unsupported")
	// ErrInvalidPath is returned when a path is empty, absolute, contains
	// "..", a backslash, or NUL.
	ErrInvalidPath = errors.New("filesystem: invalid path")
)

// PutOptions configures write operations.
type PutOptions struct {
	ContentType string // optional MIME type; drivers may ignore it
}

// PutOption customizes PutOptions.
type PutOption func(*PutOptions)

// ContentType sets the content type passed to drivers that support it.
func ContentType(value string) PutOption {
	return func(opts *PutOptions) {
		opts.ContentType = value
	}
}

// FileInfo describes a stored file or directory.
type FileInfo struct {
	Size         int64
	LastModified time.Time
	ContentType  string
	IsDir        bool
}

// Driver is the contract implemented by storage backends. Paths passed to
// drivers include the Disk prefix and are relative to the storage root.
type Driver interface {
	Put(ctx context.Context, path string, data []byte, opts PutOptions) error
	PutStream(ctx context.Context, path string, r io.Reader, opts PutOptions) error
	Get(ctx context.Context, path string) ([]byte, error)
	GetStream(ctx context.Context, path string) (io.ReadCloser, error)
	Stat(ctx context.Context, path string) (FileInfo, error)
	Delete(ctx context.Context, path string) error
	Copy(ctx context.Context, from, to string) error
	Move(ctx context.Context, from, to string) error
	URL(ctx context.Context, path string) (string, error)
	TemporaryURL(ctx context.Context, path string, ttl time.Duration) (string, error)
	Files(ctx context.Context, directory string) iter.Seq2[string, error]
	AllFiles(ctx context.Context, directory string) iter.Seq2[string, error]
	Directories(ctx context.Context, directory string) iter.Seq2[string, error]
	MakeDirectory(ctx context.Context, path string) error
	DeleteDirectory(ctx context.Context, path string) error
}

// DriverContext is passed to a DriverFactory when Open creates a disk.
type DriverContext struct {
	Env    *config.Env
	Disk   DiskConfig
	Logger *slog.Logger
}

// DriverFactory builds a Driver for a disk.
type DriverFactory func(DriverContext) (Driver, error)

var (
	driversMu         sync.RWMutex
	drivers           = make(map[string]DriverFactory)
	builtinDriverName = map[string]struct{}{"local": {}, "s3": {}}
	namePattern       = regexp.MustCompile(`^[a-z0-9_]+$`)
)

func normalizeDriverName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// RegisterDriver registers a custom filesystem driver. Names are matched
// case-insensitively after trimming, must match [a-z0-9_]+, and cannot be
// empty, duplicated, or shadow a built-in driver.
func RegisterDriver(name string, factory DriverFactory) error {
	normalized := normalizeDriverName(name)
	if normalized == "" {
		return errors.New("filesystem: driver name must not be empty")
	}
	if !namePattern.MatchString(normalized) {
		return fmt.Errorf("filesystem: invalid driver name %q", name)
	}
	if factory == nil {
		return fmt.Errorf("filesystem: driver %q factory must not be nil", normalized)
	}

	driversMu.Lock()
	defer driversMu.Unlock()
	if _, reserved := builtinDriverName[normalized]; reserved {
		return fmt.Errorf("filesystem: driver %q is built in", normalized)
	}
	if _, exists := drivers[normalized]; exists {
		return fmt.Errorf("filesystem: driver %q is already registered", normalized)
	}
	drivers[normalized] = factory
	return nil
}

func registerBuiltinDriver(name string, factory DriverFactory) error {
	driversMu.Lock()
	defer driversMu.Unlock()
	if _, exists := drivers[name]; exists {
		return fmt.Errorf("filesystem: driver %q is already registered", name)
	}
	drivers[name] = factory
	return nil
}

func lookupDriver(name string) (DriverFactory, bool) {
	driversMu.RLock()
	defer driversMu.RUnlock()
	factory, ok := drivers[name]
	return factory, ok
}

type managedDriver struct {
	name   string
	driver Driver
}

// Manager owns all opened disks. It is safe for concurrent use.
type Manager struct {
	disks   map[string]*Disk
	order   []string
	drivers []managedDriver
	logger  *slog.Logger

	mu     sync.Mutex
	closed bool
}

// Open validates cfg and creates every disk in configuration order. The first
// disk is the default. If any disk fails to open, already-created drivers that
// implement io.Closer are closed in reverse creation order and the cleanup
// errors are joined with the open error.
func Open(ctx context.Context, cfg Config, env *config.Env, logger *slog.Logger) (*Manager, error) {
	if len(cfg.Disks) == 0 {
		return nil, errors.New("filesystem: at least one disk is required")
	}
	if logger == nil {
		logger = slog.Default()
	}

	mgr := &Manager{
		disks:  make(map[string]*Disk, len(cfg.Disks)),
		order:  make([]string, 0, len(cfg.Disks)),
		logger: logger,
	}
	seen := make(map[string]struct{}, len(cfg.Disks))

	for _, diskCfg := range cfg.Disks {
		name := diskCfg.Name
		if name == "" {
			return nil, joinOpenError(errors.New("filesystem: disk name must not be empty"), mgr.closeDrivers())
		}
		if !namePattern.MatchString(name) {
			return nil, joinOpenError(fmt.Errorf("filesystem: invalid disk name %q", name), mgr.closeDrivers())
		}
		if _, duplicate := seen[name]; duplicate {
			return nil, joinOpenError(fmt.Errorf("filesystem: duplicate disk name %q", name), mgr.closeDrivers())
		}
		seen[name] = struct{}{}

		driverName := normalizeDriverName(diskCfg.Driver)
		if driverName == "" {
			return nil, joinOpenError(fmt.Errorf("filesystem: disk %q: driver must not be empty", name), mgr.closeDrivers())
		}
		if !namePattern.MatchString(driverName) {
			return nil, joinOpenError(fmt.Errorf("filesystem: disk %q: invalid driver name %q", name, diskCfg.Driver), mgr.closeDrivers())
		}
		factory, ok := lookupDriver(driverName)
		if !ok {
			return nil, joinOpenError(fmt.Errorf("filesystem: disk %q: driver %q is not registered", name, driverName), mgr.closeDrivers())
		}
		prefix, err := normalizePrefix(diskCfg.Prefix)
		if err != nil {
			return nil, joinOpenError(fmt.Errorf("filesystem: disk %q: %w", name, err), mgr.closeDrivers())
		}

		resolved := diskCfg
		resolved.Name = name
		resolved.Driver = driverName
		resolved.Prefix = prefix

		driver, err := factory(DriverContext{Env: env, Disk: resolved, Logger: logger})
		if err != nil {
			return nil, joinOpenError(fmt.Errorf("filesystem: disk %q: %w", name, err), mgr.closeDrivers())
		}
		if driver == nil {
			return nil, joinOpenError(fmt.Errorf("filesystem: disk %q: driver %q returned nil", name, driverName), mgr.closeDrivers())
		}

		mgr.drivers = append(mgr.drivers, managedDriver{name: name, driver: driver})
		mgr.disks[name] = New(name, driver, prefix, logger)
		mgr.order = append(mgr.order, name)
	}
	return mgr, nil
}

// Default returns the first configured disk.
func (m *Manager) Default() *Disk {
	if len(m.order) == 0 {
		return nil
	}
	return m.disks[m.order[0]]
}

// Disk returns the disk with the given name.
func (m *Manager) Disk(name string) (*Disk, error) {
	disk, ok := m.disks[name]
	if !ok {
		return nil, fmt.Errorf("filesystem: unknown disk %q", name)
	}
	return disk, nil
}

// Names returns all disk names in configuration order.
func (m *Manager) Names() []string {
	return append([]string(nil), m.order...)
}

// Close closes every driver that implements io.Closer. It is idempotent and
// joins all close errors.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	return m.closeDrivers()
}

func (m *Manager) closeDrivers() error {
	var errs []error
	for i := len(m.drivers) - 1; i >= 0; i-- {
		entry := m.drivers[i]
		closer, ok := entry.driver.(io.Closer)
		if !ok {
			continue
		}
		if err := closer.Close(); err != nil {
			errs = append(errs, fmt.Errorf("filesystem: disk %q: close: %w", entry.name, err))
		}
	}
	m.drivers = nil
	return errors.Join(errs...)
}

func joinOpenError(openErr, closeErr error) error {
	if closeErr == nil {
		return openErr
	}
	return errors.Join(openErr, closeErr)
}

// Disk wraps a Driver with path validation, prefixing, and error logging.
type Disk struct {
	name   string
	driver Driver
	prefix string
	logger *slog.Logger
}

// New creates a Disk around an explicit Driver. The prefix is normalized like
// other paths; a nil logger uses slog.Default.
func New(name string, driver Driver, prefix string, logger *slog.Logger) *Disk {
	normalized, err := normalizePrefix(prefix)
	if err != nil {
		// New cannot return an error; keep the best-effort value so every
		// operation rejects the invalid full path instead of escaping root.
		normalized = strings.Trim(prefix, "/")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Disk{
		name:   name,
		driver: driver,
		prefix: normalized,
		logger: logger.With("component", "filesystem"),
	}
}

// Name returns the disk name.
func (d *Disk) Name() string {
	return d.name
}

// Put stores data at path and atomically replaces any existing file.
func (d *Disk) Put(ctx context.Context, path string, data []byte, opts ...PutOption) error {
	full, err := d.fullFilePath(path)
	if err != nil {
		return d.fail("put", path, err)
	}
	var options PutOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	if err := d.driver.Put(ctx, full, data, options); err != nil {
		return d.fail("put", path, err)
	}
	return nil
}

// PutStream streams r into path and atomically replaces any existing file.
func (d *Disk) PutStream(ctx context.Context, path string, r io.Reader, opts ...PutOption) error {
	full, err := d.fullFilePath(path)
	if err != nil {
		return d.fail("put_stream", path, err)
	}
	var options PutOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	if err := d.driver.PutStream(ctx, full, r, options); err != nil {
		return d.fail("put_stream", path, err)
	}
	return nil
}

// Get returns the full contents of path.
func (d *Disk) Get(ctx context.Context, path string) ([]byte, error) {
	full, err := d.fullFilePath(path)
	if err != nil {
		return nil, d.fail("get", path, err)
	}
	data, err := d.driver.Get(ctx, full)
	if err != nil {
		return nil, d.fail("get", path, err)
	}
	return data, nil
}

// GetStream opens path for streaming reads. The caller owns the returned
// ReadCloser and must close it.
func (d *Disk) GetStream(ctx context.Context, path string) (io.ReadCloser, error) {
	full, err := d.fullFilePath(path)
	if err != nil {
		return nil, d.fail("get_stream", path, err)
	}
	rc, err := d.driver.GetStream(ctx, full)
	if err != nil {
		return nil, d.fail("get_stream", path, err)
	}
	return rc, nil
}

// Exists reports whether path exists. ErrNotFound becomes (false, nil).
func (d *Disk) Exists(ctx context.Context, path string) (bool, error) {
	full, err := d.fullFilePath(path)
	if err != nil {
		return false, d.fail("exists", path, err)
	}
	if _, err := d.driver.Stat(ctx, full); err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, d.fail("exists", path, err)
	}
	return true, nil
}

// Stat returns metadata for path.
func (d *Disk) Stat(ctx context.Context, path string) (FileInfo, error) {
	return d.stat(ctx, "stat", path)
}

// Size returns the size of path in bytes.
func (d *Disk) Size(ctx context.Context, path string) (int64, error) {
	info, err := d.stat(ctx, "size", path)
	if err != nil {
		return 0, err
	}
	return info.Size, nil
}

// LastModified returns the last modification time of path.
func (d *Disk) LastModified(ctx context.Context, path string) (time.Time, error) {
	info, err := d.stat(ctx, "last_modified", path)
	if err != nil {
		return time.Time{}, err
	}
	return info.LastModified, nil
}

func (d *Disk) stat(ctx context.Context, op, path string) (FileInfo, error) {
	full, err := d.fullFilePath(path)
	if err != nil {
		return FileInfo{}, d.fail(op, path, err)
	}
	info, err := d.driver.Stat(ctx, full)
	if err != nil {
		return FileInfo{}, d.fail(op, path, err)
	}
	return info, nil
}

// Delete removes the file at path. Missing files are ignored.
func (d *Disk) Delete(ctx context.Context, path string) error {
	full, err := d.fullFilePath(path)
	if err != nil {
		return d.fail("delete", path, err)
	}
	if err := d.driver.Delete(ctx, full); err != nil {
		return d.fail("delete", path, err)
	}
	return nil
}

// Copy copies from to to within the same disk.
func (d *Disk) Copy(ctx context.Context, from, to string) error {
	fullFrom, err := d.fullFilePath(from)
	if err != nil {
		return d.fail("copy", from, err)
	}
	fullTo, err := d.fullFilePath(to)
	if err != nil {
		return d.fail("copy", to, err)
	}
	if err := d.driver.Copy(ctx, fullFrom, fullTo); err != nil {
		return d.fail("copy", from+" -> "+to, err)
	}
	return nil
}

// Move moves from to to within the same disk.
func (d *Disk) Move(ctx context.Context, from, to string) error {
	fullFrom, err := d.fullFilePath(from)
	if err != nil {
		return d.fail("move", from, err)
	}
	fullTo, err := d.fullFilePath(to)
	if err != nil {
		return d.fail("move", to, err)
	}
	if err := d.driver.Move(ctx, fullFrom, fullTo); err != nil {
		return d.fail("move", from+" -> "+to, err)
	}
	return nil
}

// URL returns a public URL for path without checking whether it exists.
func (d *Disk) URL(ctx context.Context, path string) (string, error) {
	full, err := d.fullFilePath(path)
	if err != nil {
		return "", d.fail("url", path, err)
	}
	u, err := d.driver.URL(ctx, full)
	if err != nil {
		return "", d.fail("url", path, err)
	}
	return u, nil
}

// TemporaryURL returns a temporary signed URL for path.
func (d *Disk) TemporaryURL(ctx context.Context, path string, ttl time.Duration) (string, error) {
	full, err := d.fullFilePath(path)
	if err != nil {
		return "", d.fail("temporary_url", path, err)
	}
	u, err := d.driver.TemporaryURL(ctx, full, ttl)
	if err != nil {
		return "", d.fail("temporary_url", path, err)
	}
	return u, nil
}

// Files lists direct child files under directory with the Disk prefix removed.
func (d *Disk) Files(ctx context.Context, directory string) iter.Seq2[string, error] {
	return d.list(ctx, "files", directory, d.driver.Files)
}

// AllFiles lists all files recursively under directory with the Disk prefix
// removed.
func (d *Disk) AllFiles(ctx context.Context, directory string) iter.Seq2[string, error] {
	return d.list(ctx, "all_files", directory, d.driver.AllFiles)
}

// Directories lists direct child directories under directory with the Disk
// prefix removed.
func (d *Disk) Directories(ctx context.Context, directory string) iter.Seq2[string, error] {
	return d.list(ctx, "directories", directory, d.driver.Directories)
}

type listFunc func(context.Context, string) iter.Seq2[string, error]

func (d *Disk) list(ctx context.Context, op, directory string, fn listFunc) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		_, fullDir, err := d.fullDirPath(directory)
		if err != nil {
			yield("", d.fail(op, directory, err))
			return
		}
		for path, itemErr := range fn(ctx, fullDir) {
			if itemErr != nil {
				failPath := directory
				if path != "" {
					failPath = stripPrefix(d.prefix, path)
				}
				if !yield("", d.fail(op, failPath, itemErr)) {
					return
				}
				continue
			}
			if !yield(stripPrefix(d.prefix, path), nil) {
				return
			}
		}
	}
}

// MakeDirectory creates path and any missing parents. Empty paths are invalid.
func (d *Disk) MakeDirectory(ctx context.Context, path string) error {
	full, err := d.fullFilePath(path)
	if err != nil {
		return d.fail("make_directory", path, err)
	}
	if err := d.driver.MakeDirectory(ctx, full); err != nil {
		return d.fail("make_directory", path, err)
	}
	return nil
}

// DeleteDirectory removes path recursively. Missing paths are ignored; the
// disk root (empty path) cannot be deleted.
func (d *Disk) DeleteDirectory(ctx context.Context, path string) error {
	full, err := d.fullFilePath(path)
	if err != nil {
		return d.fail("delete_directory", path, err)
	}
	if err := d.driver.DeleteDirectory(ctx, full); err != nil {
		return d.fail("delete_directory", path, err)
	}
	return nil
}

func (d *Disk) fail(op, path string, err error) error {
	if err == nil {
		return nil
	}
	wrapped := fmt.Errorf("filesystem: disk %q: %s %q: %w", d.name, op, path, err)
	if !isExpectedError(err) {
		d.logger.Error("filesystem operation failed",
			"disk", d.name,
			"op", op,
			"path", path,
			"err", err,
		)
	}
	return wrapped
}

func isExpectedError(err error) bool {
	return errors.Is(err, ErrNotFound) ||
		errors.Is(err, ErrInvalidPath) ||
		errors.Is(err, ErrUnsupported)
}

func (d *Disk) fullFilePath(raw string) (string, error) {
	cleaned, err := normalizePath(raw, false)
	if err != nil {
		return "", err
	}
	full := joinPrefix(d.prefix, cleaned)
	if _, err := normalizePath(full, false); err != nil {
		return "", err
	}
	return full, nil
}

func (d *Disk) fullDirPath(raw string) (business, full string, err error) {
	cleaned, err := normalizePath(raw, true)
	if err != nil {
		return "", "", err
	}
	full = joinPrefix(d.prefix, cleaned)
	if _, err := normalizePath(full, true); err != nil {
		return "", "", err
	}
	return cleaned, full, nil
}

func joinPrefix(prefix, path string) string {
	switch {
	case prefix == "":
		return path
	case path == "":
		return prefix
	default:
		return prefix + "/" + path
	}
}

func stripPrefix(prefix, path string) string {
	if prefix == "" {
		return path
	}
	if path == prefix {
		return ""
	}
	if strings.HasPrefix(path, prefix+"/") {
		return strings.TrimPrefix(path, prefix+"/")
	}
	return path
}

func normalizePath(raw string, allowEmpty bool) (string, error) {
	if raw == "" {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: path must not be empty", ErrInvalidPath)
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("%w: path must not contain NUL", ErrInvalidPath)
	}
	if strings.Contains(raw, "\\") {
		return "", fmt.Errorf("%w: path must not contain backslash", ErrInvalidPath)
	}
	if strings.HasPrefix(raw, "/") || pathpkg.IsAbs(raw) {
		return "", fmt.Errorf("%w: absolute path %q is not allowed", ErrInvalidPath, raw)
	}
	for _, segment := range strings.Split(raw, "/") {
		if segment == ".." {
			return "", fmt.Errorf("%w: path %q must not contain '..'", ErrInvalidPath, raw)
		}
	}
	cleaned := pathpkg.Clean(raw)
	if cleaned == "." {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: path must not be empty", ErrInvalidPath)
	}
	return cleaned, nil
}

func normalizePrefix(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("%w: prefix must not contain NUL", ErrInvalidPath)
	}
	if strings.Contains(raw, "\\") {
		return "", fmt.Errorf("%w: prefix must not contain backslash", ErrInvalidPath)
	}
	trimmed := strings.Trim(raw, "/")
	if trimmed == "" {
		return "", nil
	}
	for _, segment := range strings.Split(trimmed, "/") {
		if segment == ".." {
			return "", fmt.Errorf("%w: prefix %q must not contain '..'", ErrInvalidPath, raw)
		}
	}
	cleaned := pathpkg.Clean(trimmed)
	if cleaned == "." || cleaned == "" {
		return "", nil
	}
	return cleaned, nil
}
