package api

import (
	"net/http"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleClientConfigV2 节点/设备组调试配置接口 (对应前端 "查看节点配置（调试用）") (Station 15)
func HandleClientConfigV2(c *gin.Context) {
	token := c.Query("token")
	if token == "" {
		token = c.Query("t")
	}
	if token == "" {
		c.IndentedJSON(http.StatusOK, gin.H{
			"code": -1,
			"msg":  "缺少 token 参数",
		})
		return
	}

	data, err := service.DefaultDeviceGroupService.GetClientDebugConfig(c.Request.Context(), token)
	if err != nil {
		c.IndentedJSON(http.StatusOK, gin.H{
			"code": -1,
			"msg":  err.Error(),
		})
		return
	}

	c.IndentedJSON(http.StatusOK, gin.H{
		"code": 0,
		"data": data,
		"msg":  "ok",
	})
}
