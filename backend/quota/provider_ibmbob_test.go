package quota

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestIBMBobAggregatesTeams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Apikey fixture-key" {
			t.Errorf("Authorization 不正确: %q", got)
		}
		switch r.URL.Path {
		case "/admin/v1/profile":
			_, _ = w.Write([]byte(`{
				"instances": [
					{
						"instance_id": "instance-one",
						"name": "Personal",
						"user_id": "user-one",
						"plan_name": "Pro+",
						"refresh_at": 1788220800,
						"region_domain": "us-east.bob.ibm.com",
						"teams": [{"id": "team-one", "name": "Solo", "budget_limit": 40}]
					},
					{
						"instance_id": "instance-two",
						"instance_name": "Work",
						"user_id": "user-two",
						"plan_name": "Enterprise",
						"refresh_at": "2026-08-01T00:00:00Z",
						"region_domain": "eu-de.bob.ibm.com",
						"teams": [{"id": "team-two", "name": "Platform", "budget_limit": 160}]
					}
				]
			}`))
		case "/admin/v1/teams/team-one/users/user-one":
			if r.Header.Get("x-instance-id") != "instance-one" || r.Header.Get("x-team-id") != "team-one" {
				t.Errorf("team-one 请求头不正确: %v", r.Header)
			}
			_, _ = w.Write([]byte(`{"usage":10}`))
		case "/admin/v1/teams/team-two/users/user-two":
			if r.Header.Get("x-instance-id") != "instance-two" || r.Header.Get("x-team-id") != "team-two" {
				t.Errorf("team-two 请求头不正确: %v", r.Header)
			}
			_, _ = w.Write([]byte(`{"usage":25}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	snap, err := queryIBMBob(&QueryContext{Account: &Account{Key: "fixture-key"}}, ibmBobOptions{
		profileBase:  server.URL,
		regionalBase: func(string) (string, error) { return server.URL, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "ibmbob" || snap.Plan.String() != "Enterprise, Pro+" || snap.Status != "ok" {
		t.Fatalf("快照概览不正确: %+v", snap)
	}
	if len(snap.Windows) != 1 {
		t.Fatalf("应有一个月度窗口: %+v", snap.Windows)
	}
	window := snap.Windows[0]
	if window.Key != "monthly" || window.Percent != 17.5 || window.Detail.String() != "35 / 200 Bobcoins" {
		t.Fatalf("月度窗口不正确: %+v", window)
	}
	if window.ResetAt != formatFlexTime("2026-08-01T00:00:00Z") {
		t.Fatalf("重置时间应取最小值: %s", window.ResetAt)
	}
	if len(snap.Stats) != 2 {
		t.Fatalf("应有两条 team 统计: %+v", snap.Stats)
	}
	if snap.Stats[0].Label.String() != "Personal · Solo" || snap.Stats[0].Value.String() != "10 / 40 Bobcoins" {
		t.Fatalf("team-one 统计不正确: %+v", snap.Stats[0])
	}
	if snap.Stats[1].Label.String() != "Work · Platform" || snap.Stats[1].Value.String() != "25 / 160 Bobcoins" {
		t.Fatalf("team-two 统计不正确: %+v", snap.Stats[1])
	}
}

func TestIBMBobJWTAuth(t *testing.T) {
	token := "header.eyJzdWIiOiJ1c2VyIn0.signature"
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		if r.URL.Path == "/admin/v1/profile" {
			_, _ = w.Write([]byte(`{"instances":[{"instance_id":"i","user_id":"u","region_domain":"us-east.bob.ibm.com","teams":[{"id":"t"}]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"usage":4,"budget_limit":8}`))
	}))
	defer server.Close()

	if _, err := queryIBMBob(&QueryContext{Account: &Account{Key: token}}, ibmBobOptions{
		profileBase:  server.URL,
		regionalBase: func(string) (string, error) { return server.URL, nil },
	}); err != nil {
		t.Fatal(err)
	}
	if authorization != "Bearer "+token {
		t.Fatalf("JWT 应使用 Bearer: %q", authorization)
	}
}

func TestIBMBobAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := queryIBMBob(&QueryContext{Account: &Account{Key: "secret-key"}}, ibmBobOptions{profileBase: server.URL})
	if err == nil || !strings.Contains(err.Error(), "Key 无效") {
		t.Fatalf("401 应报 Key 无效，实际: %v", err)
	}
	if strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("错误信息不应包含 Key: %v", err)
	}
}

func TestIBMBobNoSubscription(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"instances":[]}`))
	}))
	defer server.Close()

	_, err := queryIBMBob(&QueryContext{Account: &Account{Key: "key"}}, ibmBobOptions{profileBase: server.URL})
	if err == nil || !strings.Contains(err.Error(), "未返回订阅") {
		t.Fatalf("空实例应报未返回订阅，实际: %v", err)
	}
}

func TestIBMBobMissingLimitShowsUsageOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/v1/profile" {
			_, _ = w.Write([]byte(`{"instances":[{"instance_id":"i","user_id":"u","region_domain":"us-east.bob.ibm.com","teams":[{"id":"t","name":"Solo"}]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"usage":5}`))
	}))
	defer server.Close()

	snap, err := queryIBMBob(&QueryContext{Account: &Account{Key: "key"}}, ibmBobOptions{
		profileBase:  server.URL,
		regionalBase: func(string) (string, error) { return server.URL, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Windows[0].Percent != 0 || snap.Windows[0].Detail.String() != "5 Bobcoins 已用" {
		t.Fatalf("缺 limit 时应只展示用量: %+v", snap.Windows[0])
	}
}

func TestIBMBobRegionalBaseAddsAPIPrefix(t *testing.T) {
	cases := map[string]string{
		"us-east.bob.ibm.com":   "https://api.us-east.bob.ibm.com",
		"api.eu-de.bob.ibm.com": "https://api.eu-de.bob.ibm.com",
		"bob.ibm.com":           "https://api.bob.ibm.com",
	}
	for domain, want := range cases {
		got, err := ibmBobRegionalBase(domain)
		if err != nil {
			t.Fatalf("%s 应通过校验: %v", domain, err)
		}
		if got != want {
			t.Fatalf("%s 应解析为 %s，实际 %s", domain, want, got)
		}
	}
}

func TestIBMBobRejectsUntrustedRegionBeforeTeamRequest(t *testing.T) {
	domains := []string{
		"evil.example",
		"bob.ibm.com.evil.example",
		"x@evil.example",
		"evil.example/path",
		"evil.example?next=1",
		"evil.example#fragment",
		"us-east.bob.ibm.com:443",
		"evil.example/x.bob.ibm.com",
	}
	for _, domain := range domains {
		t.Run(domain, func(t *testing.T) {
			var requests int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&requests, 1)
				_, _ = fmt.Fprintf(w, `{"instances":[{"instance_id":"i","user_id":"u","region_domain":%q,"teams":[{"id":"t"}]}]}`, domain)
			}))
			defer server.Close()

			_, err := queryIBMBob(&QueryContext{Account: &Account{Key: "key"}}, ibmBobOptions{profileBase: server.URL})
			if err == nil || !strings.Contains(err.Error(), "region_domain") {
				t.Fatalf("非法 region_domain 应报错，实际: %v", err)
			}
			if got := atomic.LoadInt32(&requests); got != 1 {
				t.Fatalf("非法 region_domain 只应请求 profile，实际 %d 次", got)
			}
		})
	}
}
