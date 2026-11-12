package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleAdminShopRedeemList 兑换码列表 (支持分页、字段排序与检索过滤 - Station 14)
func HandleAdminShopRedeemList(c *gin.Context) {
	planID, _ := strconv.ParseInt(c.Query("plan_id"), 10, 64)
	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("size"))

	var filterMap map[string]interface{}
	if filterJSON := c.Query("filter"); filterJSON != "" {
		_ = json.Unmarshal([]byte(filterJSON), &filterMap)
	}

	opt := service.RedeemListOption{
		Code:      c.Query("code"),
		PlanID:    planID,
		FilterMap: filterMap,
		SortField: c.Query("sort_field"),
		SortType:  c.Query("sort_type"),
		Page:      page,
		Size:      size,
	}

	codes, total, err := service.DefaultRedeemService.ListRedeemCodes(c.Request.Context(), opt)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessPage(c, codes, total)
}

// HandleAdminShopRedeemImport 批量导入卡密 (Station 14)
func HandleAdminShopRedeemImport(c *gin.Context) {
	var req struct {
		PlanID        int64       `json:"plan_id"`
		DiscountRatio interface{} `json:"discount_ratio"`
		Count         int         `json:"count"`
		Codes         []string    `json:"codes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	ratioStr := service.ParseDecimalString(req.DiscountRatio)
	successCount, err := service.DefaultRedeemService.BatchImportCodes(c.Request.Context(), req.PlanID, ratioStr, req.Count, req.Codes)
	if err != nil {
		Fail(c, "导入失败: "+err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"code":  0,
		"msg":   fmt.Sprintf("成功导入 %d 条兑换码", successCount),
		"count": successCount,
	})
}

// HandleAdminShopRedeemDelete 删除卡密 (Station 14)
func HandleAdminShopRedeemDelete(c *gin.Context) {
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
		if err := service.DefaultRedeemService.DeleteCodes(c.Request.Context(), ids); err != nil {
			Fail(c, "删除失败: "+err.Error())
			return
		}
	}
	SuccessMsg(c, "删除成功")
}
