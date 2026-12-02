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
		Description: T("provider.clinepass.description"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     T("provider.clinepass.keyHint"),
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
		return nil, fmt.Errorf("%s", T("error.missing-account-information"))
	}
	var resp clinePassUsage
	headers := map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}
	if err := httpGetJSON(strings.TrimRight(base, "/")+"/api/v1/users/me/plan/usage-limits", headers, &resp); err != nil {
		if strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403") {
			return nil, fmt.Errorf("%s", T("error.clinepass.cline-pass-key-invalid-session-expired"))
		}
		return nil, err
	}
	if !resp.Success {
		return nil, fmt.Errorf("%s", T("error.clinepass.cline-pass-returned-success-false-cannot"))
	}

	snap := &Snapshot{Provider: "clinepass", Plan: Lit("Cline Pass"), Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}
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
		return nil, fmt.Errorf("%s", T("error.clinepass.cline-pass-returned-no-quota-windows"))
	}
	return snap, nil
}

func clinePassWindow(kind string) (string, Localized, bool) {
	switch kind {
	case "five_hour":
		return "five-hour", Msg("quota.window.5h"), true
	case "weekly":
		return "weekly", Msg("quota.window.weekly"), true
	case "monthly":
		return "monthly", Msg("quota.window.monthly"), true
	default:
		return "", Localized{}, false
	}
}
