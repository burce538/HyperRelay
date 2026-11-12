package api

import (
	"strconv"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleAdminUserGroupList 用户组列表 (Station 11)
func HandleAdminUserGroupList(c *gin.Context) {
	groups, err := service.DefaultUserGroupService.ListGroups(c.Request.Context())
	if err != nil {
		Fail(c, err.Error())
		return
	}
	SuccessPage(c, groups, int64(len(groups)))
}

// HandleAdminUserGroupCreate 创建用户组 (Station 11)
func HandleAdminUserGroupCreate(c *gin.Context) {
	var req struct {
		ID   interface{} `json:"id"`
		Name string      `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	var customIDPtr *int64
	if req.ID != nil {
		var customID int64 = -1
		switch v := req.ID.(type) {
		case float64:
			customID = int64(v)
		case string:
			customID, _ = strconv.ParseInt(v, 10, 64)
		}
		if customID >= 0 {
			customIDPtr = &customID
		}
	}

	g, err := service.DefaultUserGroupService.CreateGroup(c.Request.Context(), customIDPtr, req.Name)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "创建成功", g)
}

// HandleAdminUserGroupUpdate 更新用户组 (Station 11)
func HandleAdminUserGroupUpdate(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		Fail(c, "无效的用户组 ID")
		return
	}

	var req service.UserGroupUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	if err := service.DefaultUserGroupService.UpdateGroup(c.Request.Context(), id, req); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "更新成功")
}

// HandleAdminUserGroupDelete 删除用户组 (Station 11)
func HandleAdminUserGroupDelete(c *gin.Context) {
	var req struct {
		IDs []uint `json:"ids"`
	}
	_ = c.ShouldBindJSON(&req)

	if len(req.IDs) == 0 {
		if idStr := c.Param("id"); idStr != "" {
			if id, err := strconv.Atoi(idStr); err == nil {
				req.IDs = append(req.IDs, uint(id))
			}
		}
	}

	if err := service.DefaultUserGroupService.DeleteGroups(c.Request.Context(), req.IDs); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "删除成功")
}
