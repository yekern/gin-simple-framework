package view

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/web"
)

func unsetViewEnv(t *testing.T, key string) {
	t.Helper()
	old, existed := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	t.Cleanup(func() {
		if existed {
			_ = os.Setenv(key, old)
		} else {
			_ = os.Unsetenv(key)
		}
	})
}

func writeViewFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	return root
}

func executeView(t *testing.T, e *Engine, name string, data any) string {
	t.Helper()
	tpl := e.templates[name]
	if tpl == nil {
		t.Fatalf("view %q not compiled", name)
	}
	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		t.Fatalf("execute %q: %v", name, err)
	}
	return buf.String()
}

func TestNew(t *testing.T) {
	t.Run("config from env", func(t *testing.T) {
		unsetViewEnv(t, "VIEW_PATH")
		missing := filepath.Join(t.TempDir(), "missing.env")

		cfg := ConfigFromEnv(config.NewEnv(missing))
		if cfg.Root != "resources/views" || cfg.FS != nil || cfg.Funcs != nil {
			t.Fatalf("default config = %+v", cfg)
		}

		t.Setenv("VIEW_PATH", "custom/views")
		cfg = ConfigFromEnv(config.NewEnv(missing))
		if cfg.Root != "custom/views" {
			t.Fatalf("custom root = %q", cfg.Root)
		}

		t.Setenv("VIEW_PATH", "")
		cfg = ConfigFromEnv(config.NewEnv(missing))
		if cfg.Root != "resources/views" {
			t.Fatalf("empty root = %q, want default", cfg.Root)
		}
	})

	t.Run("directory layout and dotted names", func(t *testing.T) {
		root := writeViewFiles(t, map[string]string{
			"home.html":         `<p>home</p>`,
			"users/index.html":  `<p>users</p>`,
			"layouts/base.html": `<p>base</p>`,
			"README.md":         `ignored`,
		})
		e, err := New(Config{Root: root})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		for _, name := range []string{"home", "users.index", "layouts.base"} {
			if !e.Exists(name) {
				t.Errorf("Exists(%q) = false", name)
			}
		}
		for _, name := range []string{"", "home.html", "users", "users/index", "README", "missing"} {
			if e.Exists(name) {
				t.Errorf("Exists(%q) = true", name)
			}
		}
	})

	t.Run("empty root uses default directory", func(t *testing.T) {
		root := writeViewFiles(t, map[string]string{
			"resources/views/home.html": `<p>default root</p>`,
		})
		t.Chdir(root)
		e, err := New(Config{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if !e.Exists("home") {
			t.Fatalf("Exists(home) = false")
		}
	})

	t.Run("fs mode root prefix", func(t *testing.T) {
		files := fstest.MapFS{
			"templates/home.html":         &fstest.MapFile{Data: []byte(`<p>home</p>`)},
			"templates/layouts/base.html": &fstest.MapFile{Data: []byte(`<p>base</p>`)},
			"other/ignored.html":          &fstest.MapFile{Data: []byte(`<p>ignored</p>`)},
		}
		e, err := New(Config{FS: files, Root: "templates"})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if !e.Exists("home") || !e.Exists("layouts.base") {
			t.Fatalf("views not loaded from FS prefix: %+v", e.templates)
		}
		if e.Exists("other.ignored") || e.Exists("templates.home") {
			t.Fatalf("loaded templates outside FS root prefix")
		}

		for _, root := range []string{"", "."} {
			rootFiles := fstest.MapFS{
				"root.html": &fstest.MapFile{Data: []byte(`<p>root</p>`)},
			}
			e, err := New(Config{FS: rootFiles, Root: root})
			if err != nil {
				t.Fatalf("New with root %q: %v", root, err)
			}
			if !e.Exists("root") {
				t.Errorf("root %q: Exists(root) = false", root)
			}
		}
	})

	t.Run("missing root", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "no-such-views")
		if _, err := New(Config{Root: missing}); err == nil || !strings.Contains(err.Error(), missing) {
			t.Fatalf("New error = %v, want missing root path", err)
		}

		if _, err := New(Config{FS: fstest.MapFS{}, Root: "templates"}); err == nil || !strings.Contains(err.Error(), "templates") {
			t.Fatalf("FS New error = %v, want root prefix", err)
		}
	})

	t.Run("syntax error names file and view", func(t *testing.T) {
		root := writeViewFiles(t, map[string]string{
			"broken.html": `{{if}}`,
		})
		_, err := New(Config{Root: root})
		if err == nil || !strings.Contains(err.Error(), "broken.html") || !strings.Contains(err.Error(), "broken") {
			t.Fatalf("New error = %v, want file and view names", err)
		}
	})

	t.Run("funcs registered before parse", func(t *testing.T) {
		root := writeViewFiles(t, map[string]string{
			"hello.html": `{{upper .}}`,
		})
		_, err := New(Config{Root: root})
		if err == nil || !strings.Contains(err.Error(), "hello.html") {
			t.Fatalf("New without funcs error = %v, want parse error naming file", err)
		}
		e, err := New(Config{
			Root: root,
			Funcs: template.FuncMap{
				"upper": strings.ToUpper,
			},
		})
		if err != nil {
			t.Fatalf("New with funcs: %v", err)
		}
		if got := executeView(t, e, "hello", "hi"); got != "HI" {
			t.Fatalf("rendered = %q, want %q", got, "HI")
		}
	})

	t.Run("invalid file and directory names", func(t *testing.T) {
		for _, files := range []map[string]string{
			{"a.b.html": `<p>bad</p>`},
			{"v1.0/page.html": `<p>bad</p>`},
			{".html": `<p>bad</p>`},
		} {
			root := writeViewFiles(t, files)
			if _, err := New(Config{Root: root}); err == nil {
				t.Errorf("New accepted invalid template layout %v", files)
			}
		}
	})

	t.Run("duplicate view name", func(t *testing.T) {
		files := fstest.MapFS{
			"home.html": &fstest.MapFile{Data: []byte(`<p>home</p>`)},
		}
		_, err := New(Config{FS: dupFS{files}})
		if err == nil || !strings.Contains(err.Error(), "duplicate view") || !strings.Contains(err.Error(), "home") {
			t.Fatalf("New error = %v, want duplicate view error", err)
		}
	})
}

