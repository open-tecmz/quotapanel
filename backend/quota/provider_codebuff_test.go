package quota

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCodebuffMapping(t *testing.T) {
	if got := (codebuffProvider{}).Info().ID; got != "codebuff" {
		t.Fatalf("provider ID = %q", got)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cb-key" {
			t.Errorf("认证头不正确: %s", r.Header.Get("Authorization"))
		}
		switch r.URL.Path {
		case "/api/v1/usage":
			if r.Method != http.MethodPost {
				t.Errorf("usage 应为 POST: %s", r.Method)
			}
			body, _ := io.ReadAll(r.Body)
			var payload map[string]string
			if err := json.Unmarshal(body, &payload); err != nil || payload["fingerprintId"] != "quotapanel" {
				t.Errorf("请求体不正确: %s", string(body))
			}
			_, _ = w.Write([]byte(`{"usage":25,"quota":100,"remainingBalance":75,"next_quota_reset":1780329600}`))
		case "/api/user/subscription":
			_, _ = w.Write([]byte(`{"subscription":{"displayName":"Pro"},"rateLimit":{"weeklyUsed":5,"weeklyLimit":50,"weeklyResetsAt":"2026-10-01T12:00:00Z"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	snap, err := queryCodebuff(&QueryContext{Account: &Account{Key: "cb-key"}}, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "codebuff" || snap.Plan.String() != "Pro" || len(snap.Windows) != 2 {
		t.Fatalf("Codebuff 映射不正确: %+v", snap)
	}
	credits := snap.Windows[0]
	if credits.Key != "credits" || credits.Percent != 25 || credits.Detail.String() != "25 / 100" {
		t.Fatalf("积分窗口不正确: %+v", credits)
	}
	if credits.ResetAt != formatFlexTime("1780329600") {
		t.Fatalf("秒级重置时间解析不正确: %+v", credits)
	}
	weekly := snap.Windows[1]
	if weekly.Key != "weekly" || weekly.Percent != 10 || weekly.ResetAt != formatFlexTime("2026-10-01T12:00:00Z") {
		t.Fatalf("每周窗口不正确: %+v", weekly)
	}
}

func TestCodebuffAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := queryCodebuff(&QueryContext{Account: &Account{Key: "bad"}}, server.URL)
	if err == nil || !strings.Contains(err.Error(), "无效") {
		t.Fatalf("401 应报 Token 无效，实际: %v", err)
	}
	if strings.Contains(err.Error(), "bad") {
		t.Fatalf("错误信息不应包含 Token: %v", err)
	}
}

func TestCodebuffEmptyWindows(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v1/usage") {
			_, _ = w.Write([]byte(`{"usage":0,"quota":0}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	if _, err := queryCodebuff(&QueryContext{Account: &Account{Key: "k"}}, server.URL); err == nil {
		t.Fatal("配额为 0 时应返回错误而不是 0% 快照")
	}
}
