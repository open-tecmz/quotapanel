package quota

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"quotapanel/backend/base/logging"
)

// 额度提醒（Webhook）相关的常量。
const (
	AlertStatusOK       = "ok"
	AlertStatusWarning  = "warning"
	AlertStatusExceeded = "exceeded"

	AlertThresholdWarning  = "warning"
	AlertThresholdExceeded = "exceeded"

	AlertContentTypeJSON = "application/json"
	AlertContentTypeText = "text/plain"

	alertEventName = "quota.alert"
	// alertWebhookTimeout 是单次 Webhook 请求的超时时间。
	alertWebhookTimeout = 5 * time.Second
	// alertStateTTL 决定多久清理一次不再出现的旧窗口基线，避免状态文件无限增长。
	alertStateTTL = 30 * 24 * time.Hour
)

// AlertOptions 是归一化后的额度提醒 Webhook 配置。
type AlertOptions struct {
	Enabled      bool   `json:"enabled"`
	URL          string `json:"url"`
	Threshold    string `json:"threshold"`
	ContentType  string `json:"contentType"`
	BodyTemplate string `json:"body"`
}

// AlertEvent 是默认 JSON 请求体，也是模板占位符的数据来源。
type AlertEvent struct {
	Event       string  `json:"event"`
	AccountID   uint    `json:"accountId"`
	AccountName string  `json:"accountName"`
	Provider    string  `json:"provider"`
	WindowKey   string  `json:"windowKey"`
	WindowLabel string  `json:"windowLabel"`
	Status      string  `json:"status"`
	Percent     float64 `json:"percent"`
	ResetAt     string  `json:"resetAt"`
	Message     string  `json:"message"`
	Timestamp   string  `json:"timestamp"`
}

// NormalizeAlertOptions 把缺省值（老配置）补成运行所需的默认值。
func NormalizeAlertOptions(o AlertOptions) AlertOptions {
	o.URL = strings.TrimSpace(o.URL)
	switch strings.ToLower(strings.TrimSpace(o.Threshold)) {
	case AlertThresholdExceeded:
		o.Threshold = AlertThresholdExceeded
	default:
		o.Threshold = AlertThresholdWarning
	}
	switch strings.ToLower(strings.TrimSpace(o.ContentType)) {
	case AlertContentTypeText, "text":
		o.ContentType = AlertContentTypeText
	default:
		o.ContentType = AlertContentTypeJSON
	}
	return o
}

// ValidateWebhookURL 只接受 http / https 地址，避免把本机文件等协议当 Webhook。
func ValidateWebhookURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s", T("error.quota.alert.invalid-url"))
	}
	return nil
}

// RedactURL 只保留 scheme + host，path / query / fragment / 用户信息全部丢弃，
// 供日志与错误展示。Slack（/services/...）、Discord（/api/webhooks/...）把 token
// 放在 path 里，只去 query 仍会泄露，所以 path 一律替换为 "/…"。
func RedactURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		if i := strings.IndexAny(raw, "?#"); i >= 0 {
			return raw[:i]
		}
		return raw
	}
	host := u.Scheme + "://" + u.Host
	if u.Path == "" || u.Path == "/" {
		return host
	}
	return host + "/…"
}

// BuildAlertBody 生成请求体与 Content-Type：模板原样替换占位符，留空时输出内置 JSON。
func BuildAlertBody(opts AlertOptions, ev AlertEvent) ([]byte, string) {
	opts = NormalizeAlertOptions(opts)
	if strings.TrimSpace(opts.BodyTemplate) == "" {
		body, err := json.Marshal(ev)
		if err != nil {
			return nil, AlertContentTypeJSON
		}
		return body, AlertContentTypeJSON
	}
	replacer := strings.NewReplacer(
		"{account}", ev.AccountName,
		"{provider}", ev.Provider,
		"{window}", ev.WindowLabel,
		"{status}", ev.Status,
		"{percent}", formatAlertPercent(ev.Percent),
		"{resetAt}", ev.ResetAt,
		"{message}", ev.Message,
	)
	return []byte(replacer.Replace(opts.BodyTemplate)), opts.ContentType
}

