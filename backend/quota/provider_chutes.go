package quota

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const chutesAPIBase = "https://api.chutes.ai"

type chutesAuthError struct{}

func (chutesAuthError) Error() string {
	return T("Chutes API Key 无效或已过期", "Chutes API key is invalid or expired")
}

var errChutesAuth = chutesAuthError{}

func init() { Register(chutesProvider{}) }

type chutesProvider struct{}

func (chutesProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "chutes",
		Name:        "Chutes",
		Description: T("查询 Chutes 的 4 小时与月度额度", "Queries Chutes 4-hour and monthly quotas"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     T("请输入 Chutes API Key", "Enter Chutes API Key"),
		DocsURL:     "https://chutes.ai",
	}
}

func (chutesProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryChutes(qc, chutesAPIBase)
}

func queryChutes(qc *QueryContext, base string) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("缺少账号信息", "Missing account information"))
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = chutesAPIBase
	}
	headers := map[string]string{
		"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key),
		"Accept":        "application/json",
	}

	var usage map[string]interface{}
	if err := httpGetJSON(base+"/users/me/subscription_usage", headers, &usage); err != nil {
		if chutesIsAuthError(err) {
			return nil, errChutesAuth
		}
		return nil, fmt.Errorf(T("Chutes 查询失败: %s", "Chutes query failed: %s"), truncateText(err.Error(), 300))
	}

	plan := chutesPlanName(usage)
	subscription, _ := chutesObject(usage["subscription"])
	windows := chutesUsageWindows(usage, subscription)
	if len(windows) == 0 {
		fallback, err := chutesFallbackWindows(base, headers)
		if err != nil {
			return nil, err
		}
		windows = fallback
	}
	if len(windows) == 0 {
		return nil, fmt.Errorf("%s", T("Chutes 未返回额度窗口", "Chutes returned no quota windows"))
	}

	if plan == "" {
		plan = "Chutes"
	}
	snap := &Snapshot{
		Provider:  "chutes",
		Plan:      plan,
		Status:    "ok",
		Windows:   windows,
		Balances:  []Stat{},
		Stats:     []Stat{},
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

func chutesIsAuthError(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "HTTP 401") || strings.Contains(text, "HTTP 403")
}

func chutesPlanName(usage map[string]interface{}) string {
	subscription, _ := chutesObject(usage["subscription"])
	for _, object := range []map[string]interface{}{subscription, usage} {
		if object == nil {
			continue
		}
		for _, key := range []string{"plan_name", "plan", "tier", "subscription_plan", "subscription_tier"} {
			if text := strings.TrimSpace(chutesString(chutesField(object, key))); text != "" {
				return text
			}
		}
	}
	return ""
}

// chutesUsageWindows 读取 subscription_usage 里的 rolling_window 与 monthly。
func chutesUsageWindows(usage, subscription map[string]interface{}) []Window {
	periodEnd := ""
	if subscription != nil {
		periodEnd = chutesResetText(subscription)
	}
	windows := make([]Window, 0, 2)
	if rolling, ok := chutesObject(usage["rolling_window"]); ok {
		if window, ok := chutesQuotaWindow(rolling, "four-hour", T("4 小时", "4h"), "requests", periodEnd); ok {
			windows = append(windows, window)
		}
	}
	if monthly, ok := chutesObject(usage["monthly"]); ok {
		if window, ok := chutesQuotaWindow(monthly, "monthly", T("月度", "Monthly"), "credits", periodEnd); ok {
			windows = append(windows, window)
		}
	}
	return windows
}

// chutesFallbackWindows 在 subscription_usage 没有窗口时读取 /users/me/quotas，
// 并对每个条目请求 /users/me/quota_usage/{id}；鉴权错误必须冒泡。
func chutesFallbackWindows(base string, headers map[string]string) ([]Window, error) {
	var raw interface{}
	if err := httpGetJSON(base+"/users/me/quotas", headers, &raw); err != nil {
		if chutesIsAuthError(err) {
			return nil, errChutesAuth
		}
		return nil, fmt.Errorf("%s", T("Chutes 未返回额度窗口", "Chutes returned no quota windows"))
	}
	definitions := chutesQuotaList(raw)
	windows := make([]Window, 0, len(definitions))
	seen := map[string]bool{}
	for _, definition := range definitions {
		id := chutesQuotaID(definition)
		merged := chutesCloneObject(definition)
		if id != "" {
			var usageRaw interface{}
			if err := httpGetJSON(base+"/users/me/quota_usage/"+url.PathEscape(id), headers, &usageRaw); err != nil {
				if chutesIsAuthError(err) {
					return nil, errChutesAuth
				}
			} else if usage := chutesQuotaUsageObject(usageRaw); usage != nil {
				for key, value := range usage {
					merged[key] = value
				}
			}
		}
		window, ok := chutesFallbackWindow(merged)
		if !ok || seen[window.Key] {
			continue
		}
		seen[window.Key] = true
		windows = append(windows, window)
		if len(windows) >= 8 {
			break
		}
	}
	return windows, nil
}

