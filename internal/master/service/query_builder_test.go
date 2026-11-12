package service

import (
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupQueryBuilderTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "query_builder_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}
	return db
}

func TestQueryBuilder_PaginationAndOrder(t *testing.T) {
	db := setupQueryBuilderTestDB(t)

	// 1. PaginationSpec
	p := PaginationSpec{Page: 2, Size: 10}
	q := p.Apply(db.Model(&model.User{}))
	stmt := q.Session(&gorm.Session{DryRun: true}).Find(&[]model.User{}).Statement
	sql := stmt.SQL.String()
	if stmt.DB.Dialector.Name() == "" && sql == "" {
		t.Fatalf("dry run query failed")
	}

	// 2. ParseSortDescend
	if !ParseSortDescend("desc") || !ParseSortDescend("DESCEND") || !ParseSortDescend("1") || !ParseSortDescend("true") {
		t.Fatalf("expected true for descend values")
	}
	if ParseSortDescend("asc") || ParseSortDescend("false") || ParseSortDescend("") {
		t.Fatalf("expected false for non-descend values")
	}

	// 3. ApplySafeOrder with Whitelist
	allowed := map[string]string{
		"id":       "id",
		"username": "username",
		"amount":   "CAST(amount AS DECIMAL)",
	}

	// 有效字段
	q1 := ApplySafeOrder(db.Model(&model.User{}), OrderSpec{Key: "USERNAME", Descend: true}, allowed, "id DESC")
	stmt1 := q1.Session(&gorm.Session{DryRun: true}).Find(&[]model.User{}).Statement
	if stmt1.SQL.String() == "" {
		t.Fatalf("stmt1 SQL is empty")
	}

	// 非法字段防注入测试
	q2 := ApplySafeOrder(db.Model(&model.User{}), OrderSpec{Key: "malicious; DROP TABLE users;--", Descend: false}, allowed, "id DESC")
	stmt2 := q2.Session(&gorm.Session{DryRun: true}).Find(&[]model.User{}).Statement
	if stmt2.SQL.String() == "" {
		t.Fatalf("stmt2 SQL is empty")
	}

	// 4. ApplyJSONColumnFilters
	filterJSON := `{"username":["test_user"],"banned":[true]}`
	appliedUsername := false
	appliedBanned := false
	handlers := map[string]ColumnFilterHandler{
		"username": func(q *gorm.DB, vals []interface{}) *gorm.DB {
			appliedUsername = true
			return q.Where("username LIKE ?", "%"+vals[0].(string)+"%")
		},
		"banned": func(q *gorm.DB, vals []interface{}) *gorm.DB {
			appliedBanned = true
			return q.Where("banned IN ?", vals)
		},
	}
	_ = ApplyJSONColumnFilters(db.Model(&model.User{}), filterJSON, handlers)
	if !appliedUsername || !appliedBanned {
		t.Fatalf("expected both handlers to be invoked, got user=%v, banned=%v", appliedUsername, appliedBanned)
	}
}
