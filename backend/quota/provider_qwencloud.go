package quota

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	qwenCloudDashboardBase = "https://home.qwencloud.com"
	qwenCloudDataBase      = "https://cs-data.qwencloud.com"

	qwenCloudDashboardPath = "/billing/subscription/token-plan-individual"
	qwenCloudUserInfoPath  = "/tool/user/info.json"

	qwenCloudUsageAPI        = "zeldaHttp.apikeyMgr./tokenplan/personal/api/v2/usage"
	qwenCloudSubscriptionAPI = "zeldaHttp.apikeyMgr./tokenplan/personal/api/v2/subscription"
	qwenCloudQuotaConfigAPI  = "zeldaHttp.apikeyMgr./tokenplan/personal/api/v2/quota-config"

	qwenCloudConsoleAction  = "IntlBroadScopeAspnGateway"
	qwenCloudConsoleProduct = "sfm_bailian"
	qwenCloudRegion         = "ap-southeast-1"
	qwenCloudLanguage       = "en-US"

	qwenCloudTokenPlanCommodity = "sfm_tokenplansolo_public_intl"

	qwenCloudQueryTimeout = 30 * time.Second
)

var (
	errQwenCloudCookieIncomplete = localizedError{Zh: "Qwen Cloud Cookie 不完整，请粘贴浏览器里的完整 Cookie", En: "Qwen Cloud cookie is incomplete; paste the full cookie from the browser"}
	errQwenCloudCookieExpired    = localizedError{Zh: "Qwen Cloud Cookie 已失效，请重新复制控制台 Cookie", En: "Qwen Cloud cookie expired; copy the console cookie again"}
	errQwenCloudNoQuota          = localizedError{Zh: "Qwen Cloud 未取到额度", En: "Qwen Cloud returned no quota"}
)

var qwenCloudSecTokenPattern = regexp.MustCompile(`(?i)sec[_-]?token["']?\s*[:=]\s*["']([^"']+)["']`)

func init() { Register(qwenCloudProvider{}) }

type qwenCloudProvider struct{}

func (qwenCloudProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "qwen-cloud",
		Name:        "Qwen Cloud Token Plan",
		Description: T("查询 Qwen Cloud Token Plan 的 5 小时、每周与月度配额", "Queries Qwen Cloud Token Plan 5-hour, weekly, and monthly quotas"),
		Mode:        ModeAPI,
		KeyLabel:    T("控制台 Cookie", "Console cookie"),
		KeyHint:     T("从浏览器开发者工具复制整段 Cookie（含 login_aliyunid_ticket 等）", "Copy the full cookie from the browser developer tools (including login_aliyunid_ticket)"),
		DocsURL:     "https://home.qwencloud.com",
	}
}

// qwenCloudOptions 让测试可以注入 dashboard 与数据网关地址。
type qwenCloudOptions struct {
	dashboardBase string
	dataBase      string
}

func defaultQwenCloudOptions() qwenCloudOptions {
	return qwenCloudOptions{
		dashboardBase: qwenCloudDashboardBase,
		dataBase:      qwenCloudDataBase,
	}
}

func (qwenCloudProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryQwenCloud(qc, defaultQwenCloudOptions())
}

