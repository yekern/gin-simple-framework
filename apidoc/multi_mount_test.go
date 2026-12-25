package apidoc

import (
	"bytes"
	"encoding/json"
	"html"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func decodeScalarConfiguration(t *testing.T, page []byte) []ScalarSource {
	t.Helper()
	const marker = `data-configuration="`
	content := string(page)
	start := strings.Index(content, marker)
	if start < 0 {
		t.Fatalf("page missing data-configuration:\n%s", content)
	}
	rest := content[start+len(marker):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		t.Fatalf("unterminated data-configuration:\n%s", content)
	}
	raw := html.UnescapeString(rest[:end])
	var cfg struct {
		Sources []struct {
			URL   string `json:"url"`
			Title string `json:"title"`
			Slug  string `json:"slug"`
		} `json:"sources"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("data-configuration is not valid JSON after HTML decoding (%v): %s", err, raw)
	}
	out := make([]ScalarSource, len(cfg.Sources))
	for i, src := range cfg.Sources {
		out[i] = ScalarSource{URL: src.URL, Title: src.Title, Slug: src.Slug}
	}
	return out
}

func TestScalarSourcesHTML(t *testing.T) {
	sources := []ScalarSource{
		{URL: "/openapi/admin.json", Title: "管理后台 API", Slug: "admin"},
		{URL: "/openapi/app.json", Title: "C 端 API", Slug: "app"},
	}

	t.Run("renders sources configuration", func(t *testing.T) {
		page, err := ScalarSourcesHTML(sources, "https://cdn.example.com/scalar.js", "Docs")
		if err != nil {
			t.Fatalf("ScalarSourcesHTML: %v", err)
		}
		content := string(page)
		for _, want := range []string{
			`id="api-reference"`,
			`data-configuration=`,
			`<script src="https://cdn.example.com/scalar.js"></script>`,
			`<title>Docs</title>`,
		} {
			if !strings.Contains(content, want) {
				t.Errorf("page missing %q:\n%s", want, content)
			}
		}
		if strings.Contains(content, "data-url=") {
			t.Fatalf("multi-document page must not use data-url:\n%s", content)
		}
		if got := decodeScalarConfiguration(t, page); !reflect.DeepEqual(got, sources) {
			t.Fatalf("sources = %+v, want %+v", got, sources)
		}
	})

	t.Run("empty title defaults and optional source fields", func(t *testing.T) {
		page, err := ScalarSourcesHTML([]ScalarSource{{URL: "/openapi/app.json"}}, "/assets/scalar.js", "  ")
		if err != nil {
			t.Fatalf("ScalarSourcesHTML: %v", err)
		}
		content := string(page)
		if !strings.Contains(content, `<title>API Documentation</title>`) {
			t.Fatalf("default title missing:\n%s", content)
		}
		if !strings.Contains(content, `<script src="/assets/scalar.js"></script>`) {
			t.Fatalf("default js url missing:\n%s", content)
		}
		want := []ScalarSource{{URL: "/openapi/app.json"}}
		if got := decodeScalarConfiguration(t, page); !reflect.DeepEqual(got, want) {
			t.Fatalf("sources = %+v, want %+v", got, want)
		}
	})

	t.Run("escapes title and source values", func(t *testing.T) {
		page, err := ScalarSourcesHTML([]ScalarSource{{
			URL:   `/spec?x="y"&z=<1>`,
			Title: `<b>API & "docs"</b>`,
			Slug:  "a-b",
		}}, `https://cdn.example.com/a.js?a=1&b=<2>`, `<b>Docs & "x"</b>`)
		if err != nil {
			t.Fatalf("ScalarSourcesHTML: %v", err)
		}
		content := string(page)
		if strings.Contains(content, `<b>Docs`) || strings.Contains(content, `<b>API`) {
			t.Fatalf("title not escaped:\n%s", content)
		}
		if strings.Contains(content, `z=<1>`) || strings.Contains(content, `b=<2>`) {
			t.Fatalf("url not escaped:\n%s", content)
		}
		if !strings.Contains(content, `&lt;b&gt;`) || !strings.Contains(content, `&amp;`) {
			t.Fatalf("expected escaped content:\n%s", content)
		}
		want := []ScalarSource{{
			URL:   `/spec?x="y"&z=<1>`,
			Title: `<b>API & "docs"</b>`,
			Slug:  "a-b",
		}}
		if got := decodeScalarConfiguration(t, page); !reflect.DeepEqual(got, want) {
			t.Fatalf("sources = %+v, want %+v", got, want)
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		for _, empty := range [][]ScalarSource{nil, {}} {
			if _, err := ScalarSourcesHTML(empty, "https://cdn.example.com/scalar.js", "API"); err == nil || !strings.Contains(err.Error(), "sources") {
				t.Fatalf("ScalarSourcesHTML(empty sources) error = %v, want sources error", err)
			}
		}
		if _, err := ScalarSourcesHTML([]ScalarSource{{URL: "  "}}, "https://cdn.example.com/scalar.js", "API"); err == nil || !strings.Contains(err.Error(), "source[0].URL") {
			t.Fatalf("ScalarSourcesHTML(empty source url) error = %v, want source[0].URL error", err)
		}
		for _, jsURL := range []string{"", "   "} {
			if _, err := ScalarSourcesHTML(sources, jsURL, "API"); err == nil || !strings.Contains(err.Error(), "scalar JS URL") {
				t.Fatalf("ScalarSourcesHTML with js url %q error = %v, want scalar JS URL error", jsURL, err)
			}
		}
	})
}

func TestMultiDocMount(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	docs := []Doc{
		{
			Slug:            "admin",
			Title:           "管理后台 API",
			Version:         "2.0.0",
			IncludePrefixes: []string{"/api/admin"},
			SecuritySchemes: map[string]SecurityScheme{"bearer": {Type: "http", Scheme: "bearer"}},
		},
		{
			Slug:            "app",
			IncludePrefixes: []string{"/api/app"},
		},
	}

	t.Run("registers derived specs and scalar switcher", func(t *testing.T) {
		logger, _ := newAPIDocLogger()
		r := newAPIDocEngine(t, logger)
		r.Use(func(c *gin.Context) {
			c.Header("X-Global", "1")
			c.Next()
		})
		if err := Mount(r, Config{Logger: logger}, Options{Docs: docs}); err != nil {
			t.Fatalf("Mount: %v", err)
		}
		r.GET("/api/admin/users", okHandler).Name("admin.users").Summary("Admin users").Tags("admin")
		r.GET("/api/app/profile", okHandler).Name("app.profile").Summary("App profile").Tags("app")
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		rawPaths := map[string]bool{}
		for _, info := range r.Routes() {
			if info.Raw {
				if !info.Docs.Hidden {
					t.Fatalf("documentation route %q not hidden", info.Path)
				}
				rawPaths[info.Path] = true
			}
		}
		for _, want := range []string{"/openapi/admin.json", "/openapi/app.json", "/docs"} {
			if !rawPaths[want] {
				t.Fatalf("missing raw hidden route %q: %+v", want, r.Routes())
			}
		}

		adminSpec := serveDoc(r, http.MethodGet, "/openapi/admin.json")
		if adminSpec.Code != http.StatusOK {
			t.Fatalf("admin spec status = %d", adminSpec.Code)
		}
		if got := adminSpec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("admin spec content type = %q", got)
		}
		if got := adminSpec.Header().Get("X-Global"); got != "1" {
			t.Fatalf("global middleware missing on admin spec: %q", got)
		}
		var adminDoc Document
		if err := json.Unmarshal(adminSpec.Body.Bytes(), &adminDoc); err != nil {
			t.Fatalf("admin spec invalid JSON: %v", err)
		}
		if adminDoc.OpenAPI != "3.0.3" || adminDoc.Info.Title != "管理后台 API" || adminDoc.Info.Version != "2.0.0" {
			t.Fatalf("admin doc info = %+v", adminDoc.Info)
		}
		if _, ok := adminDoc.Paths["/api/admin/users"]; !ok {
			t.Fatalf("admin spec missing admin route: %+v", adminDoc.Paths)
		}
		if _, ok := adminDoc.Paths["/api/app/profile"]; ok {
			t.Fatalf("admin spec includes app route: %+v", adminDoc.Paths)
		}
		for _, endpoint := range []string{"/openapi/admin.json", "/openapi/app.json", "/docs"} {
			if _, ok := adminDoc.Paths[endpoint]; ok {
				t.Fatalf("admin spec includes documentation endpoint %q", endpoint)
			}
		}

		appSpec := serveDoc(r, http.MethodGet, "/openapi/app.json")
		if appSpec.Code != http.StatusOK {
			t.Fatalf("app spec status = %d", appSpec.Code)
		}
		var appDoc Document
		if err := json.Unmarshal(appSpec.Body.Bytes(), &appDoc); err != nil {
			t.Fatalf("app spec invalid JSON: %v", err)
		}
		if appDoc.Info.Title != "app" || appDoc.Info.Version != "dev" {
			t.Fatalf("app doc info = %+v", appDoc.Info)
		}
		if _, ok := appDoc.Paths["/api/app/profile"]; !ok {
			t.Fatalf("app spec missing app route: %+v", appDoc.Paths)
		}
		if _, ok := appDoc.Paths["/api/admin/users"]; ok {
			t.Fatalf("app spec includes admin route: %+v", appDoc.Paths)
		}

		page := serveDoc(r, http.MethodGet, "/docs")
		if page.Code != http.StatusOK {
			t.Fatalf("docs page status = %d", page.Code)
		}
		if got := page.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
			t.Fatalf("docs content type = %q", got)
		}
		if got := page.Header().Get("X-Global"); got != "1" {
			t.Fatalf("global middleware missing on docs page: %q", got)
		}
		content := page.Body.String()
		for _, want := range []string{
			`id="api-reference"`,
			`data-configuration=`,
			DefaultScalarJSURL,
			`<title>API Documentation</title>`,
		} {
			if !strings.Contains(content, want) {
				t.Errorf("docs page missing %q:\n%s", want, content)
			}
		}
		if strings.Contains(content, "data-url=") {
			t.Fatalf("multi-document page must not use data-url:\n%s", content)
		}
		wantSources := []ScalarSource{
			{URL: "/openapi/admin.json", Title: "管理后台 API", Slug: "admin"},
			{URL: "/openapi/app.json", Title: "app", Slug: "app"},
		}
		if got := decodeScalarConfiguration(t, page.Body.Bytes()); !reflect.DeepEqual(got, wantSources) {
			t.Fatalf("scalar sources = %+v, want %+v", got, wantSources)
		}

		if again := serveDoc(r, http.MethodGet, "/openapi/admin.json"); !bytes.Equal(adminSpec.Body.Bytes(), again.Body.Bytes()) {
			t.Fatal("repeated admin spec request returned different payload")
		}
		if again := serveDoc(r, http.MethodGet, "/docs"); !bytes.Equal(page.Body.Bytes(), again.Body.Bytes()) {
			t.Fatal("repeated docs page request returned different payload")
		}
	})

	t.Run("UI none registers only spec routes", func(t *testing.T) {
		logger, _ := newAPIDocLogger()
		r := newAPIDocEngine(t, logger)
		if err := Mount(r, Config{UI: "none", Logger: logger}, Options{Docs: docs}); err != nil {
			t.Fatalf("Mount: %v", err)
		}
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		infos := r.Routes()
		if len(infos) != 2 {
			t.Fatalf("routes = %+v, want 2 spec routes", infos)
		}
		paths := map[string]bool{}
		for _, info := range infos {
			if !info.Raw || !info.Docs.Hidden {
				t.Fatalf("spec route not raw/hidden: %+v", info)
			}
			paths[info.Path] = true
		}
		if !paths["/openapi/admin.json"] || !paths["/openapi/app.json"] {
			t.Fatalf("spec routes = %+v", paths)
		}
		if resp := serveDoc(r, http.MethodGet, "/docs"); resp.Code != http.StatusOK || !strings.Contains(resp.Body.String(), "40400") {
			t.Fatalf("docs route should not exist (404 envelope): status=%d body=%s", resp.Code, resp.Body.String())
		}
		for _, path := range []string{"/openapi/admin.json", "/openapi/app.json"} {
			resp := serveDoc(r, http.MethodGet, path)
			if resp.Code != http.StatusOK || !strings.HasPrefix(resp.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("GET %s status=%d content-type=%q", path, resp.Code, resp.Header().Get("Content-Type"))
			}
		}
	})

	t.Run("derives spec paths from Config.SpecPath", func(t *testing.T) {
		cases := []struct {
			name     string
			specPath string
			docSlug  string
			wantPath string
		}{
			{name: "default base", specPath: "/openapi.json", docSlug: "admin", wantPath: "/openapi/admin.json"},
			{name: "trailing slash", specPath: "/openapi/", docSlug: "admin", wantPath: "/openapi/admin.json"},
			{name: "nested base", specPath: "/docs/openapi.json", docSlug: "app", wantPath: "/docs/openapi/app.json"},
			{name: "root base", specPath: "/", docSlug: "admin", wantPath: "/admin.json"},
			{name: "dot json base", specPath: "/.json", docSlug: "admin", wantPath: "/admin.json"},
			{name: "nested dot json base", specPath: "/openapi/.json", docSlug: "admin", wantPath: "/openapi/admin.json"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				logger, _ := newAPIDocLogger()
				r := newAPIDocEngine(t, logger)
				cfg := Config{SpecPath: tc.specPath, Path: "/docs", Logger: logger}
				if err := Mount(r, cfg, Options{Docs: []Doc{{Slug: tc.docSlug}}}); err != nil {
					t.Fatalf("Mount: %v", err)
				}
				if err := r.Build(); err != nil {
					t.Fatalf("Build: %v", err)
				}
				resp := serveDoc(r, http.MethodGet, tc.wantPath)
				if resp.Code != http.StatusOK {
					t.Fatalf("GET %s status = %d, want 200", tc.wantPath, resp.Code)
				}
				var doc Document
				if err := json.Unmarshal(resp.Body.Bytes(), &doc); err != nil {
					t.Fatalf("spec invalid JSON: %v", err)
				}
				if doc.Info.Title != tc.docSlug {
					t.Fatalf("info.title = %q, want %q", doc.Info.Title, tc.docSlug)
				}
			})
		}
	})

	t.Run("rejects invalid options and path conflicts before mounting", func(t *testing.T) {
		cases := []struct {
			name string
			cfg  Config
			opts Options
			want []string
		}{
			{name: "empty slug", cfg: Config{}, opts: Options{Docs: []Doc{{Slug: ""}}}, want: []string{"Doc[0].Slug"}},
			{name: "invalid slug", cfg: Config{}, opts: Options{Docs: []Doc{{Slug: "Admin"}}}, want: []string{"Doc[0].Slug"}},
			{name: "duplicate slug", cfg: Config{}, opts: Options{Docs: []Doc{{Slug: "admin"}, {Slug: "admin"}}}, want: []string{"duplicate doc slug"}},
			{name: "single-doc field conflict", cfg: Config{}, opts: Options{Title: "API", Docs: []Doc{{Slug: "admin"}}}, want: []string{"Options.Title"}},
			{name: "spec path conflicts with config path", cfg: Config{Path: "/openapi/admin.json"}, opts: Options{Docs: []Doc{{Slug: "admin"}}}, want: []string{`doc "admin"`, "Config.Path"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				logger, _ := newAPIDocLogger()
				r := newAPIDocEngine(t, logger)
				err := Mount(r, tc.cfg, tc.opts)
				if err == nil {
					t.Fatal("Mount should fail")
				}
				for _, want := range tc.want {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("Mount error = %v, want contains %q", err, want)
					}
				}
				if got := r.Routes(); len(got) != 0 {
					t.Fatalf("failed Mount registered routes: %+v", got)
				}
			})
		}
	})

	t.Run("generation failure is isolated per document", func(t *testing.T) {
		logger, buf := newAPIDocLogger()
		r := newAPIDocEngine(t, logger)
		if err := Mount(r, Config{Logger: logger}, Options{Docs: []Doc{
			{Slug: "admin", IncludePrefixes: []string{"/api/admin"}},
			{Slug: "app", IncludePrefixes: []string{"/api/app"}},
		}}); err != nil {
			t.Fatalf("Mount: %v", err)
		}
		r.GET("/api/admin/bad", okHandler).Name("admin.bad").Error(0, "invalid code")
		r.GET("/api/app/ok", okHandler).Name("app.ok")
		if err := r.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}

		bad := serveDoc(r, http.MethodGet, "/openapi/admin.json")
		if bad.Code != http.StatusInternalServerError {
			t.Fatalf("admin spec status = %d, want 500", bad.Code)
		}
		if got := bad.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
			t.Fatalf("admin error content type = %q", got)
		}
		if body := bad.Body.String(); strings.Contains(body, "error code") || strings.Contains(body, "apidoc") {
			t.Fatalf("admin error body leaks details: %q", body)
		}
		logged := buf.String()
		for _, want := range []string{"generate openapi document failed", "component=apidoc", "doc=admin", "error code"} {
			if !strings.Contains(logged, want) {
				t.Fatalf("admin error log missing %q:\n%s", want, logged)
			}
		}

		good := serveDoc(r, http.MethodGet, "/openapi/app.json")
		if good.Code != http.StatusOK {
			t.Fatalf("app spec status = %d, want 200", good.Code)
		}
		var appDoc Document
		if err := json.Unmarshal(good.Body.Bytes(), &appDoc); err != nil {
			t.Fatalf("app spec invalid JSON: %v", err)
		}
		if _, ok := appDoc.Paths["/api/app/ok"]; !ok {
			t.Fatalf("app spec missing app route: %+v", appDoc.Paths)
		}
		if page := serveDoc(r, http.MethodGet, "/docs"); page.Code != http.StatusOK {
			t.Fatalf("docs page status = %d", page.Code)
		}
	})
}
