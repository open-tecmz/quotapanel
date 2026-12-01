package quota

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"quotapanel/backend/base/logging"

	"github.com/gorilla/websocket"
)

// BrowserSessionManager 用独立 Chrome 应用窗口承载网页登录。
// 每个账号使用独立的浏览器资料目录；会话级 Cookie 会落盘并在下次查询前回注，
// 应用不导出访问令牌，只在同一浏览器资料内恢复登录态。
type BrowserSessionManager struct {
	root     string
	mu       sync.Mutex
	accounts map[uint]*browserAccount
}

type browserAccount struct {
	mu           sync.Mutex
	loginPending bool
	cmd          *exec.Cmd
	headless     bool
	done         chan struct{}
	// authFailedAt 记录最近一次站点判定登录失效的时间；置位后自动查询跳过该账号，
	// 直到重新登录或手动查询成功，避免每个轮询周期都重新拉起浏览器。
	authFailedAt time.Time
}

func (a *browserAccount) track(cmd *exec.Cmd, headless bool) {
	a.cmd, a.headless = cmd, headless
	done := make(chan struct{})
	a.done = done
	go func() {
		_ = cmd.Wait()
		close(done)
		a.mu.Lock()
		if a.cmd == cmd {
			a.cmd = nil
		}
		a.mu.Unlock()
	}()
}

func NewBrowserSessionManager(root string) *BrowserSessionManager {
	return &BrowserSessionManager{root: root, accounts: make(map[uint]*browserAccount)}
}

// 登录 Cookie 的落盘文件（放在账号的 profile 目录内，随账号删除一起清理）。
const profileCookieFile = ".quotapanel-cookies.json"

// profileCookieExtendFile 记录由会话级 Cookie 续成持久 Cookie 的条目，
// 用于每次查询成功后继续续期（Chrome 单个 Cookie 的有效期上限约 400 天）。
const profileCookieExtendFile = ".quotapanel-cookies-extended.json"

// cookieLifetime 是会话级 Cookie 落盘后的有效期。只要用户没有主动退出登录，
// 每次查询成功都会重新续到这个期限，登录态不会因为应用重启或浏览器关闭而丢失。
const cookieLifetime = 400 * 24 * time.Hour

// killProfileBrowsers 结束仍占用该 profile 的浏览器进程。
// 部分站点登录窗口关闭后进程可能残留，导致后续无头会话因 profile 被锁而启动失败。
func killProfileBrowsers(profile string) {
	if runtime.GOOS == "windows" {
		_ = exec.Command("taskkill", "/F", "/FI", profileTaskkillFilter(profile)).Run()
		return
	}
	_ = exec.Command("pkill", "-f", profileProcessPattern(profile)).Run()
	time.Sleep(300 * time.Millisecond)
}

// profileProcessPattern 生成只命中该 profile 的命令行匹配式：--user-data-dir 的值必须完整相等
// （后面紧跟空白或命令行结束），否则账号 1 会连带命中账号 10、100 的浏览器。
// 以括号开头，避免模式被 pkill 当成命令行选项解析。
func profileProcessPattern(profile string) string {
	return `(^|[[:space:]])--user-data-dir=` + regexp.QuoteMeta(profile) + `([[:space:]]|$)`
}

// profileTaskkillFilter 生成 taskkill 的过滤条件：值加引号以保留路径中的空格，
// 并在末尾带一个空格限定边界，避免前缀误杀。
func profileTaskkillFilter(profile string) string {
	return `COMMANDLINE eq "*--user-data-dir=` + profile + ` *"`
}

// cleanProfileLocks 清理浏览器异常退出后残留的锁文件与调试端口文件。
func cleanProfileLocks(profile string) {
	for _, name := range []string{"DevToolsActivePort", "SingletonLock", "SingletonCookie", "SingletonSocket"} {
		_ = os.Remove(filepath.Join(profile, name))
	}
}

func loadProfileCookies(profile string) []map[string]any {
	data, err := os.ReadFile(filepath.Join(profile, profileCookieFile))
	if err != nil {
		return nil
	}
	var cookies []map[string]any
	if json.Unmarshal(data, &cookies) != nil || len(cookies) == 0 {
		return nil
	}
	return cookies
}

