package quota

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"quotapanel/backend/base/db"
)

// sessionBrowser 是带会话状态的假浏览器，用于验证自动查询的跳过规则。
type sessionBrowser struct{ hasSession bool }

func (sessionBrowser) Open(uint, string) error                  { return nil }
func (sessionBrowser) Complete(uint)                            {}
func (sessionBrowser) Remove(uint) error                        { return nil }
func (sessionBrowser) Close()                                   {}
func (sessionBrowser) Run(uint, string, string) (string, error) { return "", nil }
func (s sessionBrowser) HasSession(uint) bool                   { return s.hasSession }

// setupQuotaDB 用临时文件数据库替换全局实例，并保证测试后恢复。
func setupQuotaDB(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "database.db")
	g, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	if err := g.AutoMigrate(&Account{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	prev := db.DB()
	db.SetDB(g)
	t.Cleanup(func() { db.SetDB(prev) })
}

// TestCanAutoQuery 验证示例账号与未登录的浏览器类账号不参与自动查询。
func TestCanAutoQuery(t *testing.T) {
	cases := []struct {
		name    string
		account Account
		browser BrowserRunner
		demos   []uint
		want    bool
	}{
		{"普通 API 账号", Account{ID: 1, Provider: "deepseek", Key: "sk-test"}, nil, nil, true},
		{"示例账号", Account{ID: 2, Provider: "deepseek", Key: "sk-test"}, nil, []uint{2}, false},
		{"没有 Key 的 API 账号", Account{ID: 6, Provider: "deepseek"}, nil, nil, false},
		{"未登录浏览器账号", Account{ID: 3, Provider: "claude-web"}, sessionBrowser{hasSession: false}, nil, false},
		{"已登录浏览器账号", Account{ID: 4, Provider: "claude-web"}, sessionBrowser{hasSession: true}, nil, true},
		{"无浏览器能力", Account{ID: 5, Provider: "claude-web"}, nil, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := NewService()
			s.SetBrowserRunner(c.browser)
			s.SetDemoAccounts(c.demos)
			if got := s.canAutoQuery(&c.account); got != c.want {
				t.Fatalf("canAutoQuery = %v, 期望 %v", got, c.want)
			}
		})
	}
}

// sessionInvalidatingBrowser 记录被标记登录失效的账号，用于验证错误上报。
type sessionInvalidatingBrowser struct {
	sessionBrowser
	invalidated uint
}

func (b *sessionInvalidatingBrowser) Invalidate(id uint) { b.invalidated = id }

// TestToViewCustomKeyMasked 验证 Custom API 卡片只展示主机 + 路径，
// 内置供应商仍走原有的 maskKey。
func TestToViewCustomKeyMasked(t *testing.T) {
	v := toView(&Account{
		Provider: "custom",
		Key:      `{"url":"https://user:pass@api.example.com/v1/credits?token=secret","auth":"none"}`,
	})
	if v.KeyMasked != "api.example.com/v1/credits" {
		t.Fatalf("custom KeyMasked = %q", v.KeyMasked)
	}
	if v.ProviderName != "Custom API" {
		t.Fatalf("provider name = %q", v.ProviderName)
	}
	builtin := toView(&Account{Provider: "deepseek", Key: "user_1234567890abcdef"})
	if builtin.KeyMasked != "user_123...cdef" {
		t.Fatalf("built-in KeyMasked = %q", builtin.KeyMasked)
	}
}

// TestReportQueryErrorPausesAutoQuery 验证只有登录失效错误才会暂停自动查询。
func TestReportQueryErrorPausesAutoQuery(t *testing.T) {
	browser := &sessionInvalidatingBrowser{}
	s := NewService()
	s.SetBrowserRunner(browser)
	s.reportQueryError(&Account{ID: 7}, ErrLoginExpired)
	if browser.invalidated != 7 {
		t.Fatalf("登录失效应标记账号 7，实际 %d", browser.invalidated)
	}
	s.reportQueryError(&Account{ID: 8}, errors.New("网络错误"))
	if browser.invalidated != 7 {
		t.Fatalf("非登录失效错误不应标记账号，实际 %d", browser.invalidated)
	}
}

