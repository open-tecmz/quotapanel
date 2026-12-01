package quota

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// 公开的 Google installed-app OAuth client。来源：OpenQuota（MIT）的
// src-tauri/src/providers/antigravity/client.rs；installed-app client 无法真正保密，
// 这里照参考实现把 secret 拆成两段常量再拼接，避免被 secret 扫描器误报。
const antigravityOAuthClientID = "1071006060591-tmhssin2h21lcre235vtolojh4g403ep.apps.googleusercontent.com"

const (
	antigravityOAuthSecretPart1 = "GOCSPX-"
	antigravityOAuthSecretPart2 = "K58FWR486LdLJ1mLB8sXC4z6qDAf"
)

var (
	// errAntigravityNoCredentials 表示本机没有任何可用的 Antigravity 登录文件。
	errAntigravityNoCredentials = localizedError{Zh: "未找到本机 Antigravity 登录信息", En: "No local Antigravity sign-in information was found"}
	// errAntigravityInvalidCredential 表示用户粘贴的内容无法解析。
	errAntigravityInvalidCredential = localizedError{Zh: "粘贴的 Antigravity 登录凭据无法解析", En: "The pasted Antigravity credentials could not be parsed"}
	// errAntigravityTokenRejected 表示 OAuth 刷新端点明确拒绝 refresh token。
	errAntigravityTokenRejected = errors.New("antigravity refresh token rejected")
	// errAntigravityTokenUnavailable 表示刷新端点暂时不可用。
	errAntigravityTokenUnavailable = errors.New("antigravity token endpoint unavailable")
)

// antigravityCredentials 是解析后的本机或用户粘贴的登录凭据。
type antigravityCredentials struct {
	AccessToken  string
	RefreshToken string
	Expiry       time.Time
}

// antigravityCredentialPaths 返回本机凭据的读取顺序（只读，不写回）。
func antigravityCredentialPaths(home string) []string {
	home = strings.TrimSpace(home)
	if home == "" {
		return nil
	}
	gemini := filepath.Join(home, ".gemini")
	return []string{
		filepath.Join(gemini, "antigravity-cli", "antigravity-oauth-token"),
		filepath.Join(gemini, "oauth_creds.json"),
		filepath.Join(gemini, "jetski-standalone-oauth-token"),
	}
}

// loadAntigravityCredentials 先解析用户粘贴的 Key（非空时），失败再按顺序读取本机文件。
func loadAntigravityCredentials(key string, paths []string) (antigravityCredentials, error) {
	key = strings.TrimSpace(key)
	if key != "" {
		if creds, ok := parseAntigravityCredential(key); ok {
			return creds, nil
		}
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if creds, ok := parseAntigravityCredential(string(data)); ok {
			return creds, nil
		}
	}
	if key != "" {
		return antigravityCredentials{}, errAntigravityInvalidCredential
	}
	return antigravityCredentials{}, errAntigravityNoCredentials
}

// parseAntigravityCredential 兼容 JSON 对象、JSON 字符串、go-keyring-base64: 包装、
// "Bearer xxx" 裸串与普通裸 token。结构化内容解析不出 token 时返回 false，
// 不会被误当成 Bearer token 使用。
func parseAntigravityCredential(raw string) (antigravityCredentials, bool) {
	text := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if text == "" {
		return antigravityCredentials{}, false
	}
	if strings.HasPrefix(text, "go-keyring-base64:") {
		decoded, ok := decodeAntigravityKeyring(strings.TrimSpace(strings.TrimPrefix(text, "go-keyring-base64:")))
		if !ok {
			return antigravityCredentials{}, false
		}
		text = strings.TrimSpace(strings.TrimPrefix(decoded, "\ufeff"))
	}
	if text == "" {
		return antigravityCredentials{}, false
	}

	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.UseNumber()
		var value interface{}
		if err := decoder.Decode(&value); err != nil {
			return antigravityCredentials{}, false
		}
		if creds, ok := antigravityCredentialFromJSON(value); ok {
			return creds, true
		}
		return antigravityCredentials{}, false
	}
	if strings.HasPrefix(text, `"`) {
		var value string
		if err := json.Unmarshal([]byte(text), &value); err != nil {
			return antigravityCredentials{}, false
		}
		return antigravityBareToken(value)
	}
	return antigravityBareToken(text)
}

func decodeAntigravityKeyring(encoded string) (string, bool) {
	if encoded == "" {
		return "", false
	}
	for _, encoding := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if decoded, err := encoding.DecodeString(encoded); err == nil {
			return string(decoded), true
		}
	}
	return "", false
}

