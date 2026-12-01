package quota

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"
)

const (
	antigravityDailyBase = "https://daily-cloudcode-pa.googleapis.com"
	antigravityCloudBase = "https://cloudcode-pa.googleapis.com"
	antigravityTokenURL  = "https://oauth2.googleapis.com/token"

	antigravitySummaryTimeout = 2 * time.Second
)

var (
	errAntigravityAuth        = localizedError{Zh: "Antigravity 登录已过期，请重新登录 Antigravity 或 agy", En: "Antigravity sign-in expired; sign in to Antigravity or agy again"}
	errAntigravityNotOnboard  = localizedError{Zh: "当前 Antigravity 登录凭据无法查询额度，请重新登录 Antigravity 或 agy", En: "The current Antigravity credentials cannot query quota; sign in to Antigravity or agy again"}
	errAntigravityUnavailable = localizedError{Zh: "Antigravity 用量暂时不可用，请稍后重试", En: "Antigravity usage is temporarily unavailable; try again later"}
)

func init() { Register(antigravityProvider{}) }

type antigravityProvider struct{}

func (antigravityProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "antigravity",
		Name:        "Antigravity",
		Description: T("读取本机 Antigravity / agy 登录信息，查询 Gemini 与 Claude 额度", "Reads local Antigravity / agy sign-in details and queries Gemini and Claude quotas"),
		Mode:        ModeAPI,
		KeyLabel:    T("登录凭据（可留空）", "Credentials (optional)"),
		KeyHint:     T("留空则读取本机 Antigravity / agy 登录信息，也可粘贴 oauth_creds.json 内容", "Leave blank to read local Antigravity / agy sign-in details, or paste the contents of oauth_creds.json"),
		DocsURL:     "https://antigravity.google",
		KeyOptional: true,
	}
}

// antigravityOptions 把 HTTP 端点、凭据文件与客户端做成可注入项，测试不访问真实网络与 $HOME。
type antigravityOptions struct {
	dailyBase       string
	cloudBase       string
	tokenURL        string
	credentialPaths []string
	httpClient      *http.Client
}

func defaultAntigravityOptions() antigravityOptions {
	return antigravityOptions{
		dailyBase:  antigravityDailyBase,
		cloudBase:  antigravityCloudBase,
		tokenURL:   antigravityTokenURL,
		httpClient: httpClient,
	}
}

func (antigravityProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryAntigravity(qc, defaultAntigravityOptions())
}

func queryAntigravity(qc *QueryContext, opts antigravityOptions) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("缺少账号信息", "Missing account information"))
	}
	ctx := context.Background()
	if qc.Context != nil {
		ctx = qc.Context
	}
	if opts.dailyBase == "" {
		opts.dailyBase = antigravityDailyBase
	}
	if opts.cloudBase == "" {
		opts.cloudBase = antigravityCloudBase
	}
	if opts.tokenURL == "" {
		opts.tokenURL = antigravityTokenURL
	}
	paths := opts.credentialPaths
	if len(paths) == 0 {
		if home, err := os.UserHomeDir(); err == nil {
			paths = antigravityCredentialPaths(home)
		}
	}
	creds, err := loadAntigravityCredentials(qc.Account.Key, paths)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	candidates := antigravityAccessTokenCandidates(creds, now)
	sawAuthFailure := len(candidates) == 0
	var unavailable error
	for _, token := range candidates {
		snap, err := antigravityFetchSnapshot(ctx, opts, token, now)
		switch {
		case err == nil:
			return snap, nil
		case errors.Is(err, errAntigravityAuth):
			sawAuthFailure = true
		case errors.Is(err, errAntigravityNotOnboard), errors.Is(err, errAntigravityUnavailable):
			unavailable = err
		default:
			return nil, err
		}
	}

	if sawAuthFailure && strings.TrimSpace(creds.RefreshToken) != "" {
		refreshed, refreshErr := antigravityRefreshAccessToken(ctx, opts.httpClient, opts.tokenURL, creds.RefreshToken)
		if refreshErr != nil {
			if errors.Is(refreshErr, errAntigravityTokenRejected) {
				antigravityCacheDiscard(antigravityCacheDirectory(), creds.RefreshToken)
				return nil, errAntigravityAuth
			}
			return nil, fmt.Errorf("%s", T("Antigravity 登录刷新失败，请稍后重试", "Antigravity sign-in refresh failed; try again later"))
		}
		antigravityCacheStore(antigravityCacheDirectory(), refreshed.AccessToken, refreshed.ExpiresIn, creds.RefreshToken, time.Now())
		snap, fetchErr := antigravityFetchSnapshot(ctx, opts, refreshed.AccessToken, time.Now())
		if fetchErr == nil {
			return snap, nil
		}
		if errors.Is(fetchErr, errAntigravityAuth) {
			antigravityCacheDiscard(antigravityCacheDirectory(), creds.RefreshToken)
			return nil, errAntigravityAuth
		}
		if errors.Is(fetchErr, errAntigravityNotOnboard) || errors.Is(fetchErr, errAntigravityUnavailable) {
			return nil, fetchErr
		}
		return nil, fetchErr
	}
	if unavailable != nil {
		return nil, unavailable
	}
	if sawAuthFailure {
		return nil, errAntigravityAuth
	}
	return nil, errAntigravityUnavailable
}