// dupFS yields the same directory entry twice to exercise the duplicate view
// name guard.
type dupFS struct {
	fstest.MapFS
}

func (d dupFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := d.MapFS.ReadDir(name)
	if err != nil {
		return nil, err
	}
	if name == "." && len(entries) > 0 {
		entries = append(entries, entries[0])
	}
	return entries, nil
}

func TestLayouts(t *testing.T) {
	root := writeViewFiles(t, map[string]string{
		"layouts/base.html": `<!doctype html><html><head><title>{{block "title" .}}Default Title{{end}}</title></head>` +
			`<body>{{template "partials.header" .}}<main>{{block "content" .}}Default content{{end}}</main></body></html>`,
		"partials/header.html": `<header>{{.Title}}</header>{{template "partials.nav" .}}`,
		"partials/nav.html":    `<nav>{{.Title}}</nav>`,
		"home.html":            `{{template "layouts.base" .}}{{define "title"}}Home Title{{end}}{{define "content"}}<h1>{{.Title}}</h1>{{end}}`,
		"about.html":           `{{template "layouts.base" .}}{{define "content"}}<p>About content</p>{{end}}`,
	})
	e, err := New(Config{Root: root})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	type page struct{ Title string }
	home := executeView(t, e, "home", page{Title: "Home"})
	for _, want := range []string{"<title>Home Title</title>", "<header>Home</header>", "<nav>Home</nav>", "<h1>Home</h1>"} {
		if !strings.Contains(home, want) {
			t.Errorf("home missing %q in %q", want, home)
		}
	}
	if strings.Contains(home, "Default Title") || strings.Contains(home, "Default content") {
		t.Errorf("home rendered layout defaults: %q", home)
	}

	about := executeView(t, e, "about", page{Title: "About"})
	if !strings.Contains(about, "<p>About content</p>") {
		t.Errorf("about missing content: %q", about)
	}
	if strings.Contains(about, "<h1>Home</h1>") {
		t.Errorf("about leaked other page block: %q", about)
	}
	if !strings.Contains(about, "<title>Default Title</title>") {
		t.Errorf("about did not keep layout title default: %q", about)
	}

	base := executeView(t, e, "layouts.base", page{Title: "Base"})
	if !strings.Contains(base, "<title>Default Title</title>") || !strings.Contains(base, "Default content") {
		t.Errorf("base did not use block defaults: %q", base)
	}

	for _, name := range []string{"layouts.base", "partials.header", "partials.nav", "home", "about"} {
		if !e.Exists(name) {
			t.Errorf("Exists(%q) = false", name)
		}
	}

	t.Run("missing reference", func(t *testing.T) {
		root := writeViewFiles(t, map[string]string{
			"home.html": `{{template "layouts.missing" .}}`,
		})
		_, err := New(Config{Root: root})
		if err == nil || !strings.Contains(err.Error(), "home.html") || !strings.Contains(err.Error(), "layouts.missing") || !strings.Contains(err.Error(), "home") {
			t.Fatalf("New error = %v, want view, file, and missing reference", err)
		}
	})

	t.Run("cyclic references terminate", func(t *testing.T) {
		root := writeViewFiles(t, map[string]string{
			"a.html": `{{template "b" .}}`,
			"b.html": `{{template "a" .}}`,
			"c.html": `{{template "c" .}}`,
		})
		e, err := New(Config{Root: root})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		for _, name := range []string{"a", "b", "c"} {
			if !e.Exists(name) {
				t.Errorf("Exists(%q) = false", name)
			}
		}
	})
}

