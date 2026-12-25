package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	appfw "github.com/yekern/gin-simple-framework/app"
	"github.com/yekern/gin-simple-framework/auth"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/console"
	appcommands "github.com/yekern/gin-simple-framework/examples/app/commands"
	"github.com/yekern/gin-simple-framework/examples/app/internal/model"
	"github.com/yekern/gin-simple-framework/examples/app/internal/routes"
	"github.com/yekern/gin-simple-framework/examples/app/jobs"
	"github.com/yekern/gin-simple-framework/examples/app/lang"
	_ "github.com/yekern/gin-simple-framework/examples/app/migrations"
	"github.com/yekern/gin-simple-framework/examples/app/seeders"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

const testJWTSecret = "test-jwt-secret-must-be-at-least-32-bytes"

func clearAppEnv(t *testing.T) {
	t.Helper()
	prefixes := []string{
		"APP_", "LOG_", "HTTP_", "CORS_", "SCHEDULE_",
		"DB_", "REDIS_", "CACHE_", "QUEUE_", "FILESYSTEM_", "JWT_",
	}
	matches := func(key string) bool {
		for _, prefix := range prefixes {
			if strings.HasPrefix(key, prefix) {
				return true
			}
		}
		return false
	}
	type savedVar struct{ key, value string }
	var saved []savedVar
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if ok && matches(key) {
			saved = append(saved, savedVar{key: key, value: value})
			_ = os.Unsetenv(key)
		}
	}
	t.Cleanup(func() {
		for _, item := range os.Environ() {
			key, _, ok := strings.Cut(item, "=")
			if ok && matches(key) {
				_ = os.Unsetenv(key)
			}
		}
		for _, item := range saved {
			_ = os.Setenv(item.key, item.value)
		}
	})
}

func newTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	clearAppEnv(t)
	base := map[string]string{
		"LOG_CONSOLE":     "false",
		"LOG_FILE":        filepath.Join(t.TempDir(), "app.log"),
		"FILESYSTEM_ROOT": filepath.Join(t.TempDir(), "fs"),
	}
	for key, value := range values {
		base[key] = value
	}
	for key, value := range base {
		if err := os.Setenv(key, value); err != nil {
			t.Fatalf("setenv %s: %v", key, err)
		}
	}
	return config.NewEnv(filepath.Join(t.TempDir(), ".env"))
}

func fullOptions(env *config.Env, queueEvents func(*queue.Queue) *queue.Queue) appfw.Options {
	return appfw.Options{
		Version:  "1.0.0",
		Env:      env,
		Messages: lang.Messages(),
		Modules: appfw.Modules{
			Database:   true,
			Cache:      true,
			Queue:      true,
			Filesystem: true,
		},
		Routes:      routes.Register,
		Jobs:        jobs.All(),
		Seeders:     seeders.All(),
		QueueEvents: queueEvents,
		Commands: func(a *appfw.App) []console.Command {
			if a.DB == nil {
				return nil
			}
			return appcommands.All(a.DB.Default())
		},
	}
}

func runCommand(t *testing.T, app *appfw.App, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	app.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
	err := app.Console.Execute(context.Background(), args)
	return out.String(), err
}

func mustRunCommand(t *testing.T, app *appfw.App, args ...string) string {
	t.Helper()
	out, err := runCommand(t, app, args...)
	if err != nil {
		t.Fatalf("console %v: %v", args, err)
	}
	return out
}

type apiEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

type userPayload struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Mobile string `json:"mobile"`
}

func doJSON(t *testing.T, handler http.Handler, method, path string, body any, token string) apiEnvelope {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %s status = %d, body = %s", method, path, rec.Code, rec.Body.String())
	}
	var env apiEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("%s %s decode body %q: %v", method, path, rec.Body.String(), err)
	}
	return env
}