// antigravityAccessTokenCandidates 返回可直接尝试的 access token：
// 未过期的本机 token 在前，缓存中的刷新结果在后，去重。
func antigravityAccessTokenCandidates(creds antigravityCredentials, now time.Time) []string {
	var tokens []string
	if !antigravityTokenExpired(creds, now) {
		tokens = append(tokens, strings.TrimSpace(creds.AccessToken))
	}
	if refreshToken := strings.TrimSpace(creds.RefreshToken); refreshToken != "" {
		if cached := antigravityCacheLoad(antigravityCacheDirectory(), refreshToken, now); cached != "" {
			duplicate := false
			for _, token := range tokens {
				if token == cached {
					duplicate = true
					break
				}
			}
			if !duplicate {
				tokens = append(tokens, cached)
			}
		}
	}
	return tokens
}

// antigravityFetchSnapshot 依次尝试额度摘要 → 模型列表 → retrieveUserQuota。
// loadCodeAssist 先执行，用于识别「错误 OAuth client 导致的占位额度」。
func antigravityFetchSnapshot(ctx context.Context, opts antigravityOptions, token string, now time.Time) (*Snapshot, error) {
	codeAssist, codeAssistErr := antigravityLoadCodeAssist(ctx, opts, token)
	if codeAssistErr != nil {
		if errors.Is(codeAssistErr, errAntigravityAuth) {
			return nil, errAntigravityAuth
		}
	}
	if codeAssistErr == nil && codeAssist.Rejects {
		return nil, errAntigravityNotOnboard
	}

	summaryBase := strings.TrimRight(opts.dailyBase, "/")
	summaryClient := antigravityClientWithTimeout(opts.httpClient, antigravitySummaryTimeout)
	raw, err := antigravityPost(ctx, summaryClient, summaryBase+"/v1internal:retrieveUserQuotaSummary", token, map[string]interface{}{})
	if err != nil {
		if errors.Is(err, errAntigravityAuth) {
			return nil, errAntigravityAuth
		}
	} else {
		windows, allFull, parseErr := antigravityParseQuotaSummary(raw)
		if parseErr == nil && len(windows) > 0 {
			// 拿不到 loadCodeAssist 时，所有 bucket 都是 100% 剩余通常是错误 client 的占位数据。
			if codeAssistErr != nil && allFull && codeAssist.Project == "" {
				return nil, errAntigravityNotOnboard
			}
			return antigravityBuildSnapshot(codeAssist.Plan, windows, now), nil
		}
	}

	cloudBase := strings.TrimRight(opts.cloudBase, "/")
	raw, err = antigravityPost(ctx, opts.httpClient, cloudBase+"/v1internal:fetchAvailableModels", token, map[string]interface{}{})
	if err != nil {
		if errors.Is(err, errAntigravityAuth) {
			return nil, errAntigravityAuth
		}
	} else {
		models := antigravityParseCloudModels(raw)
		if windows := antigravityLegacyWindows(models); len(windows) > 0 {
			return antigravityBuildSnapshot(codeAssist.Plan, windows, now), nil
		}
	}

	body := map[string]interface{}{}
	if codeAssist.Project != "" {
		body["project"] = codeAssist.Project
	}
	raw, err = antigravityPost(ctx, opts.httpClient, cloudBase+"/v1internal:retrieveUserQuota", token, body)
	if err != nil {
		if errors.Is(err, errAntigravityAuth) {
			return nil, errAntigravityAuth
		}
	} else {
		models := antigravityParseQuotaBuckets(raw)
		if windows := antigravityLegacyWindows(models); len(windows) > 0 {
			return antigravityBuildSnapshot(codeAssist.Plan, windows, now), nil
		}
	}
	return nil, errAntigravityUnavailable
}

