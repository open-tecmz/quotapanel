package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var verbPattern = regexp.MustCompile(`%[-+#0-9.]*[a-zA-Z%]`)

// TestDictionariesShareKeys 保证每种语言的词条完全相同，缺一条就报出来。
func TestDictionariesShareKeys(t *testing.T) {
	base := dictionaries["en"]
	if base == nil {
		t.Fatal("缺少英文词典")
	}
	for code, dict := range dictionaries {
		for id := range base.texts {
			if _, ok := dict.texts[id]; !ok {
				t.Errorf("%s 缺少词条 %s", code, id)
			}
		}
		for id := range dict.texts {
			if _, ok := base.texts[id]; !ok {
				t.Errorf("%s 多出词条 %s（其他语言没有）", code, id)
			}
		}
	}
}

// TestDictionariesHaveNoEmptyText 防止空译文混进来。
func TestDictionariesHaveNoEmptyText(t *testing.T) {
	for code, dict := range dictionaries {
		for id, text := range dict.texts {
			if strings.TrimSpace(text) == "" {
				t.Errorf("%s 的 %s 是空文案", code, id)
			}
		}
	}
}

// TestFormatVerbsMatch 保证各语言的占位符数量与中文一致，避免运行时多一个或少一个参数。
func TestFormatVerbsMatch(t *testing.T) {
	base := dictionaries["zh"]
	for code, dict := range dictionaries {
		if code == "zh" {
			continue
		}
		for id, zhText := range base.texts {
			text, ok := dict.texts[id]
			if !ok {
				continue
			}
			zhVerbs := verbsOf(zhText)
			otherVerbs := verbsOf(text)
			if strings.Join(zhVerbs, ",") != strings.Join(otherVerbs, ",") {
				t.Errorf("%s 的 %s 占位符不一致：zh=%v %s=%v", code, id, zhVerbs, code, otherVerbs)
			}
		}
	}
}

// TestEveryKeyIsUsedAndDefined 双向校验：源码里引用的 id 必须存在，词典里的 id 必须被引用。
func TestEveryKeyIsUsedAndDefined(t *testing.T) {
	used, _ := scanUsage(t)
	for id := range used {
		if _, ok := dictionaries["en"].texts[id]; !ok {
			t.Errorf("源码引用了未定义的文案 id: %s", id)
		}
	}
	for id := range dictionaries["en"].texts {
		if _, ok := used[id]; !ok {
			t.Errorf("词典里的 %s 在源码中没有被引用", id)
		}
	}
}

// TestTfArgCount 校验每个 Tf 调用传入的参数个数与其 zh 文案占位符一致。
func TestTfArgCount(t *testing.T) {
	_, tfCalls := scanUsage(t)
	for _, call := range tfCalls {
		zhText, ok := dictionaries["zh"].texts[call.id]
		if !ok {
			continue
		}
		want := 0
		for _, verb := range verbsOf(zhText) {
			if verb != "%%" {
				want++
			}
		}
		if want != call.args {
			t.Errorf("%s: Tf 传了 %d 个参数，占位符有 %d 个", call.id, call.args, want)
		}
	}
}

// TestTextFallback 校验缺失词条的回落顺序：当前语言 → 英文 → id 本身。
func TestTextFallback(t *testing.T) {
	if got := Text("ru", "quota.window.weekly"); got != "Неделя" {
		t.Fatalf("ru 文案错误: %q", got)
	}
	if got := Text("ru", "no.such.key"); got != "no.such.key" {
		t.Fatalf("缺失词条应回落 id 本身，实际 %q", got)
	}
	if got := Text("xx", "quota.window.weekly"); got != "Weekly" {
		t.Fatalf("未知语言应回落英文，实际 %q", got)
	}
	if got := Code("ru-RU"); got != "ru" {
		t.Fatalf("语言码归一化错误: %q", got)
	}
	if got := Normalize("zh_CN"); got != "zh" {
		t.Fatalf("语言码归一化错误: %q", got)
	}
}

// TestSetLocaleSwitches 校验切换语言后 T/Tf 立即跟随。
func TestSetLocaleSwitches(t *testing.T) {
	t.Cleanup(func() { SetLocale("zh") })
	for _, tc := range []struct{ locale, want string }{
		{"zh", "每周"},
		{"en-US", "Weekly"},
		{"ru", "Неделя"},
		{"fr", "Weekly"},
	} {
		SetLocale(tc.locale)
		if got := T("quota.window.weekly"); got != tc.want {
			t.Errorf("%s: T() = %q, want %q", tc.locale, got, tc.want)
		}
	}
}

type tfCall struct {
	id   string
	args int
}

// scanUsage 用 AST 从仓库源码里扫出真正被当作文案 id 使用的字符串：
// T/Tf/Text 的参数、迷你面板的 text() 闭包参数，以及 localizedError{Key: ...}。
func scanUsage(t *testing.T) (map[string]struct{}, []tfCall) {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	used := map[string]struct{}{}
	var tfCalls []tfCall
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "_temp", "_aienv", "build", "dist", "wailsjs":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CallExpr:
				name := callName(n.Fun)
				if name == "Text" && len(n.Args) == 2 {
					if id := stringOf(n.Args[1]); id != "" {
						used[id] = struct{}{}
					}
					return true
				}
				if (name == "T" || name == "Tf" || name == "Msg" || name == "text") && len(n.Args) > 0 {
					if id := stringOf(n.Args[0]); id != "" {
						used[id] = struct{}{}
						if name == "Tf" || name == "Msg" {
							tfCalls = append(tfCalls, tfCall{id: id, args: len(n.Args) - 1})
						}
					}
				}
			case *ast.CompositeLit:
				if ident, ok := n.Type.(*ast.Ident); ok && ident.Name == "localizedError" {
					for _, element := range n.Elts {
						kv, ok := element.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Key" {
							if id := stringOf(kv.Value); id != "" {
								used[id] = struct{}{}
							}
						}
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("扫描源码失败: %v", err)
	}
	return used, tfCalls
}

func callName(fun ast.Expr) string {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

func stringOf(expr ast.Expr) string {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return value
}

func verbsOf(text string) []string {
	matches := verbPattern.FindAllString(text, -1)
	sort.Strings(matches)
	return matches
}
