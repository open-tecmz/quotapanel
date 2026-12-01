package quota

import (
	"math"
	"testing"
	"time"
)

func TestPercentFromUsedAndClamp(t *testing.T) {
	cases := []struct {
		used, limit, want float64
	}{
		{25, 100, 25},
		{150, 100, 100},
		{-5, 100, 0},
		{1, 0, 0},
		{1, -1, 0},
	}
	for _, c := range cases {
		if got := percentFromUsed(c.used, c.limit); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("percentFromUsed(%v, %v) = %v, 期望 %v", c.used, c.limit, got, c.want)
		}
	}
	if got := clampPercent(120); got != 100 {
		t.Fatalf("clampPercent(120) = %v", got)
	}
	if got := clampPercent(-1); got != 0 {
		t.Fatalf("clampPercent(-1) = %v", got)
	}
}

func TestParseFlexTime(t *testing.T) {
	ms, ok := parseFlexTime("1780329600000")
	if !ok || ms.UnixMilli() != 1780329600000 {
		t.Fatalf("毫秒时间戳解析失败: %v %v", ms, ok)
	}
	sec, ok := parseFlexTime("1780329600")
	if !ok || sec.Unix() != 1780329600 {
		t.Fatalf("秒时间戳解析失败: %v %v", sec, ok)
	}
	iso, ok := parseFlexTime("2026-07-16T15:00:00Z")
	if !ok || iso.UTC().Format(time.RFC3339) != "2026-07-16T15:00:00Z" {
		t.Fatalf("ISO 时间解析失败: %v %v", iso, ok)
	}
	if _, ok := parseFlexTime("不是时间"); ok {
		t.Fatal("非法时间不应解析成功")
	}
	if _, ok := parseFlexTime(""); ok {
		t.Fatal("空字符串不应解析成功")
	}
}

func TestFormatFlexTime(t *testing.T) {
	isoTime, err := time.Parse(time.RFC3339, "2026-07-16T15:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if got := formatFlexTime("1780329600000"); got != formatEpochMillis(1780329600000) {
		t.Fatalf("毫秒格式化结果不一致: %s", got)
	}
	if got := formatFlexTime("2026-07-16T15:00:00Z"); got != formatEpochMillis(isoTime.UnixMilli()) {
		t.Fatalf("ISO 格式化结果不一致: %s", got)
	}
}
