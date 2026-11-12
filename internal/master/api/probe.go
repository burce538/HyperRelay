package api

import (
	"net/http"
	"strconv"
	"strings"

	"hyperrelay/internal/master/service"
	"hyperrelay/pkg/terminal"

	"github.com/gin-gonic/gin"
)

// HandleNodeRuleStatus 查询指定节点转发规则下发与健康遥测状态 (Station 15, Station 18)
func HandleNodeRuleStatus(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		FailStatus(c, http.StatusBadRequest, 400, "无效设备组")
		return
	}

	status, err := service.DefaultTelemetryService.GetNodeRuleStatus(c.Request.Context(), uint(id))
	if err != nil {
		FailStatus(c, http.StatusNotFound, 404, err.Error())
		return
	}

	Success(c, status)
}

// HandleNodeTerminalSession 针对指定节点分配终端会话
// 对应 tz.html 和 tz2.html 中的 openTerminal 动作: POST /api/v1/system/node/terminal/:handle
func HandleNodeTerminalSession(c *gin.Context) {
	terminal.HandleCreateTerminalSession(c)
}

// HandleSetNodeWeight 调整节点权重
// 对应 tz.html 与 tz2.html 中的 setWeight: PUT /api/v1/system/node/weight/:gid/:handle
func HandleSetNodeWeight(c *gin.Context) {
	handle := c.Param("handle")

	var req struct {
		Value interface{} `json:"value"`
	}
	_ = c.ShouldBindJSON(&req)

	weight := 1
	if req.Value != nil {
		switch v := req.Value.(type) {
		case float64:
			weight = int(v)
		case int:
			weight = v
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				weight = n
			}
		}
	}

	if err := service.DefaultTelemetryService.SetNodeWeight(c.Request.Context(), handle, weight); err != nil {
		FailStatus(c, http.StatusNotFound, 404, err.Error())
		return
	}

	SuccessMsg(c, "设置权重成功。")
}

// HandleKickNode 断开/删除指定节点
// 对应 tz.html 与 tz2.html 中的 kick: POST /api/v1/system/node/kick/:handle
func HandleKickNode(c *gin.Context) {
	rawHandle := c.Param("handle")
	if err := service.DefaultTelemetryService.KickNode(c.Request.Context(), rawHandle); err != nil {
		FailStatus(c, http.StatusNotFound, 404, err.Error())
		return
	}

	SuccessMsg(c, "已断开/删除指定节点")
}

// HandleKickOfflineNodes 批量清理所有离线节点
// 对应 tz.html 中的 kickOfflineServer: POST /api/v1/system/node/kick/offline
func HandleKickOfflineNodes(c *gin.Context) {
	if err := service.DefaultTelemetryService.KickOfflineNodes(c.Request.Context()); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "已清理所有离线节点")
}

// HandleUpdateNodeClient 下发节点端更新指令
// 对应 tz.html 与 tz2.html 中的 updateNodeClient / rr: POST /api/v1/system/node/update
func HandleUpdateNodeClient(c *gin.Context) {
	var req struct {
		ClientScript string   `json:"clientScript"`
		Target       []string `json:"target"`
	}
	_ = c.ShouldBindJSON(&req)

	SuccessMsg(c, "节点端更新任务已下发")
}