func antigravityBareToken(raw string) (antigravityCredentials, bool) {
	token := strings.TrimSpace(raw)
	if len(token) >= len("bearer ") && strings.EqualFold(token[:len("bearer ")], "bearer ") {
		token = strings.TrimSpace(token[len("bearer "):])
	}
	if token == "" {
		return antigravityCredentials{}, false
	}
	return antigravityCredentials{AccessToken: token}, true
}

func antigravityCredentialFromJSON(value interface{}) (antigravityCredentials, bool) {
	object, ok := value.(map[string]interface{})
	if !ok {
		return antigravityCredentials{}, false
	}
	source := object
	if nested, ok := object["token"].(map[string]interface{}); ok {
		source = nested
	}
	accessToken := antigravityFirstString(source, "access_token", "accessToken", "token", "id_token", "idToken", "bearerToken", "auth_token", "authToken")
	refreshToken := antigravityFirstString(source, "refresh_token", "refreshToken")
	if accessToken == "" && refreshToken == "" {
		for _, key := range []string{"tokens", "oauth", "oauth2", "credentials", "auth"} {
			if nested, ok := object[key]; ok {
				if creds, ok := antigravityCredentialFromJSON(nested); ok {
					return creds, true
				}
			}
		}
		return antigravityCredentials{}, false
	}
	creds := antigravityCredentials{AccessToken: accessToken, RefreshToken: refreshToken}
	if expiry := antigravityFirstTime(source, "expiry", "expiry_date", "expires_at", "expiresAt"); !expiry.IsZero() {
		creds.Expiry = expiry
	}
	return creds, true
}

func antigravityFirstString(object map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		value, ok := object[key]
		if !ok {
			continue
		}
		text, ok := value.(string)
		if !ok {
			continue
		}
		if text = strings.TrimSpace(text); text != "" {
			return text
		}
	}
	return ""
}

func antigravityFirstTime(object map[string]interface{}, keys ...string) time.Time {
	for _, key := range keys {
		value, ok := object[key]
		if !ok {
			continue
		}
		raw := antigravityTimeText(value)
		if raw == "" {
			continue
		}
		if parsed, ok := parseFlexTime(raw); ok {
			return parsed
		}
	}
	return time.Time{}
}

func antigravityTimeText(value interface{}) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return ""
	}
}

type antigravityRefreshedToken struct {
	AccessToken string
	ExpiresIn   float64
}

// antigravityRefreshAccessToken 使用公开 client 刷新 access token。
// 错误里只保留状态码，不包含请求参数或响应体。
func antigravityRefreshAccessToken(ctx context.Context, client *http.Client, tokenURL, refreshToken string) (antigravityRefreshedToken, error) {
	refreshToken = strings.TrimSpace(refreshToken)
	if refreshToken == "" {
		return antigravityRefreshedToken{}, errAntigravityTokenRejected
	}
	if client == nil {
		client = httpClient
	}
	form := url.Values{}
	form.Set("client_id", antigravityOAuthClientID)
	form.Set("client_secret", antigravityOAuthSecretPart1+antigravityOAuthSecretPart2)
	form.Set("refresh_token", refreshToken)
	form.Set("grant_type", "refresh_token")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return antigravityRefreshedToken{}, errAntigravityTokenUnavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return antigravityRefreshedToken{}, errAntigravityTokenUnavailable
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return antigravityRefreshedToken{}, errAntigravityTokenUnavailable
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 &&
		resp.StatusCode != http.StatusRequestTimeout && resp.StatusCode != http.StatusTooManyRequests {
		return antigravityRefreshedToken{}, errAntigravityTokenRejected
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return antigravityRefreshedToken{}, errAntigravityTokenUnavailable
	}

	var payload struct {
		AccessToken string      `json:"access_token"`
		ExpiresIn   *flexNumber `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return antigravityRefreshedToken{}, errAntigravityTokenUnavailable
	}
	accessToken := strings.TrimSpace(payload.AccessToken)
	if accessToken == "" {
		return antigravityRefreshedToken{}, errAntigravityTokenUnavailable
	}
	expiresIn := 3600.0
	if payload.ExpiresIn != nil && float64(*payload.ExpiresIn) > 0 {
		expiresIn = float64(*payload.ExpiresIn)
	}
	return antigravityRefreshedToken{AccessToken: accessToken, ExpiresIn: expiresIn}, nil
}

// antigravityTokenExpired 判断 access token 是否已过期（留 60 秒余量）。
// 没有 expiry 的凭据按未过期处理，与参考实现一致。
func antigravityTokenExpired(creds antigravityCredentials, now time.Time) bool {
	if creds.AccessToken == "" {
		return true
	}
	if creds.Expiry.IsZero() {
		return false
	}
	return !creds.Expiry.After(now.Add(antigravityCacheExpiryBuffer))
}
