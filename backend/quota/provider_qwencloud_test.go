package quota

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestQwenCloudUsageAndTotals(t *testing.T) {
	const cookieInput = "Cookie: login_aliyunid_ticket=ticket; cna=anon; login_aliyunid_csrf=csrf\r\nlocale=en-US"
	const wantCookie = "login_aliyunid_ticket=ticket; cna=anon; login_aliyunid_csrf=csrf; locale=en-US"

	var origin string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/billing/subscription/token-plan-individual":
			if got := r.Header.Get("Cookie"); got != wantCookie {
				t.Errorf("Cookie 未归一化: %q", got)
			}
			_, _ = w.Write([]byte(`<html><script>sec_token = "sec-123";</script></html>`))
		case r.Method == http.MethodGet && r.URL.Path == "/tool/user/info.json":
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/data/api.json":
			if err := r.ParseForm(); err != nil {
				t.Errorf("解析表单失败: %v", err)
				return
			}
			api := r.URL.Query().Get("api")
			if !strings.HasPrefix(api, "zeldaHttp.apikeyMgr.") {
				t.Errorf("api 缺少前缀: %q", api)
			}
			if r.Form.Get("sec_token") != "sec-123" || r.Form.Get("region") != "ap-southeast-1" ||
				r.Form.Get("language") != "en-US" || r.Form.Get("product") != "sfm_bailian" ||
				r.Form.Get("action") != "IntlBroadScopeAspnGateway" {
				t.Errorf("表单字段不正确: %v", r.Form)
			}
			if r.Header.Get("x-csrf-token") != "csrf" || r.Header.Get("x-xsrf-token") != "csrf" {
				t.Errorf("CSRF 头不正确: %v", r.Header)
			}
			if r.Header.Get("X-Requested-With") != "XMLHttpRequest" || r.Header.Get("Origin") != origin {
				t.Errorf("请求头不正确: %v", r.Header)
			}
			var params map[string]interface{}
			if err := json.Unmarshal([]byte(r.Form.Get("params")), &params); err != nil {
				t.Errorf("params 不是 JSON: %v", err)
				return
			}
			if params["Api"] != api || params["V"] != "1.0" {
				t.Errorf("params 外层不正确: %v", params)
			}
			data, _ := params["Data"].(map[string]interface{})
			cornerstone, _ := data["cornerstoneParam"].(map[string]interface{})
			if cornerstone["X-Anonymous-Id"] != "anon" || cornerstone["consoleSite"] != "QWENCLOUD" {
				t.Errorf("cornerstone 不正确: %v", cornerstone)
			}
			switch api {
			case qwenCloudUsageAPI:
				inner := `{"code":0,"data":{"per5HourPercentage":0.03,"per5HourResetTime":1700003600000,"per1WeekPercentage":0.01,"per1WeekResetTime":1700086400000,"per1MonthPercentage":0.5,"per1MonthResetTime":1700086400000},"success":true}`
				fmt.Fprintf(w, `{"data":{"DataV2":{"data":%s}}}`, strconv.Quote(inner))
			case qwenCloudSubscriptionAPI:
				_, _ = w.Write([]byte(`{"data":{"specCode":"standard","status":"VALID"}}`))
			case qwenCloudQuotaConfigAPI:
				_, _ = w.Write([]byte(`{"data":{"standard":{"five_hour":5000,"weekly":50000,"monthly":100000}}}`))
			default:
				t.Errorf("未知 API: %q", api)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin = server.URL

	snap, err := queryQwenCloud(&QueryContext{Account: &Account{Key: cookieInput}}, qwenCloudOptions{
		dashboardBase: server.URL,
		dataBase:      server.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "qwen-cloud" || snap.Plan.String() != "Standard" || snap.Status != "ok" {
		t.Fatalf("快照概览不正确: %+v", snap)
	}
	if len(snap.Windows) != 3 {
		t.Fatalf("应有三个窗口: %+v", snap.Windows)
	}
	if snap.Windows[0].Percent != 3 || snap.Windows[0].Detail.String() != "150 / 5000 credits used" {
		t.Fatalf("5 小时窗口不正确: %+v", snap.Windows[0])
	}
	if snap.Windows[0].ResetAt != formatFlexTime("1700003600000") {
		t.Fatalf("毫秒重置时间不正确: %s", snap.Windows[0].ResetAt)
	}
	if snap.Windows[1].Percent != 1 || snap.Windows[1].Detail.String() != "500 / 50000 credits used" {
		t.Fatalf("每周窗口不正确: %+v", snap.Windows[1])
	}
	if snap.Windows[2].Percent != 50 || snap.Windows[2].Detail.String() != "50000 / 100000 credits used" {
		t.Fatalf("月度窗口不正确: %+v", snap.Windows[2])
	}
}

func TestQwenCloudUserInfoFallbackAndTimeFormats(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/billing/subscription/token-plan-individual":
			_, _ = w.Write([]byte(`<html><body>dashboard without token</body></html>`))
		case r.URL.Path == "/tool/user/info.json":
			_, _ = w.Write([]byte(`{"data":{"secToken":"info-token"}}`))
		case r.URL.Path == "/data/api.json":
			if err := r.ParseForm(); err != nil {
				t.Errorf("解析表单失败: %v", err)
				return
			}
			if r.Form.Get("sec_token") != "info-token" {
				t.Errorf("未使用 user-info 的 sec_token: %q", r.Form.Get("sec_token"))
			}
			_, _ = w.Write([]byte(`{"data":{"per5HourPercentage":0.2,"per5HourResetTime":1700086400,"per1WeekPercentage":0.4,"per1WeekResetTime":"2026-07-01T00:00:00Z"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	snap, err := queryQwenCloud(&QueryContext{Account: &Account{Key: "login_aliyunid_ticket=t"}}, qwenCloudOptions{
		dashboardBase: server.URL,
		dataBase:      server.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 2 {
		t.Fatalf("应有两个窗口: %+v", snap.Windows)
	}
	if snap.Windows[0].Percent != 20 || snap.Windows[0].ResetAt != formatFlexTime("1700086400") {
		t.Fatalf("秒级时间不正确: %+v", snap.Windows[0])
	}
	if snap.Windows[1].Percent != 40 || snap.Windows[1].ResetAt != formatFlexTime("2026-07-01T00:00:00Z") {
		t.Fatalf("ISO 时间不正确: %+v", snap.Windows[1])
	}
}

func TestQwenCloudAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`<script>sec_token = "token";</script>`))
	}))
	defer server.Close()

	_, err := queryQwenCloud(&QueryContext{Account: &Account{Key: "login_aliyunid_ticket=secret-ticket"}}, qwenCloudOptions{
		dashboardBase: server.URL,
		dataBase:      server.URL,
	})
	if err == nil || !strings.Contains(err.Error(), "已失效") {
		t.Fatalf("401 应报 Cookie 失效，实际: %v", err)
	}
	if strings.Contains(err.Error(), "secret-ticket") {
		t.Fatalf("错误信息不应包含 Cookie: %v", err)
	}
}

func TestQwenCloudEmptyUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"data":{"other":1}}`))
			return
		}
		_, _ = w.Write([]byte(`<script>sec_token = "token";</script>`))
	}))
	defer server.Close()

	_, err := queryQwenCloud(&QueryContext{Account: &Account{Key: "login_aliyunid_ticket=t"}}, qwenCloudOptions{
		dashboardBase: server.URL,
		dataBase:      server.URL,
	})
	if err == nil || !strings.Contains(err.Error(), "未取到额度") {
		t.Fatalf("空窗口应报未取到额度，实际: %v", err)
	}
}