func queryQwenCloud(qc *QueryContext, opts qwenCloudOptions) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("缺少账号信息", "Missing account information"))
	}
	cookie := normalizeCookieHeader(qc.Account.Key)
	if cookie == "" || !qwenCloudHasLoginTicket(cookie) {
		return nil, errQwenCloudCookieIncomplete
	}
	opts.dashboardBase = strings.TrimRight(strings.TrimSpace(opts.dashboardBase), "/")
	if opts.dashboardBase == "" {
		opts.dashboardBase = qwenCloudDashboardBase
	}
	opts.dataBase = strings.TrimRight(strings.TrimSpace(opts.dataBase), "/")
	if opts.dataBase == "" {
		opts.dataBase = qwenCloudDataBase
	}

	parent := context.Background()
	if qc.Context != nil {
		parent = qc.Context
	}
	ctx, cancel := context.WithTimeout(parent, qwenCloudQueryTimeout)
	defer cancel()

	secToken, err := qwenCloudResolveSecToken(ctx, opts, cookie)
	if err != nil {
		return nil, err
	}

	usageRaw, err := qwenCloudPostAPI(ctx, opts, cookie, secToken, qwenCloudUsageAPI, nil)
	if err != nil {
		if qwenCloudIsAuthError(err) {
			return nil, errQwenCloudCookieExpired
		}
		return nil, fmt.Errorf(T("Qwen Cloud 查询失败: %s", "Qwen Cloud query failed: %s"), truncateText(err.Error(), 300))
	}
	var usageParsed interface{}
	if err := json.Unmarshal(usageRaw, &usageParsed); err != nil {
		return nil, fmt.Errorf("%s", T("Qwen Cloud 响应解析失败", "Failed to parse the Qwen Cloud response"))
	}
	usage := qwenCloudFindUsageObject(qwenCloudExpand(usageParsed, 0))
	if usage == nil {
		return nil, errQwenCloudNoQuota
	}
	windows := qwenCloudWindows(usage)
	if len(windows) == 0 {
		return nil, errQwenCloudNoQuota
	}

	plan := ""
	totals := qwenCloudTotals{}
	if raw, err := qwenCloudPostAPI(ctx, opts, cookie, secToken, qwenCloudSubscriptionAPI, map[string]interface{}{
		"commodityCode": qwenCloudTokenPlanCommodity,
	}); err == nil {
		plan = qwenCloudPlanName(raw)
	}
	if raw, err := qwenCloudPostAPI(ctx, opts, cookie, secToken, qwenCloudQuotaConfigAPI, nil); err == nil {
		totals = qwenCloudReadQuotaTotals(raw, plan)
	}
	if plan == "" {
		plan = "Qwen Cloud Token Plan"
	}
	qwenCloudApplyTotals(windows, totals)

	snap := &Snapshot{
		Provider:  "qwen-cloud",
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

// qwenCloudHasLoginTicket 检查 Cookie 里是否至少有一个登录票据。
func qwenCloudHasLoginTicket(cookie string) bool {
	for _, name := range []string{"login_aliyunid_ticket", "qwen_sso_ticket", "login_qwencloud_ticket"} {
		if qwenCloudCookieValue(cookie, name) != "" {
			return true
		}
	}
	return false
}

func qwenCloudCookieValue(cookie, name string) string {
	for _, part := range strings.Split(cookie, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, value, ok := strings.Cut(part, "=")
		if ok && strings.EqualFold(strings.TrimSpace(key), name) {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func qwenCloudIsAuthError(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "HTTP 401") || strings.Contains(text, "HTTP 403")
}

func qwenCloudLooksLikeLoginPage(html string) bool {
	lowered := strings.ToLower(html)
	for _, marker := range []string{"signin.aliyun.com", "passport.alibabacloud.com", "login.qwencloud.com"} {
		if strings.Contains(lowered, marker) {
			return true
		}
	}
	return false
}

func qwenCloudExtractSecToken(html string) string {
	match := qwenCloudSecTokenPattern.FindStringSubmatch(html)
	if len(match) < 2 {
		return ""
	}
	return strings.TrimSpace(match[1])
}

// qwenCloudResolveSecToken 依次尝试 dashboard HTML、user-info 接口与 Cookie 内的 sec_token。
func qwenCloudResolveSecToken(ctx context.Context, opts qwenCloudOptions, cookie string) (string, error) {
	dashboardHeaders := map[string]string{
		"Accept": "text/html,application/xhtml+xml",
		"Cookie": cookie,
	}
	if raw, err := qwenCloudDo(ctx, http.MethodGet, opts.dashboardBase+qwenCloudDashboardPath, dashboardHeaders, nil); err == nil {
		html := string(raw)
		if qwenCloudLooksLikeLoginPage(html) {
			return "", errQwenCloudCookieExpired
		}
		if token := qwenCloudExtractSecToken(html); token != "" {
			return token, nil
		}
	}

	userInfoHeaders := map[string]string{
		"Accept": "application/json, text/plain, */*",
		"Cookie": cookie,
	}
	if raw, err := qwenCloudDo(ctx, http.MethodGet, opts.dashboardBase+qwenCloudUserInfoPath, userInfoHeaders, nil); err == nil {
		var parsed interface{}
		if json.Unmarshal(raw, &parsed) == nil {
			expanded := qwenCloudExpand(parsed, 0)
			if token := qwenCloudFindString(expanded, []string{"secToken", "sec_token", "csrfToken", "token"}); token != "" {
				return token, nil
			}
		}
	}

	if token := qwenCloudCookieValue(cookie, "sec_token"); token != "" {
		return token, nil
	}
	return "", errQwenCloudCookieExpired
}

func qwenCloudPostAPI(ctx context.Context, opts qwenCloudOptions, cookie, secToken, api string, extra map[string]interface{}) ([]byte, error) {
	data := make(map[string]interface{}, len(extra)+1)
	for key, value := range extra {
		data[key] = value
	}
	data["cornerstoneParam"] = qwenCloudCornerstone(opts.dashboardBase, cookie)
	params, err := json.Marshal(map[string]interface{}{
		"Api":  api,
		"V":    "1.0",
		"Data": data,
	})
	if err != nil {
		return nil, err
	}

	form := url.Values{}
	form.Set("product", qwenCloudConsoleProduct)
	form.Set("action", qwenCloudConsoleAction)
	form.Set("sec_token", secToken)
	form.Set("region", qwenCloudRegion)
	form.Set("language", qwenCloudLanguage)
	form.Set("params", string(params))

	query := url.Values{}
	query.Set("action", qwenCloudConsoleAction)
	query.Set("product", qwenCloudConsoleProduct)
	query.Set("api", api)
	query.Set("_v", "undefined")
	endpoint := opts.dataBase + "/data/api.json?" + query.Encode()

	return qwenCloudDo(ctx, http.MethodPost, endpoint, qwenCloudAPIHeaders(opts.dashboardBase, cookie), form)
}

func qwenCloudAPIHeaders(dashboardBase, cookie string) map[string]string {
	headers := map[string]string{
		"Content-Type":     "application/x-www-form-urlencoded",
		"Accept":           "application/json, text/plain, */*",
		"Cookie":           cookie,
		"Origin":           dashboardBase,
		"Referer":          dashboardBase + qwenCloudDashboardPath,
		"X-Requested-With": "XMLHttpRequest",
	}
	csrf := qwenCloudCookieValue(cookie, "login_aliyunid_csrf")
	if csrf == "" {
		csrf = qwenCloudCookieValue(cookie, "csrf")
	}
	if csrf != "" {
		headers["x-xsrf-token"] = csrf
		headers["x-csrf-token"] = csrf
	}
	return headers
}

func qwenCloudCornerstone(dashboardBase, cookie string) map[string]interface{} {
	domain := "home.qwencloud.com"
	if parsed, err := url.Parse(dashboardBase); err == nil && parsed.Hostname() != "" {
		domain = parsed.Hostname()
	}
	cornerstone := map[string]interface{}{
		"feTraceId":         qwenCloudTraceID(),
		"feURL":             dashboardBase + qwenCloudDashboardPath,
		"protocol":          "V2",
		"console":           "ONE_CONSOLE",
		"productCode":       "p_efm",
		"domain":            domain,
		"consoleSite":       "QWENCLOUD",
		"userNickName":      "",
		"userPrincipalName": "",
		"xsp_lang":          qwenCloudLanguage,
	}
	if anonymousID := qwenCloudCookieValue(cookie, "cna"); anonymousID != "" {
		cornerstone["X-Anonymous-Id"] = anonymousID
	}
	return cornerstone
}

func qwenCloudTraceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "00000000-0000-4000-8000-000000000000"
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// qwenCloudDo 带 context 执行请求，错误格式与 httpRequestBody 保持一致。
func qwenCloudDo(ctx context.Context, method, endpoint string, headers map[string]string, form url.Values) ([]byte, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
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

// qwenCloudExpand 递归展开以 JSON 字符串内嵌的响应体（DataV2.data 等）。
func qwenCloudExpand(value interface{}, depth int) interface{} {
	if depth > 5 {
		return value
	}
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var parsed interface{}
			if json.Unmarshal([]byte(trimmed), &parsed) == nil {
				return qwenCloudExpand(parsed, depth+1)
			}
		}
		return typed
	case map[string]interface{}:
		expanded := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			expanded[key] = qwenCloudExpand(item, depth+1)
		}
		return expanded
	case []interface{}:
		expanded := make([]interface{}, len(typed))
		for i, item := range typed {
			expanded[i] = qwenCloudExpand(item, depth+1)
		}
		return expanded
	default:
		return value
	}
}

func qwenCloudFindUsageObject(value interface{}) map[string]interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		for _, key := range []string{"per5HourPercentage", "per1WeekPercentage", "per1MonthPercentage"} {
			if _, ok := qwenCloudLookup(typed, key); ok {
				return typed
			}
		}
		for _, item := range typed {
			if found := qwenCloudFindUsageObject(item); found != nil {
				return found
			}
		}
	case []interface{}:
		for _, item := range typed {
			if found := qwenCloudFindUsageObject(item); found != nil {
				return found
			}
		}
	}
	return nil
}

