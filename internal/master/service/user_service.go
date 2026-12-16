package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/cache"

	"gorm.io/gorm"
)

var inviteCodeWriteMu sync.Mutex

var (
	ErrAuthUnavailable              = errors.New("认证服务暂不可用，请稍后重试")
	ErrInvalidCredentials           = errors.New("用户不存在或密码错误")
	ErrUserBanned                   = errors.New("账号已被封禁")
	ErrTargetUserNotFound           = errors.New("目标用户不存在")
	ErrRegistrationDisabled         = errors.New("系统已关闭注册")
	ErrInviteRegistrationNotAllowed = errors.New("当前站点不允许使用邀请码注册")
	ErrInviteRegistrationRequired   = errors.New("当前站点仅开放邀请注册，请输入邀请码")
	ErrInvalidInviteCode            = errors.New("邀请码无效或不存在")
	ErrCaptchaRequired              = errors.New("请先完成人机验证")
	ErrCaptchaInvalid               = errors.New("验证码无效或已失效，请重新验证")
	ErrUsernameTaken                = errors.New("用户名已存在")
	ErrPasswordHashFailed           = errors.New("密码处理失败")
	ErrOldPasswordIncorrect         = errors.New("原密码不正确")
	ErrInvalidColumn                = errors.New("不支持修改该字段")
	ErrInvalidInviteCodeFormat      = errors.New("邀请代码格式无效 (4-32位字符)")
	ErrInviteCodeTaken              = errors.New("邀请代码已被占用，请尝试其他代码")
	ErrLimitsOutOfRange             = errors.New("限制必须为非负数字且不得超出支持范围")
	ErrUnauthorized                 = errors.New("无权操作")
	ErrNoUsersToDelete              = errors.New("没有可删除用户")
)

type RegisterRequest struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	InviteCode string `json:"invite_code"`
	CaptchaKey string `json:"captcha_key"`
}

// UserListOption 用户列表查询条件 (Station 10)
type UserListOption struct {
	ID        string
	Username  string
	FilterStr string
	OrderCol  string
	OrderDesc bool
	Page      int
	Size      int
}

// AdminUserUpdateRequest 管理员更新用户属性强类型请求体 (Station 10)
type AdminUserUpdateRequest struct {
	Username        *string           `json:"username"`
	Balance         interface{}       `json:"balance"` // 支持 "10.00" 或 10.00
	AffBalance      interface{}       `json:"aff_balance"`
	Inviter         *int64            `json:"inviter"`
	InviteConfig    *string           `json:"invite_config"`
	InviteCode      *string           `json:"invite_code"`
	PlanID          *int64            `json:"plan_id"`
	GroupID         *int64            `json:"group_id"`
	MaxRules        *int              `json:"max_rules"`
	SpeedLimit      *int64            `json:"speed_limit"`
	IPLimit         *int              `json:"ip_limit"`
	ConnectionLimit *int              `json:"connection_limit"`
	TrafficEnable   *int64            `json:"traffic_enable"`
	Traffic         *int64            `json:"traffic"` // alias for traffic_enable
	TrafficUsed     *int64            `json:"traffic_used"`
	Expire          *int64            `json:"expire"`
	AutoRenew       *bool             `json:"auto_renew"`
	Banned          *bool             `json:"banned"`
	Admin           *bool             `json:"admin"`
	AllowDevice     *devicePermission `json:"allow_device"`
	TelegramID      *int64            `json:"telegram_id"`
	Note            *string           `json:"note"`
	CalcExpire      *bool             `json:"calc_expire"`
}

type devicePermission bool

func (p *devicePermission) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "true", "1":
		*p = true
	case "false", "0":
		*p = false
	default:
		return fmt.Errorf("allow_device 必须为布尔值或 0/1")
	}
	return nil
}

