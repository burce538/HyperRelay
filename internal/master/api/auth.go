package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"
	"hyperrelay/pkg/cache"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	"github.com/wenlng/go-captcha/captcha"
)

type LoginReq struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
	TOTPCode string `json:"totp_code"`
}

type RegisterReq struct {
	Username   string `json:"username" binding:"required"`
	Password   string `json:"password" binding:"required"`
	InviteCode string `json:"invite_code"`
	CaptchaKey string `json:"captcha_key"`
}

// HandleLogin 登录
func HandleLogin(accountLimit *middleware.AuthRateLimit) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req LoginReq
		if err := c.ShouldBindJSON(&req); err != nil || len(req.Username) > 255 || len(req.Password) > 1024 {
			Fail(c, "用户名或密码格式无效")
			return
		}
		if !accountLimit.Allow(c, strings.ToLower(strings.TrimSpace(req.Username))) {
			return
		}

		_, token, err := service.DefaultUserService.LoginWithTOTP(c.Request.Context(), req.Username, req.Password, req.TOTPCode)
		if err != nil {
			if errors.Is(err, service.ErrTOTPRequired) {
				c.Header("Cache-Control", "no-store")
				c.JSON(http.StatusOK, gin.H{
					"code": 4020,
					"msg":  err.Error(),
					"data": gin.H{"totp_required": true},
				})
				return
			}
			failAuth(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		SuccessMsg(c, "登录成功", token)
	}
}

// HandleRegister 用户注册
func HandleRegister(c *gin.Context) {
	var req RegisterReq
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Username) > 255 || len(req.Password) > 72 ||
		len(req.InviteCode) > 255 || len(req.CaptchaKey) > 128 {
		Fail(c, "注册参数格式无效")
		return
	}

	svcReq := &service.RegisterRequest{
		Username:   req.Username,
		Password:   req.Password,
		InviteCode: req.InviteCode,
		CaptchaKey: req.CaptchaKey,
	}

	_, token, err := service.DefaultUserService.Register(c.Request.Context(), svcReq)
	if err != nil {
		failAuth(c, err)
		return
	}

	c.Header("Cache-Control", "no-store")
	SuccessMsg(c, "注册成功", token)
}

func failAuth(c *gin.Context, err error) {
	if errors.Is(err, service.ErrAuthUnavailable) {
		FailStatus(c, http.StatusServiceUnavailable, 503, err.Error())
		return
	}
	Fail(c, err.Error())
}

// HandleLogout 登出
func HandleLogout(c *gin.Context) {
	if err := service.DefaultUserService.Logout(c.Request.Context(), middleware.RequestSessionToken(c)); err != nil {
		failAuth(c, service.ErrAuthUnavailable)
		return
	}
	SuccessMsg(c, "已成功登出")
}

// HandleGetUserInfo 获取当前登录用户信息
func HandleGetUserInfo(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	if !exists {
		Unauthorized(c)
		return
	}
	authUser := uVal.(*model.User)

	user, err := service.DefaultUserService.GetUserInfo(c.Request.Context(), authUser.ID)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	Success(c, user)
}

