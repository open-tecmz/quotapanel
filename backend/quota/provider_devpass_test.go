package quota

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDevPassMapping(t *testing.T) {
	if got := (devPassProvider{}).Info().ID; got != "devpass" {
		t.Fatalf("provider ID = %q", got)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/key" || r.Header.Get("Authorization") != "Bearer dev-key" {
			t.Errorf("请求不正确: %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{
			"data": {
				"label": "Fixture key",
				"usage": "31.42",
				"limit": null,
				"devPlan": "pro",
				"devPlanCreditsUsed": "25",
				"devPlanCreditsLimit": "237",
				"devPlanCreditsRemaining": "212.00",
				"devPlanPremiumCreditsUsed": "5.00",
				"devPlanPremiumWeeklyLimit": "35.55",
				"devPlanPremiumWeekResetsAt": "2026-10-01T12:00:00.000Z"
			}
		}`))
	}))
	defer server.Close()

	snap, err := queryDevPass(&QueryContext{Account: &Account{Key: "dev-key"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "devpass" || snap.Plan.String() != "DevPass Pro" || len(snap.Windows) != 2 {
		t.Fatalf("DevPass 映射不正确: %+v", snap)
	}
	cycle := snap.Windows[0]
	if cycle.Key != "cycle" || math.Abs(cycle.Percent-25.0/237.0*100) > 1e-9 || cycle.Detail.String() != "$25.00 / $237.00" {
		t.Fatalf("周期窗口不正确: %+v", cycle)
	}
	weekly := snap.Windows[1]
	if weekly.Key != "weekly" || math.Abs(weekly.Percent-5.0/35.55*100) > 1e-9 {
		t.Fatalf("每周窗口不正确: %+v", weekly)
	}
	if weekly.ResetAt != formatFlexTime("2026-10-01T12:00:00.000Z") {
		t.Fatalf("ISO 重置时间解析不正确: %+v", weekly)
	}
	if len(snap.Stats) == 0 || snap.Stats[0].Value.String() != "$31.42" {
		t.Fatalf("全时段消费统计不正确: %+v", snap.Stats)
	}
}

func TestDevPassAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := queryDevPass(&QueryContext{Account: &Account{Key: "bad"}}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "Key 无效") {
		t.Fatalf("401 应报 Key 无效，实际: %v", err)
	}
	if strings.Contains(err.Error(), "bad") {
		t.Fatalf("错误信息不应包含 Key: %v", err)
	}
}

func TestDevPassEmptyWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"data": {
				"usage": "0",
				"limit": null,
				"devPlan": "lite",
				"devPlanCreditsUsed": "0",
				"devPlanCreditsLimit": "0",
				"devPlanCreditsRemaining": "0",
				"devPlanPremiumCreditsUsed": "0",
				"devPlanPremiumWeeklyLimit": "0",
				"devPlanPremiumWeekResetsAt": null
			}
		}`))
	}))
	defer server.Close()

	if _, err := queryDevPass(&QueryContext{Account: &Account{Key: "k"}}, server.URL); err == nil {
		t.Fatal("所有额度上限为 0 时应返回错误而不是 0% 快照")
	}
}

func TestDevPassRejectsInvalidMoney(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"usage":"1e999","devPlan":"pro"}}`))
	}))
	defer server.Close()

	if _, err := queryDevPass(&QueryContext{Account: &Account{Key: "k"}}, server.URL); err == nil {
		t.Fatal("非法金额字符串应返回错误")
	}
}
