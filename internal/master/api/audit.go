package api

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

func inferAuditTarget(c *gin.Context) (string, string) {
	fullPath := c.FullPath()
	if fullPath == "" {
		fullPath = c.Request.URL.Path
	}
	for _, key := range []string{"id", "rule_id", "key", "handle", "order_no", "gid"} {
		if v := strings.TrimSpace(c.Param(key)); v != "" {
			return inferAuditResource(fullPath), v
		}
	}
	return inferAuditResource(fullPath), ""
}

func inferAuditResource(path string) string {
	switch {
	case strings.Contains(path, "/kv/"):
		return "setting"
	case strings.Contains(path, "/backup/"):
		return "backup"
	case strings.Contains(path, "/terminal"):
		return "node_terminal"
	case strings.Contains(path, "/node/"):
		return "node"
	case strings.Contains(path, "/shop/order"):
		return "order"
	case strings.Contains(path, "/shop/plan"):
		return "plan"
	case strings.Contains(path, "/shop/redeem"):
		return "redeem"
	case strings.Contains(path, "/aff/log"):
		return "affiliate"
	case strings.Contains(path, "/devicegroup"):
		return "device_group"
	case strings.Contains(path, "/usergroup"):
		return "user_group"
	case strings.Contains(path, "/forward"):
		return "forward_rule"
	case strings.Contains(path, "/user"):
		return "user"
	default:
		return "admin"
	}
}

// AdminAuditMiddleware 自动记录管理员所有成功的写操作（POST/PUT/DELETE/PATCH）
func AdminAuditMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		method := c.Request.Method
		if method != http.MethodPost && method != http.MethodPut && method != http.MethodDelete && method != http.MethodPatch {
			c.Next()
			return
		}
		// 跳过纯只读搜索 POST 接口
		if strings.HasSuffix(c.FullPath(), "/search_rules") || strings.HasSuffix(c.FullPath(), "/diagnose") {
			c.Next()
			return
		}

		var rawBody []byte
		if c.Request.Body != nil {
			rawBody, _ = io.ReadAll(io.LimitReader(c.Request.Body, 16<<10))
			c.Request.Body = io.NopCloser(io.MultiReader(bytes.NewReader(rawBody), c.Request.Body))
		}

		c.Next()

		if c.Writer.Status() >= 400 {
			return
		}
		uVal, exists := c.Get(middleware.ContextUserKey)
		if !exists {
			return
		}
		admin, ok := uVal.(*model.User)
		if !ok || !admin.Admin {
			return
		}
		route := c.FullPath()
		if route == "" {
			route = c.Request.URL.Path
		}
		action := method + " " + strings.TrimPrefix(route, "/api/v1")
		targetType, targetID := inferAuditTarget(c)
		detail := service.SanitizeAuditPayload(rawBody)
		service.RecordAuditLog(c.Request.Context(), admin.ID, admin.Username, action, targetType, targetID, detail, c.ClientIP())
	}
}

// HandleAdminAuditLogs 分页查询管理员操作审计日志
func HandleAdminAuditLogs(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	rows, total, err := service.ListAuditLogs(c.Request.Context(), service.AuditLogQuery{
		Admin:   c.Query("admin"),
		Action:  c.Query("action"),
		Keyword: c.Query("keyword"),
		Page:    page,
		Size:    size,
	})
	if err != nil {
		Fail(c, "查询审计日志失败")
		return
	}
	Success(c, gin.H{
		"list":  rows,
		"total": total,
		"page":  max(1, page),
		"size":  min(100, max(1, size)),
	})
}
