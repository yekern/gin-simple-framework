package main

import (
	"bytes"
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

func expectedBuildOutput(root, name string, target buildTarget, multi bool) string {
	if multi || target != hostBuildTarget() {
		name += "-" + target.OS + "-" + target.Arch
	}
	if target.OS == "windows" {
		name += ".exe"
	}
	return filepath.Join(root, "build", name)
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

	t.Run("runs from subdirectory using project root", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		sub := filepath.Join(dir, "cmd", "app", "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatalf("mkdir sub: %v", err)
		}
		t.Chdir(sub)
		var got goBuildSpec
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			got = spec
			return nil
		})

		code, out, errOut := runApp(t, "dev", "build", "--version", "v1")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if got.Root != dir {
			t.Errorf("root = %q, want %q", got.Root, dir)
		}
		if want := filepath.Join(dir, "build", hostBinaryName("demo")); got.Output != want {
			t.Errorf("output = %q, want %q", got.Output, want)
		}
		if !strings.Contains(out, "built build/"+hostBinaryName("demo")) {
			t.Errorf("stdout = %q", out)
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

	t.Run("binary name rejects invalid filename characters and falls back", func(t *testing.T) {
		for _, modulePath := range []string{"example.com/a:b", "example.com/CON", "example.com/name.", "example.com/a*b"} {
			dir := filepath.Join(t.TempDir(), "fallback-name")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+modulePath+"\n\ngo 1.27.3\n"), 0o644); err != nil {
				t.Fatalf("write go.mod: %v", err)
			}
			got, err := projectBinaryName(dir)
			if err != nil {
				t.Fatalf("projectBinaryName(%q): %v", modulePath, err)
			}
			if got != "fallback-name" {
				t.Errorf("binary name for %q = %q, want fallback-name", modulePath, got)
			}
		}
		if got := moduleBinaryName("gopkg.in/yaml.v3"); got != "yaml.v3" {
			t.Errorf("moduleBinaryName(yaml.v3) = %q, want yaml.v3", got)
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

	t.Run("cancelled context is passed to go build and exits 1", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		replaceGoBuild(t, func(ctx context.Context, _ goBuildSpec, _, _ io.Writer) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			t.Fatal("goBuild received a live context")
			return nil
		})
		root := newRootCommand("dev")
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)

		code := execute(ctx, root, []string{"build", "--version", "v1"})
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stdout = %q stderr = %q", code, out.String(), errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "error: 构建 ") || !strings.Contains(errBuf.String(), "context canceled") || strings.Contains(errBuf.String(), "Usage:") {
			t.Errorf("stderr = %q", errBuf.String())
		}
	})
}

