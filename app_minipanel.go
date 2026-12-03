package main

import (
	"fmt"
	"sort"
	"time"

	"quotapanel/backend/base/platform"
	"quotapanel/backend/quota"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// statusBarLeftClick 处理菜单栏 / 托盘图标左键单击：
// macOS 弹出额度迷你面板（不打开主窗口），其他平台沿用「显示主窗口」。
func (a *App) statusBarLeftClick() {
	defer a.guardPanic("statusBarLeftClick")

	if !platform.MiniPanelSupported() {
		a.showWindow()
		return
	}
	accounts := a.miniPanelAccounts()
	snaps := a.quotaSnapshots()
	platform.ShowMiniPanel(
		quota.BuildMiniPanelHTML(accounts, snaps, quota.Locale()),
		quota.MiniPanelHeight(accounts, snaps),
		platform.MiniPanelHandlers{OnAction: a.onMiniPanelAction},
	)
	// 打开面板时后台刷新一次，保证数据不过期；刷新完成后自动回填面板。
	go a.runGuarded("miniPanel.refresh", a.refreshQuotas)
}

// onMiniPanelAction 处理迷你面板内的交互（刷新 / 打开界面 / 点击账号）。
func (a *App) onMiniPanelAction(action string, accountID int) {
	defer a.guardPanic("onMiniPanelAction")

	switch action {
	case "refresh":
		go a.runGuarded("miniPanel.refresh", a.refreshQuotas)
	case "open":
		a.showWindow()
		if accountID > 0 && a.ctx != nil {
			// 通知前端定位到该账号的详情弹窗。
			// 本回调由迷你面板的 WKScriptMessageHandler 触发，运行在 macOS 主线程的
			// autorelease pool 内；Wails 的 ExecJS 会把脚本字符串额外 release 一次，
			// 对 autorelease 字符串属于过度释放，在主线程调用会随机触发 objc_release
			// 段错误。改到独立 goroutine 中发送即可避开。
			go runtime.EventsEmit(a.ctx, "mini:openAccount", accountID)
		}
	}
}

// buildMiniPanelHTML 用当前缓存的快照生成迷你面板 HTML。
func (a *App) buildMiniPanelHTML() string {
	return quota.BuildMiniPanelHTML(a.miniPanelAccounts(), a.quotaSnapshots(), quota.Locale())
}

// miniPanelAccounts 返回迷你面板展示用的账号列表（保证非 nil）。
func (a *App) miniPanelAccounts() []quota.AccountView {
	accounts, err := a.quotaSvc.ListAccounts()
	if err != nil || accounts == nil {
		return []quota.AccountView{}
	}
	return accounts
}

// refreshQuotas 重新查询全部账号额度，更新缓存、通知前端并刷新迷你面板。
// 同一时间只允许一个全量查询，避免与定时轮询叠加。
func (a *App) refreshQuotas() {
	if a.quotaSvc == nil || !a.quotaQueryMu.TryLock() {
		return
	}
	defer a.quotaQueryMu.Unlock()

	_, _ = a.queryAllAndPublish(quotaPollStagger)
}

// republishSnapshots 用当前语言重新推送缓存快照并刷新迷你面板。
// 快照里的标签以词条形式保存，序列化时才渲染文案，所以切语言无需重新查询
// 供应商，界面上的窗口名、套餐名与明细会立刻换成新语言。
func (a *App) republishSnapshots() {
	snaps := a.quotaSnapshotList()
	if a.ctx != nil && len(snaps) > 0 {
		runtime.EventsEmit(a.ctx, "quota:snapshots", snaps)
	}
	platform.ReloadMiniPanel(a.buildMiniPanelHTML())
}

// refreshQuotasAfterLocaleChange 在语言切换后排队执行一次全量查询：
// 等正在进行的查询结束后再跑（而不是像 refreshQuotas 那样直接放弃），
// 保证新语言下的错误提示与迷你面板最终完成替换。调用方应放在独立 goroutine 中。
func (a *App) refreshQuotasAfterLocaleChange() {
	if a.quotaSvc == nil {
		return
	}
	a.quotaQueryMu.Lock()
	defer a.quotaQueryMu.Unlock()
	_, _ = a.queryAllAndPublish(quotaPollStagger)
}

// queryAllNow 串行执行一次全量查询并发布结果（供用户手动刷新使用）。
func (a *App) queryAllNow() ([]*quota.Snapshot, error) {
	if a.quotaSvc == nil {
		return nil, fmt.Errorf("%s", quota.T("error.app.minipanel.quota-service-unavailable"))
	}
	a.quotaQueryMu.Lock()
	defer a.quotaQueryMu.Unlock()
	return a.queryAllAndPublish(0)
}

// queryAllAndPublish 查询全部账号、合并缓存并推送给前端与迷你面板。
// stagger 为相邻账号之间的等待，仅定时轮询使用；手动刷新传 0 以便尽快返回。
// 调用方负责持有 quotaQueryMu。
func (a *App) queryAllAndPublish(stagger time.Duration) ([]*quota.Snapshot, error) {
	snaps, err := a.quotaSvc.QueryAll(stagger)
	if err != nil {
		return nil, err
	}
	snaps = a.mergeQuotaSnapshots(snaps)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "quota:snapshots", snaps)
	}
	platform.ReloadMiniPanel(a.buildMiniPanelHTML())
	a.notifyQuotaAlerts(snaps)
	a.recordQuotaHistory(snaps)
	return snaps, nil
}

