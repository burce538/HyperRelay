package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

var (
	ErrConfigEmpty    = errors.New("配置内容不能为空")
	ErrConfigJSON     = errors.New("配置必须为有效 JSON 格式")
	ErrConfigNotFound = errors.New("配置不存在")
)

// SiteInfoConfig 站点基础配置
type SiteInfoConfig struct {
	Title                     string `json:"title"`
	AllowRegister             bool   `json:"allow_register"`
	AllowSingleTunnel         bool   `json:"allow_single_tunnel"`
	AllowLookingGlass         bool   `json:"allow_looking_glass"`
	RegisterPolicy            int    `json:"register_policy"`
	RegisterCaptchaPolicy     int    `json:"register_captcha_policy"`
	DiagnoseHideIP            int    `json:"diagnose_hide_ip"`
	ThemePolicy               int    `json:"theme_policy"`
	TransparentThemeBgDesktop string `json:"transparent_theme_bg_desktop"`
	TransparentThemeBgMobile  string `json:"transparent_theme_bg_mobile"`
}

// InviteConfig 邀请与返利配置
type InviteConfig struct {
	Enable            bool   `json:"enable"`
	CommissionRate    string `json:"commission_rate"`
	Cycle             bool   `json:"cycle"`
	ForceBindTelegram bool   `json:"force_bind_telegram"`
}

// PaymentInfoConfig 支付网关配置
type PaymentInfoConfig struct {
	MinDeposit int           `json:"min_deposit"`
	Gateways   []interface{} `json:"gateways"`
}

// TelegramBotConfig Telegram 机器人配置
type TelegramBotConfig struct {
	Enable        bool   `json:"enable"`
	Token         string `json:"token"`
	WebhookURL    string `json:"webhook_url"`
	WebhookSecret string `json:"webhook_secret"`
	APIBaseURL    string `json:"api_base_url"`
}

// ConfigService 系统配置领域服务接口
type ConfigService interface {
	GetKV(ctx context.Context, key string) (string, error)
	PutKV(ctx context.Context, key string, rawValue []byte) error
	GetSiteInfo(ctx context.Context) (*SiteInfoConfig, error)
	GetInviteConfig(ctx context.Context) (*InviteConfig, error)
	GetTelegramBotConfig(ctx context.Context) (*TelegramBotConfig, error)
	InvalidateCache()
}

type configService struct {
	cacheMu sync.RWMutex
	cache   map[string]string
}

var DefaultConfigService ConfigService = &configService{
	cache: make(map[string]string),
}

// DefaultValue 获取指定 key 的系统默认兜底配置 JSON 字符串
func (s *configService) DefaultValue(key string) string {
	switch key {
	case "site_info":
		defaultInfo := map[string]interface{}{
			"title":                        "HyperRelay",
			"allow_register":               false,
			"allow_single_tunnel":          true,
			"allow_looking_glass":          true,
			"register_policy":              0,
			"register_captcha_policy":      0,
			"diagnose_hide_ip":             0,
			"theme_policy":                 0,
			"transparent_theme_bg_desktop": "",
			"transparent_theme_bg_mobile":  "",
		}
		bytes, _ := json.Marshal(defaultInfo)
		return string(bytes)
	case "invite_config":
		defaultConfig := map[string]interface{}{
			"enable":              true,
			"commission_rate":     "0.10",
			"cycle":               false,
			"force_bind_telegram": false,
		}
		bytes, _ := json.Marshal(defaultConfig)
		return string(bytes)
	case "payment_info":
		defaultPayment := map[string]interface{}{
			"min_deposit": 10,
			"gateways":    []interface{}{},
		}
		bytes, _ := json.Marshal(defaultPayment)
		return string(bytes)
	case "telegram-bot-config":
		defaultTg := map[string]interface{}{
			"enable":      false,
			"token":       "",
			"webhook_url": "",
		}
		bytes, _ := json.Marshal(defaultTg)
		return string(bytes)
	case "device-offline-notify-config":
		defaultOffline := map[string]interface{}{
			"default": map[string]interface{}{
				"enable_offline_node_time":           false,
				"offline_node_time":                  20,
				"enable_offline_node_retention_time": false,
				"offline_node_retention_time":        86400,
			},
			"groups": map[string]interface{}{},
		}
		bytes, _ := json.Marshal(defaultOffline)
		return string(bytes)
	}
	return ""
}