// UserService 用户领域服务接口 (Station 1, Station 2, Station 10, Station 17)
type UserService interface {
	Login(ctx context.Context, username, password string) (*model.User, string, error)
	LoginWithTOTP(ctx context.Context, username, password, totpCode string) (*model.User, string, error)
	Register(ctx context.Context, req *RegisterRequest) (*model.User, string, error)
	Logout(ctx context.Context, token string) error
	GetUserInfo(ctx context.Context, uid uint) (*model.User, error)

	UpdateUserColumn(ctx context.Context, uid uint, column string, value interface{}) error
	ChangePassword(ctx context.Context, uid uint, oldPassword, newPassword, currentToken string) (string, error)
	AdminResetPassword(ctx context.Context, adminUser *model.User, targetUID uint, newPassword string) (string, error)

	GetUserStatistic(ctx context.Context, uid uint) (map[string]interface{}, error)

	AdminCreateUser(ctx context.Context, username string) (*model.User, error)
	AdminUpdateUser(ctx context.Context, id int, req AdminUserUpdateRequest) (*model.User, error)
	AdminDeleteUsers(ctx context.Context, ids []uint) error
	AdminCleanUnusedUsers(ctx context.Context) (int64, error)
	AdminCleanOrphanedRules(ctx context.Context) (int64, error)
	AdminListUsers(ctx context.Context, opt UserListOption) ([]model.User, int64, error)
	AdminGetUnusedUsers(ctx context.Context) ([]model.User, error)
	AdminGetOrphanedRules(ctx context.Context) ([]model.ForwardRule, error)
}

type userService struct{}

var DefaultUserService UserService = &userService{}

// Login 登录业务（无 2FA 参数的兼容入口）
func (s *userService) Login(ctx context.Context, username, password string) (*model.User, string, error) {
	return s.LoginWithTOTP(ctx, username, password, "")
}

// LoginWithTOTP 登录业务（支持两步验证 TOTP 与备用恢复码）
func (s *userService) LoginWithTOTP(ctx context.Context, username, password, totpCode string) (*model.User, string, error) {
	var user model.User
	err := model.DB.WithContext(ctx).Where("username = ?", username).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		middleware.PadPasswordCheck(password)
		return nil, "", ErrInvalidCredentials
	}
	if err != nil {
		return nil, "", ErrAuthUnavailable
	}
	if !middleware.VerifyPassword(password, user.Password) {
		return nil, "", ErrInvalidCredentials
	}
	if user.Banned {
		return nil, "", ErrUserBanned
	}
	if user.TOTPEnabled {
		if strings.TrimSpace(totpCode) == "" {
			return nil, "", ErrTOTPRequired
		}
		if !VerifyUserTOTPOrRecovery(model.DB.WithContext(ctx), &user, totpCode) {
			return nil, "", ErrInvalidTOTP
		}
	}

	token, err := createUserSession(model.DB.WithContext(ctx), &user)
	if err != nil {
		return nil, "", ErrAuthUnavailable
	}
	return &user, token, nil
}

func createUserSession(db *gorm.DB, user *model.User) (string, error) {
	token := middleware.GenerateToken()
	lifetime := 7 * 24 * time.Hour
	if user.Admin {
		lifetime = 12 * time.Hour
	}
	err := db.Create(&model.UserSession{
		UID: int64(user.ID), Token: token, TokenExpire: time.Now().Add(lifetime).Unix(),
	}).Error
	return token, err
}

