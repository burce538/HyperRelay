package service

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupDeviceGroupTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "device_group_service_test.db")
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

func TestDeviceGroupService_CreateAndUpdate(t *testing.T) {
	db := setupDeviceGroupTestDB(t)
	ctx := context.Background()
	svc := DefaultDeviceGroupService

	admin := &model.User{Username: "admin_dg", Admin: true}
	user := &model.User{Username: "user_dg", Admin: false}
	db.Create(admin)
	db.Create(user)

	// 1. 管理员创建设备组
	group := &model.DeviceGroup{
		Name:      "Inbound-Node-1",
		Type:      model.DGTypeInbound,
		PortRange: "10000-20000",
		Ratio:     "1.50",
	}
	created, err := svc.CreateDeviceGroup(ctx, admin, group, 0, false)
	if err != nil {
		t.Fatalf("CreateDeviceGroup admin failed: %v", err)
	}
	if created.Token == "" {
		t.Fatalf("expected non-empty token")
	}
	if created.Config != "{}" {
		t.Fatalf("expected default config '{}', got %s", created.Config)
	}

	// 2. 空名称创建校验
	emptyGroup := &model.DeviceGroup{Name: "   "}
	if _, err := svc.CreateDeviceGroup(ctx, admin, emptyGroup, 0, false); err != ErrDeviceGroupNameEmpty {
		t.Fatalf("expected ErrDeviceGroupNameEmpty, got %v", err)
	}

	// 3. 用户创建单端隧道
	singleTunnel := &model.DeviceGroup{
		Name: "My-Private-Exit",
	}
	userCreated, err := svc.CreateDeviceGroup(ctx, user, singleTunnel, 12, true)
	if err != nil {
		t.Fatalf("CreateDeviceGroup user failed: %v", err)
	}
	if userCreated.UID != int64(user.ID) {
		t.Fatalf("expected UID %d, got %d", user.ID, userCreated.UID)
	}
	if userCreated.Type != model.DGTypeOutboundByUser {
		t.Fatalf("expected single outbound type, got %s", userCreated.Type)
	}

	// 验证文件夹关联表记录
	var folderRel model.DeviceGroupFolderRel
	if err := db.Where("dg_id = ? AND folder_id = ?", userCreated.ID, 12).First(&folderRel).Error; err != nil {
		t.Fatalf("expected folder rel created: %v", err)
	}

	// 4. 更新设备组
	nameRenamed := "Inbound-Node-1-Renamed"
	allowedOutStr := "1,2"
	updates := DeviceGroupUpdateRequest{
		Name:       &nameRenamed,
		Ratio:      "2.00",
		AllowedOut: &allowedOutStr,
	}
	updated, err := svc.UpdateDeviceGroup(ctx, admin, int(created.ID), updates)
	if err != nil {
		t.Fatalf("UpdateDeviceGroup failed: %v", err)
	}
	if updated.Name != "Inbound-Node-1-Renamed" || updated.Ratio != "2.00" {
		t.Fatalf("unexpected updated fields: %+v", updated)
	}

	// 5. 普通用户越权修改管理员设备组 -> 被拒绝
	if _, err := svc.UpdateDeviceGroup(ctx, user, int(created.ID), updates); err != ErrDeviceGroupUnauthorized {
		t.Fatalf("expected ErrDeviceGroupUnauthorized, got %v", err)
	}
}

