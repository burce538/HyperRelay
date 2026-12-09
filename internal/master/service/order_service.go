package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	DepositOrderType    = "OrderType_DepositToBalance"
	AccountingType      = "OrderType_Accounting"
	OrderStatusOpen     = "OrderStatus_Open"
	OrderStatusPaid     = "OrderStatus_Finished"
	OrderStatusFinished = "OrderStatus_Finished"
	OrderStatusClosed   = "OrderStatus_Closed"
)

var (
	ErrUserNotFound  = errors.New("用户不存在")
	ErrNegativeBal   = errors.New("操作后余额为负数，无法记账")
	ErrOrderNotFound = errors.New("订单不存在")
	ErrOrderNotOpen  = errors.New("仅待支付状态的订单可取消")
	ErrOrderNotDep   = errors.New("not a deposit order")
	ErrOrderSettled  = errors.New("order is not pending")
	ErrOrderConflict = errors.New("order state changed during settlement")
)

// OrderFilter 订单检索过滤规约 (Station 4, Station 12)
type OrderFilter struct {
	UID       *int64
	OrderNo   string
	Message   string
	Amount    string
	Types     []string
	Statuses  []string
	OrderKey  string
	OrderDesc bool
	Page      int
	Size      int
}

// OrderRespItem 订单出参实体 (含用户名)
type OrderRespItem struct {
	model.Order
	Username string `json:"username"`
}

// OrderService 商业订单与账务状态机领域服务接口
type OrderService interface {
	ListOrders(ctx context.Context, filter OrderFilter) ([]OrderRespItem, int64, error)
	ManualAccounting(ctx context.Context, uid int64, amount float64, message string) (*model.Order, error)
	ManualCallback(ctx context.Context, orderID uint) error
	SettleDeposit(db *gorm.DB, orderID uint) error
	CancelUserOrder(ctx context.Context, uid uint, orderNo string) error
	DeleteOrders(ctx context.Context, ids []uint) error
}

type orderService struct{}

var DefaultOrderService OrderService = &orderService{}

// ManualAccounting 管理员手动调账记账 (原子事务操作，严格校验余额非负)
func (s *orderService) ManualAccounting(ctx context.Context, uid int64, amount float64, message string) (*model.Order, error) {
	if uid <= 0 {
		return nil, errors.New("无效的用户ID")
	}
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount == 0 {
		return nil, errors.New("记账金额不能为 0")
	}

	var createdOrder model.Order
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, uid).Error; err != nil {
			return ErrUserNotFound
		}

		currBal, _ := strconv.ParseFloat(user.Balance, 64)
		newBal := currBal + amount
		if newBal < 0 {
			return ErrNegativeBal
		}

		user.Balance = fmt.Sprintf("%.2f", newBal)
		if err := tx.Save(&user).Error; err != nil {
			return err
		}

		now := time.Now().Unix()
		msg := strings.TrimSpace(message)
		if msg == "" {
			if amount > 0 {
				msg = fmt.Sprintf("管理员调账充值 ￥%.2f", amount)
			} else {
				msg = fmt.Sprintf("管理员调账扣费 ￥%.2f", -amount)
			}
		}

		createdOrder = model.Order{
			Type:      AccountingType,
			UID:       uid,
			Amount:    fmt.Sprintf("%.2f", amount),
			Message:   msg,
			Status:    OrderStatusPaid,
			OrderNo:   fmt.Sprintf("MANUAL_%d_%d", uid, time.Now().UnixNano()),
			OpenTime:  now,
			PaidTime:  now,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		return tx.Create(&createdOrder).Error
	})

	if err != nil {
		return nil, err
	}
	queuePersonalTelegram(uint(uid), fmt.Sprintf("账户记账 %s 元，订单 %s", createdOrder.Amount, createdOrder.OrderNo), "balance")
	return &createdOrder, nil
}

// ManualCallback 管理员手动补单
func (s *orderService) ManualCallback(ctx context.Context, orderID uint) error {
	return s.SettleDeposit(model.DB.WithContext(ctx), orderID)
}

// SettleDeposit 充值订单终态流转与入账 (行级锁与原子状态机，保障幂等性与资金安全)
func (s *orderService) SettleDeposit(db *gorm.DB, id uint) error {
	var event telegramEvent
	err := db.Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, id).Error; err != nil {
			return err
		}
		if order.Type != DepositOrderType {
			return ErrOrderNotDep
		}
		// 幂等处理：若已成功入账，直接返回成功，防止重复充值
		if order.Status == OrderStatusPaid || order.Status == "paid" {
			return nil
		}
		if order.Status != OrderStatusOpen && order.Status != "open" {
			return ErrOrderSettled
		}

		amount, err := MoneyCents(order.Amount)
		if err != nil || amount <= 0 {
			return ErrInvalidMoney
		}

		var user model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, order.UID).Error; err != nil {
			return err
		}

		balance, err := MoneyCents(user.Balance)
		if err != nil || amount > math.MaxInt64-balance {
			return ErrInvalidMoney
		}

		now := time.Now().Unix()
		changed := tx.Model(&order).
			Where("id = ? AND (status = ? OR status = 'open')", id, OrderStatusOpen).
			Updates(map[string]interface{}{
				"status":    OrderStatusPaid,
				"paid_time": now,
			})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrOrderConflict
		}

		if err := tx.Model(&user).Update("balance", FormatMoney(balance+amount)).Error; err != nil {
			return err
		}
		event = telegramEvent{
			kind:          "income",
			owner:         user.ID,
			personalKinds: []string{"order_paid", "balance"},
			text:          fmt.Sprintf("用户 %s 充值 %s 元，订单 %s 已到账", user.Username, FormatMoney(amount), order.OrderNo),
		}
		return nil
	})
	if err == nil && event.kind != "" {
		queueTelegramEvent(event)
	}
	return err
}

