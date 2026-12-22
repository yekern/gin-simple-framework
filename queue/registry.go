package queue

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// DriverContext is passed to a DriverFactory when Open resolves the driver.
type DriverContext struct {
	Dependencies
	Config Config
}

// DriverFactory builds a Driver for the selected driver name.
type DriverFactory func(ctx DriverContext) (Driver, error)

var (
	driversMu         sync.RWMutex
	drivers           = make(map[string]DriverFactory)
	builtinDriverName = map[string]struct{}{"redis": {}, "database": {}}
	driverNamePattern = regexp.MustCompile(`^[a-z0-9_]+$`)
)

func normalizeDriverName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// RegisterDriver registers a custom queue driver. Names are matched
// case-insensitively after trimming, must match [a-z0-9_]+, and cannot be
// empty, duplicated, or shadow a built-in driver.
func RegisterDriver(name string, factory DriverFactory) error {
	normalized := normalizeDriverName(name)
	if normalized == "" {
		return errors.New("queue: driver name must not be empty")
	}
	if !driverNamePattern.MatchString(normalized) {
		return fmt.Errorf("queue: invalid driver name %q", name)
	}
	if factory == nil {
		return fmt.Errorf("queue: driver %q factory must not be nil", normalized)
	}

	driversMu.Lock()
	defer driversMu.Unlock()
	if _, reserved := builtinDriverName[normalized]; reserved {
		return fmt.Errorf("queue: driver %q is built in", normalized)
	}
	if _, exists := drivers[normalized]; exists {
		return fmt.Errorf("queue: driver %q is already registered", normalized)
	}
	drivers[normalized] = factory
	return nil
}

func registerBuiltinDriver(name string, factory DriverFactory) error {
	driversMu.Lock()
	defer driversMu.Unlock()
	if _, exists := drivers[name]; exists {
		return fmt.Errorf("queue: driver %q is already registered", name)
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
