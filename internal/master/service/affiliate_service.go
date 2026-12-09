package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInvalidAccounting  = errors.New("记账金额不能为 0")
	ErrNegativeAffBalance = errors.New("操作后佣金为负数，无法记账")
	ErrCommissionOverflow = errors.New("邀请佣金超出范围或余额无效")
)

// AffConfigData 邀请返利配置模型 (Station 2, Station 16)
type AffConfigData struct {
	Enable            bool   `json:"enable"`
	CommissionRate    string `json:"commission_rate"`
	Cycle             bool   `json:"cycle"`
	ForceBindTelegram bool   `json:"force_bind_telegram"`
}

// AffLogFilter 邀请记录查询条件
type AffLogFilter struct {
	UID       *int64
	Message   string
	Amount    string
	Types     []string
	Statuses  []string
	OrderKey  string
	OrderDesc bool
	Page      int
	Size      int
}

// AffLogItem 统一出参项
type AffLogItem struct {
	model.AffiliateLog
	Username string `json:"username"`
}

// AffiliateService 返利与分佣领域服务接口 (Station 2, Station 16)
type AffiliateService interface {
	GetUserAffConfig(ctx context.Context, user *model.User) AffConfigData
	ValidateFirstPurchase(ctx context.Context, tx *gorm.DB, buyer *model.User) error
	AwardCommission(ctx context.Context, tx *gorm.DB, buyer *model.User, price int64, isRenew bool) error
	TransferCommissionToBalance(ctx context.Context, uid uint, amountCents int64) (balance, affBalance string, err error)
	ListAffLogs(ctx context.Context, filter AffLogFilter) ([]AffLogItem, int64, error)
	ManualAccounting(ctx context.Context, uid int64, amount float64, message string) error
	DeleteAffLogs(ctx context.Context, ids []uint) error
}

type affiliateService struct{}

var DefaultAffiliateService AffiliateService = &affiliateService{}

// GetUserAffConfig 获取指定用户生效的邀请返利配置
func (s *affiliateService) GetUserAffConfig(ctx context.Context, user *model.User) AffConfigData {
	cfg, _ := s.getUserAffConfigWithDB(ctx, model.DB, user)
	return cfg
}

func (s *affiliateService) getUserAffConfigWithDB(ctx context.Context, db *gorm.DB, user *model.User) (AffConfigData, error) {
	cfg := AffConfigData{
		Enable:            true,
		CommissionRate:    "0.10",
		Cycle:             false,
		ForceBindTelegram: false,
	}

	// 1. 优先读取用户独立配置
	if user != nil && user.InviteConfig != "" {
		if err := json.Unmarshal([]byte(user.InviteConfig), &cfg); err == nil {
			return cfg, nil
		}
	}

	// 2. 其次读取系统全局 invite_config
	if db == nil {
		db = model.DB
	}
	var kv model.KV
	err := db.WithContext(ctx).Where("`key` = ?", "invite_config").First(&kv).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return cfg, err
	}
	if kv.Value != "" {
		_ = json.Unmarshal([]byte(kv.Value), &cfg)
	}

	return cfg, nil
}

// ValidateFirstPurchase 在扣款前检查受邀买家的绑定要求。
func (s *affiliateService) ValidateFirstPurchase(ctx context.Context, tx *gorm.DB, buyer *model.User) error {
	if buyer.TelegramID != 0 || buyer.Inviter <= 0 || buyer.Inviter == int64(buyer.ID) {
		return nil
	}

	db := tx.WithContext(ctx)
	var inviter model.User
	if err := db.Select("id", "invite_config").First(&inviter, buyer.Inviter).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	cfg, err := s.getUserAffConfigWithDB(ctx, tx, &inviter)
	if err != nil || !cfg.ForceBindTelegram {
		return err
	}

	// 续费和卡密兑换沿用购买订单类型，按订单号前缀排除。
	var purchase model.Order
	result := db.Select("id").Where("uid = ? AND type = ? AND status = ?", buyer.ID, purchaseOrderType, OrderStatusFinished).
		Where("COALESCE(order_no, '') NOT LIKE ? ESCAPE '!' AND COALESCE(order_no, '') NOT LIKE ? ESCAPE '!'", "RENEW!_%", "REDEEM!_%").
		Limit(1).Find(&purchase)
	if result.Error == nil && result.RowsAffected == 0 {
		return SubscriptionRejection("受邀用户首次购买套餐前，请先在个人资料绑定 Telegram")
	}
	return result.Error
}

