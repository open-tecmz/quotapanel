package quota

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCustomConfigParsing(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantURL string
		wantErr bool
	}{
		{"минимальный GET bearer", `{"url":"api.example.com/v1/credits","token":"sk"}`, "https://api.example.com/v1/credits", false},
		{"дефолты не заданы", `{"url":"https://a.b/c","auth":"none"}`, "https://a.b/c", false},
		{"POST допустим", `{"url":"https://a.b","method":"post","auth":"none"}`, "https://a.b", false},
		{"пустой ключ", ``, "", true},
		{"не JSON", `url=https://a.b`, "", true},
		{"нет url", `{"token":"sk"}`, "", true},
		{"плохой метод", `{"url":"https://a.b","method":"PUT"}`, "", true},
		{"плохая авторизация", `{"url":"https://a.b","auth":"magic"}`, "", true},
		{"токен обязателен", `{"url":"https://a.b","auth":"bearer"}`, "", true},
		{"none без токена допустим", `{"url":"https://a.b","auth":"none"}`, "https://a.b", false},
	}
	for _, c := range cases {
		cfg, err := parseCustomConfig(c.raw)
		if c.wantErr {
			if err == nil {
				t.Errorf("%s: ожидали ошибку, получили %+v", c.name, cfg)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: неожиданная ошибка %v", c.name, err)
			continue
		}
		if cfg.URL != c.wantURL {
			t.Errorf("%s: url = %q, ожидали %q", c.name, cfg.URL, c.wantURL)
		}
	}
}

func TestCustomConfigDefaults(t *testing.T) {
	cfg, err := parseCustomConfig(`{"url":"https://a.b","token":"sk","auth":"query"}`)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if cfg.Auth != "query" || cfg.QueryKey != "key" {
		t.Errorf("auth/query_key = %s/%s, ожидали query/key", cfg.Auth, cfg.QueryKey)
	}
	if cfg.UnitDivisor != 1 || cfg.Currency != "$" || cfg.Method != "GET" {
		t.Errorf("дефолты: divisor=%v currency=%q method=%q", cfg.UnitDivisor, cfg.Currency, cfg.Method)
	}
}

func TestResolveJSONPath(t *testing.T) {
	payload := map[string]interface{}{
		"data": map[string]interface{}{
			"items": []interface{}{
				map[string]interface{}{"total": 12.5},
			},
			"used": 3.0,
		},
	}
	if v, ok := resolveJSONPath(payload, "data.used"); !ok || v != 3.0 {
		t.Errorf("data.used = %v, %v", v, ok)
	}
	if v, ok := resolveJSONPath(payload, "data.items[0].total"); !ok || v != 12.5 {
		t.Errorf("data.items[0].total = %v, %v", v, ok)
	}
	if _, ok := resolveJSONPath(payload, "data.missing"); ok {
		t.Error("ожидали «не найдено» для data.missing")
	}
	if _, ok := resolveJSONPath(payload, "data.items[5].total"); ok {
		t.Error("ожидали «не найдено» для индекса за пределами массива")
	}
	if _, ok := resolveJSONPath(payload, ""); ok {
		t.Error("ожидали «не найдено» для пустого пути")
	}
}

func TestCustomQueryMapping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk_test" {
			t.Errorf("ожидали Bearer-заголовок, получили %q", r.Header.Get("Authorization"))
		}
		fmt.Fprint(w, `{"data":{"total_credits":100,"total_usage":42,"request_count":5,"cycle":{"used":9,"limit":12,"reset_at":"12-05 00:00"}}}`)
	}))
	defer server.Close()

	key := fmt.Sprintf(`{"url":%q,"auth":"bearer","token":"sk_test","currency":"$","unit_divisor":1,`+
		`"balances":[{"label":"Доступный баланс","path":"data.total_credits","subtract_path":"data.total_usage","format":"money"}],`+
		`"stats":[{"label":"Запросов","path":"data.request_count","format":"int"}],`+
		`"windows":[{"label":"Цикл","used_path":"data.cycle.used","limit_path":"data.cycle.limit","reset_path":"data.cycle.reset_at"}]}`,
		server.URL)

	snap, err := queryCustom(&QueryContext{Account: &Account{Key: key}}, key)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if snap.Status != "ok" {
		t.Errorf("status = %q, ожидали ok (75%% ниже порога 80)", snap.Status)
	}
	if len(snap.Balances) != 1 || snap.Balances[0].Value.String() != "$58.00" {
		t.Errorf("balances value = %q, ожидали $58.00", snap.Balances[0].Value.String())
	}
	if len(snap.Stats) != 1 || snap.Stats[0].Value.String() != "5" {
		t.Errorf("stats = %+v, ожидали 5", snap.Stats)
	}
	if len(snap.Windows) != 1 {
		t.Fatalf("windows = %+v, ожидали одно окно", snap.Windows)
	}
	w := snap.Windows[0]
	if w.Percent != 75 || w.Status != "ok" {
		t.Errorf("window percent/status = %v/%q, ожидали 75/ok", w.Percent, w.Status)
	}
	if w.Detail.String() != "$9.00 / $12.00" {
		t.Errorf("window detail = %q, ожидали \"$9.00 / $12.00\"", w.Detail.String())
	}
	if w.ResetAt != "12-05 00:00" {
		t.Errorf("window resetAt = %q", w.ResetAt)
	}
}

