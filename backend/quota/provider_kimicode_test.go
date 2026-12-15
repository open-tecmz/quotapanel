package quota

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestKimiCodeWindowOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer coding-key" {
			t.Errorf("认证头不正确: %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"usage":{"limit":"100","used":"20","resetTime":"2026-12-21T16:40:00Z"},"limits":[{"window":{"duration":300,"timeUnit":"TIME_UNIT_MINUTE"},"detail":{"limit":"100","remaining":"30","resetTime":"2026-12-15T21:40:00Z"}}]}`))
	}))
	defer server.Close()

	snap, err := queryKimiCode(&QueryContext{Account: &Account{Key: "coding-key"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 2 {
		t.Fatalf("应返回 5 小时与每周两个窗口: %+v", snap.Windows)
	}
	if snap.Windows[0].Key != "window-0" || snap.Windows[0].Label.String() != "5 小时" || snap.Windows[1].Key != "weekly" || snap.Windows[1].Label.String() != "每周" {
		t.Fatalf("窗口顺序应为 5 小时在上、每周在下: %+v", snap.Windows)
	}
}
