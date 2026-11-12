package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleGetForwardRules 获取当前用户的转发规则列表 (Station 6: Forward Rules)
func HandleGetForwardRules(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	targetUID := int64(user.ID)
	// 仅在明确是管理员代管路由 (/admin/user/:id/forward) 时，才切换为 targetUID
	if user.Admin && c.Param("id") != "" && c.Param("id") != "0" {
		if uid, err := strconv.ParseInt(c.Param("id"), 10, 64); err == nil && uid > 0 {
			targetUID = uid
		}
	}

	var filters map[string][]string
	if raw := c.Query("filter"); raw != "" && json.Unmarshal([]byte(raw), &filters) != nil {
		Fail(c, "筛选条件无效")
		return
	}

	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("size"))
	if size <= 0 {
		size = 20
	}

	descend := c.Query("descend")
	if c.Query("desc") != "" {
		descend = c.Query("desc")
	}

	rules, total, err := service.DefaultForwardRuleService.ListRules(
		c.Request.Context(),
		user,
		targetUID,
		c.Query("folder_id"),
		c.Query("id"),
		filters,
		c.Query("order"),
		descend,
		page,
		size,
	)
	if err != nil {
		Fail(c, "规则查询失败")
		return
	}

	SuccessPage(c, rules, total)
}

// HandleCreateForwardRule 创建新转发规则
func HandleCreateForwardRule(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	var req service.ForwardRuleSaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	targetUID := int64(user.ID)
	if user.Admin {
		if idStr := c.Param("id"); idStr != "" && idStr != "0" {
			if uid, err := strconv.ParseInt(idStr, 10, 64); err == nil && uid > 0 {
				targetUID = uid
			}
		}
	}

	folderID, _ := strconv.ParseUint(c.Query("folder_id"), 10, strconv.IntSize)
	rule, err := service.DefaultForwardRuleService.CreateRule(c.Request.Context(), user, targetUID, uint(folderID), req)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "创建成功", rule)
}

// HandleUpdateForwardRule 更新转发规则
func HandleUpdateForwardRule(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	idStr := c.Param("rule_id")
	if idStr == "" {
		idStr = c.Param("id")
	}
	id, err := strconv.Atoi(idStr)
	if err != nil {
		Fail(c, "无效的规则ID")
		return
	}

	var req service.ForwardRuleSaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	if _, err := service.DefaultForwardRuleService.UpdateRule(c.Request.Context(), user, id, req); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "更新成功")
}

// HandleDeleteForwardRule 删除转发规则
func HandleDeleteForwardRule(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	var req struct {
		IDs []int `json:"ids"`
	}
	_ = c.ShouldBindJSON(&req)

	idStr := c.Param("rule_id")
	ownerID, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if c.FullPath() == "/api/v1/user/forward/:id" {
		idStr = c.Param("id")
		ownerID = 0
	}
	if idStr != "" {
		if id, err := strconv.Atoi(idStr); err == nil {
			req.IDs = append(req.IDs, id)
		}
	}

	if len(req.IDs) == 0 {
		Fail(c, "请先选择要删除的规则")
		return
	}

	if err := service.DefaultForwardRuleService.DeleteRules(c.Request.Context(), user, ownerID, req.IDs); err != nil {
		Fail(c, "规则删除失败: "+err.Error())
		return
	}

	SuccessMsg(c, "删除成功")
}

// HandleForwardResetTraffic 清空/重置指定转发规则的流量统计
func HandleForwardResetTraffic(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	var req struct {
		IDs []uint `json:"ids"`
	}
	_ = c.ShouldBindJSON(&req)

	if len(req.IDs) == 0 {
		if idStr := c.Query("id"); idStr != "" {
			if id, err := strconv.ParseUint(idStr, 10, 64); err == nil {
				req.IDs = append(req.IDs, uint(id))
			}
		}
	}

	if len(req.IDs) == 0 {
		Fail(c, "请先选择需要清空流量的规则")
		return
	}

	targetUID := int64(user.ID)
	if affectIDStr := c.Param("id"); affectIDStr != "" && user.Admin {
		if aID, err := strconv.ParseInt(affectIDStr, 10, 64); err == nil && aID > 0 {
			targetUID = aID
		}
	}

	if err := service.DefaultForwardRuleService.ResetTraffic(c.Request.Context(), user, targetUID, req.IDs); err != nil {
		Fail(c, "清空流量失败: "+err.Error())
		return
	}

	SuccessMsg(c, "清空流量成功")
}

// HandleForwardDiagnose 诊断转发规则连通性、节点状态与目标信息
func HandleForwardDiagnose(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	idStr := c.Param("id")
	if ruleIDStr := c.Param("rule_id"); ruleIDStr != "" {
		idStr = ruleIDStr
	}

	ruleID, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil || ruleID == 0 {
		Fail(c, "无效的规则 ID")
		return
	}

	diagnoseData, err := service.DefaultForwardRuleService.DiagnoseRule(c.Request.Context(), user, ruleID)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	Success(c, diagnoseData)
}

// HandleSearchForwardRules 跨用户/全站检索转发规则 (供 /#/admin/users 规则检索模态框调用)
func HandleSearchForwardRules(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	var req service.SearchRuleRequest
	_ = c.ShouldBindJSON(&req)

	targetUID := int64(0)
	targetUIDStr := c.Param("id")
	if targetUIDStr != "" && targetUIDStr != "0" {
		if uid, err := strconv.ParseInt(targetUIDStr, 10, 64); err == nil && uid > 0 {
			targetUID = uid
		}
	} else if !user.Admin {
		targetUID = int64(user.ID)
	}

	dtoList, err := service.DefaultForwardRuleService.SearchRules(c.Request.Context(), user, targetUID, req)
	if err != nil {
		FailStatus(c, http.StatusServiceUnavailable, -1, "规则查询暂不可用")
		return
	}

	SuccessPage(c, dtoList, int64(len(dtoList)))
}
