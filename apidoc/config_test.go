package apidoc

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

var apidocEnvKeys = []string{
	"API_DOCS_PATH",
	"API_DOCS_SPEC_PATH",
	"API_DOCS_UI",
	"API_DOCS_SCALAR_JS_URL",
}

func apidocTestEnv(t *testing.T, values map[string]string) *config.Env {
	t.Helper()
	for _, key := range apidocEnvKeys {
		old, had := os.LookupEnv(key)
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(key, old)
			} else {
				_ = os.Unsetenv(key)
			}
		})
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

func TestConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		cfg := DefaultConfig()
		if cfg.Path != "/docs" || cfg.SpecPath != "/openapi.json" || cfg.UI != "scalar" ||
			cfg.ScalarJSURL != DefaultScalarJSURL {
			t.Fatalf("DefaultConfig = %+v", cfg)
		}
		if DefaultScalarJSURL != "https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.88.2/dist/browser/standalone.js" {
			t.Fatalf("DefaultScalarJSURL = %q", DefaultScalarJSURL)
		}

		env := apidocTestEnv(t, nil)
		fromEnv := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if fromEnv.Path != "/docs" || fromEnv.SpecPath != "/openapi.json" || fromEnv.UI != "scalar" ||
			fromEnv.ScalarJSURL != DefaultScalarJSURL {
			t.Fatalf("ConfigFromEnv defaults = %+v", fromEnv)
		}
	})

	t.Run("explicit empty values fall back without error", func(t *testing.T) {
		env := apidocTestEnv(t, map[string]string{
			"API_DOCS_PATH":          "",
			"API_DOCS_SPEC_PATH":     "",
			"API_DOCS_UI":            "",
			"API_DOCS_SCALAR_JS_URL": "",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Path != "/docs" || cfg.SpecPath != "/openapi.json" || cfg.UI != "scalar" ||
			cfg.ScalarJSURL != DefaultScalarJSURL {
			t.Fatalf("Config = %+v", cfg)
		}
	})

	t.Run("valid custom values", func(t *testing.T) {
		env := apidocTestEnv(t, map[string]string{
			"API_DOCS_PATH":          "/api/docs",
			"API_DOCS_SPEC_PATH":     "/api/spec.json",
			"API_DOCS_UI":            "none",
			"API_DOCS_SCALAR_JS_URL": "/static/scalar.js",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if cfg.Path != "/api/docs" || cfg.SpecPath != "/api/spec.json" || cfg.UI != "none" ||
			cfg.ScalarJSURL != "/static/scalar.js" {
			t.Fatalf("Config = %+v", cfg)
		}

		env2 := apidocTestEnv(t, map[string]string{
			"API_DOCS_UI":            "scalar",
			"API_DOCS_SCALAR_JS_URL": "https://cdn.example.com/scalar.js",
		})
		cfg2 := ConfigFromEnv(env2)
		if err := env2.Err(); err != nil {
			t.Fatalf("env2.Err = %v", err)
		}
		if cfg2.UI != "scalar" || cfg2.ScalarJSURL != "https://cdn.example.com/scalar.js" {
			t.Fatalf("Config2 = %+v", cfg2)
		}
	})

	t.Run("invalid values record errors and fall back", func(t *testing.T) {
		cases := []struct {
			name  string
			key   string
			value string
			check func(Config) bool
		}{
			{"path missing slash", "API_DOCS_PATH", "docs", func(c Config) bool { return c.Path == "/docs" }},
			{"path with whitespace", "API_DOCS_PATH", "/do cs", func(c Config) bool { return c.Path == "/docs" }},
			{"spec path missing slash", "API_DOCS_SPEC_PATH", "openapi.json", func(c Config) bool { return c.SpecPath == "/openapi.json" }},
			{"unknown ui", "API_DOCS_UI", "swagger", func(c Config) bool { return c.UI == "scalar" }},
			{"js protocol relative", "API_DOCS_SCALAR_JS_URL", "//evil.example/x.js", func(c Config) bool { return c.ScalarJSURL == DefaultScalarJSURL }},
			{"js relative", "API_DOCS_SCALAR_JS_URL", "scalar.js", func(c Config) bool { return c.ScalarJSURL == DefaultScalarJSURL }},
			{"js ftp", "API_DOCS_SCALAR_JS_URL", "ftp://example.com/x.js", func(c Config) bool { return c.ScalarJSURL == DefaultScalarJSURL }},
			{"js empty host", "API_DOCS_SCALAR_JS_URL", "https:///x.js", func(c Config) bool { return c.ScalarJSURL == DefaultScalarJSURL }},
			{"js whitespace", "API_DOCS_SCALAR_JS_URL", "https://example.com/a b.js", func(c Config) bool { return c.ScalarJSURL == DefaultScalarJSURL }},
			{"js backslash", "API_DOCS_SCALAR_JS_URL", `C:\scalar.js`, func(c Config) bool { return c.ScalarJSURL == DefaultScalarJSURL }},
			{"js site path whitespace", "API_DOCS_SCALAR_JS_URL", "/assets/a b.js", func(c Config) bool { return c.ScalarJSURL == DefaultScalarJSURL }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				env := apidocTestEnv(t, map[string]string{tc.key: tc.value})
				cfg := ConfigFromEnv(env)
				if !tc.check(cfg) {
					t.Fatalf("fallback not applied: %+v", cfg)
				}
				err := env.Err()
				if err == nil {
					t.Fatal("env.Err is nil")
				}
				if !strings.Contains(err.Error(), tc.key) {
					t.Fatalf("error %q does not mention %s", err.Error(), tc.key)
				}
				if strings.Contains(err.Error(), tc.value) {
					t.Fatalf("error %q leaks value %q", err.Error(), tc.value)
				}
			})
		}
	})

	t.Run("all four keys validated regardless of UI", func(t *testing.T) {
		env := apidocTestEnv(t, map[string]string{
			"API_DOCS_PATH":          "docs",
			"API_DOCS_SPEC_PATH":     "spec",
			"API_DOCS_UI":            "none",
			"API_DOCS_SCALAR_JS_URL": "relative.js",
		})
		cfg := ConfigFromEnv(env)
		if cfg.UI != "none" || cfg.Path != "/docs" || cfg.SpecPath != "/openapi.json" || cfg.ScalarJSURL != DefaultScalarJSURL {
			t.Fatalf("Config = %+v", cfg)
		}
		err := env.Err()
		if err == nil {
			t.Fatal("env.Err is nil")
		}
		for _, key := range []string{"API_DOCS_PATH", "API_DOCS_SPEC_PATH", "API_DOCS_SCALAR_JS_URL"} {
			if !strings.Contains(err.Error(), key) {
				t.Errorf("error %q does not mention %s", err.Error(), key)
			}
		}
	})

	t.Run("path and spec path must differ", func(t *testing.T) {
		cases := []struct {
			name     string
			values   map[string]string
			wantKey  string
			wantPath string
			wantSpec string
		}{
			{
				name:     "path equals default spec path",
				values:   map[string]string{"API_DOCS_PATH": "/openapi.json"},
				wantKey:  "API_DOCS_PATH",
				wantPath: "/docs",
				wantSpec: "/openapi.json",
			},
			{
				name:     "spec path equals default path",
				values:   map[string]string{"API_DOCS_SPEC_PATH": "/docs"},
				wantKey:  "API_DOCS_SPEC_PATH",
				wantPath: "/docs",
				wantSpec: "/openapi.json",
			},
			{
				name:     "both custom equal",
				values:   map[string]string{"API_DOCS_PATH": "/same", "API_DOCS_SPEC_PATH": "/same"},
				wantKey:  "API_DOCS_PATH",
				wantPath: "/docs",
				wantSpec: "/same",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				env := apidocTestEnv(t, tc.values)
				cfg := ConfigFromEnv(env)
				err := env.Err()
				if err == nil || !strings.Contains(err.Error(), tc.wantKey) {
					t.Fatalf("env.Err = %v, want mention %s", err, tc.wantKey)
				}
				if cfg.Path != tc.wantPath || cfg.SpecPath != tc.wantSpec {
					t.Fatalf("Config = %+v", cfg)
				}
			})
		}
	})
}

func TestScalarHTML(t *testing.T) {
	t.Run("renders scalar page", func(t *testing.T) {
		page, err := ScalarHTML("/docs/openapi.json", "https://cdn.example.com/scalar.js", "My API")
		if err != nil {
			t.Fatalf("ScalarHTML: %v", err)
		}
		html := string(page)
		for _, want := range []string{
			`id="api-reference"`,
			`data-url="/docs/openapi.json"`,
			`<script src="https://cdn.example.com/scalar.js"></script>`,
			`<title>My API</title>`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("page missing %q:\n%s", want, html)
			}
		}
	})

	t.Run("empty defaults", func(t *testing.T) {
		page, err := ScalarHTML("", "https://cdn.example.com/scalar.js", "")
		if err != nil {
			t.Fatalf("ScalarHTML: %v", err)
		}
		html := string(page)
		if !strings.Contains(html, `data-url="/openapi.json"`) {
			t.Fatalf("default spec path missing:\n%s", html)
		}
		if !strings.Contains(html, `<title>API Documentation</title>`) {
			t.Fatalf("default title missing:\n%s", html)
		}
	})

	t.Run("escapes title and urls", func(t *testing.T) {
		page, err := ScalarHTML(`/spec?x="y"&z=<1>`, `https://cdn.example.com/a.js?a=1&b=<2>`, `<b>API & "docs"</b>`)
		if err != nil {
			t.Fatalf("ScalarHTML: %v", err)
		}
		html := string(page)
		if strings.Contains(html, `<b>API`) {
			t.Fatalf("title not escaped:\n%s", html)
		}
		if !strings.Contains(html, `&lt;b&gt;API`) || !strings.Contains(html, `&amp;`) {
			t.Fatalf("expected escaped content:\n%s", html)
		}
		if strings.Contains(html, `z=<1>`) || strings.Contains(html, `b=<2>`) {
			t.Fatalf("url not escaped:\n%s", html)
		}
	})

	t.Run("empty js url errors", func(t *testing.T) {
		for _, jsURL := range []string{"", "   "} {
			if _, err := ScalarHTML("/openapi.json", jsURL, "API"); err == nil {
				t.Errorf("ScalarHTML with js url %q should error", jsURL)
			}
		}
	})
}