// CancelUserOrder 用户端取消待支付订单
func (s *orderService) CancelUserOrder(ctx context.Context, uid uint, orderNo string) error {
	orderNo = strings.TrimSpace(orderNo)
	if orderNo == "" {
		return errors.New("订单号不能为空")
	}

	var order model.Order
	if err := model.DB.WithContext(ctx).Where("order_no = ? AND uid = ?", orderNo, uid).First(&order).Error; err != nil {
		return ErrOrderNotFound
	}

	// 仅允许取消待支付订单
	if order.Status != OrderStatusOpen && order.Status != "open" {
		return ErrOrderNotOpen
	}

	// 原子变更为关闭
	updated := model.DB.WithContext(ctx).Model(&order).
		Where("status IN ?", []string{OrderStatusOpen, "open"}).
		Update("status", OrderStatusClosed)
	if updated.Error != nil {
		return fmt.Errorf("取消订单失败: %w", updated.Error)
	}
	if updated.RowsAffected != 1 {
		return ErrOrderNotOpen
	}
	return nil
}

// DeleteOrders 批量物理删除订单
func (s *orderService) DeleteOrders(ctx context.Context, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	return model.DB.WithContext(ctx).Where("id IN ?", ids).Delete(&model.Order{}).Error
}

// ListOrders 查询订单列表 (支持多维度检索、状态与类型兼容拓展、动态排序及分页)
func (s *orderService) ListOrders(ctx context.Context, filter OrderFilter) ([]OrderRespItem, int64, error) {
	query := model.DB.WithContext(ctx).Model(&model.Order{})

	if filter.UID != nil && *filter.UID > 0 {
		query = query.Where("uid = ?", *filter.UID)
	}
	if filter.OrderNo != "" {
		query = query.Where("order_no LIKE ?", "%"+filter.OrderNo+"%")
	}
	if filter.Message != "" {
		query = query.Where("message LIKE ?", "%"+filter.Message+"%")
	}
	if filter.Amount != "" {
		query = query.Where("amount LIKE ?", "%"+filter.Amount+"%")
	}
	if len(filter.Types) > 0 {
		expandedTypes := make([]string, 0, len(filter.Types)+1)
		for _, v := range filter.Types {
			expandedTypes = append(expandedTypes, v)
			if v == "OrderType_PurchaseByBalance" {
				expandedTypes = append(expandedTypes, "redeem", "")
			}
		}
		query = query.Where("type IN ?", expandedTypes)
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
		"open_time": "open_time",
		"paid_time": "paid_time",
		"type":      "type",
		"status":    "status",
		"order_no":  "order_no",
		"uid":       "uid",
	}
	switch query.Dialector.Name() {
	case "sqlite":
		allowedCols["open_time"] = "CASE WHEN open_time > 0 THEN open_time ELSE CAST(strftime('%s', created_at) AS INTEGER) END"
	case "mysql":
		allowedCols["open_time"] = "CASE WHEN open_time > 0 THEN open_time ELSE UNIX_TIMESTAMP(created_at) END"
	}
	query = ApplySafeOrder(query, OrderSpec{Key: filter.OrderKey, Descend: filter.OrderDesc}, allowedCols, "id DESC")
	query = PaginationSpec{Page: filter.Page, Size: filter.Size}.Apply(query)

	var orders []model.Order
	if err := query.Find(&orders).Error; err != nil {
		return nil, 0, err
	}

	// 查询用户信息生成 UID -> Username 映射
	userMap := make(map[int64]string)
	if filter.UID != nil && *filter.UID > 0 {
		var u model.User
		if err := model.DB.WithContext(ctx).Select("id, username").First(&u, *filter.UID).Error; err == nil {
			userMap[int64(u.ID)] = u.Username
		}
	} else if len(orders) > 0 {
		var uids []int64
		for _, o := range orders {
			uids = append(uids, o.UID)
		}
		var users []model.User
		model.DB.WithContext(ctx).Select("id, username").Where("id IN ?", uids).Find(&users)
		for _, u := range users {
			userMap[int64(u.ID)] = u.Username
		}
	}

	res := make([]OrderRespItem, 0, len(orders))
	for _, o := range orders {
		uname := userMap[o.UID]
		if uname == "" {
			uname = fmt.Sprintf("用户%d", o.UID)
		}
		res = append(res, OrderRespItem{
			Order:    o,
			Username: uname,
		})
	}

	return res, total, nil
}

func ledgerStatusValues(statuses []string) []string {
	values := make([]string, 0, len(statuses)+4)
	for _, status := range statuses {
		values = append(values, status)
		switch status {
		case OrderStatusFinished:
			values = append(values, "paid", "")
		case OrderStatusOpen:
			values = append(values, "open")
		case OrderStatusClosed:
			values = append(values, "closed")
		}
	}
	return values
}