// verifyBrowser 记录人机验证相关的处理：暂停自动查询、打开验证窗口。
type verifyBrowser struct {
	sessionBrowser
	suspended uint
	opened    uint
	window    bool
}

func (b *verifyBrowser) Suspend(id uint, _ time.Duration) { b.suspended = id }
func (b *verifyBrowser) WindowOpen(uint) bool             { return b.window }
func (b *verifyBrowser) Open(id uint, _ string) error     { b.opened = id; return nil }

// TestReportHumanVerification 验证人机验证的处理：自动查询只暂停不弹窗，
// 手动查询会打开验证窗口，窗口已开时不再重开。
func TestReportHumanVerification(t *testing.T) {
	auto := &verifyBrowser{}
	s := NewService()
	s.SetBrowserRunner(auto)
	s.reportHumanVerification(&Account{ID: 9, Provider: "claude-web"}, false)
	if auto.suspended != 9 {
		t.Fatalf("自动查询遇到验证也应暂停账号 9，实际 %d", auto.suspended)
	}
	if auto.opened != 0 {
		t.Fatalf("自动查询不应弹出验证窗口，实际打开 %d", auto.opened)
	}

	manual := &verifyBrowser{}
	s.SetBrowserRunner(manual)
	s.reportHumanVerification(&Account{ID: 10, Provider: "claude-web"}, true)
	if manual.opened != 10 || manual.suspended != 10 {
		t.Fatalf("手动查询应打开验证窗口并暂停，实际 opened=%d suspended=%d", manual.opened, manual.suspended)
	}

	opened := &verifyBrowser{window: true}
	s.SetBrowserRunner(opened)
	s.reportHumanVerification(&Account{ID: 11, Provider: "claude-web"}, true)
	if opened.opened != 0 {
		t.Fatalf("已有验证窗口时不应重开，实际打开 %d", opened.opened)
	}
}

// TestAddAccountAppendsAndReorder 验证新账号追加在末尾、可自定义排序并持久化。
func TestAddAccountAppendsAndReorder(t *testing.T) {
	setupQuotaDB(t)
	s := NewService()

	first, err := s.AddAccount("deepseek", "第一个", "sk-1", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddAccount("deepseek", "第二个", "sk-2", "")
	if err != nil {
		t.Fatal(err)
	}

	list, err := s.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != first.ID || list[1].ID != second.ID {
		t.Fatalf("新账号应按添加顺序排列，实际 %+v", orderOf(list))
	}

	if err := s.ReorderAccounts([]uint{second.ID, first.ID}); err != nil {
		t.Fatal(err)
	}
	list, err = s.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("重排未生效，实际 %+v", orderOf(list))
	}
	if list[0].SortOrder != 1 || list[1].SortOrder != 2 {
		t.Fatalf("重排后的 sortOrder 应为 1、2，实际 %d、%d", list[0].SortOrder, list[1].SortOrder)
	}

	// 重排后新增的账号仍追加在末尾。
	third, err := s.AddAccount("deepseek", "第三个", "sk-3", "")
	if err != nil {
		t.Fatal(err)
	}
	list, err = s.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[2].ID != third.ID {
		t.Fatalf("新增账号应排在末尾，实际 %+v", orderOf(list))
	}
}