func TestBuildTargetPlanning(t *testing.T) {
	t.Run("os flag uses host arch and platform suffix", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		var got goBuildSpec
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			got = spec
			return nil
		})

		code, out, errOut := runApp(t, "dev", "build", "--os", "linux", "--version", "v1")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		target := buildTarget{OS: "linux", Arch: runtime.GOARCH}
		if got.Target != target {
			t.Errorf("target = %s, want %s", got.Target, target)
		}
		wantPath := expectedBuildOutput(dir, "demo", target, false)
		if got.Output != wantPath {
			t.Errorf("output = %q, want %q", got.Output, wantPath)
		}
		display := filepath.ToSlash(filepath.Join("build", filepath.Base(wantPath)))
		wantOut := fmt.Sprintf("build %s: go build -ldflags \"-X main.version=v1\" -o %s ./cmd/app\nbuilt %s\n", target, display, display)
		if out != wantOut {
			t.Fatalf("stdout = %q, want %q", out, wantOut)
		}
	})

	t.Run("arch flag uses host os", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		var got goBuildSpec
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			got = spec
			return nil
		})

		code, _, errOut := runApp(t, "dev", "build", "--arch", "amd64", "--version", "v1")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		target := buildTarget{OS: runtime.GOOS, Arch: "amd64"}
		if got.Target != target {
			t.Errorf("target = %s, want %s", got.Target, target)
		}
		if want := expectedBuildOutput(dir, "demo", target, false); got.Output != want {
			t.Errorf("output = %q, want %q", got.Output, want)
		}
	})

	t.Run("single target equal to host has no platform suffix", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		var got goBuildSpec
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			got = spec
			return nil
		})

		code, _, errOut := runApp(t, "dev", "build", "--target", hostBuildTarget().String(), "--version", "v1")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if got.Target != hostBuildTarget() {
			t.Errorf("target = %s, want %s", got.Target, hostBuildTarget())
		}
		if want := filepath.Join(dir, "build", hostBinaryName("demo")); got.Output != want {
			t.Errorf("output = %q, want %q", got.Output, want)
		}
	})

	t.Run("repeatable targets build in order with platform suffixes", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		var specs []goBuildSpec
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			specs = append(specs, spec)
			return nil
		})

		code, out, errOut := runApp(t, "dev", "build", "--version", "v1", "--target", "linux/amd64", "--target", "windows/amd64")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if len(specs) != 2 {
			t.Fatalf("goBuild calls = %d, want 2", len(specs))
		}
		wantTargets := []buildTarget{{OS: "linux", Arch: "amd64"}, {OS: "windows", Arch: "amd64"}}
		for i, want := range wantTargets {
			if specs[i].Target != want {
				t.Errorf("spec[%d].Target = %s, want %s", i, specs[i].Target, want)
			}
			if wantPath := expectedBuildOutput(dir, "demo", want, true); specs[i].Output != wantPath {
				t.Errorf("spec[%d].Output = %q, want %q", i, specs[i].Output, wantPath)
			}
		}
		wantOut := "build linux/amd64: go build -ldflags \"-X main.version=v1\" -o build/demo-linux-amd64 ./cmd/app\n" +
			"built build/demo-linux-amd64\n" +
			"build windows/amd64: go build -ldflags \"-X main.version=v1\" -o build/demo-windows-amd64.exe ./cmd/app\n" +
			"built build/demo-windows-amd64.exe\n"
		if out != wantOut {
			t.Fatalf("stdout = %q, want %q", out, wantOut)
		}
	})

	t.Run("host target is also suffixed in multi-target build", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		host := hostBuildTarget()
		other := buildTarget{OS: "linux", Arch: "amd64"}
		if other == host {
			other = buildTarget{OS: "windows", Arch: "amd64"}
		}
		var specs []goBuildSpec
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			specs = append(specs, spec)
			return nil
		})

		code, _, errOut := runApp(t, "dev", "build", "--version", "v1", "--target", host.String(), "--target", other.String())
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if len(specs) != 2 || specs[0].Target != host || specs[1].Target != other {
			t.Fatalf("specs = %+v", specs)
		}
		for i, target := range []buildTarget{host, other} {
			want := expectedBuildOutput(dir, "demo", target, true)
			if specs[i].Output != want {
				t.Errorf("spec[%d].Output = %q, want %q", i, specs[i].Output, want)
			}
		}
	})

	t.Run("failure stops subsequent targets", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/acme/demo")
		t.Chdir(dir)
		calls := 0
		replaceGoBuild(t, func(_ context.Context, spec goBuildSpec, _, _ io.Writer) error {
			calls++
			if calls == 2 {
				return errors.New("boom")
			}
			return nil
		})

		code, out, errOut := runApp(t, "dev", "build", "--version", "v1",
			"--target", "linux/amd64", "--target", "windows/amd64", "--target", "linux/arm64")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr = %q", code, errOut)
		}
		if calls != 2 {
			t.Errorf("goBuild calls = %d, want 2", calls)
		}
		if strings.Contains(out, "linux/arm64") {
			t.Errorf("stdout contains target after failure:\n%s", out)
		}
		if !strings.Contains(out, "built build/demo-linux-amd64") || !strings.Contains(out, "build windows/amd64:") {
			t.Errorf("stdout = %q", out)
		}
		if !strings.Contains(errOut, "error: 构建 windows/amd64 失败: boom") || strings.Contains(errOut, "Usage:") {
			t.Errorf("stderr = %q", errOut)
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

	t.Run("missing go executable is a runtime error", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		t.Setenv("PATH", t.TempDir())
		code, out, errOut := runApp(t, "dev", "build", "--version", "v1")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr = %q", code, errOut)
		}
		if !strings.Contains(out, fmt.Sprintf("build %s/%s:", runtime.GOOS, runtime.GOARCH)) || strings.Contains(out, "built ") {
			t.Errorf("stdout = %q", out)
		}
		if !strings.Contains(errOut, "error: 构建 ") || strings.Contains(errOut, "Usage:") {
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

	t.Run("explicit empty output is a usage error", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		code, out, errOut := runApp(t, "dev", "build", "--version", "v1", "-o", "")
		if code != 2 {
			t.Fatalf("exit = %d, want 2; stderr = %q", code, errOut)
		}
		if out != "" {
			t.Errorf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errOut, "error: 输出路径不能为空") || !strings.Contains(errOut, "Usage:\n  gsf build") {
			t.Errorf("stderr = %q", errOut)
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

	t.Run("os or arch conflicts with target", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		for _, args := range [][]string{
			{"--os", "linux", "--target", "linux/amd64"},
			{"--arch", "amd64", "--target", "linux/amd64"},
			{"--os", "linux", "--arch", "amd64", "--target", "linux/amd64"},
		} {
			code, out, errOut := runApp(t, "dev", append([]string{"build"}, args...)...)
			if code != 2 {
				t.Errorf("%v exit = %d, want 2; stderr = %q", args, code, errOut)
				continue
			}
			if out != "" {
				t.Errorf("%v stdout = %q, want empty", args, out)
			}
			if !strings.Contains(errOut, "error: --os/--arch 与 --target 不能同时使用") || !strings.Contains(errOut, "Usage:\n  gsf build") {
				t.Errorf("%v stderr = %q", args, errOut)
			}
		}
	})

	t.Run("explicit empty os or arch is a usage error", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		for _, tc := range []struct {
			flag string
			want string
		}{
			{flag: "--os", want: "--os 不能为空"},
			{flag: "--arch", want: "--arch 不能为空"},
		} {
			code, out, errOut := runApp(t, "dev", "build", tc.flag, "")
			if code != 2 {
				t.Errorf("%s empty exit = %d, want 2; stderr = %q", tc.flag, code, errOut)
				continue
			}
			if out != "" {
				t.Errorf("%s empty stdout = %q, want empty", tc.flag, out)
			}
			if !strings.Contains(errOut, "error: "+tc.want) || !strings.Contains(errOut, "Usage:\n  gsf build") {
				t.Errorf("%s empty stderr = %q", tc.flag, errOut)
			}
		}
	})

	t.Run("invalid target formats are usage errors", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		for _, raw := range []string{"", "linux", "/amd64", "linux/", "a/b/c"} {
			code, out, errOut := runApp(t, "dev", "build", "--target", raw)
			if code != 2 {
				t.Errorf("target %q exit = %d, want 2; stderr = %q", raw, code, errOut)
				continue
			}
			if out != "" {
				t.Errorf("target %q stdout = %q, want empty", raw, out)
			}
			want := fmt.Sprintf("error: 无效的目标平台 %q（应为 os/arch）", raw)
			if !strings.Contains(errOut, want) || !strings.Contains(errOut, "Usage:\n  gsf build") {
				t.Errorf("target %q stderr = %q, want %q", raw, errOut, want)
			}
		}
	})

	t.Run("duplicate targets are usage errors", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		code, out, errOut := runApp(t, "dev", "build", "--target", "linux/amd64", "--target", "linux/amd64")
		if code != 2 {
			t.Fatalf("exit = %d, want 2; stderr = %q", code, errOut)
		}
		if out != "" {
			t.Errorf("stdout = %q, want empty", out)
		}
		if !strings.Contains(errOut, "error: 重复的目标平台: linux/amd64") || !strings.Contains(errOut, "Usage:\n  gsf build") {
			t.Errorf("stderr = %q", errOut)
		}
	})

	t.Run("multi target build rejects -o", func(t *testing.T) {
		dir := newBuildModule(t, "example.com/demo")
		t.Chdir(dir)
		for _, outputArgs := range [][]string{{"-o", "out"}, {"--output", ""}} {
			args := append([]string{"build", "--target", "linux/amd64", "--target", "windows/amd64"}, outputArgs...)
			code, out, errOut := runApp(t, "dev", args...)
			if code != 2 {
				t.Errorf("%v exit = %d, want 2; stderr = %q", outputArgs, code, errOut)
				continue
			}
			if out != "" {
				t.Errorf("%v stdout = %q, want empty", outputArgs, out)
			}
			if !strings.Contains(errOut, "error: 多目标构建不能使用 -o") || !strings.Contains(errOut, "Usage:\n  gsf build") {
				t.Errorf("%v stderr = %q", outputArgs, errOut)
			}
		}
	})

	t.Run("help lists build flags", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "build", "--help")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		for _, want := range []string{"Usage:", "gsf build", "--package", "--os", "--arch", "--target", "-o", "--output", "--version"} {
			if !strings.Contains(out, want) {
				t.Errorf("help missing %q:\n%s", want, out)
			}
		}
	})
}
