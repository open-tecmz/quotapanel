package quota

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const devPassAPIBase = "https://api.llmgateway.io"

func init() { Register(devPassProvider{}) }

type devPassProvider struct{}

func (devPassProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "devpass",
		Name:        "DevPass",
		Description: T("查询 DevPass 的周期额度与每周高级额度", "Queries DevPass cycle quota and weekly premium quota"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     T("请输入 DevPass API Key", "Enter DevPass API Key"),
		DocsURL:     "https://llmgateway.io",
	}
}

type devPassKeyResponse struct {
	Data struct {
		Usage                     *string `json:"usage"`
		Limit                     *string `json:"limit"`
		DevPlan                   string  `json:"devPlan"`
		DevPlanCreditsUsed        *string `json:"devPlanCreditsUsed"`
		DevPlanCreditsLimit       *string `json:"devPlanCreditsLimit"`
		DevPlanCreditsRemaining   *string `json:"devPlanCreditsRemaining"`
		DevPlanPremiumCreditsUsed *string `json:"devPlanPremiumCreditsUsed"`
		DevPlanPremiumWeeklyLimit *string `json:"devPlanPremiumWeeklyLimit"`
		DevPlanPremiumWeekResets  string  `json:"devPlanPremiumWeekResetsAt"`
	} `json:"data"`
}

func (devPassProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryDevPass(qc, devPassAPIBase)
}

func queryDevPass(qc *QueryContext, base string) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("缺少账号信息", "Missing account information"))
	}
	var resp devPassKeyResponse
	headers := map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}
	if err := httpGetJSON(strings.TrimRight(base, "/")+"/v1/key", headers, &resp); err != nil {
		switch {
		case strings.Contains(err.Error(), "HTTP 401"):
			return nil, fmt.Errorf("%s", T("DevPass Key 无效或已停用", "DevPass key is invalid or disabled"))
		case strings.Contains(err.Error(), "HTTP 403"):
			return nil, fmt.Errorf("%s", T("DevPass 需要常规网关 API Key", "DevPass requires a regular gateway API key"))
		}
		return nil, err
	}

	plan := strings.TrimSpace(resp.Data.DevPlan)
	switch plan {
	case "none", "lite", "pro", "max":
	default:
		return nil, fmt.Errorf("%s", T("DevPass 返回未知套餐，无法解析额度", "DevPass returned an unknown plan; cannot parse the quota"))
	}

	usage, err := devPassMoney("usage", resp.Data.Usage)
	if err != nil {
		return nil, err
	}
	var keyLimit float64
	if resp.Data.Limit != nil {
		if keyLimit, err = devPassMoney("limit", resp.Data.Limit); err != nil {
			return nil, err
		}
	}

	snap := &Snapshot{
		Provider:  "devpass",
		Plan:      devPassPlanLabel(plan),
		Status:    "ok",
		Windows:   []Window{},
		Balances:  []Stat{},
		Stats:     []Stat{{Label: T("全时段消费", "All-time spend"), Value: fmt.Sprintf("$%.2f", usage)}},
		UpdatedAt: now(),
	}
	if resp.Data.Limit != nil {
		snap.Stats = append(snap.Stats, Stat{Label: T("Key 消费上限", "Key spend limit"), Value: fmt.Sprintf("$%.2f", keyLimit)})
	}
	if plan == "none" {
		return snap, nil
	}

	used, err := devPassMoney("devPlanCreditsUsed", resp.Data.DevPlanCreditsUsed)
	if err != nil {
		return nil, err
	}
	limit, err := devPassMoney("devPlanCreditsLimit", resp.Data.DevPlanCreditsLimit)
	if err != nil {
		return nil, err
	}
	remaining, err := devPassMoney("devPlanCreditsRemaining", resp.Data.DevPlanCreditsRemaining)
	if err != nil {
		return nil, err
	}
	weeklyUsed, err := devPassMoney("devPlanPremiumCreditsUsed", resp.Data.DevPlanPremiumCreditsUsed)
	if err != nil {
		return nil, err
	}
	weeklyLimit, err := devPassMoney("devPlanPremiumWeeklyLimit", resp.Data.DevPlanPremiumWeeklyLimit)
	if err != nil {
		return nil, err
	}

	if limit > 0 {
		percent := percentFromUsed(used, limit)
		snap.Windows = append(snap.Windows, Window{
			Key:     "cycle",
			Label:   T("周期额度", "Cycle quota"),
			Percent: percent,
			Status:  normalizeStatus("", percent),
			Detail:  fmt.Sprintf("$%.2f / $%.2f", used, limit),
		})
	}
	if weeklyLimit > 0 {
		percent := percentFromUsed(weeklyUsed, weeklyLimit)
		snap.Windows = append(snap.Windows, Window{
			Key:     "weekly",
			Label:   T("每周高级额度", "Weekly premium"),
			Percent: percent,
			Status:  normalizeStatus("", percent),
			Detail:  fmt.Sprintf("$%.2f / $%.2f", weeklyUsed, weeklyLimit),
			ResetAt: formatFlexTime(resp.Data.DevPlanPremiumWeekResets),
		})
	}
	if len(snap.Windows) == 0 {
		return nil, fmt.Errorf("%s", T("DevPass 未返回额度窗口", "DevPass returned no quota windows"))
	}
	snap.Stats = append(snap.Stats,
		Stat{Label: T("周期剩余", "Cycle remaining"), Value: fmt.Sprintf("$%.2f", remaining)},
		Stat{Label: T("每周高级已用", "Weekly premium used"), Value: fmt.Sprintf("$%.2f / $%.2f", weeklyUsed, weeklyLimit)},
	)
	for _, window := range snap.Windows {
		if window.Status == "exceeded" {
			snap.Status = "exceeded"
		} else if window.Status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
	}
	return snap, nil
}

func devPassPlanLabel(plan string) string {
	switch plan {
	case "none":
		return "DevPass Pay as you go"
	case "lite":
		return "DevPass Lite"
	case "pro":
		return "DevPass Pro"
	case "max":
		return "DevPass Max"
	}
	return "DevPass"
}

// devPassMoney 严格解析接口返回的十进制金额字符串：只接受非负整数或小数，
// 拒绝空串、负数、指数、十六进制和 NaN / Inf。
func devPassMoney(field string, value *string) (float64, error) {
	if value == nil {
		return 0, fmt.Errorf(T("DevPass 响应缺少 %s", "DevPass response is missing %s"), field)
	}
	raw := strings.TrimSpace(*value)
	if raw == "" {
		return 0, fmt.Errorf(T("DevPass 的 %s 不是合法金额", "DevPass %s is not a valid amount"), field)
	}
	dot := false
	for i := 0; i < len(raw); i++ {
		switch {
		case raw[i] >= '0' && raw[i] <= '9':
		case raw[i] == '.':
			if dot || i == 0 || i == len(raw)-1 {
				return 0, fmt.Errorf(T("DevPass 的 %s 不是合法金额", "DevPass %s is not a valid amount"), field)
			}
			dot = true
		default:
			return 0, fmt.Errorf(T("DevPass 的 %s 不是合法金额", "DevPass %s is not a valid amount"), field)
		}
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
		return 0, fmt.Errorf(T("DevPass 的 %s 不是合法金额", "DevPass %s is not a valid amount"), field)
	}
	return n, nil
}
