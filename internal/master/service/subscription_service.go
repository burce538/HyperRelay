package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SubscriptionRejection 套餐订购/续费被业务拒绝的错误类型
type SubscriptionRejection string

func (e SubscriptionRejection) Error() string { return string(e) }

const (
	ErrNotDue         SubscriptionRejection = "无需自动续费"
	purchaseOrderType                       = "OrderType_PurchaseByBalance"
	renewalDueSQL                           = "((expire > 0 AND expire <= ?) OR (traffic_enable > 0 AND traffic_used >= traffic_enable))"
)

// SubscriptionService 套餐订购、履约与自动续费领域服务 (Station 4)
type SubscriptionService interface {
	ApplySubscription(db *gorm.DB, uid uint, planID int64, automatic bool, now time.Time) (model.User, error)
	PurchaseOrRenew(ctx context.Context, uid uint, planID int64) (*model.User, error)
	StartAutoRenewal(ctx context.Context)
	RunAutoRenewal(db *gorm.DB, now time.Time, applied func(uint))
	PushSubscriptionRules(db *gorm.DB, uid uint)
}

type subscriptionService struct {
	purchaseLock sync.Map
}

var DefaultSubscriptionService SubscriptionService = &subscriptionService{}

// RenewalDue 判定用户是否已达到需续费状态 (过期或流量耗尽)
func RenewalDue(user model.User, now int64) bool {
	return (user.Expire > 0 && user.Expire <= now) ||
		(user.TrafficEnable > 0 && user.TrafficUsed >= user.TrafficEnable)
}

// PlanExpiry 计算订购后的新到期时间
func PlanExpiry(plan model.Plan, previous, now int64) (int64, error) {
	days, multiplier := int64(30), int64(1)
	switch plan.Type {
	case "PlanType_TrafficPack", "PlanType_TrafficPack_CanStacked":
		return 0, nil
	case "PlanType_Day":
		days, multiplier = 1, max(1, int64(plan.Multiple))
	case "PlanType_Month":
		multiplier = max(1, int64(plan.Multiple))
	}
	base := max(previous, now)
	unit := days * 86400
	if multiplier > (math.MaxInt64-base)/unit {
		return 0, SubscriptionRejection("套餐有效期配置无效")
	}
	return base + multiplier*unit, nil
}

func subscriptionAllowance(plan model.Plan, user model.User, renewing bool) (enabled, used int64, err error) {
	if plan.Traffic < 0 {
		return 0, 0, SubscriptionRejection("套餐流量无效")
	}
	if renewing || plan.Type != "PlanType_TrafficPack_CanStacked" {
		return plan.Traffic, 0, nil
	}
	if user.TrafficEnable < 0 || plan.Traffic > math.MaxInt64-user.TrafficEnable {
		return 0, 0, SubscriptionRejection("套餐流量超出范围")
	}
	return user.TrafficEnable + plan.Traffic, user.TrafficUsed, nil
}

// ApplySubscription 订购/续费核心事务。planID=0 代表自动续费当前持有套餐。
func (s *subscriptionService) ApplySubscription(db *gorm.DB, uid uint, planID int64, automatic bool, now time.Time) (model.User, error) {
	if db == nil {
		db = model.DB
	}
	var user model.User
	var order model.Order
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, uid).Error; err != nil {
			return err
		}
		renewing := planID == 0
		if automatic && (user.Banned || !user.AutoRenew || !RenewalDue(user, now.Unix())) {
			return ErrNotDue
		}
		if renewing {
			planID = user.PlanID
		}
		if planID <= 0 {
			return SubscriptionRejection("未订购任何套餐，无法续费")
		}
		var plan model.Plan
		if err := tx.First(&plan, planID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return SubscriptionRejection("套餐不存在或已删除")
			}
			return err
		}
		if !renewing {
			if plan.Hide {
				return SubscriptionRejection("套餐已下架")
			}
			if err := DefaultAffiliateService.ValidateFirstPurchase(tx.Statement.Context, tx, &user); err != nil {
				return err
			}
		}
		price, priceErr := MoneyCents(plan.Price)
		balance, balanceErr := MoneyCents(user.Balance)
		if priceErr != nil || balanceErr != nil {
			return SubscriptionRejection("套餐金额或余额无效")
		}
		if balance < price {
			return SubscriptionRejection(fmt.Sprintf("余额不足 (当前: ￥%s, 套餐: ￥%s)，请先充值", FormatMoney(balance), FormatMoney(price)))
		}
		expiry, err := PlanExpiry(plan, user.Expire, now.Unix())
		if err != nil {
			return err
		}
		enabled, used, err := subscriptionAllowance(plan, user, renewing)
		if err != nil {
			return err
		}
		user.Balance, user.Expire = FormatMoney(balance-price), expiry
		updates := map[string]interface{}{
			"balance": user.Balance, "expire": expiry, "traffic_enable": enabled, "traffic_used": used,
			"speed_limit": plan.SpeedLimit, "ip_limit": plan.IPLimit,
			"connection_limit": plan.ConnectionLimit, "max_rules": plan.MaxRules,
		}
		if !renewing {
			updates["plan_id"], updates["group_id"] = plan.ID, plan.GroupID
		}
		if err := tx.Model(&user).Updates(updates).Error; err != nil {
			return err
		}
		prefix, message := "PURCHASE", "购买套餐: "
		if renewing {
			prefix, message = "RENEW", "套餐续费: "
		}
		if automatic {
			message = "套餐自动续费: "
		}
		order = model.Order{
			Type: purchaseOrderType, UID: int64(uid), Amount: FormatMoney(price),
			Message: message + plan.Name, Status: OrderStatusFinished,
			OrderNo:  fmt.Sprintf("%s_%d_%s", prefix, uid, middleware.GenerateToken()[:16]),
			OpenTime: now.Unix(), PaidTime: now.Unix(),
		}
		if err := tx.Create(&order).Error; err != nil {
			return err
		}
		return DefaultAffiliateService.AwardCommission(tx.Statement.Context, tx, &user, price, renewing)
	})
	if err == nil {
		queuePersonalTelegram(uid, fmt.Sprintf("%s，扣款 %s 元，余额 %s 元", order.Message, order.Amount, user.Balance), "order_paid", "balance")
	}
	return user, err
}

