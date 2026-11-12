package api

import (
	"encoding/json"
	"io"
	"strconv"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// ==========================================
// 规则文件夹控制器 (Station 6: Forward Rule Folders)
// ==========================================

// HandleForwardFolderList 规则文件夹列表
func HandleForwardFolderList(c *gin.Context) {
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

	folders, unclassifiedCount, err := service.DefaultForwardRuleService.ListRuleFolders(c.Request.Context(), targetUID)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	Success(c, gin.H{
		"folders":            folders,
		"unclassified_count": unclassifiedCount,
	})
}

// HandleForwardFolderSave 保存规则文件夹
func HandleForwardFolderSave(c *gin.Context) {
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

	var req struct {
		ID   uint   `json:"id"`
		Name string `json:"name"`
	}
	_ = c.ShouldBindJSON(&req)

	if err := service.DefaultForwardRuleService.SaveRuleFolder(c.Request.Context(), user, targetUID, req.ID, req.Name); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "保存成功")
}

// HandleForwardFolderDelete 删除规则文件夹
func HandleForwardFolderDelete(c *gin.Context) {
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

	var req struct {
		IDs []uint `json:"ids"`
	}
	_ = c.ShouldBindJSON(&req)

	if err := service.DefaultForwardRuleService.DeleteRuleFolders(c.Request.Context(), user, targetUID, req.IDs); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "删除成功")
}

// HandleForwardFolderBind 规则与文件夹绑定
func HandleForwardFolderBind(c *gin.Context) {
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

	var req struct {
		FolderID uint   `json:"folder_id"`
		ItemIDs  []uint `json:"item_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	if err := service.DefaultForwardRuleService.BindRulesToFolder(c.Request.Context(), user, targetUID, req.FolderID, req.ItemIDs); err != nil {
		Fail(c, "分组未修改: "+err.Error())
		return
	}

	SuccessMsg(c, "绑定成功")
}

// ==========================================
// 设备组文件夹控制器 (Station 5 & 15: Device Group Folders)
// ==========================================

// HandleDeviceGroupFolderList 设备组文件夹列表
func HandleDeviceGroupFolderList(c *gin.Context) {
	folders, unclassifiedCount, err := service.DefaultDeviceGroupFolderService.ListGroupFolders(c.Request.Context())
	if err != nil {
		Fail(c, err.Error())
		return
	}

	Success(c, gin.H{
		"folders":            folders,
		"unclassified_count": unclassifiedCount,
	})
}

// HandleDeviceGroupFolderSave 保存设备组文件夹
func HandleDeviceGroupFolderSave(c *gin.Context) {
	var req struct {
		ID   uint   `json:"id"`
		Name string `json:"name"`
	}
	_ = c.ShouldBindJSON(&req)

	if err := service.DefaultDeviceGroupFolderService.SaveGroupFolder(c.Request.Context(), req.ID, req.Name); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "保存成功")
}

// HandleDeviceGroupFolderDelete 删除设备组文件夹
func HandleDeviceGroupFolderDelete(c *gin.Context) {
	bodyBytes, _ := io.ReadAll(c.Request.Body)
	var req struct {
		IDs []uint `json:"ids"`
	}
	if err := json.Unmarshal(bodyBytes, &req); err != nil || len(req.IDs) == 0 {
		var directIDs []uint
		if err2 := json.Unmarshal(bodyBytes, &directIDs); err2 == nil {
			req.IDs = directIDs
		}
	}

	if err := service.DefaultDeviceGroupFolderService.DeleteGroupFolders(c.Request.Context(), req.IDs); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "删除成功")
}

// HandleDeviceGroupFolderBind 设备组文件夹绑定
func HandleDeviceGroupFolderBind(c *gin.Context) {
	var req struct {
		FolderID uint   `json:"folder_id"`
		ItemIDs  []uint `json:"item_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	if err := service.DefaultDeviceGroupFolderService.BindGroupsToFolder(c.Request.Context(), req.FolderID, req.ItemIDs); err != nil {
		Fail(c, "分组未修改: "+err.Error())
		return
	}

	SuccessMsg(c, "绑定成功")
}
