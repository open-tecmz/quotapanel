package quota

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func opencodeTestServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Errorf("认证头不正确: %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
}

// 月度额度用尽时套餐整体不可用，滚动和每周窗口应一并展示 100% / exceeded。
func TestOpencodeMonthlyExhaustedCascades(t *testing.T) {
	server := opencodeTestServer(t, `{"usage":{
		"rolling":{"status":"ok","percent":0,"resetsAt":"2026-12-12T14:58:00Z"},
		"weekly":{"status":"ok","percent":62,"resetsAt":"2026-12-14T08:00:00Z"},
		"monthly":{"status":"rate-limited","percent":100,"resetsAt":"2026-12-18T18:53:00Z"}}}`)
	defer server.Close()

	snap, err := queryOpencode(&QueryContext{Account: &Account{Key: "sk-test"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 3 {
		t.Fatalf("应显示滚动、每周、月度三个额度窗口: %+v", snap.Windows)
	}
	for _, w := range snap.Windows {
		if w.Percent != 100 || w.Status != "exceeded" {
			t.Fatalf("月度用尽后窗口 %s 应为 100%%/exceeded: %+v", w.Key, w)
		}
	}
	if snap.Status != "exceeded" {
		t.Fatalf("整体状态应为 exceeded: %s", snap.Status)
	}
	if snap.Windows[0].ResetAt != formatISODisplay("2026-12-12T14:58:00Z") {
		t.Fatalf("滚动窗口的重置时间应保留原值: %+v", snap.Windows[0])
	}
}

// 月度未满时各窗口按接口返回的用量原样展示。
func TestOpencodePartialMonthlyKeepsWindows(t *testing.T) {
	server := opencodeTestServer(t, `{"usage":{
		"rolling":{"status":"ok","percent":0,"resetsAt":"2026-12-12T14:58:00Z"},
		"weekly":{"status":"ok","percent":62,"resetsAt":"2026-12-14T08:00:00Z"},
		"monthly":{"status":"ok","percent":62,"resetsAt":"2026-12-18T18:53:00Z"}}}`)
	defer server.Close()

	snap, err := queryOpencode(&QueryContext{Account: &Account{Key: "sk-test"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Windows[0].Percent != 0 || snap.Windows[0].Status != "ok" {
		t.Fatalf("滚动窗口不该被月度影响: %+v", snap.Windows[0])
	}
	if snap.Windows[1].Percent != 62 || snap.Windows[1].Status != "ok" {
		t.Fatalf("每周窗口不该被月度影响: %+v", snap.Windows[1])
	}
	if snap.Windows[2].Percent != 62 || snap.Status != "ok" {
		t.Fatalf("月度窗口不正确: %+v", snap.Windows[2])
	}
}
