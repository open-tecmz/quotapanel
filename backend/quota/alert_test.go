package quota

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func alertTestOptions() AlertOptions {
	return NormalizeAlertOptions(AlertOptions{Enabled: true, URL: "https://example.com/hook"})
}

func alertTestSnapshot(id uint, resetAt string, percent float64, status string) *Snapshot {
	return &Snapshot{
		AccountID: id,
		Provider:  "demo",
		Windows: []Window{{
			Key:     "weekly",
			Label:   Lit("Weekly"),
			Percent: percent,
			Status:  status,
			ResetAt: resetAt,
		}},
	}
}

// TestAlertTransitionAndNoRepeat 验证只在状态跃升时推送，同一状态不重复，重启后仍不重复。
func TestAlertTransitionAndNoRepeat(t *testing.T) {
	path := t.TempDir() + "/alert-state.json"
	alerter := NewAlerter(path)
	opts := alertTestOptions()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	if events := alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(1, "r1", 10, "ok")}, now); len(events) != 0 {
		t.Fatalf("ok 状态不应推送，实际 %d", len(events))
	}
	events := alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(1, "r1", 85, "warning")}, now)
	if len(events) != 1 || events[0].Status != AlertStatusWarning {
		t.Fatalf("ok→warning 应推送 1 条，实际 %+v", events)
	}
	if events := alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(1, "r1", 88, "warning")}, now); len(events) != 0 {
		t.Fatalf("同一 resetAt 的同一状态不应重复推送，实际 %d", len(events))
	}
	events = alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(1, "r1", 105, "exceeded")}, now)
	if len(events) != 1 || events[0].Status != AlertStatusExceeded {
		t.Fatalf("warning→exceeded 应推送 1 条，实际 %+v", events)
	}
	if events := alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(1, "r1", 110, "exceeded")}, now); len(events) != 0 {
		t.Fatalf("exceeded 不应重复推送，实际 %d", len(events))
	}

	// 重新加载状态文件后（模拟重启）仍然不重复。
	reloaded := NewAlerter(path)
	if events := reloaded.Evaluate(opts, []*Snapshot{alertTestSnapshot(1, "r1", 110, "exceeded")}, now); len(events) != 0 {
		t.Fatalf("重启后不应重复推送，实际 %d", len(events))
	}
}

// TestAlertThresholdExceeded 验证阈值设为 exceeded 时 warning 只记基线、不推送。
func TestAlertThresholdExceeded(t *testing.T) {
	alerter := NewAlerter("")
	opts := NormalizeAlertOptions(AlertOptions{Enabled: true, URL: "https://example.com/hook", Threshold: AlertThresholdExceeded})
	now := time.Now()

	if events := alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(2, "r1", 85, "warning")}, now); len(events) != 0 {
		t.Fatalf("阈值 exceeded 时 warning 不应推送，实际 %d", len(events))
	}
	events := alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(2, "r1", 101, "exceeded")}, now)
	if len(events) != 1 {
		t.Fatalf("warning→exceeded 应推送 1 条，实际 %d", len(events))
	}
}

// TestAlertSkipsStaleAndErrors 验证 stale / error 快照不推送也不更新基线。
func TestAlertSkipsStaleAndErrors(t *testing.T) {
	alerter := NewAlerter("")
	opts := alertTestOptions()
	now := time.Now()

	stale := alertTestSnapshot(3, "r1", 120, "exceeded")
	stale.Stale = true
	if events := alerter.Evaluate(opts, []*Snapshot{stale}, now); len(events) != 0 {
		t.Fatalf("stale 快照不应推送，实际 %d", len(events))
	}
	errSnap := alertTestSnapshot(3, "r1", 120, "exceeded")
	errSnap.Error = "HTTP 500"
	if events := alerter.Evaluate(opts, []*Snapshot{errSnap}, now); len(events) != 0 {
		t.Fatalf("error 快照不应推送，实际 %d", len(events))
	}
	// 基线没有被 stale / error 污染，恢复正常后仍需推送一次。
	if events := alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(3, "r1", 120, "exceeded")}, now); len(events) != 1 {
		t.Fatalf("恢复后的 exceeded 应推送 1 条，实际 %d", len(events))
	}
}

// TestAlertNewResetAtIsNewCycle 验证 resetAt 变化视为新周期，可再次推送。
func TestAlertNewResetAtIsNewCycle(t *testing.T) {
	alerter := NewAlerter("")
	opts := alertTestOptions()
	now := time.Now()

	if events := alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(4, "2026-12-01", 85, "warning")}, now); len(events) != 1 {
		t.Fatalf("首个周期应推送 1 条，实际 %d", len(events))
	}
	if events := alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(4, "2026-12-08", 85, "warning")}, now); len(events) != 1 {
		t.Fatalf("新 resetAt 应视为新周期并推送，实际 %d", len(events))
	}
}