// queryAccountNow 串行执行一次单账号查询并发布结果。
func (a *App) queryAccountNow(id uint) (*quota.Snapshot, error) {
	if a.quotaSvc == nil {
		return nil, fmt.Errorf("%s", quota.T("error.app.minipanel.quota-service-unavailable"))
	}
	a.quotaQueryMu.Lock()
	defer a.quotaQueryMu.Unlock()
	return a.queryAccountWithStale(id)
}

// completeLoginNow 串行完成浏览器登录并查询一次额度。
// Service.CompleteLogin 内部只调 QueryAccount，不经过 app 层加锁函数，不会重入。
func (a *App) completeLoginNow(id uint) (*quota.Snapshot, error) {
	if a.quotaSvc == nil {
		return nil, fmt.Errorf("%s", quota.T("error.app.minipanel.quota-service-unavailable"))
	}
	a.quotaQueryMu.Lock()
	defer a.quotaQueryMu.Unlock()
	return a.quotaSvc.CompleteLogin(id)
}

// queryAccountWithStale 查询单个账号；失败且已有上次成功数据时，
// 返回保留旧值并标记 Stale 的快照，避免一次失败冲掉上次额度。
func (a *App) queryAccountWithStale(id uint) (*quota.Snapshot, error) {
	snap, err := a.quotaSvc.QueryAccount(id)
	if err != nil {
		old := a.getQuotaSnapshot(id)
		if !quota.SnapshotHasData(old) {
			return nil, err
		}
		merged := a.mergeQuotaSnapshots([]*quota.Snapshot{{
			AccountID: id,
			Provider:  old.Provider,
			Error:     err.Error(),
		}})
		platform.ReloadMiniPanel(a.buildMiniPanelHTML())
		a.notifyQuotaAlerts(merged)
		a.recordQuotaHistory(merged)
		return merged[0], nil
	}
	a.storeQuotaSnapshot(snap)
	platform.ReloadMiniPanel(a.buildMiniPanelHTML())
	a.notifyQuotaAlerts([]*quota.Snapshot{snap})
	a.recordQuotaHistory([]*quota.Snapshot{snap})
	return snap, nil
}

// mergeQuotaSnapshots 合并写入额度快照缓存：
// 查询失败（Error 非空）时若已有上次成功数据，复制旧快照并标记 Stale，
// 保留旧的 UpdatedAt；否则原样写入。返回合并后的切片供前端回显。
func (a *App) mergeQuotaSnapshots(snaps []*quota.Snapshot) []*quota.Snapshot {
	a.quotaSnapMu.Lock()
	defer a.quotaSnapMu.Unlock()
	if a.quotaSnaps == nil {
		a.quotaSnaps = make(map[uint]*quota.Snapshot)
	}
	out := make([]*quota.Snapshot, 0, len(snaps))
	for _, s := range snaps {
		if s == nil {
			continue
		}
		merged := s
		if s.Error != "" {
			if old := a.quotaSnaps[s.AccountID]; quota.SnapshotHasData(old) {
				copied := *old
				copied.Error = s.Error
				copied.Stale = true
				merged = &copied
			}
		}
		a.quotaSnaps[merged.AccountID] = merged
		out = append(out, merged)
	}
	return out
}

// storeQuotaSnapshots 合并写入额度快照缓存（保留给测试与兼容调用）。
func (a *App) storeQuotaSnapshots(snaps []*quota.Snapshot) {
	a.mergeQuotaSnapshots(snaps)
}

// getQuotaSnapshot 返回某个账号当前缓存的快照（只读）。
func (a *App) getQuotaSnapshot(id uint) *quota.Snapshot {
	a.quotaSnapMu.Lock()
	defer a.quotaSnapMu.Unlock()
	return a.quotaSnaps[id]
}

// storeQuotaSnapshot 写入单个账号的额度快照缓存。
func (a *App) storeQuotaSnapshot(s *quota.Snapshot) {
	if s == nil {
		return
	}
	a.storeQuotaSnapshots([]*quota.Snapshot{s})
}

// quotaSnapshots 返回快照缓存的副本。
func (a *App) quotaSnapshots() map[uint]*quota.Snapshot {
	a.quotaSnapMu.Lock()
	defer a.quotaSnapMu.Unlock()
	out := make(map[uint]*quota.Snapshot, len(a.quotaSnaps))
	for id, s := range a.quotaSnaps {
		out[id] = s
	}
	return out
}

// quotaSnapshotList 返回快照缓存的切片形式（按账号 ID 升序，保证顺序稳定）。
// 前端切回额度页时用它直接回显上次结果，避免重复向供应商查询。
func (a *App) quotaSnapshotList() []*quota.Snapshot {
	snaps := a.quotaSnapshots()
	out := make([]*quota.Snapshot, 0, len(snaps))
	for _, s := range snaps {
		if s != nil {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountID < out[j].AccountID })
	return out
}
