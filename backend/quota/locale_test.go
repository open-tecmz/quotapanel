package quota

import "testing"

func TestLocaleDefaultAndSwitch(t *testing.T) {
	SetLocale("zh")
	t.Cleanup(func() { SetLocale("zh") })

	if got := Locale(); got != "zh" {
		t.Fatalf("默认语言应为 zh，实际 %q", got)
	}
	if got := T("中文", "English"); got != "中文" {
		t.Fatalf("zh 文案错误: %q", got)
	}
	if got := Tf("已用 %d%%", "Used %d%%", 42); got != "已用 42%" {
		t.Fatalf("zh 格式化文案错误: %q", got)
	}

	SetLocale("en-US")
	if got := Locale(); got != "en" {
		t.Fatalf("en-US 应归一化为 en，实际 %q", got)
	}
	if got := T("中文", "English"); got != "English" {
		t.Fatalf("en 文案错误: %q", got)
	}
	if got := Tf("已用 %d%%", "Used %d%%", 42); got != "Used 42%" {
		t.Fatalf("en 格式化文案错误: %q", got)
	}
}

func TestProviderInfoBilingual(t *testing.T) {
	t.Cleanup(func() { SetLocale("zh") })

	SetLocale("zh")
	zh := mimoProvider{}.Info()
	if zh.Description == "" || zh.Description == "Sign in to the Xiaomi MiMo platform in the separate login window, then read Token Plan usage and account balance" {
		t.Fatalf("中文 Info 未命中中文文案: %q", zh.Description)
	}

	SetLocale("en")
	en := mimoProvider{}.Info()
	if en.Description != "Sign in to the Xiaomi MiMo platform in the separate login window, then read Token Plan usage and account balance" {
		t.Fatalf("英文 Info 未命中英文文案: %q", en.Description)
	}
}

func TestProviderLabelsAndErrorsBilingual(t *testing.T) {
	t.Cleanup(func() { SetLocale("zh") })

	SetLocale("zh")
	if _, label, _ := clinePassWindow("five_hour"); label != "5 小时" {
		t.Fatalf("中文窗口标签错误: %q", label)
	}
	if got := ErrLoginExpired.Error(); got != "登录已过期，请重新登录" {
		t.Fatalf("中文错误文案错误: %q", got)
	}

	SetLocale("en")
	if _, label, _ := clinePassWindow("five_hour"); label != "5h" {
		t.Fatalf("英文窗口标签错误: %q", label)
	}
	if got := ErrLoginExpired.Error(); got != "Sign-in expired; please sign in again" {
		t.Fatalf("英文错误文案错误: %q", got)
	}
}
