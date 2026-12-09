package service

import (
	"context"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

var (
	ErrPaymentConfigUnavailable = errors.New("支付配置不可用")
	ErrInvalidDepositAmount     = errors.New("请输入有效的充值金额")
	ErrBelowMinDeposit          = errors.New("充值金额低于最小限额")
	ErrGatewayUnavailable       = errors.New("所选支付通道未配置或不可用")
	ErrAmountOverflow           = errors.New("支付金额超出范围")
	ErrDepositOrderNotFound     = errors.New("订单不存在")
	ErrInvalidPaymentNotify     = errors.New("invalid payment notification")
)

// PaymentGateway 对应前端支付通道配置模型 (Station 4)
type PaymentGateway struct {
	Name         string      `json:"name"`
	Type         string      `json:"type"` // "epay", "epusdt", "cyber"
	Enable       bool        `json:"enable"`
	URL          string      `json:"url"`
	PID          interface{} `json:"pid"`
	Secret       string      `json:"secret"`
	CallbackHost string      `json:"callback_host"`
	FeeRatio     float64     `json:"fee_ratio"`
}

func (g PaymentGateway) MerchantID() string {
	if g.PID == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(g.PID))
}

func (g PaymentGateway) merchantID() string {
	return g.MerchantID()
}

func (g PaymentGateway) SupportsCheckout() bool {
	submit, valid := parsePaymentURL(g.URL)
	_, callbackValid := parsePaymentURL(g.CallbackHost)
	return g.Enable && g.Type == "epay" && g.Name != "" && g.Secret != "" && g.MerchantID() != "" &&
		valid && callbackValid && !strings.HasPrefix(submit.Path, "/api/") &&
		g.FeeRatio >= 0 && !math.IsInf(g.FeeRatio, 0)
}

func (g PaymentGateway) supportsCheckout() bool {
	return g.SupportsCheckout()
}

// PaymentInfo 支付全局配置模型
type PaymentInfo struct {
	MinDeposit float64          `json:"min_deposit"`
	Gateways   []PaymentGateway `json:"gateways"`
}

func (p PaymentInfo) CheckoutGateway(name string) (PaymentGateway, bool) {
	var match PaymentGateway
	found := false
	for _, gateway := range p.Gateways {
		if gateway.Name != name || !gateway.SupportsCheckout() {
			continue
		}
		if found {
			return PaymentGateway{}, false
		}
		match, found = gateway, true
	}
	return match, found
}

func (p PaymentInfo) checkoutGateway(name string) (PaymentGateway, bool) {
	return p.CheckoutGateway(name)
}

// PublicGateway 用户端展示的脱敏支付通道
type PublicGateway struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Enable   bool    `json:"enable"`
	FeeRatio float64 `json:"fee_ratio"`
}

// PublicPaymentInfo 用户端展示的脱敏支付配置
type PublicPaymentInfo struct {
	MinDeposit float64         `json:"min_deposit"`
	Gateways   []PublicGateway `json:"gateways"`
}

// PaymentService 商业支付与网关结算领域服务 (Station 4, Station 12)
type PaymentService interface {
	GetPaymentConfig(ctx context.Context) (PaymentInfo, error)
	GetPublicPaymentInfo(ctx context.Context) (PublicPaymentInfo, error)
	CreateDepositOrder(ctx context.Context, uid uint, gatewayName string, amountText string, consoleReturn bool) (string, error)
	GetDepositPaymentURL(ctx context.Context, uid uint, orderNo string, consoleReturn bool) (string, error)
	AcceptEpayNotify(ctx context.Context, params url.Values) error
	EpaySignature(params url.Values, secret string) [md5.Size]byte
}

type paymentService struct{}

var DefaultPaymentService PaymentService = &paymentService{}

func parsePaymentURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

// GetPaymentConfig 读取完整支付网关配置
func (s *paymentService) GetPaymentConfig(ctx context.Context) (PaymentInfo, error) {
	info := PaymentInfo{MinDeposit: 10}
	var kv model.KV
	err := model.DB.WithContext(ctx).Where("`key` = ?", "payment_info").First(&kv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return info, nil
	}
	if err != nil {
		return info, err
	}
	err = json.Unmarshal([]byte(kv.Value), &info)
	return info, err
}

// GetPublicPaymentInfo 读取面向普通用户的脱敏支付配置 (自动隐藏 PID 与 Secret 敏感信息)
func (s *paymentService) GetPublicPaymentInfo(ctx context.Context) (PublicPaymentInfo, error) {
	info, err := s.GetPaymentConfig(ctx)
	if err != nil {
		return PublicPaymentInfo{}, ErrPaymentConfigUnavailable
	}

	publicGateways := make([]PublicGateway, 0, len(info.Gateways))
	for _, g := range info.Gateways {
		if _, ok := info.CheckoutGateway(g.Name); ok && g.SupportsCheckout() {
			publicGateways = append(publicGateways, PublicGateway{
				Name:     g.Name,
				Type:     g.Type,
				Enable:   g.Enable,
				FeeRatio: g.FeeRatio,
			})
		}
	}
	return PublicPaymentInfo{
		MinDeposit: info.MinDeposit,
		Gateways:   publicGateways,
	}, nil
}

