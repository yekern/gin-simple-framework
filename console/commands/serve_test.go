package commands

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/web"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newCommandsApp(t *testing.T, cmds ...console.Command) (*console.Application, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	out := &bytes.Buffer{}
	errBuf := &bytes.Buffer{}
	app := console.New("app", "test", discardLogger())
	app.SetIO(&bytes.Buffer{}, out, errBuf)
	if err := app.Register(cmds...); err != nil {
		t.Fatalf("register commands: %v", err)
	}
	return app, out, errBuf
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen free port: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return addr
}

func waitForTCP(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not start listening on %s: %v", addr, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestServe(t *testing.T) {
	t.Run("graceful shutdown waits for in-flight request", func(t *testing.T) {
		addr := freeAddr(t)
		started := make(chan struct{})
		release := make(chan struct{})
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-release
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "ok")
		})
		srv := web.NewServer(handler, web.ServerConfig{
			Addr:            addr,
			ShutdownTimeout: 2 * time.Second,
			Logger:          discardLogger(),
		})
		cmd := HTTPServe(srv)
		if cmd.Name() != "serve" {
			t.Fatalf("command name = %q", cmd.Name())
		}
		app, out, errBuf := newCommandsApp(t, cmd)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan int, 1)
		go func() { done <- app.Run(ctx, []string{"serve"}) }()

		waitForTCP(t, addr)

		client := &http.Client{Timeout: 3 * time.Second}
		respCh := make(chan *http.Response, 1)
		errCh := make(chan error, 1)
		go func() {
			resp, err := client.Get("http://" + addr + "/")
			if err != nil {
				errCh <- err
				return
			}
			respCh <- resp
		}()

		select {
		case <-started:
		case err := <-errCh:
			t.Fatalf("request failed: %v", err)
		case <-time.After(3 * time.Second):
			t.Fatal("handler was not invoked")
		}

		cancel()
		select {
		case code := <-done:
			t.Fatalf("server exited with code %d before in-flight request finished", code)
		case <-time.After(100 * time.Millisecond):
		}

		close(release)
		var resp *http.Response
		select {
		case resp = <-respCh:
		case err := <-errCh:
			t.Fatalf("request failed: %v", err)
		case <-time.After(3 * time.Second):
			t.Fatal("request did not complete during graceful shutdown")
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		if resp.StatusCode != http.StatusOK || string(body) != "ok" {
			t.Fatalf("response = %d %q", resp.StatusCode, body)
		}

		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("server did not shut down")
		}
		if out.Len() != 0 {
			t.Fatalf("stdout = %q", out.String())
		}
		if errBuf.Len() != 0 {
			t.Fatalf("stderr = %q", errBuf.String())
		}
	})

	t.Run("propagates listen error", func(t *testing.T) {
		srv := web.NewServer(http.NotFoundHandler(), web.ServerConfig{
			Addr:   "invalid-address",
			Logger: discardLogger(),
		})
		app, out, errBuf := newCommandsApp(t, HTTPServe(srv))
		code := app.Run(context.Background(), []string{"serve"})
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out.Len() != 0 {
			t.Fatalf("stdout = %q", out.String())
		}
		if !strings.Contains(errBuf.String(), "error:") {
			t.Fatalf("stderr = %q", errBuf.String())
		}
	})

	t.Run("nil server returns error", func(t *testing.T) {
		app, _, errBuf := newCommandsApp(t, HTTPServe(nil))
		if code := app.Run(context.Background(), []string{"serve"}); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if !strings.Contains(errBuf.String(), "serve: nil server") {
			t.Fatalf("stderr = %q", errBuf.String())
		}
	})
}
