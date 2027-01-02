package quota

import (
	"errors"
	"strconv"
	"strings"
)

func init() { Register(infronProvider{}) }

type infronProvider struct{}

func (infronProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID: "infron", Name: "Infron", Mode: ModeAPI, KeyLabel: "API Key",
		Description: T("provider.infron.description"),
		KeyHint:     T("provider.infron.keyHint"),
		DocsURL:     "https://infron.ai/docs/billing-apis/credits/get-remaining-credits",
	}
}

func (infronProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryInfron(qc, "https://api.onerouter.pro")
}

func queryInfron(qc *QueryContext, base string) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, errors.New(T("error.missing-account-information"))
	}
	key := strings.TrimSpace(qc.Account.Key)
	if key == "" {
		return nil, errors.New(T("error.api-key-cannot-be-empty"))
	}
	// 只读取账号余额。不要保存响应中的 account_name，也不要把错误响应体写进日志。
	var resp struct {
		Balance *float64 `json:"credit_balance"`
	}
	headers := map[string]string{"Authorization": "Bearer " + key}
	if err := httpGetJSON(base+"/v1/balance", headers, &resp); err != nil {
		if strings.HasPrefix(err.Error(), "HTTP 401:") || strings.HasPrefix(err.Error(), "HTTP 403:") {
			return nil, errors.New(T("error.infron.invalid-key"))
		}
		return nil, errors.New(T("error.infron.unavailable"))
	}
	if resp.Balance == nil {
		return nil, errors.New(T("error.infron.unavailable"))
	}

	status := "ok"
	if *resp.Balance <= 0 {
		status = "exceeded"
	}
	return &Snapshot{
		Provider: "infron", Plan: Msg("quota.plan.api-balance"), Status: status, UpdatedAt: now(),
		Balances: []Stat{{Label: Msg("quota.field.credits-remaining"), Value: Lit(strconv.FormatFloat(*resp.Balance, 'f', -1, 64))}},
		Windows:  []Window{}, Stats: []Stat{},
	}, nil
}