// Register 用户注册
func (s *userService) Register(ctx context.Context, req *RegisterRequest) (*model.User, string, error) {
	var inviterID int64 = 0

	// Read the persisted policy. The public site-info fallback can advertise
	// defaults, but it must never authorize an account creation.
	var kv model.KV
	var policy SiteInfoConfig
	if err := model.DB.WithContext(ctx).Where("`key` = ?", "site_info").Take(&kv).Error; err != nil {
		return nil, "", ErrAuthUnavailable
	}
	if json.Unmarshal([]byte(kv.Value), &policy) != nil ||
		policy.RegisterPolicy < 0 || policy.RegisterPolicy > 2 ||
		policy.RegisterCaptchaPolicy < 0 || policy.RegisterCaptchaPolicy > 1 {
		return nil, "", ErrAuthUnavailable
	}
	if !policy.AllowRegister {
		return nil, "", ErrRegistrationDisabled
	}
	if policy.RegisterPolicy == 1 && req.InviteCode != "" {
		return nil, "", ErrInviteRegistrationNotAllowed
	}
	if policy.RegisterPolicy == 2 && req.InviteCode == "" {
		return nil, "", ErrInviteRegistrationRequired
	}

	if req.InviteCode != "" {
		var inviter model.User
		if err := model.DB.WithContext(ctx).Where("invite_code = ?", req.InviteCode).First(&inviter).Error; err != nil {
			return nil, "", ErrInvalidInviteCode
		}
		inviterID = int64(inviter.ID)
	}

	var count int64
	if err := model.DB.WithContext(ctx).Model(&model.User{}).Where("username = ?", req.Username).Count(&count).Error; err != nil {
		return nil, "", ErrAuthUnavailable
	}
	if count > 0 {
		return nil, "", ErrUsernameTaken
	}

	if policy.RegisterCaptchaPolicy == 1 {
		if req.CaptchaKey == "" {
			return nil, "", ErrCaptchaRequired
		}
		if cache.GlobalCache == nil {
			return nil, "", ErrAuthUnavailable
		}
		verified, err := cache.GlobalCache.Take(ctx, "captcha_verified:"+req.CaptchaKey)
		if err != nil && !errors.Is(err, cache.ErrNil) {
			return nil, "", ErrAuthUnavailable
		}
		if verified != "1" {
			return nil, "", ErrCaptchaInvalid
		}
	}

	hashedPassword, err := middleware.HashPassword(req.Password)
	if err != nil {
		return nil, "", ErrPasswordHashFailed
	}

	newUser := model.User{
		Username:      req.Username,
		Password:      hashedPassword,
		Admin:         false,
		Balance:       "0.00",
		AffBalance:    "0.00",
		Inviter:       inviterID,
		InviteCode:    middleware.GenerateToken()[:10],
		GroupID:       1,
		TrafficEnable: 0, // 默认 0 流量
		Expire:        0, // 未购买套餐无有效期
	}
	var token string
	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&newUser).Error; err != nil {
			return err
		}
		var err error
		token, err = createUserSession(tx, &newUser)
		return err
	})
	if err != nil {
		var exists int64
		if lookupErr := model.DB.WithContext(ctx).Model(&model.User{}).Where("username = ?", req.Username).Count(&exists).Error; lookupErr == nil && exists > 0 {
			return nil, "", ErrUsernameTaken
		}
		return nil, "", ErrAuthUnavailable
	}

	return &newUser, token, nil
}

// Logout 登出
func (s *userService) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return model.DB.WithContext(ctx).Where("token = ?", token).Delete(&model.UserSession{}).Error
}

// GetUserInfo 获取用户信息
func (s *userService) GetUserInfo(ctx context.Context, uid uint) (*model.User, error) {
	var user model.User
	if err := model.DB.WithContext(ctx).First(&user, uid).Error; err != nil {
		return nil, ErrUserNotFound
	}

	if user.InviteCode == "" {
		user.InviteCode = middleware.GenerateToken()[:10]
		model.DB.WithContext(ctx).Model(&model.User{}).Where("id = ?", user.ID).Update("invite_code", user.InviteCode)
	}

	if user.GroupID > 0 {
		var group model.UserGroup
		if err := model.DB.WithContext(ctx).First(&group, user.GroupID).Error; err == nil {
			user.GroupName = group.Name
		} else {
			user.GroupName = "默认用户组"
		}
	} else {
		user.GroupName = "默认用户组"
	}

	if user.PlanID > 0 {
		var plan model.Plan
		if err := model.DB.WithContext(ctx).First(&plan, user.PlanID).Error; err == nil {
			user.PlanName = plan.Name
			user.RenewPrice = plan.Price
		} else {
			user.PlanName = "无套餐"
			user.RenewPrice = "0.00"
		}
	} else {
		user.PlanName = "无套餐"
		user.RenewPrice = "0.00"
	}

	var usedRules int64
	model.DB.WithContext(ctx).Model(&model.ForwardRule{}).Where("uid = ?", user.ID).Count(&usedRules)
	user.UsedRules = usedRules

	return &user, nil
}

// UpdateUserColumn 更新用户单列字段
func (s *userService) UpdateUserColumn(ctx context.Context, uid uint, column string, value interface{}) error {
	allowedColumns := map[string]bool{
		"auto_renew":  true,
		"invite_code": true,
		"note":        true,
	}
	if !allowedColumns[column] {
		return ErrInvalidColumn
	}

	if column == "invite_code" {
		valStr, ok := value.(string)
		if !ok || len(valStr) < 4 || len(valStr) > 32 || strings.TrimSpace(valStr) == "" {
			return ErrInvalidInviteCodeFormat
		}
	}
	return updateUserFields(ctx, uid, map[string]interface{}{column: value})
}

