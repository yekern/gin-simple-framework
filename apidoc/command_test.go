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
}
