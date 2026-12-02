package quota

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAntigravityInfoIsKeyOptional(t *testing.T) {
	info := (antigravityProvider{}).Info()
	if info.ID != "antigravity" || !info.KeyOptional || info.Mode != ModeAPI {
		t.Fatalf("Antigravity Info 不正确: %+v", info)
	}
}

func TestAntigravityQuotaSummaryMapping(t *testing.T) {
	credentialPath := writeAntigravityCredentialFile(t, `{"access_token":"access-1","refresh_token":"refresh-1","expiry":"2099-01-01T00:00:00Z"}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer access-1" {
			t.Errorf("认证头不正确: %s", got)
		}
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "antigravity/hub/2.9.1 ") {
			t.Errorf("User-Agent 不正确: %s", got)
		}
		switch r.URL.Path {
		case "/v1internal:loadCodeAssist":
			_, _ = w.Write([]byte(`{"currentTier":{"name":"Google AI Pro"},"cloudaicompanionProject":"project-1"}`))
		case "/v1internal:retrieveUserQuotaSummary":
			_, _ = w.Write([]byte(`{
				"response": {"groups": [{"buckets": [
					{"bucketId":"gemini-5h","remainingFraction":0.8,"resetTime":"2026-07-16T15:00:00Z"},
					{"bucketId":"gemini-weekly","remainingFraction":0.5,"resetTime":"2026-07-20T00:00:00Z"},
					{"bucketId":"3p-5h","remainingFraction":0.25,"resetTime":"2026-07-16T15:00:00Z"},
					{"bucketId":"3p-weekly","remainingFraction":1,"resetTime":"2026-07-20T00:00:00Z"},
					{"bucketId":"unknown","remainingFraction":0.1}
				]}]}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	snap, err := queryAntigravity(&QueryContext{Account: &Account{}}, antigravityTestOptions(server.URL, credentialPath))
	if err != nil {
		t.Fatal(err)
	}
	if snap.Provider != "antigravity" || snap.Plan.String() != "Pro" || snap.Status != "ok" {
		t.Fatalf("快照概览不正确: %+v", snap)
	}
	if len(snap.Windows) != 4 {
		t.Fatalf("应有 4 个窗口: %+v", snap.Windows)
	}
	want := []struct {
		key     string
		percent float64
	}{
		{"gemini-session", 20},
		{"gemini-weekly", 50},
		{"claude-session", 75},
		{"claude-weekly", 0},
	}
	for i, expected := range want {
		window := snap.Windows[i]
		if window.Key != expected.key || window.Percent != expected.percent {
			t.Fatalf("第 %d 个窗口不正确: %+v", i, window)
		}
	}
	if snap.Windows[0].ResetAt != formatFlexTime("2026-07-16T15:00:00Z") {
		t.Fatalf("ISO 重置时间解析不正确: %s", snap.Windows[0].ResetAt)
	}
}

func TestAntigravityAuthErrorDoesNotLeakToken(t *testing.T) {
	const token = "test-access-token"
	credentialPath := writeAntigravityCredentialFile(t, `{"access_token":"`+token+`"}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()

	_, err := queryAntigravity(&QueryContext{Account: &Account{}}, antigravityTestOptions(server.URL, credentialPath))
	if err == nil || !strings.Contains(err.Error(), "登录已过期") {
		t.Fatalf("401 应报登录过期，实际: %v", err)
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("错误信息不应包含 access token: %v", err)
	}
}

func TestAntigravityEmptyWindows(t *testing.T) {
	credentialPath := writeAntigravityCredentialFile(t, `{"access_token":"access-1","expiry":"2099-01-01T00:00:00Z"}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	if _, err := queryAntigravity(&QueryContext{Account: &Account{}}, antigravityTestOptions(server.URL, credentialPath)); err == nil {
		t.Fatal("空窗口应返回错误")
	}
}

func TestAntigravityUnonboardedPlaceholderIsRejected(t *testing.T) {
	credentialPath := writeAntigravityCredentialFile(t, `{"access_token":"access-1","expiry":"2099-01-01T00:00:00Z"}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1internal:loadCodeAssist":
			_, _ = w.Write([]byte(`{"ineligibleTiers":[{"reasonCode":"GOOGLE_TOS_NOT_SUPPORTED_BY_CLIENT"}]}`))
		default:
			// 错误 client 的占位数据：所有 bucket 都 100% 剩余。
			_, _ = w.Write([]byte(`{"response":{"groups":[{"buckets":[
				{"bucketId":"gemini-5h","remainingFraction":1},
				{"bucketId":"gemini-weekly","remainingFraction":1}
			]}]}}`))
		}
	}))
	defer server.Close()

	_, err := queryAntigravity(&QueryContext{Account: &Account{}}, antigravityTestOptions(server.URL, credentialPath))
	if err == nil || !strings.Contains(err.Error(), "重新登录 Antigravity") {
		t.Fatalf("未 onboard 的占位数据必须报错，实际: %v", err)
	}
}

func TestAntigravityRefreshesExpiredToken(t *testing.T) {
	credentialPath := writeAntigravityCredentialFile(t, `{"access_token":"old-token","refresh_token":"refresh-1","expiry":"2020-01-01T00:00:00Z"}`)
	cacheDir := t.TempDir()
	previousCacheDir := antigravityCacheDirectory()
	SetCacheDir(cacheDir)
	t.Cleanup(func() { SetCacheDir(previousCacheDir) })

	var mu sync.Mutex
	var refreshCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			mu.Lock()
			refreshCalls++
			mu.Unlock()
			if err := r.ParseForm(); err != nil {
				t.Errorf("刷新表单解析失败: %v", err)
			}
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-1" {
				t.Errorf("刷新表单不正确: %v", r.Form)
			}
			if r.Form.Get("client_id") == "" || r.Form.Get("client_secret") == "" {
				t.Errorf("刷新请求缺少 client 信息")
			}
			_, _ = w.Write([]byte(`{"access_token":"fresh-token","expires_in":3600}`))
		case "/v1internal:loadCodeAssist":
			if got := r.Header.Get("Authorization"); got != "Bearer fresh-token" {
				t.Errorf("刷新后应使用新 token，实际: %s", got)
			}
			_, _ = w.Write([]byte(`{"currentTier":{"name":"Free"},"cloudaicompanionProject":"project-1"}`))
		case "/v1internal:retrieveUserQuotaSummary":
			_, _ = w.Write([]byte(`{"response":{"groups":[{"buckets":[{"bucketId":"gemini-5h","remainingFraction":0.9,"resetTime":"2026-07-16T15:00:00Z"}]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	snap, err := queryAntigravity(&QueryContext{Account: &Account{}}, antigravityTestOptions(server.URL, credentialPath))
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Windows) != 1 || snap.Windows[0].Percent != 10 {
		t.Fatalf("刷新后的额度不正确: %+v", snap)
	}
	mu.Lock()
	calls := refreshCalls
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("应只刷新一次，实际 %d 次", calls)
	}
	if cached := antigravityCacheLoad(cacheDir, "refresh-1", time.Now()); cached != "fresh-token" {
		t.Fatalf("刷新结果未写入缓存: %q", cached)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("缓存目录内容不正确: %v %v", entries, err)
	}
	info, err := entries[0].Info()
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("缓存文件权限应为 0600: %v %v", info, err)
	}
}

func TestAntigravityUnexpiredTokenSkipsRefresh(t *testing.T) {
	credentialPath := writeAntigravityCredentialFile(t, `{"access_token":"access-1","refresh_token":"refresh-1","expiry":"2099-01-01T00:00:00Z"}`)
	cacheDir := t.TempDir()
	previousCacheDir := antigravityCacheDirectory()
	SetCacheDir(cacheDir)
	t.Cleanup(func() { SetCacheDir(previousCacheDir) })

	var mu sync.Mutex
	refreshCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			mu.Lock()
			refreshCalls++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"access_token":"fresh-token","expires_in":3600}`))
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer access-1" {
			t.Errorf("未过期时不应刷新，认证头: %s", got)
		}
		if r.URL.Path == "/v1internal:loadCodeAssist" {
			_, _ = w.Write([]byte(`{"currentTier":{"name":"Pro"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"response":{"groups":[{"buckets":[{"bucketId":"gemini-5h","remainingFraction":0.9}]}]}}`))
	}))
	defer server.Close()

	if _, err := queryAntigravity(&QueryContext{Account: &Account{}}, antigravityTestOptions(server.URL, credentialPath)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	calls := refreshCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("token 未过期时不应刷新，实际 %d 次", calls)
	}
}

func TestAntigravityCredentialParsing(t *testing.T) {
	keyringJSON := `{"token":{"access_token":"keyring-access-token","refresh_token":"keyring-refresh-token","expiry":"2026-07-12T10:00:00Z"}}`
	keyring := "go-keyring-base64:" + base64.StdEncoding.EncodeToString([]byte(keyringJSON))

	cases := []struct {
		name        string
		raw         string
		accessToken string
		refresh     string
		wantError   bool
		expiryCheck bool
	}{
		{name: "nested json", raw: `{"token":{"access_token":"a","refresh_token":"r","expiry":"2026-07-12T10:00:00Z"}}`, accessToken: "a", refresh: "r", expiryCheck: true},
		{name: "go keyring", raw: keyring, accessToken: "keyring-access-token", refresh: "keyring-refresh-token"},
		{name: "json string", raw: `"quoted-token"`, accessToken: "quoted-token"},
		{name: "bearer raw", raw: "Bearer bearer-token", accessToken: "bearer-token"},
		{name: "plain raw", raw: "raw-token", accessToken: "raw-token"},
		{name: "expiry ms", raw: `{"access_token":"a","expiry_date":1770000000000}`, accessToken: "a", expiryCheck: true},
		{name: "expires at seconds", raw: `{"access_token":"a","expires_at":1770000000}`, accessToken: "a", expiryCheck: true},
		{name: "structured without token", raw: `{"account":{}}`, wantError: true},
		{name: "broken keyring", raw: "go-keyring-base64:not-base64!", wantError: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			creds, ok := parseAntigravityCredential(tc.raw)
			if tc.wantError {
				if ok {
					t.Fatalf("应解析失败: %+v", creds)
				}
				return
			}
			if !ok {
				t.Fatal("应解析成功")
			}
			if creds.AccessToken != tc.accessToken || creds.RefreshToken != tc.refresh {
				t.Fatalf("解析结果不正确: %+v", creds)
			}
			if tc.expiryCheck && creds.Expiry.IsZero() {
				t.Fatalf("expiry 未解析: %+v", creds)
			}
		})
	}
}

func TestAntigravityCredentialFileOrderAndKeyFallback(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	if err := os.WriteFile(first, []byte(`{"account":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte(`{"access_token":"from-file"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	creds, err := loadAntigravityCredentials("", []string{first, second})
	if err != nil || creds.AccessToken != "from-file" {
		t.Fatalf("应按顺序读取本机文件: %+v %v", creds, err)
	}

	creds, err = loadAntigravityCredentials("pasted-token", []string{first})
	if err != nil || creds.AccessToken != "pasted-token" {
		t.Fatalf("Key 应优先: %+v %v", creds, err)
	}

	if _, err := loadAntigravityCredentials("", []string{filepath.Join(dir, "missing")}); err == nil || !strings.Contains(err.Error(), "未找到本机") {
		t.Fatalf("文件全不存在时应报未找到，实际: %v", err)
	}
}

func TestAntigravityModelFallbackUsesWorstRemaining(t *testing.T) {
	raw := []byte(`{"models":{
		"gemini-pro":{"displayName":"Gemini 3 Pro","quotaInfo":{"remainingFraction":0.6,"resetTime":"2026-07-16T15:00:00Z"}},
		"gemini-flash":{"displayName":"Gemini 3 Flash","quotaInfo":{"remainingFraction":0.9}},
		"claude-sonnet":{"displayName":"Claude Sonnet","quotaInfo":{"remainingFraction":0.3}},
		"internal":{"displayName":"Claude Internal","isInternal":true,"quotaInfo":{"remainingFraction":0.1}},
		"blacklisted":{"model":"MODEL_GOOGLE_GEMINI_2_5_PRO","displayName":"Gemini 2.5 Pro","quotaInfo":{"remainingFraction":0.01}}
	}}`)
	windows := antigravityLegacyWindows(antigravityParseCloudModels(raw))
	if len(windows) != 2 {
		t.Fatalf("应聚合出两个窗口: %+v", windows)
	}
	if windows[0].Key != "gemini-session" || windows[0].Percent != 40 {
		t.Fatalf("Gemini 窗口应取最差模型: %+v", windows[0])
	}
	if windows[1].Key != "claude-session" || windows[1].Percent != 70 {
		t.Fatalf("Claude 窗口应取最差模型: %+v", windows[1])
	}
}

func writeAntigravityCredentialFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "antigravity-oauth-token")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func antigravityTestOptions(serverURL, credentialPath string) antigravityOptions {
	return antigravityOptions{
		dailyBase:       serverURL,
		cloudBase:       serverURL,
		tokenURL:        serverURL + "/token",
		credentialPaths: []string{credentialPath},
		httpClient:      &http.Client{Timeout: 5 * time.Second},
	}
}

func TestAntigravityCodeAssistProjectObject(t *testing.T) {
	value, err := antigravityParseCodeAssist([]byte(`{"paidTier":{"name":"Google AI Ultra"},"currentTier":{},"cloudaicompanionProject":{"id":"project-object"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if value.Plan != "Ultra" || value.Project != "project-object" || value.Rejects {
		t.Fatalf("code assist 解析不正确: %+v", value)
	}
}

func TestAntigravityCacheBindsToRefreshToken(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	antigravityCacheStore(dir, "access-a", 3600, "refresh-a", now)
	if got := antigravityCacheLoad(dir, "refresh-a", now); got != "access-a" {
		t.Fatalf("缓存应命中: %q", got)
	}
	if got := antigravityCacheLoad(dir, "refresh-b", now); got != "" {
		t.Fatalf("不同 refresh token 不应命中: %q", got)
	}
	if got := antigravityCacheLoad(dir, "refresh-a", now.Add(3600*time.Second)); got != "" {
		t.Fatalf("过期缓存不应命中: %q", got)
	}

	var cached antigravityCachedToken
	data, err := os.ReadFile(filepath.Join(dir, "antigravity-"+antigravityRefreshFingerprint("refresh-a")+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &cached); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "refresh-a") {
		t.Fatal("缓存文件不应包含 refresh token 明文")
	}
}
