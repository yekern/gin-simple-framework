// Package config loads configuration from real environment variables and
// optional .env files.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/joho/godotenv"
)

// App holds the global APP_* configuration shared by every subsystem.
type App struct {
	Name           string // APP_NAME, default "app"
	Env            string // APP_ENV, default "production"
	Debug          bool   // APP_DEBUG, default false
	Timezone       string // APP_TIMEZONE, default "Asia/Shanghai"; "PRC" normalized to "Asia/Shanghai"
	Locale         string // APP_LOCALE, default "zh-CN"
	FallbackLocale string // APP_FALLBACK_LOCALE, default "en"
}

// Env provides typed access to environment variables with error aggregation.
type Env struct {
	prefix  string
	files   map[string]string
	environ map[string]string
	state   *errorState
}

// AppFromEnv reads the global APP_* settings with their defaults. Empty values
// for APP_ENV, APP_TIMEZONE, APP_LOCALE, and APP_FALLBACK_LOCALE fall back to
// their defaults; "PRC" is normalized to "Asia/Shanghai". An invalid timezone
// is recorded in env.Err and the default timezone is returned.
func AppFromEnv(env *Env) App {
	return App{
		Name:           env.String("APP_NAME", "app"),
		Env:            nonEmpty(env.String("APP_ENV", ""), "production"),
		Debug:          env.Bool("APP_DEBUG", false),
		Timezone:       appTimezone(env),
		Locale:         nonEmpty(env.String("APP_LOCALE", ""), "zh-CN"),
		FallbackLocale: nonEmpty(env.String("APP_FALLBACK_LOCALE", ""), "en"),
	}
}

const defaultTimezone = "Asia/Shanghai"

func nonEmpty(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func appTimezone(env *Env) string {
	fullKey := env.prefix + "APP_TIMEZONE"
	tz := nonEmpty(env.String("APP_TIMEZONE", ""), defaultTimezone)
	if tz == "PRC" {
		tz = defaultTimezone
	}
	if _, err := time.LoadLocation(tz); err != nil {
		env.state.addKey(fullKey, "invalid timezone", err)
		return defaultTimezone
	}
	return tz
}

// NewEnv creates an Env from real environment variables and the given .env
// files. With no files, it reads ".env". Missing files are ignored, later
// files override earlier ones, and real environment variables take precedence.
func NewEnv(files ...string) *Env {
	if len(files) == 0 {
		files = []string{".env"}
	}

	state := newErrorState()
	environ := snapshotEnviron()
	fileValues := make(map[string]string)

	for _, file := range files {
		values, fileErr := parseEnvFile(file)
		if fileErr != nil {
			state.add(fileErr)
			continue
		}
		for key, value := range values {
			fileValues[key] = value
		}
	}

	return &Env{
		files:   fileValues,
		environ: environ,
		state:   state,
	}
}

// Has reports whether key exists in the merged environment (real environment
// variables and .env files). An explicitly set empty value counts as present.
func (e *Env) Has(key string) bool {
	_, ok := e.lookup(e.prefix + key)
	return ok
}

// HasPrefix reports whether any key in the merged environment starts with
// prefix. On a Group view the view's prefix is prepended to prefix.
func (e *Env) HasPrefix(prefix string) bool {
	fullPrefix := e.prefix + prefix
	for key := range e.environ {
		if strings.HasPrefix(key, fullPrefix) {
			return true
		}
	}
	for key := range e.files {
		if strings.HasPrefix(key, fullPrefix) {
			return true
		}
	}
	return false
}

// String returns the value for key, or fallback when key is not set. An
// explicitly set empty value is returned as "".
func (e *Env) String(key, fallback string) string {
	value, ok := e.lookup(e.prefix + key)
	if !ok {
		return fallback
	}
	return value
}

// Bool parses key as a boolean. Invalid or empty values are recorded in Err
// and fallback is returned.
func (e *Env) Bool(key string, fallback bool) bool {
	fullKey := e.prefix + key
	raw, ok := e.lookup(fullKey)
	if !ok {
		return fallback
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		e.state.addKey(fullKey, "invalid bool", err)
		return fallback
	}
	return value
}

// Int parses key as an int. Invalid or empty values are recorded in Err and
// fallback is returned.
func (e *Env) Int(key string, fallback int) int {
	fullKey := e.prefix + key
	raw, ok := e.lookup(fullKey)
	if !ok {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		e.state.addKey(fullKey, "invalid int", err)
		return fallback
	}
	return value
}

// Int64 parses key as an int64. Invalid or empty values are recorded in Err
// and fallback is returned.
func (e *Env) Int64(key string, fallback int64) int64 {
	fullKey := e.prefix + key
	raw, ok := e.lookup(fullKey)
	if !ok {
		return fallback
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		e.state.addKey(fullKey, "invalid int64", err)
		return fallback
	}
	return value
}

// Float64 parses key as a float64. Invalid or empty values are recorded in Err
// and fallback is returned.
func (e *Env) Float64(key string, fallback float64) float64 {
	fullKey := e.prefix + key
	raw, ok := e.lookup(fullKey)
	if !ok {
		return fallback
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		e.state.addKey(fullKey, "invalid float64", err)
		return fallback
	}
	return value
}

// Duration parses key with time.ParseDuration. Invalid or empty values are
// recorded in Err and fallback is returned.
func (e *Env) Duration(key string, fallback time.Duration) time.Duration {
	fullKey := e.prefix + key
	raw, ok := e.lookup(fullKey)
	if !ok {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		e.state.addKey(fullKey, "invalid duration", err)
		return fallback
	}
	return value
}

// List splits key on commas, trims whitespace, drops empty items, and returns
// an empty slice when key is not set.
func (e *Env) List(key string) []string {
	raw, ok := e.lookup(e.prefix + key)
	if !ok {
		return []string{}
	}
	items := strings.Split(raw, ",")
	values := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item != "" {
			values = append(values, item)
		}
	}
	return values
}