func antigravityClientWithTimeout(base *http.Client, timeout time.Duration) *http.Client {
	if base == nil {
		base = httpClient
	}
	if timeout <= 0 || (base.Timeout > 0 && base.Timeout <= timeout) {
		return base
	}
	clone := *base
	clone.Timeout = timeout
	return &clone
}

type antigravityHTTPStatusError struct {
	Status int
	Body   string
}

func (e *antigravityHTTPStatusError) Error() string {
	snippet := e.Body
	if len(snippet) > 300 {
		snippet = snippet[:300]
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, snippet)
}

func antigravityPost(ctx context.Context, client *http.Client, endpoint, token string, body interface{}) ([]byte, error) {
	if client == nil {
		client = httpClient
	}
	payload := []byte("{}")
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = data
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", antigravityUserAgent())

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		failure := &antigravityHTTPStatusError{Status: resp.StatusCode, Body: string(raw)}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, errAntigravityAuth
		}
		return nil, failure
	}
	return raw, nil
}

func antigravityUserAgent() string {
	osName := runtime.GOOS
	switch osName {
	case "darwin", "linux", "windows":
	default:
		osName = "linux"
	}
	arch := runtime.GOARCH
	if arch == "" {
		arch = "amd64"
	}
	return fmt.Sprintf("antigravity/hub/2.9.1 %s/%s", osName, arch)
}

type antigravityCodeAssist struct {
	Plan    string
	Project string
	Rejects bool
}

func antigravityLoadCodeAssist(ctx context.Context, opts antigravityOptions, token string) (antigravityCodeAssist, error) {
	cloudBase := strings.TrimRight(opts.cloudBase, "/")
	raw, err := antigravityPost(ctx, opts.httpClient, cloudBase+"/v1internal:loadCodeAssist", token, map[string]interface{}{})
	if err != nil {
		if errors.Is(err, errAntigravityAuth) {
			return antigravityCodeAssist{}, errAntigravityAuth
		}
		return antigravityCodeAssist{}, err
	}
	return antigravityParseCodeAssist(raw)
}

func antigravityParseCodeAssist(raw []byte) (antigravityCodeAssist, error) {
	var root map[string]interface{}
	if err := json.Unmarshal(raw, &root); err != nil {
		return antigravityCodeAssist{}, fmt.Errorf(T("解析响应失败: %w", "Failed to parse the response: %w"), err)
	}
	result := antigravityCodeAssist{Plan: antigravityPlanName(root), Project: antigravityProjectID(root["cloudaicompanionProject"])}
	if _, ok := root["currentTier"].(map[string]interface{}); ok {
		return result, nil
	}
	if result.Project != "" {
		return result, nil
	}
	for _, item := range antigravitySlice(root["ineligibleTiers"]) {
		tier, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if strings.TrimSpace(antigravityString(tier["reasonCode"])) == "GOOGLE_TOS_NOT_SUPPORTED_BY_CLIENT" {
			result.Rejects = true
			break
		}
	}
	return result, nil
}

func antigravityPlanName(root map[string]interface{}) string {
	for _, key := range []string{"paidTier", "currentTier"} {
		tier, ok := root[key].(map[string]interface{})
		if !ok {
			continue
		}
		if name := strings.TrimSpace(antigravityString(tier["name"])); name != "" {
			return antigravityNormalizePlan(name)
		}
	}
	return ""
}

func antigravityNormalizePlan(raw string) string {
	lower := strings.ToLower(raw)
	for _, tier := range []string{"Ultra", "Pro", "Free"} {
		if strings.Contains(lower, strings.ToLower(tier)) {
			return tier
		}
	}
	return raw
}

func antigravityProjectID(value interface{}) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]interface{}:
		for _, key := range []string{"id", "projectId", "project_id"} {
			if text := strings.TrimSpace(antigravityString(v[key])); text != "" {
				return text
			}
		}
	}
	return ""
}

type antigravityBucketSpec struct {
	bucketID string
	key      string
	label    string
}

func antigravityBucketSpecList() []antigravityBucketSpec {
	return []antigravityBucketSpec{
		{"gemini-5h", "gemini-session", T("Gemini 5 小时", "Gemini 5h")},
		{"gemini-weekly", "gemini-weekly", T("Gemini 每周", "Gemini weekly")},
		{"3p-5h", "claude-session", T("Claude 5 小时", "Claude 5h")},
		{"3p-weekly", "claude-weekly", T("Claude 每周", "Claude weekly")},
	}
}

