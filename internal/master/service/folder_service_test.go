package service

import (
	"context"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupFolderTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "folder_service_test.db")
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
	model.DB = db
	return db
}

func TestForwardRuleFolderService(t *testing.T) {
	db := setupFolderTestDB(t)
	ctx := context.Background()
	svc := DefaultForwardRuleService

	user := &model.User{Username: "test_folder_user", Admin: false}
	db.Create(user)
	targetUID := int64(user.ID)

	// 1. 创建规则文件夹
	if err := svc.SaveRuleFolder(ctx, user, targetUID, 0, "My Folder A"); err != nil {
		t.Fatalf("SaveRuleFolder failed: %v", err)
	}

	folders, unclassified, err := svc.ListRuleFolders(ctx, targetUID)
	if err != nil {
		t.Fatalf("ListRuleFolders failed: %v", err)
	}
	if len(folders) != 1 {
		t.Fatalf("expected 1 folder, got %d", len(folders))
	}
	if folders[0].Name != "My Folder A" {
		t.Fatalf("expected folder name 'My Folder A', got %s", folders[0].Name)
	}
	if unclassified != 0 {
		t.Fatalf("expected 0 unclassified, got %d", unclassified)
	}

	folderID := folders[0].ID

	// 2. 创建 2 条转发规则并绑定
	r1 := model.ForwardRule{UID: targetUID, Name: "Rule 1", ListenPort: 10001, Status: "normal"}
	r2 := model.ForwardRule{UID: targetUID, Name: "Rule 2", ListenPort: 10002, Status: "normal"}
	db.Create(&r1)
	db.Create(&r2)

	// 绑定 r1 到 folderID
	if err := svc.BindRulesToFolder(ctx, user, targetUID, folderID, []uint{r1.ID}); err != nil {
		t.Fatalf("BindRulesToFolder failed: %v", err)
	}

	folders, unclassified, err = svc.ListRuleFolders(ctx, targetUID)
	if err != nil {
		t.Fatalf("ListRuleFolders after bind failed: %v", err)
	}
	if folders[0].ItemCount != 1 {
		t.Fatalf("expected folder item_count 1, got %d", folders[0].ItemCount)
	}
	if unclassified != 1 {
		t.Fatalf("expected 1 unclassified, got %d", unclassified)
	}

	// 3. 重命名文件夹
	if err := svc.SaveRuleFolder(ctx, user, targetUID, folderID, "Renamed Folder"); err != nil {
		t.Fatalf("SaveRuleFolder rename failed: %v", err)
	}
	folders, _, _ = svc.ListRuleFolders(ctx, targetUID)
	if folders[0].Name != "Renamed Folder" {
		t.Fatalf("expected folder name 'Renamed Folder', got %s", folders[0].Name)
	}

	// 4. 删除文件夹
	if err := svc.DeleteRuleFolders(ctx, user, targetUID, []uint{folderID}); err != nil {
		t.Fatalf("DeleteRuleFolders failed: %v", err)
	}
	folders, unclassified, _ = svc.ListRuleFolders(ctx, targetUID)
	if len(folders) != 0 {
		t.Fatalf("expected 0 folders after delete, got %d", len(folders))
	}
	if unclassified != 2 {
		t.Fatalf("expected 2 unclassified after folder delete, got %d", unclassified)
	}
}

func TestDeviceGroupFolderService(t *testing.T) {
	db := setupFolderTestDB(t)
	ctx := context.Background()
	svc := DefaultDeviceGroupService

	// 1. 创建设备组文件夹
	if err := svc.SaveGroupFolder(ctx, 0, "BGP Edge Nodes"); err != nil {
		t.Fatalf("SaveGroupFolder failed: %v", err)
	}

	folders, unclassified, err := svc.ListGroupFolders(ctx)
	if err != nil {
		t.Fatalf("ListGroupFolders failed: %v", err)
	}
	if len(folders) != 1 {
		t.Fatalf("expected 1 group folder, got %d", len(folders))
	}
	if folders[0].Name != "BGP Edge Nodes" {
		t.Fatalf("expected name 'BGP Edge Nodes', got %s", folders[0].Name)
	}
	folderID := folders[0].ID

	// 2. 创建设备组并绑定
	dg1 := model.DeviceGroup{Name: "Node 1", Token: "tok-1", Type: model.DGTypeInbound}
	dg2 := model.DeviceGroup{Name: "Node 2", Token: "tok-2", Type: model.DGTypeInbound}
	db.Create(&dg1)
	db.Create(&dg2)

	if err := svc.BindGroupsToFolder(ctx, folderID, []uint{dg1.ID}); err != nil {
		t.Fatalf("BindGroupsToFolder failed: %v", err)
	}

	folders, unclassified, err = svc.ListGroupFolders(ctx)
	if err != nil {
		t.Fatalf("ListGroupFolders after bind failed: %v", err)
	}
	if folders[0].ItemCount != 1 {
		t.Fatalf("expected item_count 1, got %d", folders[0].ItemCount)
	}
	if unclassified != 1 {
		t.Fatalf("expected 1 unclassified, got %d", unclassified)
	}

	// 3. 删除设备组文件夹
	if err := svc.DeleteGroupFolders(ctx, []uint{folderID}); err != nil {
		t.Fatalf("DeleteGroupFolders failed: %v", err)
	}
	folders, unclassified, _ = svc.ListGroupFolders(ctx)
	if len(folders) != 0 {
		t.Fatalf("expected 0 folders after delete, got %d", len(folders))
	}
	if unclassified != 2 {
		t.Fatalf("expected 2 unclassified, got %d", unclassified)
	}
}
