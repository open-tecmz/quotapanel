package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	factoryAPIBase = "https://api.factory.ai"
	factoryWebBase = "https://app.factory.ai"

	factoryQueryTimeout = 30 * time.Second
)

var errFactoryAuth = localizedError{Key: "error.factory.key-invalid"}

func init() { Register(factoryProvider{}) }

type factoryProvider struct{}

func (factoryProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "factory",
		Name:        "Factory Droid",
		Description: T("provider.factory.description"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     T("provider.factory.keyHint"),
		DocsURL:     "https://factory.ai",
	}
}

func (factoryProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryFactory(qc, factoryAPIBase)
}

func queryFactory(qc *QueryContext, base string) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("error.missing-account-information"))
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = factoryAPIBase
	}
	headers, err := factoryAuthHeaders(qc.Account.Key)
	if err != nil {
		return nil, err
	}

	parent := context.Background()
	if qc.Context != nil {
		parent = qc.Context
	}
	ctx, cancel := context.WithTimeout(parent, factoryQueryTimeout)
	defer cancel()

	authRaw, err := factoryGet(ctx, base+"/api/app/auth/me", headers)
	if err != nil {
		if factoryIsAuthError(err) {
			return nil, errFactoryAuth
		}
		return nil, fmt.Errorf(T("error.factory.query-failed"), truncateText(err.Error(), 300))
	}
	var auth interface{}
	if err := json.Unmarshal(authRaw, &auth); err != nil {
		return nil, fmt.Errorf("%s", T("error.factory.failed-to-parse-factory-response"))
	}
	authObject, _ := auth.(map[string]interface{})
	plan := factoryPlanName(authObject)
	userID := factoryUserID(authObject)

	var stats []Stat
	var windows []Window
	if billingRaw, err := factoryGet(ctx, base+"/api/billing/limits", headers); err == nil {
		var billing interface{}
		if json.Unmarshal(billingRaw, &billing) == nil {
			billingObject, _ := billing.(map[string]interface{})
			if usesToken, _ := factoryBool(factoryLookup(billingObject, "usesTokenRateLimitsBilling")); usesToken {
				windows = factoryLimitWindows(billingObject)
			}
			if cents, ok := factoryNumber(factoryLookup(billingObject, "extraUsageBalanceCents")); ok {
				stats = append(stats, Stat{Label: Msg("quota.field.extra-usage-balance"), Value: Lit(fmt.Sprintf("$%.2f", cents/100))})
			}
		}
	}

	if len(windows) == 0 {
		usageURL := base + "/api/organization/subscription/usage?useCache=true"
		if userID != "" {
			usageURL += "&userId=" + url.QueryEscape(userID)
		}
		usageRaw, err := factoryGet(ctx, usageURL, headers)
		if err != nil {
			if factoryIsAuthError(err) {
				return nil, errFactoryAuth
			}
			return nil, fmt.Errorf(T("error.factory.query-failed"), truncateText(err.Error(), 300))
		}
		var usage interface{}
		if err := json.Unmarshal(usageRaw, &usage); err != nil {
			return nil, fmt.Errorf("%s", T("error.factory.failed-to-parse-factory-response"))
		}
		usageObject, _ := usage.(map[string]interface{})
		usageData, _ := factoryLookup(usageObject, "usage").(map[string]interface{})
		if usageData == nil {
			usageData = usageObject
		}
		windows = factoryUsageWindows(usageData)
	}
	if len(windows) == 0 {
		return nil, fmt.Errorf("%s", T("error.factory.returned-no-quota-windows"))
	}
	if plan == "" {
		plan = "Factory"
	}

	snap := &Snapshot{
		Provider:  "factory",
		Plan:      Lit(plan),
		Status:    "ok",
		Windows:   windows,
		Balances:  []Stat{},
		Stats:     stats,
		UpdatedAt: now(),
	}
	for _, window := range windows {
		if window.Status == "exceeded" {
			snap.Status = "exceeded"
		} else if window.Status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
	}
	return snap, nil
}

