package scaffold

import (
	"bytes"
	"context"
	"errors"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

var expectedFiles = []string{
	".env.example",
	".gitignore",
	"cmd/app/main.go",
	"commands/commands.go",
	"commands/user_count.go",
	"factories/user_factory.go",
	"go.mod",
	"internal/handler/user.go",
	"internal/model/user.go",
	"internal/routes/routes.go",
	"jobs/jobs.go",
	"jobs/send_welcome_email.go",
	"lang/en.go",
	"lang/messages.go",
	"lang/zh_cn.go",
	"migrations/20261222_create_queue_jobs.go",
	"migrations/20261222_create_refresh_tokens.go",
	"migrations/20261222_create_users.go",
	"migrations/20261223_create_cache_entries.go",
	"seeders/seeders.go",
	"seeders/user_seeder.go",
}

var expectedMiniFiles = []string{
	".env.example",
	".gitignore",
	"cmd/app/main.go",
	"go.mod",
	"internal/routes/routes.go",
}

func TestGenerate(t *testing.T) {
	t.Run("defaults from directory name", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "demo-app")
		res, err := Generate(context.Background(), Options{Dir: dir})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if res.Dir != dir {
			t.Fatalf("Result.Dir = %q, want %q", res.Dir, dir)
		}
		sort.Strings(res.Files)
		if !reflect.DeepEqual(res.Files, expectedFiles) {
			t.Fatalf("Result.Files = %v, want %v", res.Files, expectedFiles)
		}

		envExample := readFile(t, filepath.Join(dir, ".env.example"))
		if !strings.Contains(envExample, "APP_NAME=demo-app\n") {
			t.Errorf(".env.example missing APP_NAME=demo-app:\n%s", envExample)
		}
		if strings.Contains(envExample, "APP_NAME="+defaultAppName) {
			t.Errorf(".env.example kept template APP_NAME:\n%s", envExample)
		}

		gomod := readFile(t, filepath.Join(dir, "go.mod"))
		if !strings.Contains(gomod, "module demo-app\n") {
			t.Errorf("go.mod missing module line:\n%s", gomod)
		}
		if !strings.Contains(gomod, "\ngo 1.27.3\n") {
			t.Errorf("go.mod missing go 1.27.3:\n%s", gomod)
		}
		if strings.Contains(gomod, "require ") {
			t.Errorf("go.mod wrote require without FrameworkVersion:\n%s", gomod)
		}

		assertNoTemplatePrefix(t, dir)
		mainGo := readFile(t, filepath.Join(dir, "cmd/app/main.go"))
		if !strings.Contains(mainGo, `"github.com/yekern/gin-simple-framework/app"`) || !strings.Contains(mainGo, "app.Run(") {
			t.Errorf("main.go should import framework app and call app.Run:\n%s", mainGo)
		}
		if _, err := os.Stat(filepath.Join(dir, ".env")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf(".env should not be auto-created: stat err = %v", err)
		}
	})

	t.Run("explicit module app name and framework version", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "ignored-dir-name")
		res, err := Generate(context.Background(), Options{
			Dir:              dir,
			Module:           "github.com/acme/example",
			AppName:          "example-api",
			FrameworkVersion: "v1.2.3",
		})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(res.Files) != len(expectedFiles) {
			t.Fatalf("Result.Files = %v, want %d files", res.Files, len(expectedFiles))
		}

		envExample := readFile(t, filepath.Join(dir, ".env.example"))
		if !strings.Contains(envExample, "APP_NAME=example-api\n") {
			t.Errorf(".env.example missing APP_NAME=example-api:\n%s", envExample)
		}
		gomod := readFile(t, filepath.Join(dir, "go.mod"))
		want := "module github.com/acme/example\n\ngo 1.27.3\n\nrequire github.com/yekern/gin-simple-framework v1.2.3\n"
		if gomod != want {
			t.Errorf("go.mod = %q, want %q", gomod, want)
		}
		assertNoTemplatePrefix(t, dir)
		for _, rel := range []string{"cmd/app/main.go", "internal/routes/routes.go"} {
			if got := readFile(t, filepath.Join(dir, rel)); !strings.Contains(got, `"github.com/acme/example/internal/`) {
				t.Errorf("%s missing rewritten import:\n%s", rel, got)
			}
		}
		mainGo := readFile(t, filepath.Join(dir, "cmd/app/main.go"))
		if strings.Contains(mainGo, "ignored-dir-name") {
			t.Errorf("main.go contains directory name instead of explicit module:\n%s", mainGo)
		}

		for _, rel := range expectedFiles {
			if !strings.HasSuffix(rel, ".go") {
				continue
			}
			src := readFile(t, filepath.Join(dir, rel))
			formatted, err := format.Source([]byte(src))
			if err != nil {
				t.Errorf("format %s: %v", rel, err)
				continue
			}
			if string(formatted) != src {
				t.Errorf("generated %s is not gofmt-formatted", rel)
			}
		}
	})

	t.Run("dot directory uses working directory name", func(t *testing.T) {
		work := filepath.Join(t.TempDir(), "dot-project")
		if err := os.MkdirAll(work, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		t.Chdir(work)
		res, err := Generate(context.Background(), Options{Dir: "."})
		if err != nil {
			t.Fatalf("Generate into dot dir: %v", err)
		}
		if len(res.Files) != len(expectedFiles) {
			t.Fatalf("Result.Files = %v, want %d files", res.Files, len(expectedFiles))
		}
		if got := readFile(t, filepath.Join(work, "go.mod")); !strings.Contains(got, "module dot-project\n") {
			t.Errorf("go.mod missing module dot-project:\n%s", got)
		}
		if got := readFile(t, filepath.Join(work, ".env.example")); !strings.Contains(got, "APP_NAME=dot-project\n") {
			t.Errorf(".env.example missing APP_NAME=dot-project:\n%s", got)
		}
	})

	t.Run("existing empty directory is usable", func(t *testing.T) {
		dir := t.TempDir()
		res, err := Generate(context.Background(), Options{Dir: dir, AppName: "custom"})
		if err != nil {
			t.Fatalf("Generate into empty dir: %v", err)
		}
		if len(res.Files) != len(expectedFiles) {
			t.Fatalf("Result.Files = %v, want %d files", res.Files, len(expectedFiles))
		}
		if env := readFile(t, filepath.Join(dir, ".env.example")); !strings.Contains(env, "APP_NAME=custom\n") {
			t.Errorf(".env.example missing APP_NAME=custom:\n%s", env)
		}
	})

	t.Run("mini option generates minimal skeleton", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "mini-app")
		res, err := Generate(context.Background(), Options{
			Dir:              dir,
			Module:           "github.com/acme/mini",
			FrameworkVersion: "v1.2.3",
			Mini:             true,
		})
		if err != nil {
			t.Fatalf("Generate mini: %v", err)
		}
		sort.Strings(res.Files)
		if !reflect.DeepEqual(res.Files, expectedMiniFiles) {
			t.Fatalf("Result.Files = %v, want %v", res.Files, expectedMiniFiles)
		}
		if got := readFile(t, filepath.Join(dir, ".env.example")); !strings.Contains(got, "APP_NAME=mini-app\n") {
			t.Errorf(".env.example missing APP_NAME=mini-app:\n%s", got)
		}
		wantMod := "module github.com/acme/mini\n\ngo 1.27.3\n\nrequire github.com/yekern/gin-simple-framework v1.2.3\n"
		if got := readFile(t, filepath.Join(dir, "go.mod")); got != wantMod {
			t.Errorf("go.mod = %q, want %q", got, wantMod)
		}
		assertNoTemplatePrefix(t, dir)
		mainGo := readFile(t, filepath.Join(dir, "cmd/app/main.go"))
		if !strings.Contains(mainGo, `"github.com/yekern/gin-simple-framework/app"`) ||
			!strings.Contains(mainGo, `"github.com/acme/mini/internal/routes"`) ||
			!strings.Contains(mainGo, "app.Run(") {
			t.Errorf("mini main.go should use framework app and rewritten routes import:\n%s", mainGo)
		}
		if code := stripLineComments(mainGo); strings.Contains(code, "Packages:") || strings.Contains(code, "app.Database()") {
			t.Errorf("mini main.go must leave Packages empty:\n%s", code)
		}
		routesGo := readFile(t, filepath.Join(dir, "internal/routes/routes.go"))
		if !strings.Contains(routesGo, `"github.com/yekern/gin-simple-framework/app"`) ||
			!strings.Contains(routesGo, "*app.App") {
			t.Errorf("mini routes.go missing framework app import:\n%s", routesGo)
		}
	})

	t.Run("concurrent generation to different directories", func(t *testing.T) {
		root := t.TempDir()
		const n = 4
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			dir := filepath.Join(root, "proj-"+string(rune('a'+i)))
			wg.Add(1)
			go func(i int, dir string) {
				defer wg.Done()
				_, errs[i] = Generate(context.Background(), Options{Dir: dir, Module: "example.com/" + filepath.Base(dir)})
			}(i, dir)
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("goroutine %d: %v", i, err)
			}
		}
		for i := range n {
			dir := filepath.Join(root, "proj-"+string(rune('a'+i)))
			if got := readFile(t, filepath.Join(dir, "go.mod")); !strings.Contains(got, "module example.com/"+filepath.Base(dir)+"\n") {
				t.Errorf("%s go.mod wrong module:\n%s", dir, got)
			}
		}
	})
}

