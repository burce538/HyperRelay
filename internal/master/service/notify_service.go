package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	TelegramBotConfigKey = "telegram-bot-config"
	TelegramBindTTL      = 5 * time.Minute
)

var (
	TelegramWebhookSecretPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)
	ErrTelegramBindRejected      = errors.New("invalid or unavailable Telegram binding")
)

type TelegramBindChallenge struct {
	Digest  [sha256.Size]byte `json:"digest"`
	Expires int64             `json:"expires"`
}

func TelegramBindKey(uid uint) string {
	return "telegram-bind:" + strconv.FormatUint(uint64(uid), 10)
}

// NotifyService 通知与 Telegram 机器人领域服务接口
type NotifyService interface {
	GetTelegramWebhookSecret(ctx context.Context) (string, error)
	RequestTelegramBind(ctx context.Context, uid uint, unbind bool) (string, error)
	ConsumeTelegramBinding(ctx context.Context, uid uint, token string, telegramID int64) error
	ConsumeTelegramBindingAt(ctx context.Context, uid uint, token string, telegramID int64, now time.Time) error
	GetNotificationSettings(ctx context.Context, uid uint) ([]model.UserNotificationSetting, error)
	SaveNotificationSettings(ctx context.Context, uid uint, settings []model.UserNotificationSetting) error
}

type notifyService struct{}

var DefaultNotifyService NotifyService = &notifyService{}

// GetTelegramWebhookSecret 获取或推导 Telegram Webhook 密钥
func (s *notifyService) GetTelegramWebhookSecret(ctx context.Context) (string, error) {
	return telegramWebhookSecret(model.DB.WithContext(ctx))
}

func telegramWebhookSecret(db *gorm.DB) (string, error) {
	var kv model.KV
	if err := db.Where("`key` = ?", TelegramBotConfigKey).First(&kv).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	var config TelegramBotConfig
	if json.Unmarshal([]byte(kv.Value), &config) != nil {
		return "", nil
	}
	return telegramSecret(config), nil
}

func telegramSecret(config TelegramBotConfig) string {
	if !config.Enable {
		return ""
	}
	if TelegramWebhookSecretPattern.MatchString(config.WebhookSecret) {
		return config.WebhookSecret
	}
	if config.Token != "" {
		return fmt.Sprintf("%x", sha256.Sum256([]byte("nyanpass_telegram_secret_"+config.Token)))
	}
	return ""
}

// RequestTelegramBind 生成绑定指令或解绑 Telegram
func (s *notifyService) RequestTelegramBind(ctx context.Context, uid uint, unbind bool) (string, error) {
	message := ""
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, uid).Error; err != nil {
			return err
		}
		key := TelegramBindKey(uid)
		if unbind {
			if err := tx.Model(&user).Update("telegram_id", 0).Error; err != nil {
				return err
			}
			message = "取消绑定 Telegram 成功"
			return tx.Where("`key` = ?", key).Delete(&model.KV{}).Error
		}
		if user.TelegramID > 0 {
			message = fmt.Sprintf("已关联 Telegram 账号 (ID: %d)", user.TelegramID)
			return nil
		}
		secret, err := telegramWebhookSecret(tx)
		if err != nil {
			return err
		}
		if secret == "" {
			message = "Telegram 绑定尚未启用，请联系管理员配置 webhook"
			return ErrTelegramBindRejected
		}
		token := middleware.GenerateToken()
		value, err := json.Marshal(TelegramBindChallenge{
			Digest:  sha256.Sum256([]byte(token)),
			Expires: time.Now().Add(TelegramBindTTL).Unix(),
		})
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value"})}).
			Create(&model.KV{Key: key, Value: string(value)}).Error; err != nil {
			return err
		}
		message = fmt.Sprintf("请在 5 分钟内向面板 Telegram Bot 私聊发送以下一次性指令：\n/bind %d.%s", uid, token)
		return nil
	})
	return message, err
}

// ConsumeTelegramBinding 校验并应用 Telegram 绑定
func (s *notifyService) ConsumeTelegramBinding(ctx context.Context, uid uint, token string, telegramID int64) error {
	return s.ConsumeTelegramBindingAt(ctx, uid, token, telegramID, time.Now())
}

// ConsumeTelegramBindingAt 校验并应用 Telegram 绑定 (支持指定时间戳用于幂等与时效测试)
func (s *notifyService) ConsumeTelegramBindingAt(ctx context.Context, uid uint, token string, telegramID int64, now time.Time) error {
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		lock := clause.Locking{Strength: "UPDATE"}
		if err := tx.Clauses(lock).First(&user, uid).Error; err != nil {
			return err
		}
		if user.TelegramID != 0 || user.Banned {
			return ErrTelegramBindRejected
		}
		var kv model.KV
		if err := tx.Clauses(lock).Where("`key` = ?", TelegramBindKey(uid)).First(&kv).Error; err != nil {
			return err
		}
		var challenge TelegramBindChallenge
		digest := sha256.Sum256([]byte(token))
		if json.Unmarshal([]byte(kv.Value), &challenge) != nil || challenge.Expires <= now.Unix() ||
			subtle.ConstantTimeCompare(challenge.Digest[:], digest[:]) != 1 {
			return ErrTelegramBindRejected
		}
		var owner model.User
		err := tx.Clauses(lock).Select("id").Where("telegram_id = ?", telegramID).Take(&owner).Error
		if err == nil {
			return ErrTelegramBindRejected
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Model(&user).Update("telegram_id", telegramID).Error; err != nil {
			return err
		}
		return tx.Delete(&kv).Error
	})
}

// GetNotificationSettings 获取用户通知配置 (Station 9 / Station 17)
func (s *notifyService) GetNotificationSettings(ctx context.Context, uid uint) ([]model.UserNotificationSetting, error) {
	var settings []model.UserNotificationSetting
	err := model.DB.WithContext(ctx).Where("uid = ?", uid).Find(&settings).Error
	return settings, err
}

// SaveNotificationSettings 保存用户通知配置 (Station 9 / Station 17)
func (s *notifyService) SaveNotificationSettings(ctx context.Context, uid uint, settings []model.UserNotificationSetting) error {
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("uid = ?", uid).Delete(&model.UserNotificationSetting{}).Error; err != nil {
			return errors.New("清空旧配置失败")
		}
		for i := range settings {
			settings[i].UID = int64(uid)
			if err := tx.Create(&settings[i]).Error; err != nil {
				return errors.New("保存配置失败")
			}
		}
		return nil
	})
}
