package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func replaceGoBuild(t *testing.T, fn func(context.Context, goBuildSpec, io.Writer, io.Writer) error) {
	t.Helper()
	old := goBuild
	goBuild = fn
	t.Cleanup(func() { goBuild = old })
}

func replaceDetectVersion(t *testing.T, fn func(context.Context, string) string) {
	t.Helper()
	old := detectVersion
	detectVersion = fn
	t.Cleanup(func() { detectVersion = old })
}

func newBuildModule(t *testing.T, modulePath string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+modulePath+"\n\ngo 1.27.3\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	return dir
}

func hostBinaryName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func lastEnvValue(env []string, key string) string {
	value := ""
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			value = strings.TrimPrefix(entry, prefix)
		}
	}
	return value
}

func TestBuild(t *testing.T) {
	t.Run("builds host target with default package and injected version", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		replaceDetectVersion(t, func(context.Context, string) string {
			t.Fatal("detectVersion should not run when --version is explicit")
			return ""
		})
		var got goBuildSpec
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			got = spec
			return nil
		})

		code, out, errOut := runApp(t, "dev", "build", "--version", "v1.2.3")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		artifact := hostBinaryName("demo")
		wantOut := fmt.Sprintf("build %s/%s: go build -ldflags \"-X main.version=v1.2.3\" -o build/%s ./cmd/app\nbuilt build/%s\n",
			runtime.GOOS, runtime.GOARCH, artifact, artifact)
		if out != wantOut {
			t.Fatalf("stdout = %q, want %q", out, wantOut)
		}
		wantSpec := goBuildSpec{
			Root:    dir,
			Package: "./cmd/app",
			Output:  filepath.Join(dir, "build", artifact),
			Version: "v1.2.3",
			Target:  hostBuildTarget(),
		}
		if got != wantSpec {
			t.Fatalf("goBuild spec = %+v, want %+v", got, wantSpec)
		}
	})

	t.Run("custom package and relative output creates parent directories", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		var got goBuildSpec
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			got = spec
			return nil
		})

		code, out, errOut := runApp(t, "dev", "build", "--package", "./cmd/server", "--output", "dist/bin/demo", "--version", "v2")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if got.Package != "./cmd/server" {
			t.Errorf("package = %q, want ./cmd/server", got.Package)
		}
		if want := filepath.Join(dir, "dist", "bin", "demo"); got.Output != want {
			t.Errorf("output = %q, want %q", got.Output, want)
		}
		if info, err := os.Stat(filepath.Join(dir, "dist", "bin")); err != nil || !info.IsDir() {
			t.Errorf("parent directory not created: info=%v err=%v", info, err)
		}
		wantOut := fmt.Sprintf("build %s/%s: go build -ldflags \"-X main.version=v2\" -o dist/bin/demo ./cmd/server\nbuilt dist/bin/demo\n",
			runtime.GOOS, runtime.GOARCH)
		if out != wantOut {
			t.Fatalf("stdout = %q, want %q", out, wantOut)
		}
	})

	t.Run("absolute output path is preserved and quoted when it contains spaces", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		abs := filepath.Join(t.TempDir(), "my app", hostBinaryName("demo"))
		var got goBuildSpec
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			got = spec
			return nil
		})

		code, out, errOut := runApp(t, "dev", "build", "--version", "v1", "-o", abs)
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if got.Output != abs {
			t.Errorf("output = %q, want %q", got.Output, abs)
		}
		parent := filepath.Dir(abs)
		if info, err := os.Stat(parent); err != nil || !info.IsDir() {
			t.Errorf("parent directory not created: info=%v err=%v", info, err)
		}
		display := filepath.ToSlash(abs)
		if !strings.Contains(out, `-o "`+display+`"`) {
			t.Errorf("stdout command missing quoted absolute output:\n%s", out)
		}
		if !strings.Contains(out, "built "+display+"\n") {
			t.Errorf("stdout missing built absolute output:\n%s", out)
		}
	})

	t.Run("version resolution trims git describe and falls back to dev", func(t *testing.T) {
		cases := []struct {
			name     string
			detected string
			want     string
		}{
			{name: "git describe output", detected: "v1.2.3-4-gabcdef\n", want: "v1.2.3-4-gabcdef"},
			{name: "empty output falls back", detected: "", want: "dev"},
			{name: "whitespace-only output falls back", detected: "  \n", want: "dev"},
			{name: "invalid output falls back", detected: "v1 2", want: "dev"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := newBuildModule(t, "example.com/acme/demo")
				t.Chdir(dir)
				replaceDetectVersion(t, func(context.Context, string) string { return tc.detected })
				var got goBuildSpec
				replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
					got = spec
					return nil
				})

				code, out, errOut := runApp(t, "dev", "build")
				if code != 0 || errOut != "" {
					t.Fatalf("exit = %d, stderr = %q", code, errOut)
				}
				if got.Version != tc.want {
					t.Errorf("version = %q, want %q", got.Version, tc.want)
				}
				if !strings.Contains(out, "main.version="+tc.want) {
					t.Errorf("stdout missing injected version %q:\n%s", tc.want, out)
				}
			})
		}
	})

	t.Run("binary name falls back to project directory name", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "fallback-name")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/\n\ngo 1.27.3\n"), 0o644); err != nil {
			t.Fatalf("write go.mod: %v", err)
		}
		got, err := projectBinaryName(dir)
		if err != nil {
			t.Fatalf("projectBinaryName: %v", err)
		}
		if got != "fallback-name" {
			t.Fatalf("binary name = %q, want fallback-name", got)
		}
	})

	t.Run("go build environment forces CGO disabled and target variables", func(t *testing.T) {
		env := goBuildEnv(buildTarget{OS: "linux", Arch: "amd64"})
		for key, want := range map[string]string{
			"CGO_ENABLED": "0",
			"GOOS":        "linux",
			"GOARCH":      "amd64",
		} {
			if got := lastEnvValue(env, key); got != want {
				t.Errorf("%s = %q, want %q", key, got, want)
			}
		}
	})
}

