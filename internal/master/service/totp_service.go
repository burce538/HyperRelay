package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"sync"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

var (
	ErrTOTPRequired         = errors.New("请输入两步验证码 (2FA)")
	ErrInvalidTOTP          = errors.New("两步验证码或恢复码无效")
	ErrTOTPAlreadyEnabled   = errors.New("两步验证已启用")
	ErrTOTPNotSetup         = errors.New("请先生成两步验证密钥")
	ErrTelegramBotDisabled  = errors.New("站点未启用 Telegram Bot，暂不支持 Telegram 自助找回密码")
	ErrInvalidResetCode     = errors.New("验证码无效或已过期")
)

const (
	totpPeriodSeconds = 30
	totpDigits        = 6
)

// GenerateTOTPSecret 生成 160-bit Base32 密钥 (RFC 6238 / Google Authenticator 兼容)
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf), nil
}

// TOTPCode 计算指定时间点的 6 位 TOTP 动态口令
func TOTPCode(secret string, at time.Time) (string, error) {
	cleaned := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(cleaned)
	if err != nil || len(key) < 10 {
		return "", errors.New("invalid totp secret")
	}
	counter := uint64(at.Unix() / totpPeriodSeconds)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	return fmt.Sprintf("%06d", code%1000000), nil
}

// VerifyTOTP 校验 6 位 TOTP 验证码（允许前后 1 个时间步 ±30s 时钟偏移）
func VerifyTOTP(secret, code string, now time.Time) bool {
	code = strings.TrimSpace(code)
	if len(code) != totpDigits {
		return false
	}
	for _, skew := range []int64{-totpPeriodSeconds, 0, totpPeriodSeconds} {
		expected, err := TOTPCode(secret, now.Add(time.Duration(skew)*time.Second))
		if err == nil && subtle.ConstantTimeCompare([]byte(code), []byte(expected)) == 1 {
			return true
		}
	}
	return false
}

// BuildOTPAuthURI 生成标准 otpauth:// URI 供验证器 App 导入或生成二维码
func BuildOTPAuthURI(issuer, account, secret string) string {
	if strings.TrimSpace(issuer) == "" {
		issuer = "HyperRelay"
	}
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + label + "?" + q.Encode()
}

func generateRecoveryCodes(count int) ([]string, []string, error) {
	plain := make([]string, 0, count)
	hashes := make([]string, 0, count)
	for i := 0; i < count; i++ {
		buf := make([]byte, 4)
		if _, err := rand.Read(buf); err != nil {
			return nil, nil, err
		}
		h := strings.ToUpper(hex.EncodeToString(buf))
		code := h[:4] + "-" + h[4:]
		plain = append(plain, code)
		sum := sha256.Sum256([]byte(normalizeRecoveryCode(code)))
		hashes = append(hashes, hex.EncodeToString(sum[:]))
	}
	return plain, hashes, nil
}

func normalizeRecoveryCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(code), "-", ""), " ", ""))
}

func consumeRecoveryCode(db *gorm.DB, user *model.User, code string) bool {
	if user.TOTPRecoveryHashes == "" {
		return false
	}
	var hashes []string
	if err := json.Unmarshal([]byte(user.TOTPRecoveryHashes), &hashes); err != nil || len(hashes) == 0 {
		return false
	}
	sum := sha256.Sum256([]byte(normalizeRecoveryCode(code)))
	target := hex.EncodeToString(sum[:])
	matchedIdx := -1
	for i, h := range hashes {
		if subtle.ConstantTimeCompare([]byte(h), []byte(target)) == 1 {
			matchedIdx = i
			break
		}
	}
	if matchedIdx < 0 {
		return false
	}
	remaining := append(hashes[:matchedIdx], hashes[matchedIdx+1:]...)
	encoded, _ := json.Marshal(remaining)
	if err := db.Model(&model.User{}).Where("id = ?", user.ID).Update("totp_recovery_hashes", string(encoded)).Error; err != nil {
		return false
	}
	user.TOTPRecoveryHashes = string(encoded)
	return true
}

