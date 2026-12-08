package service

import (
	"fmt"
	"strconv"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ProcessTrafficBilling 执行单向复合倍率扣费逻辑
// 公式: 扣除用户流量 = (入口实际流量 * 入口倍率) + (出口实际流量 * 出口倍率)
func ProcessTrafficBilling(ruleID uint, deltaBytes uint64) {
	if deltaBytes == 0 {
		return
	}

	var rule model.ForwardRule
	if err := model.DB.First(&rule, ruleID).Error; err != nil {
		return
	}

	// 1. 读取入口设备组倍率
	inRatio := 1.0
	var inDG model.DeviceGroup
	if model.DB.First(&inDG, rule.DeviceGroupIn).Error == nil && inDG.Ratio != "" {
		if r, err := strconv.ParseFloat(inDG.Ratio, 64); err == nil && r >= 0 {
			inRatio = r
		}
	}

	// 2. 读取出口设备组倍率 (若有)
	outRatio := 0.0
	if rule.DeviceGroupOut > 0 {
		var outDG model.DeviceGroup
		if model.DB.First(&outDG, rule.DeviceGroupOut).Error == nil && outDG.Ratio != "" {
			if r, err := strconv.ParseFloat(outDG.Ratio, 64); err == nil && r >= 0 {
				outRatio = r
			}
		}
	}

	// 3. 计算最终扣除用户的综合流量
	totalBillable := uint64(float64(deltaBytes)*inRatio + float64(deltaBytes)*outRatio)

	// 4. 原子扣减用户流量
	if totalBillable > 0 && rule.UID > 0 {
		model.DB.Model(&model.User{}).Where("id = ?", rule.UID).
			Update("traffic_used", gorm.Expr("traffic_used + ?", totalBillable))

		// 检查用户是否已超出流量限额
		var user model.User
		if model.DB.First(&user, rule.UID).Error == nil {
			now := time.Now().Unix()
			if RenewalDue(user, now) {
				logrus.Warnf("用户 [%s] (ID: %d) 流量已耗尽或已到期，正在暂停其所属转发规则...", user.Username, user.ID)
				DefaultSubscriptionService.PushSubscriptionRules(model.DB, user.ID)
			}
		}
	}
}

// RedeemCode 核销卡密 (严格事务与行级互斥锁，杜绝并发超兑与状态撕裂)
func RedeemCode(uid uint, codeStr string, expectedPrice *string) (string, error) {
	var planName string
	var amount string
	err := model.DB.Transaction(func(tx *gorm.DB) error {
		var code model.RedeemCode
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("code = ?", codeStr).First(&code).Error; err != nil {
			return err
		}

		if code.Count <= 0 {
			return gorm.ErrRecordNotFound
		}

		// 读取关联套餐
		var plan model.Plan
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&plan, code.PlanID).Error; err != nil {
			return err
		}
		price, err := redeemPrice(plan.Price, code.DiscountRatio)
		if err != nil {
			return err
		}
		if expectedPrice != nil {
			expected, err := MoneyCents(*expectedPrice)
			if err != nil || expected != price {
				return ErrRedeemPriceChanged
			}
		}

		// 更新用户套餐与流量时长 (加锁)
		var user model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, uid).Error; err != nil {
			return err
		}

		now := time.Now().Unix()
		newExpire, err := PlanExpiry(plan, user.Expire, now)
		if err != nil {
			return err
		}
		enabled, used, err := subscriptionAllowance(plan, user, false)
		if err != nil {
			return err
		}

		if price > 0 {
			userBal, _ := MoneyCents(user.Balance)
			if userBal < price {
				return fmt.Errorf("余额不足以支付折后金额 (需: ￥%s, 当前: ￥%s)", FormatMoney(price), FormatMoney(userBal))
			}
			user.Balance = FormatMoney(userBal - price)
		}

		user.PlanID = int64(plan.ID)
		user.GroupID = plan.GroupID
		user.TrafficEnable = enabled
		user.TrafficUsed = used
		user.Expire = newExpire
		user.MaxRules = int64(plan.MaxRules)
		user.SpeedLimit = plan.SpeedLimit
		user.IPLimit = int64(plan.IPLimit)
		user.ConnectionLimit = int64(plan.ConnectionLimit)
		if err := tx.Save(&user).Error; err != nil {
			return err
		}

		// 原子核销卡密计数
		code.Count--
		if code.Count <= 0 {
			if err := tx.Delete(&code).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Save(&code).Error; err != nil {
				return err
			}
		}

		// 记录已支付订单
		orderNo := fmt.Sprintf("REDEEM_%d_%s", uid, middleware.GenerateToken()[:16])
		order := model.Order{
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
			Type:      "OrderType_PurchaseByBalance",
			UID:       int64(uid),
			Amount:    FormatMoney(price),
			Message:   "卡密兑换: " + plan.Name,
			Status:    "OrderStatus_Finished",
			OrderNo:   orderNo,
			OpenTime:  now,
			PaidTime:  now,
		}
		if err := tx.Create(&order).Error; err != nil {
			return err
		}

		planName = plan.Name
		amount = order.Amount
		return nil
	})

	if err == nil {
		DefaultSubscriptionService.PushSubscriptionRules(model.DB, uid)
		queuePersonalTelegram(uid, fmt.Sprintf("卡密兑换: %s，扣款 %s 元", planName, amount), "order_paid", "balance")
	}

	return planName, err
}
