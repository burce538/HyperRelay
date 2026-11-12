package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// AffConfigData 兼容别名 (Station 2)
type AffConfigData = service.AffConfigData

// GetUserAffConfig 获取指定用户生效的邀请返利配置
func GetUserAffConfig(user *model.User) AffConfigData {
	return service.DefaultAffiliateService.GetUserAffConfig(context.Background(), user)
}

func awardAffiliateCommission(tx *gorm.DB, buyer *model.User, price int64, isRenew bool) error {
	return service.DefaultAffiliateService.AwardCommission(context.Background(), tx, buyer, price, isRenew)
}

// HandleUserAffConfig 邀请返利配置 (Station 2)
func HandleUserAffConfig(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	var user *model.User
	if exists {
		user = uVal.(*model.User)
	}

	cfg := service.DefaultAffiliateService.GetUserAffConfig(c.Request.Context(), user)
	Success(c, cfg)
}

// HandleUserAffLog 邀请记录 (Station 2)
func HandleUserAffLog(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)
	uid := int64(user.ID)

	// 解析前端 JSON 过滤器参数
	filterJSON := c.Query("filter")
	var filterMap map[string][]string
	if filterJSON != "" {
		_ = json.Unmarshal([]byte(filterJSON), &filterMap)
	}

	filter := service.AffLogFilter{
		UID:       &uid,
		OrderKey:  c.Query("order"),
		OrderDesc: c.Query("desc") == "1" || c.Query("desc") == "true",
	}

	if vals, ok := filterMap["message"]; ok && len(vals) > 0 && vals[0] != "" {
		filter.Message = vals[0]
	} else if msg := c.Query("message"); msg != "" {
		filter.Message = msg
	}

	if vals, ok := filterMap["amount"]; ok && len(vals) > 0 && vals[0] != "" {
		filter.Amount = vals[0]
	} else if amt := c.Query("amount"); amt != "" {
		filter.Amount = amt
	}

	if vals, ok := filterMap["type"]; ok && len(vals) > 0 {
		filter.Types = vals
	} else if oType := c.Query("type"); oType != "" {
		filter.Types = []string{oType}
	}

	if vals, ok := filterMap["status"]; ok && len(vals) > 0 {
		filter.Statuses = vals
	} else if status := c.Query("status"); status != "" {
		filter.Statuses = []string{status}
	}

	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("size"))
	filter.Page = page
	filter.Size = size

	res, total, err := service.DefaultAffiliateService.ListAffLogs(c.Request.Context(), filter)
	if err != nil {
		Fail(c, "获取邀请记录失败: "+err.Error())
		return
	}

	SuccessPage(c, res, total)
}

// HandleUserAffDeposit 佣金划转至余额 (Station 2)
func HandleUserAffDeposit(c *gin.Context) {
	current, _ := c.Get(middleware.ContextUserKey)
	uid := current.(*model.User).ID

	var req struct {
		Amount json.Number `json:"amount"`
	}
	err := c.ShouldBindJSON(&req)
	amount, amountErr := service.MoneyCents(req.Amount.String())
	if err != nil || amountErr != nil || amount <= 0 {
		Fail(c, "请输入大于 0 的划转金额，最多两位小数")
		return
	}

	balance, affBalance, err := service.DefaultAffiliateService.TransferCommissionToBalance(c.Request.Context(), uid, amount)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":        0,
		"msg":         "划转成功",
		"balance":     balance,
		"aff_balance": affBalance,
	})
}
