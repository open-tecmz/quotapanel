package quota

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInfronBalance(t *testing.T) {
	p, ok := GetProvider("infron")
	if !ok || p.Info().Mode != ModeAPI || p.Info().Name != "Infron" {
		t.Fatal("Infron 未注册为 API 供应商")
	}
	for _, tc := range []struct{ amount, status string }{
		{"12.345678", "ok"}, {"0.000001", "ok"}, {"0", "exceeded"}, {"-0.25", "exceeded"},
	} {
		t.Run(tc.amount, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.RequestURI != "/v1/balance" || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("余额请求方法、路径或认证头不正确")
				}
				fmt.Fprintf(w, `{"account_name":"private-name","credit_balance":%s}`, tc.amount)
			}))
			defer server.Close()
			snap, err := queryInfron(&QueryContext{Account: &Account{Key: " fixture "}}, server.URL)
			if err != nil {
				t.Fatal(err)
			}
			if snap.Provider != "infron" || snap.AccountName != "" || snap.Status != tc.status || snap.UpdatedAt.IsZero() || len(snap.Windows) != 0 || len(snap.Balances) != 1 || snap.Balances[0].Value.String() != tc.amount {
				t.Fatal("余额、账号隐私或状态映射不正确")
			}
		})
	}
}

func TestInfronUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		body string
	}{
		{"missing", 200, `{"account_name":"private-name"}`},
		{"null", 200, `{"credit_balance":null}`},
		{"wrong type", 200, `{"credit_balance":"0"}`},
		{"rejected", 401, `{"error":"private-name"}`},
		{"forbidden", 403, `{"error":"private-name"}`},
		{"failed", 500, `{"credit_balance":0,"error":"private-name"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.code)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			snap, err := queryInfron(&QueryContext{Account: &Account{Key: "fixture"}}, server.URL)
			if snap != nil || err == nil || strings.Contains(err.Error(), "private-name") || strings.Contains(err.Error(), "fixture") {
				t.Fatal("不可用余额应返回错误且不包含账号信息")
			}
			if tc.code == 401 || tc.code == 403 {
				if err.Error() != T("error.infron.invalid-key") {
					t.Fatal("应提示核实推理 API Key")
				}
			}
		})
	}
}
