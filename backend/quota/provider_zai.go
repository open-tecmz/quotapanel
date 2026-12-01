package quota

import (
	"fmt"
	"strings"
)

func init() { Register(zaiProvider{}) }

type zaiProvider struct{}

func (zaiProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "zai", Name: "Z.ai Coding Plan", Description: T("显示 GLM Coding Plan 的滚动与每周窗口（含信用额度）", "Shows rolling and weekly GLM Coding Plan windows (including credit limits)"), Mode: ModeAPI, KeyLabel: "API Key", KeyHint: T("请输入 Z.ai API Key", "Enter Z.ai API Key"), DocsURL: "https://github.com/deviffyy/OpenQuota"}
}

type zaiQuota struct {
	Data struct {
		Limits []struct {
			Type          string  `json:"type"`
			Name          string  `json:"name"`
			Unit          float64 `json:"unit"`
			Number        float64 `json:"number"`
			Percentage    float64 `json:"percentage"`
			NextResetTime int64   `json:"nextResetTime"`
			CurrentValue  float64 `json:"currentValue"`
			Usage         float64 `json:"usage"`
		} `json:"limits"`
	} `json:"data"`
}

func (zaiProvider) Query(qc *QueryContext) (*Snapshot, error) {
	var resp zaiQuota
	if err := httpGetJSON("https://api.z.ai/api/monitor/usage/quota/limit", map[string]string{"Authorization": "Bearer " + strings.TrimSpace(qc.Account.Key)}, &resp); err != nil {
		return nil, err
	}
	snap := &Snapshot{Provider: "zai", Plan: "GLM Coding Plan", Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}
	for _, v := range resp.Data.Limits {
		kind := v.Type
		if kind == "" {
			kind = v.Name
		}
		if kind != "TOKENS_LIMIT" && kind != "TIME_LIMIT" && kind != "CREDIT_LIMIT" {
			continue
		}
		key, label := "session", T("滚动窗口", "Rolling window")
		percent := v.Percentage
		detail := ""
		if kind == "TIME_LIMIT" {
			key, label = "search", T("网页搜索", "Web search")
			if v.Usage > 0 {
				percent = v.CurrentValue / v.Usage * 100
			}
			detail = fmt.Sprintf("%.0f / %.0f", v.CurrentValue, v.Usage)
		} else {
			var ok bool
			key, label, ok = zaiWindow(v.Unit, v.Number)
			if !ok {
				continue
			}
			// Credit limits: fall back to a computed percentage when not provided.
			if kind == "CREDIT_LIMIT" && v.Usage > 0 && percent <= 0 && v.CurrentValue > 0 {
				percent = v.CurrentValue / v.Usage * 100
			}
			if kind == "CREDIT_LIMIT" && v.Usage > 0 {
				detail = fmt.Sprintf("%.0f / %.0f", v.CurrentValue, v.Usage)
			}
		}
		percent = max(0, min(100, percent))
		status := normalizeStatus("", percent)
		if status == "exceeded" {
			snap.Status = "exceeded"
		} else if status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
		snap.Windows = append(snap.Windows, Window{Key: key, Label: label, Percent: percent, Status: status, Detail: detail, ResetAt: formatEpochMillis(v.NextResetTime)})
	}
	if len(snap.Windows) == 0 {
		return nil, fmt.Errorf("%s", T("Z.ai 未返回 Coding Plan 额度", "Z.ai returned no Coding Plan quota"))
	}
	return snap, nil
}

func zaiWindow(unit, count float64) (string, string, bool) {
	if count <= 0 {
		return "", "", false
	}
	days := count
	switch unit {
	case 3:
		days /= 24
	case 4:
	case 5:
		days *= 30
	case 6:
		days *= 7
	default:
		return "", "", false
	}
	if days >= 1 {
		return "weekly", T("长期窗口", "Long-term window"), true
	}
	return "session", T("滚动窗口", "Rolling window"), true
}
