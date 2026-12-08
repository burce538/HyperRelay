package service

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupPaymentTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "payment_service_test.db")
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

func TestPaymentService_Deposit_And_Notify(t *testing.T) {
	db := setupPaymentTestDB(t)
	ctx := context.Background()
	svc := DefaultPaymentService

	// 1. 初始化支付通道配置
	const secret = "test-secret-12345"
	paymentCfg := PaymentInfo{
		MinDeposit: 10,
		Gateways: []PaymentGateway{
			{
				Name:         "epay_alipay",
				Type:         "epay",
				Enable:       true,
				URL:          "https://pay.example.com",
				PID:          "10086",
				Secret:       secret,
				CallbackHost: "https://nyanpass.example.com",
				FeeRatio:     0.02, // 2% 手续费
			},
		},
	}
	cfgBytes, _ := json.Marshal(paymentCfg)
	db.Create(&model.KV{Key: "payment_info", Value: string(cfgBytes)})

	// 2. 测试脱敏输出 (用户端不得看见 secret 与 PID)
	publicInfo, err := svc.GetPublicPaymentInfo(ctx)
	if err != nil {
		t.Fatalf("GetPublicPaymentInfo failed: %v", err)
	}
	if publicInfo.MinDeposit != 10 || len(publicInfo.Gateways) != 1 {
		t.Fatalf("unexpected public info: %+v", publicInfo)
	}
	if publicInfo.Gateways[0].Name != "epay_alipay" || publicInfo.Gateways[0].FeeRatio != 0.02 {
		t.Fatalf("unexpected gateway: %+v", publicInfo.Gateways[0])
	}

	// 3. 创建用户
	user := model.User{
		Username: "pay_user",
		Balance:  "5.00",
	}
	db.Create(&user)

	// 4. 发起充值请求: 充值 50 元 (手续费 2% = 1 元，实际支付 51.00 元)
	payURL, err := svc.CreateDepositOrder(ctx, user.ID, "epay_alipay", "50.00", false)
	if err != nil {
		t.Fatalf("CreateDepositOrder failed: %v", err)
	}
	if payURL == "" {
		t.Fatalf("expected non-empty pay URL")
	}

	var order model.Order
	if err := db.Where("uid = ? AND type = ?", user.ID, DepositOrderType).First(&order).Error; err != nil {
		t.Fatalf("failed to find created order: %v", err)
	}
	if order.Amount != "50.00" || order.PaymentAmount != "51.00" || order.PaymentPID != "10086" {
		t.Fatalf("unexpected order amounts: Amount=%s, PaymentAmount=%s", order.Amount, order.PaymentAmount)
	}
	legacy, err := url.Parse(payURL)
	if err != nil || legacy.Query().Get("return_url") != "https://nyanpass.example.com/#/orders" {
		t.Fatal("legacy checkout must return to the legacy order page")
	}
	resume, err := svc.GetDepositPaymentURL(ctx, user.ID, order.OrderNo, true)
	if err != nil {
		t.Fatalf("GetDepositPaymentURL failed: %v", err)
	}
	console, err := url.Parse(resume)
	if err != nil || console.Query().Get("return_url") != "https://nyanpass.example.com/console/#/orders" {
		t.Fatal("console checkout must return to the new order page")
	}
	consoleParams := console.Query()
	expectedSign := svc.EpaySignature(consoleParams, secret)
	if consoleParams.Get("sign") != hex.EncodeToString(expectedSign[:]) {
		t.Fatal("return URL must be part of the checkout signature")
	}

	// 5. 模拟支付回调通知 (Epay Webhook)
	params := url.Values{
		"money":        {"51.00"},
		"out_trade_no": {order.OrderNo},
		"pid":          {"10086"},
		"trade_no":     {"epay_tx_9999"},
		"trade_status": {"TRADE_SUCCESS"},
		"sign_type":    {"MD5"},
	}
	sign := svc.EpaySignature(params, secret)
	params.Set("sign", hex.EncodeToString(sign[:]))

	err = svc.AcceptEpayNotify(ctx, params)
	if err != nil {
		t.Fatalf("AcceptEpayNotify failed: %v", err)
	}

	// 6. 验证订单状态与用户到账余额
	var finishedOrder model.Order
	db.First(&finishedOrder, order.ID)
	if finishedOrder.Status != OrderStatusPaid {
		t.Fatalf("expected order status %s, got %s", OrderStatusPaid, finishedOrder.Status)
	}

	var creditedUser model.User
	db.First(&creditedUser, user.ID)
	// 原余额 5.00 + 充值净额 50.00 = 55.00
	if creditedUser.Balance != "55.00" {
		t.Fatalf("expected user balance 55.00, got %s", creditedUser.Balance)
	}

	// 7. 测试防重放幂等回调
	err = svc.AcceptEpayNotify(ctx, params)
	if err != nil {
		t.Fatalf("replayed AcceptEpayNotify failed: %v", err)
	}
	db.First(&creditedUser, user.ID)
	if creditedUser.Balance != "55.00" {
		t.Fatalf("replayed callback duplicated credit: balance=%s", creditedUser.Balance)
	}
}