func chutesQuotaList(raw interface{}) []map[string]interface{} {
	if list, ok := raw.([]interface{}); ok {
		return chutesObjectList(list)
	}
	root, ok := chutesObject(raw)
	if !ok {
		return nil
	}
	for _, key := range []string{"quotas", "quota", "data", "entries", "limits", "usage"} {
		value := chutesField(root, key)
		if list, ok := value.([]interface{}); ok {
			return chutesObjectList(list)
		}
		if object, ok := chutesObject(value); ok {
			if nested, ok := object["quotas"].([]interface{}); ok {
				return chutesObjectList(nested)
			}
		}
	}
	return nil
}

func chutesObjectList(list []interface{}) []map[string]interface{} {
	objects := make([]map[string]interface{}, 0, len(list))
	for _, item := range list {
		if object, ok := chutesObject(item); ok {
			objects = append(objects, object)
		}
	}
	return objects
}

func chutesQuotaID(definition map[string]interface{}) string {
	for _, key := range []string{"chute_id", "chuteId", "id"} {
		if text := strings.TrimSpace(chutesString(chutesField(definition, key))); text != "" {
			return text
		}
	}
	return ""
}

func chutesQuotaUsageObject(raw interface{}) map[string]interface{} {
	object, ok := chutesObject(raw)
	if !ok {
		return nil
	}
	for _, key := range []string{"data", "result"} {
		if nested, ok := chutesObject(object[key]); ok {
			return nested
		}
	}
	return object
}

func chutesFallbackWindow(quota map[string]interface{}) (Window, bool) {
	parsed, ok := chutesParseQuota(quota)
	if !ok {
		return Window{}, false
	}
	label := parsed.label
	if label == "" {
		label = T("额度", "Quota")
	}
	lower := strings.ToLower(label + " " + parsed.unit)
	key := ""
	switch {
	case strings.Contains(lower, "rolling"), strings.Contains(lower, "4h"), strings.Contains(lower, "4-hour"),
		strings.Contains(lower, "four hour"), parsed.minutes == 240:
		key, label = "four-hour", T("4 小时", "4h")
	case strings.Contains(lower, "month"), strings.Contains(lower, "billing"), strings.Contains(lower, "subscription"),
		parsed.minutes >= 40320:
		key, label = "monthly", T("月度", "Monthly")
	default:
		key = "quota-" + chutesSlug(parsed.label)
	}
	if key == "quota-" {
		key = "quota-" + strconv.Itoa(int(parsed.percent))
	}
	unit := parsed.unit
	if unit == "" {
		unit = "credits"
	}
	return Window{
		Key:     key,
		Label:   label,
		Percent: parsed.percent,
		Status:  normalizeStatus("", parsed.percent),
		Detail:  chutesDetail(parsed, unit),
		ResetAt: formatFlexTime(parsed.reset),
	}, true
}

func chutesSlug(raw string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			builder.WriteRune(r)
		case r == ' ' || r == '-' || r == '_':
			builder.WriteRune('-')
		}
	}
	return strings.Trim(builder.String(), "-")
}

func chutesQuotaWindow(object map[string]interface{}, key, label, defaultUnit, fallbackReset string) (Window, bool) {
	parsed, ok := chutesParseQuota(object)
	if !ok {
		return Window{}, false
	}
	unit := parsed.unit
	if unit == "" {
		unit = defaultUnit
	}
	reset := parsed.reset
	if reset == "" {
		reset = fallbackReset
	}
	return Window{
		Key:     key,
		Label:   label,
		Percent: parsed.percent,
		Status:  normalizeStatus("", parsed.percent),
		Detail:  chutesDetail(parsed, unit),
		ResetAt: formatFlexTime(reset),
	}, true
}

func chutesDetail(parsed chutesQuotaValues, unit string) string {
	if !parsed.hasUsed || !parsed.hasLimit || parsed.limit <= 0 {
		return ""
	}
	return chutesAmount(parsed.used) + " / " + chutesAmount(parsed.limit) + " " + unit
}

type chutesQuotaValues struct {
	label    string
	unit     string
	used     float64
	limit    float64
	hasUsed  bool
	hasLimit bool
	percent  float64
	minutes  float64
	reset    string
}

