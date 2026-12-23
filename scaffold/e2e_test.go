package scaffold

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestGeneratedProject(t *testing.T) {
	t.Run("template application matches example app", func(t *testing.T) {
		repoRoot := repoRootDir(t)
		for _, name := range []string{"app.go", "packages.go"} {
			tpl, err := templateFS.ReadFile(templateRoot + "/internal/application/" + name)
			if err != nil {
				t.Fatalf("read embedded template %s: %v", name, err)
			}
			example, err := os.ReadFile(filepath.Join(repoRoot, "examples/app/internal/application", name))
			if err != nil {
				t.Fatalf("read example application %s: %v", name, err)
			}
			if !bytes.Equal(tpl, example) {
				t.Errorf("template internal/application/%s differs from examples/app/internal/application/%s", name, name)
			}
		}
	})

	t.Run("generated project builds and serves ping", func(t *testing.T) {
		repoRoot := repoRootDir(t)
		work := t.TempDir()
		dir := filepath.Join(work, "demo-app")
		res, err := Generate(context.Background(), Options{
			Dir:    dir,
			Module: "example.com/demo",
		})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(res.Files) != 7 {
			t.Fatalf("generated files = %v, want 7 files", res.Files)
		}

		runGo(t, dir, "mod", "edit",
			"-require=github.com/yekern/gin-simple-framework@v0.0.0",
			"-replace=github.com/yekern/gin-simple-framework="+repoRoot,
		)
		runGo(t, dir, "mod", "tidy")

		bin := filepath.Join(work, "bin", "app")
		if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
			t.Fatalf("mkdir bin: %v", err)
		}
		runGo(t, dir, "build", "-o", bin, "./cmd/app")

		// 无 .env、无 DB/Redis 环境变量：只跑核心命令。
		env := projectEnv(nil)
		stdout, stderr, code := runBinary(t, bin, dir, env, "--help")
		if code != 0 {
			t.Fatalf("--help exit = %d, stderr = %q", code, stderr)
		}
		for _, want := range []string{"Usage:", "serve", "route:list", "schedule:run", "schedule:work"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("--help missing %q:\n%s", want, stdout)
			}
		}
		for _, absent := range []string{"db:migrate", "queue:work"} {
			if strings.Contains(stdout, absent) {
				t.Errorf("--help unexpectedly lists %q:\n%s", absent, stdout)
			}
		}

		addr := freeAddr(t)
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatalf("split addr %q: %v", addr, err)
		}
		serveEnv := projectEnv(map[string]string{"HTTP_HOST": host, "HTTP_PORT": port})
		proc := startBinary(t, bin, dir, serveEnv, "serve")
		resp := waitForHTTP(t, "http://"+addr+"/ping", proc)
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatalf("read /ping body: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("/ping status = %d, body = %s", resp.StatusCode, body)
		}
		var envelope struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
			Data struct {
				Message string `json:"message"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatalf("decode /ping response %q: %v", body, err)
		}
		if envelope.Code != 0 || envelope.Data.Message != "pong" {
			t.Fatalf("/ping response = %s, want code 0 and data.message pong", body)
		}

		if exit := proc.signalAndWait(t, syscall.SIGTERM, 10*time.Second); exit != 0 {
			t.Fatalf("serve exit after SIGTERM = %d, stdout=%q stderr=%q",
				exit, proc.stdout.String(), proc.stderr.String())
		}
		if conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
			_ = conn.Close()
			t.Fatal("server port still accepting connections after shutdown")
		}
	})
}

func repoRootDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Dir(filepath.Dir(thisFile))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("locate repo root %s: %v", root, err)
	}
	return root
}

func runGo(t *testing.T, dir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatalf("go %v timed out\n%s", args, out)
	}
	if err != nil {
		t.Fatalf("go %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// projectEnv 去掉宿主上可能存在的框架配置变量，保证生成项目不依赖外部环境。
func projectEnv(extra map[string]string) []string {
	prefixes := []string{
		"APP_", "LOG_", "HTTP_", "CORS_", "SCHEDULE_",
		"DB_", "REDIS_", "CACHE_", "QUEUE_", "FILESYSTEM_", "JWT_",
	}
	hasPrefix := func(key string) bool {
		for _, prefix := range prefixes {
			if strings.HasPrefix(key, prefix) {
				return true
			}
		}
		return false
	}
	env := make([]string, 0, len(os.Environ())+len(extra))
	for _, item := range os.Environ() {
		key, _, ok := strings.Cut(item, "=")
		if ok && hasPrefix(key) {
			continue
		}
		env = append(env, item)
	}
	for key, value := range extra {
		env = append(env, key+"="+value)
	}
	sort.Strings(env)
	return env
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen free port: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close probe listener: %v", err)
	}
	return addr
}

func runBinary(t *testing.T, bin, dir string, env []string, args ...string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		t.Fatalf("command %v timed out; stdout=%q stderr=%q", args, stdout.String(), stderr.String())
	}
	if err == nil {
		return stdout.String(), stderr.String(), 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.String(), stderr.String(), exitErr.ExitCode()
	}
	t.Fatalf("run %v: %v", args, err)
	return "", "", -1
}

type runningBinary struct {
	cmd     *exec.Cmd
	stdout  bytes.Buffer
	stderr  bytes.Buffer
	done    chan struct{}
	waitErr error
}

func startBinary(t *testing.T, bin, dir string, env []string, args ...string) *runningBinary {
	t.Helper()
	p := &runningBinary{done: make(chan struct{})}
	p.cmd = exec.Command(bin, args...)
	p.cmd.Dir = dir
	p.cmd.Env = env
	p.cmd.Stdout = &p.stdout
	p.cmd.Stderr = &p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start %v: %v", args, err)
	}
	go func() {
		p.waitErr = p.cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		select {
		case <-p.done:
			return
		default:
		}
		_ = p.cmd.Process.Kill()
		<-p.done
	})
	return p
}

func (p *runningBinary) signalAndWait(t *testing.T, sig os.Signal, timeout time.Duration) int {
	t.Helper()
	if err := p.cmd.Process.Signal(sig); err != nil {
		select {
		case <-p.done:
			t.Fatalf("process exited before signal: %v; stdout=%q stderr=%q", p.waitErr, p.stdout.String(), p.stderr.String())
		default:
			_ = p.cmd.Process.Kill()
			<-p.done
			t.Fatalf("signal %v: %v; stdout=%q stderr=%q", sig, err, p.stdout.String(), p.stderr.String())
		}
	}
	select {
	case <-p.done:
		if p.waitErr == nil {
			return 0
		}
		var exitErr *exec.ExitError
		if errors.As(p.waitErr, &exitErr) {
			return exitErr.ExitCode()
		}
		t.Fatalf("wait after signal: %v; stdout=%q stderr=%q", p.waitErr, p.stdout.String(), p.stderr.String())
	case <-time.After(timeout):
		_ = p.cmd.Process.Kill()
		<-p.done
		t.Fatalf("process did not exit within %s after %v; stdout=%q stderr=%q", timeout, sig, p.stdout.String(), p.stderr.String())
	}
	return -1
}

func waitForHTTP(t *testing.T, url string, proc *runningBinary) *http.Response {
	t.Helper()
	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(10 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			return resp
		}
		lastErr = err
		select {
		case <-proc.done:
			t.Fatalf("process exited before serving %s: %v; stdout=%q stderr=%q", url, proc.waitErr, proc.stdout.String(), proc.stderr.String())
		default:
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("GET %s not ready: %v; stdout=%q stderr=%q", url, lastErr, proc.stdout.String(), proc.stderr.String())
	return nil
}
