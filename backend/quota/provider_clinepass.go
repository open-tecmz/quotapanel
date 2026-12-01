package quota

import (
	"fmt"
	"strings"
)

const clinePassAPIBase = "https://api.cline.bot"

func init() { Register(clinePassProvider{}) }

type clinePassProvider struct{}

func (clinePassProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "clinepass",
		Name:        "Cline Pass",
		Description: T("查询 Cline Pass 的 5 小时、每周与月度额度", "Queries Cline Pass 5-hour, weekly, and monthly quotas"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     T("请输入 Cline Pass API Key", "Enter Cline Pass API Key"),
		DocsURL:     "https://cline.bot",
	}
}

type clinePassUsage struct {
	Success bool `json:"success"`
	Data    struct {
		Limits []struct {
			Type        string      `json:"type"`
			PercentUsed *flexNumber `json:"percentUsed"`
			ResetsAt    string      `json:"resetsAt"`
		} `json:"limits"`
	} `json:"data"`
}

func (clinePassProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryClinePass(qc, clinePassAPIBase)
}

func queryClinePass(qc *QueryContext, base string) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("缺少账号信息", "Missing account information"))
	}
	var resp clinePassUsage
	headers := map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}
	if err := httpGetJSON(strings.TrimRight(base, "/")+"/api/v1/users/me/plan/usage-limits", headers, &resp); err != nil {
		if strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403") {
			return nil, fmt.Errorf("%s", T("Cline Pass Key 无效或登录已过期", "Cline Pass key is invalid or the session expired"))
		}
		return nil, err
	}
	if !resp.Success {
		return nil, fmt.Errorf("%s", T("Cline Pass 响应 success 不为 true，无法解析额度", "Cline Pass returned success=false; cannot parse the quota"))
	}

	snap := &Snapshot{Provider: "clinepass", Plan: "Cline Pass", Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}
	for _, limit := range resp.Data.Limits {
		key, label, ok := clinePassWindow(limit.Type)
		if !ok || limit.PercentUsed == nil {
			continue
		}
		percent := clampPercent(float64(*limit.PercentUsed))
		status := normalizeStatus("", percent)
		if status == "exceeded" {
			snap.Status = "exceeded"
		} else if status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
		snap.Windows = append(snap.Windows, Window{
			Key:     key,
			Label:   label,
			Percent: percent,
			Status:  status,
			ResetAt: formatFlexTime(limit.ResetsAt),
		})
	}
	if len(snap.Windows) == 0 {
		return nil, fmt.Errorf("%s", T("Cline Pass 未返回额度窗口", "Cline Pass returned no quota windows"))
	}
	return snap, nil
}

func clinePassWindow(kind string) (string, string, bool) {
	switch kind {
	case "five_hour":
		return "five-hour", T("5 小时", "5h"), true
	case "weekly":
		return "weekly", T("每周", "Weekly"), true
	case "monthly":
		return "monthly", T("月度", "Monthly"), true
	default:
		return "", "", false
	}
}