// cookieIdentity 用名称、域与路径唯一标识一个 Cookie。
func cookieIdentity(cookie map[string]any) string {
	name, _ := cookie["name"].(string)
	domain, _ := cookie["domain"].(string)
	path, _ := cookie["path"].(string)
	return name + "\x00" + domain + "\x00" + path
}

// loadExtendedCookies 读取由应用从会话级续成持久 Cookie 的条目集合。
func loadExtendedCookies(profile string) map[string]struct{} {
	data, err := os.ReadFile(filepath.Join(profile, profileCookieExtendFile))
	if err != nil {
		return nil
	}
	var keys []string
	if json.Unmarshal(data, &keys) != nil || len(keys) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		set[key] = struct{}{}
	}
	return set
}

// saveProfileCookies 保存当前会话 Cookie。
// 小米等站点的登录 Cookie 是会话级的，浏览器进程退出即失效；这里把会话级 Cookie
// 续成长期有效再落盘并记录条目，后续每次查询成功后继续续期，只要没有退出登录就保持登录态。
func saveProfileCookies(profile string, conn *websocket.Conn) {
	raw, err := cdpCall(conn, 950, "Network.getAllCookies", map[string]any{})
	if err != nil {
		return
	}
	var res struct {
		Cookies []map[string]any `json:"cookies"`
	}
	if json.Unmarshal(raw["result"], &res) != nil || len(res.Cookies) == 0 {
		return
	}
	extended := loadExtendedCookies(profile)
	expiry := float64(time.Now().Add(cookieLifetime).Unix())
	keys := make([]string, 0, len(res.Cookies))
	for _, cookie := range res.Cookies {
		expires, ok := cookie["expires"].(float64)
		session := !ok || expires <= 0
		key := cookieIdentity(cookie)
		if _, ours := extended[key]; !session && !ours {
			continue
		}
		cookie["expires"] = expiry
		delete(cookie, "session")
		keys = append(keys, key)
	}
	if data, err := json.Marshal(res.Cookies); err == nil {
		_ = os.WriteFile(filepath.Join(profile, profileCookieFile), data, 0o600)
	}
	if data, err := json.Marshal(keys); err == nil {
		_ = os.WriteFile(filepath.Join(profile, profileCookieExtendFile), data, 0o600)
	}
}

func (m *BrowserSessionManager) account(id uint) *browserAccount {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.accounts[id] == nil {
		m.accounts[id] = &browserAccount{}
	}
	return m.accounts[id]
}

func (m *BrowserSessionManager) profile(id uint) string {
	return filepath.Join(m.root, strconv.FormatUint(uint64(id), 10))
}

// HasSession 报告该账号是否已有可复用的登录会话（存在未过期的 Cookie 且未被站点判定失效）。
// 未登录或登录已失效的浏览器类账号无需（也无法）查询额度，自动全量查询会据此跳过。
func (m *BrowserSessionManager) HasSession(id uint) bool {
	acc := m.account(id)
	acc.mu.Lock()
	authFailed := !acc.authFailedAt.IsZero()
	acc.mu.Unlock()
	if authFailed {
		return false
	}
	now := time.Now().Unix()
	for _, cookie := range loadProfileCookies(m.profile(id)) {
		expires, ok := cookie["expires"].(float64)
		if !ok || expires <= 0 || int64(expires) > now {
			return true
		}
	}
	return false
}

// Invalidate 标记该账号的登录已被站点判定失效：自动查询会跳过它，
// 避免每个轮询周期都重新拉起浏览器去撞已失效的会话，直到重新登录或手动查询成功。
func (m *BrowserSessionManager) Invalidate(id uint) {
	acc := m.account(id)
	acc.mu.Lock()
	acc.authFailedAt = time.Now()
	acc.mu.Unlock()
}

func browserExecutable() (string, error) {
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}
	case "windows":
		candidates = []string{filepath.Join(os.Getenv("PROGRAMFILES"), "Google", "Chrome", "Application", "chrome.exe"), filepath.Join(os.Getenv("PROGRAMFILES(X86)"), "Microsoft", "Edge", "Application", "msedge.exe")}
	default:
		candidates = []string{"google-chrome", "chromium", "microsoft-edge"}
	}
	for _, candidate := range candidates {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("%s", T("未找到 Chrome 或 Edge，请安装浏览器后重试", "Chrome or Edge was not found; install a browser and try again"))
}