type antigravityBucketValue struct {
	remaining float64
	resetAt   string
}

// antigravityParseQuotaSummary 读取 response.groups[].buckets[]（或顶层 groups）。
// 返回的 allFull 用于识别「所有 bucket 都 100% 剩余」的占位数据。
func antigravityParseQuotaSummary(raw []byte) ([]Window, bool, error) {
	var root map[string]interface{}
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, false, fmt.Errorf(T("解析响应失败: %w", "Failed to parse the response: %w"), err)
	}
	payload := root
	for _, key := range []string{"response", "summary"} {
		if nested, ok := root[key].(map[string]interface{}); ok {
			payload = nested
			break
		}
	}
	groups := antigravitySlice(payload["groups"])
	if groups == nil {
		groups = antigravitySlice(root["groups"])
	}

	found := map[string]antigravityBucketValue{}
	count := 0
	allFull := true
	for _, item := range groups {
		group, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		for _, bucketItem := range antigravitySlice(group["buckets"]) {
			bucket, ok := bucketItem.(map[string]interface{})
			if !ok {
				continue
			}
			bucketID := strings.TrimSpace(antigravityString(bucket["bucketId"]))
			if bucketID == "" {
				bucketID = strings.TrimSpace(antigravityString(bucket["id"]))
			}
			if _, known := antigravityBucketSpecByID(bucketID); !known {
				continue
			}
			if _, seen := found[bucketID]; seen {
				continue
			}
			fraction, ok := antigravityBucketFraction(bucket)
			if !ok {
				continue
			}
			found[bucketID] = antigravityBucketValue{remaining: fraction, resetAt: strings.TrimSpace(antigravityString(bucket["resetTime"]))}
			count++
			if fraction < 0.999 {
				allFull = false
			}
		}
	}

	windows := make([]Window, 0, len(found))
	for _, spec := range antigravityBucketSpecList() {
		value, ok := found[spec.bucketID]
		if !ok {
			continue
		}
		windows = append(windows, antigravityFractionWindow(spec.key, spec.label, value.remaining, value.resetAt))
	}
	return windows, count > 0 && allFull, nil
}

func antigravityBucketSpecByID(bucketID string) (antigravityBucketSpec, bool) {
	for _, spec := range antigravityBucketSpecList() {
		if spec.bucketID == bucketID {
			return spec, true
		}
	}
	return antigravityBucketSpec{}, false
}

func antigravityBucketFraction(bucket map[string]interface{}) (float64, bool) {
	if fraction, ok := antigravityNumber(bucket["remainingFraction"]); ok {
		return antigravityClampFraction(fraction), true
	}
	switch remaining := bucket["remaining"].(type) {
	case map[string]interface{}:
		if fraction, ok := antigravityNumber(remaining["remainingFraction"]); ok {
			return antigravityClampFraction(fraction), true
		}
		if strings.TrimSpace(antigravityString(remaining["case"])) == "remainingFraction" {
			if fraction, ok := antigravityNumber(remaining["value"]); ok {
				return antigravityClampFraction(fraction), true
			}
		}
	case float64, json.Number, string:
		if fraction, ok := antigravityNumber(remaining); ok {
			return antigravityClampFraction(fraction), true
		}
	}
	return 0, false
}

func antigravityClampFraction(fraction float64) float64 {
	if math.IsNaN(fraction) {
		return 0
	}
	if fraction < 0 {
		return 0
	}
	if fraction > 1 {
		return 1
	}
	return fraction
}

type antigravityModelQuota struct {
	Label     string
	ModelID   string
	Remaining float64
	ResetAt   string
}

func antigravityParseCloudModels(raw []byte) []antigravityModelQuota {
	var root map[string]interface{}
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil
	}
	models, ok := root["models"].(map[string]interface{})
	if !ok {
		return nil
	}
	quotas := make([]antigravityModelQuota, 0, len(models))
	for key, item := range models {
		model, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if internal, _ := model["isInternal"].(bool); internal {
			continue
		}
		label := strings.TrimSpace(antigravityString(model["displayName"]))
		if label == "" {
			label = strings.TrimSpace(antigravityString(model["label"]))
		}
		if label == "" {
			continue
		}
		modelID := strings.TrimSpace(antigravityString(model["model"]))
		if modelID == "" {
			modelID = key
		}
		quotaInfo, ok := model["quotaInfo"].(map[string]interface{})
		if !ok {
			continue
		}
		fraction, ok := antigravityNumber(quotaInfo["remainingFraction"])
		if !ok {
			continue
		}
		quotas = append(quotas, antigravityModelQuota{
			Label:     label,
			ModelID:   modelID,
			Remaining: antigravityClampFraction(fraction),
			ResetAt:   strings.TrimSpace(antigravityString(quotaInfo["resetTime"])),
		})
	}
	return quotas
}

