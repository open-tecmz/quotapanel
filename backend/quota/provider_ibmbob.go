package quota

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	ibmBobAPIBase = "https://api.us-east.bob.ibm.com"

	ibmBobQueryTimeout = 30 * time.Second
)

var (
	errIBMBobAuth           = localizedError{Zh: "IBM Bob API Key 无效或已过期", En: "IBM Bob API key is invalid or expired"}
	errIBMBobNoSubscription = localizedError{Zh: "IBM Bob 未返回订阅或团队额度", En: "IBM Bob returned no subscription or team quota"}
	errIBMBobRegion         = localizedError{Zh: "IBM Bob 返回了不可信的 region_domain，已停止请求", En: "IBM Bob returned an untrusted region_domain; request stopped"}
)

func init() { Register(ibmBobProvider{}) }

type ibmBobProvider struct{}

func (ibmBobProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "ibmbob",
		Name:        "IBM Bob",
		Description: T("按 team 汇总 IBM Bob 的月度 Bobcoins 预算", "Aggregates the monthly IBM Bob Bobcoins budget by team"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     T("请输入 IBM Bob API Key（BOBSHELL_API_KEY）", "Enter the IBM Bob API Key (BOBSHELL_API_KEY)"),
		DocsURL:     "https://bob.ibm.com",
	}
}

// ibmBobOptions 让测试注入 profile 地址与区域地址解析函数。
type ibmBobOptions struct {
	profileBase  string
	regionalBase func(regionDomain string) (string, error)
}

func defaultIBMBobOptions() ibmBobOptions {
	return ibmBobOptions{
		profileBase:  ibmBobAPIBase,
		regionalBase: ibmBobRegionalBase,
	}
}

func (ibmBobProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryIBMBob(qc, defaultIBMBobOptions())
}

func queryIBMBob(qc *QueryContext, opts ibmBobOptions) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("缺少账号信息", "Missing account information"))
	}
	key := strings.TrimSpace(qc.Account.Key)
	if key == "" {
		return nil, fmt.Errorf("%s", T("请输入 IBM Bob API Key", "Enter the IBM Bob API Key"))
	}
	opts.profileBase = strings.TrimRight(strings.TrimSpace(opts.profileBase), "/")
	if opts.profileBase == "" {
		opts.profileBase = ibmBobAPIBase
	}
	if opts.regionalBase == nil {
		opts.regionalBase = ibmBobRegionalBase
	}

	parent := context.Background()
	if qc.Context != nil {
		parent = qc.Context
	}
	ctx, cancel := context.WithTimeout(parent, ibmBobQueryTimeout)
	defer cancel()

	headers := map[string]string{
		"Accept":        "application/json",
		"Content-Type":  "application/json",
		"Authorization": ibmBobAuthorization(key),
		"User-Agent":    "QuotaPanel",
	}
	profileRaw, err := ibmBobGet(ctx, opts.profileBase+"/admin/v1/profile", headers)
	if err != nil {
		if ibmBobIsAuthError(err) {
			return nil, errIBMBobAuth
		}
		return nil, fmt.Errorf(T("IBM Bob 查询失败: %s", "IBM Bob query failed: %s"), truncateText(err.Error(), 300))
	}
	var profile interface{}
	if err := json.Unmarshal(profileRaw, &profile); err != nil {
		return nil, fmt.Errorf("%s", T("IBM Bob 响应解析失败", "Failed to parse the IBM Bob response"))
	}
	profileObject, _ := profile.(map[string]interface{})
	instances := ibmBobList(ibmBobField(profileObject, "instances"))
	if len(instances) == 0 {
		return nil, errIBMBobNoSubscription
	}

	totalUsed := 0.0
	limitSum := 0.0
	teamCount := 0
	allLimits := true
	resetRaw := ""
	stats := make([]Stat, 0, 4)
	planNames := map[string]bool{}

	for _, instance := range instances {
		userID := strings.TrimSpace(ibmBobString(ibmBobField(instance, "user_id")))
		if userID == "" {
			continue
		}
		regionalBase, err := opts.regionalBase(ibmBobString(ibmBobField(instance, "region_domain")))
		if err != nil {
			return nil, err
		}
		instanceID := strings.TrimSpace(ibmBobString(ibmBobField(instance, "instance_id")))
		instanceName := ibmBobFirstText(ibmBobField(instance, "instance_name"), ibmBobField(instance, "name"))
		if instanceName == "" {
			instanceName = instanceID
		}
		if plan := strings.TrimSpace(ibmBobString(ibmBobField(instance, "plan_name"))); plan != "" {
			planNames[plan] = true
		}
		if refresh := ibmBobTimeText(ibmBobField(instance, "refresh_at")); refresh != "" {
			if resetRaw == "" || ibmBobEarlier(refresh, resetRaw) {
				resetRaw = refresh
			}
		}
		for _, team := range ibmBobList(ibmBobField(instance, "teams")) {
			teamID := strings.TrimSpace(ibmBobString(ibmBobField(team, "id")))
			if teamID == "" {
				continue
			}
			teamHeaders := make(map[string]string, len(headers)+2)
			for name, value := range headers {
				teamHeaders[name] = value
			}
			teamHeaders["x-instance-id"] = instanceID
			teamHeaders["x-team-id"] = teamID
			endpoint := regionalBase + "/admin/v1/teams/" + url.PathEscape(teamID) + "/users/" + url.PathEscape(userID)
			budgetRaw, err := ibmBobGet(ctx, endpoint, teamHeaders)
			if err != nil {
				if ibmBobIsAuthError(err) {
					return nil, errIBMBobAuth
				}
				return nil, fmt.Errorf(T("IBM Bob 团队额度查询失败: %s", "IBM Bob team quota query failed: %s"), truncateText(err.Error(), 300))
			}
			var budget interface{}
			if err := json.Unmarshal(budgetRaw, &budget); err != nil {
				return nil, fmt.Errorf("%s", T("IBM Bob 团队额度解析失败", "Failed to parse the IBM Bob team quota"))
			}
			budgetObject, _ := budget.(map[string]interface{})

			used, ok := ibmBobNumber(ibmBobField(budgetObject, "usage"))
			if !ok {
				used, _ = ibmBobNumber(ibmBobField(team, "usage"))
			}
			if used < 0 {
				used = 0
			}
			limit, hasLimit := ibmBobNumber(ibmBobField(budgetObject, "budget_limit"))
			if !hasLimit {
				limit, hasLimit = ibmBobNumber(ibmBobField(team, "budget_limit"))
			}
			if hasLimit && limit < 0 {
				hasLimit = false
			}

			teamCount++
			totalUsed += used
			if hasLimit {
				limitSum += limit
			} else {
				allLimits = false
			}
			teamName := ibmBobFirstText(ibmBobField(team, "name"), teamID)
			label := teamName
			if instanceName != "" && instanceName != teamName {
				label = instanceName + " · " + teamName
			}
			value := ibmBobAmount(used) + T(" Bobcoins 已用", " Bobcoins used")
			if hasLimit {
				value = ibmBobAmount(used) + " / " + ibmBobAmount(limit) + " Bobcoins"
			}
			stats = append(stats, Stat{Label: label, Value: value})
		}
	}
	if teamCount == 0 {
		return nil, errIBMBobNoSubscription
	}

	percent := 0.0
	detail := ibmBobAmount(totalUsed) + T(" Bobcoins 已用", " Bobcoins used")
	if allLimits && limitSum > 0 {
		percent = percentFromUsed(totalUsed, limitSum)
		detail = ibmBobAmount(totalUsed) + " / " + ibmBobAmount(limitSum) + " Bobcoins"
	}

	plan := "IBM Bob"
	if len(planNames) > 0 {
		names := make([]string, 0, len(planNames))
		for name := range planNames {
			names = append(names, name)
		}
		sort.Strings(names)
		plan = strings.Join(names, ", ")
	}

	windows := []Window{{
		Key:     "monthly",
		Label:   T("月度 Bobcoins", "Monthly Bobcoins"),
		Percent: percent,
		Status:  normalizeStatus("", percent),
		Detail:  detail,
		ResetAt: formatFlexTime(resetRaw),
	}}
	return &Snapshot{
		Provider:  "ibmbob",
		Plan:      plan,
		Status:    windows[0].Status,
		Windows:   windows,
		Balances:  []Stat{},
		Stats:     stats,
		UpdatedAt: now(),
	}, nil
}

