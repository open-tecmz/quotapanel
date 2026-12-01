package quota

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"quotapanel/backend/base/logging"
)

var httpClient = &http.Client{Timeout: 20 * time.Second}

const (
	// retryMaxWait 限制重试前的等待上限：超过它的 Retry-After 直接返回错误，
	// 避免一次全量查询被供应商的长时间限流窗口拖住。
	retryMaxWait = 5 * time.Second
	// retryFallbackWait 是供应商没有给出 Retry-After 时的退避间隔。
	retryFallbackWait = 500 * time.Millisecond
)

// retrySleep 供测试替换，避免测试里真实等待。
var retrySleep = time.Sleep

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
		return fmt.Errorf(T("解析响应失败: %w", "Failed to parse the response: %w"), err)
	}
	return nil
}

// httpRequestBody 执行请求并读取响应；遇到 429 / 503 时按 Retry-After 自动重试一次。
// 目前额度查询都是只读请求，重试不会产生副作用；将来接入写接口时需要单独评估。
// 非 2xx 统一返回截断到 300 字符的错误，错误文案与调用方的状态码判断保持一致。
func httpRequestBody(req *http.Request) ([]byte, error) {
	resp, body, err := doRequest(req)
	if err != nil {
		return nil, err
	}
	wait, retry := retryWait(resp)
	if !retry {
		return bodyOrError(resp, body)
	}
	logging.Info("quota http: 供应商返回 %d，%.1f 秒后重试一次", resp.StatusCode, wait.Seconds())
	retrySleep(wait)
	next, err := requestForRetry(req)
	if err != nil {
		return nil, statusError(resp, body)
	}
	resp, body, err = doRequest(next)
	if err != nil {
		return nil, err
	}
	return bodyOrError(resp, body)
}

// doRequest 发起一次请求并读完响应体，响应体已关闭。
func doRequest(req *http.Request) (*http.Response, []byte, error) {
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, nil, err
	}
	return resp, body, nil
}

func bodyOrError(resp *http.Response, body []byte) ([]byte, error) {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, statusError(resp, body)
	}
	return body, nil
}

func statusError(resp *http.Response, body []byte) error {
	snippet := string(body)
	if len(snippet) > 300 {
		snippet = snippet[:300]
	}
	return fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet)
}

// retryWait 判断当前响应是否值得重试：仅 429 / 503，且等待时间不超过 retryMaxWait。
func retryWait(resp *http.Response) (time.Duration, bool) {
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable {
		return 0, false
	}
	raw := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if raw == "" {
		return retryFallbackWait, true
	}
	if secs, err := strconv.Atoi(raw); err == nil {
		wait := time.Duration(secs) * time.Second
		if wait < 0 {
			wait = 0
		}
		return wait, wait <= retryMaxWait
	}
	if at, err := http.ParseTime(raw); err == nil {
		wait := time.Until(at)
		if wait < 0 {
			wait = 0
		}
		return wait, wait <= retryMaxWait
	}
	return retryFallbackWait, true
}

// requestForRetry 重建一个可再次发送的请求；请求体无法重建时不重试。
func requestForRetry(req *http.Request) (*http.Request, error) {
	next := req.Clone(req.Context())
	if req.Body == nil || req.Body == http.NoBody {
		next.Body = nil
		return next, nil
	}
	if req.GetBody == nil {
		return nil, fmt.Errorf("%s", T("请求体不可重放", "The request body cannot be replayed"))
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	next.Body = body
	return next, nil
}
