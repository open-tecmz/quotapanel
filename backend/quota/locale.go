package quota

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// isEnglish 表示当前界面语言是否为英文；零值 false 即默认中文。
// 使用 atomic.Bool 的零值而不是 atomic.Value + init 写入：
// provider 的 init() 会在 Register 中调用 Info()，若此时语言状态尚未初始化会 panic。
var isEnglish atomic.Bool

// SetLocale 由 App 在启动与语言切换时调用，统一进程内的文案语言。
func SetLocale(locale string) {
	isEnglish.Store(strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en"))
}

// Locale 返回当前语言（"zh" / "en"）。
func Locale() string {
	if isEnglish.Load() {
		return "en"
	}
	return "zh"
}

// T 按当前语言返回中文或英文文案。
func T(zh, en string) string {
	if isEnglish.Load() {
		return en
	}
	return zh
}

// Tf 是 T 的格式化版本：先按语言选择格式串，再交给 fmt.Sprintf。
func Tf(formatZh, formatEn string, args ...any) string {
	if isEnglish.Load() {
		return fmt.Sprintf(formatEn, args...)
	}
	return fmt.Sprintf(formatZh, args...)
}

// localizedError 是消息随当前语言变化的哨兵错误，避免在包初始化时把中文文案固化。
type localizedError struct {
	Zh string
	En string
}

func (e localizedError) Error() string { return T(e.Zh, e.En) }