func newAPIDocEngine(t *testing.T, logger *slog.Logger) *routing.Engine {
	t.Helper()
	r, err := routing.New(web.Config{Logger: logger})
	if err != nil {
		t.Fatalf("routing.New: %v", err)
	}
	return r
}

func newAPIDocLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

func serveDoc(r *routing.Engine, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	r.ServeHTTP(w, req)
	return w
}

func okHandler(c *web.Context) (any, error) { return "ok", nil }

func TestMount(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })
	logger, _ := newAPIDocLogger()

	t.Run("rejects nil engine and invalid config", func(t *testing.T) {
		if err := Mount(nil, Config{}, Options{}); err == nil || !strings.Contains(err.Error(), "nil") {
			t.Fatalf("nil engine error = %v", err)
		}

		cases := []struct {
			name      string
			cfg       Config
			wantField string
		}{
			{"path missing slash", Config{Path: "docs"}, "Config.Path"},
			{"path whitespace", Config{Path: "/do cs"}, "Config.Path"},
			{"spec path missing slash", Config{SpecPath: "openapi.json"}, "Config.SpecPath"},
			{"same path", Config{Path: "/same", SpecPath: "/same"}, "Config.Path"},
			{"unknown ui", Config{UI: "swagger"}, "Config.UI"},
			{"js protocol relative", Config{ScalarJSURL: "//cdn.example.com/a.js"}, "Config.ScalarJSURL"},
			{"js relative", Config{ScalarJSURL: "scalar.js"}, "Config.ScalarJSURL"},
			{"js ftp", Config{ScalarJSURL: "ftp://example.com/a.js"}, "Config.ScalarJSURL"},
			{"js empty host", Config{ScalarJSURL: "https:///a.js"}, "Config.ScalarJSURL"},
			{"js whitespace", Config{ScalarJSURL: "https://example.com/a b.js"}, "Config.ScalarJSURL"},
			{"js backslash", Config{ScalarJSURL: `C:\scalar.js`}, "Config.ScalarJSURL"},
			{"js site path whitespace", Config{ScalarJSURL: "/assets/a b.js"}, "Config.ScalarJSURL"},
			{"js site path double slash", Config{ScalarJSURL: "//assets/a.js"}, "Config.ScalarJSURL"},
			{"js window absolute rejected when bare path", Config{ScalarJSURL: "javascript:alert(1)"}, "Config.ScalarJSURL"},
			{"ui none still validates js url", Config{UI: "none", ScalarJSURL: "relative.js"}, "Config.ScalarJSURL"},
		}
		shared := newAPIDocEngine(t, logger)
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := Mount(shared, tc.cfg, Options{})
				if err == nil || !strings.Contains(err.Error(), tc.wantField) {
					t.Fatalf("Mount error = %v, want contains %q", err, tc.wantField)
				}
			})
		}
		if len(shared.Routes()) != 0 {
			t.Fatalf("invalid Mount registered routes: %+v", shared.Routes())
		}

		valid := []Config{
			{ScalarJSURL: "/assets/scalar.js"},
			{ScalarJSURL: "https://cdn.example.com/scalar.js"},
			{ScalarJSURL: "http://localhost:3000/scalar.js"},
			{UI: "none", ScalarJSURL: "/assets/scalar.js"},
		}
		for i, cfg := range valid {
			r := newAPIDocEngine(t, logger)
			if err := Mount(r, cfg, Options{}); err != nil {
				t.Errorf("valid config %d rejected: %v", i, err)
			}
		}
	})

	t.Run("default endpoints serve spec and scalar page", func(t *testing.T) {
		logger, _ := newAPIDocLogger()
		r := newAPIDocEngine(t, logger)
		r.Use(func(c *gin.Context) {
			c.Header("X-Global", "1")
			c.Next()
		})
		if err := Mount(r, Config{}, Options{Title: "My API", Version: "1.2.3"}); err != nil {
			t.Fatalf("Mount: %v", err)
		}
		r.GET("/ping", okHandler).Name("ping").Summary("Ping")
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		var specRoute, pageRoute, pingRoute bool
		for _, info := range r.Routes() {
			switch info.Path {
			case "/openapi.json":
				specRoute = info.Raw && info.Docs.Hidden
			case "/docs":
				pageRoute = info.Raw && info.Docs.Hidden
			case "/ping":
				pingRoute = !info.Raw && !info.Docs.Hidden
			}
		}
		if !specRoute || !pageRoute || !pingRoute {
			t.Fatalf("route metadata wrong: %+v", r.Routes())
		}

		spec := serveDoc(r, http.MethodGet, "/openapi.json")
		if spec.Code != http.StatusOK {
			t.Fatalf("spec status = %d", spec.Code)
		}
		if got := spec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("spec content type = %q", got)
		}
		if got := spec.Header().Get("X-Global"); got != "1" {
			t.Fatalf("global middleware not applied to spec: %q", got)
		}
		var doc Document
		if err := json.Unmarshal(spec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("spec body invalid JSON: %v", err)
		}
		if doc.OpenAPI != "3.0.3" || doc.Info.Title != "My API" || doc.Info.Version != "1.2.3" {
			t.Fatalf("doc header = %+v", doc.Info)
		}
		if len(doc.Paths) != 1 {
			t.Fatalf("doc paths = %#v", doc.Paths)
		}
		if _, ok := doc.Paths["/ping"]; !ok {
			t.Fatalf("business route missing: %#v", doc.Paths)
		}
		if _, ok := doc.Paths["/openapi.json"]; ok {
			t.Fatal("spec endpoint appeared in its own spec")
		}
		if _, ok := doc.Paths["/docs"]; ok {
			t.Fatal("scalar page appeared in its own spec")
		}

		page := serveDoc(r, http.MethodGet, "/docs")
		if page.Code != http.StatusOK {
			t.Fatalf("page status = %d", page.Code)
		}
		if got := page.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
			t.Fatalf("page content type = %q", got)
		}
		if got := page.Header().Get("X-Global"); got != "1" {
			t.Fatalf("global middleware not applied to page: %q", got)
		}
		html := page.Body.String()
		for _, want := range []string{
			`id="api-reference"`,
			`data-url="/openapi.json"`,
			DefaultScalarJSURL,
			`<title>My API</title>`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("page missing %q:\n%s", want, html)
			}
		}

		specAgain := serveDoc(r, http.MethodGet, "/openapi.json")
		if !bytes.Equal(spec.Body.Bytes(), specAgain.Body.Bytes()) {
			t.Fatal("repeated spec request returned different payload")
		}
		pageAgain := serveDoc(r, http.MethodGet, "/docs")
		if !bytes.Equal(page.Body.Bytes(), pageAgain.Body.Bytes()) {
			t.Fatal("repeated page request returned different payload")
		}
	})

	t.Run("empty title falls back to API", func(t *testing.T) {
		logger, _ := newAPIDocLogger()
		r := newAPIDocEngine(t, logger)
		if err := Mount(r, Config{}, Options{}); err != nil {
			t.Fatalf("Mount: %v", err)
		}
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		spec := serveDoc(r, http.MethodGet, "/openapi.json")
		var doc Document
		if err := json.Unmarshal(spec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("spec body invalid JSON: %v", err)
		}
		if doc.Info.Title != "API" {
			t.Fatalf("info.title = %q", doc.Info.Title)
		}
		page := serveDoc(r, http.MethodGet, "/docs")
		if !strings.Contains(page.Body.String(), `<title>API</title>`) {
			t.Fatalf("page title not API:\n%s", page.Body.String())
		}
	})

	t.Run("custom paths and UI none", func(t *testing.T) {
		logger, _ := newAPIDocLogger()
		r := newAPIDocEngine(t, logger)
		cfg := Config{Path: "/api/docs", SpecPath: "/api/openapi.json", UI: "none"}
		if err := Mount(r, cfg, Options{Title: "T"}); err != nil {
			t.Fatalf("Mount: %v", err)
		}
		infos := r.Routes()
		if len(infos) != 1 || infos[0].Path != "/api/openapi.json" || !infos[0].Raw || !infos[0].Docs.Hidden {
			t.Fatalf("routes with UI none = %+v", infos)
		}
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		spec := serveDoc(r, http.MethodGet, "/api/openapi.json")
		if spec.Code != http.StatusOK || !strings.HasPrefix(spec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("spec status=%d content-type=%q", spec.Code, spec.Header().Get("Content-Type"))
		}
		page := serveDoc(r, http.MethodGet, "/api/docs")
		if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "40400") {
			t.Fatalf("UI route should not exist: status=%d body=%s", page.Code, page.Body.String())
		}

		r2 := newAPIDocEngine(t, logger)
		custom := Config{Path: "/ui", SpecPath: "/spec.json", UI: "scalar", ScalarJSURL: "/assets/scalar.js"}
		if err := Mount(r2, custom, Options{Title: "Custom"}); err != nil {
			t.Fatalf("Mount custom: %v", err)
		}
		if err := r2.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		page2 := serveDoc(r2, http.MethodGet, "/ui")
		html := page2.Body.String()
		if !strings.Contains(html, `data-url="/spec.json"`) || !strings.Contains(html, `<script src="/assets/scalar.js"></script>`) {
			t.Fatalf("custom scalar page wrong:\n%s", html)
		}
	})

	t.Run("lazy generation includes routes registered after mount", func(t *testing.T) {
		logger, _ := newAPIDocLogger()
		r := newAPIDocEngine(t, logger)
		if err := Mount(r, Config{}, Options{}); err != nil {
			t.Fatalf("Mount: %v", err)
		}
		r.GET("/late", okHandler).Name("late")
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		spec := serveDoc(r, http.MethodGet, "/openapi.json")
		if !strings.Contains(spec.Body.String(), `"/late"`) {
			t.Fatalf("route registered after mount missing from spec:\n%s", spec.Body.String())
		}
	})

	t.Run("generation failure returns 500 and logs error", func(t *testing.T) {
		logger, buf := newAPIDocLogger()
		r := newAPIDocEngine(t, logger)
		if err := Mount(r, Config{Logger: logger}, Options{}); err != nil {
			t.Fatalf("Mount: %v", err)
		}
		r.GET("/bad", okHandler).Name("bad").Error(0, "invalid code")
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		resp := serveDoc(r, http.MethodGet, "/openapi.json")
		if resp.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d", resp.Code)
		}
		if got := resp.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
			t.Fatalf("content type = %q", got)
		}
		if body := resp.Body.String(); strings.Contains(body, "error code") || strings.Contains(body, "apidoc") {
			t.Fatalf("error body leaks internal detail: %q", body)
		}
		logged := buf.String()
		if !strings.Contains(logged, "generate openapi document failed") || !strings.Contains(logged, "error code") {
			t.Fatalf("error log missing:\n%s", logged)
		}
	})
}