func TestGenerateErrors(t *testing.T) {
	t.Run("missing dir option", func(t *testing.T) {
		if _, err := Generate(context.Background(), Options{}); err == nil {
			t.Fatal("expected error for empty Dir")
		}
	})

	t.Run("target is a file", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "existing.txt")
		writeFile(t, target, "keep")
		if _, err := Generate(context.Background(), Options{Dir: target}); err == nil {
			t.Fatal("expected error when target is a file")
		}
		if got := readFile(t, target); got != "keep" {
			t.Fatalf("existing file modified: %q", got)
		}
		entries := readDirNames(t, dir)
		if !reflect.DeepEqual(entries, []string{"existing.txt"}) {
			t.Fatalf("unexpected files after failed generate: %v", entries)
		}
	})

	t.Run("non-empty directory is rejected without writes", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "keep.txt"), "keep")
		if _, err := Generate(context.Background(), Options{Dir: dir}); err == nil {
			t.Fatal("expected error for non-empty directory")
		}
		if got := readFile(t, filepath.Join(dir, "keep.txt")); got != "keep" {
			t.Fatalf("existing file modified: %q", got)
		}
		entries := readDirNames(t, dir)
		if !reflect.DeepEqual(entries, []string{"keep.txt"}) {
			t.Fatalf("unexpected files after failed generate: %v", entries)
		}
	})

	t.Run("tidy failure retains generated files", func(t *testing.T) {
		// 空 PATH 让子进程找不到 go，确定性地触发 go mod tidy 失败。
		t.Setenv("PATH", t.TempDir())
		dir := filepath.Join(t.TempDir(), "tidy-fail")
		res, err := Generate(context.Background(), Options{Dir: dir, Tidy: true})
		if err == nil {
			t.Fatal("expected go mod tidy failure")
		}
		if !strings.Contains(err.Error(), "go mod tidy") {
			t.Fatalf("error should mention go mod tidy: %v", err)
		}
		if res == nil {
			t.Fatal("expected partial Result on tidy failure")
		}
		for _, rel := range expectedFiles {
			if _, statErr := os.Stat(filepath.Join(dir, rel)); statErr != nil {
				t.Errorf("generated file %s not retained: %v", rel, statErr)
			}
		}
	})
}