// PurchaseOrRenew 用户手动购买或续费套餐 (带有单用户防并发防重提交锁)
func (s *subscriptionService) PurchaseOrRenew(ctx context.Context, uid uint, planID int64) (*model.User, error) {
	lockKey := fmt.Sprintf("sub_lock_%d", uid)
	if _, loaded := s.purchaseLock.LoadOrStore(lockKey, struct{}{}); loaded {
		return nil, errors.New("正在处理中，请勿频繁重复提交")
	}
	defer s.purchaseLock.Delete(lockKey)

	db := model.DB.WithContext(ctx)
	user, err := s.ApplySubscription(db, uid, planID, false, time.Now())
	if err != nil {
		return nil, err
	}
	s.PushSubscriptionRules(model.DB, uid)
	return &user, nil
}

// PushSubscriptionRules 同步用户所有转发规则至节点集群
func (s *subscriptionService) PushSubscriptionRules(db *gorm.DB, uid uint) {
	if db == nil {
		db = model.DB
	}
	var rules []model.ForwardRule
	if err := db.Model(&model.ForwardRule{}).Distinct("device_group_in", "device_group_out").Where("uid = ?", uid).Find(&rules).Error; err != nil {
		logrus.WithField("category", model.DatabaseErrorKind(err)).Warn("读取续费规则失败")
		return
	}
	for i := range rules {
		GlobalNodeManager.PushRulesForForwardRule(&rules[i])
	}
}

// StartAutoRenewal 启动后台常驻自动续费扫描协程
func (s *subscriptionService) StartAutoRenewal(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.RunAutoRenewal(model.DB.WithContext(ctx), now, func(uid uint) {
					s.PushSubscriptionRules(model.DB, uid)
				})
			}
		}
	}()
}

// RunAutoRenewal 执行单次全量到期及超额用户自动续费批量扫描
func (s *subscriptionService) RunAutoRenewal(db *gorm.DB, now time.Time, applied func(uint)) {
	if db == nil {
		db = model.DB
	}
	var candidates []model.User
	result := db.Select("id").Where("auto_renew = ? AND plan_id > 0", true).
		Where("(banned = ? OR banned IS NULL)", false).
		Where(renewalDueSQL, now.Unix()).
		FindInBatches(&candidates, 100, func(_ *gorm.DB, _ int) error {
			for _, candidate := range candidates {
				_, err := s.ApplySubscription(db, candidate.ID, 0, true, now)
				var rejection SubscriptionRejection
				switch {
				case err == nil:
					if applied != nil {
						applied(candidate.ID)
					}
				case errors.As(err, &rejection), errors.Is(err, gorm.ErrRecordNotFound):
				default:
					logrus.WithField("category", model.DatabaseErrorKind(err)).Warn("自动续费事务失败，稍后重试")
				}
			}
			return db.Statement.Context.Err()
		})
	if result.Error != nil && !errors.Is(result.Error, context.Canceled) {
		logrus.WithField("category", model.DatabaseErrorKind(result.Error)).Warn("自动续费扫描失败，稍后重试")
	}
}

// Exported bridge for main.go
func StartAutoRenewal(ctx context.Context) {
	DefaultSubscriptionService.StartAutoRenewal(ctx)
}
