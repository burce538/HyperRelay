package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// 兼容别名与导出，保障现有测试无损运行 (Station 4)
type subscriptionRejection = service.SubscriptionRejection

var notDue = service.ErrNotDue

func applySubscription(db *gorm.DB, uid uint, planID int64, automatic bool, now time.Time) (model.User, error) {
	return service.DefaultSubscriptionService.ApplySubscription(db, uid, planID, automatic, now)
}

func runAutoRenewal(db *gorm.DB, now time.Time, applied func(uint)) {
	service.DefaultSubscriptionService.RunAutoRenewal(db, now, applied)
}

func pushSubscriptionRules(db *gorm.DB, uid uint) {
	service.DefaultSubscriptionService.PushSubscriptionRules(db, uid)
}

func StartAutoRenewal(ctx context.Context) {
	service.DefaultSubscriptionService.StartAutoRenewal(ctx)
}

// HandleUserRenew 用户手动续费当前持有套餐 (Station 4)
func HandleUserRenew(c *gin.Context) {
	handleSubscription(c, 0)
}

// HandlePurchasePlan 用户订购指定商业套餐 (Station 4)
func HandlePurchasePlan(c *gin.Context) {
	var req struct {
		PlanID int64 `json:"plan_id"`
	}
	if c.ShouldBindJSON(&req) != nil || req.PlanID <= 0 {
		Fail(c, "请选择有效套餐")
		return
	}
	handleSubscription(c, req.PlanID)
}

func handleSubscription(c *gin.Context, planID int64) {
	current, _ := c.Get(middleware.ContextUserKey)
	uid := current.(*model.User).ID

	user, err := service.DefaultSubscriptionService.PurchaseOrRenew(c.Request.Context(), uid, planID)
	if err != nil {
		var rejection service.SubscriptionRejection
		if errors.As(err, &rejection) {
			Fail(c, rejection.Error())
		} else if err.Error() == "正在处理中，请勿频繁重复提交" {
			Fail(c, err.Error())
		} else {
			logrus.WithField("category", model.DatabaseErrorKind(err)).Warn("套餐交易失败")
			FailStatus(c, http.StatusServiceUnavailable, 503, "套餐交易暂不可用")
		}
		return
	}

	if planID == 0 {
		SuccessMsg(c, "续费成功", gin.H{
			"balance": user.Balance,
			"expire":  user.Expire,
		})
		return
	}
	SuccessMsg(c, "购买成功")
}
