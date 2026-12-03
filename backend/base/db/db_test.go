package db

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestDSNConnectable 验证 DSN 可连接，且 busy_timeout / WAL 已经生效。
func TestDSNConnectable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.db")
	dsn := DSN(path)
	if !strings.Contains(dsn, "busy_timeout(5000)") || !strings.Contains(dsn, "journal_mode(WAL)") {
		t.Fatalf("DSN 缺少连接参数: %s", dsn)
	}

	g, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("使用 DSN 连接失败: %v", err)
	}
	sqlDB, err := g.DB()
	if err != nil {
		t.Fatalf("获取底层连接失败: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	var busyTimeout int
	if err := g.Raw("PRAGMA busy_timeout").Scan(&busyTimeout).Error; err != nil {
		t.Fatalf("读取 busy_timeout 失败: %v", err)
	}
	if busyTimeout != 5000 {
		t.Fatalf("busy_timeout 应为 5000，实际 %d", busyTimeout)
	}

	var journalMode string
	if err := g.Raw("PRAGMA journal_mode").Scan(&journalMode).Error; err != nil {
		t.Fatalf("读取 journal_mode 失败: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode 应为 wal，实际 %s", journalMode)
	}

	if err := g.Exec("CREATE TABLE dsn_probe (id INTEGER PRIMARY KEY, name TEXT)").Error; err != nil {
		t.Fatalf("建表失败: %v", err)
	}
}

// TestCheckpointAndClose 验证退出流程：checkpoint 把 WAL 合并回主库，
// Close 可重复调用（含关闭后再 checkpoint）不 panic，数据不残留且可再次打开。
func TestCheckpointAndClose(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "database.db")

	prev := db
	defer func() { db = prev }()

	g, err := gorm.Open(sqlite.Open(DSN(path)), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	db = g
	if err := g.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY, name TEXT)").Error; err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	if err := g.Exec("INSERT INTO probe (name) VALUES (?)", "kept").Error; err != nil {
		t.Fatalf("写入失败: %v", err)
	}

	Checkpoint()
	Close()
	// 重复关闭与关闭后的 checkpoint 都必须安全（测试会重复调用 shutdown 相关路径）。
	Close()
	Checkpoint()

	if info, err := os.Stat(path + "-wal"); err == nil && info.Size() > 0 {
		t.Fatalf("关闭后 WAL 不应残留数据，实际 %d 字节", info.Size())
	}

	reopened, err := gorm.Open(sqlite.Open(DSN(path)), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("重新打开失败: %v", err)
	}
	reopenedSQL, err := reopened.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer reopenedSQL.Close()
	var count int64
	if err := reopened.Raw("SELECT COUNT(*) FROM probe").Scan(&count).Error; err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if count != 1 {
		t.Fatalf("关闭前写入的数据应保留，实际 %d 行", count)
	}
}

// TestDSNKeepsExistingQuery 已有查询串时用 & 追加，不破坏原参数。
func TestDSNKeepsExistingQuery(t *testing.T) {
	dsn := DSN("file:test.db?_txlock=immediate")
	if !strings.Contains(dsn, "_txlock=immediate&_pragma=busy_timeout(5000)") {
		t.Fatalf("DSN 未正确追加参数: %s", dsn)
	}
}
