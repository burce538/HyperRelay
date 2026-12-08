package service

import (
	"context"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupAffiliateTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "affiliate_service_test.db")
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

func TestAffiliateRateZeroAndInvalidStoredValuePayNothing(t *testing.T) {
	db := setupAffiliateTestDB(t)
	ctx := context.Background()
	inviter := model.User{Username: "bounded_inviter", AffBalance: "0.00"}
	if err := db.Create(&inviter).Error; err != nil {
		t.Fatal(err)
	}
	buyer := model.User{Username: "bounded_buyer", Inviter: int64(inviter.ID)}
	for _, rate := range []string{"0", "10", "-0.1", "NaN"} {
		value := `{"enable":true,"commission_rate":"` + rate + `"}`
		if err := db.Model(&inviter).Update("invite_config", value).Error; err != nil {
			t.Fatal(err)
		}
		if err := DefaultAffiliateService.AwardCommission(ctx, db, &buyer, 200, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.First(&inviter, inviter.ID).Error; err != nil || inviter.AffBalance != "0.00" {
		t.Fatalf("invalid or zero rate changed commission balance: %s (%v)", inviter.AffBalance, err)
	}
	var count int64
	if err := db.Model(&model.AffiliateLog{}).Where("uid = ?", inviter.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("invalid or zero rate created %d commission entries (%v)", count, err)
	}
}

func TestAffiliateService_Config_And_Commission(t *testing.T) {
	db := setupAffiliateTestDB(t)
	ctx := context.Background()
	svc := DefaultAffiliateService

	// 1. 默认配置测试
	cfgDefault := svc.GetUserAffConfig(ctx, nil)
	if !cfgDefault.Enable || cfgDefault.CommissionRate != "0.10" {
		t.Fatalf("unexpected default cfg: %+v", cfgDefault)
	}

	// 2. 用户个性化配置测试
	inviter := model.User{
		Username:     "master_inviter",
		AffBalance:   "0.00",
		InviteConfig: `{"enable":true,"commission_rate":"0.25","cycle":false}`,
	}
	if err := db.Create(&inviter).Error; err != nil {
		t.Fatalf("failed to create inviter: %v", err)
	}

	cfgCustom := svc.GetUserAffConfig(ctx, &inviter)
	if cfgCustom.CommissionRate != "0.25" {
		t.Fatalf("expected rate 0.25, got %s", cfgCustom.CommissionRate)
	}

	// 3. 买家首购返利测试 (25% 返利，订单金额 10000 分即 100 元，应返 25 元)
	buyer := model.User{
		Username: "buyer_alpha",
		Inviter:  int64(inviter.ID),
	}
	if err := db.Create(&buyer).Error; err != nil {
		t.Fatalf("failed to create buyer: %v", err)
	}

	err := svc.AwardCommission(ctx, db, &buyer, 10000, false)
	if err != nil {
		t.Fatalf("AwardCommission failed: %v", err)
	}

	var reloadedInviter model.User
	db.First(&reloadedInviter, inviter.ID)
	if reloadedInviter.AffBalance != "25.00" {
		t.Fatalf("expected aff_balance 25.00, got %s", reloadedInviter.AffBalance)
	}

	// 4. 非循环返利测试 (再次消费不应再次返佣)
	err = svc.AwardCommission(ctx, db, &buyer, 20000, false)
	if err != nil {
		t.Fatalf("second AwardCommission returned error: %v", err)
	}
	db.First(&reloadedInviter, inviter.ID)
	if reloadedInviter.AffBalance != "25.00" {
		t.Fatalf("expected aff_balance to stay 25.00 on non-cycle second buy, got %s", reloadedInviter.AffBalance)
	}

	// 5. 列表查询与用户名映射测试
	inviterUID := int64(inviter.ID)
	logs, total, err := svc.ListAffLogs(ctx, AffLogFilter{
		UID:  &inviterUID,
		Page: 1,
		Size: 10,
	})
	if err != nil {
		t.Fatalf("ListAffLogs failed: %v", err)
	}
	if total != 1 || len(logs) != 1 {
		t.Fatalf("expected 1 log, got total=%d, len=%d", total, len(logs))
	}
	if logs[0].Username != "master_inviter" {
		t.Fatalf("expected mapped username 'master_inviter', got %s", logs[0].Username)
	}

	// 6. 管理员手动记账测试
	err = svc.ManualAccounting(ctx, int64(inviter.ID), 50.00, "测试绩效奖励")
	if err != nil {
		t.Fatalf("ManualAccounting failed: %v", err)
	}
	db.First(&reloadedInviter, inviter.ID)
	if reloadedInviter.AffBalance != "75.00" {
		t.Fatalf("expected aff_balance 75.00 after manual accounting, got %s", reloadedInviter.AffBalance)
	}

	// 7. 删除记录测试
	err = svc.DeleteAffLogs(ctx, []uint{logs[0].ID})
	if err != nil {
		t.Fatalf("DeleteAffLogs failed: %v", err)
	}
	remainingLogs, remainingTotal, _ := svc.ListAffLogs(ctx, AffLogFilter{UID: &inviterUID})
	if remainingTotal != 1 || len(remainingLogs) != 1 { // 之前有 1 条返利 + 1 条手动记账 = 2 条，删了 1 条剩 1 条
		t.Fatalf("expected 1 remaining log, got %d", remainingTotal)
	}
}

func TestAffiliateService_TransferCommissionToBalance(t *testing.T) {
	db := setupAffiliateTestDB(t)
	ctx := context.Background()
	svc := DefaultAffiliateService

	user := model.User{
		Username:   "transfer_tester",
		Balance:    "10.00",
		AffBalance: "50.00",
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	// 1. 正常划转 20 元 (2000 分)
	bal, affBal, err := svc.TransferCommissionToBalance(ctx, user.ID, 2000)
	if err != nil {
		t.Fatalf("TransferCommissionToBalance failed: %v", err)
	}
	if bal != "30.00" || affBal != "30.00" {
		t.Fatalf("expected balance 30.00 and aff_balance 30.00, got %s and %s", bal, affBal)
	}

	// 2. 超额划转拦截
	_, _, err = svc.TransferCommissionToBalance(ctx, user.ID, 4000)
	if err == nil {
		t.Fatalf("expected error when transferring more than commission balance")
	}

	// 3. 非法金额拦截
	_, _, err = svc.TransferCommissionToBalance(ctx, user.ID, 0)
	if err == nil {
		t.Fatalf("expected error on zero amount transfer")
	}
}
