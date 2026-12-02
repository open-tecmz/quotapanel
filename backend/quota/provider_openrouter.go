package quota

import (
	"fmt"
	"strings"
)

func init() { Register(openrouterProvider{}) }

type openrouterProvider struct{}

func (openrouterProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "openrouter", Name: "OpenRouter", Description: T("provider.openrouter.description"), Mode: ModeAPI, KeyLabel: "API Key", KeyHint: "sk-or-...", DocsURL: "https://openrouter.ai/docs/api_reference/limits"}
}

type openrouterKeyResponse struct {
	Data struct {
		Label          string   `json:"label"`
		Limit          *float64 `json:"limit"`
		LimitRemaining *float64 `json:"limit_remaining"`
		Usage          float64  `json:"usage"`
		UsageDaily     float64  `json:"usage_daily"`
		UsageMonthly   float64  `json:"usage_monthly"`
	} `json:"data"`
}

type openrouterCreditsResponse struct {
	Data struct {
		TotalCredits float64 `json:"total_credits"`
		TotalUsage   float64 `json:"total_usage"`
	} `json:"data"`
}

func (openrouterProvider) Query(qc *QueryContext) (*Snapshot, error) {
	var resp openrouterKeyResponse
	if err := httpGetJSON("https://openrouter.ai/api/v1/key", map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}, &resp); err != nil {
		return nil, err
	}
	d := resp.Data
	snap := &Snapshot{Provider: "openrouter", AccountName: d.Label, Plan: Msg("quota.plan.api-key-usage"), Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{{Label: Msg("quota.field.total-usage"), Value: Lit(fmt.Sprintf("$%.2f", d.Usage))}, {Label: Msg("quota.field.today"), Value: Lit(fmt.Sprintf("$%.2f", d.UsageDaily))}, {Label: Msg("quota.field.month"), Value: Lit(fmt.Sprintf("$%.2f", d.UsageMonthly))}}, UpdatedAt: now()}
	if d.Limit != nil {
		remaining := *d.Limit - d.Usage
		if d.LimitRemaining != nil {
			remaining = *d.LimitRemaining
		}
		percent := 0.0
		if *d.Limit > 0 {
			percent = d.Usage / *d.Limit * 100
		}
		snap.Status = normalizeStatus("", percent)
		snap.Windows = append(snap.Windows, Window{Key: "key-limit", Label: Msg("quota.window.key-limit"), Percent: percent, Status: snap.Status, Detail: Lit(fmt.Sprintf("$%.2f / $%.2f", d.Usage, *d.Limit))})
		snap.Balances = append(snap.Balances, Stat{Label: Msg("quota.field.key-remaining"), Value: Lit(fmt.Sprintf("$%.2f", remaining))})
	} else {
		snap.Summary = Msg("quota.field.no-usage-limit")
	}
	// Account credit balance: available = purchased credits - total usage.
	var cresp openrouterCreditsResponse
	if err := httpGetJSON("https://openrouter.ai/api/v1/credits", map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}, &cresp); err == nil && cresp.Data.TotalCredits > 0 {
		available := cresp.Data.TotalCredits - cresp.Data.TotalUsage
		if available < 0 {
			available = 0
		}
		snap.Balances = append(snap.Balances, Stat{Label: Msg("quota.field.available-balance"), Value: Lit(fmt.Sprintf("$%.2f", available))})
	}
	return snap, nil
}
