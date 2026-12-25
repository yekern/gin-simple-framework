package apidoc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

func runDocsGenerate(t *testing.T, cmd console.Command, args ...string) (int, string, string) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app := console.New("test", "dev", logger)
	if err := app.Register(cmd); err != nil {
		t.Fatalf("Register: %v", err)
	}
	var out, errBuf bytes.Buffer
	app.SetIO(strings.NewReader(""), &out, &errBuf)
	code := app.Run(context.Background(), append([]string{"docs:generate"}, args...))
	return code, out.String(), errBuf.String()
}

func TestDocsGenerate(t *testing.T) {
	savedMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(savedMode) })

	newEngine := func(t *testing.T) *routing.Engine {
		t.Helper()
		r, err := routing.New(web.Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if err != nil {
			t.Fatalf("routing.New: %v", err)
		}
		return r
	}

	t.Run("command metadata", func(t *testing.T) {
		cmd := Command(newEngine(t), Options{})
		if cmd.Name() != "docs:generate" {
			t.Fatalf("Name = %q", cmd.Name())
		}
		if strings.TrimSpace(cmd.Description()) == "" {
			t.Fatal("Description is empty")
		}
	})

	t.Run("writes json to stdout by default", func(t *testing.T) {
		r := newEngine(t)
		r.GET("/ping", okHandler).Name("ping").Summary("Ping")
		cmd := Command(r, Options{Title: "CLI API", Version: "2.0.0"})
		code, out, errBuf := runDocsGenerate(t, cmd)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr=%q", code, errBuf)
		}
		if errBuf != "" {
			t.Fatalf("stderr = %q", errBuf)
		}
		if !strings.HasSuffix(out, "\n") {
			t.Fatal("stdout has no trailing newline")
		}
		var doc Document
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("stdout invalid JSON: %v", err)
		}
		if doc.OpenAPI != "3.0.3" || doc.Info.Title != "CLI API" || doc.Info.Version != "2.0.0" {
			t.Fatalf("doc header = %+v", doc.Info)
		}
		if _, ok := doc.Paths["/ping"]; !ok {
			t.Fatalf("routes missing: %#v", doc.Paths)
		}
	})

	t.Run("out writes file and creates parent directories", func(t *testing.T) {
		r := newEngine(t)
		r.GET("/items", okHandler).Name("items.index")
		target := filepath.Join(t.TempDir(), "nested", "dir", "openapi.json")
		cmd := Command(r, Options{Title: "File API"})
		code, out, errBuf := runDocsGenerate(t, cmd, "--out", target)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr=%q", code, errBuf)
		}
		if out != "" {
			t.Fatalf("stdout = %q, want empty", out)
		}
		data, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read output: %v", err)
		}
		var doc Document
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatalf("file invalid JSON: %v", err)
		}
		if doc.Info.Title != "File API" {
			t.Fatalf("info.title = %q", doc.Info.Title)
		}
		if _, ok := doc.Paths["/items"]; !ok {
			t.Fatalf("routes missing: %#v", doc.Paths)
		}
	})

	t.Run("format rejects non-json", func(t *testing.T) {
		r := newEngine(t)
		r.GET("/ping", okHandler).Name("ping")
		cmd := Command(r, Options{})
		code, out, errBuf := runDocsGenerate(t, cmd, "--format", "yaml")
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out != "" {
			t.Fatalf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errBuf, "only json") {
			t.Fatalf("stderr = %q", errBuf)
		}

		cmdJSON := Command(newEngine(t), Options{})
		code, _, errBuf = runDocsGenerate(t, cmdJSON, "--format", "json")
		if code != 0 {
			t.Fatalf("--format json exit code = %d, stderr=%q", code, errBuf)
		}
	})

	t.Run("nil engine errors", func(t *testing.T) {
		cmd := Command(nil, Options{})
		code, out, errBuf := runDocsGenerate(t, cmd)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out != "" {
			t.Fatalf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errBuf, "nil engine") {
			t.Fatalf("stderr = %q", errBuf)
		}
	})

	t.Run("build errors are passed through", func(t *testing.T) {
		r := newEngine(t)
		r.GET("/dup", okHandler)
		r.GET("/dup", okHandler)
		cmd := Command(r, Options{})
		code, out, errBuf := runDocsGenerate(t, cmd)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out != "" {
			t.Fatalf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errBuf, "duplicate route") {
			t.Fatalf("stderr = %q", errBuf)
		}
	})

	t.Run("single-document mode rejects --doc", func(t *testing.T) {
		r := newEngine(t)
		r.GET("/ping", okHandler).Name("ping")
		cmd := Command(r, Options{Title: "Single"})
		code, out, errBuf := runDocsGenerate(t, cmd, "--doc", "admin")
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out != "" {
			t.Fatalf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errBuf, "--doc") || !strings.Contains(errBuf, "multi-document") {
			t.Fatalf("stderr = %q, want --doc multi-document error", errBuf)
		}
	})

	t.Run("multi-document --doc writes selected document", func(t *testing.T) {
		r := newEngine(t)
		r.GET("/api/admin/users", okHandler).Name("admin.users").Summary("Admin users")
		r.GET("/api/app/profile", okHandler).Name("app.profile").Summary("App profile")
		opts := Options{Docs: []Doc{
			{Slug: "admin", Title: "Admin API", IncludePrefixes: []string{"/api/admin"}},
			{Slug: "app", IncludePrefixes: []string{"/api/app"}},
		}}

		cmd := Command(r, opts)
		code, out, errBuf := runDocsGenerate(t, cmd, "--doc", "admin")
		if code != 0 {
			t.Fatalf("exit code = %d, stderr=%q", code, errBuf)
		}
		var doc Document
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("stdout invalid JSON: %v", err)
		}
		if doc.Info.Title != "Admin API" {
			t.Fatalf("info.title = %q", doc.Info.Title)
		}
		if _, ok := doc.Paths["/api/admin/users"]; !ok {
			t.Fatalf("admin paths missing admin route: %#v", doc.Paths)
		}
		if _, ok := doc.Paths["/api/app/profile"]; ok {
			t.Fatalf("admin doc includes app route: %#v", doc.Paths)
		}

		target := filepath.Join(t.TempDir(), "nested", "app.json")
		cmd = Command(r, opts)
		code, out, errBuf = runDocsGenerate(t, cmd, "--doc", "app", "--out", target)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr=%q", code, errBuf)
		}
		if out != "" {
			t.Fatalf("stdout = %q, want empty", out)
		}
		data, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("read output: %v", err)
		}
		var appDoc Document
		if err := json.Unmarshal(data, &appDoc); err != nil {
			t.Fatalf("file invalid JSON: %v", err)
		}
		if appDoc.Info.Title != "app" || appDoc.Info.Version != "dev" {
			t.Fatalf("app doc info = %+v", appDoc.Info)
		}
		if _, ok := appDoc.Paths["/api/app/profile"]; !ok {
			t.Fatalf("app paths missing app route: %#v", appDoc.Paths)
		}
	})

	t.Run("multi-document without --doc writes one file per doc to --out dir", func(t *testing.T) {
		r := newEngine(t)
		r.GET("/api/admin/users", okHandler).Name("admin.users")
		r.GET("/api/app/profile", okHandler).Name("app.profile")
		opts := Options{Docs: []Doc{
			{Slug: "admin", Title: "Admin API", IncludePrefixes: []string{"/api/admin"}},
			{Slug: "app", IncludePrefixes: []string{"/api/app"}},
		}}
		dir := filepath.Join(t.TempDir(), "specs", "v1")
		cmd := Command(r, opts)
		code, out, errBuf := runDocsGenerate(t, cmd, "--out", dir)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr=%q", code, errBuf)
		}
		if out != "" {
			t.Fatalf("stdout = %q, want empty", out)
		}
		files := []struct {
			name      string
			wantTitle string
			wantPath  string
		}{
			{name: "admin.json", wantTitle: "Admin API", wantPath: "/api/admin/users"},
			{name: "app.json", wantTitle: "app", wantPath: "/api/app/profile"},
		}
		for _, file := range files {
			data, err := os.ReadFile(filepath.Join(dir, file.name))
			if err != nil {
				t.Fatalf("read %s: %v", file.name, err)
			}
			var doc Document
			if err := json.Unmarshal(data, &doc); err != nil {
				t.Fatalf("%s invalid JSON: %v", file.name, err)
			}
			if doc.Info.Title != file.wantTitle {
				t.Fatalf("%s info.title = %q, want %q", file.name, doc.Info.Title, file.wantTitle)
			}
			if _, ok := doc.Paths[file.wantPath]; !ok {
				t.Fatalf("%s paths missing %s: %#v", file.name, file.wantPath, doc.Paths)
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("ReadDir: %v", err)
		}
		if len(entries) != len(files) {
			t.Fatalf("out dir entries = %d, want %d", len(entries), len(files))
		}
	})

	t.Run("multi-document errors", func(t *testing.T) {
		r := newEngine(t)
		r.GET("/api/admin/users", okHandler).Name("admin.users")
		r.GET("/api/app/profile", okHandler).Name("app.profile")
		opts := Options{Docs: []Doc{
			{Slug: "admin", IncludePrefixes: []string{"/api/admin"}},
			{Slug: "app", IncludePrefixes: []string{"/api/app"}},
		}}

		t.Run("missing out without doc", func(t *testing.T) {
			code, out, errBuf := runDocsGenerate(t, Command(r, opts))
			if code != 1 || out != "" || !strings.Contains(errBuf, "--out") || !strings.Contains(errBuf, "--doc") {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errBuf)
			}
		})

		t.Run("unknown doc", func(t *testing.T) {
			code, out, errBuf := runDocsGenerate(t, Command(r, opts), "--doc", "missing")
			if code != 1 || out != "" || !strings.Contains(errBuf, `unknown document slug "missing"`) {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errBuf)
			}
		})

		t.Run("invalid multi-document options", func(t *testing.T) {
			bad := Options{Title: "API", Docs: opts.Docs}
			code, out, errBuf := runDocsGenerate(t, Command(r, bad), "--out", filepath.Join(t.TempDir(), "out"))
			if code != 1 || out != "" || !strings.Contains(errBuf, "Options.Title") {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errBuf)
			}
		})

		t.Run("generation failure leaves no partial files", func(t *testing.T) {
			badRoutes := newEngine(t)
			badRoutes.GET("/api/admin/users", okHandler).Name("admin.users")
			badRoutes.GET("/api/app/bad", okHandler).Name("app.bad").Error(0, "invalid code")
			dir := filepath.Join(t.TempDir(), "specs")
			code, out, errBuf := runDocsGenerate(t, Command(badRoutes, opts), "--out", dir)
			if code != 1 || out != "" {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errBuf)
			}
			if !strings.Contains(errBuf, `doc "app"`) || !strings.Contains(errBuf, "error code") {
				t.Fatalf("stderr = %q, want app doc generation error", errBuf)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("output dir exists after failure: %v", err)
			}
		})

		t.Run("--doc isolates the selected document", func(t *testing.T) {
			badRoutes := newEngine(t)
			badRoutes.GET("/api/admin/users", okHandler).Name("admin.users")
			badRoutes.GET("/api/app/bad", okHandler).Name("app.bad").Error(0, "invalid code")
			code, out, errBuf := runDocsGenerate(t, Command(badRoutes, opts), "--doc", "admin")
			if code != 0 {
				t.Fatalf("--doc admin exit code = %d, stderr=%q", code, errBuf)
			}
			if !strings.Contains(out, `"title": "admin"`) || !strings.Contains(out, `"/api/admin/users"`) {
				t.Fatalf("--doc admin stdout = %s", out)
			}
			code, out, errBuf = runDocsGenerate(t, Command(badRoutes, opts), "--doc", "app")
			if code != 1 || out != "" || !strings.Contains(errBuf, `doc "app"`) {
				t.Fatalf("--doc app code=%d stdout=%q stderr=%q", code, out, errBuf)
			}
		})
	})
}
