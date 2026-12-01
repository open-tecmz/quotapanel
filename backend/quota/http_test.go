package quota

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// stubRetrySleep 让测试不真实等待，测试结束自动恢复。
func stubRetrySleep(t *testing.T) {
	t.Helper()
	prev := retrySleep
	retrySleep = func(time.Duration) {}
	t.Cleanup(func() { retrySleep = prev })
}

// TestHTTPRetryAfterRateLimit 验证 429 后会按重试一次并返回第二次的结果。
func TestHTTPRetryAfterRateLimit(t *testing.T) {
	stubRetrySleep(t)
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	var out struct {
		OK bool `json:"ok"`
	}
	if err := httpGetJSON(srv.URL, nil, &out); err != nil {
		t.Fatalf("限流后应重试成功: %v", err)
	}
	if !out.OK || calls != 2 {
		t.Fatalf("应只重试一次并拿到成功结果，实际 calls=%d ok=%v", calls, out.OK)
	}
}

// TestHTTPRetryGivesUpAfterOneRetry 验证持续 429 时只重试一次，并保留原始状态码错误。
func TestHTTPRetryGivesUpAfterOneRetry(t *testing.T) {
	stubRetrySleep(t)
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limited"}`))
	}))
	defer srv.Close()

	err := httpGetJSON(srv.URL, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 429") {
		t.Fatalf("应保留 HTTP 429 错误，实际 %v", err)
	}
	if calls != 2 {
		t.Fatalf("应只重试一次，实际请求 %d 次", calls)
	}
}

// TestHTTPNoRetryForAuthErrors 验证 401 等认证错误不重试。
func TestHTTPNoRetryForAuthErrors(t *testing.T) {
	stubRetrySleep(t)
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid key"}`))
	}))
	defer srv.Close()

	err := httpGetJSON(srv.URL, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("应返回 HTTP 401 错误，实际 %v", err)
	}
	if calls != 1 {
		t.Fatalf("认证错误不应重试，实际请求 %d 次", calls)
	}
}

// TestHTTPNoRetryWhenRetryAfterTooLong 验证 Retry-After 超过上限时立即返回，不等待也不重试。
func TestHTTPNoRetryWhenRetryAfterTooLong(t *testing.T) {
	stubRetrySleep(t)
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	err := httpGetJSON(srv.URL, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 429") {
		t.Fatalf("应返回 HTTP 429 错误，实际 %v", err)
	}
	if calls != 1 {
		t.Fatalf("等待时间超上限时不应重试，实际请求 %d 次", calls)
	}
}

// TestHTTPRetryReplaysPostBody 验证 POST 重试时请求体能被重建。
func TestHTTPRetryReplaysPostBody(t *testing.T) {
	stubRetrySleep(t)
	var calls int32
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]int
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("请求体解析失败: %v", err)
		}
		if len(payload) != 1 || payload["a"] != 1 {
			t.Errorf("请求体内容不正确: %v", payload)
		}
		methods = append(methods, r.Method)
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	var out struct {
		OK bool `json:"ok"`
	}
	if err := httpPostJSON(srv.URL, nil, map[string]int{"a": 1}, &out); err != nil {
		t.Fatalf("503 后应重试成功: %v", err)
	}
	if !out.OK || calls != 2 || len(methods) != 2 || methods[1] != http.MethodPost {
		t.Fatalf("POST 重试应重放请求体，实际 calls=%d methods=%v", calls, methods)
	}
}
