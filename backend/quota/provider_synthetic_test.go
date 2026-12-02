package quota

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSyntheticPlanWeekly(t *testing.T) {
	if got := (syntheticProvider{}).Info().ID; got != "synthetic" {
		t.Fatalf("provider ID = %q", got)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/quotas" || r.Header.Get("Authorization") != "Bearer syn-key" {
			t.Errorf("请求不正确: %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{
			"plan":"Starter",
			"planWeeklyLimit":{
				"percentRemaining":99.47981765714286,
				"nextRegenAt":1780329600000
			}
		}`))
	}))
	defer server.Close()

	snap, err := querySynthetic(&QueryContext{Account: &Account{Key: "syn-key"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "synthetic" || snap.Plan.String() != "Starter" || len(snap.Windows) != 1 {
		t.Fatalf("Synthetic 映射不正确: %+v", snap)
	}
	w := snap.Windows[0]
	if w.Key != "weekly" || math.Abs(w.Percent-0.52018234285714) > 1e-9 {
		t.Fatalf("每周窗口不正确: %+v", w)
	}
	if w.ResetAt != formatFlexTime("1780329600000") {
		t.Fatalf("毫秒重置时间解析不正确: %+v", w)
	}
}

func TestSyntheticLegacySlots(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"rollingFiveHourLimit":{"percentRemaining":0.75},
			"weeklyTokenLimit":{"percentRemaining":0.98},
			"search":{"hourly":{"limit":250,"requests":5,"renewsAt":1780329600}}
		}`))
	}))
	defer server.Close()

	snap, err := querySynthetic(&QueryContext{Account: &Account{Key: "syn-key"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 3 {
		t.Fatalf("应返回三个窗口: %+v", snap.Windows)
	}
	if snap.Windows[0].Key != "five-hour" || snap.Windows[0].Percent != 25 {
		t.Fatalf("5 小时窗口不正确: %+v", snap.Windows[0])
	}
	if snap.Windows[1].Key != "weekly" || snap.Windows[1].Percent != 2 {
		t.Fatalf("每周窗口不正确: %+v", snap.Windows[1])
	}
	if snap.Windows[2].Key != "hourly" || snap.Windows[2].Percent != 2 {
		t.Fatalf("小时窗口不正确: %+v", snap.Windows[2])
	}
	if snap.Windows[2].ResetAt != formatFlexTime("1780329600") {
		t.Fatalf("秒级重置时间解析不正确: %+v", snap.Windows[2])
	}
}

func TestSyntheticAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid token", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := querySynthetic(&QueryContext{Account: &Account{Key: "bad-key"}}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "Key 无效") {
		t.Fatalf("401 应报 Key 无效，实际: %v", err)
	}
	if strings.Contains(err.Error(), "bad-key") {
		t.Fatalf("错误信息不应包含 Key: %v", err)
	}
}

func TestSyntheticEmptyWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"plan":"Starter"}`))
	}))
	defer server.Close()

	if _, err := querySynthetic(&QueryContext{Account: &Account{Key: "k"}}, server.URL); err == nil {
		t.Fatal("没有额度字段时应返回错误")
	}
}
