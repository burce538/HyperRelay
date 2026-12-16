package api

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
)

// HandleAdminBackupList 查看自动备份配置与已有备份列表
func HandleAdminBackupList(c *gin.Context) {
	Success(c, service.ListDatabaseBackups(c.Request.Context()))
}

// HandleAdminBackupNow 管理员立即触发一次 SQLite 一致性热备
func HandleAdminBackupNow(c *gin.Context) {
	fi, err := service.RunDatabaseBackup(c.Request.Context(), "manual")
	if err != nil {
		Fail(c, err.Error())
		return
	}
	SuccessMsg(c, "数据库热备完成", fi)
}

// HandlePrometheusMetrics 导出受令牌保护的 Prometheus /metrics 指标
func HandlePrometheusMetrics(c *gin.Context) {
	cfg := service.GetMetricsConfig(c.Request.Context())
	if !cfg.Enable || cfg.Token == "" {
		c.String(http.StatusNotFound, "metrics endpoint disabled\n")
		return
	}

	provided := strings.TrimSpace(c.Query("token"))
	if auth := strings.TrimSpace(c.GetHeader("Authorization")); auth != "" {
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			provided = strings.TrimSpace(auth[7:])
		}
	}
	if len(provided) == 0 || subtle.ConstantTimeCompare([]byte(provided), []byte(cfg.Token)) != 1 {
		c.Header("WWW-Authenticate", `Bearer realm="hyperrelay-metrics"`)
		c.String(http.StatusUnauthorized, "unauthorized\n")
		return
	}

	c.Header("Cache-Control", "no-store")
	c.Data(http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(service.RenderPrometheusMetrics(c.Request.Context())))
}
