package quota

import (
	"fmt"
	"strconv"
	"strings"
)

// 小米 MiMo Token Plan 的额度只在控制台页面上展示且需要登录，官方未开放用 API Key 查询额度
// （tp- Key 仅用于模型调用）。因此这里通过浏览器登录会话读取渲染后的 DOM。
const mimoPlatformURL = "https://platform.xiaomimimo.com/console/plan-manage"

func init() { Register(mimoProvider{}) }

type mimoProvider struct{}

func (mimoProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "mimo",
		Name:        "Xiaomi MiMo Token Plan",
		Description: T("在独立登录窗口登录小米 MiMo 平台后，读取 Token Plan 套餐用量与账户余额", "Sign in to the Xiaomi MiMo platform in the separate login window, then read Token Plan usage and account balance"),
		Mode:        ModeBrowser,
		DocsURL:     "https://mimo.mi.com/docs/zh-CN/tokenplan/Token%20Plan/quick-access",
	}
}

func (mimoProvider) LoginURL() string { return mimoPlatformURL }

// 页面解析规则见 backend/quota/scrape-rules/mimo.json（与 scripts/webfetch 共用）。
// 平台改版时只需更新该规则文件的选择器，无需改动这里。

// mimoPageData 是页面 DOM 抽取出的结构化数据（字段名对应 scrape-rules/mimo.json）。
type mimoPageData struct {
	PlanName     string   `json:"planName"`
	ExpiresAt    string   `json:"expiresAt"`
	Used         string   `json:"used"`
	Limit        string   `json:"limit"`
	Percent      *float64 `json:"percent"`
	TokenTotal   string   `json:"tokenTotal"`
	RequestCount string   `json:"requestCount"`
}

func (mimoProvider) Query(qc *QueryContext) (*Snapshot, error) {
	script, err := buildScrapeRuleScript("mimo")
	if err != nil {
		return nil, err
	}
	var page mimoPageData
	if err := browserFetch(qc, mimoPlatformURL, script, &page); err != nil {
		return nil, err
	}
	snap := &Snapshot{Provider: "mimo", Plan: page.PlanName, Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}
	if snap.Plan == "" {
		snap.Plan = "Token Plan"
	}

	if page.Limit != "" || page.Used != "" {
		percent := 0.0
		if page.Percent != nil {
			percent = *page.Percent
		} else if limit := parseAmount(page.Limit); limit > 0 {
			percent = parseAmount(page.Used) / limit * 100
		}
		if percent < 0 {
			percent = 0
		}
		status := normalizeStatus("", percent)
		if status == "exceeded" {
			snap.Status = "exceeded"
		} else if status == "warning" {
			snap.Status = "warning"
		}
		snap.Windows = append(snap.Windows, Window{
			Key:     "plan",
			Label:   T("套餐用量", "Plan usage"),
			Percent: percent,
			Status:  status,
			Detail:  humanizeTokens(parseAmount(page.Used)) + " / " + humanizeTokens(parseAmount(page.Limit)),
			ResetAt: page.ExpiresAt,
		})
	}

	if page.TokenTotal != "" {
		n := parseAmount(strings.TrimSuffix(strings.TrimSpace(page.TokenTotal), " Tokens"))
		snap.Stats = append(snap.Stats, Stat{Label: T("Token 总消耗", "Total token usage"), Value: humanizeTokens(n) + " Tokens"})
	}
	if page.RequestCount != "" {
		snap.Stats = append(snap.Stats, Stat{Label: T("请求次数", "Requests"), Value: page.RequestCount, Muted: true})
	}
	if len(snap.Windows) == 0 && len(snap.Stats) == 0 {
		return nil, fmt.Errorf("%s", T("MiMo 未读取到套餐数据，请确认已登录并开通 Token Plan", "MiMo found no plan data; make sure you are signed in and Token Plan is active"))
	}
	return snap, nil
}

// parseAmount 解析 "508,596,984" 这类带千分位的数字。
func parseAmount(s string) float64 {
	v, _ := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(s), ",", ""), 64)
	return v
}

// humanizeTokens 把原始 token 数换算成 K / M / B / T 易读单位（如 508,596,984 -> 508.6M）。
func humanizeTokens(n float64) string {
	units := []struct {
		value  float64
		suffix string
	}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}, {1e3, "K"}}
	for i, u := range units {
		if n < u.value {
			continue
		}
		out := strings.TrimSuffix(fmt.Sprintf("%.1f", n/u.value), ".0")
		if out == "1000" && i > 0 {
			u = units[i-1]
			out = strings.TrimSuffix(fmt.Sprintf("%.1f", n/u.value), ".0")
		}
		return out + u.suffix
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}
