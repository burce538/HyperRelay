package service

import (
	"context"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupUserGroupTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "usergroup_service_test.db")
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
	db.Create(&model.UserGroup{ID: 1, Name: "默认用户组", ShowOrder: 1})
	model.DB = db
	return db
}

func TestUserGroupService_CRUD(t *testing.T) {
	db := setupUserGroupTestDB(t)
	ctx := context.Background()
	svc := DefaultUserGroupService

	// 1. 创建自增用户组
	g1, err := svc.CreateGroup(ctx, nil, "VIP-1")
	if err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if g1.Name != "VIP-1" {
		t.Fatalf("expected name 'VIP-1', got %s", g1.Name)
	}

	// 2. 创建指定 ID 用户组 (ID 88)
	var cid int64 = 88
	g2, err := svc.CreateGroup(ctx, &cid, "VIP-88")
	if err != nil || g2.ID != 88 {
		t.Fatalf("CreateGroup custom ID failed: %v, id=%d", err, g2.ID)
	}

	// 3. 重复 ID 拦截
	if _, err := svc.CreateGroup(ctx, &cid, "Conflict"); err == nil {
		t.Fatalf("expected conflict error for existing group ID, got nil")
	}

	// 4. 更新用户组
	newName := "VIP-1-Renamed"
	if err := svc.UpdateGroup(ctx, int(g1.ID), UserGroupUpdateRequest{Name: &newName}); err != nil {
		t.Fatalf("UpdateGroup failed: %v", err)
	}
	var reloaded model.UserGroup
	db.First(&reloaded, g1.ID)
	if reloaded.Name != "VIP-1-Renamed" {
		t.Fatalf("expected renamed group, got %s", reloaded.Name)
	}

	// 5. 列出用户组
	list, err := svc.ListGroups(ctx)
	if err != nil || len(list) < 2 {
		t.Fatalf("ListGroups failed: %v, len=%d", err, len(list))
	}

	// 6. 删除用户组 (ID 1 默认组受保护，非默认组成功删除)
	if err := svc.DeleteGroups(ctx, []uint{1, g1.ID}); err != nil {
		t.Fatalf("DeleteGroups failed: %v", err)
	}
	var count int64
	db.Model(&model.UserGroup{}).Where("id = ?", g1.ID).Count(&count)
	if count != 0 {
		t.Fatalf("expected group deleted, got count=%d", count)
	}

	var defaultCount int64
	db.Model(&model.UserGroup{}).Where("id = 1").Count(&defaultCount)
	if defaultCount != 1 {
		t.Fatalf("expected default group 1 protected, got count=%d", defaultCount)
	}
}