// TestAlertDisabledIsSilent 验证关闭或缺少 URL 时不推送。
func TestAlertDisabledIsSilent(t *testing.T) {
	alerter := NewAlerter("")
	now := time.Now()
	for _, opts := range []AlertOptions{
		{Enabled: false, URL: "https://example.com/hook"},
		{Enabled: true, URL: ""},
	} {
		if events := alerter.Evaluate(NormalizeAlertOptions(opts), []*Snapshot{alertTestSnapshot(5, "r", 120, "exceeded")}, now); len(events) != 0 {
			t.Fatalf("关闭或缺少 URL 时不应推送，实际 %d", len(events))
		}
	}
}

type capturedRequest struct {
	contentType string
	body        string
}

func captureServer(t *testing.T, mu *sync.Mutex, got *[]capturedRequest) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		*got = append(*got, capturedRequest{contentType: r.Header.Get("Content-Type"), body: string(raw)})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
}

// TestAlertDefaultJSONBody 验证默认 JSON 请求体字段完整、转义正确。
func TestAlertDefaultJSONBody(t *testing.T) {
	var mu sync.Mutex
	var got []capturedRequest
	server := captureServer(t, &mu, &got)
	defer server.Close()

	alerter := NewAlerter("")
	opts := NormalizeAlertOptions(AlertOptions{Enabled: true, URL: server.URL})
	snap := alertTestSnapshot(7, "2026-12-10T00:00:00Z", 92.34, "warning")
	snap.AccountName = `A "quoted" & <team>`
	now := time.Now()
	events := alerter.Evaluate(opts, []*Snapshot{snap}, now)
	if len(events) != 1 {
		t.Fatalf("应产生 1 条事件，实际 %d", len(events))
	}
	if err := alerter.Send(opts, events[0]); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("服务端应收到 1 次请求，实际 %d", len(got))
	}
	if got[0].contentType != AlertContentTypeJSON {
		t.Fatalf("Content-Type 应为 JSON，实际 %q", got[0].contentType)
	}
	var body map[string]interface{}
	if err := json.Unmarshal([]byte(got[0].body), &body); err != nil {
		t.Fatalf("默认 body 不是合法 JSON: %v (%s)", err, got[0].body)
	}
	for _, key := range []string{"event", "accountId", "accountName", "provider", "windowKey", "windowLabel", "status", "percent", "resetAt", "message", "timestamp"} {
		if _, ok := body[key]; !ok {
			t.Errorf("默认 body 缺少字段 %s: %s", key, got[0].body)
		}
	}
	if body["accountName"] != `A "quoted" & <team>` {
		t.Errorf("accountName 转义后应还原，实际 %v", body["accountName"])
	}
	if body["resetAt"] != "2026-12-10T00:00:00Z" {
		t.Errorf("resetAt 错误: %v", body["resetAt"])
	}
}

// TestAlertTemplateBody 验证自定义模板按原样替换占位符并使用指定 Content-Type。
func TestAlertTemplateBody(t *testing.T) {
	var mu sync.Mutex
	var got []capturedRequest
	server := captureServer(t, &mu, &got)
	defer server.Close()

	alerter := NewAlerter("")
	opts := NormalizeAlertOptions(AlertOptions{
		Enabled:      true,
		URL:          server.URL,
		ContentType:  AlertContentTypeText,
		BodyTemplate: "{account} {provider} {window} {status} {percent} {resetAt} {message}",
	})
	snap := alertTestSnapshot(8, "r2", 90, "warning")
	snap.AccountName = "Work"
	optsEvents := alerter.Evaluate(opts, []*Snapshot{snap}, time.Now())
	if len(optsEvents) != 1 {
		t.Fatalf("应产生 1 条事件，实际 %d", len(optsEvents))
	}
	if err := alerter.Send(opts, optsEvents[0]); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if got[0].contentType != AlertContentTypeText {
		t.Fatalf("Content-Type 应为 text/plain，实际 %q", got[0].contentType)
	}
	want := "Work demo Weekly warning 90 r2 "
	if !strings.HasPrefix(got[0].body, want) {
		t.Fatalf("模板未按预期替换: %q", got[0].body)
	}
	if strings.Contains(got[0].body, "{percent}") {
		t.Fatalf("模板占位符未替换: %q", got[0].body)
	}
}

// TestAlertTimeoutAndRedaction 验证 5 秒可配置超时生效，且错误信息不泄露 query token。
func TestAlertTimeoutAndRedaction(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	alerter := NewAlerter("")
	alerter.client = &http.Client{Timeout: 50 * time.Millisecond}
	opts := NormalizeAlertOptions(AlertOptions{Enabled: true, URL: server.URL + "/services/T000/B000/secret-token?token=super-secret"})
	err := alerter.Send(opts, AlertEvent{Event: alertEventName})
	if err == nil {
		t.Fatal("超时应返回错误")
	}
	if strings.Contains(err.Error(), "super-secret") || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("错误信息泄露了 token: %v", err)
	}
	if !strings.Contains(err.Error(), RedactURL(opts.URL)) {
		t.Fatalf("错误信息应保留脱敏后的地址: %v", err)
	}
}