// TestSortOrderBackfillMigration 验证新增 sort_order 列后按 id 回填，保持原有展示顺序。
func TestSortOrderBackfillMigration(t *testing.T) {
	setupQuotaDB(t)

	// 模拟升级前的历史数据：sort_order 均为默认值 0。
	for _, name := range []string{"甲", "乙", "丙"} {
		if err := db.DB().Create(&Account{Provider: "deepseek", Name: name, Key: "sk"}).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Migrate(db.Schema{Models: []interface{}{&Account{}}, Migrations: Migrations()}); err != nil {
		t.Fatalf("执行迁移失败: %v", err)
	}

	var accounts []Account
	if err := db.DB().Order("sort_order asc, id asc").Find(&accounts).Error; err != nil {
		t.Fatal(err)
	}
	for _, acc := range accounts {
		if acc.SortOrder != int(acc.ID) {
			t.Fatalf("账号 %d 的 sort_order 应回填为 id，实际 %d", acc.ID, acc.SortOrder)
		}
	}
}

// orderOf 提取账号 ID 顺序，便于断言失败时输出。
func orderOf(list []AccountView) []uint {
	ids := make([]uint, 0, len(list))
	for _, item := range list {
		ids = append(ids, item.ID)
	}
	return ids
}

// TestQueryAllSkipsNonAutoQueryAccounts 验证全量查询跳过示例账号与未登录浏览器账号。
func TestQueryAllSkipsNonAutoQueryAccounts(t *testing.T) {
	setupQuotaDB(t)

	demo := &Account{Provider: "claude-web", Name: "示例"}
	ready := &Account{Provider: "codex-web", Name: "已登录"}
	if err := db.DB().Create(demo).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB().Create(ready).Error; err != nil {
		t.Fatal(err)
	}

	s := NewService()
	s.SetBrowserRunner(sessionBrowser{hasSession: true})
	s.SetDemoAccounts([]uint{demo.ID})

	snaps, err := s.QueryAll(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 1 || snaps[0].AccountID != ready.ID {
		t.Fatalf("全量查询应只包含已登录账号 %d，实际 %+v", ready.ID, snaps)
	}
}

// TestAddAccountRejectsDuplicateKey 验证同一供应商下相同 Key 只能添加一次，不同供应商互不影响。
func TestAddAccountRejectsDuplicateKey(t *testing.T) {
	setupQuotaDB(t)
	s := NewService()

	if _, err := s.AddAccount("deepseek", "甲", "sk-dup", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddAccount("deepseek", "乙", "sk-dup", ""); err == nil {
		t.Fatal("同一供应商下重复 Key 应被拒绝")
	}
	if _, err := s.AddAccount("openai-api", "丙", "sk-dup", ""); err != nil {
		t.Fatalf("不同供应商使用相同 Key 不应被拦: %v", err)
	}

	accounts, err := s.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 {
		t.Fatalf("应只留下 2 个账号，实际 %d", len(accounts))
	}
}

// TestUpdateAccountRejectsDuplicateKey 验证改 Key 时同样查重，并允许保留自身 Key。
func TestUpdateAccountRejectsDuplicateKey(t *testing.T) {
	setupQuotaDB(t)
	s := NewService()

	a, err := s.AddAccount("deepseek", "甲", "sk-a", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddAccount("deepseek", "乙", "sk-b", "")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.UpdateAccount(b.ID, "", "sk-a", "冲突"); err == nil {
		t.Fatal("改成同供应商已有 Key 应被拒绝")
	}
	if _, err := s.UpdateAccount(a.ID, "", "sk-a", "保留"); err != nil {
		t.Fatalf("保留自身 Key 不应被拦: %v", err)
	}
}

// stubProvider 是只记录调用次数的假供应商，供错峰测试使用。
type stubProvider struct {
	id    string
	calls int
}

func (p *stubProvider) Info() ProviderInfo {
	return ProviderInfo{ID: p.id, Name: p.id, Mode: ModeAPI}
}

func (p *stubProvider) Query(*QueryContext) (*Snapshot, error) {
	p.calls++
	return &Snapshot{}, nil
}

// TestQueryAllStaggersQueries 验证全量查询在账号之间等待 stagger，stagger 为 0 时不等待。
func TestQueryAllStaggersQueries(t *testing.T) {
	setupQuotaDB(t)
	p := &stubProvider{id: "stagger-test"}
	Register(p)
	t.Cleanup(func() { delete(registry, p.id) })

	s := NewService()
	for _, key := range []string{"k1", "k2"} {
		if _, err := s.AddAccount(p.id, key, key, ""); err != nil {
			t.Fatal(err)
		}
	}

	start := time.Now()
	if _, err := s.QueryAll(200 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 200*time.Millisecond {
		t.Fatalf("两个账号之间应至少等待一次 stagger，实际耗时 %v", elapsed)
	}
	if p.calls != 2 {
		t.Fatalf("应查询 2 次，实际 %d", p.calls)
	}

	p.calls = 0
	start = time.Now()
	if _, err := s.QueryAll(0); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("stagger 为 0 时不应等待，实际耗时 %v", elapsed)
	}
	if p.calls != 2 {
		t.Fatalf("应再次查询 2 次，实际 %d", p.calls)
	}
}
