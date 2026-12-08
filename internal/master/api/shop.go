package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleGetPlans 获取上架的商城套餐列表 (Station 4: 商城中心)
func HandleGetPlans(c *gin.Context) {
	allPlans, err := service.DefaultPlanService.ListPlans(c.Request.Context())
	if err != nil {
		Fail(c, err.Error())
		return
	}
	visible := make([]model.Plan, 0, len(allPlans))
	for _, p := range allPlans {
		if !p.Hide && p.Name != "" {
			visible = append(visible, p)
		}
	}
	SuccessPage(c, visible, int64(len(visible)))
}

// HandleRedeemCode 处理卡密兑换 (GET 校验查询, POST 执行兑换 - Station 4)
func HandleRedeemCode(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	code := c.Query("code")
	var req struct {
		Code          string  `json:"code"`
		ExpectedPrice *string `json:"expected_price"`
	}
	if c.Request.Method == http.MethodPost && (code == "" || c.Request.ContentLength != 0) {
		if err := c.ShouldBindJSON(&req); err != nil {
			Fail(c, "卡密请求格式错误")
			return
		}
		if code == "" {
			code = req.Code
		}
	}

	if code == "" {
		Fail(c, "请输入卡密兑换码")
		return
	}

	if c.Request.Method == "GET" {
		plan, err := service.DefaultRedeemService.QueryRedeemDiscount(c.Request.Context(), code)
		if err != nil {
			Fail(c, err.Error())
			return
		}
		Success(c, plan)
		return
	}

	planName, err := service.DefaultRedeemService.Redeem(user.ID, code, req.ExpectedPrice)
	if err != nil {
		if errors.Is(err, service.ErrRedeemPriceChanged) {
			FailStatus(c, http.StatusConflict, 409, err.Error())
			return
		}
		errMsg := "卡密无效、已过期或已被兑换"
		if strings.Contains(err.Error(), "余额不足") {
			errMsg = err.Error()
		}
		Fail(c, errMsg)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"code":      0,
		"msg":       "兑换成功: " + planName,
		"plan_name": planName,
	})
}

// HandleGetPaymentInfo 支付配置 (供充值收银台展示可用通道与手续费 - Station 4)
func HandleGetPaymentInfo(c *gin.Context) {
	info, err := service.DefaultPaymentService.GetPublicPaymentInfo(c.Request.Context())
	if err != nil {
		FailStatus(c, http.StatusServiceUnavailable, 503, "支付配置不可用")
		return
	}
	Success(c, info)
}

// HandleUserShopDeposit 发起充值请求 (Station 4)
func HandleUserShopDeposit(c *gin.Context) {
	user, ok := RequireUser(c)
	if !ok {
		return
	}

	var req struct {
		GatewayName string      `json:"gateway_name"`
		Amount      interface{} `json:"amount"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误")
		return
	}

	var amountText string
	switch v := req.Amount.(type) {
	case float64:
		amountText = strconv.FormatFloat(v, 'f', -1, 64)
	case string:
		amountText = v
	}

	payURL, err := service.DefaultPaymentService.CreateDepositOrder(c.Request.Context(), user.ID, req.GatewayName, amountText, c.Query("return_to") == "console")
	if err != nil {
		if errors.Is(err, service.ErrPaymentConfigUnavailable) {
			FailStatus(c, http.StatusServiceUnavailable, 503, "支付配置不可用")
			return
		}
		Fail(c, err.Error())
		return
	}

	Success(c, gin.H{
		"url": payURL,
		"qr":  false,
	})
}

// HandleUserShopGetDeposit 获取未支付订单的支付链接/二维码 (Station 4)
func HandleUserShopGetDeposit(c *gin.Context) {
	user, ok := RequireUser(c)
	if !ok {
		return
	}

	orderNo := c.Param("order_no")
	payURL, err := service.DefaultPaymentService.GetDepositPaymentURL(c.Request.Context(), user.ID, orderNo, c.Query("return_to") == "console")
	if err != nil {
		if errors.Is(err, service.ErrDepositOrderNotFound) {
			Fail(c, "订单不存在")
			return
		}
		if err.Error() == "订单状态不可支付" {
			FailStatus(c, http.StatusConflict, -1, "订单当前不可支付")
			return
		}
		if errors.Is(err, service.ErrPaymentConfigUnavailable) {
			FailStatus(c, http.StatusServiceUnavailable, 503, "支付配置不可用")
			return
		}
		if errors.Is(err, service.ErrGatewayUnavailable) {
			FailStatus(c, http.StatusConflict, -1, "订单缺少有效支付通道，请联系管理员")
			return
		}
		Fail(c, err.Error())
		return
	}

	Success(c, gin.H{
		"url": payURL,
		"qr":  false,
	})
}

// HandleUserOrders 用户订单列表 (Station 12: 用户端订单中心)
func HandleUserOrders(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)
	uid := int64(user.ID)

	filter := ParseOrderFilter(c, &uid)
	orders, total, err := service.DefaultOrderService.ListOrders(c.Request.Context(), filter)
	if err != nil {
		Fail(c, "获取订单列表失败: "+err.Error())
		return
	}

	SuccessPage(c, orders, total)
}

// HandleUserOrderCancel 用户取消待支付订单 (Station 4, Station 12)
func HandleUserOrderCancel(c *gin.Context) {
	user, ok := RequireUser(c)
	if !ok {
		return
	}

	orderNo := strings.TrimSpace(c.Param("order_no"))
	if err := service.DefaultOrderService.CancelUserOrder(c.Request.Context(), user.ID, orderNo); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "订单已取消")
}
