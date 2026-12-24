// Package notification provides channel-based message delivery and an in-app
// inbox backed by SQL. It is an opt-in package and is not assembled by app.
package notification

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yekern/gin-simple-framework/config"
)

const defaultDBTable = "notifications"

var tableNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Config describes the inbox storage settings.
type Config struct {
	DBConnection string // NOTIFICATION_DB_CONNECTION; empty selects the manager default
	DBTable      string // NOTIFICATION_DB_TABLE; default notifications
}

// ConfigFromEnv reads NOTIFICATION_* settings with their defaults. An empty
// table name falls back to notifications; an invalid table name is recorded in
// env.Err and falls back to the default.
func ConfigFromEnv(env *config.Env) Config {
	cfg := Config{
		DBConnection: env.String("NOTIFICATION_DB_CONNECTION", ""),
		DBTable:      strings.TrimSpace(env.String("NOTIFICATION_DB_TABLE", defaultDBTable)),
	}
	if cfg.DBTable == "" {
		cfg.DBTable = defaultDBTable
	}
	if !tableNamePattern.MatchString(cfg.DBTable) {
		env.AddError("NOTIFICATION_DB_TABLE", "invalid table name")
		cfg.DBTable = defaultDBTable
	}
	return cfg
}

func normalizeTableName(table string) (string, error) {
	table = strings.TrimSpace(table)
	if table == "" {
		return defaultDBTable, nil
	}
	if !tableNamePattern.MatchString(table) {
		return "", fmt.Errorf("notification: invalid table name %q", table)
	}
	return table, nil
}
