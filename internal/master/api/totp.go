package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleTOTPSetup 生成两步验证密钥与 otpauth URI
func HandleTOTPSetup(c *gin.Context) {
	user, ok := RequireUser(c)
	if !ok {
		return
	}
	data, err := service.SetupTOTP(c.Request.Context(), user.ID)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	c.Header("Cache-Control", "no-store")
	Success(c, data)
}

// HandleTOTPEnable 校验 6 位验证码并开启两步验证
func HandleTOTPEnable(c *gin.Context) {
	user, ok := RequireUser(c)
	if !ok {
		return
	}
	var req struct {
		Code string `json:"code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "请输入 6 位动态验证码")
		return
	}
	codes, err := service.EnableTOTP(c.Request.Context(), user.ID, req.Code)
	if err != nil {
		Fail(c, err.Error())
		return
	}
	c.Header("Cache-Control", "no-store")
	SuccessMsg(c, "两步验证已开启，请妥善保存备用恢复码", gin.H{"recovery_codes": codes})
}

// HandleTOTPDisable 校验当前密码与动态口令/恢复码后关闭两步验证
func HandleTOTPDisable(c *gin.Context) {
	user, ok := RequireUser(c)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password" binding:"required"`
		Code     string `json:"code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "请输入当前密码与验证码")
		return
	}
	if err := service.DisableTOTP(c.Request.Context(), user.ID, req.Password, req.Code); err != nil {
		Fail(c, err.Error())
		return
	}
	SuccessMsg(c, "两步验证已关闭")
}

// HandleAdminResetTOTP 管理员强制解除指定用户的两步验证
func HandleAdminResetTOTP(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		Fail(c, "无效的用户 ID")
		return
	}
	if err := service.AdminResetTOTP(c.Request.Context(), uint(id)); err != nil {
		Fail(c, err.Error())
		return
	}
	SuccessMsg(c, "已重置该用户的两步验证")
}

// HandleTelegramPasswordResetRequest 请求通过已绑定的 Telegram 发送密码重置验证码
func HandleTelegramPasswordResetRequest(accountLimit *middleware.AuthRateLimit) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Username string `json:"username" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || len(req.Username) > 255 {
			Fail(c, "请输入有效的用户名")
			return
		}
		if accountLimit != nil && !accountLimit.Allow(c, strings.ToLower(strings.TrimSpace(req.Username))) {
			return
		}
		if err := service.RequestTelegramPasswordReset(c.Request.Context(), req.Username); err != nil {
			if errors.Is(err, service.ErrTelegramBotDisabled) {
				FailStatus(c, http.StatusServiceUnavailable, 503, err.Error())
				return
			}
			Fail(c, err.Error())
			return
		}
		SuccessMsg(c, "如果该账号已绑定 Telegram，重置验证码已发送至您的 Telegram（10 分钟内有效）")
	}
}

// HandleTelegramPasswordResetConfirm 校验 Telegram 验证码并重置密码
func HandleTelegramPasswordResetConfirm(accountLimit *middleware.AuthRateLimit) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Username    string `json:"username" binding:"required"`
			Code        string `json:"code" binding:"required"`
			NewPassword string `json:"new_password" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || len(req.Username) > 255 || len(req.Code) > 16 || len(req.NewPassword) > 1024 {
			Fail(c, "参数格式无效")
			return
		}
		if accountLimit != nil && !accountLimit.Allow(c, strings.ToLower(strings.TrimSpace(req.Username))) {
			return
		}
		if err := service.ConfirmTelegramPasswordReset(c.Request.Context(), req.Username, req.Code, req.NewPassword); err != nil {
			Fail(c, err.Error())
			return
		}
		SuccessMsg(c, "密码已重置，请使用新密码登录")
	}
}