func TestHTTPFlow(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	env := newTestEnv(t, map[string]string{
		"APP_NAME":        "my-app",
		"APP_ENV":         "local",
		"APP_DEBUG":       "false",
		"DB_DRIVER":       "sqlite",
		"DB_DATABASE":     filepath.Join(tmp, "database.sqlite"),
		"CACHE_DRIVER":    "memory",
		"QUEUE_DRIVER":    "database",
		"FILESYSTEM_ROOT": filepath.Join(tmp, "storage"),
		"JWT_SECRET":      testJWTSecret,
	})

	var successCalls, failureCalls atomic.Int32
	app, err := appfw.New(ctx, fullOptions(env, func(q *queue.Queue) *queue.Queue {
		return q.
			OnSuccess(func(context.Context, queue.JobSucceeded) { successCalls.Add(1) }).
			OnFailure(func(context.Context, queue.JobFailed) { failureCalls.Add(1) })
	}))
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	if out := mustRunCommand(t, app, "db:migrate"); !strings.Contains(out, "migrate: ok") {
		t.Fatalf("db:migrate output = %q", out)
	}
	if out := mustRunCommand(t, app, "db:seed"); !strings.Contains(out, "seed: ok (1)") {
		t.Fatalf("db:seed output = %q", out)
	}

	resp := doJSON(t, app.Engine, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email": "demo@example.com", "password": "wrong-password",
	}, "")
	if resp.Code != 40100 {
		t.Fatalf("wrong password code = %d msg = %q", resp.Code, resp.Msg)
	}

	resp = doJSON(t, app.Engine, http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email": "demo@example.com", "password": "secret123",
	}, "")
	if resp.Code != 0 {
		t.Fatalf("login code = %d msg = %q", resp.Code, resp.Msg)
	}
	var pair auth.TokenPair
	if err := json.Unmarshal(resp.Data, &pair); err != nil {
		t.Fatalf("decode token pair: %v", err)
	}
	if pair.AccessToken == "" || pair.RefreshToken == "" || pair.ExpiresIn <= 0 {
		t.Fatalf("token pair = %+v", pair)
	}

	resp = doJSON(t, app.Engine, http.MethodGet, "/api/v1/me", nil, "")
	if resp.Code != 40100 {
		t.Fatalf("unauthenticated /me code = %d", resp.Code)
	}

	resp = doJSON(t, app.Engine, http.MethodGet, "/api/v1/me", nil, pair.AccessToken)
	if resp.Code != 0 {
		t.Fatalf("/me code = %d msg = %q", resp.Code, resp.Msg)
	}
	var me userPayload
	if err := json.Unmarshal(resp.Data, &me); err != nil {
		t.Fatalf("decode /me: %v", err)
	}
	if me.ID == 0 || me.Name != "Demo" || me.Email != "demo@example.com" {
		t.Fatalf("/me payload = %+v", me)
	}

	resp = doJSON(t, app.Engine, http.MethodPost, "/api/v1/users", map[string]string{
		"name": "Alice", "email": "alice@example.com", "mobile": "123", "password": "secret123",
	}, "")
	if resp.Code != 42200 {
		t.Fatalf("invalid mobile code = %d msg = %q", resp.Code, resp.Msg)
	}

	resp = doJSON(t, app.Engine, http.MethodPost, "/api/v1/users", map[string]string{
		"name": "Alice", "email": "alice@example.com", "mobile": "13800138000", "password": "secret123",
	}, "")
	if resp.Code != 0 {
		t.Fatalf("create user code = %d msg = %q", resp.Code, resp.Msg)
	}
	var created userPayload
	if err := json.Unmarshal(resp.Data, &created); err != nil {
		t.Fatalf("decode created user: %v", err)
	}
	if created.ID == 0 || created.Email != "alice@example.com" {
		t.Fatalf("created user = %+v", created)
	}

	var stored model.User
	if err := app.DB.Default().Where("email = ?", "alice@example.com").First(&stored).Error; err != nil {
		t.Fatalf("load created user: %v", err)
	}
	if stored.PasswordHash == "" || stored.PasswordHash == "secret123" {
		t.Fatal("password was not hashed before storage")
	}
	if err := auth.CheckPassword(stored, "secret123"); err != nil {
		t.Fatalf("CheckPassword: %v", err)
	}

	sizes, err := app.Queue.Sizes(ctx, "default")
	if err != nil {
		t.Fatalf("queue sizes: %v", err)
	}
	if sizes.Pending < 1 {
		t.Fatalf("expected dispatched welcome email, sizes = %+v", sizes)
	}
	result, err := app.Queue.Worker().Work(ctx)
	if err != nil {
		t.Fatalf("worker Work: %v", err)
	}
	if !result.Processed || result.Job != "send_welcome_email" || result.Outcome != queue.OutcomeSucceeded {
		t.Fatalf("worker result = %+v", result)
	}
	if successCalls.Load() != 1 || failureCalls.Load() != 0 {
		t.Fatalf("queue callbacks success=%d failure=%d", successCalls.Load(), failureCalls.Load())
	}

	userPath := "/api/v1/users/" + strconv.FormatUint(created.ID, 10)
	resp = doJSON(t, app.Engine, http.MethodGet, userPath, nil, "")
	if resp.Code != 0 {
		t.Fatalf("get user code = %d msg = %q", resp.Code, resp.Msg)
	}
	var fetched userPayload
	if err := json.Unmarshal(resp.Data, &fetched); err != nil {
		t.Fatalf("decode fetched user: %v", err)
	}
	if fetched.ID != created.ID || fetched.Email != "alice@example.com" {
		t.Fatalf("fetched user = %+v", fetched)
	}

	if err := app.DB.Default().Exec("DELETE FROM users WHERE id = ?", created.ID).Error; err != nil {
		t.Fatalf("delete user row: %v", err)
	}
	resp = doJSON(t, app.Engine, http.MethodGet, userPath, nil, "")
	if resp.Code != 0 {
		t.Fatalf("cached get user code = %d msg = %q", resp.Code, resp.Msg)
	}
	fetched = userPayload{}
	if err := json.Unmarshal(resp.Data, &fetched); err != nil {
		t.Fatalf("decode cached user: %v", err)
	}
	if fetched.ID != created.ID || fetched.Email != "alice@example.com" {
		t.Fatalf("cached user = %+v", fetched)
	}

	resp = doJSON(t, app.Engine, http.MethodGet, "/api/v1/users/not-a-number", nil, "")
	if resp.Code != 40400 {
		t.Fatalf("non-numeric user id code = %d msg = %q", resp.Code, resp.Msg)
	}
	resp = doJSON(t, app.Engine, http.MethodGet, "/api/v1/users/424242", nil, "")
	if resp.Code != 40400 || resp.Msg != "用户不存在" {
		t.Fatalf("missing user code = %d msg = %q", resp.Code, resp.Msg)
	}
}