func TestRender(t *testing.T) {
	root := writeViewFiles(t, map[string]string{
		"escape.html":       `<div>{{.Text}}</div><div title="{{.Attr}}"></div><a href="{{.URL}}">link</a><script>const v = {{.JS}};</script>`,
		"trusted.html":      `<div>{{.Trusted}}</div>`,
		"data.html":         `{{if .}}yes:{{.Title}}{{range .Items}}|{{.}}{{end}}|{{len .Items}}|{{printf "%s-%d" .Title 3}}{{else}}none{{end}}`,
		"funcs.html":        `{{upper .Name}}`,
		"fail.html":         `{{fail .Name}}`,
		"partial.html":      `before {{.Missing}}`,
		"page.html":         `{{template "layouts.base" .}}{{define "content"}}<p>{{.ID}}</p>{{end}}`,
		"layouts/base.html": `<html>{{block "content" .}}{{end}}</html>`,
	})
	e, err := New(Config{
		Root: root,
		Funcs: template.FuncMap{
			"upper": strings.ToUpper,
			"fail": func(string) (string, error) {
				return "", errors.New("boom")
			},
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	t.Run("auto escaping and trusted HTML", func(t *testing.T) {
		out, err := e.Render("escape", struct {
			Text string
			Attr string
			URL  string
			JS   string
		}{
			Text: `<script>alert("x")</script>`,
			Attr: `" onmouseover="evil`,
			URL:  `javascript:alert(1)`,
			JS:   `</script><b>`,
		})
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		got := string(out)
		for _, want := range []string{"&lt;script&gt;", "&#34;", "#ZgotmplZ", `\u003c/script\u003e`} {
			if !strings.Contains(got, want) {
				t.Errorf("output missing %q: %s", want, got)
			}
		}
		for _, forbidden := range []string{`<script>alert`, `onmouseover="evil`, `href="javascript:`, `</script><b>`} {
			if strings.Contains(got, forbidden) {
				t.Errorf("output contains unescaped %q: %s", forbidden, got)
			}
		}

		out, err = e.Render("trusted", struct{ Trusted template.HTML }{Trusted: template.HTML("<strong>ok</strong>")})
		if err != nil {
			t.Fatalf("Render trusted: %v", err)
		}
		if string(out) != `<div><strong>ok</strong></div>` {
			t.Fatalf("trusted output = %q", out)
		}
	})

	t.Run("struct map and nil data", func(t *testing.T) {
		type data struct {
			Title string
			Items []string
		}
		out, err := e.Render("data", data{Title: "T", Items: []string{"a", "b"}})
		if err != nil {
			t.Fatalf("Render struct: %v", err)
		}
		if string(out) != "yes:T|a|b|2|T-3" {
			t.Fatalf("struct output = %q", out)
		}

		out, err = e.Render("data", map[string]any{"Title": "M", "Items": []string{"x"}})
		if err != nil {
			t.Fatalf("Render map: %v", err)
		}
		if string(out) != "yes:M|x|1|M-3" {
			t.Fatalf("map output = %q", out)
		}

		out, err = e.Render("data", nil)
		if err != nil {
			t.Fatalf("Render nil: %v", err)
		}
		if string(out) != "none" {
			t.Fatalf("nil output = %q", out)
		}
	})

	t.Run("custom funcs and error propagation", func(t *testing.T) {
		out, err := e.Render("funcs", struct{ Name string }{"ada"})
		if err != nil {
			t.Fatalf("Render funcs: %v", err)
		}
		if string(out) != "ADA" {
			t.Fatalf("funcs output = %q", out)
		}

		out, err = e.Render("fail", struct{ Name string }{"secret-value"})
		if err == nil || out != nil {
			t.Fatalf("Render fail = %q, %v; want nil, error", out, err)
		}
		if !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "fail") {
			t.Fatalf("func error = %v, want view name and function error", err)
		}
		if strings.Contains(err.Error(), "secret-value") {
			t.Fatalf("func error leaks data: %v", err)
		}
	})

	t.Run("failure returns no partial HTML", func(t *testing.T) {
		out, err := e.Render("partial", struct{}{})
		if err == nil || out != nil {
			t.Fatalf("Render partial = %q, %v; want nil, error", out, err)
		}
	})

	t.Run("concurrent render", func(t *testing.T) {
		const workers, iterations = 16, 20
		var wg sync.WaitGroup
		errs := make(chan error, workers*iterations)
		for g := 0; g < workers; g++ {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				for i := 0; i < iterations; i++ {
					id := fmt.Sprintf("%d-%d", g, i)
					out, err := e.Render("page", struct{ ID string }{ID: id})
					if err != nil {
						errs <- err
						return
					}
					want := "<html><p>" + id + "</p></html>"
					if string(out) != want {
						errs <- fmt.Errorf("render %s = %q, want %q", id, out, want)
						return
					}
				}
			}(g)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
	})
}

func newTestRouter(e *Engine, handler web.DataHandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/", web.Wrap(handler))
	return r
}

func directContext() (*web.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	gc, _ := gin.CreateTestContext(w)
	return &web.Context{Context: gc}, w
}

func TestWrite(t *testing.T) {
	e, err := New(Config{Root: writeViewFiles(t, map[string]string{
		"home.html":  `<h1>{{.Title}}</h1>`,
		"fail.html":  `before {{.Missing}}`,
		"other.html": `<p>other</p>`,
	})})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	t.Run("write sends 200 html without envelope", func(t *testing.T) {
		r := newTestRouter(e, func(c *web.Context) (any, error) {
			if err := e.Write(c, "home", struct{ Title string }{"Hi"}); err != nil {
				return nil, err
			}
			return nil, nil
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d", w.Code)
		}
		if got := w.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
			t.Fatalf("Content-Type = %q", got)
		}
		if body := w.Body.String(); body != "<h1>Hi</h1>" {
			t.Fatalf("body = %q", body)
		}
	})

	t.Run("write status sends specified status", func(t *testing.T) {
		r := newTestRouter(e, func(c *web.Context) (any, error) {
			if err := e.WriteStatus(c, http.StatusCreated, "home", struct{ Title string }{"Made"}); err != nil {
				return nil, err
			}
			return nil, nil
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("status = %d", w.Code)
		}
		if got := w.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
			t.Fatalf("Content-Type = %q", got)
		}
		if body := w.Body.String(); body != "<h1>Made</h1>" {
			t.Fatalf("body = %q", body)
		}
	})

	t.Run("render failure writes nothing", func(t *testing.T) {
		for name, write := range map[string]func(*web.Context) error{
			"write":       func(c *web.Context) error { return e.Write(c, "fail", struct{}{}) },
			"writeStatus": func(c *web.Context) error { return e.WriteStatus(c, http.StatusCreated, "fail", struct{}{}) },
		} {
			c, w := directContext()
			err := write(c)
			if err == nil {
				t.Fatalf("%s: expected error", name)
			}
			if w.Body.Len() != 0 {
				t.Fatalf("%s: body = %q, want empty", name, w.Body.String())
			}
			if got := w.Header().Get("Content-Type"); got != "" {
				t.Fatalf("%s: Content-Type = %q, want empty", name, got)
			}
			if w.Code == http.StatusCreated {
				t.Fatalf("%s: status changed on failed render", name)
			}
		}
	})

	t.Run("missing context is rejected", func(t *testing.T) {
		if err := e.Write(nil, "home", nil); err == nil {
			t.Fatalf("Write(nil) succeeded")
		}
		if err := e.WriteStatus(&web.Context{}, http.StatusOK, "home", nil); err == nil {
			t.Fatalf("WriteStatus(empty context) succeeded")
		}
	})

	t.Run("concurrent write", func(t *testing.T) {
		r := newTestRouter(e, func(c *web.Context) (any, error) {
			if err := e.Write(c, "home", struct{ Title string }{c.Query("name")}); err != nil {
				return nil, err
			}
			return nil, nil
		})
		const workers = 16
		var wg sync.WaitGroup
		errs := make(chan error, workers)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				name := fmt.Sprintf("n%d", i)
				req := httptest.NewRequest(http.MethodGet, "/?name="+name, nil)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				want := "<h1>" + name + "</h1>"
				if w.Code != http.StatusOK || w.Body.String() != want {
					errs <- fmt.Errorf("%s: status=%d body=%q", name, w.Code, w.Body.String())
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
	})
}

func TestErrors(t *testing.T) {
	root := writeViewFiles(t, map[string]string{
		"broken.html": `{{.Missing}}`,
		"fail.html":   `{{fail .Secret}}`,
		"home.html":   `<p>home</p>`,
	})
	sentinel := errors.New("boom")
	e, err := New(Config{
		Root: root,
		Funcs: template.FuncMap{
			"fail": func(string) (string, error) {
				return "", sentinel
			},
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	t.Run("missing view wraps ErrNotFound", func(t *testing.T) {
		out, err := e.Render("missing.view", nil)
		if out != nil || !errors.Is(err, ErrNotFound) {
			t.Fatalf("Render = %q, %v; want nil, ErrNotFound", out, err)
		}
		if !strings.Contains(err.Error(), "missing.view") {
			t.Fatalf("Render error = %v, want view name", err)
		}
		if e.Exists("missing.view") {
			t.Fatalf("Exists(missing.view) = true")
		}

		c, w := directContext()
		if err := e.Write(c, "missing.view", nil); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Write error = %v, want ErrNotFound", err)
		}
		if err := e.WriteStatus(c, http.StatusOK, "missing.view", nil); !errors.Is(err, ErrNotFound) {
			t.Fatalf("WriteStatus error = %v, want ErrNotFound", err)
		}
		if w.Body.Len() != 0 {
			t.Fatalf("missing view wrote body %q", w.Body.String())
		}
	})

	t.Run("nil engine reports not found", func(t *testing.T) {
		var nilEngine *Engine
		if _, err := nilEngine.Render("home", nil); !errors.Is(err, ErrNotFound) {
			t.Fatalf("nil engine error = %v, want ErrNotFound", err)
		}
		if nilEngine.Exists("home") {
			t.Fatalf("nil engine Exists = true")
		}
	})

	t.Run("template error includes view name and hides data", func(t *testing.T) {
		out, err := e.Render("broken", struct {
			Secret string
		}{Secret: "top-secret-value"})
		if out != nil || err == nil {
			t.Fatalf("Render = %q, %v; want nil, error", out, err)
		}
		msg := err.Error()
		if !strings.Contains(msg, "broken") || !strings.Contains(msg, "Missing") {
			t.Fatalf("error = %v, want view name and field context", msg)
		}
		if strings.Contains(msg, "top-secret-value") {
			t.Fatalf("error leaks data value: %v", msg)
		}
	})

	t.Run("func error propagates and hides data", func(t *testing.T) {
		out, err := e.Render("fail", map[string]any{"Secret": "top-secret-value"})
		if out != nil || err == nil {
			t.Fatalf("Render = %q, %v; want nil, error", out, err)
		}
		if !errors.Is(err, sentinel) {
			t.Fatalf("error = %v, want wrapped sentinel", err)
		}
		msg := err.Error()
		if !strings.Contains(msg, "fail") || strings.Contains(msg, "top-secret-value") {
			t.Fatalf("error = %v, want view name without data", msg)
		}
	})
}