// CreateDepositOrder 发起在线充值请求并生成支付链接
func (s *paymentService) CreateDepositOrder(ctx context.Context, uid uint, gatewayName string, amountText string, consoleReturn bool) (string, error) {
	amount, err := MoneyCents(amountText)
	if err != nil || amount <= 0 {
		return "", ErrInvalidDepositAmount
	}

	info, err := s.GetPaymentConfig(ctx)
	if err != nil {
		return "", ErrPaymentConfigUnavailable
	}
	if float64(amount)/100 < info.MinDeposit {
		return "", ErrBelowMinDeposit
	}

	gw, ok := info.CheckoutGateway(gatewayName)
	if !ok {
		return "", ErrGatewayUnavailable
	}

	fee := math.Round(float64(amount) * gw.FeeRatio)
	if fee >= float64(math.MaxInt64) || int64(fee) > math.MaxInt64-amount {
		return "", ErrAmountOverflow
	}

	now := time.Now().Unix()
	order := model.Order{
		Type:           DepositOrderType,
		UID:            int64(uid),
		Amount:         FormatMoney(amount),
		Message:        fmt.Sprintf("在线充值 ￥%s (通道: %s)", FormatMoney(amount), gw.Name),
		Status:         OrderStatusOpen,
		OrderNo:        fmt.Sprintf("DEP_%d_%s", uid, middleware.GenerateToken()[:16]),
		OpenTime:       now,
		PaymentGateway: gw.Name,
		PaymentPID:     gw.MerchantID(),
		PaymentAmount:  FormatMoney(amount + int64(fee)),
	}

	if err := model.DB.WithContext(ctx).Create(&order).Error; err != nil {
		return "", fmt.Errorf("创建充值订单失败: %w", err)
	}

	return s.buildPaymentURL(gw, order, consoleReturn), nil
}

// GetDepositPaymentURL 获取未支付充值订单的收银台跳转链接
func (s *paymentService) GetDepositPaymentURL(ctx context.Context, uid uint, orderNo string, consoleReturn bool) (string, error) {
	var order model.Order
	if err := model.DB.WithContext(ctx).Where("order_no = ? AND uid = ?", orderNo, uid).First(&order).Error; err != nil {
		return "", ErrDepositOrderNotFound
	}
	if order.Type != DepositOrderType || order.Status != OrderStatusOpen {
		return "", errors.New("订单状态不可支付")
	}

	info, err := s.GetPaymentConfig(ctx)
	if err != nil {
		return "", ErrPaymentConfigUnavailable
	}
	gw, ok := info.CheckoutGateway(order.PaymentGateway)
	if !ok {
		return "", ErrGatewayUnavailable
	}

	return s.buildPaymentURL(gw, order, consoleReturn), nil
}

// AcceptEpayNotify 处理易支付异步支付回调通知并原子结算记账
func (s *paymentService) AcceptEpayNotify(ctx context.Context, params url.Values) error {
	if params.Get("out_trade_no") == "" || params.Get("trade_no") == "" ||
		params.Get("trade_status") != "TRADE_SUCCESS" || !strings.EqualFold(params.Get("sign_type"), "MD5") {
		return ErrInvalidPaymentNotify
	}

	var order model.Order
	if err := model.DB.WithContext(ctx).Where("order_no = ? AND type = ?", params.Get("out_trade_no"), DepositOrderType).First(&order).Error; err != nil {
		return err
	}

	info, err := s.GetPaymentConfig(ctx)
	if err != nil {
		return err
	}
	gw, ok := info.CheckoutGateway(order.PaymentGateway)
	received, amountErr := MoneyCents(params.Get("money"))
	expected, expectedErr := MoneyCents(order.PaymentAmount)
	if !ok || order.PaymentPID != gw.MerchantID() || order.PaymentPID != params.Get("pid") ||
		amountErr != nil || expectedErr != nil || expected <= 0 || received != expected {
		return ErrInvalidPaymentNotify
	}

	sign, err := hex.DecodeString(params.Get("sign"))
	expectedSign := s.EpaySignature(params, gw.Secret)
	if err != nil || subtle.ConstantTimeCompare(sign, expectedSign[:]) != 1 {
		return ErrInvalidPaymentNotify
	}

	return DefaultOrderService.SettleDeposit(model.DB.WithContext(ctx), order.ID)
}

// buildPaymentURL 组装易支付标准跳转 URL 与签名
func (s *paymentService) buildPaymentURL(gw PaymentGateway, order model.Order, consoleReturn bool) string {
	base, _ := parsePaymentURL(gw.URL)
	base.Path = strings.TrimRight(base.Path, "/")
	if !strings.HasSuffix(base.Path, "/submit.php") {
		base.Path += "/submit.php"
	}
	callback := strings.TrimRight(gw.CallbackHost, "/")
	returnPath := "/#/orders"
	if consoleReturn {
		returnPath = "/console/#/orders"
	}
	params := url.Values{
		"pid":          {order.PaymentPID},
		"type":         {"alipay"},
		"out_trade_no": {order.OrderNo},
		"money":        {order.PaymentAmount},
		"notify_url":   {callback + "/api/v1/payment/epay/notify"},
		"return_url":   {callback + returnPath},
		"name":         {"Balance-" + order.OrderNo},
	}
	sign := s.EpaySignature(params, gw.Secret)
	params.Set("sign", hex.EncodeToString(sign[:]))
	params.Set("sign_type", "MD5")
	base.RawQuery = params.Encode()
	return base.String()
}

// EpaySignature 易支付标准 MD5 签名计算 (排除 sign 与 sign_type)
func (s *paymentService) EpaySignature(params url.Values, secret string) [md5.Size]byte {
	keys := make([]string, 0, len(params))
	for key := range params {
		if key != "sign" && key != "sign_type" && params.Get(key) != "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	fields := make([]string, 0, len(keys))
	for _, key := range keys {
		fields = append(fields, key+"="+params.Get(key))
	}
	return md5.Sum([]byte(strings.Join(fields, "&") + secret))
}
