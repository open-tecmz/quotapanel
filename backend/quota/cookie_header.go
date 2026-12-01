package quota

import "strings"

// normalizeCookieHeader 把从浏览器复制来的 Cookie 字符串整理成合法的请求头值：
// 去掉可选的 "Cookie:" 前缀、把 CRLF / 换行折叠为分隔符、按 ";" 重排并去掉空项。
// 带换行的内容直接放进 Header.Set 会被 net/http 判为非法头。
func normalizeCookieHeader(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if len(raw) >= len("cookie:") && strings.EqualFold(raw[:len("cookie:")], "cookie:") {
		raw = raw[len("cookie:"):]
	}
	raw = strings.NewReplacer("\r\n", ";", "\r", ";", "\n", ";").Replace(raw)
	parts := strings.Split(raw, ";")
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			cleaned = append(cleaned, part)
		}
	}
	return strings.Join(cleaned, "; ")
}
