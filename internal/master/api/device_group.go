package api

import (
	"encoding/json"
	"io"
	"strconv"
	"strings"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleDeviceGroupList 设备组/节点列表 (Station 5, Station 15)
func HandleDeviceGroupList(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	var currentUser *model.User
	if exists && uVal != nil {
		currentUser = uVal.(*model.User)
	}

	isUserRoute := strings.Contains(c.FullPath(), "/user/devicegroup") || strings.Contains(c.Request.URL.Path, "/user/devicegroup")
	isUserQuery := isUserRoute || (currentUser != nil && !currentUser.Admin)
	affectUIDStr := c.Query("uid")
	var targetUser *model.User
	if affectUIDStr != "" && currentUser != nil && currentUser.Admin {
		if aUID, err := strconv.ParseInt(affectUIDStr, 10, 64); err == nil && aUID > 0 {
			if u, err := service.DefaultUserService.GetUserInfo(c.Request.Context(), uint(aUID)); err == nil {
				targetUser = u
			}
		}
	}

	opt := service.DeviceGroupListOption{
		CurrentUser: currentUser,
		TargetUser:  targetUser,
		IsUserQuery: isUserQuery,
		FolderIDStr: c.Query("folder_id"),
	}

	res, err := service.DefaultDeviceGroupService.ListDeviceGroups(c.Request.Context(), opt)
	if err != nil {
		Fail(c, "获取设备组列表失败: "+err.Error())
		return
	}

	SuccessPage(c, res, int64(len(res)))
}

// HandleDeviceGroupCreate 创建设备组
func HandleDeviceGroupCreate(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	var currentUser *model.User
	if exists && uVal != nil {
		currentUser = uVal.(*model.User)
	}

	var req service.DeviceGroupSaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	group := req.ToModel()
	if group.Name == "" {
		Fail(c, "设备组名称不能为空")
		return
	}

	folderID := req.FolderID
	if folderID == 0 {
		fid, _ := strconv.Atoi(c.Query("folder_id"))
		folderID = uint(fid)
	}

	isUserRoute := strings.Contains(c.FullPath(), "/user/devicegroup") || strings.Contains(c.Request.URL.Path, "/user/devicegroup")
	created, err := service.DefaultDeviceGroupService.CreateDeviceGroup(c.Request.Context(), currentUser, &group, folderID, isUserRoute)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	Success(c, created)
}

// HandleDeviceGroupUpdate 更新设备组 (Station 5, Station 15)
func HandleDeviceGroupUpdate(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	var currentUser *model.User
	if exists && uVal != nil {
		currentUser = uVal.(*model.User)
	}

	idStr := c.Param("id")
	id, _ := strconv.Atoi(idStr)

	var req service.DeviceGroupUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "配置格式无效")
		return
	}

	if _, err := service.DefaultDeviceGroupService.UpdateDeviceGroup(c.Request.Context(), currentUser, id, req); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "更新成功")
}

// HandleDeviceGroupDelete 删除设备组 (Station 5, Station 15)
func HandleDeviceGroupDelete(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	var currentUser *model.User
	if exists && uVal != nil {
		currentUser = uVal.(*model.User)
	}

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
	if len(req.IDs) == 0 {
		Fail(c, "请选择要删除的设备组")
		return
	}
	if err := service.DefaultDeviceGroupService.DeleteDeviceGroups(c.Request.Context(), currentUser, req.IDs); err != nil {
		Fail(c, "删除失败")
		return
	}
	SuccessMsg(c, "删除成功")
}

// HandleDeviceGroupResetToken 重置设备组 Token (Station 15)
func HandleDeviceGroupResetToken(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	var currentUser *model.User
	if exists && uVal != nil {
		currentUser = uVal.(*model.User)
	}

	idStr := c.Param("id")
	id, _ := strconv.Atoi(idStr)
	newToken, err := service.DefaultDeviceGroupService.ResetToken(c.Request.Context(), currentUser, id)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	Success(c, newToken)
}

// HandleDeviceGroupResetTraffic 重置设备组流量 (Station 15)
func HandleDeviceGroupResetTraffic(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	var currentUser *model.User
	if exists && uVal != nil {
		currentUser = uVal.(*model.User)
	}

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
	if len(req.IDs) == 0 {
		Fail(c, "请选择要清空流量的设备组")
		return
	}
	if err := service.DefaultDeviceGroupService.ResetTraffic(c.Request.Context(), currentUser, req.IDs); err != nil {
		Fail(c, err.Error())
		return
	}
	SuccessMsg(c, "重置成功")
}