// AwardCommission 订单支付完成后的邀请佣金发放结算
func (s *affiliateService) AwardCommission(ctx context.Context, tx *gorm.DB, buyer *model.User, price int64, isRenew bool) error {
	if buyer.Inviter <= 0 || buyer.Inviter == int64(buyer.ID) || price <= 0 {
		return nil
	}

	if tx == nil {
		tx = model.DB
	}

	var inviter model.User
	if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).First(&inviter, buyer.Inviter).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}

	cfg, err := s.getUserAffConfigWithDB(ctx, tx, &inviter)
	if err != nil {
		return err
	}
	if !cfg.Enable {
		return nil
	}

	// 若非循环返利且为续费或非首次购买，则不返佣
	if !cfg.Cycle {
		if isRenew {
			return nil
		}
		var prevCount int64
		msgPrefix := fmt.Sprintf("邀请用户 %s ", buyer.Username)
		if err := tx.WithContext(ctx).Model(&model.AffiliateLog{}).
			Where("uid = ? AND type = ? AND message LIKE ?", inviter.ID, "AffiliateLogType_Commission", msgPrefix+"%").
			Count(&prevCount).Error; err == nil && prevCount > 0 {
			return nil
		}
	}

	rate, valid := parseCommissionRate(cfg.CommissionRate)
	if !valid || rate == 0 {
		return nil
	}

	commission := math.Round(float64(price) * rate)
	if commission < 1 {
		return nil
	}
	currAff, err := MoneyCents(inviter.AffBalance)
	if err != nil || commission >= float64(math.MaxInt64) || int64(commission) > math.MaxInt64-currAff {
		return ErrCommissionOverflow
	}
	commStr := FormatMoney(int64(commission))
	if err := tx.WithContext(ctx).Model(&inviter).Update("aff_balance", FormatMoney(currAff+int64(commission))).Error; err != nil {
		return err
	}

	now := time.Now()
	affLog := model.AffiliateLog{
		CreatedAt:  now,
		UpdatedAt:  now,
		Type:       "AffiliateLogType_Commission",
		UID:        int64(inviter.ID),
		Amount:     commStr,
		Message:    fmt.Sprintf("邀请用户 %s 消费返利 ￥%s", buyer.Username, commStr),
		Status:     "OrderStatus_Finished",
		TelegramID: inviter.TelegramID,
	}
	return tx.WithContext(ctx).Create(&affLog).Error
}

// ListAffLogs 查询返利记录列表 (支持多维度检索与排序)
func (s *affiliateService) ListAffLogs(ctx context.Context, filter AffLogFilter) ([]AffLogItem, int64, error) {
	query := model.DB.WithContext(ctx).Model(&model.AffiliateLog{})

	if filter.UID != nil && *filter.UID > 0 {
		query = query.Where("uid = ?", *filter.UID)
	}
	if filter.Message != "" {
		query = query.Where("message LIKE ?", "%"+filter.Message+"%")
	}
	if filter.Amount != "" {
		query = query.Where("amount LIKE ?", "%"+filter.Amount+"%")
	}
	if len(filter.Types) > 0 {
		query = query.Where("type IN ?", filter.Types)
	}
	if len(filter.Statuses) > 0 {
		query = query.Where("status IN ?", ledgerStatusValues(filter.Statuses))
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	allowedCols := map[string]string{
		"id":        "id",
		"amount":    "CAST(amount AS DECIMAL(20,2))",
		"open_time": "created_at",
		"type":      "type",
		"status":    "status",
		"uid":       "uid",
	}
	if query.Dialector.Name() == "sqlite" {
		// Compare the instant when SQLite rows contain different UTC offsets.
		allowedCols["open_time"] = "julianday(created_at)"
	}
	query = ApplySafeOrder(query, OrderSpec{Key: filter.OrderKey, Descend: filter.OrderDesc}, allowedCols, "id DESC")
	query = PaginationSpec{Page: filter.Page, Size: filter.Size}.Apply(query)

	var logs []model.AffiliateLog
	if err := query.Find(&logs).Error; err != nil {
		return nil, 0, err
	}

	// 查询用户信息生成 UID -> Username 映射
	userMap := make(map[int64]string)
	if filter.UID != nil && *filter.UID > 0 {
		var u model.User
		if err := model.DB.WithContext(ctx).Select("id, username").First(&u, *filter.UID).Error; err == nil {
			userMap[int64(u.ID)] = u.Username
		}
	} else if len(logs) > 0 {
		var uids []int64
		for _, l := range logs {
			uids = append(uids, l.UID)
		}
		var users []model.User
		model.DB.WithContext(ctx).Select("id, username").Where("id IN ?", uids).Find(&users)
		for _, u := range users {
			userMap[int64(u.ID)] = u.Username
		}
	}

	res := make([]AffLogItem, 0, len(logs))
	for _, l := range logs {
		l.OpenTime = l.CreatedAt.Unix()
		l.PaidTime = l.UpdatedAt.Unix()
		uname := userMap[l.UID]
		if uname == "" {
			uname = fmt.Sprintf("用户%d", l.UID)
		}
		res = append(res, AffLogItem{
			AffiliateLog: l,
			Username:     uname,
		})
	}

	return res, total, nil
}

// ManualAccounting 管理员手动返利记账
func (s *affiliateService) ManualAccounting(ctx context.Context, uid int64, amount float64, message string) error {
	if uid <= 0 {
		return errors.New("参数错误")
	}
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount == 0 {
		return ErrInvalidAccounting
	}
	deltaCents := int64(math.Round(amount * 100))
	if deltaCents == 0 {
		return ErrInvalidAccounting
	}

	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, uid).Error; err != nil {
			return ErrUserNotFound
		}

		var currCents int64
		if strings.TrimSpace(user.AffBalance) != "" {
			var err error
			currCents, err = MoneyCents(user.AffBalance)
			if err != nil {
				return ErrCommissionOverflow
			}
		}
		if (deltaCents > 0 && currCents > math.MaxInt64-deltaCents) || (deltaCents < 0 && currCents < -deltaCents) {
			if deltaCents < 0 {
				return ErrNegativeAffBalance
			}
			return ErrCommissionOverflow
		}
		newCents := currCents + deltaCents
		if newCents < 0 {
			return ErrNegativeAffBalance
		}
		user.AffBalance = FormatMoney(newCents)
		if err := tx.Model(&user).Update("aff_balance", user.AffBalance).Error; err != nil {
			return err
		}

		msg := strings.TrimSpace(message)
		if msg == "" {
			msg = fmt.Sprintf("管理员手动记账: %s 元", FormatMoney(deltaCents))
		}

		affLog := model.AffiliateLog{
			Type:    "AffiliateLogType_Accounting",
			UID:     uid,
			Amount:  FormatMoney(deltaCents),
			Message: msg,
			Status:  "OrderStatus_Finished",
		}
		return tx.Create(&affLog).Error
	})
}

