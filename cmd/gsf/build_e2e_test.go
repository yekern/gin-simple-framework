package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeBuildModule(t *testing.T, modulePath, version string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+modulePath+"\n\ngo 1.27.3\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	appDir := filepath.Join(dir, "cmd", "app")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatalf("mkdir cmd/app: %v", err)
	}
	mainSrc := fmt.Sprintf(`package main

import (
	"flag"
	"fmt"
)

var version = %q

func main() {
	showVersion := flag.Bool("version", false, "show version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
	}
}
`, version)
	if err := os.WriteFile(filepath.Join(appDir, "main.go"), []byte(mainSrc), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	return dir
}

func runBuiltBinaryVersion(t *testing.T, binary string) string {
	t.Helper()
	out, err := exec.Command(binary, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("run %s --version: %v\n%s", binary, err, out)
	}
	return strings.TrimSpace(string(out))
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestBuildVersion(t *testing.T) {
	t.Run("explicit version injected and direct build keeps default", func(t *testing.T) {
		dir := writeBuildModule(t, "example.com/builddemo", "1.0.0")
		t.Chdir(dir)

		code, out, errOut := runApp(t, "dev", "build", "--version", "v9.9.9")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		artifact := hostBinaryName("builddemo")
		wantOut := fmt.Sprintf("build %s/%s: go build -ldflags \"-X main.version=v9.9.9\" -o build/%s ./cmd/app\nbuilt build/%s\n",
			runtime.GOOS, runtime.GOARCH, artifact, artifact)
		if out != wantOut {
			t.Fatalf("stdout = %q, want %q", out, wantOut)
		}
		binary := filepath.Join(dir, "build", artifact)
		if got := runBuiltBinaryVersion(t, binary); got != "v9.9.9" {
			t.Fatalf("injected version = %q, want v9.9.9", got)
		}

		direct := filepath.Join(t.TempDir(), hostBinaryName("direct"))
		cmd := exec.Command("go", "build", "-o", direct, "./cmd/app")
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("direct go build: %v\n%s", err, output)
		}
		if got := runBuiltBinaryVersion(t, direct); got != "1.0.0" {
			t.Fatalf("default version = %q, want 1.0.0", got)
		}
	})

	t.Run("non git project falls back to dev", func(t *testing.T) {
		dir := writeBuildModule(t, "example.com/builddemo", "1.0.0")
		t.Chdir(dir)
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))

		code, out, errOut := runApp(t, "dev", "build")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if !strings.Contains(out, "main.version=dev") {
			t.Fatalf("stdout missing dev version:\n%s", out)
		}
		binary := filepath.Join(dir, "build", hostBinaryName("builddemo"))
		if got := runBuiltBinaryVersion(t, binary); got != "dev" {
			t.Fatalf("fallback version = %q, want dev", got)
		}
	})

	t.Run("git repository uses git describe", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git not installed")
		}
		dir := writeBuildModule(t, "example.com/builddemo", "1.0.0")
		t.Chdir(dir)
		runGit(t, dir, "init", "-q")
		runGit(t, dir, "config", "user.email", "test@example.com")
		runGit(t, dir, "config", "user.name", "Test")
		runGit(t, dir, "add", ".")
		runGit(t, dir, "commit", "-q", "-m", "init")
		runGit(t, dir, "tag", "v1.2.3")

		code, out, errOut := runApp(t, "dev", "build")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if !strings.Contains(out, "main.version=v1.2.3") {
			t.Fatalf("stdout missing detected version:\n%s", out)
		}
		binary := filepath.Join(dir, "build", hostBinaryName("builddemo"))
		if got := runBuiltBinaryVersion(t, binary); got != "v1.2.3" {
			t.Fatalf("detected version = %q, want v1.2.3", got)
		}
	})
}