func TestDeviceGroupService_SingleTunnelPolicy(t *testing.T) {
	db := setupDeviceGroupTestDB(t)
	ctx := context.Background()
	config := DefaultConfigService
	DefaultConfigService = &configService{cache: make(map[string]string)}
	t.Cleanup(func() { DefaultConfigService = config })
	user := model.User{Username: "single_tunnel_policy"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	// Older frontends omitted false values from the persisted settings.
	if err := DefaultConfigService.PutKV(ctx, "site_info", []byte(`{"title":"Site"}`)); err != nil {
		t.Fatal(err)
	}
	group := &model.DeviceGroup{Name: "restricted tunnel"}
	if _, err := DefaultDeviceGroupService.CreateDeviceGroup(ctx, &user, group, 0, true); err != ErrSingleTunnelDisabled {
		t.Fatalf("expected disabled single tunnel, got %v", err)
	}
	user.AllowDevice = true
	if _, err := DefaultDeviceGroupService.CreateDeviceGroup(ctx, &user, group, 0, true); err != nil {
		t.Fatalf("explicit user permission should allow the tunnel: %v", err)
	}
}

func TestDeviceGroupService_ResetTokenAndTraffic(t *testing.T) {
	db := setupDeviceGroupTestDB(t)
	ctx := context.Background()
	svc := DefaultDeviceGroupService

	admin := &model.User{Username: "admin_reset", Admin: true}
	user := &model.User{Username: "user_reset", Admin: false}
	db.Create(admin)
	db.Create(user)

	group := &model.DeviceGroup{
		Name:        "Test-Reset-Group",
		Type:        model.DGTypeInbound,
		Token:       "old-token-123456",
		TrafficUsed: 104857600,
	}
	db.Create(group)

	// 普通用户重置管理员节点 Token 失败
	if _, err := svc.ResetToken(ctx, user, int(group.ID)); err != ErrDeviceGroupUnauthorized {
		t.Fatalf("expected ErrDeviceGroupUnauthorized, got %v", err)
	}

	// 管理员重置 Token 成功
	newToken, err := svc.ResetToken(ctx, admin, int(group.ID))
	if err != nil {
		t.Fatalf("ResetToken failed: %v", err)
	}
	if newToken == "old-token-123456" || newToken == "" {
		t.Fatalf("expected new token, got %s", newToken)
	}

	// 重置流量
	if err := svc.ResetTraffic(ctx, admin, []uint{group.ID}); err != nil {
		t.Fatalf("ResetTraffic failed: %v", err)
	}
	var reloaded model.DeviceGroup
	db.First(&reloaded, group.ID)
	if reloaded.TrafficUsed != 0 {
		t.Fatalf("expected traffic 0, got %d", reloaded.TrafficUsed)
	}

	// 删除设备组
	if err := svc.DeleteDeviceGroups(ctx, admin, []uint{group.ID}); err != nil {
		t.Fatalf("DeleteDeviceGroups failed: %v", err)
	}
	var count int64
	db.Model(&model.DeviceGroup{}).Where("id = ?", group.ID).Count(&count)
	if count != 0 {
		t.Fatalf("expected group deleted, count = %d", count)
	}
}

func TestDeviceGroupService_ListDeviceGroups(t *testing.T) {
	db := setupDeviceGroupTestDB(t)
	ctx := context.Background()
	svc := DefaultDeviceGroupService

	admin := &model.User{Username: "admin_list", Admin: true, GroupID: 1}
	userA := &model.User{Username: "user_a", Admin: false, GroupID: 1}
	userB := &model.User{Username: "user_b", Admin: false, GroupID: 2}
	db.Create(admin)
	db.Create(userA)
	db.Create(userB)

	// 1. 公共入口节点 (对所有组可见)
	dg1 := &model.DeviceGroup{
		Name:      "Public? Inbound",
		Type:      model.DGTypeInbound,
		UID:       int64(admin.ID),
		Token:     "tok-1",
		Config:    `{"direct_policy":1,"outbound_config":"socks5://fixture@localhost:1080","internal_secret":"private"}`,
		ShowOrder: 1,
	}
	// 2. 隐藏节点 (hide_status = 2)
	dg2 := &model.DeviceGroup{
		Name:       "Secret Node",
		Type:       model.DGTypeInbound,
		HideStatus: 2,
		Token:      "tok-2",
		ShowOrder:  2,
	}
	// 3. 用户组 2 专属出口 (enable_for_gid = "2")
	dg3 := &model.DeviceGroup{
		Name:         "VIP Group 2 Outbound",
		Type:         model.DGTypeOutboundBySite,
		EnableForGID: "2",
		Token:        "tok-3",
		ShowOrder:    3,
	}
	// 4. 用户 A 的私有单端隧道
	dg4 := &model.DeviceGroup{
		Name:      "User A Private Exit",
		Type:      model.DGTypeOutboundByUser,
		UID:       int64(userA.ID),
		Token:     "tok-4",
		Config:    `{"outbound_config":"socks5://owner@localhost:1080"}`,
		ShowOrder: 4,
	}

	db.Create(dg1)
	db.Create(dg2)
	db.Create(dg3)
	db.Create(dg4)

	// A. 管理员查询：所有节点均可见 (4 个)
	adminList, err := svc.ListDeviceGroups(ctx, DeviceGroupListOption{
		CurrentUser: admin,
		IsUserQuery: false,
	})
	if err != nil {
		t.Fatalf("Admin ListDeviceGroups failed: %v", err)
	}
	if len(adminList) != 4 {
		t.Fatalf("expected admin to see 4 nodes, got %d", len(adminList))
	}
	if adminList[0].Name != dg1.Name || adminList[0].Token != dg1.Token || adminList[0].Config != dg1.Config {
		t.Fatal("admin view lost the original name or private configuration")
	}

	// B. 用户 A 查询：
	// - 公共入口 dg1: 可见
	// - 隐藏 dg2: 不可见
	// - 组2专属 dg3: 不可见 (用户A是组1)
	// - 自己单端出口 dg4: 可见
	// 预期可见 2 个 (dg1, dg4)
	userAList, err := svc.ListDeviceGroups(ctx, DeviceGroupListOption{
		CurrentUser: userA,
		IsUserQuery: true,
	})
	if err != nil {
		t.Fatalf("User A ListDeviceGroups failed: %v", err)
	}
	if len(userAList) != 2 {
		t.Fatalf("expected user A to see 2 nodes, got %d", len(userAList))
	}
	var visibleConfig map[string]json.RawMessage
	if err := json.Unmarshal([]byte(userAList[0].Config), &visibleConfig); err != nil {
		t.Fatal(err)
	}
	if userAList[0].Token != "" || userAList[0].Name != dg1.Name || len(visibleConfig) != 1 || string(visibleConfig["direct_policy"]) != "1" {
		t.Fatal("shared device view leaked private fields or lost routing metadata")
	}
	if userAList[1].Token != dg4.Token || userAList[1].Config != dg4.Config {
		t.Fatal("owner view lost private tunnel configuration")
	}

	// C. 用户 B 查询：
	// - 公共入口 dg1: 可见
	// - 隐藏 dg2: 不可见
	// - 组2专属 dg3: 可见 (用户B是组2)
	// - 用户A私有单端出口 dg4: 不可见 (属于用户A)
	// 预期可见 2 个 (dg1, dg3)
	userBList, err := svc.ListDeviceGroups(ctx, DeviceGroupListOption{
		CurrentUser: userB,
		IsUserQuery: true,
	})
	if err != nil {
		t.Fatalf("User B ListDeviceGroups failed: %v", err)
	}
	if len(userBList) != 2 {
		t.Fatalf("expected user B to see 2 nodes, got %d", len(userBList))
	}
	if userBList[1].Name != "VIP Group 2 Outbound" {
		t.Fatalf("expected user B second node to be 'VIP Group 2 Outbound', got %s", userBList[1].Name)
	}
	if userBList[1].Token != "" {
		t.Fatal("group visibility granted access to the site node token")
	}
	var stored model.DeviceGroup
	if err := db.First(&stored, dg1.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Name != dg1.Name || stored.Token != dg1.Token || stored.Config != dg1.Config {
		t.Fatal("listing modified the stored device group")
	}
}