func qwenCloudFindString(value interface{}, keys []string) string {
	switch typed := value.(type) {
	case map[string]interface{}:
		for _, key := range keys {
			if raw, ok := qwenCloudLookup(typed, key); ok {
				if text := strings.TrimSpace(qwenCloudString(raw)); text != "" {
					return text
				}
			}
		}
		for _, item := range typed {
			if text := qwenCloudFindString(item, keys); text != "" {
				return text
			}
		}
	case []interface{}:
		for _, item := range typed {
			if text := qwenCloudFindString(item, keys); text != "" {
				return text
			}
		}
	}
	return ""
}

func qwenCloudWindows(usage map[string]interface{}) []Window {
	windows := make([]Window, 0, 3)
	add := func(key, label, percentKey, resetKey string) {
		raw, ok := qwenCloudLookup(usage, percentKey)
		if !ok {
			return
		}
		ratio, ok := qwenCloudNumber(raw)
		if !ok {
			return
		}
		percent := clampPercent(ratio * 100)
		resetAt := ""
		if rawReset, ok := qwenCloudLookup(usage, resetKey); ok {
			resetAt = formatFlexTime(qwenCloudTimeText(rawReset))
		}
		windows = append(windows, Window{
			Key:     key,
			Label:   label,
			Percent: percent,
			Status:  normalizeStatus("", percent),
			ResetAt: resetAt,
		})
	}
	add("five-hour", T("5 小时", "5h"), "per5HourPercentage", "per5HourResetTime")
	add("weekly", T("每周", "Weekly"), "per1WeekPercentage", "per1WeekResetTime")
	add("monthly", T("月度", "Monthly"), "per1MonthPercentage", "per1MonthResetTime")
	return windows
}

