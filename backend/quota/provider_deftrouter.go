package quota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

func init() { Register(deftrouterProvider{}) }

type deftrouterProvider struct{}

func (deftrouterProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "deftrouter", Name: "Deftrouter", Description: T("quota.field.available-balance") + " · " + T("quota.field.key-remaining"), Mode: ModeAPI, KeyLabel: "API Key", DocsURL: "https://deftrouter.com/help"}
}

type deftrouterBalance struct {
	Object    string   `json:"object"`
	Available *float64 `json:"available_credits"`
	Remaining *float64 `json:"key_remaining_credits"`
	Wallet    *float64 `json:"wallet_credits"`
	Used      *float64 `json:"key_used_credits"`
	Unlimited bool     `json:"key_unlimited"`
}

func (deftrouterProvider) Query(qc *QueryContext) (*Snapshot, error) {
	key := strings.TrimSpace(qc.Account.Key)
	if key == "" {
		return nil, errors.New(T("error.api-key-cannot-be-empty"))
	}
	ctx := qc.Context
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.deftrouter.com/v1/balance", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Deftrouter balance: HTTP %d", resp.StatusCode)
	}
	var b deftrouterBalance
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&b); err != nil || b.Object != "balance" || b.Used == nil {
		return nil, errors.New("invalid Deftrouter balance response")
	}

	s := &Snapshot{Provider: "deftrouter", Plan: Msg("quota.plan.api-balance"), Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}
	credits := func(label string, amount float64) Stat {
		return Stat{Label: Msg("quota.field." + label), Value: Lit(strconv.FormatFloat(amount, 'f', -1, 64) + " Credits")}
	}
	// A private wallet hides both balances. Key headroom alone does not guarantee available funds.
	if b.Available != nil {
		s.Balances = append(s.Balances, credits("available-balance", *b.Available))
		if *b.Available <= 0 {
			s.Status = "exceeded"
		}
	}
	if b.Wallet != nil {
		s.Stats = append(s.Stats, credits("wallet-balance", *b.Wallet))
	}
	if b.Unlimited {
		s.Summary = Msg("quota.field.no-usage-limit")
	} else if b.Remaining != nil {
		s.Stats = append(s.Stats, credits("key-remaining", *b.Remaining))
		if *b.Remaining <= 0 {
			s.Status = "exceeded"
		}
	}
	s.Stats = append(s.Stats, credits("total-usage", *b.Used))
	return s, nil
}
