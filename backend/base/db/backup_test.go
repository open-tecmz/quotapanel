package db

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestBackupCreatesSnapshotAndSkipsUnchanged 验证备份生成快照，且无变化时不重复备份。
func TestBackupCreatesSnapshotAndSkipsUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.db")
	if err := os.WriteFile(path, []byte("snapshot"), 0o644); err != nil {
		t.Fatal(err)
	}

	backup, err := backupFile(path, 3)
	if err != nil {
		t.Fatalf("备份失败: %v", err)
	}
	if backup == "" {
		t.Fatal("应生成备份文件")
	}
	data, err := os.ReadFile(backup)
	if err != nil || string(data) != "snapshot" {
		t.Fatalf("备份内容不正确: %q %v", data, err)
	}

	if again, err := backupFile(path, 3); err != nil || again != "" {
		t.Fatalf("数据库未变化时不应重复备份: %q %v", again, err)
	}
}

// TestBackupSkipsEmptyDatabase 验证全新空库不做无意义备份。
func TestBackupSkipsEmptyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "database.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := backupFile(path, 3); err != nil || got != "" {
		t.Fatalf("空数据库不应备份: %q %v", got, err)
	}
}

// TestBackupSeesWALOnlyWrites 验证只写 WAL（未 checkpoint）的新数据仍会触发迁移前备份，
// 且备份内容包含最新写入——stat 必须在 checkpoint 之后，否则主库 mtime 未变会被误判为「无变化」。
func TestBackupSeesWALOnlyWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "database.db")

	prev := db
	defer func() { db = prev }()

	g, err := gorm.Open(sqlite.Open(DSN(path)), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	sqlDB, err := g.DB()
	if err != nil {
		t.Fatalf("获取底层连接失败: %v", err)
	}
	defer sqlDB.Close()
	db = g

	if err := g.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY, name TEXT)").Error; err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	if err := g.Exec("INSERT INTO probe (name) VALUES (?)", "first").Error; err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	// 首次备份：此时主库已有内容，应生成快照。
	first, err := backupFile(path, maxBackupFiles)
	if err != nil || first == "" {
		t.Fatalf("首次备份应生成文件: %q %v", first, err)
	}

	// 只写 WAL，不做 checkpoint：主库文件的 mtime 保持不变。
	time.Sleep(20 * time.Millisecond)
	if err := g.Exec("INSERT INTO probe (name) VALUES (?)", "second").Error; err != nil {
		t.Fatalf("WAL 写入失败: %v", err)
	}

	second, err := backupFile(path, maxBackupFiles)
	if err != nil {
		t.Fatalf("备份失败: %v", err)
	}
	if second == "" {
		t.Fatal("只写 WAL 后仍应创建新备份")
	}

	// 备份文件必须包含 WAL 里的第二行，证明复制的是完整快照。
	copyPath := filepath.Join(t.TempDir(), "copy.db")
	data, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	restored, err := gorm.Open(sqlite.Open(DSN(copyPath)), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("打开备份失败: %v", err)
	}
	restoredSQL, err := restored.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer restoredSQL.Close()
	var count int64
	if err := restored.Raw("SELECT COUNT(*) FROM probe").Scan(&count).Error; err != nil {
		t.Fatalf("统计备份行数失败: %v", err)
	}
	if count != 2 {
		t.Fatalf("备份应包含 WAL 中的最新写入，实际 %d 行", count)
	}
}

// TestBackupPrunesOldFiles 验证滚动保留上限。
func TestBackupPrunesOldFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "database.db")
	if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 每次把数据库修改时间前移，强制生成新备份。
	for i := 0; i < 4; i++ {
		future := time.Now().Add(time.Duration(i+1) * time.Minute)
		if err := os.Chtimes(path, future, future); err != nil {
			t.Fatal(err)
		}
		if _, err := backupFile(path, 2); err != nil {
			t.Fatalf("备份失败: %v", err)
		}
	}

	entries, err := os.ReadDir(filepath.Join(dir, backupDirName))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range entries {
		if isBackupFile(e.Name()) {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("应仅保留 2 份备份，实际 %d", count)
	}
}