// VerifyUserTOTPOrRecovery 校验用户的 TOTP 动态码或一次性恢复码
func VerifyUserTOTPOrRecovery(db *gorm.DB, user *model.User, code string) bool {
	code = strings.TrimSpace(code)
	if code == "" || !user.TOTPEnabled || user.TOTPSecret == "" {
		return false
	}
	if VerifyTOTP(user.TOTPSecret, code, time.Now()) {
		return true
	}
	return consumeRecoveryCode(db, user, code)
}

// SetupTOTP 为当前用户生成待绑定的 TOTP 密钥（未校验前不开启）
func SetupTOTP(ctx context.Context, uid uint) (map[string]interface{}, error) {
	var user model.User
	if err := model.DB.WithContext(ctx).First(&user, uid).Error; err != nil {
		return nil, errors.New("用户不存在")
	}
	if user.TOTPEnabled {
		return nil, ErrTOTPAlreadyEnabled
	}
	secret, err := GenerateTOTPSecret()
	if err != nil {
		return nil, err
	}
	if err := model.DB.WithContext(ctx).Model(&model.User{}).Where("id = ? AND totp_enabled = ?", uid, false).
		Update("totp_secret", secret).Error; err != nil {
		return nil, err
	}
	issuer := "HyperRelay"
	if site, err := DefaultConfigService.GetSiteInfo(ctx); err == nil && strings.TrimSpace(site.Title) != "" {
		issuer = strings.TrimSpace(site.Title)
	}
	return map[string]interface{}{
		"secret":      secret,
		"issuer":      issuer,
		"account":     user.Username,
		"otpauth_uri": BuildOTPAuthURI(issuer, user.Username, secret),
	}, nil
}

// EnableTOTP 验证 6 位动态口令并正式开启两步验证，返回一次性备用恢复码
func EnableTOTP(ctx context.Context, uid uint, code string) ([]string, error) {
	var user model.User
	if err := model.DB.WithContext(ctx).First(&user, uid).Error; err != nil {
		return nil, errors.New("用户不存在")
	}
	if user.TOTPEnabled {
		return nil, ErrTOTPAlreadyEnabled
	}
	if user.TOTPSecret == "" {
		return nil, ErrTOTPNotSetup
	}
	if !VerifyTOTP(user.TOTPSecret, code, time.Now()) {
		return nil, ErrInvalidTOTP
	}
	plain, hashes, err := generateRecoveryCodes(8)
	if err != nil {
		return nil, err
	}
	rawHashes, _ := json.Marshal(hashes)
	if err := model.DB.WithContext(ctx).Model(&model.User{}).Where("id = ?", uid).Updates(map[string]interface{}{
		"totp_enabled":         true,
		"totp_recovery_hashes": string(rawHashes),
	}).Error; err != nil {
		return nil, err
	}
	return plain, nil
}

// DisableTOTP 校验当前密码与动态口令（或恢复码）后关闭两步验证
func DisableTOTP(ctx context.Context, uid uint, password, code string) error {
	var user model.User
	if err := model.DB.WithContext(ctx).First(&user, uid).Error; err != nil {
		return errors.New("用户不存在")
	}
	if !user.TOTPEnabled {
		return errors.New("两步验证未启用")
	}
	if !middleware.VerifyPassword(password, user.Password) {
		return errors.New("当前密码错误")
	}
	if !VerifyUserTOTPOrRecovery(model.DB.WithContext(ctx), &user, code) {
		return ErrInvalidTOTP
	}
	return model.DB.WithContext(ctx).Model(&model.User{}).Where("id = ?", uid).Updates(map[string]interface{}{
		"totp_enabled":         false,
		"totp_secret":          "",
		"totp_recovery_hashes": "",
	}).Error
}

