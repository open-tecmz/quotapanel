package main

import (
	"context"
	"time"

	"quotapanel/backend/base/logging"
	"quotapanel/backend/quota"
)

// recordQuotaHistory 在额度结果发布后异步写入按小时聚合的历史。
// 只记录成功且带额度窗口的快照（stale / error 由 quota 层跳过），
// 失败只记日志，绝不影响额度查询结果。
func (a *App) recordQuotaHistory(snaps []*quota.Snapshot) {
	if len(snaps) == 0 {
		return
	}
	batch := make([]*quota.Snapshot, len(snaps))
	copy(batch, snaps)
	go func() {
		defer a.guardPanic("recordQuotaHistory")
		if err := quota.RecordQuotaHistory(batch, time.Now()); err != nil {
			logging.Warn("写入额度历史失败：%v", err)
		}
	}()
}

// getQuotaHistory 返回某个账号最近 days 天的额度历史（升序）。
func (a *App) getQuotaHistory(decode func(interface{}) error) (interface{}, error) {
	var p struct {
		AccountID uint `json:"accountId"`
		Days      int  `json:"days"`
	}
	if err := decode(&p); err != nil {
		return nil, err
	}
	return quota.ListQuotaHistory(p.AccountID, p.Days, time.Now())
}

// pruneQuotaHistory 清理超过保留期的历史数据。
func (a *App) pruneQuotaHistory() {
	removed, err := quota.PruneQuotaHistory(time.Now(), quota.HistoryRetention)
	if err != nil {
		logging.Warn("清理额度历史失败：%v", err)
		return
	}
	if removed > 0 {
		logging.Info("已清理 %d 条过期额度历史", removed)
	}
}

// runQuotaHistoryRetention 在启动时清理一次，之后每天清理一次。
func (a *App) runQuotaHistoryRetention(ctx context.Context) {
	defer a.guardPanic("quotaHistoryRetention")

	a.pruneQuotaHistory()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.pruneQuotaHistory()
		}
	}
}
