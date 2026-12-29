package quota

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type deftrouterRoundTrip func(*http.Request) (*http.Response, error)

func (rt deftrouterRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return rt(req) }

func TestDeftrouterCredits(t *testing.T) {
	p, ok := GetProvider("deftrouter")
	if !ok || p.Info().Mode != ModeAPI {
		t.Fatal("missing API provider")
	}
	original := httpClient
	t.Cleanup(func() { httpClient = original })
	for _, tc := range []struct{ name, body, available, key, wallet, status string }{
		{"key cap", `12.5,"key_remaining_credits":12.5,"wallet_credits":50`, "12.5", "12.5", "50", "ok"},
		{"wallet lower", `4.125,"key_remaining_credits":12.5,"wallet_credits":4.125`, "4.125", "12.5", "4.125", "ok"},
		{"spent", `0,"key_remaining_credits":0,"wallet_credits":50`, "0", "0", "50", "exceeded"},
		{"unlimited", `0.00002,"key_remaining_credits":null,"key_unlimited":true,"wallet_credits":0.00002`, "0.00002", "", "0.00002", "ok"},
		{"private", `null,"key_remaining_credits":8,"wallet_credits":null`, "", "8", "", "ok"},
		{"private unlimited", `null,"key_remaining_credits":null,"key_unlimited":true,"wallet_credits":null`, "", "", "", "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"object":"balance","key_used_credits":2,"available_credits":` + tc.body + `}`
			calls := 0
			httpClient = &http.Client{Transport: deftrouterRoundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "GET" || r.URL.String() != "https://api.deftrouter.com/v1/balance" || r.Header.Get("Authorization") != "Bearer test" {
					t.Fatal("unexpected balance request")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			s, err := p.Query(&QueryContext{Account: &Account{Key: " test "}})
			if err != nil || calls != 1 || s.Status != tc.status {
				t.Fatalf("snapshot=%+v calls=%d error=%v", s, calls, err)
			}
			values := map[string]string{}
			for _, stat := range append(s.Balances, s.Stats...) {
				values[stat.Label.Key] = stat.Value.Literal
			}
			for k, want := range map[string]string{"available-balance": tc.available, "wallet-balance": tc.wallet, "key-remaining": tc.key, "total-usage": "2"} {
				if want != "" {
					want += " Credits"
				}
				if got := values["quota.field."+k]; got != want {
					t.Errorf("%s: got %q, want %q", k, got, want)
				}
			}
			if (s.Summary.Key == "quota.field.no-usage-limit") != strings.Contains(tc.body, "true") {
				t.Error("key limit state")
			}
		})
	}
}

func TestDeftrouterRequestFailures(t *testing.T) {
	p, ok := GetProvider("deftrouter")
	if !ok {
		t.Fatal("provider missing")
	}
	original := httpClient
	t.Cleanup(func() { httpClient = original })
	for _, status := range []int{200, 302, 401, 503} {
		calls := 0
		httpClient = &http.Client{Transport: deftrouterRoundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://example.org/"}}, Body: io.NopCloser(strings.NewReader(`{"error":"sensitive response"}`))}, nil
		})}
		if _, err := p.Query(&QueryContext{Account: &Account{Key: " "}}); err == nil || calls != 0 {
			t.Fatal("empty key sent")
		}
		_, err := p.Query(&QueryContext{Account: &Account{Key: "test"}})
		if err == nil || strings.Contains(err.Error(), "sensitive response") || calls != 1 {
			t.Errorf("status=%d calls=%d error=%v", status, calls, err)
		}
	}
}
