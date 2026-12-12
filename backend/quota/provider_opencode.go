package quota

import (
	"fmt"
	"strings"
)

// opencodeUsageURL 是 OpenCode Go 套餐的用量接口。
const opencodeUsageURL = "https://opencode.ai/zen/go/v1/usage"

func init() {
	Register(opencodeProvider{})
}

type opencodeProvider struct{}

func (opencodeProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "opencode",
		Name:        "OpenCode Go",
		Description: T("provider.opencode.description"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     "sk-...",
		DocsURL:     "https://opencode.ai",
	}
}

type opencodeWindow struct {
	Status   string  `json:"status"`
	Percent  float64 `json:"percent"`
	ResetsAt string  `json:"resetsAt"`
}

type opencodeUsageResponse struct {
	Usage struct {
		Rolling opencodeWindow `json:"rolling"`
		Weekly  opencodeWindow `json:"weekly"`
		Monthly opencodeWindow `json:"monthly"`
	} `json:"usage"`
}

func (opencodeProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryOpencode(qc, opencodeUsageURL)
}

func queryOpencode(qc *QueryContext, usageURL string) (*Snapshot, error) {
	key := strings.TrimSpace(qc.Account.Key)
	if key == "" {
		return nil, fmt.Errorf("%s", T("error.api-key-cannot-be-empty"))
	}
	var resp opencodeUsageResponse
	err := httpGetJSON(usageURL, map[string]string{
		"Authorization": "Bearer " + key,
		"User-Agent":    "QuotaPanel-Quota/1.0",
	}, &resp)
	if err != nil {
		return nil, err
	}

	u := resp.Usage
	// 月度额度用尽后整个套餐都没法继续用，滚动和每周窗口一并按 100% 展示，
	// 避免出现「月度已超限、滚动却是 0%」的矛盾。
	rollingPercent, weeklyPercent := u.Rolling.Percent, u.Weekly.Percent
	if u.Monthly.Percent >= 100 {
		rollingPercent, weeklyPercent = 100, 100
	}
	windows := []Window{
		{
			Key:     "rolling",
			Label:   Msg("quota.window.rolling-5h"),
			Percent: rollingPercent,
			Status:  normalizeStatus(u.Rolling.Status, rollingPercent),
			ResetAt: formatISODisplay(u.Rolling.ResetsAt),
		},
		{
			Key:     "weekly",
			Label:   Msg("quota.window.weekly"),
			Percent: weeklyPercent,
			Status:  normalizeStatus(u.Weekly.Status, weeklyPercent),
			ResetAt: formatISODisplay(u.Weekly.ResetsAt),
		},
		{
			Key:     "monthly",
			Label:   Msg("quota.window.monthly"),
			Percent: u.Monthly.Percent,
			Status:  normalizeStatus(u.Monthly.Status, u.Monthly.Percent),
			ResetAt: formatISODisplay(u.Monthly.ResetsAt),
		},
	}

	snap := &Snapshot{
		Provider:  "opencode",
		Plan:      Lit("OpenCode Go"),
		Status:    normalizeStatus(u.Monthly.Status, u.Monthly.Percent),
		Windows:   windows,
		Balances:  []Stat{},
		Stats:     []Stat{},
		Summary:   opencodeSummary(u.Monthly.Percent),
		UpdatedAt: now(),
	}
	return snap, nil
}

func opencodeSummary(monthlyPercent float64) Localized {
	switch {
	case monthlyPercent >= 100:
		return Msg("quota.summary.monthly-quota-exhausted")
	case monthlyPercent >= 80:
		return Msg("quota.summary.monthly-quota-low", monthlyPercent)
	default:
		return Msg("quota.summary.quota-sufficient", 100-monthlyPercent)
	}
}