func TestCustomQueryUnitDivisor(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"quota":7645000,"used":1537339}`)
	}))
	defer server.Close()

	key := fmt.Sprintf(`{"url":%q,"auth":"none","unit_divisor":500000,`+
		`"balances":[{"label":"Доступный баланс","path":"quota","format":"money"}],`+
		`"stats":[{"label":"Израсходовано","path":"used","format":"money"}]}`, server.URL)

	snap, err := queryCustom(&QueryContext{Account: &Account{Key: key}}, key)
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if snap.Balances[0].Value.String() != "$15.29" {
		t.Errorf("balances = %q, ожидали $15.29", snap.Balances[0].Value.String())
	}
	if snap.Stats[0].Value.String() != "$3.07" {
		t.Errorf("stats = %q, ожидали $3.07", snap.Stats[0].Value.String())
	}
}

func TestCustomQueryMissingPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"unexpected":"shape"}`)
	}))
	defer server.Close()

	key := fmt.Sprintf(`{"url":%q,"auth":"none","balances":[{"label":"Баланс","path":"data.total"}]}`, server.URL)
	if _, err := queryCustom(&QueryContext{Account: &Account{Key: key}}, key); err == nil {
		t.Error("ожидали ошибку о ненайденном пути")
	}
}

func TestCustomKeyLabel(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"userinfo и query отбрасываются", `{"url":"https://user:pass@api.example.com:8443/v1/credits/?token=secret","auth":"none"}`, "api.example.com:8443/v1/credits"},
		{"только хост", `{"url":"https://api.example.com","auth":"none"}`, "api.example.com"},
		{"схема по умолчанию", `{"url":"api.example.com/v1/quota","auth":"none"}`, "api.example.com/v1/quota"},
		{"не JSON", `url=https://a.b`, ""},
		{"нет токена", `{"url":"https://a.b","auth":"bearer"}`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := customKeyLabel(c.raw); got != c.want {
				t.Fatalf("customKeyLabel = %q, ожидали %q", got, c.want)
			}
		})
	}
}

func TestMaskAccountKey(t *testing.T) {
	custom := `{"url":"https://user:pass@quota.example.com/v1/credits?token=secret","auth":"none"}`
	if got := maskAccountKey("custom", custom); got != "quota.example.com/v1/credits" {
		t.Fatalf("custom key masked = %q", got)
	}
	if got := maskAccountKey("custom", "not-json"); got != "Custom API" {
		t.Fatalf("invalid custom key masked = %q", got)
	}
	if got := maskAccountKey("deepseek", "user_1234567890abcdef"); got != maskKey("user_1234567890abcdef") {
		t.Fatalf("built-in provider mask changed: %q", got)
	}
}

func TestServiceTestCustomPreview(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":{"quota":100,"used_quota":40,"requests":7}}`)
	}))
	defer server.Close()

	key := fmt.Sprintf(`{"url":%q,"auth":"none","plan":"Test","balances":[{"label":"Balance","path":"data.quota","subtract_path":"data.used_quota","format":"money"}],`+
		`"stats":[{"label":"Requests","path":"data.requests","format":"int"}],`+
		`"windows":[{"label":"Cycle","used_path":"data.used_quota","limit_path":"data.quota"}]}`, server.URL)

	snap, err := NewService().TestCustom(key)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if snap.Plan.String() != "Test" {
		t.Errorf("plan = %q", snap.Plan.String())
	}
	if len(snap.Balances) != 1 || snap.Balances[0].Value.String() != "$60.00" {
		t.Errorf("balances = %+v", snap.Balances)
	}
	if len(snap.Stats) != 1 || snap.Stats[0].Value.String() != "7" {
		t.Errorf("stats = %+v", snap.Stats)
	}
	if len(snap.Windows) != 1 || snap.Windows[0].Percent != 40 {
		t.Errorf("windows = %+v", snap.Windows)
	}
}

func TestServiceTestCustomRejectsIncompleteConfig(t *testing.T) {
	s := NewService()
	if _, err := s.TestCustom(`{"url":"http://","auth":"none","stats":[{"label":"x","path":"a"}]}`); err == nil {
		t.Error("bad URL should fail")
	}
	if _, err := s.TestCustom(`{"url":"https://a.b","auth":"none"}`); err == nil {
		t.Error("config without mappings should fail")
	}
}

// TestTestCustomBadURLErrorRedactsCredentials 验证地址错误只保留 scheme / host：
// query token 与 userinfo 密码不会出现在「接口地址无效」的提示或日志里。
func TestTestCustomBadURLErrorRedactsCredentials(t *testing.T) {
	for _, raw := range []string{
		"https://hook-user:userinfo-pass-123@/v1/credits?token=query-pass-456",
		"ht tp://hook-user:userinfo-pass-123@example.com/v1?token=query-pass-456",
	} {
		key := fmt.Sprintf(`{"url":%q,"auth":"none","stats":[{"label":"n","path":"a"}]}`, raw)
		_, err := NewService().TestCustom(key)
		if err == nil {
			t.Fatalf("%s 应返回地址无效错误", raw)
		}
		for _, secret := range []string{"userinfo-pass-123", "query-pass-456"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("错误信息泄露了 %s: %v", secret, err)
			}
		}
	}
}

// TestCustomQueryErrorRedactsToken 验证 auth=query 的 token 不会随网络错误文本外泄。
func TestCustomQueryErrorRedactsToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	target := server.URL + "/v1/credits"
	server.Close()

	for _, method := range []string{"GET", "POST"} {
		key := fmt.Sprintf(`{"url":%q,"method":%q,"auth":"query","token":"super-secret-token","query_key":"key","stats":[{"label":"n","path":"a"}]}`, target, method)
		_, err := NewService().TestCustom(key)
		if err == nil {
			t.Fatalf("%s 连接失败应返回错误", method)
		}
		if strings.Contains(err.Error(), "super-secret-token") {
			t.Fatalf("%s 错误信息泄露了 token: %v", method, err)
		}
		if !strings.Contains(err.Error(), RedactURL(target)) {
			t.Fatalf("%s 错误信息应保留脱敏后的地址: %v", method, err)
		}
	}
}
