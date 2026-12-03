package quota

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"quotapanel/backend/base/db"
)

// setupHistoryDB 用临时文件数据库替换全局实例，并建好历史表。
func setupHistoryDB(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "database.db")
	g, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	if err := g.AutoMigrate(&Account{}, &QuotaHistory{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	prev := db.DB()
	db.SetDB(g)
	t.Cleanup(func() { db.SetDB(prev) })
}

func historyTestSnapshot(accountID uint, percents ...float64) *Snapshot {
	windows := make([]Window, 0, len(percents))
	for i, p := range percents {
		windows = append(windows, Window{
			Key:     string(rune('a' + i)),
			Label:   Lit("窗口"),
			Percent: p,
			Status:  normalizeStatus("", p),
			ResetAt: "2026-12-05 00:00",
		})
	}
	return &Snapshot{AccountID: accountID, Provider: "deepseek", Status: "ok", Windows: windows}
}

// TestRecordQuotaHistoryUpsertsHourly 同一小时重复写入应更新而非追加，不同小时各自一行。
func TestRecordQuotaHistoryUpsertsHourly(t *testing.T) {
	setupHistoryDB(t)
	base := time.Date(2026, 12, 3, 10, 5, 0, 0, time.UTC)

	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 20, 55)}, base); err != nil {
		t.Fatalf("首次写入失败: %v", err)
	}
	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 30, 80)}, base.Add(20*time.Minute)); err != nil {
		t.Fatalf("同小时更新失败: %v", err)
	}
	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 10, 40)}, base.Add(time.Hour)); err != nil {
		t.Fatalf("下一小时写入失败: %v", err)
	}

	points, err := ListQuotaHistory(1, 30, base.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(points) != 2 {
		t.Fatalf("应只有两条小时记录，实际 %d", len(points))
	}
	if points[0].MaxPercent != 80 {
		t.Fatalf("同一小时应被更新为 80，实际 %v", points[0].MaxPercent)
	}
	if len(points[0].Windows) != 2 || points[0].Windows[0].Percent != 30 || points[0].Windows[1].ResetAt == "" {
		t.Fatalf("窗口明细未正确保存: %#v", points[0].Windows)
	}
	if points[0].CapturedAt.Minute() != 0 || points[0].CapturedAt.Second() != 0 {
		t.Fatalf("应按小时桶保存，实际 %v", points[0].CapturedAt)
	}
	if !points[1].CapturedAt.After(points[0].CapturedAt) {
		t.Fatalf("应按时间升序返回: %v", points)
	}
}

// TestRecordQuotaHistorySkipsStaleAndError 过期 / 失败 / 无窗口的快照都不写入。
func TestRecordQuotaHistorySkipsStaleAndError(t *testing.T) {
	setupHistoryDB(t)
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	stale := historyTestSnapshot(1, 90)
	stale.Stale = true
	failed := historyTestSnapshot(1, 90)
	failed.Error = "HTTP 401"
	noWindow := historyTestSnapshot(1)

	if err := RecordQuotaHistory([]*Snapshot{stale, failed, noWindow}, at); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	points, err := ListQuotaHistory(1, 30, at.Add(time.Hour))
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(points) != 0 {
		t.Fatalf("不应写入 stale / error / 无窗口快照，实际 %d 条", len(points))
	}
}

// TestListQuotaHistoryRangeAndClamp 验证默认 30 天、最大 90 天与账号隔离。
func TestListQuotaHistoryRangeAndClamp(t *testing.T) {
	setupHistoryDB(t)
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 50)}, at.Add(-10*24*time.Hour)); err != nil {
		t.Fatalf("写入旧数据失败: %v", err)
	}
	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 60)}, at.Add(-100*24*time.Hour)); err != nil {
		t.Fatalf("写入超范围数据失败: %v", err)
	}
	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(2, 70)}, at); err != nil {
		t.Fatalf("写入其他账号失败: %v", err)
	}

	points, err := ListQuotaHistory(1, 0, at)
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(points) != 1 || points[0].MaxPercent != 50 {
		t.Fatalf("默认 30 天应只返回近期一条: %#v", points)
	}

	points, err = ListQuotaHistory(1, 500, at)
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(points) != 1 || points[0].MaxPercent != 50 {
		t.Fatalf("超过上限应按 90 天收敛，100 天前的数据不应返回: %#v", points)
	}
}