func TestBuildErrors(t *testing.T) {
	t.Run("missing go.mod is a runtime error", func(t *testing.T) {
		t.Chdir(t.TempDir())
		code, out, errOut := runApp(t, "dev", "build")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr = %q", code, errOut)
		}
		if out != "" {
			t.Errorf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errOut, "error: 找不到 go.mod") || strings.Contains(errOut, "Usage:") {
			t.Errorf("stderr = %q", errOut)
		}
	})

	t.Run("positional arguments are usage errors", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		code, out, errOut := runApp(t, "dev", "build", "extra")
		if code != 2 {
			t.Fatalf("exit = %d, want 2; stderr = %q", code, errOut)
		}
		if out != "" {
			t.Errorf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errOut, "error: 用法: gsf build") || !strings.Contains(errOut, "Usage:\n  gsf build") {
			t.Errorf("stderr = %q", errOut)
		}
		if strings.Contains(errOut, "Available Commands:") {
			t.Errorf("stderr printed root usage:\n%s", errOut)
		}
	})

	t.Run("invalid versions are usage errors", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		for _, version := range []string{"", "v1 2", "v1\t2", "v1\n2"} {
			code, out, errOut := runApp(t, "dev", "build", "--version", version)
			if code != 2 {
				t.Errorf("version %q exit = %d, want 2; stderr = %q", version, code, errOut)
				continue
			}
			if out != "" {
				t.Errorf("version %q stdout = %q, want empty", version, out)
			}
			if !strings.Contains(errOut, "error: 版本号不能为空或包含空白/换行") || !strings.Contains(errOut, "Usage:\n  gsf build") {
				t.Errorf("version %q stderr = %q", version, errOut)
			}
		}
	})

	t.Run("output path is an existing directory", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		if err := os.MkdirAll(filepath.Join(dir, "out"), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		code, out, errOut := runApp(t, "dev", "build", "--version", "v1", "-o", "out")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr = %q", code, errOut)
		}
		if out != "" {
			t.Errorf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errOut, "error: 输出路径不能是目录") || strings.Contains(errOut, "Usage:") {
			t.Errorf("stderr = %q", errOut)
		}
	})

	t.Run("go build failure stops with runtime error", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		replaceGoBuild(t, func(context.Context, goBuildSpec, io.Writer, io.Writer) error {
			return errors.New("boom")
		})
		code, out, errOut := runApp(t, "dev", "build", "--version", "v1")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr = %q", code, errOut)
		}
		if !strings.Contains(out, fmt.Sprintf("build %s/%s:", runtime.GOOS, runtime.GOARCH)) || strings.Contains(out, "built ") {
			t.Errorf("stdout = %q", out)
		}
		want := fmt.Sprintf("error: 构建 %s/%s 失败: boom", runtime.GOOS, runtime.GOARCH)
		if !strings.Contains(errOut, want) || strings.Contains(errOut, "Usage:") {
			t.Errorf("stderr = %q, want %q", errOut, want)
		}
	})

	t.Run("go.mod without module directive is a runtime error", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("go 1.27.3\n"), 0o644); err != nil {
			t.Fatalf("write go.mod: %v", err)
		}
		t.Chdir(dir)
		code, _, errOut := runApp(t, "dev", "build")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr = %q", code, errOut)
		}
		if !strings.Contains(errOut, "error: go.mod 缺少 module 行") || strings.Contains(errOut, "Usage:") {
			t.Errorf("stderr = %q", errOut)
		}
	})

	t.Run("help lists build flags", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "build", "--help")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		for _, want := range []string{"Usage:", "gsf build", "--package", "-o", "--output", "--version"} {
			if !strings.Contains(out, want) {
				t.Errorf("help missing %q:\n%s", want, out)
			}
		}
	})
}
