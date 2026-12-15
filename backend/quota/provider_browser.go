package quota

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"quotapanel/backend/base/logging"
)

// 这些端点来自站点自身的登录会话，可能随站点更新而变化。
// 在对应站点的浏览器上下文中请求，不导出 Cookie 或访问令牌。
func init() {
	Register(claudeWebProvider{})
	Register(codexWebProvider{})
	Register(cursorWebProvider{})
}

type browserResponse struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
	// Mitigated 回传 Cloudflare 的 cf-mitigated 响应头，challenge 表示命中人机验证。
	Mitigated string `json:"cf"`
}

// ErrLoginExpired 表示站点已判定当前登录失效，需要用户重新登录。
var ErrLoginExpired = localizedError{Key: "error.login-expired"}

// ErrHumanVerification 表示站点要求先通过人机验证（Cloudflare 风控），
// 与登录失效不同：登录态可能仍然有效，只是当前请求被判为自动化。
var ErrHumanVerification = localizedError{Key: "error.browser.human-verification-required"}

// readBodyScript 是各站点脚本共用的响应读取片段：
// 先用 text 读出再尝试 JSON 解析，避免验证页返回 HTML 时 r.json() 直接抛异常。
const readBodyScript = `const __cf=r=>r.headers.get('cf-mitigated')||'';const __read=async r=>{const __t=await r.text();try{return JSON.parse(__t)}catch(e){return null}};`

func browserFetch(qc *QueryContext, pageURL, script string, out any) error {
	if qc.Browser == nil {
		return fmt.Errorf("%s", T("error.browser.query-unavailable"))
	}
	raw, err := qc.Browser.Run(qc.Account.ID, pageURL, script)
	if err != nil {
		return err
	}
	var res browserResponse
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return fmt.Errorf(T("error.browser.invalid-quota-response-format"), err)
	}
	// 先判定风控：命中人机验证时 403 并不代表登录失效，
	// 按登录失效处理会让用户反复去重新登录却始终过不了验证。
	if strings.EqualFold(res.Mitigated, "challenge") {
		return ErrHumanVerification
	}
	if res.Status == 401 || res.Status == 403 {
		return ErrLoginExpired
	}
	if res.Status < 200 || res.Status >= 300 {
		return fmt.Errorf(T("error.browser.quota-query-failed-http"), res.Status)
	}
	if len(res.Body) == 0 || string(res.Body) == "null" {
		return fmt.Errorf("%s", T("error.browser.quota-endpoint-returned-no-data"))
	}
	// 浏览器类供应商的接口没有公开文档，响应结构靠逆向推断，容易随站点改版失效。
	// 这里把原始响应写入日志，便于对照真实结构校正 provider 的字段映射。
	logging.Debug("quota browser raw response: %s", truncateText(strings.Join(strings.Fields(string(res.Body)), ""), 800))
	return json.Unmarshal(res.Body, out)
}

type claudeWebProvider struct{}

func (claudeWebProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "claude-web", Name: T("provider.claude-web.name"), Description: T("provider.claude-web.description"), Mode: ModeBrowser, DocsURL: "https://github.com/f-is-h/Usage4Claude"}
}
func (claudeWebProvider) LoginURL() string { return "https://claude.ai/settings/usage" }

// claudeUsageScript 在已登录的 claude.ai 页面内读取组织与用量接口。
const claudeUsageScript = `(async()=>{` + readBodyScript + `const o=await fetch('/api/organizations',{credentials:'include',cache:'no-store'});if(!o.ok)return JSON.stringify({status:o.status,cf:__cf(o),body:null});const orgs=await __read(o);const id=Array.isArray(orgs)&&orgs[0]&&(orgs[0].uuid||orgs[0].id);if(!id)return JSON.stringify({status:404,body:null});const r=await fetch('/api/organizations/'+encodeURIComponent(id)+'/usage',{credentials:'include',cache:'no-store'});return JSON.stringify({status:r.status,cf:__cf(r),body:await __read(r)})})()`

func (p claudeWebProvider) Query(qc *QueryContext) (*Snapshot, error) {
	var body map[string]json.RawMessage
	if err := browserFetch(qc, p.LoginURL(), claudeUsageScript, &body); err != nil {
		return nil, err
	}
	snap := &Snapshot{Provider: "claude-web", Plan: Msg("provider.claude-web.name"), Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}
	for _, field := range []struct {
		Key   string
		Label Localized
	}{{"five_hour", Msg("quota.window.5h")}, {"seven_day", Msg("quota.window.weekly")}, {"seven_day_opus", Msg("quota.window.opus-weekly")}, {"seven_day_sonnet", Msg("quota.window.sonnet-weekly")}} {
		var v struct {
			Utilization float64 `json:"utilization"`
			ResetsAt    string  `json:"resets_at"`
		}
		if len(body[field.Key]) == 0 || string(body[field.Key]) == "null" {
			continue
		}
		if err := json.Unmarshal(body[field.Key], &v); err != nil {
			continue
		}
		status := normalizeStatus("", v.Utilization)
		if status == "exceeded" {
			snap.Status = "exceeded"
		} else if status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
		snap.Windows = append(snap.Windows, Window{Key: field.Key, Label: field.Label, Percent: v.Utilization, Status: status, ResetAt: formatISODisplay(v.ResetsAt)})
	}
	if len(snap.Windows) == 0 {
		return nil, fmt.Errorf("%s", T("error.browser.claude-returned-no-quota-windows-check"))
	}
	return snap, nil
}

