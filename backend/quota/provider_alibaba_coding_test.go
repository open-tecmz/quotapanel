package quota

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestAlibabaCodingMapping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/data/api.json" {
			t.Errorf("请求不正确: %s %s", r.Method, r.URL.Path)
		}
		if got := r.URL.Query().Get("currentRegionId"); got != "ap-southeast-1" {
			t.Errorf("国际站区域不正确: %s", got)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" ||
			r.Header.Get("x-api-key") != "test-key" ||
			r.Header.Get("X-DashScope-API-Key") != "test-key" {
			t.Errorf("认证头不正确: %v", r.Header)
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("请求体不是 JSON: %v", err)
		}
		if commodity := alibabaCodingString(body["queryCodingPlanInstanceInfoRequest"].(map[string]interface{})["commodityCode"]); commodity != "sfm_codingplan_public_intl" {
			t.Errorf("商品码不正确: %s", commodity)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"status_code": 0,
			"data": {"codingPlanInstanceInfos": [{
				"planName": "Active Pro",
				"status": "VALID",
				"codingPlanQuotaInfo": {
					"per5HourUsedQuota": 52,
					"per5HourTotalQuota": 1000,
					"per5HourQuotaNextRefreshTime": 1770000000000,
					"perWeekUsedQuota": 800,
					"perWeekTotalQuota": 5000,
					"perWeekQuotaNextRefreshTime": "2026-07-20T00:00:00Z",
					"perBillMonthUsedQuota": 1200,
					"perBillMonthTotalQuota": 20000,
					"perBillMonthQuotaNextRefreshTime": 1770000000
				}
			}]}
		}`))
	}))
	defer server.Close()

	snap, err := queryAlibabaCoding(&QueryContext{Account: &Account{Key: "test-key"}}, server.URL, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "alibaba-coding" || snap.Plan.String() != "Active Pro" || snap.Status != "ok" {
		t.Fatalf("快照概览不正确: %+v", snap)
	}
	if len(snap.Windows) != 3 {
		t.Fatalf("应有三个窗口: %+v", snap.Windows)
	}
	if snap.Windows[0].Key != "five-hour" || snap.Windows[0].Percent != 5.2 || snap.Windows[0].Detail.String() != "52 / 1000" {
		t.Fatalf("5 小时窗口不正确: %+v", snap.Windows[0])
	}
	if snap.Windows[0].ResetAt != formatFlexTime("1770000000000") {
		t.Fatalf("毫秒重置时间不正确: %s", snap.Windows[0].ResetAt)
	}
	if snap.Windows[1].Key != "weekly" || snap.Windows[1].Percent != 16 || snap.Windows[1].ResetAt != formatFlexTime("2026-07-20T00:00:00Z") {
		t.Fatalf("每周窗口不正确: %+v", snap.Windows[1])
	}
	if snap.Windows[2].Key != "monthly" || snap.Windows[2].Percent != 6 || snap.Windows[2].ResetAt != formatFlexTime("1770000000") {
		t.Fatalf("月度窗口不正确: %+v", snap.Windows[2])
	}
}

func TestAlibabaCodingPicksActiveInstance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"codingPlanInstanceInfos":[
			{"planName":"Expired Starter","status":"EXPIRED","codingPlanQuotaInfo":{"per5HourUsedQuota":99,"per5HourTotalQuota":100}},
			{"planName":"Active Pro","status":"VALID","codingPlanQuotaInfo":{"per5HourUsedQuota":20,"per5HourTotalQuota":100}}
		]}}`))
	}))
	defer server.Close()

	snap, err := queryAlibabaCoding(&QueryContext{Account: &Account{Key: "k"}}, server.URL, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Plan.String() != "Active Pro" || snap.Windows[0].Percent != 20 {
		t.Fatalf("应优先使用有效实例: %+v", snap)
	}
}

func TestAlibabaCodingAuthErrorDoesNotRetry(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := queryAlibabaCoding(&QueryContext{Account: &Account{Key: "bad-key"}}, server.URL, server.URL)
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
		t.Fatalf("401 不应换区域重试，实际请求 %d 次", count)
	}
}

func TestAlibabaCodingEmptyWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status_code":0,"data":{"codingPlanQuotaInfo":{"per5HourUsedQuota":0,"per5HourTotalQuota":0}}}`))
	}))
	defer server.Close()

	if _, err := queryAlibabaCoding(&QueryContext{Account: &Account{Key: "k"}}, server.URL, server.URL); err == nil {
		t.Fatal("总量为 0 时不应生成窗口")
	}
}

func TestAlibabaCodingRetriesChinaOnRegionUnavailable(t *testing.T) {
	var mu sync.Mutex
	var regions []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		region := r.URL.Query().Get("currentRegionId")
		mu.Lock()
		regions = append(regions, region)
		mu.Unlock()
		if region == "ap-southeast-1" {
			http.NotFound(w, r)
			return
		}
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if commodity := alibabaCodingString(body["queryCodingPlanInstanceInfoRequest"].(map[string]interface{})["commodityCode"]); commodity != "sfm_codingplan_public_cn" {
			t.Errorf("国内站商品码不正确: %s", commodity)
		}
		_, _ = w.Write([]byte(`{"data":{"codingPlanInstanceInfos":[{"planName":"CN Plan","status":"VALID","codingPlanQuotaInfo":{"per5HourUsedQuota":10,"per5HourTotalQuota":100}}]}}`))
	}))
	defer server.Close()

	snap, err := queryAlibabaCoding(&QueryContext{Account: &Account{Key: "k"}}, server.URL, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 1 || snap.Windows[0].Percent != 10 {
		t.Fatalf("国内站重试结果不正确: %+v", snap)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(regions) != 2 || regions[0] != "ap-southeast-1" || regions[1] != "cn-beijing" {
		t.Fatalf("区域重试顺序不正确: %v", regions)
	}
}

func TestAlibabaCodingConsoleLoginIsNotRetried(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		_, _ = w.Write([]byte(`{"code":"ConsoleNeedLogin","message":"please login to console"}`))
	}))
	defer server.Close()

	_, err := queryAlibabaCoding(&QueryContext{Account: &Account{Key: "k"}}, server.URL, server.URL)
	if err == nil || !strings.Contains(err.Error(), "控制台 Cookie") {
		t.Fatalf("ConsoleNeedLogin 应提示改用控制台 Cookie，实际: %v", err)
	}
	mu.Lock()
	count := requests
	mu.Unlock()
	if count != 1 {
		t.Fatalf("Key 模式下的登录失败不应重试，实际请求 %d 次", count)
	}
}

func TestAlibabaCodingQuotaURL(t *testing.T) {
	got := alibabaCodingQuotaURL("https://example.test/", "ap-southeast-1")
	if !strings.HasPrefix(got, "https://example.test/data/api.json?") {
		t.Fatalf("URL 不正确: %s", got)
	}
	for _, want := range []string{
		"action=zeldaEasy.broadscope-bailian.codingPlan.queryCodingPlanInstanceInfoV2",
		"product=broadscope-bailian",
		"api=queryCodingPlanInstanceInfoV2",
		"currentRegionId=ap-southeast-1",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("URL 缺少 %q: %s", want, got)
		}
	}
}