// InvalidateCache 清空配置内存缓存 (用于测试或配置重置场景)
func (s *configService) InvalidateCache() {
	s.cacheMu.Lock()
	s.cache = make(map[string]string)
	s.cacheMu.Unlock()
}

// GetKV 读取 KV 字符串配置 (带读写穿透内存高速缓存，未配置时返回默认兜底值)
func (s *configService) GetKV(ctx context.Context, key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", ErrConfigNotFound
	}

	s.cacheMu.RLock()
	if s.cache != nil {
		if cached, ok := s.cache[key]; ok {
			s.cacheMu.RUnlock()
			return cached, nil
		}
	}
	s.cacheMu.RUnlock()

	var kv model.KV
	err := model.DB.WithContext(ctx).Where("`key` = ?", key).First(&kv).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", fmt.Errorf("读取配置失败: %w", err)
	}
	val := ""
	if err == nil && kv.Value != "" {
		val = kv.Value
	} else {
		val = s.DefaultValue(key)
	}

	s.cacheMu.Lock()
	if s.cache == nil {
		s.cache = make(map[string]string)
	}
	s.cache[key] = val
	s.cacheMu.Unlock()

	return val, nil
}

// PutKV 保存 KV 配置 (支持 {"value": "..."} 结构与直接 JSON 对象传参，更新成功自动使缓存同步刷新)
func (s *configService) PutKV(ctx context.Context, key string, rawBytes []byte) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return ErrConfigNotFound
	}

	var reqMap map[string]interface{}
	if err := json.Unmarshal(rawBytes, &reqMap); err != nil {
		return fmt.Errorf("参数错误: %w", err)
	}

	finalValue := ""
	if val, ok := reqMap["value"]; ok {
		if strVal, isStr := val.(string); isStr {
			finalValue = strVal
		}
	} else {
		finalValue = string(rawBytes)
	}

	// 核心配置防止被空字符串洗掉
	if finalValue == "" && (key == "site_info" || key == "invite_config" || key == "payment_info" || key == "telegram-bot-config" || key == "device-offline-notify-config") {
		return ErrConfigEmpty
	}

	// 核心配置 JSON 格式与 Schema 合法性校验
	switch key {
	case "site_info", "invite_config", "payment_info", "telegram-bot-config", "device-offline-notify-config":
		if finalValue != "" {
			var check map[string]interface{}
			if err := json.Unmarshal([]byte(finalValue), &check); err != nil {
				return fmt.Errorf("%s 必须为有效 JSON 格式", key)
			}
		}
	}

	kv := model.KV{
		Key:   key,
		Value: finalValue,
	}
	if err := model.DB.WithContext(ctx).Save(&kv).Error; err != nil {
		return err
	}

	s.cacheMu.Lock()
	if s.cache == nil {
		s.cache = make(map[string]string)
	}
	s.cache[key] = finalValue
	s.cacheMu.Unlock()

	return nil
}

// GetSiteInfo 获取站点配置结构体
func (s *configService) GetSiteInfo(ctx context.Context) (*SiteInfoConfig, error) {
	val, err := s.GetKV(ctx, "site_info")
	if err != nil {
		return nil, err
	}
	var cfg SiteInfoConfig
	if err := json.Unmarshal([]byte(val), &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// GetInviteConfig 获取邀请与返利配置结构体
func (s *configService) GetInviteConfig(ctx context.Context) (*InviteConfig, error) {
	val, err := s.GetKV(ctx, "invite_config")
	if err != nil {
		return nil, err
	}
	var cfg InviteConfig
	if err := json.Unmarshal([]byte(val), &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// GetTelegramBotConfig 获取 Telegram Bot 配置结构体
func (s *configService) GetTelegramBotConfig(ctx context.Context) (*TelegramBotConfig, error) {
	val, err := s.GetKV(ctx, "telegram-bot-config")
	if err != nil {
		return nil, err
	}
	var cfg TelegramBotConfig
	if err := json.Unmarshal([]byte(val), &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}