// factoryAuthHeaders 兼容 fk- Key、Cookie: 前缀与 Bearer 前缀三种写法。
func factoryAuthHeaders(raw string) (map[string]string, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return nil, fmt.Errorf("%s", T("error.factory.enter-factory-api-key"))
	}
	headers := map[string]string{
		"Accept":           "application/json",
		"Content-Type":     "application/json",
		"Origin":           factoryWebBase,
		"Referer":          factoryWebBase + "/",
		"x-factory-client": "web-app",
	}
	lowered := strings.ToLower(key)
	switch {
	case strings.HasPrefix(key, "fk-"):
		headers["Authorization"] = "Bearer " + key
	case strings.HasPrefix(lowered, "cookie:"):
		cookie := normalizeCookieHeader(key)
		if cookie == "" {
			return nil, fmt.Errorf("%s", T("error.factory.cookie-incomplete-paste-full-cookie"))
		}
		headers["Cookie"] = cookie
	case strings.HasPrefix(lowered, "bearer "):
		headers["Authorization"] = key
	default:
		headers["Authorization"] = "Bearer " + key
	}
	return headers, nil
}

func factoryIsAuthError(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "HTTP 401") || strings.Contains(text, "HTTP 403")
}

func factoryGet(ctx context.Context, endpoint string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	applyHeaders(req, headers)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(raw)
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}
	return raw, nil
}

func factoryPlanName(auth map[string]interface{}) string {
	if auth == nil {
		return ""
	}
	organization, _ := factoryLookup(auth, "organization").(map[string]interface{})
	subscription, _ := factoryLookup(organization, "subscription").(map[string]interface{})
	orb, _ := factoryLookup(subscription, "orbSubscription").(map[string]interface{})
	plan, _ := factoryLookup(orb, "plan").(map[string]interface{})
	if name := strings.TrimSpace(factoryText(factoryLookup(plan, "name"))); name != "" {
		return name
	}
	if tier := strings.TrimSpace(factoryText(factoryLookup(subscription, "factoryTier"))); tier != "" {
		return tier
	}
	if name := strings.TrimSpace(factoryText(factoryLookup(organization, "name"))); name != "" {
		return name
	}
	return ""
}

func factoryUserID(auth map[string]interface{}) string {
	if auth == nil {
		return ""
	}
	profile, _ := factoryLookup(auth, "userProfile").(map[string]interface{})
	if id := strings.TrimSpace(factoryText(factoryLookup(profile, "id"))); id != "" {
		return id
	}
	return strings.TrimSpace(factoryText(factoryLookup(auth, "userId")))
}

// factoryLimitWindows 读取 billing/limits 里的 standard 与 core 窗口。
func factoryLimitWindows(billing map[string]interface{}) []Window {
	limits, _ := factoryLookup(billing, "limits").(map[string]interface{})
	if limits == nil {
		return nil
	}
	windows := make([]Window, 0, 6)
	nowTime := time.Now()
	if standard, _ := factoryLookup(limits, "standard").(map[string]interface{}); standard != nil {
		windows = append(windows, factoryPoolWindows(standard, "", "", nowTime)...)
	}
	if core, _ := factoryLookup(limits, "core").(map[string]interface{}); core != nil && factoryPoolHasData(core) {
		windows = append(windows, factoryPoolWindows(core, "core-", "Core ", nowTime)...)
	}
	return windows
}

func factoryPoolWindows(pool map[string]interface{}, keyPrefix, labelPrefix string, nowTime time.Time) []Window {
	specs := []struct {
		key   string
		label string
	}{
		{"five-hour", T("quota.window.5h")},
		{"weekly", T("quota.window.weekly")},
		{"monthly", T("quota.window.monthly")},
	}
	windows := make([]Window, 0, 3)
	for _, spec := range specs {
		window, ok := factoryLookup(pool, spec.key).(map[string]interface{})
		if !ok {
			continue
		}
		percent, ok := factoryNumber(factoryLookup(window, "usedPercent"))
		if !ok {
			continue
		}
		resetAt := factoryWindowReset(window, nowTime)
		if resetAt != "" {
			if parsed, ok := parseFlexTime(resetAt); ok && parsed.Before(nowTime) {
				percent = 0
			}
		}
		percent = clampPercent(percent)
		windows = append(windows, Window{
			Key:     keyPrefix + spec.key,
			Label:   Lit(labelPrefix + spec.label),
			Percent: percent,
			Status:  normalizeStatus("", percent),
			ResetAt: formatFlexTime(resetAt),
		})
	}
	return windows
}

