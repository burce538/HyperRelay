package api

import (
	"strconv"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleAdminReorder 实体排序 (支持 plan、usergroup、devicegroup 等实体的拖拽显示次序更新)
func HandleAdminReorder(modelName string) gin.HandlerFunc {
	return func(c *gin.Context) {
		uVal, exists := c.Get(middleware.ContextUserKey)
		var currentUser *model.User
		if exists && uVal != nil {
			currentUser = uVal.(*model.User)
		}

		var req struct {
			IDs       []uint `json:"ids"`
			ShowOrder []int  `json:"show_order"`
		}
		if err := c.ShouldBindJSON(&req); err == nil {
			for i, id := range req.IDs {
				if i < len(req.ShowOrder) {
					switch modelName {
					case "plan":
						_ = service.DefaultPlanService.UpdatePlanOrder(c.Request.Context(), id, req.ShowOrder[i])
					case "usergroup":
						_ = service.DefaultUserGroupService.UpdateGroupOrder(c.Request.Context(), id, req.ShowOrder[i])
					case "devicegroup":
						folderID, _ := strconv.Atoi(c.Query("folder_id"))
						_ = service.DefaultDeviceGroupService.UpdateGroupOrder(c.Request.Context(), currentUser, folderID, id, req.ShowOrder[i])
					}
				}
			}
		}
		SuccessMsg(c, "排序更新成功")
	}
}
