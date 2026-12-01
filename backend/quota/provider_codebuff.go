package quota

import (
	"fmt"
	"strings"
)

const codebuffAPIBase = "https://www.codebuff.com"

func init() { Register(codebuffProvider{}) }

type codebuffProvider struct{}

func (codebuffProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "codebuff",
		Name:        "Codebuff",
		Description: T("查询 Codebuff 的积分余额与每周速率", "Queries Codebuff credit balance and weekly rate"),
		Mode:        ModeAPI,
		KeyLabel:    "API Token",
		KeyHint:     T("请输入 Codebuff API Token", "Enter Codebuff API Token"),
		DocsURL:     "https://www.codebuff.com",
	}
}

type codebuffUsageResponse struct {
	Usage            *flexNumber   `json:"usage"`
	Used             *flexNumber   `json:"used"`
	Quota            *flexNumber   `json:"quota"`
	Limit            *flexNumber   `json:"limit"`
	RemainingBalance *flexNumber   `json:"remainingBalance"`
	Remaining        *flexNumber   `json:"remaining"`
	NextQuotaReset   flexTimeValue `json:"next_quota_reset"`
}

type codebuffSubscriptionResponse struct {
	Subscription struct {
		DisplayName string `json:"displayName"`
		Tier        string `json:"tier"`
	} `json:"subscription"`
	RateLimit struct {
		WeeklyUsed     *flexNumber   `json:"weeklyUsed"`
		Used           *flexNumber   `json:"used"`
		WeeklyLimit    *flexNumber   `json:"weeklyLimit"`
		Limit          *flexNumber   `json:"limit"`
		WeeklyResetsAt flexTimeValue `json:"weeklyResetsAt"`
	} `json:"rateLimit"`
	DisplayName string `json:"displayName"`
	Tier        string `json:"tier"`
}

func (codebuffProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryCodebuff(qc, codebuffAPIBase)
}

func queryCodebuff(qc *QueryContext, base string) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("缺少账号信息", "Missing account information"))
	}
	base = strings.TrimRight(base, "/")
	headers := map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}

	var usage codebuffUsageResponse
	if err := httpPostJSON(base+"/api/v1/usage", headers, map[string]string{"fingerprintId": "quotapanel"}, &usage); err != nil {
		if strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403") {
			return nil, fmt.Errorf("%s", T("Codebuff API Token 无效或已过期", "Codebuff API token is invalid or expired"))
		}
		return nil, err
	}

	used := firstFlex(usage.Usage, usage.Used)
	quota := firstFlex(usage.Quota, usage.Limit)
	remaining := firstFlex(usage.RemainingBalance, usage.Remaining)
	if quota == nil && used != nil && remaining != nil {
		quota = point(float64(*used) + float64(*remaining))
	}
	if used == nil && quota != nil && remaining != nil {
		used = point(float64(*quota) - float64(*remaining))
	}
	if quota == nil || used == nil || *quota <= 0 {
		return nil, fmt.Errorf("%s", T("Codebuff 未返回积分额度", "Codebuff returned no credit quota"))
	}

	snap := &Snapshot{
		Provider:  "codebuff",
		Plan:      "Codebuff",
		Status:    "ok",
		Windows:   []Window{},
		Balances:  []Stat{},
		Stats:     []Stat{},
		UpdatedAt: now(),
	}
	percent := percentFromUsed(float64(*used), float64(*quota))
	snap.Windows = append(snap.Windows, Window{
		Key:     "credits",
		Label:   T("积分", "Credits"),
		Percent: percent,
		Status:  normalizeStatus("", percent),
		Detail:  fmt.Sprintf("%.0f / %.0f", float64(*used), float64(*quota)),
		ResetAt: formatFlexTime(string(usage.NextQuotaReset)),
	})
	if remaining != nil {
		snap.Balances = append(snap.Balances, Stat{Label: T("剩余积分", "Credits remaining"), Value: fmt.Sprintf("%.0f", float64(*remaining))})
	}

	// 纯 API Key 通常拿不到周额度，失败时静默忽略，只影响是否多一个窗口。
	var sub codebuffSubscriptionResponse
	if err := httpGetJSON(base+"/api/user/subscription", headers, &sub); err == nil {
		if plan := firstString(sub.Subscription.DisplayName, sub.Subscription.Tier, sub.DisplayName, sub.Tier); plan != "" {
			snap.Plan = plan
		}
		weeklyUsed := firstFlex(sub.RateLimit.WeeklyUsed, sub.RateLimit.Used)
		weeklyLimit := firstFlex(sub.RateLimit.WeeklyLimit, sub.RateLimit.Limit)
		if weeklyUsed != nil && weeklyLimit != nil && *weeklyLimit > 0 {
			weeklyPercent := percentFromUsed(float64(*weeklyUsed), float64(*weeklyLimit))
			snap.Windows = append(snap.Windows, Window{
				Key:     "weekly",
				Label:   T("每周", "Weekly"),
				Percent: weeklyPercent,
				Status:  normalizeStatus("", weeklyPercent),
				Detail:  fmt.Sprintf("%.0f / %.0f", float64(*weeklyUsed), float64(*weeklyLimit)),
				ResetAt: formatFlexTime(string(sub.RateLimit.WeeklyResetsAt)),
			})
		}
	}

	for _, window := range snap.Windows {
		if window.Status == "exceeded" {
			snap.Status = "exceeded"
		} else if window.Status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
	}
	return snap, nil
}

func firstString(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