// TestRecordQuotaHistoryKeepsHourPeak 同一小时内先高后低时保留峰值，不被后来的低值覆盖。
func TestRecordQuotaHistoryKeepsHourPeak(t *testing.T) {
	setupHistoryDB(t)
	base := time.Date(2026, 12, 3, 10, 5, 0, 0, time.UTC)

	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 20, 85)}, base); err != nil {
		t.Fatalf("首次写入失败: %v", err)
	}
	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 10, 30)}, base.Add(30*time.Minute)); err != nil {
		t.Fatalf("同小时低值写入失败: %v", err)
	}

	points, err := ListQuotaHistory(1, 30, base.Add(time.Hour))
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(points) != 1 {
		t.Fatalf("同一小时应只有一条记录，实际 %d", len(points))
	}
	if points[0].MaxPercent != 85 {
		t.Fatalf("峰值应保留 85，实际 %v", points[0].MaxPercent)
	}
	if len(points[0].Windows) != 2 || points[0].Windows[1].Percent != 85 {
		t.Fatalf("窗口明细应保留峰值那次快照: %#v", points[0].Windows)
	}
	if points[0].Status != "warning" {
		t.Fatalf("状态应与峰值一致为 warning，实际 %q", points[0].Status)
	}
}

// TestRecordQuotaHistoryRecomputesStatus snap.Status 仍为 ok 时，状态按峰值重算。
func TestRecordQuotaHistoryRecomputesStatus(t *testing.T) {
	setupHistoryDB(t)
	base := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		percent float64
		want    string
	}{
		{percent: 30, want: "ok"},
		{percent: 85, want: "warning"},
		{percent: 100, want: "exceeded"},
	}
	for i, c := range cases {
		accountID := uint(i + 1)
		snap := historyTestSnapshot(accountID, c.percent)
		snap.Status = "ok"
		at := base.Add(time.Duration(i) * time.Hour)
		if err := RecordQuotaHistory([]*Snapshot{snap}, at); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
		points, err := ListQuotaHistory(accountID, 30, at.Add(time.Hour))
		if err != nil {
			t.Fatalf("读取历史失败: %v", err)
		}
		if len(points) != 1 || points[0].Status != c.want {
			t.Fatalf("percent=%v 状态应重算为 %q: %#v", c.percent, c.want, points)
		}
	}
}

// TestPruneQuotaHistoryWaitsForWriteLock 清理与写入共用 historyWriteMu。
func TestPruneQuotaHistoryWaitsForWriteLock(t *testing.T) {
	setupHistoryDB(t)
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 50)}, at.Add(-31*24*time.Hour)); err != nil {
		t.Fatalf("写入过期数据失败: %v", err)
	}

	historyWriteMu.Lock()
	done := make(chan int64, 1)
	go func() {
		removed, _ := PruneQuotaHistory(at, HistoryRetention)
		done <- removed
	}()

	select {
	case <-done:
		historyWriteMu.Unlock()
		t.Fatal("历史写入锁被占用时 Prune 不应立即执行")
	case <-time.After(50 * time.Millisecond):
	}

	historyWriteMu.Unlock()
	select {
	case removed := <-done:
		if removed != 1 {
			t.Fatalf("应清理 1 条，实际 %d", removed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("释放锁后 Prune 未完成")
	}
}

// TestPruneQuotaHistory 超过保留期的记录被删除，保留期内的记录保留。
func TestPruneQuotaHistory(t *testing.T) {
	setupHistoryDB(t)
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 50)}, at.Add(-31*24*time.Hour)); err != nil {
		t.Fatalf("写入过期数据失败: %v", err)
	}
	if err := RecordQuotaHistory([]*Snapshot{historyTestSnapshot(1, 60)}, at.Add(-time.Hour)); err != nil {
		t.Fatalf("写入近期数据失败: %v", err)
	}

	removed, err := PruneQuotaHistory(at, HistoryRetention)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if removed != 1 {
		t.Fatalf("应清理 1 条，实际 %d", removed)
	}
	points, err := ListQuotaHistory(1, 90, at)
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(points) != 1 || points[0].MaxPercent != 60 {
		t.Fatalf("近期数据应保留: %#v", points)
	}
}