func qwenCloudPlanName(raw []byte) string {
	var parsed interface{}
	if json.Unmarshal(raw, &parsed) != nil {
		return ""
	}
	expanded := qwenCloudExpand(parsed, 0)
	code := strings.ToLower(qwenCloudFindString(expanded, []string{"specCode", "spec_code", "planName", "plan_name"}))
	switch code {
	case "lite", "standard", "pro", "max":
		return strings.ToUpper(code[:1]) + code[1:]
	default:
		return code
	}
}

type qwenCloudTotals struct {
	fiveHour float64
	weekly   float64
	monthly  float64
	hasHour  bool
	hasWeek  bool
	hasMonth bool
}

func qwenCloudReadQuotaTotals(raw []byte, planCode string) qwenCloudTotals {
	code := strings.ToLower(strings.TrimSpace(planCode))
	if code == "" {
		return qwenCloudTotals{}
	}
	var parsed interface{}
	if json.Unmarshal(raw, &parsed) != nil {
		return qwenCloudTotals{}
	}
	expanded := qwenCloudExpand(parsed, 0)
	plan, ok := qwenCloudLookupDeep(expanded, code)
	if !ok {
		return qwenCloudTotals{}
	}
	object, ok := plan.(map[string]interface{})
	if !ok {
		return qwenCloudTotals{}
	}
	var totals qwenCloudTotals
	if value, ok := qwenCloudLookup(object, "five_hour"); ok {
		totals.fiveHour, totals.hasHour = qwenCloudNumber(value)
	}
	if !totals.hasHour {
		if value, ok := qwenCloudLookup(object, "fiveHour"); ok {
			totals.fiveHour, totals.hasHour = qwenCloudNumber(value)
		}
	}
	if value, ok := qwenCloudLookup(object, "weekly"); ok {
		totals.weekly, totals.hasWeek = qwenCloudNumber(value)
	}
	if value, ok := qwenCloudLookup(object, "monthly"); ok {
		totals.monthly, totals.hasMonth = qwenCloudNumber(value)
	}
	return totals
}

