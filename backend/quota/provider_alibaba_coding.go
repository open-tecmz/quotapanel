package quota

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	alibabaCodingIntlBase = "https://modelstudio.console.alibabacloud.com"
	alibabaCodingCNBase   = "https://bailian.console.aliyun.com"

	alibabaCodingBrowserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"
)

func init() { Register(alibabaCodingProvider{}) }

type alibabaCodingProvider struct{}

func (alibabaCodingProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "alibaba-coding",
		Name:        T("阿里云 Coding Plan", "Alibaba Cloud Coding Plan"),
		Description: T("查询阿里云 Coding Plan 的 5 小时、每周与月度配额", "Queries Alibaba Cloud Coding Plan 5-hour, weekly, and monthly quotas"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     T("请输入阿里云 DashScope / Coding Plan API Key", "Enter the Alibaba Cloud DashScope / Coding Plan API key"),
		DocsURL:     "https://bailian.console.aliyun.com",
	}
}

type alibabaCodingRegion struct {
	base            string
	currentRegionID string
	commodityCode   string
	referer         string
}

func alibabaCodingRegions(intlBase, cnBase string) (intl, cn alibabaCodingRegion) {
	base := strings.TrimRight(strings.TrimSpace(intlBase), "/")
	if base == "" {
		base = alibabaCodingIntlBase
	}
	intl = alibabaCodingRegion{
		base:            base,
		currentRegionID: "ap-southeast-1",
		commodityCode:   "sfm_codingplan_public_intl",
		referer:         base + "/ap-southeast-1/?tab=coding-plan",
	}
	base = strings.TrimRight(strings.TrimSpace(cnBase), "/")
	if base == "" {
		base = alibabaCodingCNBase
	}
	cn = alibabaCodingRegion{
		base:            base,
		currentRegionID: "cn-beijing",
		commodityCode:   "sfm_codingplan_public_cn",
		referer:         base + "/cn-beijing/?tab=model",
	}
	return intl, cn
}

// alibabaCodingFailure 区分「换区域可以再试」与「Key 或区域本身不支持」两类错误。
type alibabaCodingFailure struct {
	message   string
	retryable bool
}

func (e *alibabaCodingFailure) Error() string { return e.message }

func (alibabaCodingProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryAlibabaCoding(qc, alibabaCodingIntlBase, alibabaCodingCNBase)
}

func queryAlibabaCoding(qc *QueryContext, intlBase, cnBase string) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("缺少账号信息", "Missing account information"))
	}
	key := strings.TrimSpace(qc.Account.Key)
	if key == "" {
		return nil, fmt.Errorf("%s", T("请输入阿里云 Coding Plan API Key", "Enter the Alibaba Cloud Coding Plan API key"))
	}
	intl, cn := alibabaCodingRegions(intlBase, cnBase)
	snap, err := alibabaCodingFetch(qc, key, intl)
	if err == nil {
		return snap, nil
	}
	var failure *alibabaCodingFailure
	if errors.As(err, &failure) && failure.retryable {
		return alibabaCodingFetch(qc, key, cn)
	}
	return nil, err
}

