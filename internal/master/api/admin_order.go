package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleAdminShopOrderList 订单列表 (支持分页、字段排序与检索过滤 - Station 12)
func HandleAdminShopOrderList(c *gin.Context) {
	filter := ParseOrderFilter(c, nil)
	orders, total, err := service.DefaultOrderService.ListOrders(c.Request.Context(), filter)
	if err != nil {
		Fail(c, "获取订单列表失败: "+err.Error())
		return
	}

	// 格式兼容化 (redeem -> OrderType_PurchaseByBalance, paid -> OrderStatus_Finished)
	for i := range orders {
		if orders[i].Type == "redeem" || orders[i].Type == "" {
			orders[i].Type = "OrderType_PurchaseByBalance"
		}
		if orders[i].Status == "paid" || orders[i].Status == "" {
			orders[i].Status = "OrderStatus_Finished"
		}
	}

	SuccessPage(c, orders, total)
}

// HandleAdminShopOrderAccounting 手动记账 (Station 12)
func HandleAdminShopOrderAccounting(c *gin.Context) {
	var req struct {
		UID     int64       `json:"uid"`
		Message string      `json:"message"`
		Amount  interface{} `json:"amount"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.UID <= 0 {
		Fail(c, "参数错误")
		return
	}
	var amt float64
	switch v := req.Amount.(type) {
	case float64:
		amt = v
	case float32:
		amt = float64(v)
	case int:
		amt = float64(v)
	case int64:
		amt = float64(v)
	case string:
		amt, _ = strconv.ParseFloat(v, 64)
	}
	if amt == 0 {
		Fail(c, "记账金额不能为 0")
		return
	}

	if _, err := service.DefaultOrderService.ManualAccounting(c.Request.Context(), req.UID, amt, req.Message); err != nil {
		Fail(c, err.Error())
		return
	}
	SuccessMsg(c, "记账成功")
}

// HandleAdminShopOrderManualCallback 手动补单 (Station 12)
func HandleAdminShopOrderManualCallback(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 0)
	if err != nil || id == 0 {
		FailStatus(c, http.StatusBadRequest, -1, "订单 ID 无效")
		return
	}
	if err := service.DefaultOrderService.ManualCallback(c.Request.Context(), uint(id)); err != nil {
		FailStatus(c, http.StatusConflict, -1, "订单无法补单")
		return
	}

	SuccessMsg(c, "补单成功")
}

// HandleAdminShopOrderDelete 批量删除订单 (Station 12)
func HandleAdminShopOrderDelete(c *gin.Context) {
	bodyBytes, _ := io.ReadAll(c.Request.Body)
	var ids []uint
	var objReq struct {
		IDs []uint `json:"ids"`
	}
	if err := json.Unmarshal(bodyBytes, &objReq); err == nil && len(objReq.IDs) > 0 {
		ids = objReq.IDs
	} else if err := json.Unmarshal(bodyBytes, &ids); err == nil {
		// parsed as []uint
	}
	if len(ids) > 0 {
		_ = service.DefaultOrderService.DeleteOrders(c.Request.Context(), ids)
	}
	SuccessMsg(c, "删除成功")
}
