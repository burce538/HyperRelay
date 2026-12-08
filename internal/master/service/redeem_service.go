package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RedeemListOption 卡密列表查询条件 (Station 14)
type RedeemListOption struct {
	Code      string
	PlanID    int64
	FilterMap map[string]interface{}
	SortField string
	SortType  string
	Page      int
	Size      int
}

// RedeemService 卡密与兑换业务领域服务接口 (Station 4, Station 14)
type RedeemService interface {
	Redeem(uid uint, codeStr string, expectedPrice *string) (string, error)
	QueryRedeemDiscount(ctx context.Context, code string) (*model.Plan, error)
	BatchImportCodes(ctx context.Context, planID int64, discountRatio string, count int, codes []string) (int, error)
	DeleteCodes(ctx context.Context, ids []uint) error
	ListRedeemCodes(ctx context.Context, opt RedeemListOption) ([]model.RedeemCode, int64, error)
}

type redeemService struct{}

var DefaultRedeemService RedeemService = &redeemService{}

// Redeem 兑换卡密 (调用严格事务与行级锁)
func (s *redeemService) Redeem(uid uint, codeStr string, expectedPrice *string) (string, error) {
	return RedeemCode(uid, codeStr, expectedPrice)
}

var ErrRedeemPriceChanged = errors.New("兑换金额已变化，请重新查询兑换码并确认")

func redeemPrice(price, ratio string) (int64, error) {
	if ratio == "" {
		return 0, nil
	}
	discount, err := strconv.ParseFloat(ratio, 64)
	if err != nil || discount < 0 {
		return 0, errors.New("卡密折扣无效")
	}
	if discount == 0 {
		return 0, nil
	}
	amount, err := MoneyCents(price)
	if err != nil || amount < 0 {
		return 0, errors.New("套餐价格无效")
	}
	return MoneyCents(fmt.Sprintf("%.2f", float64(amount)/100*discount))
}

// QueryRedeemDiscount 查询卡密折后套餐详情
func (s *redeemService) QueryRedeemDiscount(ctx context.Context, code string) (*model.Plan, error) {
	var redeem model.RedeemCode
	if err := model.DB.WithContext(ctx).Where("code = ?", code).First(&redeem).Error; err != nil {
		return nil, errors.New("卡密无效或不存在")
	}
	if redeem.Count <= 0 {
		return nil, errors.New("卡密已无可用次数")
	}

	var plan model.Plan
	if err := model.DB.WithContext(ctx).First(&plan, redeem.PlanID).Error; err != nil {
		return nil, errors.New("卡密关联的套餐不存在")
	}

	price, err := redeemPrice(plan.Price, redeem.DiscountRatio)
	if err != nil {
		return nil, err
	}
	plan.Price = FormatMoney(price)

	return &plan, nil
}

// BatchImportCodes 批量导入卡密 (支持按卡密去重、更新已存在属性或创建新卡密)
func (s *redeemService) BatchImportCodes(ctx context.Context, planID int64, discountRatio string, count int, codes []string) (int, error) {
	if count <= 0 {
		count = 1
	}
	if planID <= 0 {
		planID = 1
	}

	// 内存去重，杜绝单次提交中重复卡密引发脏写或冗余查表
	seen := make(map[string]bool)
	rows := make([]model.RedeemCode, 0, len(codes))
	for _, rawCode := range codes {
		trimmed := strings.TrimSpace(rawCode)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			rows = append(rows, model.RedeemCode{
				Code: trimmed, PlanID: planID, Count: count, DiscountRatio: discountRatio,
			})
		}
	}
	if len(rows) == 0 {
		return 0, nil
	}
	if err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "code"}},
			DoUpdates: clause.AssignmentColumns([]string{"plan_id", "discount_ratio", "count", "updated_at"}),
		}).CreateInBatches(&rows, 100).Error
	}); err != nil {
		return 0, fmt.Errorf("兑换码批量导入已回滚: %w", err)
	}
	return len(rows), nil
}

// DeleteCodes 批量删除卡密
func (s *redeemService) DeleteCodes(ctx context.Context, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	return model.DB.WithContext(ctx).Where("id IN ?", ids).Delete(&model.RedeemCode{}).Error
}

// ListRedeemCodes 兑换码列表 (支持分页、字段排序与检索过滤 - Station 14)
func (s *redeemService) ListRedeemCodes(ctx context.Context, opt RedeemListOption) ([]model.RedeemCode, int64, error) {
	query := model.DB.WithContext(ctx).Model(&model.RedeemCode{})

	if opt.Code != "" {
		query = query.Where("code LIKE ?", fmt.Sprintf("%%%v%%", opt.Code))
	}
	if opt.PlanID > 0 {
		query = query.Where("plan_id = ?", opt.PlanID)
	}

	if opt.FilterMap != nil {
		if codeVals, ok := opt.FilterMap["code"].([]interface{}); ok && len(codeVals) > 0 {
			if strVal, ok := codeVals[0].(string); ok && strVal != "" {
				query = query.Where("code LIKE ?", fmt.Sprintf("%%%v%%", strVal))
			}
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	allowedFields := map[string]string{
		"id":             "id",
		"code":           "code",
		"plan_id":        "plan_id",
		"discount_ratio": "CAST(discount_ratio AS DECIMAL(38,12))",
		"count":          "count",
	}
	query = ApplySafeOrder(query, OrderSpec{Key: opt.SortField, Descend: ParseSortDescend(opt.SortType)}, allowedFields, "id DESC")
	query = PaginationSpec{Page: opt.Page, Size: opt.Size}.Apply(query)

	var codes []model.RedeemCode
	err := query.Find(&codes).Error
	return codes, total, err
}