// AdminResetTOTP 管理员强制解除指定用户的两步验证（防止验证器丢失锁死）
func AdminResetTOTP(ctx context.Context, targetUID uint) error {
	res := model.DB.WithContext(ctx).Model(&model.User{}).Where("id = ?", targetUID).Updates(map[string]interface{}{
		"totp_enabled":         false,
		"totp_secret":          "",
		"totp_recovery_hashes": "",
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("用户不存在")
	}
	return nil
}

// ================= Telegram 自助找回密码 =================

type tgPasswordResetEntry struct {
	codeHash string
	expireAt time.Time
	attempts int
}

var (
	tgResetMu    sync.Mutex
	tgResetStore = map[uint]*tgPasswordResetEntry{}
)

func randomSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// RequestTelegramPasswordReset 向已绑定 Telegram 的账号发送 6 位一次性重置验证码
func RequestTelegramPasswordReset(ctx context.Context, username string) error {
	cfg, err := DefaultConfigService.GetTelegramBotConfig(ctx)
	if err != nil || !cfg.Enable || strings.TrimSpace(cfg.Token) == "" {
		return ErrTelegramBotDisabled
	}

	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("请输入用户名")
	}

	var user model.User
	if err := model.DB.WithContext(ctx).Where("username = ?", username).First(&user).Error; err != nil {
		// 不泄露账号是否存在
		return nil
	}
	if user.Banned || user.TelegramID <= 0 {
		// 不泄露是否已绑定 Telegram
		return nil
	}

	code, err := randomSixDigitCode()
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(code))
	now := time.Now()

	tgResetMu.Lock()
	for uid, entry := range tgResetStore {
		if now.After(entry.expireAt) {
			delete(tgResetStore, uid)
		}
	}
	tgResetStore[user.ID] = &tgPasswordResetEntry{
		codeHash: hex.EncodeToString(sum[:]),
		expireAt: now.Add(10 * time.Minute),
		attempts: 0,
	}
	tgResetMu.Unlock()

	siteTitle := "HyperRelay"
	if site, err := DefaultConfigService.GetSiteInfo(ctx); err == nil && strings.TrimSpace(site.Title) != "" {
		siteTitle = strings.TrimSpace(site.Title)
	}
	text := fmt.Sprintf("[%s] 密码重置验证码：%s\n账号：%s\n有效期 10 分钟，如非本人操作请忽略本消息。", siteTitle, code, user.Username)
	if err := telegramRequest(ctx, *cfg, "sendMessage", map[string]any{
		"chat_id": user.TelegramID,
		"text":    text,
	}, nil); err != nil {
		tgResetMu.Lock()
		delete(tgResetStore, user.ID)
		tgResetMu.Unlock()
		return errors.New("Telegram 验证码发送失败，请稍后重试")
	}
	return nil
}

// ConfirmTelegramPasswordReset 校验 Telegram 6 位验证码并重置密码、吊销所有旧会话
func ConfirmTelegramPasswordReset(ctx context.Context, username, code, newPassword string) error {
	username = strings.TrimSpace(username)
	code = strings.TrimSpace(code)
	if username == "" || len(code) != 6 {
		return ErrInvalidResetCode
	}
	if len(newPassword) < 6 || len(newPassword) > 72 {
		return errors.New("新密码长度需在 6 到 72 位之间")
	}

	var user model.User
	if err := model.DB.WithContext(ctx).Where("username = ?", username).First(&user).Error; err != nil || user.Banned || user.TelegramID <= 0 {
		return ErrInvalidResetCode
	}

	sum := sha256.Sum256([]byte(code))
	gotHash := hex.EncodeToString(sum[:])

	tgResetMu.Lock()
	entry := tgResetStore[user.ID]
	if entry == nil || time.Now().After(entry.expireAt) {
		delete(tgResetStore, user.ID)
		tgResetMu.Unlock()
		return ErrInvalidResetCode
	}
	entry.attempts++
	matched := subtle.ConstantTimeCompare([]byte(entry.codeHash), []byte(gotHash)) == 1
	if matched || entry.attempts >= 5 {
		delete(tgResetStore, user.ID)
	}
	tgResetMu.Unlock()

	if !matched {
		return ErrInvalidResetCode
	}

	hashed, err := middleware.HashPassword(newPassword)
	if err != nil {
		return err
	}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Update("password", hashed).Error; err != nil {
			return err
		}
		return tx.Where("uid = ?", user.ID).Delete(&model.UserSession{}).Error
	})
}
