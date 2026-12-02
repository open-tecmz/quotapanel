package quota

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWarpMapping(t *testing.T) {
	if got := (warpProvider{}).Info().ID; got != "warp" {
		t.Fatalf("provider ID = %q", got)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/graphql/v2" || r.URL.Query().Get("op") != "GetRequestLimitInfo" {
			t.Errorf("请求不正确: %s %s?%s", r.Method, r.URL.Path, r.URL.RawQuery)
		}
		for _, header := range []string{"Authorization", "x-warp-client-id", "x-warp-os-category", "x-warp-os-name", "x-warp-os-version", "User-Agent"} {
			if r.Header.Get(header) == "" {
				t.Errorf("缺少请求头 %s", header)
			}
		}
		if r.Header.Get("Authorization") != "Bearer warp-key" || r.Header.Get("User-Agent") != "Warp/1.0" {
			t.Errorf("认证或 UA 不正确: %s / %s", r.Header.Get("Authorization"), r.Header.Get("User-Agent"))
		}
		_, _ = w.Write([]byte(`{
			"data": {
				"user": {
					"__typename": "UserOutput",
					"user": {
						"requestLimitInfo": {
							"isUnlimited": false,
							"nextRefreshTime": "2026-02-28T19:16:33.462988Z",
							"requestLimit": 1500,
							"requestsUsedSinceLastRefresh": 5
						},
						"bonusGrants": [
							{"requestCreditsGranted":20,"requestCreditsRemaining":10,"expiration":"2026-03-01T10:00:00Z"}
						],
						"workspaces": [
							{"bonusGrantsInfo":{"grants":[
								{"requestCreditsGranted":"15","requestCreditsRemaining":"5","expiration":"2026-03-15T10:00:00Z"}
							]}}
						]
					}
				}
			}
		}`))
	}))
	defer server.Close()

	snap, err := queryWarp(&QueryContext{Account: &Account{Key: "warp-key"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "warp" || snap.Status != "ok" || len(snap.Windows) != 1 {
		t.Fatalf("Warp 映射不正确: %+v", snap)
	}
	w := snap.Windows[0]
	if w.Key != "monthly" || math.Abs(w.Percent-5.0/1500.0*100) > 1e-9 || w.Detail.String() != "5 / 1500" {
		t.Fatalf("请求额度窗口不正确: %+v", w)
	}
	if w.ResetAt != formatFlexTime("2026-02-28T19:16:33.462988Z") {
		t.Fatalf("ISO 重置时间解析不正确: %+v", w)
	}
	if len(snap.Stats) != 1 || snap.Stats[0].Value.String() != "剩余 15 / 35" {
		t.Fatalf("赠送额度统计不正确: %+v", snap.Stats)
	}
}

func TestWarpAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := queryWarp(&QueryContext{Account: &Account{Key: "bad"}}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "Key 无效") {
		t.Fatalf("401 应报 Key 无效，实际: %v", err)
	}
	if strings.Contains(err.Error(), "bad") {
		t.Fatalf("错误信息不应包含 Key: %v", err)
	}
}

func TestWarpGraphQLErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errors":[{"message":"Unauthorized"}]}`))
	}))
	defer server.Close()

	_, err := queryWarp(&QueryContext{Account: &Account{Key: "k"}}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "Key 无效") {
		t.Fatalf("GraphQL 鉴权错误应报 Key 无效，实际: %v", err)
	}
}

func TestWarpEmptyWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"user":{"__typename":"UserOutput","user":{"requestLimitInfo":{"isUnlimited":false,"requestLimit":0,"requestsUsedSinceLastRefresh":0}}}}}`))
	}))
	defer server.Close()

	if _, err := queryWarp(&QueryContext{Account: &Account{Key: "k"}}, server.URL); err == nil {
		t.Fatal("请求上限为 0 且无赠送额度时应返回错误")
	}
}

func TestProviderExpansionRegistration(t *testing.T) {
	for _, id := range []string{"clinepass", "synthetic", "devpass", "codebuff", "warp"} {
		provider, ok := GetProvider(id)
		if !ok {
			t.Fatalf("缺少供应商适配器: %s", id)
		}
		if provider.Info().ID != id {
			t.Fatalf("供应商 ID 不一致: %s != %s", provider.Info().ID, id)
		}
	}
}