func ibmBobIsAuthError(err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	return strings.Contains(text, "HTTP 401") || strings.Contains(text, "HTTP 403")
}

func ibmBobGet(ctx context.Context, endpoint string, headers map[string]string) ([]byte, error) {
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

// ibmBobAuthorization 按 token 是否为 JWT 选择 Bearer 或 Apikey。
func ibmBobAuthorization(token string) string {
	if ibmBobIsJWT(token) {
		return "Bearer " + token
	}
	return "Apikey " + token
}

func ibmBobIsJWT(token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	payload := strings.ReplaceAll(strings.ReplaceAll(parts[1], "-", "+"), "_", "/")
	if remainder := len(payload) % 4; remainder != 0 {
		payload += strings.Repeat("=", 4-remainder)
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return false
	}
	var object map[string]interface{}
	return json.Unmarshal(decoded, &object) == nil
}

// ibmBobRegionalBase 严格校验 region_domain，避免把凭据发往任意主机（SSRF）。
// 参考实现的 region_domain 不带 scheme，且区域 API 主机统一以 api. 开头；
// 已经带 api. 前缀时不再重复添加。
func ibmBobRegionalBase(regionDomain string) (string, error) {
	domain := strings.TrimSpace(regionDomain)
	if domain == "" {
		return ibmBobAPIBase, nil
	}
	host := domain
	if !strings.HasPrefix(strings.ToLower(host), "api.") {
		host = "api." + host
	}
	parsed, err := url.Parse("https://" + host)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errIBMBobRegion
	}
	parsedHost := strings.ToLower(parsed.Hostname())
	if parsedHost != "bob.ibm.com" && !strings.HasSuffix(parsedHost, ".bob.ibm.com") {
		return "", errIBMBobRegion
	}
	return "https://" + parsed.Host, nil
}

func ibmBobEarlier(candidate, current string) bool {
	candidateTime, ok := parseFlexTime(candidate)
	if !ok {
		return false
	}
	currentTime, ok := parseFlexTime(current)
	if !ok {
		return true
	}
	return candidateTime.Before(currentTime)
}

func ibmBobField(object map[string]interface{}, keys ...string) interface{} {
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

func ibmBobList(value interface{}) []map[string]interface{} {
	list, ok := value.([]interface{})
	if !ok {
		return nil
	}
	objects := make([]map[string]interface{}, 0, len(list))
	for _, item := range list {
		if object, ok := item.(map[string]interface{}); ok {
			objects = append(objects, object)
		}
	}
	return objects
}

func ibmBobString(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func ibmBobFirstText(values ...interface{}) string {
	for _, value := range values {
		if text := strings.TrimSpace(ibmBobString(value)); text != "" {
			return text
		}
	}
	return ""
}

func ibmBobNumber(value interface{}) (float64, bool) {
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

func ibmBobTimeText(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

func ibmBobAmount(value float64) string {
	if value == float64(int64(value)) {
		return strconv.FormatInt(int64(value), 10)
	}
	return strconv.FormatFloat(value, 'f', 2, 64)
}
