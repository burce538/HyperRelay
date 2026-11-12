package api

import (
	"errors"
	"net/http"
	"strconv"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleAdminUserList 用户列表 (支持分页、字段排序与检索过滤 - Station 10)
func HandleAdminUserList(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("size"))

	opt := service.UserListOption{
		ID:        c.Query("id"),
		Username:  c.Query("username"),
		FilterStr: c.Query("filter"),
		OrderCol:  c.Query("order"),
		OrderDesc: c.Query("desc") == "1",
		Page:      page,
		Size:      size,
	}

	users, totalCount, err := service.DefaultUserService.AdminListUsers(c.Request.Context(), opt)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessPage(c, users, totalCount)
}

// HandleAdminUserCreate 创建用户 (Station 10)
func HandleAdminUserCreate(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Username == "" {
		Fail(c, "请输入用户名")
		return
	}

	newUser, err := service.DefaultUserService.AdminCreateUser(c.Request.Context(), req.Username)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "创建成功，默认密码 123456", newUser)
}

// HandleAdminUserUpdate 更新用户 (Station 10)
func HandleAdminUserUpdate(c *gin.Context) {
	idStr := c.Param("id")
	id, _ := strconv.Atoi(idStr)

	var req service.AdminUserUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数格式错误")
		return
	}

	if _, err := service.DefaultUserService.AdminUpdateUser(c.Request.Context(), id, req); err != nil {
		if errors.Is(err, service.ErrLimitsOutOfRange) {
			FailStatus(c, http.StatusBadRequest, -1, err.Error())
			return
		}
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "更新成功")
}

// HandleAdminUserDelete 删除用户 (Station 10)
func HandleAdminUserDelete(c *gin.Context) {
	var req struct {
		IDs []uint `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		FailStatus(c, http.StatusBadRequest, -1, "无效的用户列表")
		return
	}
	if err := service.DefaultUserService.AdminDeleteUsers(c.Request.Context(), req.IDs); err != nil {
		if errors.Is(err, service.ErrNoUsersToDelete) {
			SuccessMsg(c, "没有可删除用户")
			return
		}
		FailStatus(c, http.StatusServiceUnavailable, 503, "删除失败: "+err.Error())
		return
	}

	SuccessMsg(c, "删除成功")
}

// HandleAdminUserDeleteUnused 清理无效用户 (用户组与余额均为 0 的未付费普通用户 - Station 10)
func HandleAdminUserDeleteUnused(c *gin.Context) {
	if c.Request.Method == "GET" {
		users, err := service.DefaultUserService.AdminGetUnusedUsers(c.Request.Context())
		if err != nil {
			Fail(c, err.Error())
			return
		}
		SuccessPage(c, users, int64(len(users)))
		return
	}

	if _, err := service.DefaultUserService.AdminCleanUnusedUsers(c.Request.Context()); err != nil {
		Fail(c, "清理失败: "+err.Error())
		return
	}
	SuccessMsg(c, "清理成功")
}

// HandleAdminUserDeleteUnusedRules 清理孤立规则 (清理用户或入口或出口已被删除的规则 - Station 10)
func HandleAdminUserDeleteUnusedRules(c *gin.Context) {
	if c.Request.Method == "GET" {
		orphaned, err := service.DefaultForwardRuleService.AdminGetOrphanedRules(c.Request.Context())
		if err != nil {
			Fail(c, err.Error())
			return
		}
		SuccessPage(c, orphaned, int64(len(orphaned)))
		return
	}

	if _, err := service.DefaultForwardRuleService.AdminCleanOrphanedRules(c.Request.Context()); err != nil {
		Fail(c, "清理失败: "+err.Error())
		return
	}
	SuccessMsg(c, "清理成功")
}
