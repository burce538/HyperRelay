package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"hyperrelay/internal/master/model"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

type TelegramUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		From struct {
			ID  int64 `json:"id"`
			Bot bool  `json:"is_bot"`
		} `json:"from"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
		Text string `json:"text"`
	} `json:"message"`
}

type telegramEvent struct {
	kind          string
	group         uint
	chatID        int64
	owner         uint
	personalKinds []string
	text          string
}

func queuePersonalTelegram(owner uint, text string, kinds ...string) {
	queueTelegramEvent(telegramEvent{owner: owner, personalKinds: kinds, text: text})
}

var telegramEvents atomic.Pointer[chan telegramEvent]
var telegramBotToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)

var telegramClient = &http.Client{
	Timeout: 12 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func queueTelegramEvent(event telegramEvent) {
	if queue := telegramEvents.Load(); queue != nil {
		select {
		case *queue <- event:
		default:
			logrus.Warn("Telegram 通知队列已满")
		}
	}
}

// ProcessTelegramUpdate handles the same private binding command for webhooks and polling.
func ProcessTelegramUpdate(ctx context.Context, update TelegramUpdate) error {
	message := update.Message
	if message == nil || message.Chat.Type != "private" || message.From.ID <= 0 ||
		message.From.Bot || message.Chat.ID != message.From.ID {
		return nil
	}
	parts := strings.Fields(message.Text)
	if len(parts) == 0 || parts[0] != "/bind" {
		return nil
	}
	if len(parts) == 1 {
		queueTelegramEvent(telegramEvent{chatID: message.Chat.ID, text: "请在面板的个人中心获取一次性 Telegram 绑定指令。"})
		return nil
	}
	if len(parts) != 2 {
		return nil
	}
	id, token, found := strings.Cut(parts[1], ".")
	uid, parseErr := strconv.ParseUint(id, 10, strconv.IntSize)
	decoded, tokenErr := hex.DecodeString(token)
	if !found || parseErr != nil || uid == 0 || tokenErr != nil || len(decoded) != 24 {
		return nil
	}
	err := DefaultNotifyService.ConsumeTelegramBinding(ctx, uint(uid), token, message.From.ID)
	if errors.Is(err, ErrTelegramBindRejected) || errors.Is(err, gorm.ErrRecordNotFound) {
		logrus.WithField("uid", uid).Warn("Telegram 绑定指令无效、已过期或账号不可绑定，已忽略")
		return nil
	}
	if err == nil {
		queueTelegramEvent(telegramEvent{chatID: message.Chat.ID, text: "Telegram 关联成功。"})
	}
	return err
}

func telegramRequest(ctx context.Context, cfg TelegramBotConfig, method string, input any, result any) error {
	if !telegramBotToken.MatchString(cfg.Token) {
		return errors.New("Telegram Bot Token 格式无效")
	}
	baseURL := cfg.APIBaseURL
	if baseURL == "" {
		baseURL = "https://api.telegram.org"
	}
	base, err := url.Parse(baseURL)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return errors.New("Telegram Bot API 地址无效")
	}
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base.String(), "/")+"/bot"+cfg.Token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return errors.New("无法构建 Telegram Bot API 请求")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := telegramClient.Do(req)
	if err != nil {
		return fmt.Errorf("Telegram %s 请求失败", method)
	}
	defer res.Body.Close()
	var reply struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&reply) != nil || !reply.OK {
		return fmt.Errorf("Telegram %s 未成功 (HTTP %d)", method, res.StatusCode)
	}
	if result != nil {
		return json.Unmarshal(reply.Result, result)
	}
	return nil
}

func deliverTelegramEvent(ctx context.Context, event telegramEvent) {
	cfg, err := DefaultConfigService.GetTelegramBotConfig(ctx)
	if err != nil || !cfg.Enable || cfg.Token == "" {
		return
	}
	send := func(chatID int64) {
		if err := telegramRequest(ctx, *cfg, "sendMessage", map[string]any{"chat_id": chatID, "text": event.text}, nil); err != nil {
			logrus.Warn(err.Error())
		}
	}
	if event.chatID > 0 {
		send(event.chatID)
		return
	}
	var recipients []struct {
		TelegramID int64
		Mode       int
		List       string
	}
	db := model.DB.WithContext(ctx)
	recipientQuery := func() *gorm.DB {
		return db.Table("user_notification_settings AS settings").
			Select("users.telegram_id, settings.mode, settings.list").
			Joins("JOIN users ON users.id = settings.uid").
			Where("users.telegram_id > 0 AND (users.banned = ? OR users.banned IS NULL)", false)
	}
	sent := make(map[int64]bool)
	if event.kind != "" {
		if err := recipientQuery().Where("settings.msg_type = ? AND settings.channel = 0 AND users.admin = ?", event.kind, true).Scan(&recipients).Error; err != nil {
			logrus.Warn("读取 Telegram 管理通知接收人失败")
		}
		for _, recipient := range recipients {
			match := telegramGroupInList(recipient.List, event.group)
			if !sent[recipient.TelegramID] && ((event.kind == "income" && recipient.Mode == 2) ||
				(event.kind == "updown" && ((recipient.Mode == 1 && match) || (recipient.Mode == 2 && !match)))) {
				send(recipient.TelegramID)
				sent[recipient.TelegramID] = true
			}
		}
	}
	if event.kind == "updown" {
		var group model.DeviceGroup
		if err := db.Select("id", "uid", "type").First(&group, event.group).Error; err == nil && group.IsSingleTunnel() && group.UID > 0 {
			event.owner = uint(group.UID)
			event.personalKinds = []string{"device_offline"}
		}
	}
	if event.owner == 0 || len(event.personalKinds) == 0 {
		return
	}
	recipients = nil
	if err := recipientQuery().Where("users.id = ? AND settings.channel = 1 AND settings.msg_type IN ? AND settings.mode IN (1, 2)",
		event.owner, event.personalKinds).Scan(&recipients).Error; err != nil {
		logrus.Warn("读取 Telegram 用户通知接收人失败")
		return
	}
	for _, recipient := range recipients {
		if !sent[recipient.TelegramID] && (event.kind != "updown" || recipient.Mode == 1 || telegramGroupInList(recipient.List, event.group)) {
			send(recipient.TelegramID)
			sent[recipient.TelegramID] = true
		}
	}
}

func telegramGroupInList(list string, group uint) bool {
	id := strconv.FormatUint(uint64(group), 10)
	for _, entry := range strings.Split(list, ",") {
		if strings.TrimSpace(entry) == id {
			return true
		}
	}
	return false
}

func sameTelegramTransport(a, b TelegramBotConfig) bool {
	return a.Enable == b.Enable && a.Token == b.Token && a.WebhookURL == b.WebhookURL &&
		a.WebhookSecret == b.WebhookSecret && a.APIBaseURL == b.APIBaseURL
}

func pollTelegram(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	var active TelegramBotConfig
	var offset int64
	for {
		cfg, err := DefaultConfigService.GetTelegramBotConfig(ctx)
		if err == nil && cfg.Enable && cfg.Token != "" {
			if !sameTelegramTransport(active, *cfg) {
				method := "deleteWebhook"
				params := map[string]any{}
				if cfg.WebhookURL != "" {
					method = "setWebhook"
					params["url"] = cfg.WebhookURL
					params["secret_token"] = telegramSecret(*cfg)
					params["allowed_updates"] = []string{"message"}
				}
				if err := telegramRequest(ctx, *cfg, method, params, nil); err != nil {
					logrus.Warn(err.Error())
				} else {
					active, offset = *cfg, 0
				}
			}
			if sameTelegramTransport(active, *cfg) && cfg.WebhookURL == "" {
				var updates []TelegramUpdate
				params := map[string]any{"offset": offset, "timeout": 5, "allowed_updates": []string{"message"}}
				if err := telegramRequest(ctx, *cfg, "getUpdates", params, &updates); err != nil {
					logrus.Warn(err.Error())
				} else {
					for _, update := range updates {
						if err := ProcessTelegramUpdate(ctx, update); err != nil {
							logrus.Warn("处理 Telegram 消息失败")
							break
						}
						offset = max(offset, update.UpdateID+1)
					}
				}
			}
		} else {
			active, offset = TelegramBotConfig{}, 0
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func StartTelegramNotifications(ctx context.Context) {
	queue := make(chan telegramEvent, 128)
	if !telegramEvents.CompareAndSwap(nil, &queue) {
		return
	}
	go func() {
		defer telegramEvents.CompareAndSwap(&queue, nil)
		for {
			select {
			case <-ctx.Done():
				return
			case event := <-queue:
				deliverTelegramEvent(ctx, event)
			}
		}
	}()
	go pollTelegram(ctx)
	go watchOfflineNodes(ctx, GlobalNodeManager)
}
