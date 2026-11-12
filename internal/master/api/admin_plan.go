package api

import (
	"encoding/json"
	"io"
	"strconv"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleAdminShopPlanList 管理端套餐列表 (Station 13)
func HandleAdminShopPlanList(c *gin.Context) {
	plans, err := service.DefaultPlanService.ListPlans(c.Request.Context())
	if err != nil {
		Fail(c, "获取套餐列表失败: "+err.Error())
		return
	}
	SuccessPage(c, plans, int64(len(plans)))
}

// HandleAdminShopPlanCreate 创建套餐 (Station 13)
func HandleAdminShopPlanCreate(c *gin.Context) {
	var req service.PlanSaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}
	p, err := service.DefaultPlanService.CreatePlan(c.Request.Context(), req)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	Success(c, p)
}

// HandleAdminShopPlanUpdate 更新套餐 (Station 13)
func HandleAdminShopPlanUpdate(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		Fail(c, "无效的套餐 ID")
		return
	}
	var req service.PlanSaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	_, err = service.DefaultPlanService.UpdatePlan(c.Request.Context(), id, req)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	SuccessMsg(c, "更新成功")
}

// HandleAdminShopPlanDelete 删除套餐 (Station 13)
func HandleAdminShopPlanDelete(c *gin.Context) {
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

	if err := service.DefaultPlanService.DeletePlans(c.Request.Context(), ids); err != nil {
		Fail(c, "删除失败: "+err.Error())
		return
	}
	SuccessMsg(c, "删除成功")
}

// HandleAdminShopPlanPush 将套餐配置批量推送到已有持有者 (Station 13)
func HandleAdminShopPlanPush(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		Fail(c, "无效的套餐 ID")
		return
	}
	var req struct {
		UpdateTraffic  bool `json:"update_traffic"`
		UpdateGroup    bool `json:"update_group"`
		UpdateMaxRules bool `json:"update_max_rules"`
		UpdateLimits   bool `json:"update_limits"`
	}
	_ = c.ShouldBindJSON(&req)

	if err := service.DefaultPlanService.PushPlanToHolders(c.Request.Context(), id, req.UpdateTraffic, req.UpdateGroup, req.UpdateMaxRules, req.UpdateLimits); err != nil {
		Fail(c, err.Error())
		return
	}
	SuccessMsg(c, "更新成功")
}
