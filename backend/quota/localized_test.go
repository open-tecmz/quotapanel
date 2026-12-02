package quota

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestLocalizedRendersPerLocale 验证同一份快照换语言后重新序列化即得到新文案，
// 这正是「切语言立刻换卡片文案、不重新查询」的依据。
func TestLocalizedRendersPerLocale(t *testing.T) {
	t.Cleanup(func() { SetLocale("zh") })

	window := Window{
		Key:     "weekly",
		Label:   Msg("quota.window.weekly"),
		Percent: 20,
		Status:  "ok",
		Detail:  Lit("1 / 2"),
	}

	SetLocale("zh")
	raw, err := json.Marshal(window)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if want := `"label":"每周"`; !contains(raw, want) {
		t.Fatalf("中文标签错误: %s", raw)
	}

	SetLocale("en")
	raw, _ = json.Marshal(window)
	if want := `"label":"Weekly"`; !contains(raw, want) {
		t.Fatalf("英文标签错误: %s", raw)
	}

	SetLocale("ru")
	raw, _ = json.Marshal(window)
	if want := `"label":"Неделя"`; !contains(raw, want) {
		t.Fatalf("俄语标签错误: %s", raw)
	}
	if want := `"detail":"1 / 2"`; !contains(raw, want) {
		t.Fatalf("字面量明细不应被翻译: %s", raw)
	}
}

func TestLocalizedWithAppendsSuffix(t *testing.T) {
	t.Cleanup(func() { SetLocale("zh") })

	label := Msg("quota.window.rolling").With(Msg("quota.field.unlimited-paren"))
	SetLocale("zh")
	if got := label.String(); got != "滚动窗口（不限量）" {
		t.Fatalf("中文拼接错误: %q", got)
	}
	SetLocale("ru")
	if got := label.String(); got != "Скользящее окно (без ограничений)" {
		t.Fatalf("俄语拼接错误: %q", got)
	}
}

func TestLocalizedEmptyAndUnmarshal(t *testing.T) {
	if !(Localized{}).Empty() {
		t.Fatal("零值应为空")
	}
	if Lit("").Empty() != true {
		t.Fatal("空字面量应为空")
	}
	if Msg("quota.window.weekly").Empty() {
		t.Fatal("有词条的文案不应判为空")
	}

	var plan Localized
	if err := json.Unmarshal([]byte(`"Pro"`), &plan); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if plan.String() != "Pro" {
		t.Fatalf("反序列化后应作为字面量: %q", plan.String())
	}
}

// TestLocalizedMissingKeyFallsBackToID 保证漏词时不会渲染出空字符串。
func TestLocalizedMissingKeyFallsBackToID(t *testing.T) {
	if got := Msg("quota.nope.missing").String(); got != "quota.nope.missing" {
		t.Fatalf("缺失词条应回落 id，实际 %q", got)
	}
}

// TestSnapshotJSONKeepsStringFields 保证前端拿到的仍是普通字符串字段，
// 不会因为内部改成词条而变成对象。
func TestSnapshotJSONKeepsStringFields(t *testing.T) {
	t.Cleanup(func() { SetLocale("zh") })
	SetLocale("zh")

	snap := &Snapshot{
		AccountID: 1,
		Provider:  "opencode",
		Plan:      Msg("quota.plan.api-balance"),
		Status:    "ok",
		Windows:   []Window{{Key: "weekly", Label: Msg("quota.window.weekly"), Percent: 20, Detail: Msg("quota.field.hours", 3)}},
		Stats:     []Stat{{Label: Msg("quota.field.total-usage"), Value: Lit("3/5")}},
		Summary:   Msg("quota.summary.billing-period", "01", "02"),
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	for _, want := range []string{
		`"plan":"API 余额"`,
		`"label":"每周"`,
		`"detail":"3 小时"`,
		`"value":"3/5"`,
		`"summary":"计费周期 01 ~ 02"`,
	} {
		if !contains(raw, want) {
			t.Errorf("缺少 %s，实际: %s", want, raw)
		}
	}
	if contains(raw, `"label":{`) || contains(raw, `"plan":{`) {
		t.Errorf("字段不应序列化成对象: %s", raw)
	}
}

func contains(raw []byte, want string) bool {
	return strings.Contains(string(raw), want)
}
