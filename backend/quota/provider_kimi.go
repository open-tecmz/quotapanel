package quota

import (
	"fmt"
	"strings"
)

func init() { Register(kimiProvider{}) }

type kimiProvider struct{}

func (kimiProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "kimi", Name: "Kimi API", Description: T("provider.kimi.description"), Mode: ModeAPI, KeyLabel: "API Key", KeyHint: "sk-...", DocsURL: "https://platform.kimi.com/docs/api/balance"}
}

type kimiBalance struct {
	Status bool `json:"status"`
	Data   struct {
		Available float64 `json:"available_balance"`
		Voucher   float64 `json:"voucher_balance"`
		Cash      float64 `json:"cash_balance"`
	} `json:"data"`
}

func (kimiProvider) Query(qc *QueryContext) (*Snapshot, error) {
	var resp kimiBalance
	if err := httpGetJSON("https://api.moonshot.cn/v1/users/me/balance", map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}, &resp); err != nil {
		return nil, err
	}
	if !resp.Status {
		return nil, fmt.Errorf("%s", T("error.kimi.balance-query-failed"))
	}
	status := "ok"
	if resp.Data.Available <= 0 {
		status = "exceeded"
	}
	return &Snapshot{Provider: "kimi", Plan: Msg("quota.plan.api-balance"), Status: status, Windows: []Window{}, Balances: []Stat{{Label: Msg("quota.field.available-balance"), Value: Lit(fmt.Sprintf("¥%.2f", resp.Data.Available))}}, Stats: []Stat{{Label: Msg("quota.field.voucher"), Value: Lit(fmt.Sprintf("¥%.2f", resp.Data.Voucher))}, {Label: Msg("quota.field.cash"), Value: Lit(fmt.Sprintf("¥%.2f", resp.Data.Cash))}}, UpdatedAt: now()}, nil
}