func (m *BrowserSessionManager) Open(id uint, pageURL string) error {
	acc := m.account(id)
	acc.mu.Lock()
	defer acc.mu.Unlock()
	// 重新打开登录窗口即视为重新登录，清除此前的失效标记。
	acc.authFailedAt = time.Time{}
	path, err := browserExecutable()
	if err != nil {
		return err
	}
	profile := m.profile(id)
	if err := os.MkdirAll(profile, 0700); err != nil {
		return err
	}
	if acc.cmd != nil {
		m.stopBrowser(acc, profile)
		_ = os.Remove(filepath.Join(profile, "DevToolsActivePort"))
	}
	// 清理可能残留的浏览器进程与锁文件，确保登录窗口能正常打开
	killProfileBrowsers(profile)
	cleanProfileLocks(profile)
	cmd := exec.Command(path, "--app="+pageURL, "--user-data-dir="+profile, "--remote-debugging-address=127.0.0.1", "--remote-debugging-port=0", "--no-first-run", "--no-default-browser-check")
	if err := cmd.Start(); err != nil {
		return fmt.Errorf(T("打开登录窗口失败: %w", "Failed to open the login window: %w"), err)
	}
	acc.track(cmd, false)
	acc.loginPending = true
	go m.watchLogin(id, pageURL)
	return nil
}

func (m *BrowserSessionManager) Complete(id uint) {
	acc := m.account(id)
	acc.mu.Lock()
	// 登录完成时立刻保存 Cookie：部分站点的登录 Cookie 是会话级的，窗口关闭后会丢失
	profile := m.profile(id)
	if target, err := m.target(profile); err == nil {
		if conn, _, derr := websocket.DefaultDialer.Dial(target.WebSocketURL, nil); derr == nil {
			_ = conn.SetReadDeadline(time.Now().Add(6 * time.Second))
			saveProfileCookies(profile, conn)
			_ = conn.Close()
		}
	}
	acc.loginPending = false
	acc.authFailedAt = time.Time{}
	acc.mu.Unlock()
}

// watchLogin 在登录窗口打开后自动检测登录完成：一旦页面进入目标地址，
// 立即保存会话 Cookie 并结束"待登录"状态，避免用户必须手动点「验证登录」。
func (m *BrowserSessionManager) watchLogin(id uint, pageURL string) {
	profile := m.profile(id)
	for i := 0; i < 150; i++ { // 最多观察约 5 分钟
		time.Sleep(2 * time.Second)
		acc := m.account(id)
		acc.mu.Lock()
		pending := acc.loginPending
		acc.mu.Unlock()
		if !pending {
			return
		}
		target, err := m.target(profile)
		if err != nil {
			continue
		}
		conn, _, err := websocket.DefaultDialer.Dial(target.WebSocketURL, nil)
		if err != nil {
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		raw, err := cdpCall(conn, 1, "Runtime.evaluate", map[string]any{"expression": "location.href", "returnByValue": true})
		if err == nil {
			var res struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			}
			_ = json.Unmarshal(raw["result"], &res)
			if strings.HasPrefix(res.Result.Value, pageURL) {
				_ = conn.SetReadDeadline(time.Now().Add(6 * time.Second))
				saveProfileCookies(profile, conn)
				acc.mu.Lock()
				acc.loginPending = false
				acc.mu.Unlock()
				logging.Info("quota browser: account=%d 已检测到登录并保存会话", id)
				_ = conn.Close()
				return
			}
		}
		_ = conn.Close()
	}
}

func (m *BrowserSessionManager) Remove(id uint) error {
	acc := m.account(id)
	acc.mu.Lock()
	defer acc.mu.Unlock()
	m.stopBrowser(acc, m.profile(id))
	return os.RemoveAll(m.profile(id))
}

func (m *BrowserSessionManager) Close() {
	m.mu.Lock()
	accounts := make(map[uint]*browserAccount, len(m.accounts))
	for id, acc := range m.accounts {
		accounts[id] = acc
	}
	m.mu.Unlock()
	for id, acc := range accounts {
		acc.mu.Lock()
		m.stopBrowser(acc, m.profile(id))
		acc.mu.Unlock()
	}
}

// stopHeadless 关闭本次查询使用的无头浏览器，保留用户手动打开的登录窗口。
func (m *BrowserSessionManager) stopHeadless(acc *browserAccount, profile string) {
	if !acc.headless {
		return
	}
	acc.headless = false
	m.stopBrowser(acc, profile)
}

