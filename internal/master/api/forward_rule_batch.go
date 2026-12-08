package api

import (
	"fmt"
	"strconv"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleBatchUpdateForwardRules 批量更新转发规则属性 (暂停/启用、设备组变更、配置覆盖)
func HandleBatchUpdateForwardRules(c *gin.Context) {
	handleBatchUpdateForwardRules(c, false)
}

func HandleAdminBatchUpdateForwardRules(c *gin.Context) {
	handleBatchUpdateForwardRules(c, true)
}

func handleBatchUpdateForwardRules(c *gin.Context, acrossUsers bool) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	var items []service.BatchUpdateItem
	if err := c.ShouldBindJSON(&items); err != nil {
		Fail(c, "参数格式错误")
		return
	}

	targetUID := int64(user.ID)
	if acrossUsers {
		if !user.Admin {
			FailStatus(c, 403, 403, "需要管理员权限")
			return
		}
		targetUID = 0
	}
	if user.Admin && c.Param("id") != "" {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			Fail(c, "无效用户 ID")
			return
		}
		targetUID = id
	}
	if err := service.DefaultForwardRuleService.BatchUpdateRules(c.Request.Context(), user, targetUID, items); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "更新成功")
}

// HandleBatchCreateForwardRules 批量导入转发规则
func HandleBatchCreateForwardRules(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	targetUID := int64(user.ID)
	if user.Admin {
		if idStr := c.Param("id"); idStr != "" && idStr != "0" {
			if uid, err := strconv.ParseInt(idStr, 10, 64); err == nil && uid > 0 {
				targetUID = uid
			}
		}
	}

	var req service.BatchCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	var folderID uint
	if folderIDStr := c.Query("folder_id"); folderIDStr != "" {
		if fID, err := strconv.ParseUint(folderIDStr, 10, 64); err == nil && fID > 0 {
			folderID = uint(fID)
		}
	}

	createdCount, rejectedCount, err := service.DefaultForwardRuleService.BatchCreateRules(c.Request.Context(), user, targetUID, folderID, req)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessBatch(c, fmt.Sprintf("成功批量导入 %d 条规则", createdCount), createdCount, rejectedCount)
}

// HandleBatchChangeForwardRules 批量导入（修改）：根据端口匹配修改已有规则
func HandleBatchChangeForwardRules(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	targetUID := int64(user.ID)
	if user.Admin {
		if idStr := c.Param("id"); idStr != "" && idStr != "0" {
			if uid, err := strconv.ParseInt(idStr, 10, 64); err == nil && uid > 0 {
				targetUID = uid
			}
		}
	}

	var req service.BatchChangeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	updatedCount, rejectedCount, err := service.DefaultForwardRuleService.BatchChangeRules(c.Request.Context(), user, targetUID, req)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessBatch(c, fmt.Sprintf("已成功按端口匹配并更新 %d 条规则", updatedCount), updatedCount, rejectedCount)
}
