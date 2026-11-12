package model

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

var DB *gorm.DB

// InitDB 根据连接字符串初始化数据库连接并执行迁移
func InitDB(dsn string, debug bool) (*gorm.DB, error) {
	var dialector gorm.Dialector

	cfg := &gorm.Config{
		Logger: databaseLogger(debug, os.Stdout),
	}

	if strings.HasPrefix(dsn, "sqlite3://") || strings.HasPrefix(dsn, "sqlite://") {
		path := strings.TrimPrefix(dsn, "sqlite3://")
		path = strings.TrimPrefix(path, "sqlite://")
		dialector = sqlite.Open(path)
	} else if strings.HasPrefix(dsn, "mysql://") {
		// mysql://user:pass@tcp(host:port)/dbname?charset=utf8mb4&parseTime=True&loc=Local
		mysqlDSN := strings.TrimPrefix(dsn, "mysql://")
		dialector = mysql.Open(mysqlDSN)
	} else {
		// 默认作为本地 sqlite 文件路径处理
		dialector = sqlite.Open(dsn)
	}

	db, err := gorm.Open(dialector, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect db failed: %w", err)
	}
	if db.Dialector.Name() == "sqlite" {
		// SQLite has a single writer. Multiple deferred transactions can each
		// hold a read lock and fail when upgrading it, even with busy_timeout.
		// Serialize this process's transactions before acquiring file locks.
		pool, err := db.DB()
		if err != nil {
			return nil, fmt.Errorf("configure sqlite pool: %w", err)
		}
		pool.SetMaxOpenConns(1)
		pool.SetMaxIdleConns(1)
	}

	if db.Dialector.Name() == "sqlite" {
		file := strings.TrimPrefix(strings.TrimPrefix(dsn, "sqlite3://"), "sqlite://")
		if file != ":memory:" && !strings.HasPrefix(file, "file:") {
			if abs, e := filepath.Abs(file); e == nil {
				db.Statement.Settings.Store("hyperrelay:database-file", abs)
			}
		}
	}
	DB = db
	return db, nil
}

// AutoMigrate 执行所有表结构的自动建表与升级
func AutoMigrate(db *gorm.DB) error {
	for _, m := range AllModels() {
		if err := db.AutoMigrate(m); err != nil {
			return err
		}
	}
	return InstallPlanAdmission(db)
}