func TestQwenCloudIncompleteCookieSendsNoRequest(t *testing.T) {
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		http.NotFound(w, r)
	}))
	defer server.Close()

	_, err := queryQwenCloud(&QueryContext{Account: &Account{Key: "foo=bar"}}, qwenCloudOptions{
		dashboardBase: server.URL,
		dataBase:      server.URL,
	})
	if err == nil || !strings.Contains(err.Error(), "不完整") {
		t.Fatalf("缺少登录票据应报 Cookie 不完整，实际: %v", err)
	}
	if got := atomic.LoadInt32(&requests); got != 0 {
		t.Fatalf("Cookie 不完整时不应发请求，实际 %d 次", got)
	}
}

func TestQwenCloudLoginPageStopsEarly(t *testing.T) {
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		_, _ = w.Write([]byte(`<html><a href="https://signin.aliyun.com/login">Sign in</a></html>`))
	}))
	defer server.Close()

	_, err := queryQwenCloud(&QueryContext{Account: &Account{Key: "login_aliyunid_ticket=expired"}}, qwenCloudOptions{
		dashboardBase: server.URL,
		dataBase:      server.URL,
	})
	if err == nil || !strings.Contains(err.Error(), "已失效") {
		t.Fatalf("登录页应报 Cookie 失效，实际: %v", err)
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("命中登录页后不应继续请求，实际 %d 次", got)
	}
}