func updateUserFields(ctx context.Context, uid uint, updates map[string]interface{}) error {
	db := model.DB.WithContext(ctx)
	if code, changesInviteCode := updates["invite_code"].(string); changesInviteCode && code != "" {
		inviteCodeWriteMu.Lock()
		defer inviteCodeWriteMu.Unlock()
		var owner model.User
		if err := db.Select("invite_code").First(&owner, uid).Error; err != nil {
			return err
		}
		// Leave historical codes usable when the admin edits another field.
		if owner.InviteCode != code {
			if strings.TrimSpace(code) == "" || len(code) < 4 || len(code) > 32 {
				return ErrInvalidInviteCodeFormat
			}
			var existsCount int64
			if err := db.Model(&model.User{}).Where("invite_code = ? AND id != ?", code, uid).Count(&existsCount).Error; err != nil {
				return err
			}
			if existsCount > 0 {
				return ErrInviteCodeTaken
			}
		}
	}
	return db.Model(&model.User{}).Where("id = ?", uid).Updates(updates).Error
}

// ChangePassword 普通用户修改密码
func (s *userService) ChangePassword(ctx context.Context, uid uint, oldPassword, newPassword, currentToken string) (string, error) {
	var user model.User
	if err := model.DB.WithContext(ctx).First(&user, uid).Error; err != nil {
		return "", ErrUserNotFound
	}

	if !middleware.VerifyPassword(oldPassword, user.Password) {
		return "", ErrOldPasswordIncorrect
	}

	generated := newPassword == ""
	if generated {
		newPassword = middleware.GenerateToken()[:12]
	}

	hashed, err := middleware.HashPassword(newPassword)
	if err != nil {
		return "", errors.New("加密失败")
	}

	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updated := tx.Model(&model.User{}).Where("id = ? AND password = ?", user.ID, user.Password).Update("password", hashed)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return tx.Where("uid = ? AND token != ?", user.ID, currentToken).Delete(&model.UserSession{}).Error
	})
	if err != nil {
		return "", errors.New("密码修改未完成，请刷新后重试")
	}

	return newPassword, nil
}

// AdminResetPassword 管理员为指定用户重置密码
func (s *userService) AdminResetPassword(ctx context.Context, adminUser *model.User, targetUID uint, newPassword string) (string, error) {
	if adminUser == nil || !adminUser.Admin {
		return "", ErrUnauthorized
	}

	var targetUser model.User
	if err := model.DB.WithContext(ctx).First(&targetUser, targetUID).Error; err != nil {
		return "", ErrTargetUserNotFound
	}

	if newPassword == "" {
		newPassword = middleware.GenerateToken()[:20]
	}

	hashed, err := middleware.HashPassword(newPassword)
	if err != nil {
		return "", errors.New("密码加密失败")
	}

	err = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updated := tx.Model(&model.User{}).Where("id = ?", targetUser.ID).Update("password", hashed)
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrTargetUserNotFound
		}
		return tx.Where("uid = ?", targetUser.ID).Delete(&model.UserSession{}).Error
	})
	if err != nil {
		return "", err
	}

	return newPassword, nil
}

// AdminCreateUser 管理员创建用户 (Station 10)
func (s *userService) AdminCreateUser(ctx context.Context, username string) (*model.User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, errors.New("请输入用户名")
	}

	var count int64
	model.DB.WithContext(ctx).Model(&model.User{}).Where("username = ?", username).Count(&count)
	if count > 0 {
		return nil, ErrUsernameTaken
	}

	hashed, _ := middleware.HashPassword("123456")
	newUser := model.User{
		Username:      username,
		Password:      hashed,
		Admin:         false,
		Balance:       "0.00",
		AffBalance:    "0.00",
		GroupID:       1,
		TrafficEnable: 0, // 默认 0 流量
		Expire:        0, // 未购买套餐无有效期
	}
	if err := model.DB.WithContext(ctx).Create(&newUser).Error; err != nil {
		return nil, fmt.Errorf("创建失败: %w", err)
	}

	return &newUser, nil
}