func factoryPoolHasData(pool map[string]interface{}) bool {
	for _, key := range []string{"five-hour", "weekly", "monthly"} {
		window, ok := factoryLookup(pool, key).(map[string]interface{})
		if !ok {
			continue
		}
		if percent, ok := factoryNumber(factoryLookup(window, "usedPercent")); ok && percent > 0 {
			return true
		}
		if factoryLookup(window, "windowEnd") != nil || factoryLookup(window, "secondsRemaining") != nil {
			return true
		}
	}
	return false
}

func factoryWindowReset(window map[string]interface{}, nowTime time.Time) string {
	if seconds, ok := factoryNumber(factoryLookup(window, "secondsRemaining")); ok && seconds > 0 {
		return strconv.FormatInt(nowTime.Add(time.Duration(seconds)*time.Second).UnixMilli(), 10)
	}
	return factoryTimeText(factoryLookup(window, "windowEnd"))
}

// factoryUsageWindows 读取旧版 subscription/usage 的 standard 与 premium。
func factoryUsageWindows(usage map[string]interface{}) []Window {
	if usage == nil {
		return nil
	}
	reset := factoryTimeText(factoryLookup(usage, "endDate"))
	windows := make([]Window, 0, 2)
	add := func(key string, label Localized, objectKey string) {
		object, _ := factoryLookup(usage, objectKey).(map[string]interface{})
		if object == nil {
			return
		}
		percent, ok := factoryUsagePercent(object)
		if !ok {
			return
		}
		windows = append(windows, Window{
			Key:     key,
			Label:   label,
			Percent: percent,
			Status:  normalizeStatus("", percent),
			Detail:  Lit(factoryUsageDetail(object)),
			ResetAt: formatFlexTime(reset),
		})
	}
	add("standard", Msg("quota.field.standard-tokens"), "standard")
	add("premium", Msg("quota.field.premium-tokens"), "premium")
	return windows
}

func factoryUsagePercent(object map[string]interface{}) (float64, bool) {
	used, hasUsed := factoryNumber(factoryLookup(object, "userTokens"))
	limit, hasLimit := factoryNumber(factoryLookup(object, "totalAllowance"))
	if ratio, ok := factoryNumber(factoryLookup(object, "usedRatio")); ok && !(ratio == 0 && hasUsed && used > 0 && hasLimit && limit > 0) {
		if ratio >= 0 && ratio <= 1 {
			return clampPercent(ratio * 100), true
		}
		if ratio > 1 {
			return clampPercent(ratio), true
		}
	}
	if hasUsed && hasLimit && limit > 0 {
		return percentFromUsed(used, limit), true
	}
	return 0, false
}

func factoryUsageDetail(object map[string]interface{}) string {
	used, hasUsed := factoryNumber(factoryLookup(object, "userTokens"))
	limit, hasLimit := factoryNumber(factoryLookup(object, "totalAllowance"))
	if hasUsed && hasLimit && limit > 0 {
		return factoryAmount(used) + " / " + factoryAmount(limit) + " tokens"
	}
	return ""
}

func factoryAmount(value float64) string {
	if value == float64(int64(value)) {
		return strconv.FormatInt(int64(value), 10)
	}
	return strconv.FormatFloat(value, 'f', 2, 64)
}

func factoryLookup(object map[string]interface{}, keys ...string) interface{} {
	if object == nil {
		return nil
	}
	for _, key := range keys {
		if value, ok := object[key]; ok {
			return value
		}
	}
	for _, key := range keys {
		wanted := qwenCloudNormalizeKey(key)
		for candidate, value := range object {
			if qwenCloudNormalizeKey(candidate) == wanted {
				return value
			}
		}
	}
	return nil
}

func factoryText(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func factoryNumber(value interface{}) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return number, err == nil
	default:
		return 0, false
	}
}

func factoryBool(value interface{}) (bool, bool) {
	switch typed := value.(type) {
	case bool:
		return typed, true
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true"), true
	default:
		return false, false
	}
}

func factoryTimeText(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}
