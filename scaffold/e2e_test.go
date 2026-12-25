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

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type apiResponse struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func TestGeneratedProject(t *testing.T) {
	t.Run("full project builds migrates seeds and authenticates", func(t *testing.T) {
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
		if len(res.Files) != 21 {
			t.Fatalf("generated files = %v, want 21 files", res.Files)
		}
		if _, err := os.Stat(filepath.Join(dir, "internal", "application")); !os.IsNotExist(err) {
			t.Fatalf("full project must not contain internal/application: %v", err)
		}
		mainGo := readFile(t, filepath.Join(dir, "cmd", "app", "main.go"))
		if !strings.Contains(mainGo, `"github.com/yekern/gin-simple-framework/app"`) || !strings.Contains(mainGo, "app.Run(") {
			t.Fatalf("full project main.go must use framework app.Run:\n%s", mainGo)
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

		envBytes, err := os.ReadFile(filepath.Join(dir, ".env.example"))
		if err != nil {
			t.Fatalf("read .env.example: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".env"), envBytes, 0o600); err != nil {
			t.Fatalf("write .env: %v", err)
		}
		env := projectEnv(nil)

		stdout, stderr, code := runBinary(t, bin, dir, env, "--help")
		if code != 0 {
			t.Fatalf("--help exit = %d, stderr = %q", code, stderr)
		}
		for _, want := range []string{
			"Usage:", "serve", "route:list", "schedule:run", "schedule:work",
			"db:migrate", "db:migrate:rollback", "db:migrate:status", "db:seed",
			"queue:work", "user:count",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("--help missing %q:\n%s", want, stdout)
			}
		}

		stdout, stderr, code = runBinary(t, bin, dir, env, "db:migrate")
		if code != 0 || !strings.Contains(stdout, "migrate: ok") {
			t.Fatalf("db:migrate code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		stdout, stderr, code = runBinary(t, bin, dir, env, "db:migrate:status")
		if code != 0 {
			t.Fatalf("db:migrate:status code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		for _, want := range []string{
			"20261222_create_users", "20261222_create_refresh_tokens", "20261222_create_queue_jobs", "20261223_create_cache_entries", "applied",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("db:migrate:status missing %q:\n%s", want, stdout)
			}
		}
		if strings.Contains(stdout, "pending") {
			t.Fatalf("db:migrate:status unexpectedly pending:\n%s", stdout)
		}
		stdout, stderr, code = runBinary(t, bin, dir, env, "db:seed")
		if code != 0 || !strings.Contains(stdout, "seed: ok (1)") {
			t.Fatalf("db:seed code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		stdout, stderr, code = runBinary(t, bin, dir, env, "user:count")
		if code != 0 || !strings.Contains(stdout, "users: 11") {
			t.Fatalf("user:count after first seed code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		stdout, stderr, code = runBinary(t, bin, dir, env, "db:seed")
		if code != 0 || !strings.Contains(stdout, "seed: ok (1)") {
			t.Fatalf("second db:seed code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		stdout, stderr, code = runBinary(t, bin, dir, env, "user:count")
		if code != 0 || !strings.Contains(stdout, "users: 11") {
			t.Fatalf("user:count after second seed code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}

		addr := freeAddr(t)
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatalf("split addr %q: %v", addr, err)
		}
		serveEnv := projectEnv(map[string]string{"HTTP_HOST": host, "HTTP_PORT": port})
		proc := startBinary(t, bin, dir, serveEnv, "serve")
		resp := waitForHTTP(t, "http://"+addr+"/api/v1/me", proc)
		_ = resp.Body.Close()

		loginBody := `{"email":"demo@example.com","password":"secret123"}`
		loginResp, err := http.Post("http://"+addr+"/api/v1/auth/login", "application/json", strings.NewReader(loginBody))
		if err != nil {
			t.Fatalf("login request: %v", err)
		}
		loginRaw, err := io.ReadAll(loginResp.Body)
		_ = loginResp.Body.Close()
		if err != nil {
			t.Fatalf("read login response: %v", err)
		}
		if loginResp.StatusCode != http.StatusOK {
			t.Fatalf("login status = %d, body = %s", loginResp.StatusCode, loginRaw)
		}
		var loginEnv apiResponse
		if err := json.Unmarshal(loginRaw, &loginEnv); err != nil {
			t.Fatalf("decode login response %q: %v", loginRaw, err)
		}
		if loginEnv.Code != 0 {
			t.Fatalf("login code = %d, msg = %q", loginEnv.Code, loginEnv.Msg)
		}
		var pair struct {
			AccessToken  string `json:"access_token"`
			RefreshToken string `json:"refresh_token"`
		}
		if err := json.Unmarshal(loginEnv.Data, &pair); err != nil {
			t.Fatalf("decode token pair: %v", err)
		}
		if pair.AccessToken == "" || pair.RefreshToken == "" {
			t.Fatalf("token pair = %+v", pair)
		}

		meReq, err := http.NewRequest(http.MethodGet, "http://"+addr+"/api/v1/me", nil)
		if err != nil {
			t.Fatalf("build /me request: %v", err)
		}
		meReq.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		meResp, err := http.DefaultClient.Do(meReq)
		if err != nil {
			t.Fatalf("/me request: %v", err)
		}
		meRaw, err := io.ReadAll(meResp.Body)
		_ = meResp.Body.Close()
		if err != nil {
			t.Fatalf("read /me response: %v", err)
		}
		var meEnv apiResponse
		if err := json.Unmarshal(meRaw, &meEnv); err != nil {
			t.Fatalf("decode /me response %q: %v", meRaw, err)
		}
		if meEnv.Code != 0 {
			t.Fatalf("/me code = %d, msg = %q", meEnv.Code, meEnv.Msg)
		}
		var me struct {
			Name  string `json:"name"`
			Email string `json:"email"`
		}
		if err := json.Unmarshal(meEnv.Data, &me); err != nil {
			t.Fatalf("decode /me data: %v", err)
		}
		if me.Name != "Demo" || me.Email != "demo@example.com" {
			t.Fatalf("/me payload = %+v", me)
		}

		if exit := proc.signalAndWait(t, syscall.SIGTERM, 10*time.Second); exit != 0 {
			t.Fatalf("serve exit after SIGTERM = %d, stdout=%q stderr=%q",
				exit, proc.stdout.String(), proc.stderr.String())
		}

		db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "storage", "database.sqlite")),
			&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatalf("open generated sqlite database: %v", err)
		}
		var rows []struct {
			Guard     string `gorm:"column:guard"`
			TokenHash string `gorm:"column:token_hash"`
		}
		if err := db.Table("refresh_tokens").Find(&rows).Error; err != nil {
			t.Fatalf("query refresh_tokens: %v", err)
		}
		if len(rows) != 1 || rows[0].Guard != "user" || rows[0].TokenHash == "" || rows[0].TokenHash == pair.RefreshToken {
			t.Fatalf("refresh_tokens rows = %+v, want one hashed user refresh token", rows)
		}
	})

	t.Run("mini project builds and serves ping", func(t *testing.T) {
		repoRoot := repoRootDir(t)
		work := t.TempDir()
		dir := filepath.Join(work, "demo-app")
		res, err := Generate(context.Background(), Options{
			Dir:    dir,
			Module: "example.com/demo",
			Mini:   true,
		})
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if len(res.Files) != 5 {
			t.Fatalf("generated files = %v, want 5 files", res.Files)
		}
		if _, err := os.Stat(filepath.Join(dir, "internal", "application")); !os.IsNotExist(err) {
			t.Fatalf("mini project must not contain internal/application: %v", err)
		}
		mainGo := readFile(t, filepath.Join(dir, "cmd", "app", "main.go"))
		if !strings.Contains(mainGo, `"github.com/yekern/gin-simple-framework/app"`) || !strings.Contains(mainGo, "app.Run(") {
			t.Fatalf("mini project main.go must use framework app.Run:\n%s", mainGo)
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
