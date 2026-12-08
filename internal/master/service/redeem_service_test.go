package service

import (
	"context"
	"fmt"
	"testing"

	"hyperrelay/internal/master/model"
)

func TestRedeemService_ImportAtomicAcrossBatches(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	codes := make([]string, 105)
	for i := range codes {
		codes[i] = fmt.Sprintf("fixture-code-%03d", i)
	}
	if err := db.Exec(`CREATE TRIGGER reject_fixture_code BEFORE INSERT ON redeem_codes
		WHEN NEW.code = 'fixture-code-104' BEGIN SELECT RAISE(ABORT, 'test constraint'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if count, err := DefaultRedeemService.BatchImportCodes(ctx, 1, "1", 1, codes); err == nil || count != 0 {
		t.Fatalf("failed import returned count=%d err=%v", count, err)
	}
	var saved int64
	if err := db.Model(&model.RedeemCode{}).Count(&saved).Error; err != nil || saved != 0 {
		t.Fatalf("failed import left %d rows: %v", saved, err)
	}
	if count, err := DefaultRedeemService.BatchImportCodes(ctx, 1, "1", 1, codes[:21]); err != nil || count != 21 {
		t.Fatalf("single import returned count=%d err=%v", count, err)
	}
}

func TestRedeemService_BatchImportAndDelete(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := DefaultRedeemService

	plan := model.Plan{
		Name:    "VIP套餐",
		Price:   "30.00",
		Traffic: 100 * 1024 * 1024 * 1024,
	}
	db.Create(&plan)

	codes := []string{"CODE_A_111", "CODE_B_222", "CODE_C_333", "   "}

	// 1. 批量导入 3 个有效兑换码
	imported, err := svc.BatchImportCodes(ctx, int64(plan.ID), "0.80", 5, codes)
	if err != nil {
		t.Fatalf("BatchImportCodes failed: %v", err)
	}
	if imported != 3 {
		t.Fatalf("expected 3 imported codes, got %d", imported)
	}

	var savedCodes []model.RedeemCode
	db.Find(&savedCodes)
	if len(savedCodes) != 3 {
		t.Fatalf("expected 3 records in DB, got %d", len(savedCodes))
	}

	// 2. 幂等与更新测试：重新导入带有相同 code 的批次，应该更新而不是重复插入
	updated, err := svc.BatchImportCodes(ctx, int64(plan.ID), "0.50", 10, []string{"CODE_A_111"})
	if err != nil {
		t.Fatalf("re-import failed: %v", err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 updated code, got %d", updated)
	}

	var codeA model.RedeemCode
	db.Where("code = ?", "CODE_A_111").First(&codeA)
	if codeA.Count != 10 || codeA.DiscountRatio != "0.50" {
		t.Fatalf("code A not updated correctly: %+v", codeA)
	}

	// 3. 批量删除
	var ids []uint
	for _, c := range savedCodes {
		ids = append(ids, c.ID)
	}
	if err := svc.DeleteCodes(ctx, ids); err != nil {
		t.Fatalf("DeleteCodes failed: %v", err)
	}

	var remaining int64
	db.Model(&model.RedeemCode{}).Count(&remaining)
	if remaining != 0 {
		t.Fatalf("expected 0 remaining codes, got %d", remaining)
	}
}

func TestRedeemService_ListRedeemCodes(t *testing.T) {
	db := setupTestDB(t)
	ctx := context.Background()
	svc := DefaultRedeemService

	// 1. 准备数据
	db.Create(&model.RedeemCode{Code: "PROMO_2026", PlanID: 1, Count: 5, DiscountRatio: "0.80"})
	db.Create(&model.RedeemCode{Code: "PROMO_2027", PlanID: 2, Count: 10, DiscountRatio: "0.50"})
	db.Create(&model.RedeemCode{Code: "SPRING_SALE", PlanID: 1, Count: 2, DiscountRatio: "0.90"})

	// 2. 模糊查询与分页
	opt := RedeemListOption{
		Code: "PROMO",
		Page: 1,
		Size: 10,
	}
	codes, total, err := svc.ListRedeemCodes(ctx, opt)
	if err != nil {
		t.Fatalf("ListRedeemCodes failed: %v", err)
	}
	if total != 2 || len(codes) != 2 {
		t.Fatalf("expected 2 codes, got total %d, len %d", total, len(codes))
	}

	// 3. PlanID 过滤
	planOpt := RedeemListOption{
		PlanID: 1,
	}
	planCodes, planTotal, err := svc.ListRedeemCodes(ctx, planOpt)
	if err != nil {
		t.Fatalf("ListRedeemCodes plan failed: %v", err)
	}
	if planTotal != 2 || len(planCodes) != 2 {
		t.Fatalf("expected 2 codes for plan 1, got total %d, len %d", planTotal, len(planCodes))
	}
}
