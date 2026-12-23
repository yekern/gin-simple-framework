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