func qwenCloudApplyTotals(windows []Window, totals qwenCloudTotals) {
	for i := range windows {
		var total float64
		var ok bool
		switch windows[i].Key {
		case "five-hour":
			total, ok = totals.fiveHour, totals.hasHour
		case "weekly":
			total, ok = totals.weekly, totals.hasWeek
		case "monthly":
			total, ok = totals.monthly, totals.hasMonth
		}
		if !ok || total <= 0 {
			continue
		}
		used := total * windows[i].Percent / 100
		windows[i].Detail = qwenCloudAmount(used) + " / " + qwenCloudAmount(total) + " credits used"
	}
}

func qwenCloudAmount(value float64) string {
	if value == float64(int64(value)) {
		return strconv.FormatInt(int64(value), 10)
	}
	return strconv.FormatFloat(value, 'f', 2, 64)
}

func qwenCloudString(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func qwenCloudTimeText(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func qwenCloudNumber(value interface{}) (float64, bool) {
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

func qwenCloudNormalizeKey(key string) string {
	var builder strings.Builder
	for _, r := range strings.ToLower(key) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

// qwenCloudLookup 先按精确键名、再按忽略大小写与符号的键名查找。
func qwenCloudLookup(object map[string]interface{}, keys ...string) (interface{}, bool) {
	for _, key := range keys {
		if value, ok := object[key]; ok {
			return value, true
		}
	}
	for _, key := range keys {
		wanted := qwenCloudNormalizeKey(key)
		for candidate, value := range object {
			if qwenCloudNormalizeKey(candidate) == wanted {
				return value, true
			}
		}
	}
	return nil, false
}

// qwenCloudLookupDeep 在展开后的响应里查找指定键对应的对象。
func qwenCloudLookupDeep(value interface{}, key string) (interface{}, bool) {
	switch typed := value.(type) {
	case map[string]interface{}:
		if found, ok := qwenCloudLookup(typed, key); ok {
			return found, true
		}
		for _, item := range typed {
			if found, ok := qwenCloudLookupDeep(item, key); ok {
				return found, true
			}
		}
	case []interface{}:
		for _, item := range typed {
			if found, ok := qwenCloudLookupDeep(item, key); ok {
				return found, true
			}
		}
	}
	return nil, false
}
