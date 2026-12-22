package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/glebarez/sqlite"
	gomysql "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const defaultTimezone = "Asia/Shanghai"

var (
	connectionNamePattern = regexp.MustCompile(`^[a-z0-9_]+$`)
	postgresURLPattern    = regexp.MustCompile("postgres(?:ql)?://[^\\s'\"`]+")
)

// Manager owns the opened database connections and the default connection name.
type Manager struct {
	mu          sync.Mutex
	gormDBs     map[string]*gorm.DB
	sqlDBs      map[string]*sql.DB
	defaultName string
	names       []string
	closed      bool
}

type plannedConnection struct {
	name   string
	driver string
	cfg    ConnectionConfig
}

// Open validates cfg, then opens and pings every configured connection in
// ascending name order. On failure it closes any connections already opened.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Manager, error) {
	planned, loc, err := validateConfig(cfg)
	if err != nil {
		return nil, err
	}

	mgr := &Manager{
		gormDBs:     make(map[string]*gorm.DB, len(planned)),
		sqlDBs:      make(map[string]*sql.DB, len(planned)),
		defaultName: cfg.Default,
		names:       make([]string, len(planned)),
	}
	for i, p := range planned {
		mgr.names[i] = p.name
	}

	closeOpened := func() {
		for _, name := range mgr.names {
			if db, ok := mgr.sqlDBs[name]; ok {
				_ = db.Close()
			}
		}
	}

	for _, p := range planned {
		dsn, err := buildDSN(p.driver, p.cfg, loc)
		if err != nil {
			closeOpened()
			return nil, fmt.Errorf("database: connection %q: build DSN: %w", p.name, err)
		}
		if p.driver == "sqlite" {
			if err := ensureSQLiteDir(p.cfg.Database); err != nil {
				closeOpened()
				return nil, fmt.Errorf("database: connection %q: %w", p.name, err)
			}
		}
		db, sqlDB, err := openConnection(ctx, p, dsn, loc, cfg.Debug, logger)
		if err != nil {
			closeOpened()
			return nil, err
		}
		mgr.gormDBs[p.name] = db
		mgr.sqlDBs[p.name] = sqlDB
	}
	return mgr, nil
}

// Default returns the default connection. Open guarantees it exists.
func (m *Manager) Default() *gorm.DB {
	return m.gormDBs[m.defaultName]
}

// DB returns the named connection. An empty name selects the default.
func (m *Manager) DB(name string) (*gorm.DB, error) {
	if name == "" {
		name = m.defaultName
	}
	db, ok := m.gormDBs[name]
	if !ok {
		return nil, fmt.Errorf("database: unknown connection %q", name)
	}
	return db, nil
}

// Names returns all connection names in ascending order.
func (m *Manager) Names() []string {
	return append([]string(nil), m.names...)
}

// DefaultName returns the default connection name.
func (m *Manager) DefaultName() string {
	return m.defaultName
}

