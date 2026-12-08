package api

import (
	"encoding/json"
	"net/http"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// Guest and user routes expose only the settings the panel needs to render.
func HandleGuestKV(c *gin.Context) {
	if c.Param("key") != "site_info" {
		FailStatus(c, http.StatusNotFound, 404, "配置不存在")
		return
	}
	HandleGetKV(c)
}

func HandleUserKV(c *gin.Context) {
	if c.Param("key") == "site_notice" {
		HandleGetKV(c)
		return
	}
	if c.Param("key") == "telegram_bot" {
		cfg, err := service.DefaultConfigService.GetTelegramBotConfig(c.Request.Context())
		if err != nil {
			Fail(c, err.Error())
			return
		}
		username, _ := service.NormalizeTelegramBotUsername(cfg.BotUsername)
		payload, _ := json.Marshal(gin.H{
			"enable":       cfg.Enable,
			"bot_username": username,
		})
		Success(c, string(payload))
		return
	}
	HandleGuestKV(c)
}

// HandleGetKV 获取 KV 配置
func HandleGetKV(c *gin.Context) {
	key := c.Param("key")
	val, err := service.DefaultConfigService.GetKV(c.Request.Context(), key)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	Success(c, val)
}

// HandlePutKV 设置 KV 配置 (管理员)
func HandlePutKV(c *gin.Context) {
	key := c.Param("key")
	rawBytes, err := c.GetRawData()
	if err != nil {
		Fail(c, "读取请求失败: "+err.Error())
		return
	}

	if err := service.DefaultConfigService.PutKV(c.Request.Context(), key, rawBytes); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "保存成功")
}