// Require returns key's value. A missing key or an empty value is recorded in
// Err and "" is returned.
func (e *Env) Require(key string) string {
	fullKey := e.prefix + key
	value, ok := e.lookup(fullKey)
	if !ok || value == "" {
		e.state.addKey(fullKey, "is required", nil)
		return ""
	}
	return value
}

// Group returns a view that prefixes every key lookup with prefix. The view
// shares the root's data and error aggregation without modifying it. An empty
// prefix returns the same view.
func (e *Env) Group(prefix string) *Env {
	if prefix == "" {
		return e
	}
	return &Env{
		prefix:  e.prefix + prefix,
		files:   e.files,
		environ: e.environ,
		state:   e.state,
	}
}

// AddError records a configuration problem for key under this view's prefix.
// The error message includes only the absolute key and reason, never a value.
func (e *Env) AddError(key, reason string) {
	e.state.addKey(e.prefix+key, reason, nil)
}

// Err returns all configuration problems collected so far, or nil if none.
func (e *Env) Err() error {
	return e.state.err()
}

func (e *Env) lookup(fullKey string) (string, bool) {
	if value, ok := e.environ[fullKey]; ok {
		return value, true
	}
	value, ok := e.files[fullKey]
	return value, ok
}

func snapshotEnviron() map[string]string {
	values := make(map[string]string)
	for _, entry := range os.Environ() {
		if key, value, ok := strings.Cut(entry, "="); ok {
			values[key] = value
		}
	}
	return values
}

func parseEnvFile(file string) (map[string]string, *envError) {
	data, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, &envError{file: file, reason: "cannot read file", cause: err}
	}

	values, err := godotenv.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, &envError{
			file:   file,
			line:   firstInvalidLine(data),
			reason: "invalid syntax",
			cause:  err,
		}
	}
	return values, nil
}

// firstInvalidLine finds the line where godotenv parsing first fails. A prefix
// ending inside an otherwise valid multiline quoted value fails on its own but
// becomes valid once later lines are included, so such prefixes are skipped.
func firstInvalidLine(data []byte) int {
	var ends []int
	for i, b := range data {
		if b == '\n' {
			ends = append(ends, i+1)
		}
	}
	if len(ends) == 0 || ends[len(ends)-1] != len(data) {
		ends = append(ends, len(data))
	}

	for i, end := range ends {
		if end == len(data) {
			return i + 1
		}
		if _, err := godotenv.Parse(bytes.NewReader(data[:end])); err == nil {
			continue
		}
		recoverable := false
		for _, longer := range ends[i+1:] {
			if longer == len(data) {
				break
			}
			if _, err := godotenv.Parse(bytes.NewReader(data[:longer])); err == nil {
				recoverable = true
				break
			}
		}
		if !recoverable {
			return i + 1
		}
	}
	return len(ends)
}

type envError struct {
	key    string
	file   string
	line   int
	reason string
	cause  error
}

func (e *envError) Error() string {
	if e.file != "" {
		if e.line > 0 {
			return fmt.Sprintf("config: %s:%d: %s", e.file, e.line, e.reason)
		}
		return fmt.Sprintf("config: %s: %s", e.file, e.reason)
	}
	return fmt.Sprintf("config: %s: %s", e.key, e.reason)
}

func (e *envError) Unwrap() error {
	return e.cause
}

func (e *envError) dedupeKey() string {
	if e.file != "" {
		return "file\x00" + e.file + "\x00" + strconv.Itoa(e.line) + "\x00" + e.reason
	}
	return "key\x00" + e.key + "\x00" + e.reason
}

type errorState struct {
	mu   sync.Mutex
	seen map[string]struct{}
	errs []*envError
}

func newErrorState() *errorState {
	return &errorState{seen: make(map[string]struct{})}
}

func (s *errorState) add(err *envError) {
	if err == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := err.dedupeKey()
	if _, ok := s.seen[id]; ok {
		return
	}
	s.seen[id] = struct{}{}
	s.errs = append(s.errs, err)
}

func (s *errorState) addKey(key, reason string, cause error) {
	s.add(&envError{key: key, reason: reason, cause: cause})
}

func (s *errorState) err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.errs) == 0 {
		return nil
	}
	errs := make([]error, len(s.errs))
	for i, err := range s.errs {
		errs[i] = err
	}
	return &multiError{errs: errs}
}

type multiError struct {
	errs []error
}

func (m *multiError) Error() string {
	parts := make([]string, len(m.errs))
	for i, err := range m.errs {
		parts[i] = err.Error()
	}
	return strings.Join(parts, "; ")
}

func (m *multiError) Unwrap() []error {
	return m.errs
}
