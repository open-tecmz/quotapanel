package quota

import (
	"fmt"
	"strings"
)

const syntheticAPIBase = "https://api.synthetic.new"

func init() { Register(syntheticProvider{}) }

type syntheticProvider struct{}

func (syntheticProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "synthetic",
		Name:        "Synthetic",
		Description: T("provider.synthetic.description"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     T("provider.synthetic.keyHint"),
		DocsURL:     "https://synthetic.new",
	}
}

type syntheticQuota struct {
	Name             string        `json:"name"`
	Type             string        `json:"type"`
	Label            string        `json:"label"`
	Title            string        `json:"title"`
	Period           string        `json:"period"`
	Limit            *flexNumber   `json:"limit"`
	Max              *flexNumber   `json:"max"`
	Total            *flexNumber   `json:"total"`
	Used             *flexNumber   `json:"used"`
	Usage            *flexNumber   `json:"usage"`
	Requests         *flexNumber   `json:"requests"`
	Remaining        *flexNumber   `json:"remaining"`
	PercentUsed      *flexNumber   `json:"percentUsed"`
	UsedPercent      *flexNumber   `json:"usedPercent"`
	UsagePercent     *flexNumber   `json:"usagePercent"`
	Percent          *flexNumber   `json:"percent"`
	PercentRemaining *flexNumber   `json:"percentRemaining"`
	WindowMinutes    *flexNumber   `json:"windowMinutes"`
	ResetsAt         flexTimeValue `json:"resetsAt"`
	ResetAt          flexTimeValue `json:"resetAt"`
	RenewsAt         flexTimeValue `json:"renewsAt"`
	RenewAt          flexTimeValue `json:"renewAt"`
	NextRegenAt      flexTimeValue `json:"nextRegenAt"`
	ExpiresAt        flexTimeValue `json:"expiresAt"`
	PeriodEnd        flexTimeValue `json:"periodEnd"`
}

type syntheticPayload struct {
	Plan                 string          `json:"plan"`
	PlanName             string          `json:"planName"`
	PlanWeeklyLimit      *syntheticQuota `json:"planWeeklyLimit"`
	RollingFiveHourLimit *syntheticQuota `json:"rollingFiveHourLimit"`
	WeeklyTokenLimit     *syntheticQuota `json:"weeklyTokenLimit"`
	Search               struct {
		Hourly *syntheticQuota `json:"hourly"`
	} `json:"search"`
	Quotas []syntheticQuota  `json:"quotas"`
	Limits []syntheticQuota  `json:"limits"`
	Usage  []syntheticQuota  `json:"usage"`
	Data   *syntheticPayload `json:"data"`
}

func (syntheticProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return querySynthetic(qc, syntheticAPIBase)
}

func querySynthetic(qc *QueryContext, base string) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("error.missing-account-information"))
	}
	var resp syntheticPayload
	headers := map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}
	if err := httpGetJSON(strings.TrimRight(base, "/")+"/v2/quotas", headers, &resp); err != nil {
		if strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403") {
			return nil, fmt.Errorf("%s", T("error.synthetic.key-invalid-expired"))
		}
		return nil, err
	}

	payloads := []*syntheticPayload{&resp}
	if resp.Data != nil {
		payloads = append(payloads, resp.Data)
	}
	snap := &Snapshot{Provider: "synthetic", Plan: Lit(syntheticPlan(resp)), Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}

	if quota := firstSyntheticQuota(payloads, func(p *syntheticPayload) *syntheticQuota { return p.PlanWeeklyLimit }); quota != nil {
		if percent, ok := quota.percent(true); ok {
			snap.Windows = append(snap.Windows, syntheticWindow("weekly", Msg("quota.window.weekly"), percent, quota))
		}
	}
	if len(snap.Windows) == 0 {
		for _, slot := range []struct {
			key, label string
			pick       func(*syntheticPayload) *syntheticQuota
		}{
			{"five-hour", T("quota.window.5h"), func(p *syntheticPayload) *syntheticQuota { return p.RollingFiveHourLimit }},
			{"weekly", T("quota.window.weekly"), func(p *syntheticPayload) *syntheticQuota { return p.WeeklyTokenLimit }},
			{"hourly", T("quota.window.hourly"), func(p *syntheticPayload) *syntheticQuota { return p.Search.Hourly }},
		} {
			if quota := firstSyntheticQuota(payloads, slot.pick); quota != nil {
				if percent, ok := quota.percent(false); ok {
					snap.Windows = append(snap.Windows, syntheticWindow(slot.key, Lit(slot.label), percent, quota))
				}
			}
		}
	}

	if len(snap.Windows) == 0 {
		for _, p := range payloads {
			for _, list := range [][]syntheticQuota{p.Quotas, p.Limits, p.Usage} {
				for i := range list {
					quota := &list[i]
					percent, ok := quota.percent(false)
					if !ok {
						continue
					}
					key, label := syntheticWindowMeta(quota)
					snap.Windows = append(snap.Windows, syntheticWindow(key, Lit(label), percent, quota))
				}
				if len(snap.Windows) > 0 {
					break
				}
			}
			if len(snap.Windows) > 0 {
				break
			}
		}
	}

	if len(snap.Windows) == 0 {
		return nil, fmt.Errorf("%s", T("error.synthetic.returned-no-quota-data"))
	}
	for i := range snap.Windows {
		if snap.Windows[i].Status == "exceeded" {
			snap.Status = "exceeded"
		} else if snap.Windows[i].Status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
	}
	return snap, nil
}