func chutesParseQuota(quota map[string]interface{}) (chutesQuotaValues, bool) {
	var parsed chutesQuotaValues
	parsed.label = chutesLabel(quota)
	parsed.unit = strings.TrimSpace(chutesString(chutesField(quota, "unit", "units", "currency", "quota_unit")))
	parsed.minutes = chutesWindowMinutes(quota)
	parsed.reset = chutesResetText(quota)

	limit, hasLimit := chutesFirstNumber(quota,
		"limit", "cap", "max", "maximum", "quota", "quota_limit", "monthly_cap", "monthly_limit",
		"request_limit", "token_limit", "hard_limit", "total")
	used, hasUsed := chutesFirstNumber(quota,
		"used", "usage", "used_amount", "consumed", "consumed_amount", "current", "current_usage",
		"requests", "request_count", "tokens", "token_usage", "monthly_usage")
	remaining, hasRemaining := chutesFirstNumber(quota, "remaining", "available", "balance", "left", "remaining_amount", "available_amount")
	if !hasLimit && hasUsed && hasRemaining {
		limit, hasLimit = used+remaining, true
	}
	if !hasUsed && hasLimit && hasRemaining {
		used, hasUsed = limit-remaining, true
	}

	percentUsed, hasPercentUsed := chutesFirstNumber(quota, "percent_used", "usage_percent", "used_percent", "utilization", "utilization_percent")
	percentRemaining, hasPercentRemaining := chutesFirstNumber(quota, "percent_remaining", "remaining_percent")
	switch {
	case hasPercentUsed:
		parsed.percent = chutesNormalizePercent(percentUsed)
	case hasPercentRemaining:
		parsed.percent = clampPercent(100 - chutesNormalizePercent(percentRemaining))
	case hasLimit && hasUsed && limit > 0:
		parsed.percent = percentFromUsed(used, limit)
	default:
		return chutesQuotaValues{}, false
	}
	parsed.used, parsed.limit = used, limit
	parsed.hasUsed, parsed.hasLimit = hasUsed, hasLimit
	return parsed, true
}

func chutesNormalizePercent(value float64) float64 {
	if value >= 0 && value <= 1 {
		value *= 100
	}
	return clampPercent(value)
}

func chutesLabel(quota map[string]interface{}) string {
	for _, key := range []string{"label", "name", "title", "type", "quota_type", "period", "window", "window_name"} {
		if text := strings.TrimSpace(chutesString(chutesField(quota, key))); text != "" {
			return text
		}
	}
	return ""
}

func chutesResetText(quota map[string]interface{}) string {
	for _, key := range []string{
		"reset_at", "resets_at", "reset_time", "next_reset_at", "renews_at", "renewal_at",
		"period_end", "current_period_end", "expires_at", "window_end", "end_time",
	} {
		if text := strings.TrimSpace(chutesTimeText(chutesField(quota, key))); text != "" {
			return text
		}
	}
	return ""
}

func chutesWindowMinutes(quota map[string]interface{}) float64 {
	for _, spec := range []struct {
		keys       []string
		multiplier float64
	}{
		{[]string{"window_minutes", "period_minutes", "duration_minutes"}, 1},
		{[]string{"window_hours", "period_hours", "duration_hours"}, 60},
		{[]string{"window_days", "period_days", "duration_days"}, 1440},
		{[]string{"window_seconds", "period_seconds", "duration_seconds"}, 1.0 / 60},
	} {
		if value, ok := chutesFirstNumber(quota, spec.keys...); ok && value > 0 {
			return value * spec.multiplier
		}
	}
	text := strings.ToLower(strings.TrimSpace(chutesString(chutesField(quota, "window", "period", "interval", "duration"))))
	if text == "" {
		return 0
	}
	numberText := strings.TrimRightFunc(text, func(r rune) bool { return r < '0' || r > '9' })
	number, err := strconv.ParseFloat(numberText, 64)
	if err != nil || number <= 0 {
		return 0
	}
	unit := strings.TrimSpace(strings.TrimPrefix(text, numberText))
	switch {
	case strings.HasPrefix(unit, "min"):
		return number
	case strings.HasPrefix(unit, "hour"), strings.HasPrefix(unit, "hr"), unit == "h":
		return number * 60
	case strings.HasPrefix(unit, "day"), unit == "d":
		return number * 1440
	case strings.HasPrefix(unit, "month"), unit == "mo":
		return number * 43200
	}
	return 0
}

func chutesFirstNumber(object map[string]interface{}, keys ...string) (float64, bool) {
	for _, key := range keys {
		if value, ok := chutesNumber(chutesField(object, key)); ok {
			return value, true
		}
	}
	return 0, false
}

func chutesNumber(value interface{}) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case string:
		cleaned := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(typed, ",", ""), "$", ""), "%", ""))
		if cleaned == "" {
			return 0, false
		}
		number, err := strconv.ParseFloat(cleaned, 64)
		return number, err == nil
	default:
		return 0, false
	}
}

func chutesString(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func chutesTimeText(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func chutesAmount(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func chutesObject(value interface{}) (map[string]interface{}, bool) {
	object, ok := value.(map[string]interface{})
	return object, ok
}

func chutesCloneObject(object map[string]interface{}) map[string]interface{} {
	clone := make(map[string]interface{}, len(object)+4)
	for key, value := range object {
		clone[key] = value
	}
	return clone
}

// chutesField 先按精确键名、再按忽略大小写与符号的键名查找。
func chutesField(object map[string]interface{}, keys ...string) interface{} {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			return value
		}
	}
	for _, key := range keys {
		wanted := chutesNormalizeKey(key)
		for candidate, value := range object {
			if chutesNormalizeKey(candidate) == wanted {
				return value
			}
		}
	}
	return nil
}

func chutesNormalizeKey(key string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(key) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}
