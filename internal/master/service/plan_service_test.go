package service

import (
	"context"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupPlanTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "plan_service_test.db")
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

func TestPlanService_CRUD_And_Push(t *testing.T) {
	db := setupPlanTestDB(t)
	ctx := context.Background()
	svc := DefaultPlanService

	// 1. 测试创建验证：空名称失败
	_, err := svc.CreatePlan(ctx, PlanSaveRequest{
		Name: "   ",
	})
	if err != ErrPlanNameEmpty {
		t.Fatalf("expected ErrPlanNameEmpty, got %v", err)
	}

	// 2. 成功创建 Plan 1
	traf1 := int64(100 * 1024 * 1024 * 1024)
	mult1 := 1
	gid1 := int64(2)
	p1, err := svc.CreatePlan(ctx, PlanSaveRequest{
		Name:     "Basic Plan",
		Price:    19.99,
		Traffic:  &traf1,
		Multiple: &mult1,
		GroupID:  &gid1,
	})
	if err != nil {
		t.Fatalf("CreatePlan 1 failed: %v", err)
	}
	if p1.Price != "19.99" || p1.ShowOrder != 1 || p1.GroupID != 2 {
		t.Fatalf("unexpected p1 fields: %+v", p1)
	}

	// 3. 成功创建 Plan 2
	maxRules2 := 10
	speed2 := int64(100000000)
	p2, err := svc.CreatePlan(ctx, PlanSaveRequest{
		Name:       "Pro Plan",
		Price:      "59.00",
		MaxRules:   &maxRules2,
		SpeedLimit: &speed2,
	})
	if err != nil {
		t.Fatalf("CreatePlan 2 failed: %v", err)
	}
	if p2.ShowOrder != 2 {
		t.Fatalf("expected p2.ShowOrder=2, got %d", p2.ShowOrder)
	}

	// 4. 列表查询
	plans, err := svc.ListPlans(ctx)
	if err != nil {
		t.Fatalf("ListPlans failed: %v", err)
	}
	if len(plans) != 2 {
		t.Fatalf("expected 2 plans, got %d", len(plans))
	}

	// 5. 更新套餐
	speedUp := int64(50000000)
	rulesUp := 5
	updatedP1, err := svc.UpdatePlan(ctx, int(p1.ID), PlanSaveRequest{
		Name:        "Basic Plan Plus",
		Price:       25.50,
		SpeedLimit:  &speedUp,
		MaxRules:    &rulesUp,
	})
	if err != nil {
		t.Fatalf("UpdatePlan failed: %v", err)
	}
	if updatedP1.Name != "Basic Plan Plus" || updatedP1.Price != "25.50" || updatedP1.MaxRules != 5 {
		t.Fatalf("unexpected updated fields: %+v", updatedP1)
	}

	// 6. 测试 PushPlanToHolders
	// 创建 2 个持有 Plan 1 的测试用户
	user1 := model.User{
		Username:      "holder1",
		PlanID:        int64(p1.ID),
		TrafficEnable: 1000,
		MaxRules:      1,
		GroupID:       1,
	}
	user2 := model.User{
		Username:      "holder2",
		PlanID:        int64(p1.ID),
		TrafficEnable: 2000,
		MaxRules:      1,
		GroupID:       1,
	}
	if err := db.Create(&user1).Error; err != nil {
		t.Fatalf("failed to create holder1: %v", err)
	}
	if err := db.Create(&user2).Error; err != nil {
		t.Fatalf("failed to create holder2: %v", err)
	}

	// 执行推送到持有者
	err = svc.PushPlanToHolders(ctx, int(p1.ID), true, true, true, true)
	if err != nil {
		t.Fatalf("PushPlanToHolders failed: %v", err)
	}

	var reloadedUser1 model.User
	db.First(&reloadedUser1, user1.ID)
	if reloadedUser1.MaxRules != 5 || reloadedUser1.GroupID != 2 || reloadedUser1.SpeedLimit != 50000000 {
		t.Fatalf("pushed values did not match: MaxRules=%d, GroupID=%d, SpeedLimit=%d",
			reloadedUser1.MaxRules, reloadedUser1.GroupID, reloadedUser1.SpeedLimit)
	}

	// 7. 删除套餐
	err = svc.DeletePlans(ctx, []uint{p1.ID, p2.ID})
	if err != nil {
		t.Fatalf("DeletePlans failed: %v", err)
	}
	remaining, err := svc.ListPlans(ctx)
	if err != nil {
		t.Fatalf("ListPlans after delete failed: %v", err)
	}
	if len(remaining) != 0 {
		t.Fatalf("expected 0 plans after deletion, got %d", len(remaining))
	}
}
