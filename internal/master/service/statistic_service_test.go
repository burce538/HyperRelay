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

func setupStatisticTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "statistic_service_test.db")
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

func TestStatisticService_GetAdminStatistic(t *testing.T) {
	db := setupStatisticTestDB(t)
	ctx := context.Background()
	svc := DefaultStatisticService

	// 1. 创建测试用户与规则
	u1 := &model.User{Username: "stat_user_1", TrafficUsed: 1024}
	u2 := &model.User{Username: "stat_user_2", TrafficUsed: 2048}
	db.Create(u1)
	db.Create(u2)

	r1 := &model.ForwardRule{UID: int64(u1.ID), Name: "r1", TrafficUsed: 5000}
	db.Create(r1)
	day := trafficDay(time.Now()).Unix()
	if err := db.Create(&model.Statistic{Type: "user_traffic", Key: "1", Time: day, Number: 4800}).Error; err != nil {
		t.Fatal(err)
	}

	// 2. 创建测试已支付订单
	now := time.Now().Unix()
	db.Create(&model.Order{
		OrderNo:   "ORD_STAT_1",
		Type:      DepositOrderType,
		Status:    "paid",
		Amount:    "100.00",
		PaidTime:  now,
		CreatedAt: time.Now(),
	})
	db.Create(&model.Order{
		OrderNo:  "ORD_STAT_PURCHASE",
		Type:     "OrderType_PurchaseByBalance",
		Status:   OrderStatusFinished,
		Amount:   "99.00",
		PaidTime: now,
	})
	if err := db.Create(&[]model.Order{
		{OrderNo: "ORD_GATEWAY_1", Type: DepositOrderType, Status: OrderStatusFinished, Amount: "25.00", PaidTime: now, PaymentGateway: "test-gateway"},
		{OrderNo: "AFF_1_historical", Type: DepositOrderType, Status: OrderStatusFinished, Amount: "12.34", PaidTime: now},
		{OrderNo: "AFFX_GATEWAY_2", Type: DepositOrderType, Status: OrderStatusClosed, Amount: "50.00", PaidTime: now},
	}).Error; err != nil {
		t.Fatal(err)
	}

	// 3. 执行大盘统计
	stats, err := svc.GetAdminStatistic(ctx, 10)
	if err != nil {
		t.Fatalf("GetAdminStatistic failed: %v", err)
	}

	if stats.TotalUsers != 2 || stats.TotalRules != 1 {
		t.Fatalf("unexpected user/rule count: users=%d, rules=%d", stats.TotalUsers, stats.TotalRules)
	}
	if stats.IncomeToday != 125.0 || stats.IncomeThisMonth != 125.0 {
		t.Fatalf("expected today and month income 125.0, got %f and %f", stats.IncomeToday, stats.IncomeThisMonth)
	}
	if stats.TotalTrafficToday != 4800 || len(stats.UserTrafficRankToday) != 1 || stats.UserTrafficRankToday[0].Username != u1.Username {
		t.Fatalf("daily traffic should use the day bucket: %+v", stats)
	}
}
