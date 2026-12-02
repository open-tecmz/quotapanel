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
	key := strings.TrimSpace(qc.Account.Key)
	if key == "" {
		return nil, fmt.Errorf("%s", T("error.api-key-cannot-be-empty"))
	}
	var resp opencodeUsageResponse
	err := httpGetJSON(opencodeUsageURL, map[string]string{
		"Authorization": "Bearer " + key,
		"User-Agent":    "QuotaPanel-Quota/1.0",
	}, &resp)
	if err != nil {
		return nil, err
	}

	u := resp.Usage
	windows := []Window{
		{
			Key:     "rolling",
			Label:   Msg("quota.window.rolling-5h"),
			Percent: u.Rolling.Percent,
			Status:  normalizeStatus(u.Rolling.Status, u.Rolling.Percent),
			ResetAt: formatISODisplay(u.Rolling.ResetsAt),
		},
		{
			Key:     "weekly",
			Label:   Msg("quota.window.weekly"),
			Percent: u.Weekly.Percent,
			Status:  normalizeStatus(u.Weekly.Status, u.Weekly.Percent),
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
