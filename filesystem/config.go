// Package filesystem provides a disk manager with pluggable drivers and a
// local filesystem driver.
package filesystem

import (
	"strings"

	"github.com/yekern/gin-simple-framework/config"
)

const (
	defaultDiskName = "default"
	defaultDriver   = "local"
	defaultRoot     = "storage/app"
	defaultRegion   = "us-east-1"
)

// Config describes all configured disks. The first disk is the default one.
type Config struct {
	Disks []DiskConfig
}

// DiskConfig describes one named filesystem disk.
type DiskConfig struct {
	Name string // disk name; must match [a-z0-9_]+

	Driver string // local | s3 | custom registered driver name; default local
	Root   string // local: root directory; default storage/app
	URL    string // local: public URL prefix; s3: custom public URL (CDN)
	Prefix string // disk-wide key prefix applied to every driver

	Bucket          string // s3: bucket name
	Region          string // s3: region; default us-east-1
	Endpoint        string // s3: custom endpoint (MinIO etc.)
	AccessKeyID     string // s3: static credential id; empty uses AWS default chain
	SecretAccessKey string // s3: static secret; never included in errors or logs
	PathStyle       bool   // s3: use path-style addressing; default false
}

// ConfigFromEnv reads FILESYSTEM_* settings. Without FILESYSTEM_DISKS it
// creates a single disk named "default". With FILESYSTEM_DISKS, each named
// disk inherits the unprefixed FILESYSTEM_* values before applying its own
// FILESYSTEM_<NAME>_* overrides.
func ConfigFromEnv(env *config.Env) Config {
	base := env.Group("FILESYSTEM_")

	rawList, listSet := lookupString(base, "DISKS")
	var names []string
	if listSet {
		parts := strings.Split(rawList, ",")
		names = make([]string, 0, len(parts))
		for _, part := range parts {
			names = append(names, strings.ToLower(strings.TrimSpace(part)))
		}
	} else {
		names = []string{defaultDiskName}
	}

	cfg := Config{Disks: make([]DiskConfig, 0, len(names))}
	for _, name := range names {
		view := base
		if listSet && name != "" {
			view = env.Group("FILESYSTEM_" + strings.ToUpper(name) + "_")
		}
		cfg.Disks = append(cfg.Disks, readDiskConfig(base, view, name))
	}
	return cfg
}

// unsetSentinel lets lookupString distinguish a missing key from an explicitly
// set empty value. NUL cannot appear in real environment values.
const unsetSentinel = "\x00__filesystem_unset__\x00"

func lookupString(env *config.Env, key string) (string, bool) {
	value := env.String(key, unsetSentinel)
	if value == unsetSentinel {
		return "", false
	}
	return value, true
}

func readDiskConfig(base, disk *config.Env, name string) DiskConfig {
	return DiskConfig{
		Name:            name,
		Driver:          strings.ToLower(strings.TrimSpace(inheritString(disk, base, "DRIVER", defaultDriver))),
		Root:            inheritString(disk, base, "ROOT", defaultRoot),
		URL:             inheritString(disk, base, "URL", ""),
		Prefix:          inheritString(disk, base, "PREFIX", ""),
		Bucket:          inheritString(disk, base, "BUCKET", ""),
		Region:          inheritString(disk, base, "REGION", defaultRegion),
		Endpoint:        inheritString(disk, base, "ENDPOINT", ""),
		AccessKeyID:     inheritString(disk, base, "ACCESS_KEY_ID", ""),
		SecretAccessKey: inheritString(disk, base, "SECRET_ACCESS_KEY", ""),
		PathStyle:       inheritBool(disk, base, "PATH_STYLE", false),
	}
}

func inheritString(disk, base *config.Env, key, def string) string {
	if value, ok := lookupString(disk, key); ok {
		return value
	}
	if disk != base {
		if value, ok := lookupString(base, key); ok {
			return value
		}
	}
	return def
}

func inheritBool(disk, base *config.Env, key string, def bool) bool {
	if _, ok := lookupString(disk, key); ok {
		return disk.Bool(key, def)
	}
	if disk != base {
		if _, ok := lookupString(base, key); ok {
			return base.Bool(key, def)
		}
	}
	return def
}
