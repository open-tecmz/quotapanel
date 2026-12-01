package quota

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// percentFromUsed 按 used/limit 计算百分比并夹到 0~100。
// limit 非正数时无法计算，返回 0（调用方应据此跳过该窗口）。
func percentFromUsed(used, limit float64) float64 {
	if limit <= 0 || math.IsNaN(used) || math.IsNaN(limit) {
		return 0
	}
	return clampPercent(used / limit * 100)
}

// clampPercent 把任意百分比夹到 0~100。
func clampPercent(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// parseFlexTime 统一解析毫秒时间戳、秒时间戳和 ISO8601 字符串。
// 13 位及以上按毫秒处理，10 位按秒处理；也接受带小数的秒级时间戳。
func parseFlexTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
		if n >= 1_000_000_000_000 {
			return time.UnixMilli(n), true
		}
		if n >= 1_000_000_000 {
			return time.Unix(n, 0), true
		}
	}
	if n, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) && n > 0 {
		if n >= 1_000_000_000_000 {
			return time.UnixMilli(int64(n)), true
		}
		if n >= 1_000_000_000 {
			return time.Unix(int64(n), 0), true
		}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// formatFlexTime 把时间戳或 ISO 字符串格式化为本地可读时间；无法解析时原样展示。
func formatFlexTime(raw string) string {
	if t, ok := parseFlexTime(raw); ok {
		return formatEpochMillis(t.UnixMilli())
	}
	return formatISODisplay(raw)
}

// flexNumber 允许 JSON 数字或数字字符串，便于兼容把金额/百分比写成字符串的接口。
type flexNumber float64

func (n *flexNumber) UnmarshalJSON(b []byte) error {
	raw := strings.TrimSpace(string(b))
	if raw == "" || raw == "null" {
		*n = 0
		return nil
	}
	if strings.HasPrefix(raw, `"`) {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		raw = strings.TrimSpace(s)
	}
	if raw == "" {
		*n = 0
		return nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf(T("无效数字: %s", "Invalid number: %s"), raw)
	}
	*n = flexNumber(v)
	return nil
}

// flexTimeValue 把字符串或数字时间戳统一保存为字符串，交给 parseFlexTime 解析。
type flexTimeValue string

func (t *flexTimeValue) UnmarshalJSON(b []byte) error {
	raw := strings.TrimSpace(string(b))
	if raw == "" || raw == "null" {
		*t = ""
		return nil
	}
	if strings.HasPrefix(raw, `"`) {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*t = flexTimeValue(strings.TrimSpace(s))
		return nil
	}
	*t = flexTimeValue(raw)
	return nil
}
