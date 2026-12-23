package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/yekern/gin-simple-framework/examples/app/jobs"
	"github.com/yekern/gin-simple-framework/queue"
	"github.com/yekern/gin-simple-framework/redis"
)

func buildAppBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "app")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/app")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build ./cmd/app: %v\n%s", err, output)
	}
	return bin
}

func binaryEnv(values map[string]string) []string {
	prefixes := []string{
		"APP_", "LOG_", "HTTP_", "CORS_", "SCHEDULE_",
		"DB_", "REDIS_", "CACHE_", "QUEUE_", "FILESYSTEM_", "JWT_",
	}
	matches := func(key string) bool {
		for _, prefix := range prefixes {
			if strings.HasPrefix(key, prefix) {
				return true
			}
		}
		return false
	}
	env := make([]string, 0, len(os.Environ())+len(values))
	for _, item := range os.Environ() {
		key, _, ok := strings.Cut(item, "=")
		if ok && matches(key) {
			continue
		}
		env = append(env, item)
	}
	for key, value := range values {
		env = append(env, key+"="+value)
	}
	sort.Strings(env)
	return env
}

func baseBinaryValues(t *testing.T, mr *miniredis.Miniredis, tmp string) map[string]string {
	t.Helper()
	host, port := miniRedisHostPort(t, mr)
	return map[string]string{
		"APP_NAME":        "my-app",
		"APP_ENV":         "local",
		"APP_DEBUG":       "false",
		"DB_DRIVER":       "sqlite",
		"DB_DATABASE":     filepath.Join(tmp, "database.sqlite"),
		"REDIS_HOST":      host,
		"REDIS_PORT":      strconv.Itoa(port),
		"CACHE_DRIVER":    "memory",
		"QUEUE_DRIVER":    "redis",
		"FILESYSTEM_ROOT": filepath.Join(tmp, "storage"),
		"JWT_SECRET":      testJWTSecret,
		"LOG_CONSOLE":     "false",
		"LOG_FILE":        filepath.Join(tmp, "app.log"),
		"LOG_MODE":        "single",
	}
}

func cloneValues(values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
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
	t.Cleanup(p.cleanup)
	return p
}

func (p *runningBinary) cleanup() {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	select {
	case <-p.done:
		return
	default:
	}
	_ = p.cmd.Process.Kill()
	<-p.done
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

func waitForDir(t *testing.T, path string, proc *runningBinary) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return
		}
		select {
		case <-proc.done:
			t.Fatalf("process exited before creating %s: %v; stdout=%q stderr=%q", path, proc.waitErr, proc.stdout.String(), proc.stderr.String())
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("process did not create %s within timeout", path)
}

func waitForHTTP(t *testing.T, url string) *http.Response {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			return resp
		}
		lastErr = err
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("GET %s did not become ready: %v", url, lastErr)
	return nil
}

func decodeEnvelope(t *testing.T, resp *http.Response) apiEnvelope {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}
	var env apiEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode response %q: %v", body, err)
	}
	return env
}

func openTestQueue(t *testing.T, values map[string]string) *queue.Queue {
	t.Helper()
	env := newTestEnv(t, values)
	discard := slog.New(slog.DiscardHandler)
	mgr, err := redis.Open(context.Background(), redis.ConfigFromEnv(env), discard)
	if err != nil {
		t.Fatalf("redis.Open: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	q, err := queue.Open(queue.ConfigFromEnv(env), queue.Dependencies{
		Env:    env,
		Redis:  mgr,
		Logger: discard,
	}, jobs.All()...)
	if err != nil {
		t.Fatalf("queue.Open: %v", err)
	}
	return q
}

