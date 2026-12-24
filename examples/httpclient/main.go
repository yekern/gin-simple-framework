// httpclient 包用法示例：JSON 便捷方法、自定义请求头/query、幂等重试与非 2xx 错误处理。
// 示例启动一个本地 127.0.0.1 模拟服务作为被调用方，不访问外部网络，不需要 .env。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/yekern/gin-simple-framework/httpclient"
	"github.com/yekern/gin-simple-framework/logging"
)

type user struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

func main() {
	ctx := context.Background()
	logger := logging.From(ctx).With("component", "httpclient-demo")

	// 启动本地模拟服务：示例不访问外部网络。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		logger.Error("模拟服务监听失败", "err", err)
		return
	}
	var flaky atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") == "demo-key" && r.URL.Query().Get("detail") == "full" {
			writeJSON(w, user{ID: 1, Name: "alice-full"})
			return
		}
		writeJSON(w, user{ID: 1, Name: "alice"})
	})
	mux.HandleFunc("POST /users", func(w http.ResponseWriter, r *http.Request) {
		var in user
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		writeJSON(w, user{ID: 2, Name: in.Name})
	})
	mux.HandleFunc("GET /flaky", func(w http.ResponseWriter, r *http.Request) {
		if flaky.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("busy"))
			return
		}
		writeJSON(w, user{ID: 3, Name: "retried"})
	})
	mux.HandleFunc("GET /missing", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found"}`))
	})

	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	baseURL := "http://" + ln.Addr().String()

	// 零配置即可用：默认超时 10s、不重试；示例开启幂等重试（最多 2 次）。
	client := httpclient.New(
		httpclient.WithLogger(logger),
		httpclient.WithRetry(2),
	)
	defer client.CloseIdleConnections()

	// 1) GET JSON
	var got user
	if err := client.Get(ctx, baseURL+"/users/1", &got); err != nil {
		logger.Error("GET 失败", "err", err)
		return
	}
	logger.Info("GET 成功", "id", got.ID, "name", got.Name)

	// 2) POST JSON
	var created user
	if err := client.Post(ctx, baseURL+"/users", map[string]string{"name": "bob"}, &created); err != nil {
		logger.Error("POST 失败", "err", err)
		return
	}
	logger.Info("POST 成功", "id", created.ID, "name", created.Name)

	// 3) 自定义请求头/query：小 Request 构建器
	var full user
	err = client.NewRequest(ctx, http.MethodGet, baseURL+"/users/1").
		Header("X-Api-Key", "demo-key").
		Query("detail", "full").
		Do(&full)
	if err != nil {
		logger.Error("自定义请求失败", "err", err)
		return
	}
	logger.Info("自定义请求成功", "name", full.Name)

	// 4) 幂等重试：GET /flaky 第一次返回 503，客户端自动退避重试后成功。
	var flakyUser user
	if err := client.Get(ctx, baseURL+"/flaky", &flakyUser); err != nil {
		logger.Error("重试后仍失败", "err", err)
		return
	}
	logger.Info("重试后成功", "name", flakyUser.Name)

	// 5) 非 2xx：返回 *httpclient.Error；URL 去掉 query，不泄露 token。
	var missing user
	err = client.Get(ctx, baseURL+"/missing?token=top-secret", &missing)
	var apiErr *httpclient.Error
	if errors.As(err, &apiErr) {
		logger.Warn("非 2xx 响应", "status", apiErr.StatusCode, "url", apiErr.URL, "body", apiErr.Body)
	} else {
		logger.Error("预期 *httpclient.Error", "err", err)
		return
	}

	logger.Info("示例完成")
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