// AdminUpdateUser 管理员更新用户属性 (Station 10)
func (s *userService) AdminUpdateUser(ctx context.Context, id int, req AdminUserUpdateRequest) (*model.User, error) {
	var user model.User
	if err := model.DB.WithContext(ctx).First(&user, id).Error; err != nil {
		return nil, ErrUserNotFound
	}
	if (req.MaxRules != nil && *req.MaxRules < 0) ||
		(req.TrafficEnable != nil && *req.TrafficEnable < 0) ||
		(req.Traffic != nil && *req.Traffic < 0) ||
		(req.TrafficUsed != nil && *req.TrafficUsed < 0) ||
		(req.Expire != nil && *req.Expire < 0) {
		return nil, ErrLimitsOutOfRange
	}

	cleanUpdates := make(map[string]interface{})

	// 1. 如果请求需要自动根据套餐续期 (calc_expire)
	if req.CalcExpire != nil && *req.CalcExpire {
		planID := user.PlanID
		if req.PlanID != nil && *req.PlanID > 0 {
			planID = *req.PlanID
		}
		if planID > 0 {
			var plan model.Plan
			if err := model.DB.WithContext(ctx).First(&plan, planID).Error; err == nil {
				expiry, err := PlanExpiry(plan, user.Expire, time.Now().Unix())
				if err != nil {
					return nil, err
				}
				cleanUpdates["expire"] = expiry
			}
		}
	} else if req.Expire != nil {
		cleanUpdates["expire"] = *req.Expire
	}

	if req.Username != nil {
		cleanUpdates["username"] = strings.TrimSpace(*req.Username)
	}
	if req.Balance != nil {
		switch b := req.Balance.(type) {
		case float64:
			cleanUpdates["balance"] = fmt.Sprintf("%.2f", b)
		case string:
			cleanUpdates["balance"] = b
		}
	}
	if req.AffBalance != nil {
		switch b := req.AffBalance.(type) {
		case float64:
			cleanUpdates["aff_balance"] = fmt.Sprintf("%.2f", b)
		case string:
			cleanUpdates["aff_balance"] = b
		}
	}
	if req.Inviter != nil {
		cleanUpdates["inviter"] = *req.Inviter
	}
	if req.InviteConfig != nil {
		if *req.InviteConfig != "" {
			if err := validateInviteConfiguration(*req.InviteConfig); err != nil {
				return nil, err
			}
		}
		cleanUpdates["invite_config"] = *req.InviteConfig
	}
	if req.InviteCode != nil {
		cleanUpdates["invite_code"] = *req.InviteCode
	}
	if req.PlanID != nil {
		cleanUpdates["plan_id"] = *req.PlanID
	}
	if req.GroupID != nil {
		cleanUpdates["group_id"] = *req.GroupID
	}
	if req.MaxRules != nil {
		cleanUpdates["max_rules"] = *req.MaxRules
	}
	if req.SpeedLimit != nil {
		if *req.SpeedLimit < 0 || float64(*req.SpeedLimit) > 9e15 {
			return nil, ErrLimitsOutOfRange
		}
		cleanUpdates["speed_limit"] = *req.SpeedLimit
	}
	if req.IPLimit != nil {
		if *req.IPLimit < 0 || float64(*req.IPLimit) > 9e15 {
			return nil, ErrLimitsOutOfRange
		}
		cleanUpdates["ip_limit"] = *req.IPLimit
	}
	if req.ConnectionLimit != nil {
		if *req.ConnectionLimit < 0 || float64(*req.ConnectionLimit) > 9e15 {
			return nil, ErrLimitsOutOfRange
		}
		cleanUpdates["connection_limit"] = *req.ConnectionLimit
	}
	if req.TrafficEnable != nil {
		cleanUpdates["traffic_enable"] = *req.TrafficEnable
	} else if req.Traffic != nil {
		cleanUpdates["traffic_enable"] = *req.Traffic
	}
	if req.TrafficUsed != nil {
		cleanUpdates["traffic_used"] = *req.TrafficUsed
	}
	if req.AutoRenew != nil {
		cleanUpdates["auto_renew"] = *req.AutoRenew
	}
	if req.Banned != nil {
		cleanUpdates["banned"] = *req.Banned
	}
	if req.Admin != nil {
		cleanUpdates["admin"] = *req.Admin
	}
	if req.AllowDevice != nil {
		cleanUpdates["allow_device"] = bool(*req.AllowDevice)
	}
	if req.TelegramID != nil {
		cleanUpdates["telegram_id"] = *req.TelegramID
	}
	if req.Note != nil {
		cleanUpdates["note"] = *req.Note
	}

	if len(cleanUpdates) > 0 {
		if err := updateUserFields(ctx, user.ID, cleanUpdates); err != nil {
			return nil, fmt.Errorf("更新失败: %w", err)
		}
	}

	DefaultSubscriptionService.PushSubscriptionRules(model.DB, user.ID)

	var reloaded model.User
	_ = model.DB.WithContext(ctx).First(&reloaded, id)
	return &reloaded, nil
}

