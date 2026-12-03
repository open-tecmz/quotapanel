package db

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	db      *gorm.DB
	dbPath  string
	once    sync.Once
	closeMu sync.Mutex
)

// DB returns the singleton database instance.
// It must be initialized via Init before first use.
func DB() *gorm.DB {
	return db
}

// DSN builds the connection string for a SQLite database file.
// busy_timeout makes concurrent writers wait for the lock instead of failing
// immediately with "database is locked"; journal_mode(WAL) lets readers and
// writers work at the same time. The glebarez/sqlite driver applies every
// _pragma value per connection (see its driver docs).
func DSN(dbFile string) string {
	sep := "?"
	if strings.Contains(dbFile, "?") {
		sep = "&"
	}
	return dbFile + sep + "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
}

// Init initializes the SQLite database at <dataDir>/db/database.db.
// It creates the directory if it does not exist, then opens the database.
// Structure synchronization and versioned migrations are handled separately
// by Migrate (see migrate.go).
func Init(dataDir string) error {
	var initErr error
	once.Do(func() {
		dbDir := filepath.Join(dataDir, "db")
		if err := os.MkdirAll(dbDir, 0755); err != nil {
			initErr = err
			return
		}
		dbPath = filepath.Join(dbDir, "database.db")
		gormDB, err := gorm.Open(sqlite.Open(DSN(dbPath)), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		if err != nil {
			initErr = err
			return
		}
		db = gormDB
	})
	return initErr
}

// Checkpoint merges pending WAL pages into the main database file and truncates
// the WAL. Call it before reading the database file from disk (backup) or before
// the process exits, so no data stays behind in database.db-wal.
func Checkpoint() {
	if db == nil {
		return
	}
	_ = db.Exec("PRAGMA wal_checkpoint(TRUNCATE)").Error
}

// Close checkpoints and closes the underlying database connection so no
// database.db-wal is left for the next process to recover.
// Repeated calls (and calls after a failed / missing Init) are no-ops: the
// second sql.DB.Close returns ErrClosed, which is ignored here.
func Close() {
	closeMu.Lock()
	defer closeMu.Unlock()
	if db == nil {
		return
	}
	Checkpoint()
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

// SetDB 替换全局 DB 实例，主要用于测试注入内存数据库。
func SetDB(gormDB *gorm.DB) {
	db = gormDB
}
