package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// 兼容别名与函数桥接，保障现有测试无损运行 (Station 4)
type PaymentGateway = service.PaymentGateway
type PaymentInfo = service.PaymentInfo

var depositOrder = service.DepositOrderType
var orderOpen = service.OrderStatusOpen
var orderFinished = service.OrderStatusFinished

func moneyCents(value string) (int64, error) {
	return service.MoneyCents(value)
}

func formatMoney(cents int64) string {
	return service.FormatMoney(cents)
}

func paymentConfig(db *gorm.DB) (service.PaymentInfo, error) {
	ctx := db.Statement.Context
	if ctx == nil {
		ctx = context.Background()
	}
	return service.DefaultPaymentService.GetPaymentConfig(ctx)
}

func settleDeposit(db *gorm.DB, id uint) error {
	return service.DefaultOrderService.SettleDeposit(db, id)
}

func acceptEpayNotify(db *gorm.DB, params url.Values) error {
	ctx := db.Statement.Context
	if ctx == nil {
		ctx = context.Background()
	}
	return service.DefaultPaymentService.AcceptEpayNotify(ctx, params)
}

// HandleRetiredPayment 本地模拟支付已停用提示
func HandleRetiredPayment(c *gin.Context) {
	FailStatus(c, http.StatusGone, 410, "本地模拟支付已停用")
}

// HandleEpayNotify 易支付异步回调通知网关 (Station 4)
func HandleEpayNotify(c *gin.Context) {
	params, err := url.ParseQuery(c.Request.URL.RawQuery)
	if c.Request.Method == http.MethodPost {
		if err != nil || len(params) != 0 || c.Request.ParseForm() != nil {
			c.String(http.StatusBadRequest, "fail")
			return
		}
		params = c.Request.PostForm
	}
	if err != nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}
	for _, values := range params {
		if len(values) != 1 {
			c.String(http.StatusBadRequest, "fail")
			return
		}
	}
	if err := service.DefaultPaymentService.AcceptEpayNotify(c.Request.Context(), params); err != nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}
	c.String(http.StatusOK, "success")
}

// HandleEpusdtNotify EPUSDT 异步回调通知网关
func HandleEpusdtNotify(c *gin.Context) {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10))
	dec.UseNumber()
	var payload map[string]interface{}
	if err := dec.Decode(&payload); err != nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}
	if err := service.DefaultPaymentService.AcceptEpusdtNotify(c.Request.Context(), payload); err != nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}
	c.String(http.StatusOK, "ok")
}