func TestSingleBinaryRoles(t *testing.T) {
	bin := buildAppBinary(t)
	mr := miniredis.RunT(t)
	tmp := t.TempDir()
	values := baseBinaryValues(t, mr, tmp)
	env := binaryEnv(values)

	stdout, stderr, code := runBinary(t, bin, tmp, env, "route:list")
	if code != 0 {
		t.Fatalf("route:list exit = %d stderr = %q", code, stderr)
	}
	for _, want := range []string{"METHOD", "PATH", "NAME", "MIDDLEWARE", "/api/v1/users", "/api/v1/auth/login", "/api/v1/me"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("route:list missing %q:\n%s", want, stdout)
		}
	}

	if stdout, stderr, code = runBinary(t, bin, tmp, env, "db:migrate"); code != 0 || !strings.Contains(stdout, "migrate: ok") {
		t.Fatalf("db:migrate code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stdout, stderr, code = runBinary(t, bin, tmp, env, "db:seed"); code != 0 || !strings.Contains(stdout, "seed: ok (1)") {
		t.Fatalf("db:seed code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stdout, stderr, code = runBinary(t, bin, tmp, env, "db:migrate:status"); code != 0 ||
		!strings.Contains(stdout, "20261222_create_users") || !strings.Contains(stdout, "applied") {
		t.Fatalf("db:migrate:status code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if stdout, stderr, code = runBinary(t, bin, tmp, env, "user:count"); code != 0 || !strings.Contains(stdout, "users: 11") {
		t.Fatalf("user:count code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	q := openTestQueue(t, values)
	if _, err := q.Dispatch(context.Background(), jobs.SendWelcomeEmail{UserID: 7, Email: "welcome@example.com"}); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	stdout, stderr, code = runBinary(t, bin, tmp, env, "queue:work", "--once")
	if code != 0 {
		t.Fatalf("queue:work --once exit = %d stderr = %q", code, stderr)
	}
	for _, want := range []string{"processed=true", "job=send_welcome_email", "queue=default", "outcome=succeeded", "err=-"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("queue:work --once missing %q:\n%s", want, stdout)
		}
	}
	logData, err := os.ReadFile(values["LOG_FILE"])
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(logData), "发送欢迎邮件") {
		t.Fatalf("log file does not contain job handler output:\n%s", logData)
	}
}

func TestDefaultCommands(t *testing.T) {
	bin := buildAppBinary(t)
	mr := miniredis.RunT(t)
	tmp := t.TempDir()
	values := baseBinaryValues(t, mr, tmp)
	env := binaryEnv(values)

	stdout, stderr, code := runBinary(t, bin, tmp, env, "--help")
	if code != 0 {
		t.Fatalf("--help exit = %d stderr = %q", code, stderr)
	}
	for _, want := range []string{
		"serve", "route:list", "schedule:run", "schedule:work",
		"db:migrate", "db:migrate:rollback", "db:migrate:status", "db:seed",
		"queue:work", "user:count",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("--help missing %q:\n%s", want, stdout)
		}
	}

	stdout, stderr, code = runBinary(t, bin, tmp, env, "list")
	if code != 0 || !strings.Contains(stdout, "Commands:") {
		t.Fatalf("list code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	stdout, stderr, code = runBinary(t, bin, tmp, env, "help", "db:seed")
	if code != 0 || !strings.Contains(stdout, "db:seed") || !strings.Contains(stdout, "执行数据填充") {
		t.Fatalf("help db:seed code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	stdout, stderr, code = runBinary(t, bin, tmp, env, "--version")
	if code != 0 || strings.TrimSpace(stdout) != "my-app 1.0.0" {
		t.Fatalf("--version code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	stdout, stderr, code = runBinary(t, bin, tmp, env, "does:not:exist")
	if code != 2 || !strings.Contains(stderr, "unknown command") {
		t.Fatalf("unknown command code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	defaultValues := cloneValues(values)
	addr := freeAddr(t)
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split addr %q: %v", addr, err)
	}
	defaultValues["HTTP_HOST"] = host
	defaultValues["HTTP_PORT"] = port
	defaultCmd := startBinary(t, bin, tmp, binaryEnv(defaultValues))
	resp := waitForHTTP(t, "http://"+addr+"/api/v1/me")
	envelope := decodeEnvelope(t, resp)
	if envelope.Code != 40100 {
		t.Fatalf("default serve /me code = %d msg = %q", envelope.Code, envelope.Msg)
	}
	if exit := defaultCmd.signalAndWait(t, os.Interrupt, 10*time.Second); exit != 0 {
		t.Fatalf("default serve exit = %d stdout=%q stderr=%q", exit, defaultCmd.stdout.String(), defaultCmd.stderr.String())
	}
}

func TestScheduleCommands(t *testing.T) {
	bin := buildAppBinary(t)
	mr := miniredis.RunT(t)
	tmp := t.TempDir()
	values := baseBinaryValues(t, mr, tmp)
	values["LOG_CONSOLE"] = "true"
	values["LOG_FILE"] = ""
	env := binaryEnv(values)

	stdout, stderr, code := runBinary(t, bin, tmp, env, "schedule:run")
	if code != 0 {
		t.Fatalf("schedule:run exit = %d stderr = %q", code, stderr)
	}
	if combined := stdout + stderr; !strings.Contains(combined, "心跳") {
		t.Fatalf("schedule:run output missing heartbeat log:\nstdout=%s\nstderr=%s", stdout, stderr)
	}

	workMR := miniredis.RunT(t)
	workHost, workPort := miniRedisHostPort(t, workMR)
	workTmp := t.TempDir()
	workValues := cloneValues(values)
	workValues["REDIS_HOST"] = workHost
	workValues["REDIS_PORT"] = strconv.Itoa(workPort)
	workValues["DB_DATABASE"] = filepath.Join(workTmp, "database.sqlite")
	workValues["FILESYSTEM_ROOT"] = filepath.Join(workTmp, "storage")
	workCmd := startBinary(t, bin, tmp, binaryEnv(workValues), "schedule:work")
	waitForDir(t, workValues["FILESYSTEM_ROOT"], workCmd)
	exit := workCmd.signalAndWait(t, syscall.SIGTERM, 5*time.Second)
	if exit != 0 {
		t.Fatalf("schedule:work exit = %d stdout=%q stderr=%q", exit, workCmd.stdout.String(), workCmd.stderr.String())
	}
	if combined := workCmd.stdout.String() + workCmd.stderr.String(); strings.Contains(combined, "关闭资源失败") {
		t.Fatalf("schedule:work logged close failure:\n%s", combined)
	}
}

func TestShutdown(t *testing.T) {
	bin := buildAppBinary(t)
	mr := miniredis.RunT(t)
	tmp := t.TempDir()
	values := baseBinaryValues(t, mr, tmp)
	logFile := values["LOG_FILE"]
	addr := freeAddr(t)
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split addr %q: %v", addr, err)
	}
	values["HTTP_HOST"] = host
	values["HTTP_PORT"] = port
	env := binaryEnv(values)

	if stdout, stderr, code := runBinary(t, bin, tmp, env, "db:migrate"); code != 0 {
		t.Fatalf("db:migrate code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	serveCmd := startBinary(t, bin, tmp, env, "serve")
	resp := waitForHTTP(t, "http://"+addr+"/api/v1/me")
	envelope := decodeEnvelope(t, resp)
	if envelope.Code != 40100 {
		t.Fatalf("serve /me code = %d msg = %q", envelope.Code, envelope.Msg)
	}
	exit := serveCmd.signalAndWait(t, syscall.SIGTERM, 10*time.Second)
	if exit != 0 {
		t.Fatalf("serve exit = %d stdout=%q stderr=%q", exit, serveCmd.stdout.String(), serveCmd.stderr.String())
	}

	if conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		_ = conn.Close()
		t.Fatal("server port is still accepting connections after shutdown")
	}

	logData, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	logText := string(logData)
	if !strings.Contains(logText, "http server stopped") {
		t.Fatalf("log file missing shutdown record:\n%s", logText)
	}
	if strings.Contains(logText, "关闭资源失败") {
		t.Fatalf("log file reports close failure:\n%s", logText)
	}
	if info, err := os.Stat(values["DB_DATABASE"]); err != nil || info.Size() == 0 {
		t.Fatalf("sqlite database not present after shutdown: info=%v err=%v", info, err)
	}
}
