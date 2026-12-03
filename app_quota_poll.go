package main

import (
	"context"
	"time"
)

// quotaPollStagger 是定时轮询中相邻账号之间的等待，避免集中请求触发供应商限流。
// 手动刷新不等待，用户点了就尽快出结果。
const quotaPollStagger = 300 * time.Millisecond

// pollQuota 每 5 分钟自动刷新全部账号额度：
// 结果写入缓存、通过 quota:snapshots 通知前端，并同步刷新迷你面板。
func (a *App) pollQuota(ctx context.Context) {
	defer a.guardPanic("pollQuota")

	// 额度历史保留期清理：启动时一次，之后每天一次。
	go a.runQuotaHistoryRetention(ctx)

	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.refreshQuotas()
		}
	}
}
