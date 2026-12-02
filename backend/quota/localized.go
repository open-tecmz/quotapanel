package quota

import (
	"encoding/json"
	"fmt"
)

// Localized 是可随语言重新渲染的界面文案。
// Key 非空时按当前语言渲染（Args 交给 fmt.Sprintf），否则直接使用 Literal，
// 例如供应商返回的套餐名、含数字的明细。JSON 序列化输出渲染后的字符串，
// 所以前端拿到的仍是普通文本；切换语言时后端只要重新推送缓存快照即可。
type Localized struct {
	Key     string
	Args    []any
	Literal string
	Suffix  *Localized
}

// Msg 构造一条按当前语言渲染的文案。
func Msg(key string, args ...any) Localized {
	return Localized{Key: key, Args: args}
}

// Lit 构造一条不随语言变化的文案。
func Lit(text string) Localized {
	return Localized{Literal: text}
}

// With 在文案后面追加一段可翻译的补充（例如「（不限量）」）。
func (l Localized) With(suffix Localized) Localized {
	l.Suffix = &suffix
	return l
}

// String 渲染为当前语言下的文本。
func (l Localized) String() string {
	text := l.Literal
	if l.Key != "" {
		text = Tf(l.Key, l.Args...)
	}
	if l.Suffix != nil {
		text += l.Suffix.String()
	}
	return text
}

// Empty 表示没有任何内容（既没有词条，字面量也为空）。
func (l Localized) Empty() bool {
	return l.Key == "" && l.Literal == "" && l.Suffix == nil
}

// MarshalJSON 输出渲染后的文本，保持前端看到的数据结构不变。
func (l Localized) MarshalJSON() ([]byte, error) {
	return json.Marshal(l.String())
}

// UnmarshalJSON 把外部文本读成字面量（用于缓存与测试回填）。
func (l *Localized) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	l.Key = ""
	l.Args = nil
	l.Literal = text
	return nil
}

// GoString 让 %#v 调试输出仍然可读。
func (l Localized) GoString() string {
	return fmt.Sprintf("Localized(%q)", l.String())
}
