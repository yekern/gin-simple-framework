package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/yekern/gin-simple-framework/apidoc"
	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/filesystem"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/schedule"
	"github.com/yekern/gin-simple-framework/validation"
	"github.com/yekern/gin-simple-framework/web"
	"github.com/yekern/gin-simple-framework/websocket"
)

// newAppTestEnv clears configuration environment variables owned by the app,
// applies values, and returns an Env backed by process env only.
func newAppTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()

	prefixes := []string{
		"APP_", "LOG_", "HTTP_", "CORS_", "SCHEDULE_",
		"DB_", "REDIS_", "CACHE_", "QUEUE_", "FILESYSTEM_", "JWT_", "API_DOCS_", "WEBSOCKET_",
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

type testCommand struct {
	name string
	desc string
	out  string
	run  func(context.Context, *console.Context) error
}

func (c testCommand) Name() string {
	if c.name == "" {
		return "test"
	}
	return c.name
}

func (c testCommand) Description() string { return c.desc }

func (c testCommand) Run(ctx context.Context, cmd *console.Context) error {
	if c.run != nil {
		return c.run(ctx, cmd)
	}
	if c.out != "" {
		cmd.Line(c.out)
	}
	return nil
}

type fakePackage struct {
	name        string
	onConfigure func(env *config.Env)
	onInit      func(ctx context.Context, a *App) error
}

func (p *fakePackage) Name() string { return p.name }

func (p *fakePackage) Configure(env *config.Env) {
	if p.onConfigure != nil {
		p.onConfigure(env)
	}
}

func (p *fakePackage) Init(ctx context.Context, a *App) error {
	if p.onInit != nil {
		return p.onInit(ctx, a)
	}
	return nil
}

type fakeCommandPackage struct {
	*fakePackage
	commands []console.Command
}

func (p *fakeCommandPackage) Commands(*App) []console.Command { return p.commands }

type testSeeder struct {
	name  string
	onRun func()
}

func (s testSeeder) Name() string { return s.name }

func (s testSeeder) Run(context.Context, *gorm.DB) error {
	if s.onRun != nil {
		s.onRun()
	}
	return nil
}

type testJob struct{}

func (testJob) Handle(context.Context) error { return nil }

func TestOptionsWiring(t *testing.T) {
	ctx := context.Background()
	env := newAppTestEnv(t, map[string]string{
		"APP_NAME":            "wired-app",
		"APP_ENV":             "local",
		"APP_DEBUG":           "true",
		"APP_TIMEZONE":        "UTC",
		"APP_LOCALE":          "zh-CN",
		"APP_FALLBACK_LOCALE": "en",
	})

	beforeDefault := slog.Default()
	var events []string
	var gotApp *App
	var validationCalled, closed bool

	app, err := New(ctx, Options{
		Version: "9.9.9",
		Env:     env,
		Messages: map[string]map[string]string{
			"zh-CN": {"greeting": "你好 :name"},
			"en":    {"greeting": "Hello :name"},
		},
		Validation: func(v *validation.Validator) error {
			validationCalled = true
			if v == nil {
				return errors.New("nil validator")
			}
			return nil
		},
		Schedule: func(s *schedule.Schedule, a *App) {
			gotApp = a
			events = append(events, "schedule")
			s.Call("heartbeat", func(context.Context) error { return nil }).EveryMinute()
		},
		Routes: func(r *routing.Engine, a *App) error {
			gotApp = a
			events = append(events, "routes")
			r.GET("/ping", func(*web.Context) (any, error) {
				return map[string]string{"message": "pong"}, nil
			})
			return nil
		},
		Commands: func(a *App) []console.Command {
			gotApp = a
			events = append(events, "commands")
			return []console.Command{testCommand{name: "hello", desc: "say hello", out: "hello wired"}}
		},
		Configure: func(a *App) error {
			gotApp = a
			events = append(events, "configure")
			a.OnClose(func() error {
				closed = true
				return nil
			})
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if slog.Default() != beforeDefault {
		t.Fatal("New must not change slog.Default")
	}

	if app.Env != env {
		t.Fatal("App.Env is not the injected env")
	}
	if app.Config.Name != "wired-app" || app.Config.Env != "local" || !app.Config.Debug || app.Config.Timezone != "UTC" {
		t.Fatalf("unexpected App.Config: %+v", app.Config)
	}
	if app.Logger == nil || app.Translator == nil || app.Validator == nil || app.Schedule == nil ||
		app.Engine == nil || app.Server == nil || app.Console == nil {
		t.Fatal("core fields must be initialized")
	}
	if app.DB != nil || app.Redis != nil || app.Cache != nil || app.Queue != nil ||
		app.Filesystem != nil || app.APIDoc != nil || app.WebSocket != nil {
		t.Fatal("optional modules must be nil without Options.Modules")
	}
	if gotApp != app {
		t.Fatal("callbacks did not receive the built App")
	}
	if !validationCalled {
		t.Fatal("Validation callback was not called")
	}
	if want := "schedule,routes,commands,configure"; strings.Join(events, ",") != want {
		t.Fatalf("callback order = %q, want %q", strings.Join(events, ","), want)
	}
	if got := app.Translator.Translate("en", "greeting", map[string]string{"name": "Ada"}); got != "Hello Ada" {
		t.Fatalf("translate en = %q", got)
	}
	if got := app.Translator.Translate("zh-CN", "greeting", map[string]string{"name": "Ada"}); got != "你好 Ada" {
		t.Fatalf("translate zh-CN = %q", got)
	}

	tasks := app.Schedule.Tasks()
	if len(tasks) != 1 || tasks[0].Name != "heartbeat" {
		t.Fatalf("schedule tasks = %+v", tasks)
	}

	rec := httptest.NewRecorder()
	app.Engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "pong") {
		t.Fatalf("GET /ping = %d %s", rec.Code, rec.Body.String())
	}

	var out, errOut bytes.Buffer
	app.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
	if err := app.Console.Execute(ctx, []string{"hello"}); err != nil {
		t.Fatalf("execute hello: %v", err)
	}
	if !strings.Contains(out.String(), "hello wired") {
		t.Fatalf("hello output = %q", out.String())
	}
	out.Reset()
	if err := app.Console.Execute(ctx, []string{"--version"}); err != nil {
		t.Fatalf("execute --version: %v", err)
	}
	if strings.TrimSpace(out.String()) != "wired-app 9.9.9" {
		t.Fatalf("version output = %q", out.String())
	}
	out.Reset()
	if err := app.Console.Execute(ctx, []string{"--help"}); err != nil {
		t.Fatalf("execute --help: %v", err)
	}
	help := out.String()
	for _, name := range []string{"serve", "route:list", "schedule:run", "schedule:work"} {
		if !strings.Contains(help, name) {
			t.Fatalf("help missing core command %q:\n%s", name, help)
		}
	}
	for _, name := range []string{"db:migrate", "queue:work", "docs:generate"} {
		if strings.Contains(help, name) {
			t.Fatalf("help unexpectedly lists disabled command %q:\n%s", name, help)
		}
	}

	if err := app.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !closed {
		t.Fatal("Configure OnClose callback was not called")
	}

	t.Run("run sets global logger and closes resources", func(t *testing.T) {
		runEnv := newAppTestEnv(t, map[string]string{"APP_NAME": "run-app"})
		oldDefault := slog.Default()
		t.Cleanup(func() { slog.SetDefault(oldDefault) })

		var resourceClosed bool
		pkg := &fakePackage{
			name: "tracker",
			onInit: func(_ context.Context, a *App) error {
				a.OnClose(func() error {
					resourceClosed = true
					return nil
				})
				return nil
			},
		}
		code := Run(ctx, []string{"schedule:run"}, Options{Env: runEnv, Packages: []Package{pkg}})
		if code != 0 {
			t.Fatalf("Run exit code = %d, want 0", code)
		}
		if !resourceClosed {
			t.Fatal("Run did not close resources before returning")
		}
		if slog.Default() == oldDefault {
			t.Fatal("Run must set slog.Default to the app logger")
		}
	})

	t.Run("run failure logs and keeps default logger", func(t *testing.T) {
		badEnv := newAppTestEnv(t, map[string]string{"APP_DEBUG": "not-a-bool"})
		oldDefault := slog.Default()
		var logs bytes.Buffer
		captured := slog.New(slog.NewTextHandler(&logs, nil))
		slog.SetDefault(captured)
		t.Cleanup(func() { slog.SetDefault(oldDefault) })

		code := Run(ctx, []string{"list"}, Options{Env: badEnv})
		if code != 1 {
			t.Fatalf("Run exit code = %d, want 1", code)
		}
		if !strings.Contains(logs.String(), "APP_DEBUG") {
			t.Fatalf("failure log = %q, want APP_DEBUG", logs.String())
		}
		if slog.Default() != captured {
			t.Fatal("failed Run must not replace the global default logger")
		}
	})
}

func TestServerUsesConfiguredLogger(t *testing.T) {
	ctx := context.Background()

	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen occupied port: %v", err)
	}
	defer func() { _ = occupied.Close() }()
	host, port, err := net.SplitHostPort(occupied.Addr().String())
	if err != nil {
		t.Fatalf("split occupied addr: %v", err)
	}

	logFile := filepath.Join(t.TempDir(), "app.log")
	env := newAppTestEnv(t, map[string]string{
		"LOG_LEVEL":  "error",
		"LOG_FORMAT": "json",
		"LOG_MODE":   "single",
		"LOG_FILE":   logFile,
		"HTTP_HOST":  host,
		"HTTP_PORT":  port,
	})

	application, err := New(ctx, Options{Env: env})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	serveErr := application.Server.Run(ctx)
	if serveErr == nil {
		t.Fatal("Server.Run succeeded on an occupied port")
	}
	if err := application.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	output := strings.TrimSpace(string(data))
	if output == "" {
		t.Fatal("log file is empty; server did not use the configured logger")
	}

	var entry map[string]any
	if err := json.Unmarshal([]byte(output), &entry); err != nil {
		t.Fatalf("log entry is not structured JSON: %v\n%s", err, output)
	}
	if entry["level"] != "ERROR" {
		t.Fatalf("log level = %v, want ERROR\n%s", entry["level"], output)
	}
	if entry["msg"] != "http listen failed" {
		t.Fatalf("log msg = %v, want http listen failed\n%s", entry["msg"], output)
	}
	if entry["component"] != "http" {
		t.Fatalf("log component = %v, want http\n%s", entry["component"], output)
	}
	if entry["error"] == nil || entry["error"] == "" {
		t.Fatalf("log error missing\n%s", output)
	}
	if strings.Contains(output, "INFO") {
		t.Fatalf("log file unexpectedly contains flat INFO output:\n%s", output)
	}
}

func TestDefaultHTTPProtection(t *testing.T) {
	ctx := context.Background()

	type recordedCall struct {
		called atomic.Bool
	}
	newApp := func(t *testing.T, values map[string]string) (*App, *recordedCall) {
		t.Helper()
		calls := &recordedCall{}
		application, err := New(ctx, Options{
			Env: newAppTestEnv(t, values),
			Routes: func(r *routing.Engine, _ *App) error {
				r.POST("/echo", func(c *web.Context) (any, error) {
					calls.called.Store(true)
					var payload map[string]any
					if err := c.ShouldBindJSON(&payload); err != nil {
						return nil, err
					}
					return payload, nil
				})
				return nil
			},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(func() {
			if err := application.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
		return application, calls
	}

	postJSON := func(t *testing.T, application *App, body string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/echo", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		application.Engine.ServeHTTP(rec, req)
		var envelope struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode response %q: %v", rec.Body.String(), err)
		}
		return envelope.Code, envelope.Msg
	}

	t.Run("defaults apply read timeout and 1MiB body limit", func(t *testing.T) {
		application, calls := newApp(t, nil)
		if application.Server.ReadHeaderTimeout != 10*time.Second ||
			application.Server.ReadTimeout != 30*time.Second ||
			application.Server.IdleTimeout != 2*time.Minute {
			t.Fatalf("server timeouts = header=%s read=%s idle=%s",
				application.Server.ReadHeaderTimeout, application.Server.ReadTimeout, application.Server.IdleTimeout)
		}
		bodyOfSize := func(size int) string {
			const prefix, suffix = `{"name":"`, `"}`
			return prefix + strings.Repeat("a", size-len(prefix)-len(suffix)) + suffix
		}
		if code, msg := postJSON(t, application, `{"name":"ok"}`); code != 0 || msg != "success" {
			t.Fatalf("small body response = %d %q", code, msg)
		}
		if code, msg := postJSON(t, application, bodyOfSize(1048576)); code != 0 || msg != "success" {
			t.Fatalf("exact 1MiB body response = %d %q", code, msg)
		}
		calls.called.Store(false)
		if code, _ := postJSON(t, application, bodyOfSize(1048577)); code != 41300 {
			t.Fatalf("oversized body code = %d, want 41300", code)
		}
		if calls.called.Load() {
			t.Fatal("handler ran for oversized body")
		}
	})

	t.Run("explicit HTTP_BODY_LIMIT and HTTP_READ_TIMEOUT", func(t *testing.T) {
		application, calls := newApp(t, map[string]string{
			"HTTP_BODY_LIMIT":   "16",
			"HTTP_READ_TIMEOUT": "45s",
		})
		if application.Server.ReadTimeout != 45*time.Second {
			t.Fatalf("ReadTimeout = %s, want 45s", application.Server.ReadTimeout)
		}
		if code, _ := postJSON(t, application, `{"name":"0123456789"}`); code != 41300 {
			t.Fatalf("oversized body code = %d, want 41300", code)
		}
		if calls.called.Load() {
			t.Fatal("handler ran for oversized body")
		}
		if code, msg := postJSON(t, application, `{"a":1}`); code != 0 || msg != "success" {
			t.Fatalf("small body response = %d %q", code, msg)
		}
	})

	t.Run("HTTP_BODY_LIMIT=0 disables the limit", func(t *testing.T) {
		application, _ := newApp(t, map[string]string{"HTTP_BODY_LIMIT": "0"})
		const prefix, suffix = `{"name":"`, `"}`
		big := prefix + strings.Repeat("a", 1048577-len(prefix)-len(suffix)) + suffix
		if code, msg := postJSON(t, application, big); code != 0 || msg != "success" {
			t.Fatalf("response with disabled limit = %d %q", code, msg)
		}
	})

	t.Run("non-positive timeouts and invalid body limit fail startup", func(t *testing.T) {
		cases := []struct{ key, value string }{
			{"HTTP_READ_TIMEOUT", "0s"},
			{"HTTP_READ_TIMEOUT", "-1s"},
			{"HTTP_READ_HEADER_TIMEOUT", "0"},
			{"HTTP_IDLE_TIMEOUT", "-1m"},
			{"HTTP_SHUTDOWN_TIMEOUT", "0s"},
			{"HTTP_BODY_LIMIT", "-1"},
			{"HTTP_BODY_LIMIT", "bad"},
		}
		for _, tc := range cases {
			t.Run(tc.key+"="+tc.value, func(t *testing.T) {
				_, err := New(ctx, Options{Env: newAppTestEnv(t, map[string]string{tc.key: tc.value})})
				if err == nil || !strings.Contains(err.Error(), tc.key) {
					t.Fatalf("error = %v, want %s", err, tc.key)
				}
			})
		}
	})
}

func TestModulesAssembly(t *testing.T) {
	ctx := context.Background()

	helpOf := func(t *testing.T, app *App) string {
		t.Helper()
		var out, errOut bytes.Buffer
		app.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
		var helpOutput string
		for _, command := range []string{"--help", "list"} {
			out.Reset()
			errOut.Reset()
			if err := app.Console.Execute(ctx, []string{command}); err != nil {
				t.Fatalf("%s: %v", command, err)
			}
			help := out.String()
			if command == "--help" {
				helpOutput = help
			}
			for _, name := range []string{"serve", "route:list", "schedule:run", "schedule:work"} {
				if !strings.Contains(help, name) {
					t.Fatalf("%s missing core command %q:\n%s", command, name, help)
				}
			}
		}
		return helpOutput
	}

	t.Run("zero Modules assembles core only and ignores module env", func(t *testing.T) {
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":               "mysql",
			"REDIS_MODE":              "bogus",
			"CACHE_DRIVER":            "missing_driver",
			"QUEUE_TIMEOUT":           "bad",
			"FILESYSTEM_PATH_STYLE":   "maybe",
			"API_DOCS_UI":             "swagger",
			"WEBSOCKET_PING_INTERVAL": "bad",
		})
		app, err := New(ctx, Options{Env: env})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() {
			if err := app.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
		if app.DB != nil || app.Redis != nil || app.Cache != nil || app.Queue != nil ||
			app.Filesystem != nil || app.APIDoc != nil || app.WebSocket != nil {
			t.Fatalf("optional modules must be nil by default: DB=%v Redis=%v Cache=%v Queue=%v FS=%v APIDoc=%v WS=%v",
				app.DB, app.Redis, app.Cache, app.Queue, app.Filesystem, app.APIDoc, app.WebSocket)
		}
		help := helpOf(t, app)
		for _, name := range []string{"db:migrate", "db:seed", "queue:work", "docs:generate"} {
			if strings.Contains(help, name) {
				t.Fatalf("help unexpectedly lists %q:\n%s", name, help)
			}
		}
	})

	t.Run("Database module reads DB config and registers db commands", func(t *testing.T) {
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": filepath.Join(t.TempDir(), "app.sqlite"),
		})
		app, err := New(ctx, Options{Env: env, Modules: Modules{Database: true}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() {
			if err := app.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
		if app.DB == nil {
			t.Fatal("App.DB is nil")
		}
		if app.Redis != nil || app.Cache != nil || app.Queue != nil || app.Filesystem != nil {
			t.Fatal("unselected modules must stay nil")
		}
		help := helpOf(t, app)
		for _, name := range []string{"db:migrate", "db:migrate:rollback", "db:migrate:status", "db:seed"} {
			if !strings.Contains(help, name) {
				t.Fatalf("help missing %q:\n%s", name, help)
			}
		}
		for _, name := range []string{"queue:work", "docs:generate"} {
			if strings.Contains(help, name) {
				t.Fatalf("help unexpectedly lists %q:\n%s", name, help)
			}
		}
	})

	t.Run("Database module without DB config fails startup", func(t *testing.T) {
		_, err := New(ctx, Options{Env: newAppTestEnv(t, nil), Modules: Modules{Database: true}})
		if err == nil {
			t.Fatal("expected startup error when Database is enabled without DB_* config")
		}
	})

	t.Run("Redis module reads config or uses defaults", func(t *testing.T) {
		app, err := New(ctx, Options{
			Env:     newAppTestEnv(t, map[string]string{"REDIS_HOST": "127.0.0.1"}),
			Modules: Modules{Redis: true},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() { _ = app.Close() }()
		if app.Redis == nil {
			t.Fatal("App.Redis is nil")
		}
		if app.DB != nil || app.Cache != nil || app.Queue != nil || app.Filesystem != nil {
			t.Fatal("unselected modules must stay nil")
		}
	})

	t.Run("Cache module defaults to memory without config", func(t *testing.T) {
		app, err := New(ctx, Options{Env: newAppTestEnv(t, nil), Modules: Modules{Cache: true}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() { _ = app.Close() }()
		if app.Cache == nil {
			t.Fatal("App.Cache is nil")
		}
		if app.DB != nil || app.Redis != nil || app.Queue != nil || app.Filesystem != nil {
			t.Fatal("unselected modules must stay nil")
		}
	})

	t.Run("cache drivers require explicitly enabled dependencies", func(t *testing.T) {
		_, err := New(ctx, Options{
			Env:     newAppTestEnv(t, map[string]string{"CACHE_DRIVER": "redis"}),
			Modules: Modules{Cache: true},
		})
		if err == nil || !strings.Contains(err.Error(), "Redis") || !strings.Contains(err.Error(), "Options.Modules.Redis") {
			t.Fatalf("error = %v, want explicit Redis module requirement", err)
		}
		app, err := New(ctx, Options{
			Env:     newAppTestEnv(t, map[string]string{"CACHE_DRIVER": "redis"}),
			Modules: Modules{Cache: true, Redis: true},
		})
		if err != nil {
			t.Fatalf("New with redis cache: %v", err)
		}
		if app.Cache == nil || app.Redis == nil {
			t.Fatal("Cache and Redis must be assembled")
		}
		_ = app.Close()

		_, err = New(ctx, Options{
			Env:     newAppTestEnv(t, map[string]string{"CACHE_DRIVER": "database"}),
			Modules: Modules{Cache: true},
		})
		if err == nil || !strings.Contains(err.Error(), "Database") || !strings.Contains(err.Error(), "Options.Modules.Database") {
			t.Fatalf("error = %v, want explicit Database module requirement", err)
		}
		dbEnv := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  filepath.Join(t.TempDir(), "cache.sqlite"),
			"CACHE_DRIVER": "database",
		})
		app2, err := New(ctx, Options{Env: dbEnv, Modules: Modules{Cache: true, Database: true}})
		if err != nil {
			t.Fatalf("New with database cache: %v", err)
		}
		if app2.Cache == nil || app2.DB == nil {
			t.Fatal("Cache and Database must be assembled")
		}
		_ = app2.Close()
	})

	t.Run("Queue module requires enabled driver dependency", func(t *testing.T) {
		_, err := New(ctx, Options{Env: newAppTestEnv(t, nil), Modules: Modules{Queue: true}})
		if err == nil || !strings.Contains(err.Error(), "Redis") || !strings.Contains(err.Error(), "Options.Modules.Redis") {
			t.Fatalf("error = %v, want explicit Redis module requirement for default redis driver", err)
		}
		app, err := New(ctx, Options{
			Env:     newAppTestEnv(t, map[string]string{"QUEUE_NAME": "emails"}),
			Modules: Modules{Queue: true, Redis: true},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() { _ = app.Close() }()
		if app.Queue == nil || app.Redis == nil {
			t.Fatal("Queue and Redis must be assembled")
		}
		if help := helpOf(t, app); !strings.Contains(help, "queue:work") {
			t.Fatalf("help missing queue:work:\n%s", help)
		}
		_, err = New(ctx, Options{
			Env:     newAppTestEnv(t, map[string]string{"QUEUE_DRIVER": "database"}),
			Modules: Modules{Queue: true},
		})
		if err == nil || !strings.Contains(err.Error(), "Database") || !strings.Contains(err.Error(), "Options.Modules.Database") {
			t.Fatalf("error = %v, want explicit Database module requirement", err)
		}
	})

	t.Run("Filesystem module defaults to local without config", func(t *testing.T) {
		app, err := New(ctx, Options{Env: newAppTestEnv(t, nil), Modules: Modules{Filesystem: true}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() { _ = app.Close() }()
		if app.Filesystem == nil || app.Filesystem.Default() == nil {
			t.Fatal("App.Filesystem is nil")
		}
		if app.DB != nil || app.Redis != nil || app.Cache != nil || app.Queue != nil {
			t.Fatal("unselected modules must stay nil")
		}
	})

	t.Run("WebSocket module builds hub and fails on invalid config", func(t *testing.T) {
		var logs bytes.Buffer
		wsLogger := slog.New(slog.NewTextHandler(&logs, nil))
		app, err := New(ctx, Options{
			Env: newAppTestEnv(t, nil),
			Modules: Modules{WebSocket: &websocket.Options{
				Subprotocols: []string{"chat"},
				Logger:       wsLogger,
			}},
			Routes: func(r *routing.Engine, a *App) error {
				r.GET("/ws", a.WebSocket.Handler(func(*web.Context, *websocket.Conn) error {
					return nil
				}))
				return nil
			},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if app.WebSocket == nil {
			t.Fatal("App.WebSocket is nil")
		}
		if app.DB != nil || app.Redis != nil || app.Cache != nil || app.Queue != nil || app.Filesystem != nil {
			t.Fatal("unselected modules must stay nil")
		}
		rec := httptest.NewRecorder()
		app.Engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ws", nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET /ws without upgrade = %d, want 400", rec.Code)
		}
		if !strings.Contains(logs.String(), "upgrade failed") {
			t.Fatalf("websocket options Logger not honored: %q", logs.String())
		}
		if err := app.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if _, err := app.WebSocket.Broadcast("", map[string]string{"x": "y"}); !errors.Is(err, websocket.ErrClosed) {
			t.Fatalf("Broadcast after Close = %v, want websocket.ErrClosed", err)
		}
		_, err = New(ctx, Options{
			Env:     newAppTestEnv(t, map[string]string{"WEBSOCKET_PING_INTERVAL": "bad"}),
			Modules: Modules{WebSocket: &websocket.Options{}},
		})
		if err == nil || !strings.Contains(err.Error(), "WEBSOCKET_PING_INTERVAL") {
			t.Fatalf("error = %v, want WEBSOCKET_PING_INTERVAL", err)
		}
	})

	t.Run("database queue assembly and commands", func(t *testing.T) {
		var queueEvents int
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  filepath.Join(t.TempDir(), "queue.sqlite"),
			"QUEUE_DRIVER": "database",
		})
		app, err := New(ctx, Options{
			Env:     env,
			Modules: Modules{Database: true, Queue: true},
			Jobs:    []any{testJob{}},
			QueueEvents: func(q *queue.Queue) *queue.Queue {
				queueEvents++
				return q
			},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() {
			if err := app.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
		if app.DB == nil || app.Queue == nil {
			t.Fatal("DB/Queue must be assembled")
		}
		if app.Redis != nil || app.Cache != nil || app.Filesystem != nil {
			t.Fatal("unselected modules must stay nil")
		}
		if queueEvents != 1 {
			t.Fatalf("QueueEvents called %d times, want 1", queueEvents)
		}
		help := helpOf(t, app)
		for _, name := range []string{"db:migrate", "queue:work"} {
			if !strings.Contains(help, name) {
				t.Fatalf("help missing %q:\n%s", name, help)
			}
		}
	})

	t.Run("seeders require Database module", func(t *testing.T) {
		_, err := New(ctx, Options{
			Env:     newAppTestEnv(t, nil),
			Seeders: []database.Seeder{testSeeder{name: "demo"}},
		})
		if err == nil || !strings.Contains(err.Error(), "Database") {
			t.Fatalf("error = %v, want Database hint", err)
		}
		_, err = New(ctx, Options{
			Env:      newAppTestEnv(t, nil),
			Packages: []Package{&fakePackage{name: "database"}},
			Seeders:  []database.Seeder{testSeeder{name: "demo"}},
		})
		if err == nil {
			t.Fatal("custom package named database must not enable built-in database")
		}
	})

	t.Run("seeders allowed with Database module", func(t *testing.T) {
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": filepath.Join(t.TempDir(), "seed.sqlite"),
		})
		app, err := New(ctx, Options{
			Env:     env,
			Modules: Modules{Database: true},
			Seeders: []database.Seeder{testSeeder{name: "demo"}},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if app.DB == nil {
			t.Fatal("App.DB is nil")
		}
		if err := app.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("jobs require Queue module", func(t *testing.T) {
		_, err := New(ctx, Options{
			Env:  newAppTestEnv(t, nil),
			Jobs: []any{testJob{}},
		})
		if err == nil || !strings.Contains(err.Error(), "Queue") {
			t.Fatalf("error = %v, want Queue hint", err)
		}
	})

	t.Run("queue events require Queue module", func(t *testing.T) {
		_, err := New(ctx, Options{
			Env:         newAppTestEnv(t, nil),
			QueueEvents: func(q *queue.Queue) *queue.Queue { return q },
		})
		if err == nil || !strings.Contains(err.Error(), "Queue") {
			t.Fatalf("error = %v, want Queue hint", err)
		}
	})

	t.Run("jobs allowed with Queue module", func(t *testing.T) {
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  filepath.Join(t.TempDir(), "jobs.sqlite"),
			"QUEUE_DRIVER": "database",
		})
		app, err := New(ctx, Options{
			Env:     env,
			Modules: Modules{Database: true, Queue: true},
			Jobs:    []any{testJob{}},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if app.Queue == nil {
			t.Fatal("App.Queue is nil")
		}
		if err := app.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}

func TestPackages(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects invalid list before configure", func(t *testing.T) {
		configured := 0
		valid := &fakePackage{
			name: "valid",
			onConfigure: func(*config.Env) {
				configured++
			},
		}
		for _, tc := range []struct {
			name     string
			packages []Package
		}{
			{name: "nil", packages: []Package{valid, nil}},
			{name: "unnamed", packages: []Package{valid, &fakePackage{name: ""}}},
			{name: "duplicate", packages: []Package{valid, valid}},
		} {
			_, err := New(ctx, Options{Env: newAppTestEnv(t, nil), Packages: tc.packages})
			if err == nil {
				t.Fatalf("%s: expected error", tc.name)
			}
		}
		if configured != 0 {
			t.Fatalf("Configure called %d times for invalid package list", configured)
		}
	})

	t.Run("configure all before init in order", func(t *testing.T) {
		var events []string
		makePkg := func(name string) *fakePackage {
			return &fakePackage{
				name: name,
				onConfigure: func(*config.Env) {
					events = append(events, "configure:"+name)
				},
				onInit: func(context.Context, *App) error {
					events = append(events, "init:"+name)
					return nil
				},
			}
		}
		app, err := New(ctx, Options{
			Env:      newAppTestEnv(t, nil),
			Packages: []Package{makePkg("a"), makePkg("b")},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := app.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if got, want := strings.Join(events, ","), "configure:a,configure:b,init:a,init:b"; got != want {
			t.Fatalf("events = %q, want %q", got, want)
		}
	})

	t.Run("configure errors aggregate and skip init", func(t *testing.T) {
		var events []string
		p1 := &fakePackage{
			name: "p1",
			onConfigure: func(env *config.Env) {
				events = append(events, "configure:p1")
				env.AddError("TEST_BAD", "bad value")
			},
			onInit: func(context.Context, *App) error {
				events = append(events, "init:p1")
				return nil
			},
		}
		p2 := &fakePackage{
			name: "p2",
			onConfigure: func(*config.Env) {
				events = append(events, "configure:p2")
			},
			onInit: func(context.Context, *App) error {
				events = append(events, "init:p2")
				return nil
			},
		}
		_, err := New(ctx, Options{
			Env:      newAppTestEnv(t, nil),
			Packages: []Package{p1, p2},
		})
		if err == nil {
			t.Fatal("expected config error")
		}
		if !strings.Contains(err.Error(), "TEST_BAD") {
			t.Fatalf("error = %v, want TEST_BAD", err)
		}
		if got, want := strings.Join(events, ","), "configure:p1,configure:p2"; got != want {
			t.Fatalf("events = %q, want %q", got, want)
		}
	})

	t.Run("init failure stops and closes initialized in reverse", func(t *testing.T) {
		var events []string
		makePkg := func(name string, initErr error) *fakePackage {
			return &fakePackage{
				name: name,
				onInit: func(_ context.Context, a *App) error {
					events = append(events, "init:"+name)
					if initErr != nil {
						return initErr
					}
					a.OnClose(func() error {
						events = append(events, "close:"+name)
						return nil
					})
					return nil
				},
			}
		}
		boom := errors.New("boom")
		_, err := New(ctx, Options{
			Env: newAppTestEnv(t, nil),
			Packages: []Package{
				makePkg("p1", nil),
				makePkg("p2", nil),
				makePkg("p3", boom),
				makePkg("p4", nil),
			},
		})
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want boom", err)
		}
		want := "init:p1,init:p2,init:p3,close:p2,close:p1"
		if got := strings.Join(events, ","); got != want {
			t.Fatalf("events = %q, want %q", got, want)
		}
	})

	t.Run("custom packages initialize after built-in modules", func(t *testing.T) {
		var builtinsReady bool
		pkg := &fakePackage{
			name: "extension",
			onInit: func(_ context.Context, a *App) error {
				builtinsReady = a.Cache != nil && a.DB != nil && a.Filesystem == nil && a.Redis == nil && a.Queue == nil
				return nil
			},
		}
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": filepath.Join(t.TempDir(), "pkg.sqlite"),
		})
		app, err := New(ctx, Options{Env: env, Modules: Modules{Cache: true, Database: true}, Packages: []Package{pkg}})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := app.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if !builtinsReady {
			t.Fatal("enabled built-in modules were not assembled before custom Init")
		}
	})

	t.Run("commands and options wired into packages", func(t *testing.T) {
		var seederRan bool
		var queueEventCalls int
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":       "sqlite",
			"DB_DATABASE":     filepath.Join(t.TempDir(), "app.sqlite"),
			"CACHE_DRIVER":    "memory",
			"QUEUE_DRIVER":    "database",
			"FILESYSTEM_ROOT": filepath.Join(t.TempDir(), "fs"),
		})
		listedCommands := &fakeCommandPackage{
			fakePackage: &fakePackage{name: "module"},
			commands: []console.Command{
				testCommand{name: "mod:hello", desc: "module command", out: "module hi"},
			},
		}

		app, err := New(ctx, Options{
			Env:      env,
			Modules:  Modules{Database: true, Cache: true, Queue: true, Filesystem: true},
			Packages: []Package{listedCommands},
			Seeders: []database.Seeder{testSeeder{
				name:  "demo",
				onRun: func() { seederRan = true },
			}},
			QueueEvents: func(q *queue.Queue) *queue.Queue {
				queueEventCalls++
				return q
			},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() {
			if err := app.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()

		if app.DB == nil || app.Cache == nil || app.Queue == nil || app.Filesystem == nil {
			t.Fatal("enabled package fields must be non-nil")
		}
		if app.Redis != nil {
			t.Fatal("Redis must stay nil without REDIS_* config")
		}
		if queueEventCalls != 1 {
			t.Fatalf("QueueEvents called %d times, want 1", queueEventCalls)
		}

		var out, errOut bytes.Buffer
		app.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
		if err := app.Console.Execute(ctx, []string{"--help"}); err != nil {
			t.Fatalf("help: %v", err)
		}
		help := out.String()
		for _, name := range []string{
			"serve", "route:list", "schedule:run", "schedule:work",
			"db:migrate", "db:migrate:rollback", "db:migrate:status", "db:seed",
			"queue:work", "mod:hello",
		} {
			if !strings.Contains(help, name) {
				t.Fatalf("help missing %q:\n%s", name, help)
			}
		}
		out.Reset()
		if err := app.Console.Execute(ctx, []string{"mod:hello"}); err != nil {
			t.Fatalf("mod:hello: %v", err)
		}
		if !strings.Contains(out.String(), "module hi") {
			t.Fatalf("mod:hello output = %q", out.String())
		}

		out.Reset()
		if err := app.Console.Execute(ctx, []string{"db:seed"}); err != nil {
			t.Fatalf("db:seed: %v", err)
		}
		if !seederRan {
			t.Fatal("Options.Seeders was not passed to the database package command")
		}
	})

	t.Run("invalid jobs fail queue init", func(t *testing.T) {
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":    "sqlite",
			"DB_DATABASE":  filepath.Join(t.TempDir(), "jobs.sqlite"),
			"QUEUE_DRIVER": "database",
		})
		_, err := New(ctx, Options{
			Env:     env,
			Modules: Modules{Database: true, Queue: true},
			Jobs:    []any{struct{}{}},
		})
		if err == nil {
			t.Fatal("expected invalid job error")
		}
		if !strings.Contains(err.Error(), "Handle") {
			t.Fatalf("error = %v, want Handle hint", err)
		}
	})

	t.Run("each New opens fresh built-in managers", func(t *testing.T) {
		env1 := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": filepath.Join(t.TempDir(), "one.sqlite"),
		})
		app1, err := New(ctx, Options{Env: env1, Modules: Modules{Database: true}})
		if err != nil {
			t.Fatalf("first New: %v", err)
		}
		db1 := app1.DB
		if db1 == nil {
			t.Fatal("first App.DB is nil")
		}
		if err := app1.Close(); err != nil {
			t.Fatalf("first Close: %v", err)
		}

		env2 := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": filepath.Join(t.TempDir(), "two.sqlite"),
		})
		app2, err := New(ctx, Options{Env: env2, Modules: Modules{Database: true}})
		if err != nil {
			t.Fatalf("second New: %v", err)
		}
		defer func() {
			if err := app2.Close(); err != nil {
				t.Errorf("second Close: %v", err)
			}
		}()
		if app2.DB == nil || app2.DB == db1 {
			t.Fatal("built-in managers were shared between apps")
		}
		if err := app2.DB.Default().Exec("CREATE TABLE reuse_check (id integer)").Error; err != nil {
			t.Fatalf("second app database unusable: %v", err)
		}
	})

	t.Run("Packages only adds custom extensions", func(t *testing.T) {
		var initialized bool
		app, err := New(ctx, Options{
			Env: newAppTestEnv(t, nil),
			Packages: []Package{&fakePackage{
				name: "extension",
				onInit: func(context.Context, *App) error {
					initialized = true
					return nil
				},
			}},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		defer func() {
			if err := app.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
		if !initialized {
			t.Fatal("custom package Init was not called")
		}
		if app.DB != nil || app.Redis != nil || app.Cache != nil || app.Queue != nil || app.Filesystem != nil {
			t.Fatal("custom packages must not toggle built-in modules")
		}
	})
}

var testDriverCounter atomic.Uint64

func uniqueTestDriverName(base string) string {
	return base + "_" + strconv.FormatUint(testDriverCounter.Add(1), 10)
}

func TestCustomPackages(t *testing.T) {
	ctx := context.Background()

	t.Run("custom package lifecycle around built-in modules", func(t *testing.T) {
		var events []string
		pkg := &fakePackage{
			name: "custom",
			onConfigure: func(*config.Env) {
				events = append(events, "configure")
			},
			onInit: func(_ context.Context, a *App) error {
				events = append(events, "init")
				if a.DB == nil || a.Cache == nil || a.Filesystem == nil {
					return errors.New("built-in modules not assembled before custom Init")
				}
				if a.Redis != nil || a.Queue != nil {
					return errors.New("unconfigured modules must be nil")
				}
				a.OnClose(func() error {
					events = append(events, "close")
					return nil
				})
				return nil
			},
		}
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":   "sqlite",
			"DB_DATABASE": filepath.Join(t.TempDir(), "custom.sqlite"),
		})
		app, err := New(ctx, Options{
			Env:      env,
			Modules:  Modules{Database: true, Cache: true, Filesystem: true},
			Packages: []Package{pkg},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := app.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if got, want := strings.Join(events, ","), "configure,init,close"; got != want {
			t.Fatalf("events = %q, want %q", got, want)
		}
	})

	t.Run("configure runs before env error check and aggregates built-in errors", func(t *testing.T) {
		var configured, initialized bool
		pkg := &fakePackage{
			name: "custom",
			onConfigure: func(env *config.Env) {
				configured = true
				env.AddError("CUSTOM_BAD", "bad value")
			},
			onInit: func(context.Context, *App) error {
				initialized = true
				return nil
			},
		}
		env := newAppTestEnv(t, map[string]string{"DB_DRIVER": "mysql"})
		_, err := New(ctx, Options{Env: env, Modules: Modules{Database: true}, Packages: []Package{pkg}})
		if err == nil {
			t.Fatal("expected configuration error")
		}
		if !configured {
			t.Fatal("Configure was not called before env.Err check")
		}
		if initialized {
			t.Fatal("Init must not run when env.Err has errors")
		}
		if !strings.Contains(err.Error(), "CUSTOM_BAD") || !strings.Contains(err.Error(), "DB_DATABASE") {
			t.Fatalf("error = %v, want aggregated CUSTOM_BAD and DB_DATABASE", err)
		}
	})

	t.Run("drivers registered in Configure are selected", func(t *testing.T) {
		cases := []struct {
			name       string
			driverBase string
			envKey     string
			invokedErr string
			register   func(string) error
		}{
			{
				name:       "cache",
				driverBase: "app_cfg_cache",
				envKey:     "CACHE_DRIVER",
				invokedErr: "configured cache driver invoked",
				register: func(name string) error {
					return cache.RegisterDriver(name, func(cache.DriverContext) (cache.Store, error) {
						return nil, errors.New("configured cache driver invoked")
					})
				},
			},
			{
				name:       "queue",
				driverBase: "app_cfg_queue",
				envKey:     "QUEUE_DRIVER",
				invokedErr: "configured queue driver invoked",
				register: func(name string) error {
					return queue.RegisterDriver(name, func(queue.DriverContext) (queue.Driver, error) {
						return nil, errors.New("configured queue driver invoked")
					})
				},
			},
			{
				name:       "filesystem",
				driverBase: "app_cfg_fs",
				envKey:     "FILESYSTEM_DRIVER",
				invokedErr: "configured filesystem driver invoked",
				register: func(name string) error {
					return filesystem.RegisterDriver(name, func(filesystem.DriverContext) (filesystem.Driver, error) {
						return nil, errors.New("configured filesystem driver invoked")
					})
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				driver := uniqueTestDriverName(tc.driverBase)
				var registerErr error
				pkg := &fakePackage{
					name: "drivers",
					onConfigure: func(*config.Env) {
						registerErr = tc.register(driver)
					},
				}
				mods := Modules{}
				switch tc.name {
				case "cache":
					mods.Cache = true
				case "queue":
					mods.Queue = true
				case "filesystem":
					mods.Filesystem = true
				}
				_, err := New(ctx, Options{
					Env:      newAppTestEnv(t, map[string]string{tc.envKey: driver}),
					Modules:  mods,
					Packages: []Package{pkg},
				})
				if registerErr != nil {
					t.Fatalf("RegisterDriver: %v", registerErr)
				}
				if err == nil || !strings.Contains(err.Error(), tc.invokedErr) {
					t.Fatalf("error = %v, want %q", err, tc.invokedErr)
				}
			})
		}
	})

	t.Run("driver registered in Init is too late", func(t *testing.T) {
		name := uniqueTestDriverName("app_late_cache")
		pkg := &fakePackage{
			name: "late",
			onInit: func(context.Context, *App) error {
				return cache.RegisterDriver(name, func(cache.DriverContext) (cache.Store, error) {
					return nil, errors.New("should not be used")
				})
			},
		}
		_, err := New(ctx, Options{
			Env:      newAppTestEnv(t, map[string]string{"CACHE_DRIVER": name}),
			Modules:  Modules{Cache: true},
			Packages: []Package{pkg},
		})
		if err == nil || !strings.Contains(err.Error(), "not registered") {
			t.Fatalf("error = %v, want not registered", err)
		}
	})
}

func TestCloseWebSocketBeforePackages(t *testing.T) {
	ctx := context.Background()

	t.Run("Close closes hub before package and configure closers", func(t *testing.T) {
		var events []string
		var pkgSawClosed, configureSawClosed bool
		pkg := &fakePackage{
			name: "observer",
			onInit: func(_ context.Context, a *App) error {
				a.OnClose(func() error {
					events = append(events, "package")
					_, err := a.WebSocket.Broadcast("", map[string]string{"x": "y"})
					pkgSawClosed = errors.Is(err, websocket.ErrClosed)
					return nil
				})
				return nil
			},
		}
		application, err := New(ctx, Options{
			Env:      newAppTestEnv(t, nil),
			Modules:  Modules{WebSocket: &websocket.Options{}},
			Packages: []Package{pkg},
			Configure: func(a *App) error {
				a.OnClose(func() error {
					events = append(events, "configure")
					_, err := a.WebSocket.Broadcast("", map[string]string{"x": "y"})
					configureSawClosed = errors.Is(err, websocket.ErrClosed)
					return nil
				})
				return nil
			},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if err := application.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if !pkgSawClosed || !configureSawClosed {
			t.Fatalf("hub not closed before closers: package=%v configure=%v", pkgSawClosed, configureSawClosed)
		}
		if got, want := strings.Join(events, ","), "configure,package"; got != want {
			t.Fatalf("close order = %q, want %q", got, want)
		}
		if err := application.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		if got := strings.Join(events, ","); got != "configure,package" {
			t.Fatalf("second Close re-ran closers: %q", got)
		}
	})

	t.Run("New failure rollback closes hub before package closers", func(t *testing.T) {
		var events []string
		var sawClosed bool
		pkg := &fakePackage{
			name: "observer",
			onInit: func(_ context.Context, a *App) error {
				a.OnClose(func() error {
					events = append(events, "package")
					_, err := a.WebSocket.Broadcast("", map[string]string{"x": "y"})
					sawClosed = errors.Is(err, websocket.ErrClosed)
					return nil
				})
				return nil
			},
		}
		routeErr := errors.New("routes failed")
		_, err := New(ctx, Options{
			Env:      newAppTestEnv(t, nil),
			Modules:  Modules{WebSocket: &websocket.Options{}},
			Packages: []Package{pkg},
			Routes: func(*routing.Engine, *App) error {
				return routeErr
			},
		})
		if !errors.Is(err, routeErr) {
			t.Fatalf("New error = %v, want route failure", err)
		}
		if !sawClosed {
			t.Fatal("failure rollback closed package before hub")
		}
		if got, want := strings.Join(events, ","), "package"; got != want {
			t.Fatalf("rollback events = %q, want %q", got, want)
		}
	})
}

func TestClose(t *testing.T) {
	ctx := context.Background()

	t.Run("reverse order joins errors and is idempotent", func(t *testing.T) {
		errFirst := errors.New("first")
		errSecond := errors.New("second")
		var order []string

		app := &App{}
		app.OnClose(func() error {
			order = append(order, "first")
			return errFirst
		})
		app.OnClose(nil)
		app.OnClose(func() error {
			order = append(order, "second")
			return errSecond
		})

		err := app.Close()
		if !errors.Is(err, errFirst) || !errors.Is(err, errSecond) {
			t.Fatalf("Close error = %v, want both joined errors", err)
		}
		if got, want := strings.Join(order, ","), "second,first"; got != want {
			t.Fatalf("close order = %q, want %q", got, want)
		}
		if err := app.Close(); err != nil {
			t.Fatalf("second Close = %v, want nil", err)
		}
		if len(order) != 2 {
			t.Fatalf("closers ran again: %v", order)
		}
	})

	t.Run("New registers logger and package closers", func(t *testing.T) {
		var closed bool
		pkg := &fakePackage{
			name: "resource",
			onInit: func(_ context.Context, a *App) error {
				a.OnClose(func() error {
					closed = true
					return nil
				})
				return nil
			},
		}
		app, err := New(ctx, Options{
			Env:      newAppTestEnv(t, nil),
			Packages: []Package{pkg},
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if len(app.closers) != 2 {
			t.Fatalf("registered closers = %d, want logger + package", len(app.closers))
		}
		if err := app.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if !closed {
			t.Fatal("package closer was not called")
		}
		if len(app.closers) != 0 {
			t.Fatalf("closers not cleared after Close: %d", len(app.closers))
		}
		if err := app.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
	})

	t.Run("New failure path closes initialized resources", func(t *testing.T) {
		var events []string
		pkg := &fakePackage{
			name: "resource",
			onInit: func(_ context.Context, a *App) error {
				a.OnClose(func() error {
					events = append(events, "close:resource")
					return nil
				})
				return nil
			},
		}
		routeErr := errors.New("route failed")
		_, err := New(ctx, Options{
			Env:      newAppTestEnv(t, nil),
			Packages: []Package{pkg},
			Routes: func(*routing.Engine, *App) error {
				return routeErr
			},
		})
		if !errors.Is(err, routeErr) {
			t.Fatalf("New error = %v, want route failure", err)
		}
		if got, want := strings.Join(events, ","), "close:resource"; got != want {
			t.Fatalf("events = %q, want %q", got, want)
		}

		events = nil
		configureErr := errors.New("configure failed")
		_, err = New(ctx, Options{
			Env:      newAppTestEnv(t, nil),
			Packages: []Package{pkg},
			Configure: func(*App) error {
				return configureErr
			},
		})
		if !errors.Is(err, configureErr) {
			t.Fatalf("New error = %v, want configure failure", err)
		}
		if got, want := strings.Join(events, ","), "close:resource"; got != want {
			t.Fatalf("events = %q, want %q", got, want)
		}
	})
}

func TestLazyConnections(t *testing.T) {
	for _, driver := range []string{"mysql", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			closedAddr := ln.Addr().String()
			_ = ln.Close()
			host, portText, err := net.SplitHostPort(closedAddr)
			if err != nil {
				t.Fatalf("split closed addr: %v", err)
			}
			port, err := strconv.Atoi(portText)
			if err != nil {
				t.Fatalf("parse closed port: %v", err)
			}

			env := newAppTestEnv(t, map[string]string{
				"DB_DRIVER":      driver,
				"DB_HOST":        host,
				"DB_PORT":        strconv.Itoa(port),
				"DB_USER":        "app",
				"DB_PASSWORD":    "lazy-secret-password",
				"DB_DATABASE":    "appdb",
				"REDIS_HOST":     host,
				"REDIS_PORT":     strconv.Itoa(port),
				"REDIS_PASSWORD": "redis-secret-password",
			})
			ctx := context.Background()
			app, err := New(ctx, Options{Env: env, Modules: Modules{Database: true, Redis: true}})
			if err != nil {
				t.Fatalf("New with unreachable services = %v, want lazy start", err)
			}
			defer func() {
				if err := app.Close(); err != nil {
					t.Fatalf("Close = %v", err)
				}
			}()
			if app.DB == nil || app.Redis == nil {
				t.Fatalf("enabled modules are nil: DB=%v Redis=%v", app.DB, app.Redis)
			}

			var out, errOut bytes.Buffer
			app.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
			for _, command := range []string{"--help", "list"} {
				out.Reset()
				errOut.Reset()
				if err := app.Console.Execute(ctx, []string{command}); err != nil {
					t.Fatalf("%s = %v", command, err)
				}
				if !strings.Contains(out.String(), "db:migrate") {
					t.Fatalf("%s missing db package commands:\n%s", command, out.String())
				}
			}

			queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			var one int
			if err := app.DB.Default().WithContext(queryCtx).Raw("SELECT 1").Scan(&one).Error; err == nil {
				t.Fatal("first DB query succeeded without a server")
			}
			if err := app.Redis.Default().Ping(queryCtx); err == nil {
				t.Fatal("first Redis command succeeded without a server")
			}
		})
	}
}

func TestAppCORSValidationBeforeModules(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name   string
		values map[string]string
		key    string
	}{
		{
			name: "wildcard with credentials",
			values: map[string]string{
				"CORS_ALLOWED_ORIGINS":   "*",
				"CORS_ALLOW_CREDENTIALS": "true",
			},
			key: "CORS_ALLOWED_ORIGINS",
		},
		{
			name:   "negative max age",
			values: map[string]string{"CORS_MAX_AGE": "-1m"},
			key:    "CORS_MAX_AGE",
		},
		{
			name:   "invalid origin",
			values: map[string]string{"CORS_ALLOWED_ORIGINS": "app.example.com"},
			key:    "CORS_ALLOWED_ORIGINS",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "cors.sqlite")
			values := map[string]string{
				"DB_DRIVER":   "sqlite",
				"DB_DATABASE": dbPath,
			}
			for key, value := range tc.values {
				values[key] = value
			}
			var configured, initialized bool
			pkg := &fakePackage{
				name:        "cors-check",
				onConfigure: func(*config.Env) { configured = true },
				onInit: func(context.Context, *App) error {
					initialized = true
					return nil
				},
			}
			_, err := New(ctx, Options{
				Env:      newAppTestEnv(t, values),
				Modules:  Modules{Database: true},
				Packages: []Package{pkg},
			})
			if err == nil {
				t.Fatal("expected CORS configuration error")
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("error = %v, want key %s", err, tc.key)
			}
			if configured {
				t.Fatal("Package.Configure ran despite invalid CORS")
			}
			if initialized {
				t.Fatal("Package.Init ran despite invalid CORS")
			}
			if _, statErr := os.Stat(dbPath); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("SQLite file exists after invalid CORS: stat err = %v", statErr)
			}
		})
	}
}

func TestConfigErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("core config errors fail early", func(t *testing.T) {
		cases := []struct {
			name   string
			values map[string]string
			key    string
		}{
			{name: "invalid app debug", values: map[string]string{"APP_DEBUG": "maybe"}, key: "APP_DEBUG"},
			{name: "invalid timezone", values: map[string]string{"APP_TIMEZONE": "Not/AZone"}, key: "APP_TIMEZONE"},
			{name: "invalid schedule timeout", values: map[string]string{"SCHEDULE_TIMEOUT": "bad"}, key: "SCHEDULE_TIMEOUT"},
			{name: "invalid http timeout", values: map[string]string{"HTTP_SHUTDOWN_TIMEOUT": "bad"}, key: "HTTP_SHUTDOWN_TIMEOUT"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := New(ctx, Options{Env: newAppTestEnv(t, tc.values)})
				if err == nil {
					t.Fatal("expected configuration error")
				}
				if !strings.Contains(err.Error(), tc.key) {
					t.Fatalf("error = %v, want key %s", err, tc.key)
				}
			})
		}
	})

	t.Run("missing database hides password", func(t *testing.T) {
		const password = "top-secret-password"
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":   "mysql",
			"DB_HOST":     "127.0.0.1",
			"DB_USER":     "app",
			"DB_PASSWORD": password,
		})
		_, err := New(ctx, Options{Env: env, Modules: Modules{Database: true}})
		if err == nil {
			t.Fatal("expected DB_DATABASE error")
		}
		if !strings.Contains(err.Error(), "DB_DATABASE") {
			t.Fatalf("error = %v, want DB_DATABASE", err)
		}
		if strings.Contains(err.Error(), password) {
			t.Fatalf("error leaked password: %v", err)
		}
	})

	t.Run("invalid enabled module config", func(t *testing.T) {
		env := newAppTestEnv(t, map[string]string{
			"DB_DRIVER":   "mysql",
			"DB_DATABASE": "appdb",
			"DB_PORT":     "not-a-port",
		})
		_, err := New(ctx, Options{Env: env, Modules: Modules{Database: true}})
		if err == nil || !strings.Contains(err.Error(), "DB_PORT") {
			t.Fatalf("error = %v, want DB_PORT", err)
		}
	})

	t.Run("dependency and driver failures", func(t *testing.T) {
		cases := []struct {
			name    string
			values  map[string]string
			modules Modules
			want    string
		}{
			{
				name:    "cache database driver without database module",
				values:  map[string]string{"CACHE_DRIVER": "database"},
				modules: Modules{Cache: true},
				want:    "Options.Modules.Database",
			},
			{
				name:    "queue database driver without database module",
				values:  map[string]string{"QUEUE_DRIVER": "database"},
				modules: Modules{Queue: true},
				want:    "Options.Modules.Database",
			},
			{
				name:    "unknown cache driver",
				values:  map[string]string{"CACHE_DRIVER": "missing_driver"},
				modules: Modules{Cache: true},
				want:    "not registered",
			},
			{
				name:    "unknown queue driver",
				values:  map[string]string{"QUEUE_DRIVER": "missing_driver"},
				modules: Modules{Queue: true},
				want:    "not registered",
			},
			{
				name:    "invalid redis mode",
				values:  map[string]string{"REDIS_MODE": "bogus"},
				modules: Modules{Redis: true},
				want:    "MODE",
			},
			{
				name:    "invalid queue timeout",
				values:  map[string]string{"QUEUE_TIMEOUT": "not-a-duration"},
				modules: Modules{Queue: true},
				want:    "QUEUE_TIMEOUT",
			},
			{
				name:    "invalid filesystem path style",
				values:  map[string]string{"FILESYSTEM_PATH_STYLE": "maybe"},
				modules: Modules{Filesystem: true},
				want:    "FILESYSTEM_PATH_STYLE",
			},
			{
				name:    "invalid database port",
				values:  map[string]string{"DB_DRIVER": "mysql", "DB_DATABASE": "app", "DB_PORT": "bad"},
				modules: Modules{Database: true},
				want:    "DB_PORT",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := New(ctx, Options{Env: newAppTestEnv(t, tc.values), Modules: tc.modules})
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error = %v, want %q", err, tc.want)
				}
			})
		}
	})

	t.Run("logging init failure", func(t *testing.T) {
		env := newAppTestEnv(t, map[string]string{"LOG_LEVEL": "verbose"})
		_, err := New(ctx, Options{Env: env})
		if err == nil {
			t.Fatal("expected logging error")
		}
		if !strings.Contains(err.Error(), "level") {
			t.Fatalf("error = %v, want level error", err)
		}
	})

	t.Run("cors validation failure", func(t *testing.T) {
		env := newAppTestEnv(t, map[string]string{
			"CORS_ALLOWED_ORIGINS":   "*",
			"CORS_ALLOW_CREDENTIALS": "true",
		})
		_, err := New(ctx, Options{Env: env})
		if err == nil || !strings.Contains(err.Error(), "CORS") {
			t.Fatalf("error = %v, want CORS error", err)
		}
	})

	t.Run("i18n message error", func(t *testing.T) {
		_, err := New(ctx, Options{
			Env: newAppTestEnv(t, nil),
			Messages: map[string]map[string]string{
				"en": {"": "empty key"},
			},
		})
		if err == nil || !strings.Contains(err.Error(), "i18n") {
			t.Fatalf("error = %v, want i18n error", err)
		}
	})

	t.Run("validation extension error", func(t *testing.T) {
		validationErr := errors.New("bad rule")
		_, err := New(ctx, Options{
			Env: newAppTestEnv(t, nil),
			Validation: func(*validation.Validator) error {
				return validationErr
			},
		})
		if !errors.Is(err, validationErr) {
			t.Fatalf("error = %v, want validation failure", err)
		}
	})

	t.Run("routes failure propagates", func(t *testing.T) {
		routeErr := errors.New("auth guard invalid")
		_, err := New(ctx, Options{
			Env: newAppTestEnv(t, nil),
			Routes: func(*routing.Engine, *App) error {
				return routeErr
			},
		})
		if !errors.Is(err, routeErr) {
			t.Fatalf("error = %v, want route failure", err)
		}
	})

	t.Run("command registration failure", func(t *testing.T) {
		_, err := New(ctx, Options{
			Env: newAppTestEnv(t, nil),
			Commands: func(*App) []console.Command {
				return []console.Command{
					testCommand{name: "dup"},
					testCommand{name: "dup"},
				}
			},
		})
		if err == nil || !strings.Contains(err.Error(), "dup") {
			t.Fatalf("error = %v, want duplicate command error", err)
		}
	})
}

func TestAPIDocAssembly(t *testing.T) {
	ctx := context.Background()

	isNotFound := func(t *testing.T, rec *httptest.ResponseRecorder) bool {
		t.Helper()
		return rec.Code == http.StatusNotFound || strings.Contains(rec.Body.String(), "40400")
	}

	helpOf := func(t *testing.T, a *App) string {
		t.Helper()
		var out, errOut bytes.Buffer
		a.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
		if err := a.Console.Execute(ctx, []string{"--help"}); err != nil {
			t.Fatalf("--help: %v", err)
		}
		return out.String()
	}

	serve := func(t *testing.T, a *App, path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		a.Engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	newApp := func(t *testing.T, values map[string]string, opts Options) *App {
		t.Helper()
		opts.Env = newAppTestEnv(t, values)
		a, err := New(ctx, opts)
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(func() { _ = a.Close() })
		return a
	}

	t.Run("disabled by default ignores API_DOCS keys", func(t *testing.T) {
		a := newApp(t, map[string]string{"API_DOCS_UI": "swagger", "API_DOCS_PATH": "bad"}, Options{})
		if a.APIDoc != nil {
			t.Fatalf("APIDoc = %+v, want nil", a.APIDoc)
		}
		if help := helpOf(t, a); strings.Contains(help, "docs:generate") {
			t.Fatalf("help unexpectedly lists docs:generate:\n%s", help)
		}
		if rec := serve(t, a, "/openapi.json"); !isNotFound(t, rec) {
			t.Fatalf("GET /openapi.json = %d %s, want not found", rec.Code, rec.Body.String())
		}
		if rec := serve(t, a, "/docs"); !isNotFound(t, rec) {
			t.Fatalf("GET /docs = %d %s, want not found", rec.Code, rec.Body.String())
		}
	})

	t.Run("Modules.APIDoc enables with defaults and registers docs:generate", func(t *testing.T) {
		a := newApp(t, nil, Options{
			Modules: Modules{APIDoc: &apidoc.Options{}},
			Routes: func(r *routing.Engine, a *App) error {
				r.GET("/ping", func(*web.Context) (any, error) {
					return map[string]string{"message": "pong"}, nil
				}).Name("ping").Summary("Ping")
				return nil
			},
		})
		if a.APIDoc == nil || a.APIDoc.Path != "/docs" || a.APIDoc.SpecPath != "/openapi.json" {
			t.Fatalf("APIDoc = %+v", a.APIDoc)
		}

		rec := serve(t, a, "/openapi.json")
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("GET /openapi.json = %d %q", rec.Code, rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("X-Request-ID") == "" {
			t.Fatal("global middleware not applied to docs endpoint")
		}
		var doc struct {
			OpenAPI string `json:"openapi"`
			Info    struct {
				Title   string `json:"title"`
				Version string `json:"version"`
			} `json:"info"`
			Paths map[string]any `json:"paths"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("spec JSON: %v", err)
		}
		if doc.OpenAPI != "3.0.3" || doc.Info.Title != "API" || doc.Info.Version != "dev" {
			t.Fatalf("doc header = %+v", doc.Info)
		}
		if _, ok := doc.Paths["/ping"]; !ok {
			t.Fatalf("paths missing /ping: %#v", doc.Paths)
		}
		for _, hidden := range []string{"/openapi.json", "/docs"} {
			if _, ok := doc.Paths[hidden]; ok {
				t.Fatalf("docs endpoint %q leaked into spec", hidden)
			}
		}

		page := serve(t, a, "/docs")
		if page.Code != http.StatusOK || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("GET /docs = %d %q", page.Code, page.Header().Get("Content-Type"))
		}
		if body := page.Body.String(); !strings.Contains(body, `data-url="/openapi.json"`) || !strings.Contains(body, "<title>API</title>") {
			t.Fatalf("scalar page = %s", body)
		}

		if help := helpOf(t, a); !strings.Contains(help, "docs:generate") {
			t.Fatalf("help missing docs:generate:\n%s", help)
		}
		target := filepath.Join(t.TempDir(), "nested", "openapi.json")
		var out, errOut bytes.Buffer
		a.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
		if err := a.Console.Execute(ctx, []string{"docs:generate", "--out", target}); err != nil {
			t.Fatalf("docs:generate: %v (stderr=%q)", err, errOut.String())
		}
		data, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read generated file: %v", err)
		}
		var generated struct {
			Paths map[string]any `json:"paths"`
		}
		if err := json.Unmarshal(data, &generated); err != nil {
			t.Fatalf("generated JSON: %v", err)
		}
		if _, ok := generated.Paths["/ping"]; !ok {
			t.Fatalf("generated paths missing /ping: %#v", generated.Paths)
		}
	})

	t.Run("custom env config and APIDoc options apply to runtime and CLI", func(t *testing.T) {
		a := newApp(t, map[string]string{
			"API_DOCS_PATH":      "/reference",
			"API_DOCS_SPEC_PATH": "/spec.json",
		}, Options{
			Modules: Modules{APIDoc: &apidoc.Options{Title: "Custom Docs", Version: "9.9.9"}},
		})
		rec := serve(t, a, "/spec.json")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /spec.json = %d %s", rec.Code, rec.Body.String())
		}
		if body := rec.Body.String(); !strings.Contains(body, `"title": "Custom Docs"`) || !strings.Contains(body, `"version": "9.9.9"`) {
			t.Fatalf("spec = %s", body)
		}
		page := serve(t, a, "/reference")
		if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "<title>Custom Docs</title>") {
			t.Fatalf("GET /reference = %d %s", page.Code, page.Body.String())
		}
		var out, errOut bytes.Buffer
		a.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
		if err := a.Console.Execute(ctx, []string{"docs:generate"}); err != nil {
			t.Fatalf("docs:generate: %v", err)
		}
		if !strings.Contains(out.String(), `"title": "Custom Docs"`) || !strings.Contains(out.String(), `"version": "9.9.9"`) {
			t.Fatalf("cli output = %s", out.String())
		}
	})

	t.Run("UI none registers spec only", func(t *testing.T) {
		a := newApp(t, map[string]string{"API_DOCS_UI": "none"}, Options{
			Modules: Modules{APIDoc: &apidoc.Options{}},
		})
		if rec := serve(t, a, "/openapi.json"); rec.Code != http.StatusOK {
			t.Fatalf("GET /openapi.json = %d", rec.Code)
		}
		if rec := serve(t, a, "/docs"); !isNotFound(t, rec) {
			t.Fatalf("GET /docs = %d %s, want not found", rec.Code, rec.Body.String())
		}
	})

	t.Run("multi-document options mount specs and register docs:generate", func(t *testing.T) {
		a := newApp(t, nil, Options{
			Modules: Modules{APIDoc: &apidoc.Options{Docs: []apidoc.Doc{
				{Slug: "admin", Title: "管理后台 API", IncludePrefixes: []string{"/api/admin"}},
				{Slug: "app", IncludePrefixes: []string{"/api/app"}},
			}}},
			Routes: func(r *routing.Engine, a *App) error {
				r.GET("/api/admin/stats", func(*web.Context) (any, error) {
					return map[string]int{"users": 0}, nil
				}).Name("admin.stats").Summary("Admin stats")
				r.GET("/api/app/home", func(*web.Context) (any, error) {
					return map[string]string{"status": "ok"}, nil
				}).Name("app.home").Summary("App home")
				return nil
			},
		})

		specs := []struct {
			path      string
			wantTitle string
			wantPath  string
			notPath   string
		}{
			{path: "/openapi/admin.json", wantTitle: "管理后台 API", wantPath: "/api/admin/stats", notPath: "/api/app/home"},
			{path: "/openapi/app.json", wantTitle: "app", wantPath: "/api/app/home", notPath: "/api/admin/stats"},
		}
		for _, tc := range specs {
			rec := serve(t, a, tc.path)
			if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("GET %s = %d %q", tc.path, rec.Code, rec.Header().Get("Content-Type"))
			}
			var doc struct {
				Info struct {
					Title string `json:"title"`
				} `json:"info"`
				Paths map[string]any `json:"paths"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
				t.Fatalf("%s JSON: %v", tc.path, err)
			}
			if doc.Info.Title != tc.wantTitle {
				t.Fatalf("%s title = %q, want %q", tc.path, doc.Info.Title, tc.wantTitle)
			}
			if _, ok := doc.Paths[tc.wantPath]; !ok {
				t.Fatalf("%s paths missing %s: %#v", tc.path, tc.wantPath, doc.Paths)
			}
			if _, ok := doc.Paths[tc.notPath]; ok {
				t.Fatalf("%s paths includes %s: %#v", tc.path, tc.notPath, doc.Paths)
			}
			for _, endpoint := range []string{tc.path, "/docs"} {
				if _, ok := doc.Paths[endpoint]; ok {
					t.Fatalf("%s paths includes documentation endpoint %s", tc.path, endpoint)
				}
			}
		}

		page := serve(t, a, "/docs")
		if page.Code != http.StatusOK {
			t.Fatalf("GET /docs = %d %s", page.Code, page.Body.String())
		}
		pageBody := page.Body.String()
		if !strings.Contains(pageBody, "data-configuration=") || strings.Contains(pageBody, "data-url=") {
			t.Fatalf("multi-document scalar page should use data-configuration:\n%s", pageBody)
		}
		for _, want := range []string{"/openapi/admin.json", "/openapi/app.json", "<title>API Documentation</title>"} {
			if !strings.Contains(pageBody, want) {
				t.Errorf("scalar page missing %q:\n%s", want, pageBody)
			}
		}

		var out, errOut bytes.Buffer
		a.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
		if err := a.Console.Execute(ctx, []string{"docs:generate", "--doc", "admin"}); err != nil {
			t.Fatalf("docs:generate --doc admin: %v (stderr=%q)", err, errOut.String())
		}
		if !strings.Contains(out.String(), `"title": "管理后台 API"`) || !strings.Contains(out.String(), `"/api/admin/stats"`) {
			t.Fatalf("cli --doc admin output = %s", out.String())
		}

		dir := filepath.Join(t.TempDir(), "specs")
		out.Reset()
		errOut.Reset()
		a.Console.SetIO(bytes.NewReader(nil), &out, &errOut)
		if err := a.Console.Execute(ctx, []string{"docs:generate", "--out", dir}); err != nil {
			t.Fatalf("docs:generate --out dir: %v (stderr=%q)", err, errOut.String())
		}
		for _, file := range []struct {
			name      string
			wantTitle string
		}{
			{name: "admin.json", wantTitle: "管理后台 API"},
			{name: "app.json", wantTitle: "app"},
		} {
			data, err := os.ReadFile(filepath.Join(dir, file.name))
			if err != nil {
				t.Fatalf("read %s: %v", file.name, err)
			}
			var doc struct {
				Info struct {
					Title string `json:"title"`
				} `json:"info"`
			}
			if err := json.Unmarshal(data, &doc); err != nil {
				t.Fatalf("%s JSON: %v", file.name, err)
			}
			if doc.Info.Title != file.wantTitle {
				t.Fatalf("%s title = %q, want %q", file.name, doc.Info.Title, file.wantTitle)
			}
		}
	})

	t.Run("invalid API_DOCS value fails startup when APIDoc enabled", func(t *testing.T) {
		_, err := New(ctx, Options{
			Env:     newAppTestEnv(t, map[string]string{"API_DOCS_UI": "swagger"}),
			Modules: Modules{APIDoc: &apidoc.Options{}},
		})
		if err == nil || !strings.Contains(err.Error(), "API_DOCS_UI") {
			t.Fatalf("error = %v, want API_DOCS_UI error", err)
		}
	})
}
