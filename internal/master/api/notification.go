package api

import (
	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleNotificationSettingsGet 获取通知配置 (供 /#/user/info 页面渲染各事件通知开关)
func HandleNotificationSettingsGet(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	settings, err := service.DefaultNotifyService.GetNotificationSettings(c.Request.Context(), user.ID)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	Success(c, settings)
}

// HandleNotificationSettingsPut 保存通知配置
func HandleNotificationSettingsPut(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	user := uVal.(*model.User)

	var settings []model.UserNotificationSetting
	if err := c.ShouldBindJSON(&settings); err != nil {
		Fail(c, "参数错误: "+err.Error())
		return
	}

	if err := service.DefaultNotifyService.SaveNotificationSettings(c.Request.Context(), user.ID, settings); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "保存成功")
}
