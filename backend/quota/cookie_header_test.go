package quota

import "testing"

func TestNormalizeCookieHeader(t *testing.T) {
	cases := []struct {
		name, input, want string
	}{
		{"带前缀单行", "Cookie: a=1; b=2", "a=1; b=2"},
		{"多行与空项", "Cookie: a=1\r\n b=2\n\n c=3 ; ;", "a=1; b=2; c=3"},
		{"无前缀", "  cna=abc; login_aliyunid_csrf=xyz  ", "cna=abc; login_aliyunid_csrf=xyz"},
		{"保留值中的等号", "a=b=c; d=1", "a=b=c; d=1"},
		{"空字符串", "   ", ""},
		{"只有前缀", "Cookie:", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := normalizeCookieHeader(c.input); got != c.want {
				t.Fatalf("normalizeCookieHeader(%q) = %q, 期望 %q", c.input, got, c.want)
			}
		})
	}
}