func TestTemplate(t *testing.T) {
	t.Run("embedded full template matches example app", func(t *testing.T) {
		repoRoot := repoRootDir(t)
		exampleRoot := filepath.Join(repoRoot, "examples/app")
		var shared []string
		err := filepath.WalkDir(exampleRoot, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(exampleRoot, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			shared = append(shared, rel)
			tpl, err := templateFS.ReadFile(templateRootApp + "/" + rel)
			if err != nil {
				t.Errorf("embedded full template missing %s: %v", rel, err)
				return nil
			}
			example, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !bytes.Equal(tpl, example) {
				t.Errorf("template _template/app/%s differs from examples/app/%s", rel, rel)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk example app: %v", err)
		}
		if len(shared) != 19 {
			t.Fatalf("examples/app non-test files = %d, want 19", len(shared))
		}

		var got []string
		err = fs.WalkDir(templateFS, templateRootApp, func(name string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			got = append(got, strings.TrimPrefix(name, templateRootApp+"/"))
			return nil
		})
		if err != nil {
			t.Fatalf("walk full template: %v", err)
		}
		sort.Strings(got)
		sort.Strings(shared)
		want := append(append([]string(nil), shared...), ".gitignore")
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("embedded full template files = %v, want %v", got, want)
		}

		gitignore := readTemplate(t, templateRootApp, ".gitignore")
		for _, want := range []string{".env", "storage/", "build/"} {
			if !strings.Contains(gitignore, want) {
				t.Errorf("full .gitignore missing %q:\n%s", want, gitignore)
			}
		}

		mainGo := readTemplate(t, templateRootApp, "cmd/app/main.go")
		if code := stripLineComments(mainGo); strings.Contains(code, "Packages:") || strings.Contains(code, "app.Database()") {
			t.Errorf("full template main.go must not list built-in Packages:\n%s", code)
		}
		if !strings.Contains(mainGo, "Options.Modules") {
			t.Errorf("full template main.go missing explicit Modules assembly comment:\n%s", mainGo)
		}
		if !strings.Contains(mainGo, `"github.com/yekern/gin-simple-framework/app"`) ||
			!strings.Contains(mainGo, "app.Run(") {
			t.Errorf("full template main.go should import framework app and call app.Run:\n%s", mainGo)
		}
		if !strings.Contains(mainGo, `var version = "1.0.0"`) || !strings.Contains(mainGo, "Version:  version,") {
			t.Errorf("full template main.go must expose injectable version 1.0.0:\n%s", mainGo)
		}
		routesGo := readTemplate(t, templateRootApp, "internal/routes/routes.go")
		if !strings.Contains(routesGo, `"github.com/yekern/gin-simple-framework/app"`) ||
			!strings.Contains(routesGo, "*app.App") {
			t.Errorf("full template routes.go should use framework app.App:\n%s", routesGo)
		}
	})

	t.Run("embedded mini template contains minimal skeleton", func(t *testing.T) {
		var got []string
		err := fs.WalkDir(templateFS, templateRootMini, func(name string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			got = append(got, strings.TrimPrefix(name, templateRootMini+"/"))
			return nil
		})
		if err != nil {
			t.Fatalf("walk mini template: %v", err)
		}
		sort.Strings(got)
		want := make([]string, 0, len(expectedMiniFiles))
		for _, rel := range expectedMiniFiles {
			if rel != "go.mod" {
				want = append(want, rel)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("embedded mini template files = %v, want %v", got, want)
		}

		env := readTemplate(t, templateRootMini, ".env.example")
		for _, key := range []string{"APP_NAME=" + defaultAppName + "\n", "APP_ENV=", "APP_DEBUG="} {
			if !strings.Contains(env, key) {
				t.Errorf(".env.example missing %q:\n%s", key, env)
			}
		}
		gitignore := readTemplate(t, templateRootMini, ".gitignore")
		for _, want := range []string{".env", "storage/", "build/"} {
			if !strings.Contains(gitignore, want) {
				t.Errorf(".gitignore missing %q:\n%s", want, gitignore)
			}
		}

		mainGo := readTemplate(t, templateRootMini, "cmd/app/main.go")
		if !strings.Contains(mainGo, `"github.com/yekern/gin-simple-framework/app"`) ||
			!strings.Contains(mainGo, `"`+templateModule+`/internal/routes"`) ||
			!strings.Contains(mainGo, "app.Run(") {
			t.Errorf("mini main.go should import framework app and use template module routes prefix:\n%s", mainGo)
		}
		if code := stripLineComments(mainGo); strings.Contains(code, "Packages:") || strings.Contains(code, "app.Database()") {
			t.Errorf("mini template main.go must leave Packages empty:\n%s", code)
		}
		if !strings.Contains(mainGo, `var version = "0.1.0"`) || !strings.Contains(mainGo, "Version: version,") {
			t.Errorf("mini template main.go must expose injectable version 0.1.0:\n%s", mainGo)
		}

		routesGo := readTemplate(t, templateRootMini, "internal/routes/routes.go")
		if !strings.Contains(routesGo, `r.GET("/ping"`) || !strings.Contains(routesGo, `"message": "pong"`) {
			t.Errorf("mini routes.go missing /ping handler:\n%s", routesGo)
		}
		if !strings.Contains(routesGo, `"github.com/yekern/gin-simple-framework/app"`) ||
			!strings.Contains(routesGo, "*app.App") {
			t.Errorf("mini routes.go should use framework app.App:\n%s", routesGo)
		}
	})

	t.Run("rewrite replaces module prefix and app name", func(t *testing.T) {
		src := "import \"" + templateModule + "/internal/routes\"\nAPP_NAME=" + defaultAppName + "\n"
		got := rewriteFile(".env.example", src, "example.com/newproj", "newapp")
		want := "import \"example.com/newproj/internal/routes\"\nAPP_NAME=newapp\n"
		if got != want {
			t.Fatalf("rewriteFile = %q, want %q", got, want)
		}
		// 非 .env.example 文件不改 APP_NAME。
		got = rewriteFile("cmd/app/main.go", "APP_NAME="+defaultAppName+"\n", "example.com/newproj", "newapp")
		if got != "APP_NAME="+defaultAppName+"\n" {
			t.Fatalf("rewriteFile changed non-env file: %q", got)
		}
	})
}

func assertNoTemplatePrefix(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(name string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), templateModule) {
			t.Errorf("%s still contains template module prefix", name)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk generated dir: %v", err)
	}
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(data)
}

func readTemplate(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := templateFS.ReadFile(root + "/" + rel)
	if err != nil {
		t.Fatalf("read embedded template %s/%s: %v", root, rel, err)
	}
	return string(data)
}

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func readDirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func stripLineComments(src string) string {
	lines := strings.Split(src, "\n")
	out := lines[:0]
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "//") {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
