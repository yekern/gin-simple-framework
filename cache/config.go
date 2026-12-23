// Package cache provides a small Store driver interface, a driver registry,
// a prefix-aware Cache wrapper with JSON generics, and in-memory caching.
package cache

import (
	"strings"

	"github.com/yekern/gin-simple-framework/config"
)

// Config describes cache driver selection and defaults.
type Config struct {
	Driver          string // memory | redis | file | database or a registered driver name; default memory
	Prefix          string // key prefix; defaults to APP_NAME, then "app"; explicit empty disables prefix
	RedisConnection string // Redis named connection for driver=redis; default "default"
	FilePath        string // directory for driver=file; default storage/cache
	DBConnection    string // database named connection for driver=database; default "default"
	DBTable         string // table for driver=database; default cache_entries
}

const (
	unsetSentinel       = "\x00__cache_unset__\x00"
	defaultFilePath     = "storage/cache"
	defaultDBConnection = "default"
	defaultDBTable      = "cache_entries"
)

func lookupString(env *config.Env, key string) (string, bool) {
	value := env.String(key, unsetSentinel)
	if value == unsetSentinel {
		return "", false
	}
	return value, true
}

// ConfigFromEnv reads CACHE_* settings with their defaults. When CACHE_PREFIX
// is unset it falls back to APP_NAME and then "app"; an explicitly empty
// CACHE_PREFIX disables the prefix.
func ConfigFromEnv(env *config.Env) Config {
	driver := strings.ToLower(strings.TrimSpace(env.String("CACHE_DRIVER", "memory")))

	prefix, prefixSet := lookupString(env, "CACHE_PREFIX")
	if !prefixSet {
		prefix = env.String("APP_NAME", "app")
		if strings.TrimSpace(prefix) == "" {
			prefix = "app"
		}
	}

	return Config{
		Driver:          driver,
		Prefix:          prefix,
		RedisConnection: env.String("CACHE_REDIS_CONNECTION", "default"),
		FilePath:        env.String("CACHE_FILE_PATH", defaultFilePath),
		DBConnection:    env.String("CACHE_DB_CONNECTION", defaultDBConnection),
		DBTable:         env.String("CACHE_DB_TABLE", defaultDBTable),
	}
}
