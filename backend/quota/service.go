package quota

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"quotapanel/backend/base/db"
	"quotapanel/backend/base/logging"

	"gorm.io/gorm"
)

// Service 负责订阅账号的增删改查与额度查询调度。
type Service struct {
	browser BrowserRunner
	// demoAccounts 保存示例账号 ID，自动全量查询时跳过，
	// 避免用示例凭证向真实接口发起请求（也避免启动无头浏览器）。
	demoAccounts map[uint]struct{}
}

// NewService 创建额度模块 Service。
func NewService() *Service {
	return &Service{}
}

// SetBrowserRunner 注入浏览器查询能力，供 ModeBrowser 的 provider 使用。
func (s *Service) SetBrowserRunner(r BrowserRunner) {
	s.browser = r
}

// SetDemoAccounts 标记示例账号，它们不参与自动全量查询。
func (s *Service) SetDemoAccounts(ids []uint) {
	if len(ids) == 0 {
		s.demoAccounts = nil
		return
	}
	set := make(map[uint]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	s.demoAccounts = set
}

// sessionReporter 由浏览器会话管理器实现，用于判断账号是否有可复用的登录会话。
type sessionReporter interface{ HasSession(id uint) bool }

// sessionInvalidator 由浏览器会话管理器实现：站点判定登录失效后暂停该账号的自动查询。
type sessionInvalidator interface{ Invalidate(id uint) }

// sessionPauser 由浏览器会话管理器实现：站点要求人机验证后暂停该账号的自动查询。
type sessionPauser interface {
	Suspend(id uint, d time.Duration)
}

// sessionWindowReporter 由浏览器会话管理器实现：报告账号是否已有可见的登录窗口。
type sessionWindowReporter interface{ WindowOpen(id uint) bool }

// humanVerificationPause 是人机验证后的自动查询冷静期：
// 期间不再拉起浏览器去撞验证，用户完成验证（打开/验证登录）后立即恢复。
const humanVerificationPause = 30 * time.Minute

// canAutoQuery 判断账号是否应参与自动全量查询：
// 示例账号与「尚未登录的浏览器类账号」都跳过——前者凭证无效，
// 后者查不出结果且会启动无头浏览器；单账号显式查询不受此限制。
// 没有 Key 的 API 账号（例如从不含 Key 的导出文件导入、尚未补填）同样跳过。
func (s *Service) canAutoQuery(acc *Account) bool {
	if _, demo := s.demoAccounts[acc.ID]; demo {
		return false
	}
	if p, ok := GetProvider(acc.Provider); ok {
		if p.Info().Mode == ModeBrowser {
			if s.browser == nil {
				return false
			}
			if r, ok := s.browser.(sessionReporter); ok && !r.HasSession(acc.ID) {
				return false
			}
		} else if !p.Info().KeyOptional && strings.TrimSpace(acc.Key) == "" {
			return false
		}
	}
	return true
}

// reportQueryError 在站点判定登录失效时通知浏览器会话管理器暂停自动查询，
// 避免定时轮询每个周期都重新拉起浏览器去撞已失效的会话。
func (s *Service) reportQueryError(acc *Account, err error) {
	if !errors.Is(err, ErrLoginExpired) {
		return
	}
	if inv, ok := s.browser.(sessionInvalidator); ok {
		inv.Invalidate(acc.ID)
	}
}

// reportHumanVerification 处理站点要求人机验证的情况：
// 先暂停自动查询避免每个轮询周期都去撞验证；手动查询时把登录窗口打开，
// 让用户直接在窗口里完成验证，完成后点「验证登录」即可恢复取数。
func (s *Service) reportHumanVerification(acc *Account, manual bool) {
	if manual {
		s.openLoginWindow(acc)
	}
	if p, ok := s.browser.(sessionPauser); ok {
		p.Suspend(acc.ID, humanVerificationPause)
	}
}

// openLoginWindow 为需要人机验证的账号打开可见窗口；已有窗口时直接复用，
// 避免把用户正在操作的验证页关掉重新加载。
func (s *Service) openLoginWindow(acc *Account) {
	if r, ok := s.browser.(sessionWindowReporter); ok && r.WindowOpen(acc.ID) {
		return
	}
	p, ok := GetProvider(acc.Provider)
	if !ok {
		return
	}
	login, ok := p.(interface{ LoginURL() string })
	if !ok {
		return
	}
	if err := s.browser.Open(acc.ID, login.LoginURL()); err != nil {
		logging.Warn("quota service: 打开人机验证窗口失败: %v", err)
	}
}

// ListProviders 返回全部已注册供应商的元信息。
func (s *Service) ListProviders() []ProviderInfo {
	providers := Providers()
	out := make([]ProviderInfo, 0, len(providers))
	for _, p := range providers {
		out = append(out, p.Info())
	}
	return out
}

// ListAccounts 返回全部已添加的订阅账号。
func (s *Service) ListAccounts() ([]AccountView, error) {
	g := db.DB()
	if g == nil {
		return []AccountView{}, nil
	}
	var accounts []Account
	if err := g.Order("sort_order asc, id asc").Find(&accounts).Error; err != nil {
		return nil, err
	}
	out := make([]AccountView, 0, len(accounts))
	for i := range accounts {
		out = append(out, toView(&accounts[i]))
	}
	return out, nil
}

// AddAccount 新增一个订阅账号。
func (s *Service) AddAccount(provider, name, key, note string) (*AccountView, error) {
	provider = strings.TrimSpace(provider)
	key = strings.TrimSpace(key)
	p, ok := GetProvider(provider)
	if !ok {
		return nil, fmt.Errorf(T("error.service.unknown-provider"), provider)
	}
	if key == "" && p.Info().Mode != ModeBrowser && !p.Info().KeyOptional {
		return nil, fmt.Errorf("%s", T("error.service.key-cannot-be-empty"))
	}
	dup, err := s.duplicateKey(provider, key, 0)
	if err != nil {
		return nil, err
	}
	if dup {
		return nil, fmt.Errorf(T("error.service.account-with-same-key-already-exists"), p.Info().Name)
	}
	// 默认名称不落库：留空由 toView 按当前语言回填供应商名称，
	// 避免用英文创建后切回中文仍显示英文默认名。
	name = strings.TrimSpace(name)
	acc := &Account{Provider: provider, Name: name, Key: key, Note: strings.TrimSpace(note), SortOrder: s.nextSortOrder()}
	if err := db.DB().Create(acc).Error; err != nil {
		return nil, err
	}
	v := toView(acc)
	return &v, nil
}

// duplicateKey 判断同一供应商下是否已有相同 Key 的账号，excludeID 用于更新时跳过自身。
// 空 Key（网页登录 / 免 Key 供应商）不参与查重。
func (s *Service) duplicateKey(provider, key string, excludeID uint) (bool, error) {
	if key == "" {
		return false, nil
	}
	g := db.DB()
	if g == nil {
		return false, nil
	}
	q := g.Model(&Account{}).Where("provider = ? AND key = ?", provider, key)
	if excludeID != 0 {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// providerName 返回供应商的展示名，未注册时回退到 ID。
func (s *Service) providerName(id string) string {
	if p, ok := GetProvider(id); ok {
		return p.Info().Name
	}
	return id
}

// nextSortOrder 返回新账号应使用的展示次序（排在现有账号之后）。
func (s *Service) nextSortOrder() int {
	g := db.DB()
	if g == nil {
		return 1
	}
	var maxOrder int
	if err := g.Model(&Account{}).Select("COALESCE(MAX(sort_order), 0)").Scan(&maxOrder).Error; err != nil {
		return 1
	}
	return maxOrder + 1
}

// ReorderAccounts 按给定顺序重排账号展示次序（数组下标即新的次序）。
func (s *Service) ReorderAccounts(ids []uint) error {
	g := db.DB()
	if g == nil {
		return fmt.Errorf("%s", T("error.service.database-unavailable"))
	}
	return g.Transaction(func(tx *gorm.DB) error {
		for i, id := range ids {
			if err := tx.Model(&Account{}).Where("id = ?", id).Update("sort_order", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateAccount 更新账号的名称、备注与（可选的）Key。
func (s *Service) UpdateAccount(id uint, name, key, note string) (*AccountView, error) {
	g := db.DB()
	var acc Account
	if err := g.First(&acc, id).Error; err != nil {
		return nil, fmt.Errorf(T("error.service.account-not-found"), id)
	}
	if strings.TrimSpace(name) != "" {
		acc.Name = strings.TrimSpace(name)
	}
	if next := strings.TrimSpace(key); next != "" && next != acc.Key {
		dup, err := s.duplicateKey(acc.Provider, next, acc.ID)
		if err != nil {
			return nil, err
		}
		if dup {
			return nil, fmt.Errorf(T("error.service.account-with-same-key-already-exists"), s.providerName(acc.Provider))
		}
		acc.Key = next
	}
	acc.Note = strings.TrimSpace(note)
	if err := g.Save(&acc).Error; err != nil {
		return nil, err
	}
	v := toView(&acc)
	return &v, nil
}

// DeleteAccount 删除一个账号。
func (s *Service) DeleteAccount(id uint) error {
	if err := db.DB().Delete(&Account{}, id).Error; err != nil {
		return err
	}
	if s.browser != nil {
		return s.browser.Remove(id)
	}
	return nil
}

func (s *Service) Close() {
	if s.browser != nil {
		s.browser.Close()
	}
}

func (s *Service) BeginLogin(id uint) error {
	var acc Account
	if err := db.DB().First(&acc, id).Error; err != nil {
		return fmt.Errorf(T("error.service.account-not-found"), id)
	}
	p, ok := GetProvider(acc.Provider)
	if !ok || p.Info().Mode != ModeBrowser {
		return fmt.Errorf("%s", T("error.service.provider-does-not-use-browser-sign"))
	}
	if s.browser == nil {
		return fmt.Errorf("%s", T("error.service.browser-sign-unavailable"))
	}
	login, ok := p.(interface{ LoginURL() string })
	if !ok {
		return fmt.Errorf("%s", T("error.service.provider-has-no-login-page-configured"))
	}
	return s.browser.Open(id, login.LoginURL())
}

func (s *Service) CompleteLogin(id uint) (*Snapshot, error) {
	if s.browser == nil {
		return nil, fmt.Errorf("%s", T("error.service.browser-sign-unavailable"))
	}
	s.browser.Complete(id)
	return s.QueryAccount(id)
}

// QueryAccount 查询单个账号的额度快照。
func (s *Service) QueryAccount(id uint) (*Snapshot, error) {
	var acc Account
	if err := db.DB().First(&acc, id).Error; err != nil {
		return nil, fmt.Errorf(T("error.service.account-not-found"), id)
	}
	return s.query(&acc, true)
}

// TestCustom 用尚未保存的 Custom API 配置发起一次真实查询，供表单「测试配置」预览。
// 不读写数据库：配置只存在于本次请求中，返回解析后的快照或明确错误。
func (s *Service) TestCustom(rawKey string) (*Snapshot, error) {
	cfg, err := parseCustomConfig(rawKey)
	if err != nil {
		return nil, err
	}
	if u, err := url.Parse(cfg.URL); err != nil || u.Host == "" {
		return nil, fmt.Errorf(T("error.custom.bad-url"), safeEndpointLabel(cfg.URL))
	}
	if len(cfg.Balances) == 0 && len(cfg.Stats) == 0 && len(cfg.Windows) == 0 {
		return nil, fmt.Errorf("%s", T("error.custom.no-mappings"))
	}
	return queryCustom(&QueryContext{}, rawKey)
}

// safeEndpointLabel 把接口地址收敛成 scheme://host 再写进错误文本：
// path / query / fragment / userinfo 全部丢弃，避免 query token 或账号密码
// 通过表单提示与日志外泄；无法解析时只给占位符。
func safeEndpointLabel(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "<invalid>"
	}
	if u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	if u.Scheme != "" {
		return u.Scheme + "://"
	}
	return "<invalid>"
}

// QueryAll 查询全部账号的额度快照；单个账号失败时以 Error 形式返回，不影响其他账号。
// stagger 为相邻账号之间的等待时间，供定时轮询错峰；<=0 表示不等待。
func (s *Service) QueryAll(stagger time.Duration) ([]*Snapshot, error) {
	g := db.DB()
	if g == nil {
		return []*Snapshot{}, nil
	}
	var accounts []Account
	if err := g.Order("sort_order asc, id asc").Find(&accounts).Error; err != nil {
		return nil, err
	}
	out := make([]*Snapshot, 0, len(accounts))
	first := true
	for i := range accounts {
		if !s.canAutoQuery(&accounts[i]) {
			continue
		}
		if !first && stagger > 0 {
			time.Sleep(stagger)
		}
		first = false
		snap, err := s.query(&accounts[i], false)
		if err != nil {
			snap = &Snapshot{
				AccountID: accounts[i].ID,
				Provider:  accounts[i].Provider,
				Error:     err.Error(),
				UpdatedAt: now(),
			}
		}
		out = append(out, snap)
	}
	return out, nil
}

// query 执行单个账号的查询。manual 表示用户主动查询（含「验证登录」），
// 主动查询遇到人机验证时会把登录窗口打开，自动轮询只在后台暂停。
func (s *Service) query(acc *Account, manual bool) (*Snapshot, error) {
	p, ok := GetProvider(acc.Provider)
	if !ok {
		return nil, fmt.Errorf(T("error.service.unknown-provider"), acc.Provider)
	}
	if p.Info().Mode == ModeBrowser && s.browser == nil {
		return nil, fmt.Errorf(T("error.service.must-be-queried-through-browser-ui"), p.Info().Name)
	}
	snap, err := p.Query(&QueryContext{Account: acc, Browser: s.browser, Context: context.Background()})
	if err != nil {
		if errors.Is(err, ErrHumanVerification) {
			s.reportHumanVerification(acc, manual)
		} else {
			s.reportQueryError(acc, err)
		}
		return nil, err
	}
	snap.AccountID = acc.ID
	if snap.Provider == "" {
		snap.Provider = acc.Provider
	}
	if snap.UpdatedAt.IsZero() {
		snap.UpdatedAt = now()
	}
	return snap, nil
}

func toView(acc *Account) AccountView {
	providerName := acc.Provider
	if p, ok := GetProvider(acc.Provider); ok {
		providerName = p.Info().Name
	}
	name := acc.Name
	if name == "" {
		name = providerName
	}
	return AccountView{
		ID:           acc.ID,
		Provider:     acc.Provider,
		ProviderName: providerName,
		Name:         name,
		Note:         acc.Note,
		Key:          acc.Key,
		KeyMasked:    maskAccountKey(acc.Provider, acc.Key),
		SortOrder:    acc.SortOrder,
		CreatedAt:    acc.CreatedAt,
		UpdatedAt:    acc.UpdatedAt,
	}
}

func maskKey(key string) string {
	if len(key) <= 12 {
		return key[:min(4, len(key))] + "..."
	}
	return key[:8] + "..." + key[len(key)-4:]
}

// maskAccountKey 返回卡片上展示的 Key 摘要：内置供应商沿用 maskKey；
// Custom API 的 Key 是整段 JSON 配置，改为展示其中的 host + path。
func maskAccountKey(provider, key string) string {
	if provider != "custom" {
		return maskKey(key)
	}
	if label := customKeyLabel(key); label != "" {
		return label
	}
	return customProvider{}.Info().Name
}

// customKeyLabel 解析 Custom API 配置里的 URL，只保留 host 与 path，
// 去掉 userinfo 与 query（它们可能含有凭据）。解析失败返回空串。
func customKeyLabel(raw string) string {
	cfg, err := parseCustomConfig(raw)
	if err != nil {
		return ""
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host + strings.TrimRight(u.Path, "/")
}
