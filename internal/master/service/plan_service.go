package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

var (
	ErrPlanNotFound  = errors.New("套餐不存在")
	ErrPlanNameEmpty = errors.New("套餐名称不能为空")
)

// PlanSaveRequest 商业套餐创建与更新强类型请求体 (Station 13)
type PlanSaveRequest struct {
	Name            string      `json:"name"`
	Price           interface{} `json:"price"` // 支持 "19.99" 或 19.99
	Hide            *bool       `json:"hide"`
	GroupID         *int64      `json:"group_id"`
	Multiple        *int        `json:"multiple"`
	Traffic         *int64      `json:"traffic"`
	Type            string      `json:"type"`
	MaxRules        *int        `json:"max_rules"`
	SpeedLimit      *int64      `json:"speed_limit"`
	IPLimit         *int        `json:"ip_limit"`
	ConnectionLimit *int        `json:"connection_limit"`
	Desc            *string     `json:"desc"`
}

// PlanService 商业套餐领域服务接口 (Station 13)
type PlanService interface {
	ListPlans(ctx context.Context) ([]model.Plan, error)
	CreatePlan(ctx context.Context, req PlanSaveRequest) (*model.Plan, error)
	UpdatePlan(ctx context.Context, id int, req PlanSaveRequest) (*model.Plan, error)
	DeletePlans(ctx context.Context, ids []uint) error
	PushPlanToHolders(ctx context.Context, id int, updateTraffic, updateGroup, updateMaxRules, updateLimits bool) error
	UpdatePlanOrder(ctx context.Context, id uint, order int) error
}

type planService struct{}

var DefaultPlanService PlanService = &planService{}

// UpdatePlanOrder 更新套餐显示次序
func (s *planService) UpdatePlanOrder(ctx context.Context, id uint, order int) error {
	return model.DB.WithContext(ctx).Model(&model.Plan{}).Where("id = ?", id).Update("show_order", order).Error
}

// ListPlans 获取套餐列表 (排序列：show_order ASC, id ASC)
func (s *planService) ListPlans(ctx context.Context) ([]model.Plan, error) {
	var plans []model.Plan
	err := model.DB.WithContext(ctx).Order("show_order ASC, id ASC").Find(&plans).Error
	return plans, err
}

// CreatePlan 创建套餐
func (s *planService) CreatePlan(ctx context.Context, req PlanSaveRequest) (*model.Plan, error) {
	p := model.Plan{}
	p.Name = strings.TrimSpace(req.Name)
	if p.Name == "" {
		return nil, ErrPlanNameEmpty
	}
	if req.Price != nil {
		p.Price = parsePlanPrice(req.Price)
	} else {
		p.Price = "0.00"
	}
	if req.Hide != nil {
		p.Hide = *req.Hide
	}
	if req.GroupID != nil && *req.GroupID > 0 {
		p.GroupID = *req.GroupID
	} else {
		p.GroupID = 1
	}
	if req.Multiple != nil && *req.Multiple > 0 {
		p.Multiple = *req.Multiple
	} else {
		p.Multiple = 1
	}
	if req.Traffic != nil && *req.Traffic >= 0 {
		p.Traffic = *req.Traffic
	} else {
		p.Traffic = 500 * 1024 * 1024 * 1024 // 默认 500 GiB
	}
	if req.Type != "" {
		p.Type = req.Type
	} else {
		p.Type = "PlanType_Month"
	}
	if req.MaxRules != nil {
		p.MaxRules = *req.MaxRules
	}
	if req.SpeedLimit != nil {
		p.SpeedLimit = *req.SpeedLimit
	}
	if req.IPLimit != nil {
		p.IPLimit = *req.IPLimit
	}
	if req.ConnectionLimit != nil {
		p.ConnectionLimit = *req.ConnectionLimit
	}
	if req.Desc != nil {
		p.Desc = *req.Desc
	}

	var maxOrder int
	row := model.DB.WithContext(ctx).Model(&model.Plan{}).Select("COALESCE(MAX(show_order), 0)").Row()
	_ = row.Scan(&maxOrder)
	p.ShowOrder = maxOrder + 1

	if err := model.DB.WithContext(ctx).Create(&p).Error; err != nil {
		return nil, fmt.Errorf("创建失败: %w", err)
	}
	return &p, nil
}