// AdminDeleteUsers 管理员批量删除用户 (Station 10)
func (s *userService) AdminDeleteUsers(ctx context.Context, ids []uint) error {
	validIDs := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id > 1 {
			validIDs = append(validIDs, id)
		}
	}
	if len(validIDs) == 0 {
		return ErrNoUsersToDelete
	}

	var rules []model.ForwardRule
	_ = model.DB.WithContext(ctx).Where("uid IN ?", validIDs).Find(&rules)

	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("uid IN ?", validIDs).Delete(&model.UserSession{}).Error; err != nil {
			return err
		}
		bindings := make([]string, 0, len(validIDs))
		for _, id := range validIDs {
			bindings = append(bindings, "telegram-bind:"+strconv.FormatUint(uint64(id), 10))
		}
		if err := tx.Where("`key` IN ?", bindings).Delete(&model.KV{}).Error; err != nil {
			return err
		}
		if err := tx.Where("uid IN ?", validIDs).Delete(&model.ForwardRule{}).Error; err != nil {
			return err
		}
		return tx.Where("id IN ?", validIDs).Delete(&model.User{}).Error
	})
	if err != nil {
		return err
	}

	for _, rule := range rules {
		GlobalNodeManager.PushRulesForForwardRule(&rule)
	}
	return nil
}

// AdminCleanUnusedUsers 清理无效未付费用户 (Station 10)
func (s *userService) AdminCleanUnusedUsers(ctx context.Context) (int64, error) {
	var users []model.User
	model.DB.WithContext(ctx).Where("admin = ? AND id > 1 AND (group_id = 0 OR group_id IS NULL) AND (balance = '0' OR balance = '0.00' OR balance = '' OR balance IS NULL)", false).Find(&users)
	if len(users) == 0 {
		return 0, nil
	}

	var uids []uint
	for _, u := range users {
		uids = append(uids, u.ID)
	}

	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("id IN ?", uids).Delete(&model.User{}).Error; err != nil {
			return err
		}
		if err := tx.Where("uid IN ?", uids).Delete(&model.ForwardRule{}).Error; err != nil {
			return err
		}
		if err := tx.Where("uid IN ?", uids).Delete(&model.DeviceGroup{}).Error; err != nil {
			return err
		}
		return tx.Where("uid IN ?", uids).Delete(&model.UserSession{}).Error
	})
	if err != nil {
		return 0, err
	}
	return int64(len(uids)), nil
}

// AdminCleanOrphanedRules 清理孤立规则 (委托至 ForwardRuleService 领域服务)
func (s *userService) AdminCleanOrphanedRules(ctx context.Context) (int64, error) {
	return DefaultForwardRuleService.AdminCleanOrphanedRules(ctx)
}

// GetUserStatistic 用户流量与规则总览统计 (Station 17 / Dashboard)
func (s *userService) GetUserStatistic(ctx context.Context, uid uint) (map[string]interface{}, error) {
	var user model.User
	var ruleStats struct {
		Total     int64
		RuleCount int64
	}
	today := trafficDay(time.Now())
	yesterday := today.AddDate(0, 0, -1)
	var rows []model.Statistic
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&user, uid).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrUserNotFound
			}
			return err
		}
		if err := tx.Model(&model.ForwardRule{}).Where("uid = ?", uid).
			Select("COALESCE(SUM(traffic_used), 0) AS total, COUNT(*) AS rule_count").Scan(&ruleStats).Error; err != nil {
			return err
		}
		return tx.Where("`key` = ? AND type IN ? AND time IN ?", strconv.FormatUint(uint64(uid), 10),
			[]string{userRawTrafficStatistic, "user_traffic"}, []int64{today.Unix(), yesterday.Unix()}).Find(&rows).Error
	})
	if err != nil {
		return nil, err
	}

	raw := make(map[int64]int64)
	billed := make(map[int64]bool)
	for _, row := range rows {
		if row.Type == userRawTrafficStatistic {
			raw[row.Time] = int64(row.Number)
		} else {
			billed[row.Time] = true
		}
	}
	daily := func(day time.Time) interface{} {
		unix := day.Unix()
		if n, ok := raw[unix]; ok {
			return n
		}
		if billed[unix] {
			return nil // 历史计费记录无法还原原始字节
		}
		return int64(0)
	}
	return map[string]interface{}{
		"traffic_today":     daily(today),
		"forwarded_bytes":   ruleStats.Total,
		"traffic_yesterday": daily(yesterday),
		"traffic_in":        nil,
		"traffic_out":       nil,
		"traffic_used":      user.TrafficUsed,
		"traffic_enable":    user.TrafficEnable,
		"rule_count":        ruleStats.RuleCount,
		"max_rules":         user.MaxRules,
		"expire":            user.Expire,
	}, nil
}

