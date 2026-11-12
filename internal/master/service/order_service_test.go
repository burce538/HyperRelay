package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "order_service_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.AutoMigrate(&model.User{}, &model.Order{}, &model.RedeemCode{}, &model.Plan{}); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}
	model.DB = db
	return db
}

func TestOrderService_ManualAccounting(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()

	user := model.User{
		Username: "accounting_user",
		Balance:  "20.00",
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	svc := DefaultOrderService

	// 1. 正常加款 +15.50
	order1, err := svc.ManualAccounting(ctx, int64(user.ID), 15.50, "充值奖励")
	if err != nil {
		t.Fatalf("ManualAccounting positive failed: %v", err)
	}
	if order1.Amount != "15.50" || order1.Status != OrderStatusPaid {
		t.Fatalf("unexpected order: %+v", order1)
	}
	var u1 model.User
	db.First(&u1, user.ID)
	if u1.Balance != "35.50" {
		t.Fatalf("expected balance 35.50, got %s", u1.Balance)
	}

	// 2. 正常扣款 -10.00
	order2, err := svc.ManualAccounting(ctx, int64(user.ID), -10.00, "扣减违规所得")
	if err != nil {
		t.Fatalf("ManualAccounting negative failed: %v", err)
	}
	if order2.Amount != "-10.00" {
		t.Fatalf("unexpected order: %+v", order2)
	}
	var u2 model.User
	db.First(&u2, user.ID)
	if u2.Balance != "25.50" {
		t.Fatalf("expected balance 25.50, got %s", u2.Balance)
	}

	// 3. 恶意超扣 -100.00 (应当被阻断，余额不应改变)
	_, err = svc.ManualAccounting(ctx, int64(user.ID), -100.00, "超额扣款")
	if err != ErrNegativeBal {
		t.Fatalf("expected ErrNegativeBal, got: %v", err)
	}
	var u3 model.User
	db.First(&u3, user.ID)
	if u3.Balance != "25.50" {
		t.Fatalf("balance should remain 25.50 after failed accounting, got %s", u3.Balance)
	}

	// 4. 不存在的用户
	_, err = svc.ManualAccounting(ctx, 999999, 10.00, "test")
	if err != ErrUserNotFound {
		t.Fatalf("expected ErrUserNotFound, got: %v", err)
	}

	// 5. 0 元记账拦截
	_, err = svc.ManualAccounting(ctx, int64(user.ID), 0, "0元记账")
	if err == nil {
		t.Fatalf("expected error for 0 amount accounting")
	}
}

func TestOrderService_SettleDeposit(t *testing.T) {
	db := setupTestDB(t)
	svc := DefaultOrderService

	user := model.User{
		Username: "deposit_user",
		Balance:  "5.00",
	}
	db.Create(&user)

	now := time.Now().Unix()
	order := model.Order{
		Type:     DepositOrderType,
		UID:      int64(user.ID),
		Amount:   "50.00",
		Status:   OrderStatusOpen,
		OrderNo:  "DEP_TEST_001",
		OpenTime: now,
	}
	db.Create(&order)

	// 1. 首次结算待支付充值单 -> 应该成功增加 50 元余额并变成 Finished
	if err := svc.SettleDeposit(db, order.ID); err != nil {
		t.Fatalf("SettleDeposit failed: %v", err)
	}

	var updatedUser model.User
	db.First(&updatedUser, user.ID)
	if updatedUser.Balance != "55.00" {
		t.Fatalf("expected balance 55.00, got %s", updatedUser.Balance)
	}

	var updatedOrder model.Order
	db.First(&updatedOrder, order.ID)
	if updatedOrder.Status != OrderStatusPaid {
		t.Fatalf("expected order status finished, got %s", updatedOrder.Status)
	}

	// 2. 幂等性测试：再次回调同一订单 -> 必须无错误且不能重复加款
	if err := svc.SettleDeposit(db, order.ID); err != nil {
		t.Fatalf("idempotent SettleDeposit failed: %v", err)
	}
	var reUser model.User
	db.First(&reUser, user.ID)
	if reUser.Balance != "55.00" {
		t.Fatalf("idempotency violated! balance became %s", reUser.Balance)
	}
}

func TestOrderService_CancelUserOrder(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := DefaultOrderService

	user := model.User{Username: "cancel_user", Balance: "0.00"}
	db.Create(&user)

	openOrder := model.Order{
		Type:    DepositOrderType,
		UID:     int64(user.ID),
		Amount:  "10.00",
		Status:  OrderStatusOpen,
		OrderNo: "ORDER_OPEN_01",
	}
	finishedOrder := model.Order{
		Type:    DepositOrderType,
		UID:     int64(user.ID),
		Amount:  "20.00",
		Status:  OrderStatusPaid,
		OrderNo: "ORDER_PAID_01",
	}
	db.Create(&openOrder)
	db.Create(&finishedOrder)

	// 1. 取消待支付订单 -> 成功
	if err := svc.CancelUserOrder(ctx, user.ID, "ORDER_OPEN_01"); err != nil {
		t.Fatalf("CancelUserOrder failed: %v", err)
	}
	var checkOrder model.Order
	db.First(&checkOrder, openOrder.ID)
	if checkOrder.Status != OrderStatusClosed {
		t.Fatalf("expected OrderStatusClosed, got %s", checkOrder.Status)
	}

	// 2. 尝试取消已完成订单 -> 必须报错拒绝
	if err := svc.CancelUserOrder(ctx, user.ID, "ORDER_PAID_01"); err != ErrOrderNotOpen {
		t.Fatalf("expected ErrOrderNotOpen, got: %v", err)
	}

	// 3. 取消不存在订单 -> 报错
	if err := svc.CancelUserOrder(ctx, user.ID, "NON_EXIST_ORDER"); err != ErrOrderNotFound {
		t.Fatalf("expected ErrOrderNotFound, got: %v", err)
	}
}

func TestOrderService_CancelRejectsOrderSettledAfterRead(t *testing.T) {
	db := setupTestDB(t)
	user := model.User{Username: "cancel_settle_race", Balance: "2.00"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	order := model.Order{OrderNo: "cancel-settle-race", Type: DepositOrderType, UID: int64(user.ID), Status: OrderStatusOpen, Amount: "7.00"}
	if err := db.Create(&order).Error; err != nil {
		t.Fatal(err)
	}

	var settled bool
	var settlementErr error
	if err := db.Callback().Update().Before("gorm:begin_transaction").Register("settle-before-cancel", func(tx *gorm.DB) {
		if !settled && tx.Statement.Schema != nil && tx.Statement.Schema.Table == "orders" {
			settled = true
			settlementErr = DefaultOrderService.SettleDeposit(db, order.ID)
		}
	}); err != nil {
		t.Fatal(err)
	}

	err := DefaultOrderService.CancelUserOrder(context.Background(), user.ID, order.OrderNo)
	if !settled || settlementErr != nil {
		t.Fatalf("settlement did not succeed before cancellation write: %v", settlementErr)
	}
	if err != ErrOrderNotOpen {
		t.Fatalf("cancellation must reject an order settled after the initial read, got %v", err)
	}
	if err := db.First(&order, order.ID).Error; err != nil || order.Status != OrderStatusFinished {
		t.Fatalf("settled order must remain finished: %s, %v", order.Status, err)
	}
	if err := db.First(&user, user.ID).Error; err != nil || user.Balance != "9.00" {
		t.Fatalf("expected one settlement, balance %s, err %v", user.Balance, err)
	}
}