// TestRedactURL 验证只保留 scheme + host，query / fragment / userinfo / path 全部去掉。
func TestRedactURL(t *testing.T) {
	cases := map[string]string{
		"https://ntfy.sh/topic?token=abc123":                          "https://ntfy.sh/…",
		"https://hooks.slack.com/services/T000/B000/abcdefghijklmnop": "https://hooks.slack.com/…",
		"https://discord.com/api/webhooks/123456/abcdefghijklmnop":    "https://discord.com/…",
		"https://user:pass@gotify.local:8443/message?x=1":             "https://gotify.local:8443/…",
		"https://example.com":                                         "https://example.com",
		"https://example.com/":                                        "https://example.com",
		"not a url?token=abc":                                         "not a url",
	}
	for input, want := range cases {
		if got := RedactURL(input); got != want {
			t.Errorf("RedactURL(%q) = %q，期望 %q", input, got, want)
		}
	}
}

// TestValidateWebhookURL 验证只接受 http / https 地址。
func TestValidateWebhookURL(t *testing.T) {
	for _, ok := range []string{"https://example.com/hook", "http://127.0.0.1:8080/hook"} {
		if err := ValidateWebhookURL(ok); err != nil {
			t.Errorf("%s 应合法: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "ftp://example.com/hook", "example.com/hook", "file:///tmp/x"} {
		if err := ValidateWebhookURL(bad); err == nil {
			t.Errorf("%s 应被拒绝", bad)
		}
	}
}

// TestAlertNotifyIsAsync 验证 Notify 异步发送并送达服务端。
func TestAlertNotifyIsAsync(t *testing.T) {
	var mu sync.Mutex
	var got []capturedRequest
	server := captureServer(t, &mu, &got)
	defer server.Close()

	alerter := NewAlerter("")
	opts := NormalizeAlertOptions(AlertOptions{Enabled: true, URL: server.URL})
	alerter.Notify(opts, []*Snapshot{alertTestSnapshot(9, "r9", 120, "exceeded")})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("Notify 未在 2 秒内送达 Webhook")
}

// waitAlertCondition 轮询等待条件成立，用于等待异步发送 / 回退完成。
func waitAlertCondition(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(msg)
}

// TestAlertSendFailureRetries 验证发送失败会回退基线，下一次轮询重新发送；
// 成功后同一状态才不再重复。
func TestAlertSendFailureRetries(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		requests++
		n := requests
		mu.Unlock()
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	path := t.TempDir() + "/alert-state.json"
	alerter := NewAlerter(path)
	opts := NormalizeAlertOptions(AlertOptions{Enabled: true, URL: server.URL + "/hook"})
	snaps := []*Snapshot{alertTestSnapshot(11, "r11", 120, "exceeded")}

	alerter.Notify(opts, snaps)
	waitAlertCondition(t, func() bool {
		mu.Lock()
		n := requests
		mu.Unlock()
		if n != 1 {
			return false
		}
		alerter.mu.Lock()
		_, ok := alerter.state[alertStateKey(11, "weekly", "r11")]
		alerter.mu.Unlock()
		return !ok
	}, "发送失败后基线未回退，下一次轮询不会重试")

	alerter.Notify(opts, snaps)
	waitAlertCondition(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return requests == 2
	}, "发送失败后下一次轮询未重试")

	alerter.Notify(opts, snaps)
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	n := requests
	mu.Unlock()
	if n != 2 {
		t.Fatalf("发送成功后不应重复推送，实际请求 %d 次", n)
	}
}

// TestAlertStateAtomicSave 验证状态用临时文件 + rename 落盘，目录里不留临时文件。
func TestAlertStateAtomicSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "quota-alert-state.json")
	alerter := NewAlerter(path)
	opts := alertTestOptions()
	alerter.Evaluate(opts, []*Snapshot{alertTestSnapshot(12, "r12", 90, "warning")}, time.Now())

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]alertEntry
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatalf("状态文件不是合法 JSON: %v (%s)", err, raw)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "quota-alert-state.json" {
			t.Fatalf("目录残留临时文件: %s", e.Name())
		}
	}
}

// TestAlertStateCorruptKeepsFile 验证解析失败时保留旧文件并重新建立空基线。
func TestAlertStateCorruptKeepsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quota-alert-state.json")
	corrupt := []byte(`{"broken":`)
	if err := os.WriteFile(path, corrupt, 0o644); err != nil {
		t.Fatal(err)
	}
	alerter := NewAlerter(path)
	if len(alerter.state) != 0 {
		t.Fatalf("解析失败不应载入任何基线，实际 %d 条", len(alerter.state))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(corrupt) {
		t.Fatalf("解析失败后旧文件被改写: %q", raw)
	}
}