// UpdatePlan 更新套餐配置
func (s *planService) UpdatePlan(ctx context.Context, id int, req PlanSaveRequest) (*model.Plan, error) {
	var plan model.Plan
	if err := model.DB.WithContext(ctx).First(&plan, id).Error; err != nil {
		return nil, ErrPlanNotFound
	}

	updates := make(map[string]interface{})
	if req.Name != "" {
		trimmed := strings.TrimSpace(req.Name)
		if trimmed == "" {
			return nil, ErrPlanNameEmpty
		}
		updates["name"] = trimmed
	}
	if req.Hide != nil {
		updates["hide"] = *req.Hide
	}
	if req.Price != nil {
		updates["price"] = parsePlanPrice(req.Price)
	}
	if req.Type != "" {
		updates["type"] = req.Type
	}
	if req.Multiple != nil {
		m := *req.Multiple
		if m <= 0 {
			m = 1
		}
		updates["multiple"] = m
	}
	if req.GroupID != nil {
		g := *req.GroupID
		if g <= 0 {
			g = 1
		}
		updates["group_id"] = g
	}
	if req.Traffic != nil && *req.Traffic >= 0 {
		updates["traffic"] = *req.Traffic
	}
	if req.MaxRules != nil {
		updates["max_rules"] = *req.MaxRules
	}
	if req.SpeedLimit != nil {
		updates["speed_limit"] = *req.SpeedLimit
	}
	if req.IPLimit != nil {
		updates["ip_limit"] = *req.IPLimit
	}
	if req.ConnectionLimit != nil {
		updates["connection_limit"] = *req.ConnectionLimit
	}
	if req.Desc != nil {
		updates["desc"] = *req.Desc
	}

	if len(updates) > 0 {
		if err := model.DB.WithContext(ctx).Model(&plan).Updates(updates).Error; err != nil {
			return nil, fmt.Errorf("更新失败: %w", err)
		}
	}

	var reloaded model.Plan
	_ = model.DB.WithContext(ctx).First(&reloaded, id)
	return &reloaded, nil
}

// DeletePlans 批量删除套餐
func (s *planService) DeletePlans(ctx context.Context, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	return model.DB.WithContext(ctx).Where("id IN ?", ids).Delete(&model.Plan{}).Error
}

// PushPlanToHolders 批量同步套餐属性至当前持有用户
func (s *planService) PushPlanToHolders(ctx context.Context, id int, updateTraffic, updateGroup, updateMaxRules, updateLimits bool) error {
	var plan model.Plan
	if err := model.DB.WithContext(ctx).First(&plan, id).Error; err != nil {
		return ErrPlanNotFound
	}

	updates := make(map[string]interface{})
	if updateTraffic {
		updates["traffic_enable"] = plan.Traffic
	}
	if updateGroup {
		updates["group_id"] = plan.GroupID
	}
	if updateMaxRules {
		updates["max_rules"] = plan.MaxRules
	}
	if updateLimits {
		updates["speed_limit"] = plan.SpeedLimit
		updates["ip_limit"] = plan.IPLimit
		updates["connection_limit"] = plan.ConnectionLimit
	}

	if len(updates) == 0 {
		return nil
	}
	var routes []model.ForwardRule
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("plan_id = ?", plan.ID).Updates(updates).Error; err != nil {
			return err
		}
		holders := tx.Model(&model.User{}).Select("id").Where("plan_id = ?", plan.ID)
		return tx.Model(&model.ForwardRule{}).Distinct("device_group_in", "device_group_out").
			Where("uid IN (?)", holders).Find(&routes).Error
	})
	if err != nil {
		return err
	}
	for i := range routes {
		GlobalNodeManager.PushRulesForForwardRule(&routes[i])
	}
	return nil
}

func ParsePlanPrice(v interface{}) string {
	return ParseDecimalString(v)
}

func parsePlanPrice(v interface{}) string {
	return ParseDecimalString(v)
}

func parsePlanInt64(v interface{}, defaultVal int64) int64 {
	switch val := v.(type) {
	case float64:
		return int64(val)
	case int:
		return int64(val)
	case int64:
		return val
	case string:
		if i, err := strconv.ParseInt(val, 10, 64); err == nil {
			return i
		}
	}
	return defaultVal
}

func parsePlanInt(v interface{}, defaultVal int) int {
	return int(parsePlanInt64(v, int64(defaultVal)))
}

func parsePlanBool(v interface{}, defaultVal bool) bool {
	switch val := v.(type) {
	case bool:
		return val
	case string:
		return strings.EqualFold(val, "true") || val == "1"
	case float64:
		return val != 0
	case int:
		return val != 0
	}
	return defaultVal
}
