package quota

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const factoryAuthFixture = `{
  "organization": {
    "name": "Acme",
    "subscription": {
      "factoryTier": "team",
      "orbSubscription": {"plan": {"name": "Team", "id": "plan_1"}, "status": "active"}
    }
  },
  "userProfile": {"id": "user-1"}
}`

func TestFactoryTokenRateLimits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer fk-test" {
			t.Errorf("Authorization 不正确: %q", got)
		}
		if r.Header.Get("x-factory-client") != "web-app" {
			t.Errorf("缺少 x-factory-client: %v", r.Header)
		}
		switch r.URL.Path {
		case "/api/app/auth/me":
			_, _ = w.Write([]byte(factoryAuthFixture))
		case "/api/billing/limits":
			_, _ = w.Write([]byte(`{
				"usesTokenRateLimitsBilling": true,
				"extraUsageBalanceCents": 2500,
				"limits": {
					"standard": {
						"fiveHour": {"usedPercent": 12, "secondsRemaining": 3600},
						"weekly": {"usedPercent": 34, "secondsRemaining": 7200},
						"monthly": {"usedPercent": 56, "secondsRemaining": 10800}
					},
					"core": {
						"fiveHour": {"usedPercent": 7, "secondsRemaining": 1800},
						"weekly": {"usedPercent": 8, "secondsRemaining": 2800},
						"monthly": {"usedPercent": 9, "secondsRemaining": 3800}
					}
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	snap, err := queryFactory(&QueryContext{Account: &Account{Key: "fk-test"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Plan.String() != "Team" || snap.Status != "ok" {
		t.Fatalf("快照概览不正确: %+v", snap)
	}
	if len(snap.Windows) != 6 {
		t.Fatalf("应有 6 个窗口: %+v", snap.Windows)
	}
	if snap.Windows[0].Key != "five-hour" || snap.Windows[0].Percent != 12 {
		t.Fatalf("5 小时窗口不正确: %+v", snap.Windows[0])
	}
	if snap.Windows[1].Percent != 34 || snap.Windows[2].Percent != 56 {
		t.Fatalf("standard 窗口不正确: %+v", snap.Windows)
	}
	if snap.Windows[3].Key != "core-five-hour" || snap.Windows[3].Label.String() != "Core 5 小时" || snap.Windows[3].Percent != 7 {
		t.Fatalf("core 窗口不正确: %+v", snap.Windows[3])
	}
	if len(snap.Stats) != 1 || snap.Stats[0].Value.String() != "$25.00" {
		t.Fatalf("额外用量余额不正确: %+v", snap.Stats)
	}
}

func TestFactoryKeyForms(t *testing.T) {
	cases := []struct {
		name      string
		key       string
		header    string
		wantValue string
	}{
		{"api key", "fk-abc", "Authorization", "Bearer fk-abc"},
		{"cookie", "Cookie: session=abc\r\naccess-token=xyz", "Cookie", "session=abc; access-token=xyz"},
		{"bearer", "Bearer raw-token", "Authorization", "Bearer raw-token"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var captured string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.header == "Cookie" {
					captured = r.Header.Get("Cookie")
					if r.Header.Get("Authorization") != "" {
						t.Errorf("Cookie 形态不应带 Authorization: %v", r.Header)
					}
				} else {
					captured = r.Header.Get("Authorization")
				}
				switch r.URL.Path {
				case "/api/app/auth/me":
					_, _ = w.Write([]byte(factoryAuthFixture))
				case "/api/billing/limits":
					_, _ = w.Write([]byte(`{"usesTokenRateLimitsBilling":true,"limits":{"standard":{"fiveHour":{"usedPercent":10}}}}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			if _, err := queryFactory(&QueryContext{Account: &Account{Key: tc.key}}, server.URL); err != nil {
				t.Fatal(err)
			}
			if captured != tc.wantValue {
				t.Fatalf("%s 头不正确: %q", tc.header, captured)
			}
		})
	}
}

func TestFactoryUsageFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/app/auth/me":
			_, _ = w.Write([]byte(factoryAuthFixture))
		case "/api/billing/limits":
			http.Error(w, "unavailable", http.StatusInternalServerError)
		case "/api/organization/subscription/usage":
			if r.URL.Query().Get("userId") != "user-1" || r.URL.Query().Get("useCache") != "true" {
				t.Errorf("usage 查询参数不正确: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{
				"usage": {
					"startDate": 1700000000,
					"endDate": "2026-07-01T00:00:00Z",
					"standard": {"userTokens": 100, "totalAllowance": 1000, "usedRatio": 0.1},
					"premium": {"userTokens": 20, "totalAllowance": 100, "usedRatio": 12.5}
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	snap, err := queryFactory(&QueryContext{Account: &Account{Key: "fk-test"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 2 {
		t.Fatalf("应有两个窗口: %+v", snap.Windows)
	}
	if snap.Windows[0].Percent != 10 || snap.Windows[0].Detail.String() != "100 / 1000 tokens" {
		t.Fatalf("standard 窗口不正确: %+v", snap.Windows[0])
	}
	if snap.Windows[1].Percent != 12.5 {
		t.Fatalf("usedRatio > 1 应按百分点: %+v", snap.Windows[1])
	}
	if snap.Windows[0].ResetAt != formatFlexTime("2026-07-01T00:00:00Z") {
		t.Fatalf("ISO 重置时间不正确: %s", snap.Windows[0].ResetAt)
	}
}

func TestFactoryTimeFormats(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/app/auth/me":
			_, _ = w.Write([]byte(factoryAuthFixture))
		case "/api/billing/limits":
			_, _ = w.Write([]byte(`{
				"usesTokenRateLimitsBilling": true,
				"limits": {"standard": {
					"fiveHour": {"usedPercent": 5, "secondsRemaining": 3600},
					"weekly": {"usedPercent": 6, "windowEnd": "2026-07-01T00:00:00Z"},
					"monthly": {"usedPercent": 7, "windowEnd": 1780000000}
				}}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	snap, err := queryFactory(&QueryContext{Account: &Account{Key: "fk-test"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 3 {
		t.Fatalf("应有三个窗口: %+v", snap.Windows)
	}
	if snap.Windows[1].ResetAt != formatFlexTime("2026-07-01T00:00:00Z") {
		t.Fatalf("ISO 重置时间不正确: %s", snap.Windows[1].ResetAt)
	}
	if snap.Windows[2].ResetAt != formatFlexTime("1780000000") {
		t.Fatalf("秒级重置时间不正确: %s", snap.Windows[2].ResetAt)
	}
	if snap.Windows[0].ResetAt == "" || snap.Windows[0].ResetAt == "-" {
		t.Fatalf("secondsRemaining 应生成重置时间: %s", snap.Windows[0].ResetAt)
	}
}

func TestFactoryAuthError(t *testing.T) {
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := queryFactory(&QueryContext{Account: &Account{Key: "fk-secret-key"}}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "Key 无效") {
		t.Fatalf("401 应报 Key 无效，实际: %v", err)
	}
	if strings.Contains(err.Error(), "fk-secret-key") {
		t.Fatalf("错误信息不应包含 Key: %v", err)
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("401 不应继续请求，实际 %d 次", got)
	}
}

func TestFactoryEmptyWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/app/auth/me":
			_, _ = w.Write([]byte(factoryAuthFixture))
		case "/api/billing/limits":
			http.NotFound(w, r)
		case "/api/organization/subscription/usage":
			_, _ = w.Write([]byte(`{"usage":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	_, err := queryFactory(&QueryContext{Account: &Account{Key: "fk-test"}}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "未返回额度窗口") {
		t.Fatalf("空窗口应报未返回额度窗口，实际: %v", err)
	}
}
