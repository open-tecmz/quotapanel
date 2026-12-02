package quota

import "quotapanel/backend/base/i18n"

// T / Tf 是 i18n 的薄别名：调用点保持 T("quota.window.weekly") 这种写法，
// 具体语言的文案放在 backend/base/i18n/locales/*.json。
var (
	T  = i18n.T
	Tf = i18n.Tf
)

// SetLocale 由 App 在启动与语言切换时调用，统一进程内的文案语言。
func SetLocale(locale string) {
	i18n.SetLocale(locale)
}

// Locale 返回当前语言码（zh / en / ru …）。
func Locale() string {
	return i18n.Locale()
}

// localizedError 是消息随当前语言变化的哨兵错误，避免在包初始化时把文案固化。
type localizedError struct {
	Key string
}

func (e localizedError) Error() string { return T(e.Key) }
