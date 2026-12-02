package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync/atomic"
)

//go:embed locales/*.json
var localeFiles embed.FS

// fallback 是缺失文案时的回落语言，也是未知语言的兜底。
const fallback = "en"

// dictionary 是一份语言词典：code 为语言码，texts 为 id → 文案。
type dictionary struct {
	code  string
	texts map[string]string
}

// dictionaries 在包级别加载完成：provider 的 init() 里就会调用 T，
// 不能等到 App 启动时才初始化。
var dictionaries = mustLoadDictionaries()

// current 指向当前语言词典；零值未设置时由 init 写入中文。
var current atomic.Pointer[dictionary]

func init() {
	current.Store(dictFor("zh"))
}

func mustLoadDictionaries() map[string]*dictionary {
	entries, err := localeFiles.ReadDir("locales")
	if err != nil {
		panic(fmt.Sprintf("i18n: read locales dir: %v", err))
	}
	out := make(map[string]*dictionary, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		raw, err := localeFiles.ReadFile(path.Join("locales", name))
		if err != nil {
			panic(fmt.Sprintf("i18n: read %s: %v", name, err))
		}
		texts := map[string]string{}
		if err := json.Unmarshal(raw, &texts); err != nil {
			panic(fmt.Sprintf("i18n: parse %s: %v", name, err))
		}
		code := strings.TrimSuffix(name, ".json")
		out[code] = &dictionary{code: code, texts: texts}
	}
	if _, ok := out[fallback]; !ok {
		panic("i18n: fallback dictionary (en) is missing")
	}
	return out
}

// Normalize 把 en-US、zh_CN 之类的写法归一化为语言码本身。
func Normalize(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	if i := strings.IndexAny(code, "-_"); i >= 0 {
		code = code[:i]
	}
	return code
}

func dictFor(code string) *dictionary {
	if d, ok := dictionaries[Normalize(code)]; ok {
		return d
	}
	return dictionaries[fallback]
}

// SetLocale 切换当前语言；未知语言回落英文。
func SetLocale(code string) {
	current.Store(dictFor(code))
}

// Locale 返回当前语言码（zh / en / ru …）。
func Locale() string {
	return current.Load().code
}

// Languages 返回已内置的语言码，按字母序。
func Languages() []string {
	out := make([]string, 0, len(dictionaries))
	for code := range dictionaries {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

// T 按当前语言返回文案；缺失时回落英文，再缺失返回 id 本身（便于发现漏词）。
func T(id string) string {
	return textOf(current.Load(), id)
}

func textOf(d *dictionary, id string) string {
	if text, ok := d.texts[id]; ok {
		return text
	}
	if text, ok := dictionaries[fallback].texts[id]; ok {
		return text
	}
	return id
}

// Tf 是 T 的格式化版本。
func Tf(id string, args ...any) string {
	return fmt.Sprintf(T(id), args...)
}

// Text 按指定语言取文案，供迷你面板这类自带语言参数的调用方使用。
func Text(locale, id string) string {
	return textOf(dictFor(locale), id)
}

// Code 返回 locale 对应的可用语言码，未知语言回落英文。
func Code(locale string) string {
	return dictFor(locale).code
}
