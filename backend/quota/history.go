package quota

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"quotapanel/backend/base/db"
	"quotapanel/backend/base/logging"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 额度历史相关的保留策略与查询范围。
const (
	// HistoryRetention 决定历史数据保留时长，启动时与每天各清理一次。
	HistoryRetention = 30 * 24 * time.Hour
	// HistoryDefaultDays 是接口未传 days 时的默认查询范围。
	HistoryDefaultDays = 30
	// HistoryMaxDays 是接口允许的最大查询范围。
	HistoryMaxDays = 90
)

// QuotaHistoryWindow 是写入 WindowsJSON 的额度窗口快照（只保留趋势需要的字段）。
type QuotaHistoryWindow struct {
	Key     string  `json:"key"`
	Label   string  `json:"label"`
	Percent float64 `json:"percent"`
	Status  string  `json:"status"`
	ResetAt string  `json:"resetAt"`
}

// QuotaHistory 按「账号 + 小时桶」保存一条额度快照。
// 同一小时内重复查询只更新这条记录，不追加新行。
type QuotaHistory struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	AccountID   uint      `json:"accountId" gorm:"uniqueIndex:idx_quota_history_account_hour,priority:1"`
	CapturedAt  time.Time `json:"capturedAt" gorm:"uniqueIndex:idx_quota_history_account_hour,priority:2"`
	Status      string    `json:"status"`
	MaxPercent  float64   `json:"maxPercent"`
	WindowsJSON string    `json:"windowsJson"`
	CreatedAt   time.Time `json:"createdAt"`
}

// QuotaHistoryPoint 是返回给前端的单条历史，WindowsJSON 已在 Go 侧解析。
type QuotaHistoryPoint struct {
	CapturedAt time.Time            `json:"capturedAt"`
	Status     string               `json:"status"`
	MaxPercent float64              `json:"maxPercent"`
	Windows    []QuotaHistoryWindow `json:"windows"`
}

// historyWriteMu 序列化历史写入，避免 SQLite 并发写锁冲突。
var historyWriteMu sync.Mutex

// RecordQuotaHistory 把成功且有额度窗口的快照写入小时桶历史。
// stale / error / 无窗口的快照直接跳过；余额是本地化文本，没有稳定数值，
// 因此不写入历史，更不去解析文本猜数字。
func RecordQuotaHistory(snaps []*Snapshot, at time.Time) error {
	g := db.DB()
	if g == nil || len(snaps) == 0 {
		return nil
	}
	hour := at.UTC().Truncate(time.Hour)
	rows := make([]QuotaHistory, 0, len(snaps))
	for _, snap := range snaps {
		if row, ok := buildHistoryRow(snap, hour); ok {
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return nil
	}

	historyWriteMu.Lock()
	defer historyWriteMu.Unlock()

	// 整批在一个事务里 upsert，避免逐行提交带来的多次 fsync 与写锁竞争。
	// 同一小时重复写入时保留本小时的峰值：max_percent 取较大者，
	// status / windows_json 跟随产生峰值的那次快照。
	return g.Transaction(func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "account_id"}, {Name: "captured_at"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"max_percent": gorm.Expr("MAX(max_percent, excluded.max_percent)"),
				"status": gorm.Expr(
					"CASE WHEN excluded.max_percent >= max_percent THEN excluded.status ELSE status END",
				),
				"windows_json": gorm.Expr(
					"CASE WHEN excluded.max_percent >= max_percent THEN excluded.windows_json ELSE windows_json END",
				),
			}),
		}).Create(&rows).Error
	})
}

// buildHistoryRow 把一条快照转换成历史行；不满足记录条件时返回 false。
func buildHistoryRow(snap *Snapshot, hour time.Time) (QuotaHistory, bool) {
	if snap == nil || snap.AccountID == 0 || snap.Error != "" || snap.Stale || len(snap.Windows) == 0 {
		return QuotaHistory{}, false
	}
	windows := make([]QuotaHistoryWindow, 0, len(snap.Windows))
	maxPercent := 0.0
	for i, win := range snap.Windows {
		windows = append(windows, QuotaHistoryWindow{
			Key:     win.Key,
			Label:   win.Label.String(),
			Percent: win.Percent,
			Status:  normalizeStatus(win.Status, win.Percent),
			ResetAt: win.ResetAt,
		})
		if i == 0 || win.Percent > maxPercent {
			maxPercent = win.Percent
		}
	}
	raw, err := json.Marshal(windows)
	if err != nil {
		return QuotaHistory{}, false
	}
	// 状态按本次峰值重算：部分 provider 的 snap.Status 仍是 ok，
	// 但窗口已经 warning / exceeded，直接沿用会出现状态与 maxPercent 矛盾。
	status := normalizeStatus(strings.ToLower(strings.TrimSpace(snap.Status)), maxPercent)
	return QuotaHistory{
		AccountID:   snap.AccountID,
		CapturedAt:  hour,
		Status:      status,
		MaxPercent:  maxPercent,
		WindowsJSON: string(raw),
	}, true
}

// ListQuotaHistory 返回某账号最近 days 天的历史，按时间升序排列。
// days 超出范围时收敛到 1..HistoryMaxDays，未传按 HistoryDefaultDays。
func ListQuotaHistory(accountID uint, days int, at time.Time) ([]QuotaHistoryPoint, error) {
	out := []QuotaHistoryPoint{}
	g := db.DB()
	if g == nil || accountID == 0 {
		return out, nil
	}
	if days <= 0 {
		days = HistoryDefaultDays
	}
	if days > HistoryMaxDays {
		days = HistoryMaxDays
	}
	since := at.Add(-time.Duration(days) * 24 * time.Hour).UTC()

	var rows []QuotaHistory
	if err := g.Where("account_id = ? AND captured_at >= ?", accountID, since).
		Order("captured_at asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		point := QuotaHistoryPoint{
			CapturedAt: row.CapturedAt,
			Status:     row.Status,
			MaxPercent: row.MaxPercent,
			Windows:    []QuotaHistoryWindow{},
		}
		if strings.TrimSpace(row.WindowsJSON) != "" {
			if err := json.Unmarshal([]byte(row.WindowsJSON), &point.Windows); err != nil {
				logging.Warn("解析额度历史窗口失败：account=%d err=%v", row.AccountID, err)
				point.Windows = []QuotaHistoryWindow{}
			}
		}
		out = append(out, point)
	}
	return out, nil
}

// PruneQuotaHistory 删除超过保留期的历史，返回删除行数。
// 与历史写入共用一把锁，避免清理与 upsert 在 SQLite 上争抢写锁。
func PruneQuotaHistory(at time.Time, retention time.Duration) (int64, error) {
	g := db.DB()
	if g == nil {
		return 0, nil
	}
	if retention <= 0 {
		retention = HistoryRetention
	}

	historyWriteMu.Lock()
	defer historyWriteMu.Unlock()

	res := g.Where("captured_at < ?", at.Add(-retention).UTC()).Delete(&QuotaHistory{})
	return res.RowsAffected, res.Error
}
