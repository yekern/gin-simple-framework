package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runApp 按真实 CLI 方式执行 gsf 参数；每次构造新的 root command tree，不复用命令与 flag 状态。
func runApp(t *testing.T, version string, args ...string) (int, string, string) {
	t.Helper()
	in := &bytes.Buffer{}
	out := &bytes.Buffer{}
	errBuf := &bytes.Buffer{}
	root := newRootCommand(version)
	root.SetIn(in)
	root.SetOut(out)
	root.SetErr(errBuf)
	code := execute(context.Background(), root, args)
	return code, out.String(), errBuf.String()
}

func TestNewCommand(t *testing.T) {
	t.Run("creates project and prints next steps", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "demo-app")
		code, out, errOut := runApp(t, "dev", "new", "--no-tidy", dir)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, errOut)
		}
		if errOut != "" {
			t.Fatalf("stderr = %q, want empty", errOut)
		}
		want := fmt.Sprintf("created %s (23 files)\nnext: cd %s && cp .env.example .env && go run ./cmd/app\n", dir, dir)
		if out != want {
			t.Fatalf("stdout = %q, want %q", out, want)
		}
		if got := readFile(t, filepath.Join(dir, "go.mod")); !strings.Contains(got, "module demo-app\n") {
			t.Errorf("go.mod missing default module:\n%s", got)
		}
		if got := readFile(t, filepath.Join(dir, ".env.example")); !strings.Contains(got, "APP_NAME=demo-app\n") {
			t.Errorf(".env.example missing default APP_NAME:\n%s", got)
		}
		for _, rel := range []string{
			".env.example",
			".gitignore",
			"go.mod",
			"cmd/app/main.go",
			"commands/commands.go",
			"factories/user_factory.go",
			"internal/application/app.go",
			"internal/application/packages.go",
			"internal/handler/user.go",
			"internal/model/user.go",
			"internal/routes/routes.go",
			"jobs/send_welcome_email.go",
			"lang/messages.go",
			"migrations/20261222_create_refresh_tokens.go",
			"migrations/20261222_create_queue_jobs.go",
			"migrations/20261223_create_cache_entries.go",
			"seeders/user_seeder.go",
		} {
			if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
				t.Errorf("generated file %s missing: %v", rel, err)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, ".env")); !os.IsNotExist(err) {
			t.Errorf(".env should not be auto-created: stat err = %v", err)
		}
	})

	t.Run("module flag before positional argument", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "ignored-dir")
		code, out, errOut := runApp(t, "dev", "new", "--module", "github.com/acme/demo", "--no-tidy", dir)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, errOut)
		}
		if !strings.Contains(out, "created "+dir+" (23 files)\n") || !strings.Contains(out, "cp .env.example .env") {
			t.Errorf("stdout = %q", out)
		}
		if got := readFile(t, filepath.Join(dir, "go.mod")); !strings.Contains(got, "module github.com/acme/demo\n") {
			t.Errorf("go.mod missing --module value:\n%s", got)
		}
		mainGo := readFile(t, filepath.Join(dir, "cmd/app/main.go"))
		if !strings.Contains(mainGo, `"github.com/acme/demo/internal/application"`) {
			t.Errorf("main.go missing rewritten module import:\n%s", mainGo)
		}
		if strings.Contains(mainGo, "examples/app/internal") {
			t.Errorf("main.go kept template module prefix:\n%s", mainGo)
		}
		if !strings.Contains(mainGo, "jobs.All()") || strings.Contains(mainGo, "Packages:") {
			t.Errorf("main.go should be the config-driven full template:\n%s", mainGo)
		}
	})

	t.Run("flags after positional argument", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "after-flags")
		code, out, errOut := runApp(t, "dev", "new", dir, "--module", "github.com/acme/after", "--no-tidy")
		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, errOut)
		}
		if !strings.Contains(out, "created "+dir+" (23 files)\n") || !strings.Contains(out, "cp .env.example .env") {
			t.Errorf("stdout = %q", out)
		}
		if got := readFile(t, filepath.Join(dir, "go.mod")); !strings.Contains(got, "module github.com/acme/after\n") {
			t.Errorf("go.mod missing --module value:\n%s", got)
		}
	})

	t.Run("mini flag creates minimal project and prints next steps", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "mini-app")
		code, out, errOut := runApp(t, "dev", "new", "--mini", "--no-tidy", dir)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, errOut)
		}
		if errOut != "" {
			t.Fatalf("stderr = %q, want empty", errOut)
		}
		want := fmt.Sprintf("created %s (7 files)\nnext: cd %s && go run ./cmd/app\n", dir, dir)
		if out != want {
			t.Fatalf("stdout = %q, want %q", out, want)
		}
		if got := readFile(t, filepath.Join(dir, ".env.example")); !strings.Contains(got, "APP_NAME=mini-app\n") {
			t.Errorf(".env.example missing default APP_NAME:\n%s", got)
		}
		for _, rel := range []string{
			".env.example",
			".gitignore",
			"go.mod",
			"cmd/app/main.go",
			"internal/application/app.go",
			"internal/application/packages.go",
			"internal/routes/routes.go",
		} {
			if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
				t.Errorf("generated file %s missing: %v", rel, err)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "internal/handler/user.go")); !os.IsNotExist(err) {
			t.Errorf("mini project should not include full-template user handler: stat err = %v", err)
		}
	})

	t.Run("mini flag after positional argument", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "mini-after")
		code, out, errOut := runApp(t, "dev", "new", dir, "--mini", "--no-tidy")
		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, errOut)
		}
		want := fmt.Sprintf("created %s (7 files)\nnext: cd %s && go run ./cmd/app\n", dir, dir)
		if out != want {
			t.Errorf("stdout = %q, want %q", out, want)
		}
	})

	t.Run("no-tidy skips go mod tidy", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		dir := filepath.Join(t.TempDir(), "offline-app")
		code, _, errOut := runApp(t, "dev", "new", "--no-tidy", dir)
		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, errOut)
		}
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
			t.Fatalf("go.mod missing: %v", err)
		}
	})

	t.Run("new help lists flags", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "new", "--help")
		if code != 0 {
			t.Fatalf("exit code = %d, stderr = %q", code, errOut)
		}
		if errOut != "" {
			t.Fatalf("stderr = %q, want empty", errOut)
		}
		for _, want := range []string{"Usage:", "gsf new", "--module", "--no-tidy", "--mini"} {
			if !strings.Contains(out, want) {
				t.Errorf("help missing %q:\n%s", want, out)
			}
		}
	})
}