// Close closes every connection. It is idempotent and joins close errors.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true

	var errs []error
	for _, name := range m.names {
		db, ok := m.sqlDBs[name]
		if !ok {
			continue
		}
		if err := db.Close(); err != nil {
			errs = append(errs, fmt.Errorf("database: close connection %q: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

func validateConfig(cfg Config) ([]plannedConnection, *time.Location, error) {
	loc, err := loadTimezone(cfg.Timezone)
	if err != nil {
		return nil, nil, err
	}

	names, err := connectionNames(cfg)
	if err != nil {
		return nil, nil, err
	}

	if cfg.Default == "" {
		return nil, nil, errors.New("database: default connection must not be empty")
	}
	foundDefault := false
	for _, name := range names {
		if name == cfg.Default {
			foundDefault = true
			break
		}
	}
	if !foundDefault {
		return nil, nil, fmt.Errorf("database: default connection %q is not configured", cfg.Default)
	}

	planned := make([]plannedConnection, 0, len(names))
	for _, name := range names {
		connCfg := cfg.Connections[name]
		driver, err := validateConnection(name, connCfg)
		if err != nil {
			return nil, nil, err
		}
		planned = append(planned, plannedConnection{name: name, driver: driver, cfg: connCfg})
	}
	return planned, loc, nil
}

func connectionNames(cfg Config) ([]string, error) {
	var names []string
	if len(cfg.names) > 0 {
		names = append(names, cfg.names...)
	} else {
		names = make([]string, 0, len(cfg.Connections))
		for name := range cfg.Connections {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, errors.New("database: no connections configured")
	}

	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		if name == "" {
			return nil, errors.New("database: connection name must not be empty")
		}
		if !connectionNamePattern.MatchString(name) {
			return nil, fmt.Errorf("database: invalid connection name %q", name)
		}
		if _, duplicate := seen[name]; duplicate {
			return nil, fmt.Errorf("database: duplicate connection name %q", name)
		}
		seen[name] = struct{}{}
		if _, ok := cfg.Connections[name]; !ok {
			return nil, fmt.Errorf("database: connection %q is missing from config", name)
		}
	}
	if len(cfg.Connections) != len(seen) {
		return nil, errors.New("database: connection config does not match configured connection names")
	}
	sort.Strings(names)
	return names, nil
}

func validateConnection(name string, cfg ConnectionConfig) (string, error) {
	driver := strings.ToLower(strings.TrimSpace(cfg.Driver))
	switch driver {
	case "mysql", "postgres":
		if cfg.Host == "" {
			return "", fmt.Errorf("database: connection %q: host is required", name)
		}
		if cfg.Port < 1 || cfg.Port > 65535 {
			return "", fmt.Errorf("database: connection %q: port must be between 1 and 65535", name)
		}
		if cfg.User == "" {
			return "", fmt.Errorf("database: connection %q: user is required", name)
		}
		if cfg.Database == "" {
			return "", fmt.Errorf("database: connection %q: database is required", name)
		}
	case "sqlite":
		if cfg.Database == "" {
			return "", fmt.Errorf("database: connection %q: database is required", name)
		}
	default:
		return "", fmt.Errorf("database: connection %q: unsupported driver %q", name, cfg.Driver)
	}
	if driver == "postgres" {
		switch cfg.SSLMode {
		case "", "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
		default:
			return "", fmt.Errorf("database: connection %q: invalid sslmode", name)
		}
	}
	if cfg.MaxOpenConns < 0 {
		return "", fmt.Errorf("database: connection %q: max open conns must not be negative", name)
	}
	if cfg.MaxIdleConns < 0 {
		return "", fmt.Errorf("database: connection %q: max idle conns must not be negative", name)
	}
	if cfg.ConnMaxLifetime < 0 {
		return "", fmt.Errorf("database: connection %q: conn max lifetime must not be negative", name)
	}
	if cfg.SlowThreshold < 0 {
		return "", fmt.Errorf("database: connection %q: slow threshold must not be negative", name)
	}
	return driver, nil
}

func loadTimezone(name string) (*time.Location, error) {
	if name == "" || name == "PRC" {
		name = defaultTimezone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("database: invalid timezone %q: %w", name, err)
	}
	return loc, nil
}

func buildDSN(driver string, cfg ConnectionConfig, loc *time.Location) (string, error) {
	switch driver {
	case "mysql":
		return mysqlConnectionConfig(cfg, loc).FormatDSN(), nil
	case "postgres":
		u := &url.URL{
			Scheme: "postgres",
			Host:   net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
			Path:   "/" + cfg.Database,
		}
		if cfg.Password != "" {
			u.User = url.UserPassword(cfg.User, cfg.Password)
		} else {
			u.User = url.User(cfg.User)
		}
		sslmode := cfg.SSLMode
		if sslmode == "" {
			sslmode = defaultSSLMode
		}
		query := "sslmode=" + url.QueryEscape(sslmode)
		if loc != nil {
			// gorm's postgres dialector matches timezone=<IANA> in the raw DSN,
			// so keep the location name (including '/') unescaped.
			query += "&timezone=" + loc.String()
		}
		u.RawQuery = query
		return u.String(), nil
	case "sqlite":
		return cfg.Database, nil
	default:
		return "", fmt.Errorf("unsupported driver %q", driver)
	}
}

func mysqlConnectionConfig(cfg ConnectionConfig, loc *time.Location) *gomysql.Config {
	c := gomysql.NewConfig()
	c.User = cfg.User
	c.Passwd = cfg.Password
	c.Net = "tcp"
	c.Addr = net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	c.DBName = cfg.Database
	c.ParseTime = true
	if loc != nil {
		c.Loc = loc
	}
	charset := cfg.Charset
	if charset == "" {
		charset = defaultCharset
	}
	c.Params = map[string]string{"charset": charset}
	return c
}

func mysqlTimeZoneValue(loc *time.Location, now time.Time) string {
	_, offset := now.In(loc).Zone()
	sign := '+'
	if offset < 0 {
		sign = '-'
		offset = -offset
	}
	return fmt.Sprintf("'%c%02d:%02d'", sign, offset/3600, (offset%3600)/60)
}

func ensureSQLiteDir(path string) error {
	if path == ":memory:" || strings.HasPrefix(path, "file:") {
		return nil
	}
	dir := filepath.Dir(path)
	if dir == "" || dir == "." {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create sqlite directory: %w", err)
	}
	return nil
}

func newDialector(driver, dsn string) gorm.Dialector {
	switch driver {
	case "postgres":
		return postgres.Open(dsn)
	default:
		return sqlite.Open(dsn)
	}
}

func openConnection(ctx context.Context, p plannedConnection, dsn string, loc *time.Location, debug bool, logger *slog.Logger) (*gorm.DB, *sql.DB, error) {
	gormCfg := &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               newGormLogger(logger, p.name, debug, p.cfg.SlowThreshold),
		NowFunc:              func() time.Time { return time.Now().In(loc) },
	}
	if p.driver == "mysql" {
		return openMySQLConnection(ctx, p, dsn, loc, debug, gormCfg)
	}

	db, err := gorm.Open(wrapDialector(newDialector(p.driver, dsn), debug), gormCfg)
	if err != nil {
		return nil, nil, connectionError(p, dsn, "open", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, connectionError(p, dsn, "open", err)
	}
	applyPoolSettings(sqlDB, p)
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, nil, connectionError(p, dsn, "ping", err)
	}
	return db, sqlDB, nil
}

func openMySQLConnection(ctx context.Context, p plannedConnection, dsn string, loc *time.Location, debug bool, gormCfg *gorm.Config) (*gorm.DB, *sql.DB, error) {
	connCfg := mysqlConnectionConfig(p.cfg, loc)
	err := connCfg.Apply(gomysql.BeforeConnect(func(_ context.Context, cfg *gomysql.Config) error {
		if cfg.Params == nil {
			cfg.Params = make(map[string]string)
		}
		cfg.Params["time_zone"] = mysqlTimeZoneValue(loc, time.Now())
		return nil
	}))
	if err != nil {
		return nil, nil, connectionError(p, dsn, "open", err)
	}
	connector, err := gomysql.NewConnector(connCfg)
	if err != nil {
		return nil, nil, connectionError(p, dsn, "open", err)
	}
	sqlDB := sql.OpenDB(connector)
	applyPoolSettings(sqlDB, p)
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, nil, connectionError(p, dsn, "ping", err)
	}

	// Skip gorm's eager SELECT VERSION(): the pool is already configured and
	// pinged with ctx, and the connection initializer has set the session zone.
	dialector := mysql.New(mysql.Config{
		Conn:                      sqlDB,
		DSNConfig:                 connCfg,
		SkipInitializeWithVersion: true,
	})
	db, err := gorm.Open(wrapDialector(dialector, debug), gormCfg)
	if err != nil {
		_ = sqlDB.Close()
		return nil, nil, connectionError(p, dsn, "open", err)
	}
	return db, sqlDB, nil
}

func applyPoolSettings(sqlDB *sql.DB, p plannedConnection) {
	maxOpen, maxIdle := p.cfg.MaxOpenConns, p.cfg.MaxIdleConns
	if p.driver == "sqlite" && p.cfg.Database == ":memory:" {
		maxOpen, maxIdle = 1, 1
	}
	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxIdle)
	sqlDB.SetConnMaxLifetime(p.cfg.ConnMaxLifetime)
}

func connectionError(p plannedConnection, dsn, operation string, err error) error {
	secrets := []string{dsn, p.cfg.Password}
	if p.driver == "postgres" && p.cfg.Password != "" {
		secrets = append(secrets,
			url.QueryEscape(p.cfg.Password),
			strings.TrimPrefix(url.UserPassword("", p.cfg.Password).String(), ":"),
		)
	}
	safe := redactError(err, secrets...)
	return fmt.Errorf("database: connection %q: %s failed: %w", p.name, operation, safe)
}

func redactPostgresURLs(message string) string {
	return postgresURLPattern.ReplaceAllString(message, "[redacted]")
}

func redactError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	changed := false
	for _, secret := range secrets {
		if secret != "" && strings.Contains(message, secret) {
			message = strings.ReplaceAll(message, secret, "[redacted]")
			changed = true
		}
	}
	if postgresURLPattern.MatchString(message) {
		message = redactPostgresURLs(message)
		changed = true
	}
	if !changed {
		return err
	}
	return redactedError{message: message, cause: err}
}

type redactedError struct {
	message string
	cause   error
}

func (e redactedError) Error() string { return e.message }
func (e redactedError) Unwrap() error { return e.cause }
