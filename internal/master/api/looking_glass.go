package api

import (
	"strings"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleLookingGlass 执行节点网络拨测 (ping) (Station 18)
func HandleLookingGlass(c *gin.Context) {
	var uid uint = 0
	current, exists := c.Get(middleware.ContextUserKey)
	if exists && current != nil {
		uid = current.(*model.User).ID
	}

	var req struct {
		Handle string `json:"handle"`
		Method string `json:"method"`
		Target string `json:"target"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Target) == "" {
		Fail(c, "请输入有效的目标地址")
		return
	}

	fullMsg, err := service.DefaultTelemetryService.ExecuteLookingGlass(c.Request.Context(), uid, req.Handle, req.Method, req.Target)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, fullMsg, fullMsg)
}
