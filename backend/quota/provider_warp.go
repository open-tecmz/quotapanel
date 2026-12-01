package quota

import (
	"fmt"
	"runtime"
	"strings"
)

const warpAPIBase = "https://app.warp.dev"

func init() { Register(warpProvider{}) }

type warpProvider struct{}

func (warpProvider) Info() ProviderInfo {
	return ProviderInfo{
		ID:          "warp",
		Name:        "Warp",
		Description: T("查询 Warp 的月度请求额度与赠送额度", "Queries Warp monthly request quota and bonus grants"),
		Mode:        ModeAPI,
		KeyLabel:    "API Key",
		KeyHint:     T("请输入 Warp API Key", "Enter Warp API Key"),
		DocsURL:     "https://www.warp.dev",
	}
}

const warpGraphQLQuery = `query GetRequestLimitInfo($requestContext: RequestContext!) {
  user(requestContext: $requestContext) {
    __typename
    ... on UserOutput {
      user {
        requestLimitInfo {
          isUnlimited
          nextRefreshTime
          requestLimit
          requestsUsedSinceLastRefresh
        }
        bonusGrants {
          requestCreditsGranted
          requestCreditsRemaining
          expiration
        }
        workspaces {
          bonusGrantsInfo {
            grants {
              requestCreditsGranted
              requestCreditsRemaining
              expiration
            }
          }
        }
      }
    }
  }
}`

type warpGrant struct {
	Granted    *flexNumber   `json:"requestCreditsGranted"`
	Remaining  *flexNumber   `json:"requestCreditsRemaining"`
	Expiration flexTimeValue `json:"expiration"`
}

type warpLimitInfo struct {
	IsUnlimited     warpBool      `json:"isUnlimited"`
	NextRefreshTime flexTimeValue `json:"nextRefreshTime"`
	RequestLimit    *flexNumber   `json:"requestLimit"`
	RequestsUsed    *flexNumber   `json:"requestsUsedSinceLastRefresh"`
}

type warpResponse struct {
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Data struct {
		User struct {
			TypeName string `json:"__typename"`
			User     struct {
				RequestLimitInfo *warpLimitInfo `json:"requestLimitInfo"`
				BonusGrants      []warpGrant    `json:"bonusGrants"`
				Workspaces       []struct {
					BonusGrantsInfo struct {
						Grants []warpGrant `json:"grants"`
					} `json:"bonusGrantsInfo"`
				} `json:"workspaces"`
			} `json:"user"`
		} `json:"user"`
	} `json:"data"`
}

func (warpProvider) Query(qc *QueryContext) (*Snapshot, error) {
	return queryWarp(qc, warpAPIBase)
}