func newDBOnlyApp(t *testing.T) *appfw.App {
	t.Helper()
	env := newTestEnv(t, map[string]string{
		"APP_NAME":    "my-app",
		"APP_ENV":     "local",
		"APP_DEBUG":   "false",
		"DB_DRIVER":   "sqlite",
		"DB_DATABASE": filepath.Join(t.TempDir(), "database.sqlite"),
	})
	app, err := appfw.New(context.Background(), appfw.Options{
		Version:  "1.0.0",
		Env:      env,
		Messages: lang.Messages(),
		Modules:  appfw.Modules{Database: true},
		Seeders:  seeders.All(),
		Commands: func(a *appfw.App) []console.Command {
			return appcommands.All(a.DB.Default())
		},
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return app
}

func countRows(t *testing.T, app *appfw.App, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := app.DB.Default().Raw(query, args...).Scan(&n).Error; err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return n
}

func TestDBCommands(t *testing.T) {
	t.Run("migrate is repeatable and status reports applied", func(t *testing.T) {
		app := newDBOnlyApp(t)
		if out := mustRunCommand(t, app, "db:migrate"); !strings.Contains(out, "migrate: ok") {
			t.Fatalf("first db:migrate output = %q", out)
		}
		if out := mustRunCommand(t, app, "db:migrate"); !strings.Contains(out, "migrate: ok") {
			t.Fatalf("second db:migrate output = %q", out)
		}
		if n := countRows(t, app, "SELECT COUNT(*) FROM schema_migrations"); n != 4 {
			t.Fatalf("schema_migrations rows = %d, want 4", n)
		}
		if !app.DB.Default().Migrator().HasTable("users") {
			t.Fatal("users table was not created")
		}
		out := mustRunCommand(t, app, "db:migrate:status")
		for _, want := range []string{
			"ID", "STATUS", "BATCH", "APPLIED_AT", "applied",
			"20261222_create_users", "20261222_create_refresh_tokens", "20261222_create_queue_jobs", "20261223_create_cache_entries",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("db:migrate:status missing %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, "pending") {
			t.Fatalf("db:migrate:status unexpectedly pending:\n%s", out)
		}
	})

	t.Run("seed all runs every seeder", func(t *testing.T) {
		app := newDBOnlyApp(t)
		mustRunCommand(t, app, "db:migrate")
		if out := mustRunCommand(t, app, "db:seed"); !strings.Contains(out, "seed: ok (1)") {
			t.Fatalf("db:seed output = %q", out)
		}
		if n := countRows(t, app, "SELECT COUNT(*) FROM users"); n != 11 {
			t.Fatalf("users rows = %d, want 11", n)
		}
		var demo model.User
		if err := app.DB.Default().Where("email = ?", "demo@example.com").First(&demo).Error; err != nil {
			t.Fatalf("load demo user: %v", err)
		}
		if err := auth.CheckPassword(demo, "secret123"); err != nil {
			t.Fatalf("demo password check: %v", err)
		}
	})

	t.Run("seed selected runs only the named seeder", func(t *testing.T) {
		app := newDBOnlyApp(t)
		mustRunCommand(t, app, "db:migrate")
		if out := mustRunCommand(t, app, "db:seed", "users"); !strings.Contains(out, "seed: ok (1)") {
			t.Fatalf("db:seed users output = %q", out)
		}
		if n := countRows(t, app, "SELECT COUNT(*) FROM users WHERE email = ?", "demo@example.com"); n != 1 {
			t.Fatalf("demo user rows = %d, want 1", n)
		}
		if n := countRows(t, app, "SELECT COUNT(*) FROM users"); n != 11 {
			t.Fatalf("users rows = %d, want 11", n)
		}
	})
}

func TestSeedIdempotent(t *testing.T) {
	app := newDBOnlyApp(t)
	mustRunCommand(t, app, "db:migrate")

	if out := mustRunCommand(t, app, "db:seed", "users"); !strings.Contains(out, "seed: ok (1)") {
		t.Fatalf("first db:seed users output = %q", out)
	}
	var first []model.User
	if err := app.DB.Default().Order("id").Find(&first).Error; err != nil {
		t.Fatalf("load users: %v", err)
	}
	if len(first) != 11 {
		t.Fatalf("users after first seed = %d, want 11", len(first))
	}

	if out := mustRunCommand(t, app, "db:seed", "users"); !strings.Contains(out, "seed: ok (1)") {
		t.Fatalf("second db:seed users output = %q", out)
	}
	var second []model.User
	if err := app.DB.Default().Order("id").Find(&second).Error; err != nil {
		t.Fatalf("load users after second seed: %v", err)
	}
	if len(second) != len(first) {
		t.Fatalf("users after second seed = %d, want %d", len(second), len(first))
	}
	for i := range first {
		if second[i].ID != first[i].ID || second[i].Email != first[i].Email ||
			second[i].Name != first[i].Name || second[i].Mobile != first[i].Mobile {
			t.Fatalf("user %d changed after second seed: %+v -> %+v", i, first[i], second[i])
		}
	}
	if n := countRows(t, app, "SELECT COUNT(*) FROM users WHERE email = ?", "demo@example.com"); n != 1 {
		t.Fatalf("demo user rows = %d, want 1", n)
	}
}

func TestSimpleAPIHelp(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, map[string]string{
		"APP_NAME":  "simple-api",
		"APP_DEBUG": "false",
		"HTTP_PORT": "0",
	})
	app, err := appfw.New(ctx, appfw.Options{
		Version: "1.0.0",
		Env:     env,
		Routes: func(r *routing.Engine, a *appfw.App) error {
			if a.DB != nil || a.Redis != nil || a.Cache != nil || a.Queue != nil || a.Filesystem != nil {
				return errors.New("optional modules must stay nil without Options.Modules")
			}
			r.GET("/ping", func(*web.Context) (any, error) {
				return map[string]string{"message": "pong"}, nil
			})
			return nil
		},
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	if app.DB != nil || app.Redis != nil || app.Cache != nil || app.Queue != nil || app.Filesystem != nil {
		t.Fatal("simple API must not initialize optional modules")
	}
	if app.Config.Name != "simple-api" {
		t.Fatalf("App.Config.Name = %q", app.Config.Name)
	}
	if app.Server.Addr != ":0" {
		t.Fatalf("Server.Addr = %q", app.Server.Addr)
	}

	resp := doJSON(t, app.Engine, http.MethodGet, "/ping", nil, "")
	if resp.Code != 0 {
		t.Fatalf("/ping code = %d msg = %q", resp.Code, resp.Msg)
	}
	var data map[string]string
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("decode /ping data: %v", err)
	}
	if data["message"] != "pong" {
		t.Fatalf("/ping data = %#v", data)
	}

	var out, errOut bytes.Buffer
	app.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
	if err := app.Console.Execute(ctx, []string{"--help"}); err != nil {
		t.Fatalf("--help: %v", err)
	}
	help := out.String()
	for _, name := range []string{"serve", "route:list", "schedule:run", "schedule:work"} {
		if !strings.Contains(help, name) {
			t.Fatalf("help missing %q:\n%s", name, help)
		}
	}
	for _, name := range []string{"db:migrate", "db:migrate:rollback", "db:migrate:status", "db:seed", "queue:work"} {
		if strings.Contains(help, name) {
			t.Fatalf("help unexpectedly lists %q:\n%s", name, help)
		}
	}
}

func TestMinimalConfig(t *testing.T) {
	exampleBytes, err := os.ReadFile(".env.example")
	if err != nil {
		t.Fatalf("read .env.example: %v", err)
	}

	activeKeys := make(map[string]string)
	for _, line := range strings.Split(string(exampleBytes), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf(".env.example has malformed line %q", line)
		}
		activeKeys[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	wantKeys := map[string]bool{
		"APP_NAME": true, "APP_ENV": true, "APP_DEBUG": true, "DB_DRIVER": true,
		"QUEUE_DRIVER": true, "CACHE_DRIVER": true, "JWT_SECRET": true,
	}
	for key := range activeKeys {
		if !wantKeys[key] {
			t.Fatalf(".env.example contains non-minimal active key %q", key)
		}
	}
	for key := range wantKeys {
		if _, ok := activeKeys[key]; !ok {
			t.Fatalf(".env.example missing minimal key %q", key)
		}
	}
	if activeKeys["DB_DRIVER"] != "sqlite" {
		t.Fatalf("DB_DRIVER = %q, want sqlite", activeKeys["DB_DRIVER"])
	}
	if len(activeKeys["JWT_SECRET"]) < 32 {
		t.Fatalf("JWT_SECRET length = %d, want >= 32", len(activeKeys["JWT_SECRET"]))
	}

	clearAppEnv(t)
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, ".env"), exampleBytes, 0o600); err != nil {
		t.Fatalf("write temp .env: %v", err)
	}
	t.Chdir(tmp)

	env := config.NewEnv(".env")
	app, err := appfw.New(context.Background(), fullOptions(env, nil))
	if err != nil {
		t.Fatalf("app.New with minimal .env: %v", err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()

	if app.Config.Name != "my-app" || app.Config.Env != "local" || !app.Config.Debug {
		t.Fatalf("App.Config = %+v", app.Config)
	}
	if app.DB == nil || app.Cache == nil || app.Queue == nil || app.Filesystem == nil || app.Redis != nil {
		t.Fatal("full example app should initialize DB/Cache/Queue/Filesystem without Redis")
	}
	if app.Server.Addr != ":8080" {
		t.Fatalf("default Server.Addr = %q, want :8080", app.Server.Addr)
	}
}