type codexWebProvider struct{}

func (codexWebProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "codex-web", Name: "ChatGPT / Codex", Description: T("provider.codex-web.description"), Mode: ModeBrowser, DocsURL: "https://github.com/deviffyy/OpenQuota"}
}
func (codexWebProvider) LoginURL() string { return "https://chatgpt.com/" }

func (p codexWebProvider) Query(qc *QueryContext) (*Snapshot, error) {
	script := `(async()=>{` + readBodyScript + `const s=await fetch('/api/auth/session',{credentials:'include',cache:'no-store'});if(!s.ok)return JSON.stringify({status:s.status,cf:__cf(s),body:null});const session=await __read(s);if(!session||!session.accessToken)return JSON.stringify({status:401,body:null});const r=await fetch('/backend-api/wham/usage',{credentials:'include',cache:'no-store',headers:{Authorization:'Bearer '+session.accessToken}});return JSON.stringify({status:r.status,cf:__cf(r),body:await __read(r)})})()`
	var body struct {
		Plan      string `json:"plan_type"`
		RateLimit struct {
			Primary   *codexWindow `json:"primary_window"`
			Secondary *codexWindow `json:"secondary_window"`
		} `json:"rate_limit"`
	}
	if err := browserFetch(qc, p.LoginURL(), script, &body); err != nil {
		return nil, err
	}
	snap := &Snapshot{Provider: "codex-web", Plan: Lit(strings.ToUpper(body.Plan)), Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}
	for i, v := range []*codexWindow{body.RateLimit.Primary, body.RateLimit.Secondary} {
		if v == nil {
			continue
		}
		key, label := "five-hour", Msg("quota.window.5h")
		if i == 1 {
			key, label = "weekly", Msg("quota.window.weekly")
		}
		status := normalizeStatus("", v.UsedPercent)
		if status == "exceeded" {
			snap.Status = "exceeded"
		} else if status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
		reset := ""
		if v.ResetAt > 0 {
			reset = time.Unix(v.ResetAt, 0).Local().Format("01-02 15:04")
		}
		snap.Windows = append(snap.Windows, Window{Key: key, Label: label, Percent: v.UsedPercent, Status: status, ResetAt: reset})
	}
	if len(snap.Windows) == 0 {
		return nil, fmt.Errorf("%s", T("error.browser.codex-returned-no-quota-windows-check"))
	}
	return snap, nil
}

type codexWindow struct {
	UsedPercent float64 `json:"used_percent"`
	ResetAt     int64   `json:"reset_at"`
}

type cursorWebProvider struct{}

func (cursorWebProvider) Info() ProviderInfo {
	return ProviderInfo{ID: "cursor-web", Name: "Cursor", Description: T("provider.cursor-web.description"), Mode: ModeBrowser, DocsURL: "https://github.com/deviffyy/OpenQuota"}
}
func (cursorWebProvider) LoginURL() string { return "https://cursor.com/dashboard" }

func (p cursorWebProvider) Query(qc *QueryContext) (*Snapshot, error) {
	script := `(async()=>{` + readBodyScript + `const r=await fetch('/api/usage-summary',{credentials:'include',cache:'no-store'});return JSON.stringify({status:r.status,cf:__cf(r),body:await __read(r)})})()`
	var body map[string]any
	if err := browserFetch(qc, p.LoginURL(), script, &body); err != nil {
		return nil, err
	}
	snap := &Snapshot{Provider: "cursor-web", Plan: Msg("quota.plan.cursor-subscription"), Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}
	if plan, ok := body["planUsage"].(map[string]any); ok {
		if percent, ok := plan["totalPercentUsed"].(float64); ok {
			percent = max(0, min(100, percent))
			status := normalizeStatus("", percent)
			snap.Status = status
			reset, _ := body["billingCycleEnd"].(string)
			snap.Windows = append(snap.Windows, Window{Key: "period", Label: Msg("quota.window.current-period"), Percent: percent, Status: status, ResetAt: formatISODisplay(reset)})
		}
	}
	if len(snap.Windows) == 0 {
		if individual, ok := body["individualUsage"].(map[string]any); ok {
			if plan, ok := individual["plan"].(map[string]any); ok {
				if percent, ok := plan["totalPercentUsed"].(float64); ok {
					percent = max(0, min(100, percent))
					status := normalizeStatus("", percent)
					snap.Status = status
					reset, _ := body["billingCycleEnd"].(string)
					snap.Windows = append(snap.Windows, Window{Key: "period", Label: Msg("quota.window.current-period"), Percent: percent, Status: status, ResetAt: formatISODisplay(reset)})
				}
			}
		}
	}
	if len(snap.Windows) == 0 {
		return nil, fmt.Errorf("%s", T("error.browser.cursor-returned-no-recognizable-quota-data"))
	}
	return snap, nil
}
