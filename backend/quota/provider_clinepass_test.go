package quota

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClinePassMapping(t *testing.T) {
	if got := (clinePassProvider{}).Info().ID; got != "clinepass" {
		t.Fatalf("provider ID = %q", got)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/users/me/plan/usage-limits" {
			t.Errorf("请求不正确: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("认证头不正确: %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"data": {
				"limits": [
					{"type":"five_hour","percentUsed":12.5,"resetsAt":"2026-07-16T15:00:00Z"},
					{"type":"experimental_pool","percentUsed":77,"resetsAt":"2026-07-16T15:00:00Z"},
					{"type":"weekly","percentUsed":25,"resetsAt":"2026-07-20T00:00:00Z"},
					{"type":"monthly","percentUsed":140,"resetsAt":null}
				]
			}
		}`))
	}))
	defer server.Close()

	snap, err := queryClinePass(&QueryContext{Account: &Account{Key: "test-key"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "clinepass" || snap.Status != "exceeded" || len(snap.Windows) != 3 {
		t.Fatalf("Cline Pass 映射不正确: %+v", snap)
	}
	if snap.Windows[0].Key != "five-hour" || snap.Windows[0].Percent != 12.5 || snap.Windows[0].ResetAt != formatFlexTime("2026-07-16T15:00:00Z") {
		t.Fatalf("5 小时窗口不正确: %+v", snap.Windows[0])
	}
	if snap.Windows[1].Key != "weekly" || snap.Windows[1].Percent != 25 {
		t.Fatalf("每周窗口不正确: %+v", snap.Windows[1])
	}
	if snap.Windows[2].Key != "monthly" || snap.Windows[2].Percent != 100 {
		t.Fatalf("月度窗口应被夹到 100%%: %+v", snap.Windows[2])
	}
}

func TestClinePassAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := queryClinePass(&QueryContext{Account: &Account{Key: "bad"}}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "Key 无效") {
		t.Fatalf("401 应报 Key 无效，实际: %v", err)
	}
	if strings.Contains(err.Error(), "bad") {
		t.Fatalf("错误信息不应包含 Key: %v", err)
	}
}

func TestClinePassEmptyWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{"limits":[{"type":"unknown","percentUsed":10}]}}`))
	}))
	defer server.Close()

	if _, err := queryClinePass(&QueryContext{Account: &Account{Key: "k"}}, server.URL); err == nil {
		t.Fatal("只有未知类型的空窗口应返回错误")
	}
}
