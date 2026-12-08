package service

import (
	"context"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupForwardRuleTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "forward_rule_service_test.db")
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

func TestForwardRuleService_CheckRuleQuota(t *testing.T) {
	db := setupForwardRuleTestDB(t)
	ctx := context.Background()
	svc := DefaultForwardRuleService

	// 1. 普通用户配额为 2
	normalUser := &model.User{
		Username: "user1",
		Admin:    false,
		MaxRules: 2,
	}
	if err := db.Create(normalUser).Error; err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	// 规则数为 0 时检查通过
	if err := svc.CheckRuleQuota(ctx, int64(normalUser.ID), 1); err != nil {
		t.Fatalf("expected quota check pass for 0 rules, got: %v", err)
	}

	// 插入 2 条规则达到配额上限
	r1 := &model.ForwardRule{UID: int64(normalUser.ID), Name: "r1", ListenPort: 10001}
	r2 := &model.ForwardRule{UID: int64(normalUser.ID), Name: "r2", ListenPort: 10002}
	db.Create(r1)
	db.Create(r2)

	// 再次检查配额，必须拦截
	if err := svc.CheckRuleQuota(ctx, int64(normalUser.ID), 1); err == nil {
		t.Fatalf("expected quota exceeded error, got nil")
	}
}

func TestForwardRuleService_ValidateSingleTunnelAccess(t *testing.T) {
	db := setupForwardRuleTestDB(t)
	ctx := context.Background()
	svc := DefaultForwardRuleService

	userA := &model.User{Username: "user_a", Admin: false}
	userB := &model.User{Username: "user_b", Admin: false}
	admin := &model.User{Username: "admin_user", Admin: true}
	db.Create(userA)
	db.Create(userB)
	db.Create(admin)

	// 单端出口属于 User A
	tunnelA := &model.DeviceGroup{
		Name: "Tunnel-A",
		Type: model.DGTypeOutboundByUser,
		UID:  int64(userA.ID),
	}
	db.Create(tunnelA)

	// User A 访问自己的单端隧道 -> 成功
	if err := svc.ValidateSingleTunnelAccess(ctx, userA, int64(userA.ID), 0, int64(tunnelA.ID)); err != nil {
		t.Fatalf("user A should access own single tunnel, got: %v", err)
	}

	// User B 跨租户访问 User A 的单端隧道 -> 必须被拒绝拦截
	if err := svc.ValidateSingleTunnelAccess(ctx, userB, int64(userB.ID), 0, int64(tunnelA.ID)); err == nil {
		t.Fatalf("expected cross tenant access forbidden error for user B, got nil")
	}

	// 管理员可以访问任何单端隧道 -> 成功
	if err := svc.ValidateSingleTunnelAccess(ctx, admin, int64(admin.ID), 0, int64(tunnelA.ID)); err != nil {
		t.Fatalf("admin should access any single tunnel, got: %v", err)
	}
}

func TestForwardRuleService_CreateAndUpdateRule(t *testing.T) {
	db := setupForwardRuleTestDB(t)
	ctx := context.Background()
	svc := DefaultForwardRuleService

	user := &model.User{
		Username: "test_forward_user",
		Admin:    false,
		PlanID:   1,
	}
	db.Create(user)
	plan := &model.Plan{
		Name:     "Pro Plan",
		MaxRules: 10,
	}
	db.Create(plan)

	// 创建一个入口设备组和一个出口设备组
	inGroup := &model.DeviceGroup{
		Name:      "EntryGroup",
		Type:      model.DGTypeInbound,
		PortRange: "20000-20002",
	}
	db.Create(inGroup)
	outGroup := &model.DeviceGroup{
		Name: "ExitGroup",
		Type: model.DGTypeOutboundBySite,
	}
	db.Create(outGroup)

	// 1. 创建第一条规则，自动分配端口
	req1 := ForwardRuleSaveRequest{
		Name:           "Rule-1",
		DeviceGroupIn:  int64(inGroup.ID),
		DeviceGroupOut: new(int64(outGroup.ID)),
		TargetHost:     "1.1.1.1",
		TargetPort:     80,
	}
	rule1, err := svc.CreateRule(ctx, user, int64(user.ID), 0, req1)
	if err != nil {
		t.Fatalf("CreateRule 1 failed: %v", err)
	}
	if rule1.ListenPort != 20000 {
		t.Fatalf("expected port 20000, got %d", rule1.ListenPort)
	}

	// 2. 创建第二条规则，自动分配下一个可用端口
	req2 := ForwardRuleSaveRequest{
		Name:           "Rule-2",
		DeviceGroupIn:  int64(inGroup.ID),
		DeviceGroupOut: new(int64(outGroup.ID)),
		TargetHost:     "2.2.2.2",
		TargetPort:     443,
	}
	rule2, err := svc.CreateRule(ctx, user, int64(user.ID), 0, req2)
	if err != nil {
		t.Fatalf("CreateRule 2 failed: %v", err)
	}
	if rule2.ListenPort != 20001 {
		t.Fatalf("expected port 20001, got %d", rule2.ListenPort)
	}

	// 3. 更新 Rule-1
	updateReq := ForwardRuleSaveRequest{
		Name:       "Rule-1-Updated",
		TargetHost: "1.1.1.2",
		TargetPort: 8080,
	}
	updatedRule, err := svc.UpdateRule(ctx, user, int(rule1.ID), updateReq)
	if err != nil {
		t.Fatalf("UpdateRule failed: %v", err)
	}
	if updatedRule.Name != "Rule-1-Updated" {
		t.Fatalf("expected updated name, got %s", updatedRule.Name)
	}

	// 4. 重置流量
	db.Model(&model.ForwardRule{}).Where("id = ?", rule1.ID).Update("traffic_used", 1048576)
	if err := svc.ResetTraffic(ctx, user, int64(user.ID), []uint{rule1.ID}); err != nil {
		t.Fatalf("ResetTraffic failed: %v", err)
	}
	var reloaded model.ForwardRule
	db.First(&reloaded, rule1.ID)
	if reloaded.TrafficUsed != 0 {
		t.Fatalf("expected traffic 0, got %d", reloaded.TrafficUsed)
	}

	// 5. 删除规则
	if err := svc.DeleteRules(ctx, user, uint64(user.ID), []int{int(rule1.ID), int(rule2.ID)}); err != nil {
		t.Fatalf("DeleteRules failed: %v", err)
	}
	var remainingCount int64
	db.Model(&model.ForwardRule{}).Count(&remainingCount)
	if remainingCount != 0 {
		t.Fatalf("expected 0 rules remaining, got %d", remainingCount)
	}
}