func alibabaCodingFetch(qc *QueryContext, key string, region alibabaCodingRegion) (*Snapshot, error) {
	body := map[string]interface{}{
		"queryCodingPlanInstanceInfoRequest": map[string]interface{}{
			"commodityCode": region.commodityCode,
		},
	}
	headers := map[string]string{
		"Authorization":       "Bearer " + key,
		"x-api-key":           key,
		"X-DashScope-API-Key": key,
		"Accept":              "application/json",
		"Content-Type":        "application/json",
		"User-Agent":          alibabaCodingBrowserUA,
		"Origin":              region.base,
		"Referer":             region.referer,
	}
	var payload map[string]interface{}
	if err := httpPostJSON(alibabaCodingQuotaURL(region.base, region.currentRegionID), headers, body, &payload); err != nil {
		text := err.Error()
		switch {
		case strings.Contains(text, "HTTP 401"), strings.Contains(text, "HTTP 403"):
			return nil, &alibabaCodingFailure{message: T("Key 无效或该区域不支持用 Key 查询，可改用控制台 Cookie", "Key is invalid or this region does not support key queries; try the console cookie instead")}
		case strings.Contains(text, "HTTP 404"):
			return nil, &alibabaCodingFailure{message: T("该区域没有可用的 Coding Plan 订阅（HTTP 404）", "No Coding Plan subscription is available in this region (HTTP 404)"), retryable: true}
		default:
			return nil, fmt.Errorf(T("阿里云 Coding Plan 查询失败: %s", "Alibaba Cloud Coding Plan query failed: %s"), truncateText(text, 300))
		}
	}
	if err := alibabaCodingBusinessError(payload); err != nil {
		return nil, err
	}

	now := time.Now()
	instances := alibabaCodingFindInstances(payload)
	instance := alibabaCodingPickInstance(instances, now)
	quota := alibabaCodingFindQuotaInfo(instance, payload)
	if quota == nil {
		return nil, fmt.Errorf("%s", T("阿里云 Coding Plan 未返回额度数据", "Alibaba Cloud Coding Plan returned no quota data"))
	}
	plan := alibabaCodingPlanName(instance)
	if plan == "" {
		plan = alibabaCodingPlanName(payload)
	}
	if plan == "" {
		plan = "Coding Plan"
	}

	windows := alibabaCodingWindows(quota)
	if len(windows) == 0 {
		return nil, fmt.Errorf("%s", T("阿里云 Coding Plan 未返回可展示的额度窗口", "Alibaba Cloud Coding Plan returned no displayable quota windows"))
	}
	snap := &Snapshot{
		Provider:  "alibaba-coding",
		Plan:      plan,
		Status:    "ok",
		Windows:   windows,
		Balances:  []Stat{},
		Stats:     []Stat{},
		UpdatedAt: now,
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

func alibabaCodingQuotaURL(base, currentRegionID string) string {
	parsed, err := url.Parse(strings.TrimRight(base, "/") + "/data/api.json")
	if err != nil {
		return strings.TrimRight(base, "/") + "/data/api.json"
	}
	query := parsed.Query()
	query.Set("action", "zeldaEasy.broadscope-bailian.codingPlan.queryCodingPlanInstanceInfoV2")
	query.Set("product", "broadscope-bailian")
	query.Set("api", "queryCodingPlanInstanceInfoV2")
	query.Set("currentRegionId", currentRegionID)
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// alibabaCodingBusinessError 把业务错误码翻译成可读提示，并标记能否换区域重试。
func alibabaCodingBusinessError(payload map[string]interface{}) error {
	containers := []map[string]interface{}{payload}
	for _, key := range []string{"data", "successResponse", "success_response"} {
		if nested := alibabaCodingObject(payload[key]); nested != nil {
			containers = append(containers, nested)
		}
	}
	for _, container := range containers {
		if code, ok := alibabaCodingInt(alibabaCodingField(container, "statusCode", "status_code")); ok && code != 0 && code != 200 {
			return alibabaCodingBusinessFailure(container, code)
		}
		if text := strings.TrimSpace(alibabaCodingString(alibabaCodingField(container, "code", "status"))); text != "" {
			lower := strings.ToLower(text)
			if strings.Contains(lower, "needlogin") || lower == "console_need_login" {
				return &alibabaCodingFailure{message: T("该区域请改用控制台 Cookie 查询", "Use the console cookie for this region")}
			}
			if numeric, err := strconv.Atoi(text); err == nil && numeric != 0 && numeric != 200 {
				return alibabaCodingBusinessFailure(container, numeric)
			}
		}
	}
	return nil
}

func alibabaCodingBusinessFailure(container map[string]interface{}, code int) error {
	message := strings.TrimSpace(alibabaCodingString(alibabaCodingField(container, "statusMessage", "status_msg", "message", "msg")))
	lower := strings.ToLower(message)
	if code == 401 || code == 403 || strings.Contains(lower, "api key") || strings.Contains(lower, "unauthorized") {
		return &alibabaCodingFailure{message: T("Key 无效或该区域不支持用 Key 查询，可改用控制台 Cookie", "Key is invalid or this region does not support key queries; try the console cookie instead")}
	}
	if strings.Contains(lower, "needlogin") || strings.Contains(lower, "log in") || strings.Contains(lower, "login") ||
		strings.Contains(lower, "console session") {
		return &alibabaCodingFailure{message: T("该区域请改用控制台 Cookie 查询", "Use the console cookie for this region")}
	}
	if strings.Contains(lower, "not found") || strings.Contains(lower, "no such") ||
		strings.Contains(lower, "region") || strings.Contains(lower, "commodity") {
		if message == "" {
			message = Tf("业务码 %d", "business code %d", code)
		}
		return &alibabaCodingFailure{message: T("该区域没有可用的 Coding Plan 订阅: ", "No Coding Plan subscription is available in this region: ") + truncateText(message, 160), retryable: true}
	}
	if message == "" {
		message = Tf("业务码 %d", "business code %d", code)
	}
	return &alibabaCodingFailure{message: T("阿里云 Coding Plan 查询失败: ", "Alibaba Cloud Coding Plan query failed: ") + truncateText(message, 160)}
}

type alibabaCodingWindowSpec struct {
	key, label string
	usedKeys   []string
	totalKeys  []string
	resetKeys  []string
}

func alibabaCodingWindowSpecList() []alibabaCodingWindowSpec {
	return []alibabaCodingWindowSpec{
		{
			key:       "five-hour",
			label:     T("5 小时", "5h"),
			usedKeys:  []string{"per5HourUsedQuota", "perFiveHourUsedQuota"},
			totalKeys: []string{"per5HourTotalQuota", "perFiveHourTotalQuota"},
			resetKeys: []string{"per5HourQuotaNextRefreshTime", "perFiveHourQuotaNextRefreshTime"},
		},
		{
			key:       "weekly",
			label:     T("每周", "Weekly"),
			usedKeys:  []string{"perWeekUsedQuota"},
			totalKeys: []string{"perWeekTotalQuota"},
			resetKeys: []string{"perWeekQuotaNextRefreshTime"},
		},
		{
			key:       "monthly",
			label:     T("月度", "Monthly"),
			usedKeys:  []string{"perBillMonthUsedQuota", "perMonthUsedQuota"},
			totalKeys: []string{"perBillMonthTotalQuota", "perMonthTotalQuota"},
			resetKeys: []string{"perBillMonthQuotaNextRefreshTime", "perMonthQuotaNextRefreshTime"},
		},
	}
}

func alibabaCodingWindows(quota map[string]interface{}) []Window {
	specs := alibabaCodingWindowSpecList()
	windows := make([]Window, 0, len(specs))
	for _, spec := range specs {
		used, usedOK := alibabaCodingFloat(alibabaCodingField(quota, spec.usedKeys...))
		total, totalOK := alibabaCodingFloat(alibabaCodingField(quota, spec.totalKeys...))
		if !usedOK || !totalOK || total <= 0 {
			continue
		}
		percent := percentFromUsed(used, total)
		windows = append(windows, Window{
			Key:     spec.key,
			Label:   spec.label,
			Percent: percent,
			Status:  normalizeStatus("", percent),
			Detail:  fmt.Sprintf("%.0f / %.0f", used, total),
			ResetAt: formatFlexTime(alibabaCodingTimeText(alibabaCodingField(quota, spec.resetKeys...))),
		})
	}
	return windows
}

func alibabaCodingFindInstances(root map[string]interface{}) []map[string]interface{} {
	list := alibabaCodingFindArray(root, "codingPlanInstanceInfos", "coding_plan_instance_infos")
	if list == nil {
		return nil
	}
	instances := make([]map[string]interface{}, 0, len(list))
	for _, item := range list {
		if instance := alibabaCodingObject(item); instance != nil {
			instances = append(instances, instance)
		}
	}
	return instances
}

func alibabaCodingPickInstance(instances []map[string]interface{}, now time.Time) map[string]interface{} {
	if len(instances) == 0 {
		return nil
	}
	var first, best map[string]interface{}
	bestScore := -2
	for _, instance := range instances {
		if first == nil {
			first = instance
		}
		score := alibabaCodingActiveScore(instance, now)
		if score > bestScore {
			best = instance
			bestScore = score
		}
	}
	if bestScore > 0 {
		return best
	}
	return first
}

func alibabaCodingActiveScore(instance map[string]interface{}, now time.Time) int {
	status := strings.ToUpper(strings.TrimSpace(alibabaCodingString(alibabaCodingField(instance, "status", "instanceStatus"))))
	switch status {
	case "VALID", "ACTIVE":
		return 3
	case "EXPIRED", "INVALID", "INACTIVE", "DISABLED", "TERMINATED", "STOPPED":
		return -1
	}
	if active, ok := alibabaCodingBool(alibabaCodingField(instance, "isActive", "active")); ok {
		if active {
			return 3
		}
		return -1
	}
	if expiry, ok := parseFlexTime(alibabaCodingTimeText(alibabaCodingField(instance, "endTime", "periodEndTime", "expireTime", "expirationTime"))); ok && expiry.After(now) {
		return 1
	}
	return 0
}

func alibabaCodingFindQuotaInfo(instance, root map[string]interface{}) map[string]interface{} {
	if instance != nil {
		for _, key := range []string{"codingPlanQuotaInfo", "coding_plan_quota_info"} {
			if quota := alibabaCodingObject(instance[key]); quota != nil {
				return quota
			}
		}
		if alibabaCodingHasQuotaKeys(instance) {
			return instance
		}
	}
	for _, key := range []string{"codingPlanQuotaInfo", "coding_plan_quota_info"} {
		if quota := alibabaCodingObject(root[key]); quota != nil {
			return quota
		}
	}
	if alibabaCodingHasQuotaKeys(root) {
		return root
	}
	return alibabaCodingFindObjectWithQuotaKeys(root)
}

var alibabaCodingQuotaKeys = []string{
	"per5HourUsedQuota", "per5HourTotalQuota",
	"perWeekUsedQuota", "perWeekTotalQuota",
	"perBillMonthUsedQuota", "perBillMonthTotalQuota",
}

func alibabaCodingHasQuotaKeys(object map[string]interface{}) bool {
	for _, key := range alibabaCodingQuotaKeys {
		if _, ok := object[key]; ok {
			return true
		}
	}
	return false
}

func alibabaCodingFindObjectWithQuotaKeys(value interface{}) map[string]interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		if alibabaCodingHasQuotaKeys(typed) {
			return typed
		}
		for _, child := range typed {
			if found := alibabaCodingFindObjectWithQuotaKeys(child); found != nil {
				return found
			}
		}
	case []interface{}:
		for _, child := range typed {
			if found := alibabaCodingFindObjectWithQuotaKeys(child); found != nil {
				return found
			}
		}
	}
	return nil
}

func alibabaCodingFindArray(value interface{}, keys ...string) []interface{} {
	object := alibabaCodingObject(value)
	if object == nil {
		return nil
	}
	if found := alibabaCodingField(object, keys...); found != nil {
		if list, ok := found.([]interface{}); ok {
			return list
		}
	}
	for _, child := range object {
		if nested := alibabaCodingFindArray(child, keys...); nested != nil {
			return nested
		}
	}
	return nil
}

func alibabaCodingPlanName(value map[string]interface{}) string {
	if value == nil {
		return ""
	}
	for _, key := range []string{"planName", "plan_name", "instanceName", "instance_name", "packageName", "package_name"} {
		if text := strings.TrimSpace(alibabaCodingString(value[key])); text != "" {
			return text
		}
	}
	for _, child := range value {
		if nested := alibabaCodingObject(child); nested != nil {
			if text := alibabaCodingPlanName(nested); text != "" {
				return text
			}
		}
	}
	return ""
}

// alibabaCodingField 按精确键名查找，找不到时再按「忽略大小写与非字母数字」匹配。
func alibabaCodingField(object map[string]interface{}, keys ...string) interface{} {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			return value
		}
	}
	for _, key := range keys {
		wanted := alibabaCodingNormalizeKey(key)
		for candidate, value := range object {
			if alibabaCodingNormalizeKey(candidate) == wanted {
				return value
			}
		}
	}
	return nil
}

func alibabaCodingNormalizeKey(key string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(key) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func alibabaCodingObject(value interface{}) map[string]interface{} {
	object, _ := value.(map[string]interface{})
	return object
}

func alibabaCodingString(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func alibabaCodingFloat(value interface{}) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(strings.ReplaceAll(typed, ",", "")), 64)
		return number, err == nil
	case nil:
		return 0, false
	default:
		return 0, false
	}
}

func alibabaCodingInt(value interface{}) (int, bool) {
	number, ok := alibabaCodingFloat(value)
	if !ok {
		return 0, false
	}
	return int(number), true
}

func alibabaCodingBool(value interface{}) (bool, bool) {
	switch typed := value.(type) {
	case bool:
		return typed, true
	case float64:
		return typed != 0, true
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "true", "1", "yes", "active", "valid":
			return true, true
		case "false", "0", "no", "inactive", "invalid", "expired":
			return false, true
		}
	}
	return false, false
}

func alibabaCodingTimeText(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}