func TestBuildTargets(t *testing.T) {
	t.Run("host single target builds executable", func(t *testing.T) {
		dir := writeBuildModule(t, "example.com/builddemo", "1.0.0")
		t.Chdir(dir)

		code, out, errOut := runApp(t, "dev", "build", "--version", "v1")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		artifact := hostBinaryName("builddemo")
		wantOut := fmt.Sprintf("build %s/%s: go build -ldflags \"-X main.version=v1\" -o build/%s ./cmd/app\nbuilt build/%s\n",
			runtime.GOOS, runtime.GOARCH, artifact, artifact)
		if out != wantOut {
			t.Fatalf("stdout = %q, want %q", out, wantOut)
		}
		if got := runBuiltBinaryVersion(t, filepath.Join(dir, "build", artifact)); got != "v1" {
			t.Fatalf("host binary version = %q, want v1", got)
		}
	})

	t.Run("cross compiles linux amd64 and windows amd64", func(t *testing.T) {
		dir := writeBuildModule(t, "example.com/builddemo", "1.0.0")
		t.Chdir(dir)

		code, out, errOut := runApp(t, "dev", "build", "--version", "v1",
			"--target", "linux/amd64", "--target", "windows/amd64")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		wantOut := "build linux/amd64: go build -ldflags \"-X main.version=v1\" -o build/builddemo-linux-amd64 ./cmd/app\n" +
			"built build/builddemo-linux-amd64\n" +
			"build windows/amd64: go build -ldflags \"-X main.version=v1\" -o build/builddemo-windows-amd64.exe ./cmd/app\n" +
			"built build/builddemo-windows-amd64.exe\n"
		if out != wantOut {
			t.Fatalf("stdout = %q, want %q", out, wantOut)
		}

		linuxData, err := os.ReadFile(filepath.Join(dir, "build", "builddemo-linux-amd64"))
		if err != nil {
			t.Fatalf("read linux artifact: %v", err)
		}
		if !bytes.HasPrefix(linuxData, []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatalf("linux artifact missing ELF magic")
		}

		windowsData, err := os.ReadFile(filepath.Join(dir, "build", "builddemo-windows-amd64.exe"))
		if err != nil {
			t.Fatalf("read windows artifact: %v", err)
		}
		if len(windowsData) < 0x40 || string(windowsData[:2]) != "MZ" {
			t.Fatalf("windows artifact missing MZ header")
		}
		peOffset := int(binary.LittleEndian.Uint32(windowsData[0x3c:0x40]))
		if peOffset+4 > len(windowsData) || string(windowsData[peOffset:peOffset+4]) != "PE\x00\x00" {
			t.Fatalf("windows artifact missing PE signature (offset %d)", peOffset)
		}
	})

	t.Run("unknown platform is rejected by go build", func(t *testing.T) {
		dir := writeBuildModule(t, "example.com/builddemo", "1.0.0")
		t.Chdir(dir)

		code, out, errOut := runApp(t, "dev", "build", "--version", "v1", "--target", "bogusos/bogusarch")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr = %q", code, errOut)
		}
		if !strings.Contains(out, "build bogusos/bogusarch:") || strings.Contains(out, "built ") {
			t.Errorf("stdout = %q", out)
		}
		if !strings.Contains(errOut, "error: 构建 bogusos/bogusarch 失败:") || strings.Contains(errOut, "Usage:") {
			t.Errorf("stderr = %q", errOut)
		}
	})
}

func TestBuildE2E(t *testing.T) {
	t.Run("examples app binary reports injected version", func(t *testing.T) {
		repoRoot, err := findProjectRoot(".")
		if err != nil {
			t.Fatalf("find project root: %v", err)
		}
		if _, err := os.Stat(filepath.Join(repoRoot, "examples/app/cmd/app")); err != nil {
			t.Fatalf("examples/app missing: %v", err)
		}
		tmp := t.TempDir()
		outPath := filepath.Join(tmp, hostBinaryName("my-app"))

		code, out, errOut := runApp(t, "dev", "build",
			"--package", "./examples/app/cmd/app",
			"--version", "v9.9.9",
			"-o", outPath,
		)
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q, stdout = %q", code, errOut, out)
		}
		display := filepath.ToSlash(outPath)
		if !strings.Contains(out, "main.version=v9.9.9") || !strings.Contains(out, "built "+display+"\n") {
			t.Fatalf("stdout = %q", out)
		}

		cmd := exec.Command(outPath, "--version")
		cmd.Env = append(os.Environ(),
			"APP_NAME=my-app",
			"DB_DRIVER=sqlite",
			"DB_DATABASE="+filepath.Join(tmp, "database.sqlite"),
			"QUEUE_DRIVER=database",
			"JWT_SECRET=0123456789abcdef0123456789abcdef",
		)
		got, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("run built example --version: %v\n%s", err, got)
		}
		if string(got) != "my-app v9.9.9\n" {
			t.Fatalf("example --version = %q, want %q", got, "my-app v9.9.9\n")
		}
	})

	t.Run("compile failure is a runtime error", func(t *testing.T) {
		dir := writeBuildModule(t, "example.com/broken", "1.0.0")
		if err := os.WriteFile(filepath.Join(dir, "cmd", "app", "main.go"), []byte("package main\n\nfunc main() { undefined() }\n"), 0o644); err != nil {
			t.Fatalf("write broken main.go: %v", err)
		}
		t.Chdir(dir)

		code, out, errOut := runApp(t, "dev", "build", "--version", "v1")
		if code != 1 {
			t.Fatalf("exit = %d, want 1; stderr = %q", code, errOut)
		}
		if !strings.Contains(out, fmt.Sprintf("build %s/%s:", runtime.GOOS, runtime.GOARCH)) {
			t.Errorf("stdout = %q", out)
		}
		want := fmt.Sprintf("error: 构建 %s/%s 失败:", runtime.GOOS, runtime.GOARCH)
		if !strings.Contains(errOut, want) || !strings.Contains(errOut, "undefined") || strings.Contains(errOut, "Usage:") {
			t.Errorf("stderr = %q, want %q with compiler output and no usage", errOut, want)
		}
	})
}
