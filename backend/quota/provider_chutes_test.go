package quota

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestChutesSubscriptionMapping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/users/me/subscription_usage" {
			t.Errorf("请求不正确: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("认证头不正确: %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"subscription": {"active": true, "plan_name": "Pro", "current_period_end": "2026-07-01T00:00:00Z"},
			"monthly": {"used": 250, "limit": 1000, "resets_at": 1780000000000, "unit": "credits"},
			"rolling_window": {"requests": 40, "limit": 100, "window_minutes": 240, "reset_at": "2026-06-13T18:00:00Z", "unit": "requests"}
		}`))
	}))
	defer server.Close()

	snap, err := queryChutes(&QueryContext{Account: &Account{Key: "test-key"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "chutes" || snap.Plan.String() != "Pro" || snap.Status != "ok" {
		t.Fatalf("快照概览不正确: %+v", snap)
	}
	if len(snap.Windows) != 2 {
		t.Fatalf("应有两个窗口: %+v", snap.Windows)
	}
	rolling := snap.Windows[0]
	if rolling.Key != "four-hour" || rolling.Percent != 40 || rolling.Detail.String() != "40 / 100 requests" {
		t.Fatalf("4 小时窗口不正确: %+v", rolling)
	}
	if rolling.ResetAt != formatFlexTime("2026-06-13T18:00:00Z") {
		t.Fatalf("ISO 重置时间不正确: %s", rolling.ResetAt)
	}
	monthly := snap.Windows[1]
	if monthly.Key != "monthly" || monthly.Percent != 25 || monthly.Detail.String() != "250 / 1000 credits" {
		t.Fatalf("月度窗口不正确: %+v", monthly)
	}
	if monthly.ResetAt != formatFlexTime("1780000000000") {
		t.Fatalf("毫秒重置时间不正确: %s", monthly.ResetAt)
	}
}

func TestChutesAuthError(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := queryChutes(&QueryContext{Account: &Account{Key: "bad-key"}}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "Key 无效") {
		t.Fatalf("401 应报 Key 无效，实际: %v", err)
	}
	if strings.Contains(err.Error(), "bad-key") {
		t.Fatalf("错误信息不应包含 Key: %v", err)
	}
	mu.Lock()
	count := requests
	mu.Unlock()
	if count != 1 {
		t.Fatalf("401 不应继续请求回退接口，实际 %d 次", count)
	}
}

func TestChutesFallbackQuotas(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/me/subscription_usage":
			_, _ = w.Write([]byte(`{"subscription":{"active":false,"status":"free"}}`))
		case "/users/me/quotas":
			_, _ = w.Write([]byte(`[{"chute_id":"0","is_default":true,"quota":100,"window_minutes":240}]`))
		case "/users/me/quota_usage/0":
			_, _ = w.Write([]byte(`{"quota":100,"used":10,"reset_at":1770000000}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	snap, err := queryChutes(&QueryContext{Account: &Account{Key: "k"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 1 {
		t.Fatalf("回退接口应生成一个窗口: %+v", snap)
	}
	window := snap.Windows[0]
	if window.Key != "four-hour" || window.Percent != 10 || window.Detail.String() != "10 / 100 credits" {
		t.Fatalf("回退窗口不正确: %+v", window)
	}
	if window.ResetAt != formatFlexTime("1770000000") {
		t.Fatalf("秒级重置时间不正确: %s", window.ResetAt)
	}
}

func TestChutesFallbackAuthErrorBubbles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/me/subscription_usage" {
			_, _ = w.Write([]byte(`{"subscription":{"active":false}}`))
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer server.Close()

	if _, err := queryChutes(&QueryContext{Account: &Account{Key: "k"}}, server.URL); err == nil || !strings.Contains(err.Error(), "Key 无效") {
		t.Fatalf("回退接口 403 必须冒泡为 Key 无效，实际: %v", err)
	}
}

func TestChutesEmptyWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/users/me/quotas" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`{"subscription":{"active":true},"unexpected":{"nested":true}}`))
	}))
	defer server.Close()

	if _, err := queryChutes(&QueryContext{Account: &Account{Key: "k"}}, server.URL); err == nil {
		t.Fatal("没有任何额度窗口时应返回错误")
	}
}

func TestChutesPercentNormalization(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"monthly":{"percent_used":0.42,"limit":100,"used":42},"rolling_window":{"percent_used":85}}`))
	}))
	defer server.Close()

	snap, err := queryChutes(&QueryContext{Account: &Account{Key: "k"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 2 || snap.Windows[0].Percent != 85 || snap.Windows[1].Percent != 42 {
		t.Fatalf("百分比归一化不正确: %+v", snap.Windows)
	}
}
