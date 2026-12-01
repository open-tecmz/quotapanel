package quota

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProfileCookiePersistence(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "p1")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if loadProfileCookies(profile) != nil {
		t.Fatal("无 Cookie 文件时应返回 nil")
	}
	if err := os.WriteFile(filepath.Join(profile, profileCookieFile), []byte(`[{"name":"serviceToken","value":"x"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := loadProfileCookies(profile); len(got) != 1 || got[0]["name"] != "serviceToken" {
		t.Fatalf("Cookie 读取不正确: %+v", got)
	}

	for _, name := range []string{"DevToolsActivePort", "SingletonLock", "SingletonCookie", "SingletonSocket"} {
		if err := os.WriteFile(filepath.Join(profile, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cleanProfileLocks(profile)
	for _, name := range []string{"DevToolsActivePort", "SingletonLock", "SingletonCookie", "SingletonSocket"} {
		if _, err := os.Stat(filepath.Join(profile, name)); !os.IsNotExist(err) {
			t.Fatalf("锁文件未清理: %s", name)
		}
	}
	if len(loadProfileCookies(profile)) != 1 {
		t.Fatal("清理锁文件不应删除 Cookie 文件")
	}
}

func TestBrowserSessionPersistsCookie(t *testing.T) {
	if _, err := browserExecutable(); err != nil {
		t.Skip(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "quota-test", Value: "signed-in", Path: "/", MaxAge: 3600})
			fmt.Fprint(w, "<html>logged in</html>")
		case "/home":
			fmt.Fprint(w, "<html>home</html>")
		case "/usage":
			if c, err := r.Cookie("quota-test"); err == nil && c.Value == "signed-in" {
				fmt.Fprint(w, `{"used":25}`)
			} else {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	root := t.TempDir()
	script := `(async()=>{const r=await fetch('/usage',{credentials:'include'});return JSON.stringify({status:r.status,body:await r.json()})})()`
	manager := NewBrowserSessionManager(root)
	first, err := manager.Run(17, server.URL+"/login", script)
	if err != nil {
		manager.Close()
		t.Fatalf("首次查询失败: %v", err)
	}
	if !strings.Contains(first, `"used":25`) {
		manager.Close()
		t.Fatalf("首次额度无效: %s", first)
	}
	manager.Close()
	manager = NewBrowserSessionManager(root)
	defer manager.Close()
	second, err := manager.Run(17, server.URL+"/home", script)
	if err != nil {
		t.Fatalf("重启后查询失败: %v", err)
	}
	if !strings.Contains(second, `"used":25`) {
		t.Fatalf("登录会话未保留: %s", second)
	}
}

// TestHasSessionRespectsCookieExpiry 验证只有存在未过期 Cookie 时才算已登录。
func TestHasSessionRespectsCookieExpiry(t *testing.T) {
	manager := NewBrowserSessionManager(t.TempDir())
	profile := manager.profile(21)
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	if manager.HasSession(21) {
		t.Fatal("没有 Cookie 时不应判定为已登录")
	}
	writeCookie := func(expires int64) {
		data, err := json.Marshal([]map[string]any{{"name": "sid", "value": "x", "expires": float64(expires)}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(profile, profileCookieFile), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeCookie(time.Now().Add(-time.Hour).Unix())
	if manager.HasSession(21) {
		t.Fatal("Cookie 已过期时不应判定为已登录")
	}
	writeCookie(time.Now().Add(time.Hour).Unix())
	if !manager.HasSession(21) {
		t.Fatal("Cookie 未过期时应判定为已登录")
	}
}

// TestInvalidateSkipsAutoQuery 验证站点判定登录失效后跳过自动查询，重新登录后恢复。
func TestInvalidateSkipsAutoQuery(t *testing.T) {
	manager := NewBrowserSessionManager(t.TempDir())
	profile := manager.profile(22)
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal([]map[string]any{{"name": "sid", "value": "x", "expires": float64(time.Now().Add(time.Hour).Unix())}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, profileCookieFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	manager.Invalidate(22)
	if manager.HasSession(22) {
		t.Fatal("登录被判失效后应跳过自动查询")
	}
	manager.Complete(22)
	if !manager.HasSession(22) {
		t.Fatal("重新登录后应恢复自动查询")
	}
}

// TestRunClosesHeadlessBrowser 验证查询结束后无头浏览器立即退出。
func TestRunClosesHeadlessBrowser(t *testing.T) {
	if _, err := browserExecutable(); err != nil {
		t.Skip(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><head><title>ok</title></head><body>ok</body></html>")
	}))
	defer server.Close()
	manager := NewBrowserSessionManager(t.TempDir())
	defer manager.Close()
	value, err := manager.Run(31, server.URL, `document.title`)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if value != "ok" {
		t.Fatalf("查询结果不正确: %s", value)
	}
	if _, err := manager.target(manager.profile(31)); err == nil {
		t.Fatal("查询结束后无头浏览器应已关闭")
	}
}

// TestSessionCookieExtendedLifetime 验证会话级 Cookie 落盘为长期有效，并在后续查询中继续续期。
func TestSessionCookieExtendedLifetime(t *testing.T) {
	if _, err := browserExecutable(); err != nil {
		t.Skip(err)
	}
	// 只有登录页会下发会话级 Cookie；之后的查询靠落盘 Cookie 回注维持登录态。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		title := "anon"
		if r.URL.Query().Get("login") == "1" {
			http.SetCookie(w, &http.Cookie{Name: "quota-session", Value: "signed-in", Path: "/"})
			title = "session"
		}
		if c, err := r.Cookie("quota-session"); err == nil && c.Value == "signed-in" {
			title = "session"
		}
		fmt.Fprintf(w, "<html><head><title>%s</title></head><body>%s</body></html>", title, title)
	}))
	defer server.Close()

	manager := NewBrowserSessionManager(t.TempDir())
	defer manager.Close()
	profile := manager.profile(32)
	assertExtended := func(stage string) {
		t.Helper()
		cookies := loadProfileCookies(profile)
		var found map[string]any
		for _, cookie := range cookies {
			if cookie["name"] == "quota-session" {
				found = cookie
			}
		}
		if found == nil {
			t.Fatalf("%s：会话 Cookie 未落盘: %+v", stage, cookies)
		}
		expires, _ := found["expires"].(float64)
		if expires < float64(time.Now().Add(300*24*time.Hour).Unix()) {
			t.Fatalf("%s：会话 Cookie 应长期有效，实际 expires=%v", stage, expires)
		}
		if _, ok := loadExtendedCookies(profile)[cookieIdentity(found)]; !ok {
			t.Fatalf("%s：应记录被续期的 Cookie 条目", stage)
		}
	}

	first, err := manager.Run(32, server.URL+"/?login=1", `document.title`)
	if err != nil {
		t.Fatalf("首次查询失败: %v", err)
	}
	if first != "session" {
		t.Fatalf("登录页应建立会话，实际标题: %s", first)
	}
	assertExtended("首次查询")
	// 第二次查询会重新拉起无头浏览器，登录态应通过落盘 Cookie 继续有效。
	second, err := manager.Run(32, server.URL+"/?login=0", `document.title`)
	if err != nil {
		t.Fatalf("二次查询失败: %v", err)
	}
	if second != "session" {
		t.Fatalf("重新拉起浏览器后登录态丢失，实际标题: %s", second)
	}
	assertExtended("二次查询")

	// 模拟应用重启：新管理器只依赖落盘 Cookie，登录态仍应保留。
	restarted := NewBrowserSessionManager(manager.root)
	defer restarted.Close()
	third, err := restarted.Run(32, server.URL+"/?login=0", `document.title`)
	if err != nil {
		t.Fatalf("重启后查询失败: %v", err)
	}
	if third != "session" {
		t.Fatalf("应用重启后登录态丢失，实际标题: %s", third)
	}
	assertExtended("重启后查询")
}
