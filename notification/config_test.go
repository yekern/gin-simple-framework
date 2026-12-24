package notification

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/database"
)

var notificationEnvKeys = []string{
	"NOTIFICATION_DB_CONNECTION",
	"NOTIFICATION_DB_TABLE",
}

func notificationTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	for _, key := range notificationEnvKeys {
		old, had := os.LookupEnv(key)
		if had {
			t.Cleanup(func() { _ = os.Setenv(key, old) })
		} else {
			t.Cleanup(func() { _ = os.Unsetenv(key) })
		}
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
	for key, value := range values {
		if err := os.Setenv(key, value); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	return config.NewEnv(filepath.Join(t.TempDir(), "missing.env"))
}

func openTestManager(t *testing.T) *database.Manager {
	t.Helper()
	dir := t.TempDir()
	cfg := database.Config{
		Default:  "default",
		Timezone: "Asia/Shanghai",
		Connections: map[string]database.ConnectionConfig{
			"default": {Driver: "sqlite", Database: filepath.Join(dir, "default.sqlite")},
			"inbox":   {Driver: "sqlite", Database: filepath.Join(dir, "inbox.sqlite")},
		},
	}
	mgr, err := database.Open(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr
}

func TestConfig(t *testing.T) {
	t.Run("defaults when unset", func(t *testing.T) {
		env := notificationTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if cfg.DBConnection != "" {
			t.Fatalf("DBConnection = %q, want empty", cfg.DBConnection)
		}
		if cfg.DBTable != "notifications" {
			t.Fatalf("DBTable = %q, want notifications", cfg.DBTable)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err() = %v, want nil", err)
		}
	})

	t.Run("reads connection and table", func(t *testing.T) {
		env := notificationTestEnv(t, map[string]string{
			"NOTIFICATION_DB_CONNECTION": "inbox",
			"NOTIFICATION_DB_TABLE":      "messages",
		})
		cfg := ConfigFromEnv(env)
		if cfg.DBConnection != "inbox" || cfg.DBTable != "messages" {
			t.Fatalf("ConfigFromEnv = %+v", cfg)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err() = %v, want nil", err)
		}
	})

	t.Run("empty table name normalizes to default", func(t *testing.T) {
		env := notificationTestEnv(t, map[string]string{
			"NOTIFICATION_DB_TABLE": "",
		})
		cfg := ConfigFromEnv(env)
		if cfg.DBTable != "notifications" {
			t.Fatalf("DBTable = %q, want notifications", cfg.DBTable)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err() = %v, want nil", err)
		}
	})

	t.Run("invalid table name recorded and falls back", func(t *testing.T) {
		env := notificationTestEnv(t, map[string]string{
			"NOTIFICATION_DB_TABLE": "bad-name",
		})
		cfg := ConfigFromEnv(env)
		if cfg.DBTable != "notifications" {
			t.Fatalf("DBTable = %q, want notifications", cfg.DBTable)
		}
		err := env.Err()
		if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_DB_TABLE") {
			t.Fatalf("env.Err() = %v, want NOTIFICATION_DB_TABLE error", err)
		}
	})

	t.Run("whitespace table name is invalid", func(t *testing.T) {
		env := notificationTestEnv(t, map[string]string{
			"NOTIFICATION_DB_TABLE": " messages ",
		})
		cfg := ConfigFromEnv(env)
		if cfg.DBTable != "notifications" {
			t.Fatalf("DBTable = %q, want notifications", cfg.DBTable)
		}
		err := env.Err()
		if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_DB_TABLE") {
			t.Fatalf("env.Err() = %v, want NOTIFICATION_DB_TABLE error", err)
		}
	})

	t.Run("new inbox validates inputs and resolves connection", func(t *testing.T) {
		mgr := openTestManager(t)

		if _, err := NewInbox(Config{}, Dependencies{}); err == nil || !strings.Contains(err.Error(), "database manager") {
			t.Fatalf("NewInbox nil DB error = %v", err)
		}

		if _, err := NewInbox(Config{DBTable: "bad-name"}, Dependencies{DB: mgr}); err == nil || !strings.Contains(err.Error(), "bad-name") {
			t.Fatalf("NewInbox invalid table error = %v", err)
		}
		if _, err := NewInbox(Config{DBTable: " messages "}, Dependencies{DB: mgr}); err == nil || !strings.Contains(err.Error(), "invalid table name") {
			t.Fatalf("NewInbox whitespace table error = %v", err)
		}

		if _, err := NewInbox(Config{DBConnection: "missing"}, Dependencies{DB: mgr}); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatalf("NewInbox unknown connection error = %v", err)
		}

		inbox, err := NewInbox(Config{}, Dependencies{DB: mgr})
		if err != nil {
			t.Fatalf("NewInbox default connection: %v", err)
		}
		if inbox.table != "notifications" {
			t.Fatalf("table = %q, want notifications", inbox.table)
		}
		wantDefault, err := mgr.DB("")
		if err != nil {
			t.Fatalf("mgr.DB default: %v", err)
		}
		if inbox.db != wantDefault {
			t.Fatalf("inbox did not resolve the default connection")
		}

		named, err := NewInbox(Config{DBConnection: "inbox", DBTable: "messages"}, Dependencies{DB: mgr})
		if err != nil {
			t.Fatalf("NewInbox named connection: %v", err)
		}
		wantNamed, err := mgr.DB("inbox")
		if err != nil {
			t.Fatalf("mgr.DB inbox: %v", err)
		}
		if named.db != wantNamed {
			t.Fatalf("inbox did not resolve the named connection")
		}
		if named.table != "messages" {
			t.Fatalf("named table = %q, want messages", named.table)
		}
	})
}
