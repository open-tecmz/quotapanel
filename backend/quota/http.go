package quota

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var httpClient = &http.Client{Timeout: 20 * time.Second}

// httpGetJSON 发起 GET 请求并把响应解析到 out。
// 非 2xx 状态码返回包含响应体片段的错误，便于前端展示。
func httpGetJSON(url string, headers map[string]string, out interface{}) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	applyHeaders(req, headers)
	return httpDo(req, out)
}

// httpPostJSON 发起 JSON 请求体的 POST。body 为 []byte / string 时原样发送，
// nil 表示空请求体，其它类型会被 json.Marshal。响应解析与错误格式和
// httpGetJSON 保持一致。
func httpPostJSON(url string, headers map[string]string, body interface{}, out interface{}) error {
	var reader io.Reader
	switch v := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(v)
	case string:
		reader = strings.NewReader(v)
	default:
		data, err := json.Marshal(v)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(http.MethodPost, url, reader)
	if err != nil {
		return err
	}
	if reader != nil && !hasHeader(headers, "Content-Type") {
		req.Header.Set("Content-Type", "application/json")
	}
	applyHeaders(req, headers)
	return httpDo(req, out)
}

// httpPostForm 以 application/x-www-form-urlencoded 提交表单，响应按 JSON 解析。
func httpPostForm(url string, headers map[string]string, form url.Values, out interface{}) error {
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	if !hasHeader(headers, "Content-Type") {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	applyHeaders(req, headers)
	return httpDo(req, out)
}

// httpGetText 发起 GET 请求并返回原始响应体，供需要从 HTML 中抓取字段的场景使用。
func httpGetText(url string, headers map[string]string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	applyHeaders(req, headers)
	body, err := httpRequestBody(req)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func applyHeaders(req *http.Request, headers map[string]string) {
	for k, v := range headers {
		req.Header.Set(k, v)
	}
}

func hasHeader(headers map[string]string, name string) bool {
	for k := range headers {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func httpDo(req *http.Request, out interface{}) error {
	body, err := httpRequestBody(req)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("解析响应失败: %w", err)
	}
	return nil
}

// httpRequestBody 执行请求并读取响应；非 2xx 统一返回截断到 300 字符的错误。
func httpRequestBody(req *http.Request) ([]byte, error) {
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := string(body)
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
	}
	return body, nil
}
