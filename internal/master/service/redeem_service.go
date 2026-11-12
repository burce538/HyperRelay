package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"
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
	Redeem(uid uint, codeStr string) (string, error)
	QueryRedeemDiscount(ctx context.Context, code string) (*model.Plan, error)
	BatchImportCodes(ctx context.Context, planID int64, discountRatio string, count int, codes []string) (int, error)
	DeleteCodes(ctx context.Context, ids []uint) error
	ListRedeemCodes(ctx context.Context, opt RedeemListOption) ([]model.RedeemCode, int64, error)
}

type redeemService struct{}

var DefaultRedeemService RedeemService = &redeemService{}

// Redeem 兑换卡密 (调用严格事务与行级锁)
func (s *redeemService) Redeem(uid uint, codeStr string) (string, error) {
	return RedeemCode(uid, codeStr)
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

	// 计算折后价格，若无折扣或全额兑换则为 0.00
	discount := 0.0
	if redeem.DiscountRatio != "" {
		if d, err := strconv.ParseFloat(redeem.DiscountRatio, 64); err == nil {
			discount = d
		}
	}
	if discount > 0 {
		if origPrice, err := strconv.ParseFloat(plan.Price, 64); err == nil {
			plan.Price = fmt.Sprintf("%.2f", origPrice*discount)
		}
	} else {
		plan.Price = "0.00"
	}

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
	uniqueCodes := make([]string, 0, len(codes))
	for _, rawCode := range codes {
		trimmed := strings.TrimSpace(rawCode)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			uniqueCodes = append(uniqueCodes, trimmed)
		}
	}

	successCount := 0
	for _, code := range uniqueCodes {
		var existing model.RedeemCode
		if err := model.DB.WithContext(ctx).Where("code = ?", code).First(&existing).Error; err == nil {
			// 已存在则更新属性
			model.DB.WithContext(ctx).Model(&existing).Updates(map[string]interface{}{
				"plan_id":        planID,
				"discount_ratio": discountRatio,
				"count":          count,
			})
			successCount++
		} else {
			// 不存在则创建
			redeem := model.RedeemCode{
				Code:          code,
				PlanID:        planID,
				Count:         count,
				DiscountRatio: discountRatio,
			}
			if err := model.DB.WithContext(ctx).Create(&redeem).Error; err == nil {
				successCount++
			}
		}
	}
	return successCount, nil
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
		"discount_ratio": "discount_ratio",
		"count":          "count",
	}
	query = ApplySafeOrder(query, OrderSpec{Key: opt.SortField, Descend: ParseSortDescend(opt.SortType)}, allowedFields, "id DESC")
	query = PaginationSpec{Page: opt.Page, Size: opt.Size}.Apply(query)

	var codes []model.RedeemCode
	err := query.Find(&codes).Error
	return codes, total, err
}

