package router

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"hyperrelay/internal/master/api"
	"hyperrelay/internal/master/config"
	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

// SetupRouter 构建并配置完整的 Gin HTTP 引擎与路由树
func SetupRouter(cfg *config.Config) *gin.Engine {
	if !cfg.Debug {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	if err := r.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		_ = r.SetTrustedProxies(nil)
		logrus.Warn("Invalid trusted proxies; using the direct peer address")
	}
	r.Use(middleware.SafeAccessLog(nil), middleware.SafeRecovery(nil), middleware.BrowserPolicy(cfg.AllowOrigins), middleware.ConfigBodyLimit())

	loginSource := middleware.NewAuthRateLimit(30, 15)
	loginAccount := middleware.NewAuthRateLimit(8, 15)
	registerSource := middleware.NewAuthRateLimit(12, 8)
	captchaGenerate := middleware.NewAuthRateLimit(20, 5)
	captchaCheck := middleware.NewAuthRateLimit(24, 15)
	resetReqLimit := middleware.NewAuthRateLimit(6, 15)
	resetConfirmLimit := middleware.NewAuthRateLimit(10, 15)

	// Prometheus 监控导出端点（需在系统设置 metrics_config 或 METRICS_TOKEN 中启用并鉴权）
	r.GET("/metrics", api.HandlePrometheusMetrics)

	// 挂载 REST API
	v1 := r.Group("/api/v1")
	{
		// 游客及公开配置
		v1.GET("/guest/kv/:key", api.HandleGuestKV)
		v1.GET("/guest/telegram/webhook", api.HandleTelegramWebhook)
		v1.POST("/guest/telegram/webhook", api.HandleTelegramWebhook)
		v1.POST("/auth/login", loginSource.BySource, api.HandleLogin(loginAccount))
		v1.POST("/auth/register", registerSource.BySource, api.HandleRegister)
		v1.POST("/auth/logout", api.HandleLogout)
		v1.POST("/auth/password/reset-request", resetReqLimit.BySource, api.HandleTelegramPasswordResetRequest(resetReqLimit))
		v1.POST("/auth/password/reset-confirm", resetConfirmLimit.BySource, api.HandleTelegramPasswordResetConfirm(resetConfirmLimit))
		v1.GET("/auth/captcha/get", captchaGenerate.BySource, api.HandleGetCaptcha)
		v1.POST("/auth/captcha/get", captchaGenerate.BySource, api.HandleGetCaptcha)
		v1.POST("/auth/captcha/check", captchaCheck.BySource, api.HandleCheckCaptcha)

		// 系统与状态
		v1.GET("/system/info", api.HandleSystemInfo)
		v1.GET("/system/info/queue", middleware.AuthRequired(), middleware.AdminRequired(), api.HandleQueueInfo)
		v1.GET("/system/node/status", middleware.AuthRequired(), func(c *gin.Context) {
			user := c.MustGet(middleware.ContextUserKey).(*model.User)
			c.Header("Cache-Control", "no-store")
			c.JSON(http.StatusOK, gin.H{"code": 0, "data": service.GlobalNodeManager.GetStatusList(user)})
		})

		// 探针 WebSocket 实时通道 (tz.html 与 tz2.html)
		v1.GET("/system/node/status_ws_pull", middleware.StatusWebSocketAuth(), api.HandleStatusWebSocket(true))
		v1.GET("/system/node/status_ws", middleware.StatusWebSocketAuth(), api.HandleStatusWebSocket(false))

		// 网页交互式终端 WebSocket 通道 (terminal.html)
		v1.GET("/system/node/terminal_ws/:sessionId", middleware.WebSocketAuth(service.TerminalWebSocketProtocol), middleware.AdminRequired(), api.HandleNodeTerminalWS)
		v1.POST("/system/node/terminal", middleware.AuthRequired(), middleware.AdminRequired(), api.AdminAuditMiddleware(), api.HandleNodeTerminalSession)
		v1.POST("/system/node/terminal/:handle", middleware.AuthRequired(), middleware.AdminRequired(), api.AdminAuditMiddleware(), api.HandleNodeTerminalSession)

		// 探针看板控制与维护接口 (tz.html 与 tz2.html)
		v1.PUT("/system/node/weight/:gid/:handle", middleware.AuthRequired(), middleware.AdminRequired(), api.AdminAuditMiddleware(), api.HandleSetNodeWeight)
		v1.POST("/system/node/kick/:handle", middleware.AuthRequired(), middleware.AdminRequired(), api.AdminAuditMiddleware(), api.HandleKickNode)
		v1.POST("/system/node/kick/offline", middleware.AuthRequired(), middleware.AdminRequired(), api.AdminAuditMiddleware(), api.HandleKickOfflineNodes)
		v1.POST("/system/node/update", middleware.AuthRequired(), middleware.AdminRequired(), api.AdminAuditMiddleware(), api.HandleUpdateNodeClient)
		v1.GET("/system/node/update/:id", middleware.AuthRequired(), middleware.AdminRequired(), api.HandleNodeUpdateStatus)

		// 节点 WebSocket 控制信道与配置接口
		v1.GET("/client/ws", func(c *gin.Context) {
			service.GlobalNodeManager.HandleWebSocketConnection(c.Writer, c.Request, c.ClientIP())
		})
		v1.GET("/client/config_v2", api.HandleClientConfigV2)
		v1.GET("/client/config", api.HandleClientConfigV2)

		// 支付与收银台通道
		v1.GET("/payment/cashier", api.HandleRetiredPayment)
		v1.GET("/payment/simulate", api.HandleRetiredPayment)
		v1.GET("/payment/epay/notify", api.HandleEpayNotify)
		v1.POST("/payment/epay/notify", api.HandleEpayNotify)
		v1.POST("/payment/epusdt/notify", api.HandleEpusdtNotify)
		v1.GET("/payment/epay/return", func(c *gin.Context) {
			c.Redirect(http.StatusFound, "/#/orders")
		})

		// 用户鉴权路由
		userAuthed := v1.Group("/user")
		userAuthed.Use(middleware.AuthRequired())
		{
			userAuthed.GET("/info", api.HandleGetUserInfo)
			userAuthed.POST("/renew", api.HandleUserRenew)
			userAuthed.POST("/reset_password", api.HandleResetPassword)
			userAuthed.POST("/update_column", api.HandleUpdateColumn)
			userAuthed.GET("/statistic", api.HandleUserStatistic)
			userAuthed.GET("/kv/:key", api.HandleUserKV)
			userAuthed.GET("/notification/settings", api.HandleNotificationSettingsGet)
			userAuthed.PUT("/notification/settings", api.HandleNotificationSettingsPut)
			userAuthed.GET("/aff/config", api.HandleUserAffConfig)
			userAuthed.GET("/aff/log", api.HandleUserAffLog)
			userAuthed.POST("/aff/deposit", api.HandleUserAffDeposit)
			userAuthed.POST("/telegram/bind", api.HandleUserTelegramBind)
			userAuthed.POST("/2fa/setup", api.HandleTOTPSetup)
			userAuthed.POST("/2fa/enable", api.HandleTOTPEnable)
			userAuthed.POST("/2fa/disable", api.HandleTOTPDisable)

			// 转发规则
			userAuthed.GET("/forward", api.HandleGetForwardRules)
			userAuthed.PUT("/forward", api.HandleCreateForwardRule)
			userAuthed.POST("/forward", api.HandleCreateForwardRule)
			userAuthed.POST("/forward/:id", api.HandleUpdateForwardRule)
			userAuthed.DELETE("/forward", api.HandleDeleteForwardRule)
			userAuthed.DELETE("/forward/:id", api.HandleDeleteForwardRule)
			userAuthed.POST("/forward/batch_create", api.HandleBatchCreateForwardRules)
			userAuthed.POST("/forward/batch_change", api.HandleBatchChangeForwardRules)
			userAuthed.POST("/forward/reset_traffic", api.HandleForwardResetTraffic)
			userAuthed.POST("/forward/search_rules", api.HandleSearchForwardRules)
			userAuthed.POST("/forward/batch_update", api.HandleBatchUpdateForwardRules)
			userAuthed.GET("/forward/:id/diagnose", api.HandleForwardDiagnose)
			userAuthed.POST("/forward/:id/diagnose", api.HandleForwardDiagnose)
			userAuthed.GET("/forward/folder", api.HandleForwardFolderList)
			userAuthed.PUT("/forward/folder", api.HandleForwardFolderSave)
			userAuthed.DELETE("/forward/folder", api.HandleForwardFolderDelete)
			userAuthed.POST("/forward/folder/bind", api.HandleForwardFolderBind)

			// 设备组与单端隧道
			userAuthed.GET("/devicegroup", api.HandleDeviceGroupList)
			userAuthed.PUT("/devicegroup", api.HandleDeviceGroupCreate)
			userAuthed.POST("/devicegroup/:id", api.HandleDeviceGroupUpdate)
			userAuthed.DELETE("/devicegroup", api.HandleDeviceGroupDelete)
			userAuthed.POST("/devicegroup/:id/reset_token", api.HandleDeviceGroupResetToken)
			userAuthed.POST("/devicegroup/reset_traffic", api.HandleDeviceGroupResetTraffic)
			userAuthed.POST("/devicegroup/reorder", api.HandleAdminReorder("devicegroup"))
			userAuthed.POST("/devicegroup/looking_glass", api.HandleLookingGlass)

			// 商城与订单
			userAuthed.GET("/shop/plan", api.HandleGetPlans)
			userAuthed.POST("/shop/purchase", api.HandlePurchasePlan)
			userAuthed.GET("/shop/redeem", api.HandleRedeemCode)
			userAuthed.POST("/shop/redeem", api.HandleRedeemCode)
			userAuthed.GET("/shop/order", api.HandleUserOrders)
			userAuthed.GET("/shop/payment_info", api.HandleGetPaymentInfo)
			userAuthed.POST("/shop/deposit", api.HandleUserShopDeposit)
			userAuthed.GET("/shop/get_deposit/:order_no", api.HandleUserShopGetDeposit)
			userAuthed.POST("/shop/order/:order_no/cancel", api.HandleUserOrderCancel)
		}

		// 管理员鉴权路由
		adminAuthed := v1.Group("/admin")
		adminAuthed.Use(middleware.AuthRequired(), middleware.AdminRequired(), api.AdminAuditMiddleware())
		{
			adminAuthed.GET("/kv/:key", api.HandleGetKV)
			adminAuthed.PUT("/kv/:key", api.HandlePutKV)
			adminAuthed.GET("/audit_logs", api.HandleAdminAuditLogs)
			adminAuthed.GET("/backup/list", api.HandleAdminBackupList)
			adminAuthed.POST("/backup/now", api.HandleAdminBackupNow)
			adminAuthed.GET("/user", api.HandleAdminUserList)
			adminAuthed.PUT("/user", api.HandleAdminUserCreate)
			adminAuthed.POST("/user/:id", api.HandleAdminUserUpdate)
			adminAuthed.DELETE("/user", api.HandleAdminUserDelete)
			adminAuthed.POST("/user/:id/reset_password", api.HandleResetPassword)
			adminAuthed.POST("/user/:id/reset_2fa", api.HandleAdminResetTOTP)
			adminAuthed.GET("/usergroup", api.HandleAdminUserGroupList)
			adminAuthed.PUT("/usergroup", api.HandleAdminUserGroupCreate)
			adminAuthed.POST("/usergroup/:id", api.HandleAdminUserGroupUpdate)
			adminAuthed.DELETE("/usergroup", api.HandleAdminUserGroupDelete)
			adminAuthed.DELETE("/usergroup/:id", api.HandleAdminUserGroupDelete)

			adminAuthed.GET("/devicegroup", api.HandleDeviceGroupList)
			adminAuthed.GET("/devicegroup/:id/rule_status", api.HandleNodeRuleStatus)
			adminAuthed.PUT("/devicegroup", api.HandleDeviceGroupCreate)
			adminAuthed.POST("/devicegroup/:id", api.HandleDeviceGroupUpdate)
			adminAuthed.DELETE("/devicegroup", api.HandleDeviceGroupDelete)
			adminAuthed.POST("/devicegroup/:id/reset_token", api.HandleDeviceGroupResetToken)
			adminAuthed.POST("/devicegroup/reset_traffic", api.HandleDeviceGroupResetTraffic)
			adminAuthed.POST("/devicegroup/reorder", api.HandleAdminReorder("devicegroup"))

			adminAuthed.GET("/shop/plan", api.HandleAdminShopPlanList)
			adminAuthed.PUT("/shop/plan", api.HandleAdminShopPlanCreate)
			adminAuthed.POST("/shop/plan/:id", api.HandleAdminShopPlanUpdate)
			adminAuthed.POST("/shop/plan/:id/push", api.HandleAdminShopPlanPush)
			adminAuthed.POST("/shop/plan/reorder", api.HandleAdminReorder("plan"))
			adminAuthed.DELETE("/shop/plan", api.HandleAdminShopPlanDelete)

			adminAuthed.POST("/usergroup/reorder", api.HandleAdminReorder("usergroup"))

			adminAuthed.GET("/shop/order", api.HandleAdminShopOrderList)
			adminAuthed.POST("/shop/order/accounting", api.HandleAdminShopOrderAccounting)
			adminAuthed.POST("/shop/order/:id/manual_callback", api.HandleAdminShopOrderManualCallback)
			adminAuthed.DELETE("/shop/order", api.HandleAdminShopOrderDelete)

			adminAuthed.GET("/shop/redeem", api.HandleAdminShopRedeemList)
			adminAuthed.POST("/shop/redeem/import", api.HandleAdminShopRedeemImport)
			adminAuthed.DELETE("/shop/redeem", api.HandleAdminShopRedeemDelete)
			adminAuthed.GET("/statistic", api.HandleAdminStatistic)
			adminAuthed.GET("/aff/log", api.HandleAdminAffLogList)
			adminAuthed.POST("/aff/log/accounting", api.HandleAdminAffLogAccounting)
			adminAuthed.DELETE("/aff/log", api.HandleAdminAffLogDelete)

			adminAuthed.GET("/user/delete_unused", api.HandleAdminUserDeleteUnused)
			adminAuthed.DELETE("/user/delete_unused", api.HandleAdminUserDeleteUnused)
			adminAuthed.GET("/user/delete_unused_rules", api.HandleAdminUserDeleteUnusedRules)
			adminAuthed.DELETE("/user/delete_unused_rules", api.HandleAdminUserDeleteUnusedRules)
			adminAuthed.POST("/forward/batch_update", api.HandleAdminBatchUpdateForwardRules)
			adminAuthed.DELETE("/forward", api.HandleDeleteForwardRule)
			adminAuthed.POST("/user/:id/forward/search_rules", api.HandleSearchForwardRules)
			adminAuthed.POST("/user/:id/forward/batch_update", api.HandleBatchUpdateForwardRules)
			adminAuthed.POST("/user/:id/forward/batch_change", api.HandleBatchChangeForwardRules)
			adminAuthed.GET("/user/:id/forward", api.HandleGetForwardRules)
			adminAuthed.PUT("/user/:id/forward", api.HandleCreateForwardRule)
			adminAuthed.POST("/user/:id/forward", api.HandleCreateForwardRule)
			adminAuthed.POST("/user/:id/forward/:rule_id", api.HandleUpdateForwardRule)
			adminAuthed.DELETE("/user/:id/forward", api.HandleDeleteForwardRule)
			adminAuthed.DELETE("/user/:id/forward/:rule_id", api.HandleDeleteForwardRule)
			adminAuthed.POST("/user/:id/forward/batch_create", api.HandleBatchCreateForwardRules)
			adminAuthed.POST("/user/:id/forward/reset_traffic", api.HandleForwardResetTraffic)
			adminAuthed.GET("/user/:id/forward/:rule_id/diagnose", api.HandleForwardDiagnose)
			adminAuthed.POST("/user/:id/forward/:rule_id/diagnose", api.HandleForwardDiagnose)
			adminAuthed.GET("/user/:id/forward/folder", api.HandleForwardFolderList)
			adminAuthed.PUT("/user/:id/forward/folder", api.HandleForwardFolderSave)
			adminAuthed.DELETE("/user/:id/forward/folder", api.HandleForwardFolderDelete)
			adminAuthed.POST("/user/:id/forward/folder/bind", api.HandleForwardFolderBind)

			adminAuthed.GET("/devicegroup/folder", api.HandleDeviceGroupFolderList)
			adminAuthed.PUT("/devicegroup/folder", api.HandleDeviceGroupFolderSave)
			adminAuthed.DELETE("/devicegroup/folder", api.HandleDeviceGroupFolderDelete)
			adminAuthed.POST("/devicegroup/folder/bind", api.HandleDeviceGroupFolderBind)
		}
	}

	// 挂载静态前端资源 (public 目录)
	htmlPath := cfg.HTMLPath
	if _, err := os.Stat(htmlPath); err == nil {
		r.Static("/assets", filepath.Join(htmlPath, "assets"))
		r.Static("/download", filepath.Join(htmlPath, "download"))
		r.StaticFile("/tz.html", filepath.Join(htmlPath, "tz.html"))
		r.StaticFile("/tz2.html", filepath.Join(htmlPath, "tz2.html"))
		r.StaticFile("/terminal.html", filepath.Join(htmlPath, "terminal.html"))
		r.StaticFile("/favicon.ico", filepath.Join(htmlPath, "favicon.ico"))

		consolePath := filepath.Join(htmlPath, "console")
		r.GET("/console", func(c *gin.Context) {
			c.Redirect(http.StatusPermanentRedirect, "/console/")
		})
		r.StaticFile("/console/", filepath.Join(consolePath, "index.html"))
		r.Static("/console/assets", filepath.Join(consolePath, "assets"))

		docsPath := filepath.Join(htmlPath, "docs")
		if _, err := os.Stat(docsPath); err == nil {
			r.GET("/docs", func(c *gin.Context) {
				c.Redirect(http.StatusPermanentRedirect, "/docs/")
			})
			r.Static("/docs", docsPath)
		}

		// 默认入口与 SPA 回退
		r.NoRoute(func(c *gin.Context) {
			if strings.HasPrefix(c.Request.URL.Path, "/api/") {
				c.JSON(http.StatusOK, gin.H{"code": 404, "msg": "API route not found"})
				return
			}
			if strings.HasPrefix(c.Request.URL.Path, "/console/") || strings.HasPrefix(c.Request.URL.Path, "/docs/") {
				c.Status(http.StatusNotFound)
				return
			}
			c.File(filepath.Join(htmlPath, "index.html"))
		})
	}

	return r
}
