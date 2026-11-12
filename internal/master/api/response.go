package api

import (
	"net/http"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"

	"github.com/gin-gonic/gin"
)

// Success 返回成功的 JSON 响应 (code: 0, msg: "ok")
func Success(c *gin.Context, data ...interface{}) {
	res := gin.H{
		"code": 0,
		"msg":  "ok",
	}
	if len(data) > 0 {
		res["data"] = data[0]
	}
	c.JSON(http.StatusOK, res)
}

// SuccessMsg 返回带自定义文本的成功响应 (code: 0, msg: msg)
func SuccessMsg(c *gin.Context, msg string, data ...interface{}) {
	res := gin.H{
		"code": 0,
		"msg":  msg,
	}
	if len(data) > 0 {
		res["data"] = data[0]
	}
	c.JSON(http.StatusOK, res)
}

// SuccessPage 返回带总数的分页列表响应 (code: 0, data: list, count: total, msg: "ok")
func SuccessPage(c *gin.Context, list interface{}, total int64) {
	c.JSON(http.StatusOK, gin.H{
		"code":  0,
		"data":  list,
		"count": total,
		"msg":   "ok",
	})
}

// SuccessBatch 返回批处理成功响应 (code: 0, msg: msg, count: count, rejected_count: rejectedCount)
func SuccessBatch(c *gin.Context, msg string, count, rejectedCount int) {
	c.JSON(http.StatusOK, gin.H{
		"code":           0,
		"msg":            msg,
		"count":          count,
		"rejected_count": rejectedCount,
	})
}

// Fail 返回常规业务错误响应 (code: -1, msg: msg)
func Fail(c *gin.Context, msg string) {
	c.JSON(http.StatusOK, gin.H{
		"code": -1,
		"msg":  msg,
	})
}

// FailCode 返回指定业务错误码的响应 (code: code, msg: msg)
func FailCode(c *gin.Context, code int, msg string) {
	c.JSON(http.StatusOK, gin.H{
		"code": code,
		"msg":  msg,
	})
}

// FailError 返回统一的错误响应
func FailError(c *gin.Context, err error) {
	if err == nil {
		Success(c)
		return
	}
	Fail(c, err.Error())
}

// FailStatus 返回指定 HTTP 状态码的错误响应
func FailStatus(c *gin.Context, httpStatus int, code int, msg string) {
	c.JSON(httpStatus, gin.H{
		"code": code,
		"msg":  msg,
	})
}

// Unauthorized 返回统一的未登录/会话过期响应 (code: 401, msg: "未登录", logout: true)
func Unauthorized(c *gin.Context, msg ...string) {
	text := "未登录"
	if len(msg) > 0 && msg[0] != "" {
		text = msg[0]
	}
	c.JSON(http.StatusOK, gin.H{
		"code":   401,
		"msg":    text,
		"logout": true,
	})
}

// CurrentUser 从 Gin 上下文中获取当前已鉴权登录的用户对象 (未登录返回 nil)
func CurrentUser(c *gin.Context) *model.User {
	if val, exists := c.Get(middleware.ContextUserKey); exists && val != nil {
		if u, ok := val.(*model.User); ok {
			return u
		}
	}
	return nil
}

// RequireUser 强类型提取当前登录用户，如果未鉴权或获取失败自动下发 401 Unauthorized 响应并返回 false
func RequireUser(c *gin.Context) (*model.User, bool) {
	u := CurrentUser(c)
	if u == nil {
		Unauthorized(c)
		return nil, false
	}
	return u, true
}