func antigravityParseQuotaBuckets(raw []byte) []antigravityModelQuota {
	var root map[string]interface{}
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil
	}
	var quotas []antigravityModelQuota
	for _, item := range antigravitySlice(root["buckets"]) {
		bucket, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		modelID := strings.TrimSpace(antigravityString(bucket["modelId"]))
		if modelID == "" {
			continue
		}
		fraction, ok := antigravityNumber(bucket["remainingFraction"])
		if !ok {
			continue
		}
		quotas = append(quotas, antigravityModelQuota{
			Label:     modelID,
			ModelID:   modelID,
			Remaining: antigravityClampFraction(fraction),
			ResetAt:   strings.TrimSpace(antigravityString(bucket["resetTime"])),
		})
	}
	return quotas
}

var antigravityModelBlacklist = map[string]bool{
	"MODEL_CHAT_20706":                       true,
	"MODEL_CHAT_23310":                       true,
	"MODEL_GOOGLE_GEMINI_2_5_FLASH":          true,
	"MODEL_GOOGLE_GEMINI_2_5_FLASH_THINKING": true,
	"MODEL_GOOGLE_GEMINI_2_5_FLASH_LITE":     true,
	"MODEL_GOOGLE_GEMINI_2_5_PRO":            true,
	"MODEL_PLACEHOLDER_M19":                  true,
	"MODEL_PLACEHOLDER_M9":                   true,
	"MODEL_PLACEHOLDER_M12":                  true,
}

// antigravityLegacyWindows 按 label 是否含 gemini 分成两族，各取剩余最少的模型。
func antigravityLegacyWindows(models []antigravityModelQuota) []Window {
	var gemini, claude *antigravityModelQuota
	for i := range models {
		model := &models[i]
		if antigravityModelBlacklist[model.ModelID] {
			continue
		}
		pool := &claude
		if strings.Contains(strings.ToLower(model.Label), "gemini") {
			pool = &gemini
		}
		if *pool == nil || model.Remaining < (*pool).Remaining {
			*pool = model
		}
	}
	windows := make([]Window, 0, 2)
	if gemini != nil {
		windows = append(windows, antigravityFractionWindow("gemini-session", T("Gemini 5 小时", "Gemini 5h"), gemini.Remaining, gemini.ResetAt))
	}
	if claude != nil {
		windows = append(windows, antigravityFractionWindow("claude-session", T("Claude 5 小时", "Claude 5h"), claude.Remaining, claude.ResetAt))
	}
	return windows
}

func antigravityFractionWindow(key, label string, remaining float64, resetAt string) Window {
	percent := clampPercent(math.Round((1 - antigravityClampFraction(remaining)) * 100))
	return Window{
		Key:     key,
		Label:   label,
		Percent: percent,
		Status:  normalizeStatus("", percent),
		ResetAt: formatFlexTime(resetAt),
	}
}

func antigravityBuildSnapshot(plan string, windows []Window, updatedAt time.Time) *Snapshot {
	if strings.TrimSpace(plan) == "" {
		plan = "Antigravity"
	}
	snap := &Snapshot{
		Provider:  "antigravity",
		Plan:      plan,
		Status:    "ok",
		Windows:   windows,
		Balances:  []Stat{},
		Stats:     []Stat{},
		UpdatedAt: updatedAt,
	}
	for _, window := range windows {
		if window.Status == "exceeded" {
			snap.Status = "exceeded"
		} else if window.Status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
	}
	return snap
}

// antigravityString 只接受 JSON 字符串，其余类型返回空串。
func antigravityString(value interface{}) string {
	text, _ := value.(string)
	return text
}

func antigravityNumber(value interface{}) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, !math.IsNaN(v)
	case json.Number:
		number, err := v.Float64()
		return number, err == nil
	case string:
		text := strings.TrimSpace(v)
		if text == "" {
			return 0, false
		}
		var number float64
		if _, err := fmt.Sscanf(text, "%f", &number); err != nil {
			return 0, false
		}
		return number, true
	}
	return 0, false
}

func antigravitySlice(value interface{}) []interface{} {
	items, _ := value.([]interface{})
	return items
}