func (m *BrowserSessionManager) stopBrowser(acc *browserAccount, profile string) {
	if acc.cmd == nil {
		return
	}
	done := acc.done
	if port, err := m.port(profile); err == nil {
		client := &http.Client{Timeout: 2 * time.Second}
		if resp, err := client.Get("http://127.0.0.1:" + port + "/json/version"); err == nil {
			var info struct {
				WebSocketURL string `json:"webSocketDebuggerUrl"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&info)
			_ = resp.Body.Close()
			if info.WebSocketURL != "" {
				if conn, _, err := websocket.DefaultDialer.Dial(info.WebSocketURL, nil); err == nil {
					_ = conn.WriteJSON(map[string]any{"id": 1, "method": "Browser.close"})
					_ = conn.Close()
				}
			}
		}
	}
	for i := 0; i < 20; i++ {
		if _, err := m.target(profile); err != nil {
			select {
			case <-done:
				return
			case <-time.After(2 * time.Second):
				_ = acc.cmd.Process.Kill()
				<-done
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = acc.cmd.Process.Kill()
	<-done
}

type cdpTarget struct {
	Type         string `json:"type"`
	URL          string `json:"url"`
	WebSocketURL string `json:"webSocketDebuggerUrl"`
}

func (m *BrowserSessionManager) port(profile string) (string, error) {
	data, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
	if err != nil {
		return "", err
	}
	port := strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0])
	if _, err := strconv.Atoi(port); err != nil {
		return "", fmt.Errorf("%s", T("浏览器调试端口无效", "Invalid browser debugging port"))
	}
	return port, nil
}

func (m *BrowserSessionManager) target(profile string) (*cdpTarget, error) {
	port, err := m.port(profile)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/json/list")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var targets []cdpTarget
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return nil, err
	}
	for _, t := range targets {
		if t.Type == "page" && t.WebSocketURL != "" {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("%s", T("登录窗口尚未准备好", "The login window is not ready yet"))
}

// ensureTarget 返回该账号可用的调试目标；没有存活会话时先启动一个无头浏览器。
// 新实例先停在 about:blank，等调用方回注登录 Cookie 后再导航到目标页，
// 否则页面会在登录态就绪前完成加载。
func (m *BrowserSessionManager) ensureTarget(acc *browserAccount, profile string) (*cdpTarget, error) {
	if t, err := m.target(profile); err == nil {
		return t, nil
	}
	path, err := browserExecutable()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(profile, 0700); err != nil {
		return nil, err
	}
	// 结束占用 profile 的残留进程并清理锁，否则无头会话会因 profile 被锁而启动失败
	killProfileBrowsers(profile)
	cleanProfileLocks(profile)
	cmd := exec.Command(path, "--headless=new", "--disable-gpu", "--user-data-dir="+profile, "--remote-debugging-address=127.0.0.1", "--remote-debugging-port=0", "--no-first-run", "about:blank")
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	acc.track(cmd, true)
	for i := 0; i < 40; i++ {
		time.Sleep(200 * time.Millisecond)
		if t, err := m.target(profile); err == nil {
			return t, nil
		}
	}
	return nil, fmt.Errorf("%s", T("浏览器会话启动超时", "Browser session start timed out"))
}

func cdpCall(conn *websocket.Conn, id int, method string, params any) (map[string]json.RawMessage, error) {
	if err := conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		var raw map[string]json.RawMessage
		if err := conn.ReadJSON(&raw); err != nil {
			return nil, err
		}
		var got int
		_ = json.Unmarshal(raw["id"], &got)
		if got != id {
			continue
		}
		if e := raw["error"]; len(e) > 0 {
			return nil, fmt.Errorf(T("浏览器执行失败: %s", "Browser execution failed: %s"), e)
		}
		return raw, nil
	}
}

func (m *BrowserSessionManager) Run(id uint, pageURL, script string) (string, error) {
	acc := m.account(id)
	acc.mu.Lock()
	defer acc.mu.Unlock()
	if acc.loginPending {
		return "", fmt.Errorf("%s", T("请先在登录窗口完成登录，然后点击“验证登录”", "Sign in in the login window first, then click \"Verify login\""))
	}
	profile := m.profile(id)

	// 查询结束即释放无头浏览器：常驻实例会整夜占用内存与 CPU，而 Cookie 与
	// 浏览器资料已落盘，下次查询前重新拉起即可；用户手动打开的登录窗口不在此关闭。
	defer m.stopHeadless(acc, profile)

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		value, err := m.runOnce(acc, profile, pageURL, script, id)
		if err == nil {
			acc.authFailedAt = time.Time{}
			return value, nil
		}
		lastErr = err
		if !isTransientCDPError(err) {
			return "", err
		}
		// 页面在跳转（SSO / SPA 路由）导致本次求值作废，稍后重新解析目标再试
		time.Sleep(600 * time.Millisecond)
	}
	return "", lastErr
}

// isTransientCDPError 判断是否是「页面正在跳转」这类可重试的 CDP 错误。
func isTransientCDPError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "navigated or closed") || strings.Contains(msg, "-32000")
}

func (m *BrowserSessionManager) runOnce(acc *browserAccount, profile, pageURL, script string, id uint) (string, error) {
	target, err := m.ensureTarget(acc, profile)
	if err != nil {
		return "", err
	}
	conn, _, err := websocket.DefaultDialer.Dial(target.WebSocketURL, nil)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))

	// 注入已保存的登录 Cookie：会话级 Cookie 在浏览器进程退出后会丢失，
	// 这里在各站点导航前统一补齐，保证无头查询仍处于登录态。
	_, _ = cdpCall(conn, 900, "Network.enable", map[string]any{})
	if cookies := loadProfileCookies(profile); len(cookies) > 0 {
		_, _ = cdpCall(conn, 901, "Network.setCookies", map[string]any{"cookies": cookies})
	}

	if !strings.HasPrefix(target.URL, pageURL) {
		if _, err := cdpCall(conn, 1, "Page.navigate", map[string]any{"url": pageURL}); err != nil && !isTransientCDPError(err) {
			return "", err
		}
	}
	wanted, err := url.Parse(pageURL)
	if err != nil {
		return "", err
	}
	expected := wanted.Scheme + "://" + wanted.Host + wanted.Path

	// 等待页面稳定：连续两次地址与 readyState 都符合，避免在跳转过程中求值
	ready := false
	lastState := ""
	stable := 0
	for i := 0; i < 60; i++ {
		raw, err := cdpCall(conn, 10+i, "Runtime.evaluate", map[string]any{"expression": "location.href + '|' + document.readyState", "returnByValue": true})
		if err == nil {
			var state struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			}
			_ = json.Unmarshal(raw["result"], &state)
			lastState = state.Result.Value
			if strings.HasPrefix(state.Result.Value, expected) && strings.HasSuffix(state.Result.Value, "|complete") {
				stable++
				if stable >= 2 {
					ready = true
					break
				}
			} else {
				stable = 0
			}
		} else {
			stable = 0
		}
		time.Sleep(300 * time.Millisecond)
	}
	if !ready {
		logging.Warn("quota browser: account=%d 未进入目标页面（当前 %s）", id, lastState)
		return "", fmt.Errorf(T("尚未进入供应商页面（当前地址：%s），请在登录窗口完成登录后重试", "The provider page has not been reached (current address: %s); finish signing in in the login window and try again"), lastState)
	}
	// 已确认处于目标页面，先保存会话 Cookie，保证窗口关闭后无头查询仍可用
	saveProfileCookies(profile, conn)
	raw, err := cdpCall(conn, 100, "Runtime.evaluate", map[string]any{"expression": script, "awaitPromise": true, "returnByValue": true})
	if err != nil {
		return "", err
	}
	var result struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception json.RawMessage `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw["result"], &result); err != nil {
		return "", fmt.Errorf(T("浏览器响应格式错误: %w", "Invalid browser response format: %w"), err)
	}
	if len(result.Exception) > 0 {
		return "", fmt.Errorf("%s", T("登录状态或页面查询失败，请重新登录或稍后刷新", "Sign-in state or page query failed; sign in again or refresh later"))
	}
	var value string
	if err := json.Unmarshal(result.Result.Value, &value); err != nil {
		return "", fmt.Errorf(T("浏览器返回值类型不正确: %w", "Unexpected browser return value type: %w"), err)
	}
	if value == "" {
		return "", fmt.Errorf("%s", T("额度页面未返回数据，请确认已登录", "The quota page returned no data; make sure you are signed in"))
	}
	saveProfileCookies(profile, conn)
	return value, nil
}
