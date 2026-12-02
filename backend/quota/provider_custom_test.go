package quota

import (
	"fmt"
	"net/http"
	"net/http/httptest"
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