func queryWarp(qc *QueryContext, base string) (*Snapshot, error) {
	if qc == nil || qc.Account == nil {
		return nil, fmt.Errorf("%s", T("缺少账号信息", "Missing account information"))
	}
	osName := runtime.GOOS
	if osName == "" {
		osName = "unknown"
	}
	headers := map[string]string{
		"Authorization":      "Bearer " + strings.TrimSpace(qc.Account.Key),
		"Accept":             "application/json",
		"User-Agent":         "Warp/1.0",
		"x-warp-client-id":   "warp-app",
		"x-warp-os-category": osName,
		"x-warp-os-name":     osName,
		"x-warp-os-version":  "1.0",
	}
	body := map[string]interface{}{
		"query":         warpGraphQLQuery,
		"operationName": "GetRequestLimitInfo",
		"variables": map[string]interface{}{
			"requestContext": map[string]interface{}{
				"clientContext": map[string]interface{}{},
				"osContext": map[string]interface{}{
					"category": osName,
					"name":     osName,
					"version":  "1.0",
				},
			},
		},
	}

	var resp warpResponse
	if err := httpPostJSON(strings.TrimRight(base, "/")+"/graphql/v2?op=GetRequestLimitInfo", headers, body, &resp); err != nil {
		if strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "HTTP 403") {
			return nil, fmt.Errorf("%s", T("Warp API Key 无效或已过期", "Warp API key is invalid or expired"))
		}
		return nil, err
	}
	if len(resp.Errors) > 0 {
		message := strings.TrimSpace(resp.Errors[0].Message)
		if strings.Contains(strings.ToLower(message), "unauthorized") || strings.Contains(strings.ToLower(message), "authentication") {
			return nil, fmt.Errorf("%s", T("Warp API Key 无效或已过期", "Warp API key is invalid or expired"))
		}
		if message == "" {
			message = T("GraphQL 请求失败", "GraphQL request failed")
		}
		return nil, fmt.Errorf(T("Warp 查询失败: %s", "Warp query failed: %s"), truncateText(message, 200))
	}
	user := resp.Data.User
	if user.TypeName != "" && user.TypeName != "UserOutput" {
		return nil, fmt.Errorf("%s", T("Warp 返回了未预期的用户类型，无法解析额度", "Warp returned an unexpected user type; cannot parse the quota"))
	}
	info := user.User.RequestLimitInfo
	if info == nil {
		return nil, fmt.Errorf("%s", T("Warp 未返回请求额度信息", "Warp returned no request quota information"))
	}

	snap := &Snapshot{Provider: "warp", Plan: "Warp", Status: "ok", Windows: []Window{}, Balances: []Stat{}, Stats: []Stat{}, UpdatedAt: now()}
	if info.IsUnlimited {
		snap.Stats = append(snap.Stats, Stat{Label: T("请求额度", "Request quota"), Value: T("不限量", "Unlimited")})
	} else if info.RequestLimit != nil && *info.RequestLimit > 0 {
		used := 0.0
		if info.RequestsUsed != nil {
			used = float64(*info.RequestsUsed)
		}
		percent := percentFromUsed(used, float64(*info.RequestLimit))
		snap.Windows = append(snap.Windows, Window{
			Key:     "monthly",
			Label:   T("月度请求", "Monthly requests"),
			Percent: percent,
			Status:  normalizeStatus("", percent),
			Detail:  fmt.Sprintf("%.0f / %.0f", used, float64(*info.RequestLimit)),
			ResetAt: formatFlexTime(string(info.NextRefreshTime)),
		})
	}

	grants := append([]warpGrant{}, user.User.BonusGrants...)
	for _, workspace := range user.User.Workspaces {
		grants = append(grants, workspace.BonusGrantsInfo.Grants...)
	}
	var granted, remaining float64
	for _, grant := range grants {
		if grant.Granted != nil {
			granted += float64(*grant.Granted)
		}
		if grant.Remaining != nil {
			remaining += float64(*grant.Remaining)
		}
	}
	if len(grants) > 0 && (granted > 0 || remaining > 0) {
		snap.Stats = append(snap.Stats, Stat{Label: T("赠送额度", "Bonus grants"), Value: Tf("剩余 %.0f / %.0f", "Remaining %.0f / %.0f", remaining, granted)})
	}

	if len(snap.Windows) == 0 && !info.IsUnlimited {
		return nil, fmt.Errorf("%s", T("Warp 未返回可展示的请求额度", "Warp returned no displayable request quota"))
	}
	for _, window := range snap.Windows {
		if window.Status == "exceeded" {
			snap.Status = "exceeded"
		} else if window.Status == "warning" && snap.Status == "ok" {
			snap.Status = "warning"
		}
	}
	return snap, nil
}

// warpBool 兼容 GraphQL 返回的布尔、数字与字符串三种形态，null 视为 false。
type warpBool bool

func (b *warpBool) UnmarshalJSON(data []byte) error {
	raw := strings.ToLower(strings.TrimSpace(string(data)))
	raw = strings.Trim(raw, `"`)
	switch raw {
	case "", "null", "false", "0", "no":
		*b = false
	case "true", "1", "yes":
		*b = true
	default:
		return fmt.Errorf("%s", T("无效布尔值", "Invalid boolean value"))
	}
	return nil
}