func TestNewErrors(t *testing.T) {
	t.Run("missing dir exits with usage error", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "new", "--no-tidy")
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		if out != "" {
			t.Errorf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errOut, "error: 用法: gsf new") || !strings.Contains(errOut, "Usage:\n  gsf new") {
			t.Errorf("stderr = %q", errOut)
		}
		if strings.Contains(errOut, "Available Commands:") {
			t.Errorf("stderr printed root usage:\n%s", errOut)
		}
	})

	t.Run("multiple positional args", func(t *testing.T) {
		code, _, errOut := runApp(t, "dev", "new", "a", "b")
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		if !strings.Contains(errOut, "error: 用法: gsf new") || !strings.Contains(errOut, "Usage:\n  gsf new") {
			t.Errorf("stderr = %q", errOut)
		}
	})

	t.Run("unknown flag", func(t *testing.T) {
		code, _, errOut := runApp(t, "dev", "new", "--bogus", "dir")
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		if !strings.Contains(errOut, "error: ") || !strings.Contains(errOut, "bogus") || !strings.Contains(errOut, "Usage:\n  gsf new") {
			t.Errorf("stderr = %q", errOut)
		}
	})

	t.Run("non-empty target is rejected without writes", func(t *testing.T) {
		dir := t.TempDir()
		keep := filepath.Join(dir, "keep.txt")
		if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, _, errOut := runApp(t, "dev", "new", "--no-tidy", dir)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1; stderr = %q", code, errOut)
		}
		if !strings.Contains(errOut, "error: ") || !strings.Contains(errOut, "非空") {
			t.Errorf("stderr = %q", errOut)
		}
		if strings.Contains(errOut, "Usage:") {
			t.Errorf("run error printed usage:\n%s", errOut)
		}
		if got := readFile(t, keep); got != "keep" {
			t.Fatalf("existing file modified: %q", got)
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "keep.txt" {
			t.Fatalf("unexpected entries after failure: %v", entries)
		}
	})

	t.Run("file target is rejected", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "existing.txt")
		if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, _, errOut := runApp(t, "dev", "new", "--no-tidy", target)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1; stderr = %q", code, errOut)
		}
		if !strings.Contains(errOut, "error: ") || strings.Contains(errOut, "Usage:") {
			t.Errorf("stderr = %q", errOut)
		}
		if got := readFile(t, target); got != "keep" {
			t.Fatalf("target file modified: %q", got)
		}
	})

	t.Run("tidy failure keeps generated files", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		dir := filepath.Join(t.TempDir(), "tidy-fail")
		code, _, errOut := runApp(t, "dev", "new", dir)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1; stderr = %q", code, errOut)
		}
		if !strings.Contains(errOut, "go mod tidy") || strings.Contains(errOut, "Usage:") {
			t.Errorf("stderr = %q, want go mod tidy error without usage", errOut)
		}
		for _, rel := range []string{"go.mod", ".env.example", "cmd/app/main.go", "internal/application/app.go", "internal/handler/user.go"} {
			if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
				t.Errorf("generated file %s not retained: %v", rel, err)
			}
		}
	})
}

func TestVersion(t *testing.T) {
	t.Run("normalize build info version", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{in: "", want: ""},
			{in: "(devel)", want: ""},
			{in: "v1.2.3+dirty", want: ""},
			{in: "v1.2.3", want: "v1.2.3"},
		}
		for _, tc := range cases {
			if got := normalizeVersion(tc.in); got != tc.want {
				t.Errorf("normalizeVersion(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("app version falls back to dev", func(t *testing.T) {
		want := frameworkVersion()
		if want == "" {
			want = "dev"
		}
		if got := appVersion(); got != want || got == "" {
			t.Fatalf("appVersion() = %q, want %q", got, want)
		}
		if frameworkVersion() == "" && appVersion() != "dev" {
			t.Fatalf("appVersion() = %q, want dev fallback", appVersion())
		}
	})

	t.Run("version flag prints gsf version", func(t *testing.T) {
		code, out, errOut := runApp(t, "v1.2.3", "--version")
		if code != 0 || errOut != "" {
			t.Fatalf("exit code = %d, stderr = %q", code, errOut)
		}
		if out != "gsf v1.2.3\n" {
			t.Fatalf("stdout = %q, want %q", out, "gsf v1.2.3\n")
		}
	})

	t.Run("help lists new command", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "--help")
		if code != 0 || errOut != "" {
			t.Fatalf("exit code = %d, stderr = %q", code, errOut)
		}
		for _, want := range []string{"Usage:", "gsf", "new", "make"} {
			if !strings.Contains(out, want) {
				t.Errorf("help missing %q:\n%s", want, out)
			}
		}
	})
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(data)
}