func firstSyntheticQuota(payloads []*syntheticPayload, pick func(*syntheticPayload) *syntheticQuota) *syntheticQuota {
	for _, payload := range payloads {
		if payload == nil {
			continue
		}
		if quota := pick(payload); quota != nil {
			return quota
		}
	}
	return nil
}

func syntheticPlan(resp syntheticPayload) string {
	if strings.TrimSpace(resp.PlanName) != "" {
		return strings.TrimSpace(resp.PlanName)
	}
	if strings.TrimSpace(resp.Plan) != "" {
		return strings.TrimSpace(resp.Plan)
	}
	if resp.Data != nil {
		if strings.TrimSpace(resp.Data.PlanName) != "" {
			return strings.TrimSpace(resp.Data.PlanName)
		}
		if strings.TrimSpace(resp.Data.Plan) != "" {
			return strings.TrimSpace(resp.Data.Plan)
		}
	}
	return "Synthetic"
}

func syntheticWindow(key string, label Localized, percent float64, quota *syntheticQuota) Window {
	return Window{
		Key:     key,
		Label:   label,
		Percent: percent,
		Status:  normalizeStatus("", percent),
		ResetAt: formatFlexTime(quota.reset()),
	}
}

func syntheticWindowMeta(quota *syntheticQuota) (string, string) {
	name := strings.ToLower(strings.TrimSpace(quota.Label))
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(quota.Name))
	}
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(quota.Type))
	}
	if name == "" {
		name = strings.ToLower(strings.TrimSpace(quota.Title))
	}
	if minutes := quota.minutes(); minutes > 0 {
		switch {
		case minutes == 5*60:
			return "five-hour", T("quota.window.5h")
		case minutes == 7*24*60:
			return "weekly", T("quota.window.weekly")
		case minutes == 30*24*60:
			return "monthly", T("quota.window.monthly")
		case minutes < 24*60:
			return "hourly", Tf("quota.field.hours-rounded", minutes/60)
		case minutes < 7*24*60:
			return "weekly", T("quota.window.weekly")
		default:
			return "monthly", T("quota.window.monthly")
		}
	}
	switch {
	case strings.Contains(name, "5 hour"), strings.Contains(name, "five"), strings.Contains(name, "滚动"):
		return "five-hour", T("quota.window.5h")
	case strings.Contains(name, "week"), strings.Contains(name, "周"):
		return "weekly", T("quota.window.weekly")
	case strings.Contains(name, "month"), strings.Contains(name, "月"):
		return "monthly", T("quota.window.monthly")
	case strings.Contains(name, "hour"), strings.Contains(name, "小时"):
		return "hourly", T("quota.window.hourly")
	}
	return "quota", T("quota.window.quota")
}

func (q *syntheticQuota) percent(percentagePoints bool) (float64, bool) {
	if q == nil {
		return 0, false
	}
	if value := firstFlex(q.PercentUsed, q.UsedPercent, q.UsagePercent, q.Percent); value != nil {
		return syntheticPercent(float64(*value), percentagePoints), true
	}
	if q.PercentRemaining != nil {
		return clampPercent(100 - syntheticPercent(float64(*q.PercentRemaining), percentagePoints)), true
	}

	limit := firstFlex(q.Limit, q.Max, q.Total)
	used := firstFlex(q.Used, q.Usage, q.Requests)
	remaining := q.Remaining
	if limit == nil && used != nil && remaining != nil {
		limit = point(float64(*used) + float64(*remaining))
	}
	if used == nil && limit != nil && remaining != nil {
		used = point(float64(*limit) - float64(*remaining))
	}
	if limit == nil || used == nil || *limit <= 0 {
		return 0, false
	}
	return percentFromUsed(float64(*used), float64(*limit)), true
}

func (q *syntheticQuota) minutes() float64 {
	if q.WindowMinutes != nil {
		return float64(*q.WindowMinutes)
	}
	return 0
}

func (q *syntheticQuota) reset() string {
	for _, value := range []flexTimeValue{q.ResetsAt, q.ResetAt, q.RenewsAt, q.RenewAt, q.NextRegenAt, q.ExpiresAt, q.PeriodEnd} {
		if strings.TrimSpace(string(value)) != "" {
			return string(value)
		}
	}
	return ""
}

func syntheticPercent(value float64, percentagePoints bool) float64 {
	if !percentagePoints && value <= 1 {
		value *= 100
	}
	return clampPercent(value)
}

func firstFlex(values ...*flexNumber) *flexNumber {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func point(v float64) *flexNumber {
	n := flexNumber(v)
	return &n
}
