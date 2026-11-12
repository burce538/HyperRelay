package api

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/internal/master/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func telegramBindKey(uid uint) string {
	return service.TelegramBindKey(uid)
}

type telegramBindChallenge = service.TelegramBindChallenge

var errTelegramBindRejected = service.ErrTelegramBindRejected

func consumeTelegramBinding(db *gorm.DB, uid uint, token string, telegramID int64, now time.Time) error {
	ctx := db.Statement.Context
	if ctx == nil {
		ctx = db.Statement.Context
	}
	return service.DefaultNotifyService.ConsumeTelegramBindingAt(ctx, uid, token, telegramID, now)
}

// HandleUserTelegramBind 生成 Telegram 绑定指令或解绑 (Station 9)
func HandleUserTelegramBind(c *gin.Context) {
	current, _ := c.Get(middleware.ContextUserKey)
	uid := current.(*model.User).ID
	var request struct {
		TelegramID *int64 `json:"telegram_id"`
	}
	if c.Query("telegram_id") != "" || (c.Request.ContentLength != 0 &&
		(c.ShouldBindJSON(&request) != nil || request.TelegramID != nil)) {
		FailStatus(c, http.StatusBadRequest, -1, "请使用面板生成的一次性绑定指令")
		return
	}
	unbind := c.Query("unbind") == "1" || c.Query("unbind") == "true"
	message, err := service.DefaultNotifyService.RequestTelegramBind(c.Request.Context(), uid, unbind)

	c.Header("Cache-Control", "no-store")
	if errors.Is(err, service.ErrTelegramBindRejected) {
		Fail(c, message)
	} else if err != nil {
		FailStatus(c, http.StatusServiceUnavailable, 503, "Telegram 绑定暂不可用")
	} else {
		SuccessMsg(c, message)
	}
}

// HandleTelegramWebhook Telegram Bot 消息推送与绑定回调 (Station 9)
func HandleTelegramWebhook(c *gin.Context) {
	if c.Request.Method == http.MethodGet {
		c.JSON(http.StatusOK, gin.H{"ok": true, "msg": "HyperRelay Telegram Webhook active"})
		return
	}
	secret, err := service.DefaultNotifyService.GetTelegramWebhookSecret(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"ok": false})
		return
	}
	headers := c.Request.Header.Values("X-Telegram-Bot-Api-Secret-Token")
	if secret == "" || len(headers) != 1 || subtle.ConstantTimeCompare([]byte(headers[0]), []byte(secret)) != 1 {
		c.JSON(http.StatusForbidden, gin.H{"ok": false})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var update service.TelegramUpdate
	if c.ShouldBindJSON(&update) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"ok": false})
		return
	}
	if err := service.ProcessTelegramUpdate(c.Request.Context(), update); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"ok": false})
		return
	}
	// Invalid, duplicate and expired commands require no webhook redelivery.
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
