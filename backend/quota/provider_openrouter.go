package quota

import (
	"fmt"
	"strings"
)

func init() { Register(openrouterProvider{}) }

type openrouterProvider struct{}

func (openrouterProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "openrouter", Name: "OpenRouter", Description: T("显示当前 Key 的用量与消费限额；账户信用余额通过 /api/v1/credits 读取", "Shows current key usage and the key's spend limit; account credit balance is read via /api/v1/credits"), Mode: ModeAPI, KeyLabel: "API Key", KeyHint: "sk-or-...", DocsURL: "https://openrouter.ai/docs/api_reference/limits"}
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
	snap := &Snapshot{Provider: "openrouter", AccountName: d.Label, Plan: T("API Key 用量", "API key usage"), Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{{Label: T("累计用量", "Total usage"), Value: fmt.Sprintf("$%.2f", d.Usage)}, {Label: T("今日", "Today"), Value: fmt.Sprintf("$%.2f", d.UsageDaily)}, {Label: T("本月", "This month"), Value: fmt.Sprintf("$%.2f", d.UsageMonthly)}}, UpdatedAt: now()}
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
		snap.Windows = append(snap.Windows, Window{Key: "key-limit", Label: T("Key 限额", "Key limit"), Percent: percent, Status: snap.Status, Detail: fmt.Sprintf("$%.2f / $%.2f", d.Usage, *d.Limit)})
		snap.Balances = append(snap.Balances, Stat{Label: T("Key 剩余", "Key remaining"), Value: fmt.Sprintf("$%.2f", remaining)})
	} else {
		snap.Summary = T("此 Key 没有用量上限", "This key has no usage limit")
	}
	// Account credit balance: available = purchased credits - total usage.
	var cresp openrouterCreditsResponse
	if err := httpGetJSON("https://openrouter.ai/api/v1/credits", map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}, &cresp); err == nil && cresp.Data.TotalCredits > 0 {
		available := cresp.Data.TotalCredits - cresp.Data.TotalUsage
		if available < 0 {
			available = 0
		}
		snap.Balances = append(snap.Balances, Stat{Label: T("可用余额", "Available balance"), Value: fmt.Sprintf("$%.2f", available)})
	}
	return snap, nil
}