// DeleteAffLogs 删除返利记录
func (s *affiliateService) DeleteAffLogs(ctx context.Context, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	return model.DB.WithContext(ctx).Where("id IN ?", ids).Delete(&model.AffiliateLog{}).Error
}

const affiliateTransferOrderPrefix = "AFF_"

// TransferCommissionToBalance 佣金划转至余额 (Station 2)
func (s *affiliateService) TransferCommissionToBalance(ctx context.Context, uid uint, amountCents int64) (balance, affBalance string, err error) {
	if amountCents <= 0 {
		return "", "", errors.New("请输入大于 0 的划转金额，最多两位小数")
	}

	var finalBalance, finalAffBalance string
	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, uid).Error; err != nil {
			return err
		}
		commission, commissionErr := MoneyCents(user.AffBalance)
		curBalance, balanceErr := MoneyCents(user.Balance)
		if commissionErr != nil || balanceErr != nil || amountCents > math.MaxInt64-curBalance {
			return errors.New("余额或金额无效")
		}
		if amountCents > commission {
			return errors.New("可划转佣金余额不足")
		}
		user.Balance = FormatMoney(curBalance + amountCents)
		user.AffBalance = FormatMoney(commission - amountCents)
		if err := tx.Model(&user).Updates(map[string]interface{}{"balance": user.Balance, "aff_balance": user.AffBalance}).Error; err != nil {
			return err
		}
		text := "佣金划转至余额: ￥" + FormatMoney(amountCents)
		if err := tx.Create(&model.AffiliateLog{
			Type: "AffiliateLogType_Deposit", UID: int64(uid), Amount: FormatMoney(amountCents), Message: text, Status: OrderStatusPaid,
		}).Error; err != nil {
			return err
		}
		now := time.Now().Unix()
		if err := tx.Create(&model.Order{
			Type: DepositOrderType, UID: int64(uid), Amount: FormatMoney(amountCents), Message: text, Status: OrderStatusPaid,
			OrderNo: fmt.Sprintf("%s%d_%s", affiliateTransferOrderPrefix, uid, middleware.GenerateToken()[:16]), OpenTime: now, PaidTime: now,
		}).Error; err != nil {
			return err
		}
		finalBalance = user.Balance
		finalAffBalance = user.AffBalance
		return nil
	})
	if err != nil {
		return "", "", err
	}
	queuePersonalTelegram(uid, fmt.Sprintf("佣金 %s 元已划转至余额，当前余额 %s 元", FormatMoney(amountCents), finalBalance), "balance")
	return finalBalance, finalAffBalance, nil
}
