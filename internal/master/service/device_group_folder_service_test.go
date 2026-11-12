package service

import (
	"context"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupDeviceGroupFolderTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "dg_folder_test.db")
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

func TestDeviceGroupFolderService_CRUD(t *testing.T) {
	setupDeviceGroupFolderTestDB(t)
	ctx := context.Background()
	svc := DefaultDeviceGroupFolderService

	// 1. 创建文件夹
	if err := svc.SaveGroupFolder(ctx, 0, "核心入口组"); err != nil {
		t.Fatalf("SaveGroupFolder failed: %v", err)
	}

	folders, unclassified, err := svc.ListGroupFolders(ctx)
	if err != nil || len(folders) != 1 || folders[0].Name != "核心入口组" {
		t.Fatalf("unexpected ListGroupFolders: %+v, unclassified: %d, err: %v", folders, unclassified, err)
	}

	folderID := folders[0].ID

	// 2. 绑定设备
	if err := svc.BindGroupsToFolder(ctx, folderID, []uint{1, 2}); err != nil {
		t.Fatalf("BindGroupsToFolder failed: %v", err)
	}

	foldersAfterBind, _, _ := svc.ListGroupFolders(ctx)
	if len(foldersAfterBind) != 1 || foldersAfterBind[0].ItemCount != 2 {
		t.Fatalf("expected 2 items bound, got: %+v", foldersAfterBind)
	}

	// 3. 删除文件夹
	if err := svc.DeleteGroupFolders(ctx, []uint{folderID}); err != nil {
		t.Fatalf("DeleteGroupFolders failed: %v", err)
	}

	foldersEmpty, _, _ := svc.ListGroupFolders(ctx)
	if len(foldersEmpty) != 0 {
		t.Fatalf("expected 0 folders after delete, got %d", len(foldersEmpty))
	}
}
