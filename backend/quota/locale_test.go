package quota

import "testing"

func TestLocaleDefaultAndSwitch(t *testing.T) {
	SetLocale("zh")
	t.Cleanup(func() { SetLocale("zh") })

	if got := Locale(); got != "zh" {
		t.Fatalf("默认语言应为 zh，实际 %q", got)
	}
	if got := T("quota.window.weekly"); got != "每周" {
		t.Fatalf("zh 文案错误: %q", got)
	}
	if got := Tf("quota.summary.monthly-quota-low", 42.0); got != "月度额度已用 42%，余量偏低" {
		t.Fatalf("zh 格式化文案错误: %q", got)
	}

	SetLocale("en-US")
	if got := Locale(); got != "en" {
		t.Fatalf("en-US 应归一化为 en，实际 %q", got)
	}
	if got := T("quota.window.weekly"); got != "Weekly" {
		t.Fatalf("en 文案错误: %q", got)
	}
	if got := Tf("quota.summary.monthly-quota-low", 42.0); got != "Monthly quota 42% used; running low" {
		t.Fatalf("en 格式化文案错误: %q", got)
	}

	SetLocale("ru")
	if got := Locale(); got != "ru" {
		t.Fatalf("ru 语言码错误: %q", got)
	}
	if got := T("quota.window.weekly"); got != "Неделя" {
		t.Fatalf("ru 文案错误: %q", got)
	}
	if got := Tf("quota.summary.monthly-quota-low", 42.0); got != "Месячная квота использована на 42%; остаток низкий" {
		t.Fatalf("ru 格式化文案错误: %q", got)
	}
}

func TestProviderInfoFollowsLocale(t *testing.T) {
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

	SetLocale("ru")
	ru := mimoProvider{}.Info()
	if ru.Description == zh.Description || ru.Description == en.Description {
		t.Fatalf("俄语 Info 未命中俄语文案: %q", ru.Description)
	}
}

func TestProviderLabelsAndErrorsFollowLocale(t *testing.T) {
	t.Cleanup(func() { SetLocale("zh") })

	SetLocale("zh")
	if _, label, _ := clinePassWindow("five_hour"); label.String() != "5 小时" {
		t.Fatalf("中文窗口标签错误: %q", label)
	}
	if got := ErrLoginExpired.Error(); got != "登录已过期，请重新登录" {
		t.Fatalf("中文错误文案错误: %q", got)
	}

	SetLocale("en")
	if _, label, _ := clinePassWindow("five_hour"); label.String() != "5h" {
		t.Fatalf("英文窗口标签错误: %q", label)
	}
	if got := ErrLoginExpired.Error(); got != "Sign-in expired; please sign in again" {
		t.Fatalf("英文错误文案错误: %q", got)
	}

	SetLocale("ru")
	if _, label, _ := clinePassWindow("five_hour"); label.String() != "5 ч" {
		t.Fatalf("俄语窗口标签错误: %q", label)
	}
	if got := ErrLoginExpired.Error(); got != "Сессия истекла; войдите снова" {
		t.Fatalf("俄语错误文案错误: %q", got)
	}
}