// alertEntry 是某个窗口（账号 + 窗口 + resetAt）的最近一次已知状态基线。
type alertEntry struct {
	Status    string    `json:"status"`
	ResetAt   string    `json:"resetAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Alerter 负责计算状态跃迁、持久化基线并发送 Webhook。
// state 用「账号|窗口|resetAt」做键，重启后仍能避免同一状态重复推送。
type Alerter struct {
	mu     sync.Mutex
	path   string
	state  map[string]alertEntry
	client *http.Client
}

var defaultAlertClient = &http.Client{Timeout: alertWebhookTimeout}

// NewAlerter 创建提醒器；statePath 为空时不持久化（仅用于测试 / 降级）。
func NewAlerter(statePath string) *Alerter {
	a := &Alerter{
		path:   statePath,
		state:  make(map[string]alertEntry),
		client: defaultAlertClient,
	}
	a.load()
	return a
}

func (a *Alerter) load() {
	if a.path == "" {
		return
	}
	raw, err := os.ReadFile(a.path)
	if err != nil {
		if !os.IsNotExist(err) {
			logging.Warn("读取额度提醒状态失败：%v", err)
		}
		return
	}
	state := make(map[string]alertEntry)
	if err := json.Unmarshal(raw, &state); err != nil {
		logging.Warn("解析额度提醒状态失败，将重新建立基线：%v", err)
		return
	}
	a.state = state
}

func (a *Alerter) saveLocked() {
	if a.path == "" {
		return
	}
	dir := filepath.Dir(a.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logging.Warn("创建额度提醒状态目录失败：%v", err)
		return
	}
	raw, err := json.MarshalIndent(a.state, "", "  ")
	if err != nil {
		logging.Warn("序列化额度提醒状态失败：%v", err)
		return
	}
	// 先写同目录临时文件再 rename，进程中断最多丢掉本次状态，
	// 不会留下被截断的 JSON 覆盖掉已有的基线。
	tmp, err := os.CreateTemp(dir, ".quota-alert-state-*.tmp")
	if err != nil {
		logging.Warn("创建额度提醒状态临时文件失败：%v", err)
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		logging.Warn("写入额度提醒状态临时文件失败：%v", err)
		return
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		logging.Warn("关闭额度提醒状态临时文件失败：%v", err)
		return
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		os.Remove(tmpName)
		logging.Warn("设置额度提醒状态文件权限失败：%v", err)
		return
	}
	if err := os.Rename(tmpName, a.path); err != nil {
		os.Remove(tmpName)
		logging.Warn("替换额度提醒状态文件失败：%v", err)
	}
}

// alertPending 是一次待发送的状态跃迁：发送成功后基线保持 next，
// 失败则回退到 prev，让下一次轮询能重新产生同一事件。
type alertPending struct {
	event   AlertEvent
	key     string
	prev    alertEntry
	hadPrev bool
	next    alertEntry
}

// Evaluate 比较本次快照与基线，返回需要推送的事件并推进基线。
// 只在状态跃升（ok→warning/exceeded、warning→exceeded）且达到阈值时推送；
// stale / error 快照既不推送也不更新基线；resetAt 变化视为新周期。
func (a *Alerter) Evaluate(opts AlertOptions, snaps []*Snapshot, now time.Time) []AlertEvent {
	opts = NormalizeAlertOptions(opts)
	if !opts.Enabled || opts.URL == "" {
		return nil
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	pending, changed := a.evaluateLocked(opts, snaps, now)
	if changed {
		a.saveLocked()
	}
	events := make([]AlertEvent, 0, len(pending))
	for _, p := range pending {
		events = append(events, p.event)
	}
	return events
}

// evaluateLocked 计算状态跃迁并写入基线；调用方需持有 a.mu。
func (a *Alerter) evaluateLocked(opts AlertOptions, snaps []*Snapshot, now time.Time) ([]alertPending, bool) {
	if a.state == nil {
		a.state = make(map[string]alertEntry)
	}
	threshold := alertRank(opts.Threshold)
	if threshold == 0 {
		threshold = alertRank(AlertThresholdWarning)
	}

	pending := make([]alertPending, 0, len(snaps))
	seen := make(map[string]struct{}, len(snaps))
	changed := false
	for _, snap := range snaps {
		if snap == nil || snap.Error != "" || snap.Stale {
			continue
		}
		for _, win := range snap.Windows {
			status := windowAlertStatus(win)
			key := alertStateKey(snap.AccountID, win.Key, win.ResetAt)
			seen[key] = struct{}{}
			prev, hadPrev := a.state[key]
			if alertRank(status) <= alertRank(prev.Status) {
				continue
			}
			next := alertEntry{Status: status, ResetAt: win.ResetAt, UpdatedAt: now}
			a.state[key] = next
			changed = true
			if alertRank(status) >= threshold {
				pending = append(pending, alertPending{
					event:   buildAlertEvent(snap, win, status, now),
					key:     key,
					prev:    prev,
					hadPrev: hadPrev,
					next:    next,
				})
			}
		}
	}
	if a.pruneLocked(seen, now) {
		changed = true
	}
	return pending, changed
}

// Notify 计算事件后异步 POST，绝不阻塞额度轮询；失败只写日志并回退基线，
// 下一次轮询会重新尝试发送同一条提醒。
func (a *Alerter) Notify(opts AlertOptions, snaps []*Snapshot) {
	opts = NormalizeAlertOptions(opts)
	if !opts.Enabled || opts.URL == "" {
		return
	}
	a.mu.Lock()
	pending, changed := a.evaluateLocked(opts, snaps, time.Now())
	if changed {
		a.saveLocked()
	}
	a.mu.Unlock()
	for _, p := range pending {
		go func(p alertPending) {
			defer func() {
				if r := recover(); r != nil {
					logging.Error("额度提醒发送协程 panic：%v", r)
					a.rollback(p)
				}
			}()
			if err := a.Send(opts, p.event); err != nil {
				logging.Warn("额度提醒 Webhook 发送失败：%v（url=%s）", err, RedactURL(opts.URL))
				a.rollback(p)
				return
			}
			logging.Info(
				"额度提醒 Webhook 已发送：account=%d window=%s status=%s（url=%s）",
				p.event.AccountID, p.event.WindowKey, p.event.Status, RedactURL(opts.URL),
			)
		}(p)
	}
}

// rollback 在发送失败后把基线退回发送前的状态，供下一次轮询重试。
// 若期间已有更新的观测结果，则保留新结果，不回退。
func (a *Alerter) rollback(p alertPending) {
	a.mu.Lock()
	defer a.mu.Unlock()
	cur, ok := a.state[p.key]
	if !ok || cur != p.next {
		return
	}
	if p.hadPrev {
		a.state[p.key] = p.prev
	} else {
		delete(a.state, p.key)
	}
	a.saveLocked()
}

// Send 同步发送一条 Webhook 请求。错误信息中的 URL 会去掉 query / fragment。
func (a *Alerter) Send(opts AlertOptions, ev AlertEvent) error {
	opts = NormalizeAlertOptions(opts)
	if opts.URL == "" {
		return fmt.Errorf("%s", T("error.quota.alert.url-required"))
	}
	if err := ValidateWebhookURL(opts.URL); err != nil {
		return err
	}
	body, contentType := BuildAlertBody(opts, ev)
	req, err := http.NewRequest(http.MethodPost, opts.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s", T("error.quota.alert.invalid-url"))
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "QuotaPanel")
	client := a.client
	if client == nil {
		client = defaultAlertClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return redactRequestError(err, opts.URL)
	}
	defer resp.Body.Close()
	// 响应体可能回显请求内容（含密钥），只丢弃不记录。
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook responded HTTP %d", resp.StatusCode)
	}
	return nil
}

// SendTest 发送一条测试 payload，不读取也不写入基线。
func (a *Alerter) SendTest(opts AlertOptions) error {
	opts = NormalizeAlertOptions(opts)
	if opts.URL == "" {
		return fmt.Errorf("%s", T("error.quota.alert.url-required"))
	}
	ev := AlertEvent{
		Event:       alertEventName,
		AccountName: "QuotaPanel",
		Provider:    "test",
		WindowKey:   "test",
		WindowLabel: "test",
		Status:      AlertStatusWarning,
		Percent:     80,
		Message:     T("alert.test.message"),
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
	}
	return a.Send(opts, ev)
}

func (a *Alerter) pruneLocked(seen map[string]struct{}, now time.Time) bool {
	changed := false
	for key, entry := range a.state {
		if _, ok := seen[key]; ok {
			continue
		}
		if !entry.UpdatedAt.IsZero() && now.Sub(entry.UpdatedAt) < alertStateTTL {
			continue
		}
		delete(a.state, key)
		changed = true
	}
	return changed
}

func alertStateKey(accountID uint, windowKey, resetAt string) string {
	return fmt.Sprintf("%d|%s|%s", accountID, windowKey, resetAt)
}

func alertRank(status string) int {
	switch status {
	case AlertStatusExceeded:
		return 2
	case AlertStatusWarning:
		return 1
	default:
		return 0
	}
}

func windowAlertStatus(win Window) string {
	switch strings.ToLower(strings.TrimSpace(win.Status)) {
	case AlertStatusOK:
		return AlertStatusOK
	case AlertStatusWarning:
		return AlertStatusWarning
	case AlertStatusExceeded:
		return AlertStatusExceeded
	}
	return normalizeStatus(strings.ToLower(strings.TrimSpace(win.Status)), win.Percent)
}

func buildAlertEvent(snap *Snapshot, win Window, status string, now time.Time) AlertEvent {
	provider := snap.Provider
	account := strings.TrimSpace(snap.AccountName)
	if p, ok := GetProvider(snap.Provider); ok {
		provider = p.Info().Name
		if account == "" {
			account = provider
		}
	}
	if account == "" {
		account = fmt.Sprintf("#%d", snap.AccountID)
	}
	label := win.Label.String()
	if label == "" {
		label = win.Key
	}
	return AlertEvent{
		Event:       alertEventName,
		AccountID:   snap.AccountID,
		AccountName: account,
		Provider:    provider,
		WindowKey:   win.Key,
		WindowLabel: label,
		Status:      status,
		Percent:     math.Round(win.Percent*10) / 10,
		ResetAt:     win.ResetAt,
		Message:     Tf("alert.message", account, label, alertStatusText(status), formatAlertPercent(win.Percent)),
		Timestamp:   now.UTC().Format(time.RFC3339),
	}
}

func alertStatusText(status string) string {
	if status == AlertStatusExceeded {
		return T("alert.status.exceeded")
	}
	return T("alert.status.warning")
}

func formatAlertPercent(value float64) string {
	return strconv.FormatFloat(math.Round(value*10)/10, 'f', -1, 64)
}

// redactRequestError 重写 net/http 的错误，避免日志 / 界面出现带 path、query 或 token 的完整地址。
func redactRequestError(err error, rawURL string) error {
	if ue, ok := err.(*url.Error); ok {
		return fmt.Errorf("%s %s: %v", ue.Op, RedactURL(ue.URL), ue.Err)
	}
	msg := err.Error()
	if redacted := RedactURL(rawURL); redacted != rawURL {
		msg = strings.ReplaceAll(msg, rawURL, redacted)
	}
	return fmt.Errorf("%s", msg)
}
