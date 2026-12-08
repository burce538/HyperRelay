package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupSubscriptionTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "sub_service_test.db")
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

func TestSubscriptionService_InvitedFirstPurchaseRequiresTelegram(t *testing.T) {
	db := setupSubscriptionTestDB(t)
	create := func(value any) {
		t.Helper()
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&model.KV{Key: "invite_config", Value: `{"enable":true,"force_bind_telegram":true}`})
	inviter := model.User{Username: "purchase_inviter"}
	create(&inviter)
	buyer := model.User{Username: "invited_buyer", Balance: "20.00", Inviter: int64(inviter.ID)}
	create(&buyer)
	plan := model.Plan{Name: "Monthly", Type: "PlanType_Month", Price: "2.00", Traffic: 1024, MaxRules: 2}
	create(&plan)
	for _, orderNo := range []string{"REDEEM_previous", "RENEW_previous"} {
		create(&model.Order{UID: int64(buyer.ID), OrderNo: orderNo, Type: purchaseOrderType, Status: OrderStatusFinished})
	}

	now := time.Now()
	svc := DefaultSubscriptionService
	_, err := svc.ApplySubscription(db, buyer.ID, int64(plan.ID), false, now)
	var rejection SubscriptionRejection
	if !errors.As(err, &rejection) || !strings.Contains(rejection.Error(), "绑定 Telegram") {
		t.Fatalf("expected a binding rejection, got %v", err)
	}
	if err := db.First(&buyer, buyer.ID).Error; err != nil {
		t.Fatal(err)
	}
	if buyer.Balance != "20.00" || buyer.PlanID != 0 || buyer.Expire != 0 || buyer.TrafficEnable != 0 {
		t.Fatalf("rejected purchase changed account: balance %s, plan %d, expiry %d, traffic %d", buyer.Balance, buyer.PlanID, buyer.Expire, buyer.TrafficEnable)
	}
	var orders, commissions int64
	if err := db.Model(&model.Order{}).Where("uid = ?", buyer.ID).Count(&orders).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.AffiliateLog{}).Where("uid = ?", inviter.ID).Count(&commissions).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&inviter, inviter.ID).Error; err != nil {
		t.Fatal(err)
	}
	if orders != 2 || commissions != 0 || inviter.AffBalance != "0.00" {
		t.Fatalf("rejected purchase changed ledgers: orders %d, commissions %d, wallet %s", orders, commissions, inviter.AffBalance)
	}

	if err := db.Model(&buyer).Update("telegram_id", 91812001).Error; err != nil {
		t.Fatal(err)
	}
	paid, err := svc.ApplySubscription(db, buyer.ID, int64(plan.ID), false, now)
	if err != nil || paid.Balance != "18.00" || paid.PlanID != int64(plan.ID) {
		t.Fatalf("bound purchase: balance %s, plan %d, error %v", paid.Balance, paid.PlanID, err)
	}
	if err := db.First(&inviter, inviter.ID).Error; err != nil || inviter.AffBalance != "0.20" {
		t.Fatalf("bound purchase commission: wallet %s, error %v", inviter.AffBalance, err)
	}

	if err := db.Model(&buyer).Update("telegram_id", 0).Error; err != nil {
		t.Fatal(err)
	}
	if paid, err := svc.ApplySubscription(db, buyer.ID, int64(plan.ID), false, now); err != nil || paid.Balance != "16.00" {
		t.Fatalf("later purchase after unbind: balance %s, error %v", paid.Balance, err)
	}
}

func TestSubscriptionService_ApplySubscription_And_Renewal(t *testing.T) {
	db := setupSubscriptionTestDB(t)
	ctx := context.Background()
	svc := DefaultSubscriptionService

	// 1. 创建套餐
	plan := model.Plan{
		Name:     "VIP Monthly",
		Type:     "PlanType_Month",
		Multiple: 1,
		Price:    "30.00",
		Traffic:  200 * 1024 * 1024 * 1024,
		MaxRules: 5,
	}
	if err := db.Create(&plan).Error; err != nil {
		t.Fatalf("failed to create plan: %v", err)
	}

	// 2. 创建用户 (余额 100.00)
	user := model.User{
		Username: "sub_user",
		Balance:  "100.00",
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	now := time.Now()
	// 3. 用户手动订购套餐
	updatedUser, err := svc.ApplySubscription(db, user.ID, int64(plan.ID), false, now)
	if err != nil {
		t.Fatalf("ApplySubscription failed: %v", err)
	}
	if updatedUser.Balance != "70.00" {
		t.Fatalf("expected balance 70.00, got %s", updatedUser.Balance)
	}
	if updatedUser.PlanID != int64(plan.ID) || updatedUser.MaxRules != 5 {
		t.Fatalf("plan fields not applied: plan_id=%d, max_rules=%d", updatedUser.PlanID, updatedUser.MaxRules)
	}

	// 4. 验证订单生成
	var count int64
	db.Model(&model.Order{}).Where("uid = ? AND type = ?", user.ID, "OrderType_PurchaseByBalance").Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 order generated, got %d", count)
	}

	// 5. 余额不足测试
	poorUser := model.User{
		Username: "poor_user",
		Balance:  "5.00",
	}
	db.Create(&poorUser)
	_, err = svc.ApplySubscription(db, poorUser.ID, int64(plan.ID), false, now)
	if err == nil {
		t.Fatalf("expected insufficient balance error, got nil")
	}

	// 6. 自动续费测试：未达到续费条件时应拒绝
	_, err = svc.ApplySubscription(db, updatedUser.ID, 0, true, now)
	if err != ErrNotDue {
		t.Fatalf("expected ErrNotDue, got %v", err)
	}

	// 7. PurchaseOrRenew 封装接口测试
	renewedUser, err := svc.PurchaseOrRenew(ctx, updatedUser.ID, int64(plan.ID))
	if err != nil {
		t.Fatalf("PurchaseOrRenew failed: %v", err)
	}
	if renewedUser.Balance != "40.00" {
		t.Fatalf("expected balance 40.00 after second purchase, got %s", renewedUser.Balance)
	}
}