// AdminListUsers 管理端用户列表 (支持分页、字段排序与多条件检索过滤 - Station 10)
func (s *userService) AdminListUsers(ctx context.Context, opt UserListOption) ([]model.User, int64, error) {
	query := model.DB.WithContext(ctx).Model(&model.User{})

	if opt.ID != "" {
		query = query.Where("id = ?", opt.ID)
	}
	if opt.Username != "" {
		query = MatchLike(query, "username", opt.Username)
	}

	filterHandlers := map[string]ColumnFilterHandler{
		"username": func(q *gorm.DB, vals []interface{}) *gorm.DB {
			return MatchLike(q, "username", fmt.Sprintf("%v", vals[0]))
		},
		"id":          func(q *gorm.DB, vals []interface{}) *gorm.DB { return q.Where("id = ?", vals[0]) },
		"plan_id":     func(q *gorm.DB, vals []interface{}) *gorm.DB { return q.Where("plan_id = ?", vals[0]) },
		"group_id":    func(q *gorm.DB, vals []interface{}) *gorm.DB { return q.Where("group_id = ?", vals[0]) },
		"inviter":     func(q *gorm.DB, vals []interface{}) *gorm.DB { return q.Where("inviter = ?", vals[0]) },
		"telegram_id": func(q *gorm.DB, vals []interface{}) *gorm.DB { return q.Where("telegram_id = ?", vals[0]) },
		"admin":       func(q *gorm.DB, vals []interface{}) *gorm.DB { return q.Where("admin IN ?", vals) },
		"banned":      func(q *gorm.DB, vals []interface{}) *gorm.DB { return q.Where("banned IN ?", vals) },
	}
	query = ApplyJSONColumnFilters(query, opt.FilterStr, filterHandlers)

	var totalCount int64
	if err := query.Count(&totalCount).Error; err != nil {
		return nil, 0, err
	}

	allowedSortCols := map[string]string{
		"id": "id", "username": "username", "expire": "expire", "traffic_used": "traffic_used",
		"plan_id": "plan_id", "group_id": "group_id", "max_rules": "max_rules",
		"balance": "CAST(balance AS DECIMAL(20,2))", "aff_balance": "CAST(aff_balance AS DECIMAL(20,2))",
		"inviter": "inviter", "telegram_id": "telegram_id",
		"admin": "admin", "banned": "banned",
	}
	query = ApplySafeOrder(query, OrderSpec{Key: opt.OrderCol, Descend: opt.OrderDesc}, allowedSortCols, "id DESC")
	query = PaginationSpec{Page: opt.Page, Size: opt.Size}.Apply(query)

	var users []model.User
	err := query.Find(&users).Error
	return users, totalCount, err
}

// AdminGetUnusedUsers 获取所有未付费无效用户
func (s *userService) AdminGetUnusedUsers(ctx context.Context) ([]model.User, error) {
	var users []model.User
	err := model.DB.WithContext(ctx).Where("admin = ? AND id > 1 AND (group_id = 0 OR group_id IS NULL) AND (balance = '0' OR balance = '0.00' OR balance = '' OR balance IS NULL)", false).Find(&users).Error
	return users, err
}

// AdminGetOrphanedRules 获取所有孤立规则 (委托至 ForwardRuleService 领域服务)
func (s *userService) AdminGetOrphanedRules(ctx context.Context) ([]model.ForwardRule, error) {
	return DefaultForwardRuleService.AdminGetOrphanedRules(ctx)
}