// HandleUpdateColumn 更新用户单列字段
func HandleUpdateColumn(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	if !exists {
		Unauthorized(c)
		return
	}
	user := uVal.(*model.User)

	var req struct {
		Column string      `json:"column"`
		Value  interface{} `json:"value"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		Fail(c, "参数错误")
		return
	}

	if err := service.DefaultUserService.UpdateUserColumn(c.Request.Context(), user.ID, req.Column, req.Value); err != nil {
		Fail(c, err.Error())
		return
	}

	SuccessMsg(c, "更新成功")
}

// HandleResetPassword 重置密码 (支持普通用户自改密码与管理员为指定用户重置密码)
func HandleResetPassword(c *gin.Context) {
	uVal, exists := c.Get(middleware.ContextUserKey)
	if !exists {
		Unauthorized(c)
		return
	}
	currentUser := uVal.(*model.User)

	var req struct {
		OldPassword     string `json:"old_password"`
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	_ = c.ShouldBindJSON(&req)

	// 1. 管理员为指定用户重置密码: POST /api/v1/admin/user/:id/reset_password
	if targetIDStr := c.Param("id"); targetIDStr != "" {
		targetID, err := strconv.Atoi(targetIDStr)
		if err != nil || targetID <= 0 {
			Fail(c, "目标用户 ID 无效")
			return
		}

		newPwd, err := service.DefaultUserService.AdminResetPassword(c.Request.Context(), currentUser, uint(targetID), req.NewPassword)
		if err != nil {
			Fail(c, err.Error())
			return
		}

		c.Header("Cache-Control", "no-store")
		if c.Query("return_to") == "console" {
			if req.NewPassword == "" {
				SuccessMsg(c, "密码重置成功", gin.H{"password": newPwd})
			} else {
				SuccessMsg(c, "密码重置成功")
			}
			return
		}
		username := ""
		if targetUser, err := service.DefaultUserService.GetUserInfo(c.Request.Context(), uint(targetID)); err == nil && targetUser != nil {
			username = targetUser.Username
		}
		SuccessMsg(c, fmt.Sprintf("用户 %s 密码已重置为: %s", username, newPwd))
		return
	}

	// 2. 普通用户自行修改密码: POST /api/v1/user/reset_password
	if req.OldPassword == "" && req.CurrentPassword != "" {
		req.OldPassword = req.CurrentPassword
	}

	token := c.GetHeader("Authorization")
	if scheme, value, found := strings.Cut(token, " "); found && strings.EqualFold(scheme, "Bearer") {
		token = value
	}
	if token == "" {
		token = c.GetHeader("Token")
	}
	if token == "" {
		token = c.Query("token")
	}

	newPwd, err := service.DefaultUserService.ChangePassword(c.Request.Context(), currentUser.ID, req.OldPassword, req.NewPassword, token)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	if req.NewPassword == "" {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{
			"code": 0,
			"msg":  "密码修改成功",
			"data": gin.H{"password": newPwd},
		})
		return
	}
	SuccessMsg(c, "密码修改成功")
}

// HandleGetCaptcha 行为点选验证码生成 (wenlng/go-captcha 真实点选图形与目标字符)
func HandleGetCaptcha(c *gin.Context) {
	if cache.GlobalCache == nil {
		failAuth(c, service.ErrAuthUnavailable)
		return
	}
	capt := captcha.GetCaptcha()
	dots, b64, tb64, _, err := capt.Generate()
	if err != nil {
		logrus.Errorf("[Captcha] 生成验证码失败: %v", err)
		Fail(c, "生成验证码失败")
		return
	}

	// 将验证码点选目标点序列持久化至缓存，有效期 5 分钟
	key := middleware.GenerateToken()
	if err := cache.GlobalCache.Set(c.Request.Context(), "captcha:"+key, dots, 5*time.Minute); err != nil {
		failAuth(c, service.ErrAuthUnavailable)
		return
	}

	// 严格契约：前端直接读取 top-level 的 captcha_key, image_base64, thumb_base64
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"code":         0,
		"captcha_key":  key,
		"image_base64": b64,
		"thumb_base64": tb64,
		"msg":          "ok",
	})
}

// HandleCheckCaptcha 行为点选验证码校验 (容差半径 15px 断言)
func HandleCheckCaptcha(c *gin.Context) {
	// 前端使用 application/x-www-form-urlencoded 或 json 提交: dots=120,45,210,80&key=...
	key := c.PostForm("key")
	dotsStr := c.PostForm("dots")

	if key == "" && dotsStr == "" {
		var req struct {
			Key  string `json:"key"`
			Dots string `json:"dots"`
		}
		if err := c.ShouldBindJSON(&req); err == nil {
			key = req.Key
			dotsStr = req.Dots
		}
	}

	if key == "" || dotsStr == "" || len(key) > 128 || len(dotsStr) > 256 {
		Fail(c, "人机验证参数缺失")
		return
	}

	if cache.GlobalCache == nil {
		failAuth(c, service.ErrAuthUnavailable)
		return
	}
	// Each image permits one answer. The panel fetches a new one after failure.
	dotsJSON, err := cache.GlobalCache.Take(c.Request.Context(), "captcha:"+key)
	if errors.Is(err, cache.ErrNil) {
		Fail(c, "验证码已过期，请刷新重试")
		return
	}
	if err != nil {
		failAuth(c, service.ErrAuthUnavailable)
		return
	}

	var targetDots map[int]captcha.CharDot
	if err := json.Unmarshal([]byte(dotsJSON), &targetDots); err != nil {
		Fail(c, "校验数据解析异常")
		return
	}

	// 解析用户点击的坐标点序列 "x1,y1,x2,y2..."
	coords := strings.Split(dotsStr, ",")
	if len(coords)%2 != 0 || len(coords)/2 != len(targetDots) {
		Fail(c, "人机验证点选数量不匹配")
		return
	}

	type Point struct {
		X int64
		Y int64
	}
	var clicks []Point
	for i := 0; i < len(coords); i += 2 {
		x, err1 := strconv.ParseInt(strings.TrimSpace(coords[i]), 10, 64)
		y, err2 := strconv.ParseInt(strings.TrimSpace(coords[i+1]), 10, 64)
		if err1 != nil || err2 != nil {
			Fail(c, "坐标格式不正确")
			return
		}
		clicks = append(clicks, Point{X: x, Y: y})
	}

	// 逐个比对点选坐标与字符目标坐标 (容差半径 15px)
	padding := int64(15)
	for i, click := range clicks {
		target, ok := targetDots[i]
		if !ok {
			Fail(c, "验证数据异常")
			return
		}

		matched := captcha.CheckPointDistWithPadding(
			click.X, click.Y,
			int64(target.Dx), int64(target.Dy),
			int64(target.Width), int64(target.Height),
			padding,
		)
		if !matched {
			Fail(c, "人机验证失败，请重新点击")
			return
		}
	}

	if err := cache.GlobalCache.Set(c.Request.Context(), "captcha_verified:"+key, "1", 10*time.Minute); err != nil {
		failAuth(c, service.ErrAuthUnavailable)
		return
	}

	c.Header("Cache-Control", "no-store")
	SuccessMsg(c, "人机验证成功", gin.H{"success": true})
}

// HandleSystemInfo 系统基础信息与脱机企业永久商业授权模拟
func HandleSystemInfo(c *gin.Context) {
	info := service.DefaultTelemetryService.GetSystemInfo(c.Request.Context())
	Success(c, info)
}

// HandleQueueInfo 系统分布式队列状态信息
func HandleQueueInfo(c *gin.Context) {
	info, err := service.DefaultTelemetryService.GetQueueInfo(c.Request.Context())
	if err != nil {
		Fail(c, err.Error())
		return
	}
	Success(c, info)
}

// HandleUserStatistic 用户流量统计总览 (Station 17 / Dashboard)
func HandleUserStatistic(c *gin.Context) {
	uVal, _ := c.Get(middleware.ContextUserKey)
	authUser := uVal.(*model.User)

	stats, err := service.DefaultUserService.GetUserStatistic(c.Request.Context(), authUser.ID)
	if err != nil {
		Fail(c, err.Error())
		return
	}

	Success(c, stats)
}
