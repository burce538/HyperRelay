package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hyperrelay/internal/master/model"

	"gorm.io/gorm"
)

func setupNotifyTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "notify_service_test.db")
	db, err := model.InitDB(dbPath, false)
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}
	return db
}

func TestNotifyService_NotificationSettings(t *testing.T) {
	db := setupNotifyTestDB(t)
	ctx := context.Background()
	user := model.User{Username: "notify_user"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	settings := []model.UserNotificationSetting{
		{MsgType: "order_paid", Channel: 1, Mode: 1, List: "all"},
		{MsgType: "node_offline", Channel: 2, Mode: 0, List: "admin"},
	}
	if err := DefaultNotifyService.SaveNotificationSettings(ctx, user.ID, settings); err != nil {
		t.Fatal(err)
	}
	loaded, err := DefaultNotifyService.GetNotificationSettings(ctx, user.ID)
	if err != nil || len(loaded) != len(settings) {
		t.Fatalf("load notification settings: got %d, err=%v", len(loaded), err)
	}
	wantByType := make(map[string]model.UserNotificationSetting, len(settings))
	for _, setting := range settings {
		wantByType[setting.MsgType] = setting
	}
	for _, setting := range loaded {
		want := wantByType[setting.MsgType]
		if setting.UID != int64(user.ID) || setting.Channel != want.Channel || setting.Mode != want.Mode || setting.List != want.List {
			t.Fatalf("unexpected notification setting: %+v", setting)
		}
		delete(wantByType, setting.MsgType)
	}
}

func TestNotifyService_TelegramBinding(t *testing.T) {
	db := setupNotifyTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	svc := DefaultNotifyService

	user := &model.User{Username: "tg_user"}
	db.Create(user)

	// 1. 未配置 Webhook 时请求绑定 -> 拒绝
	if _, err := svc.RequestTelegramBind(ctx, user.ID, false); err != ErrTelegramBindRejected {
		t.Fatalf("expected ErrTelegramBindRejected when unconfigured, got %v", err)
	}

	// 2. 配置 Telegram Bot 开启 Webhook
	tgConfig := `{"enable": true, "token": "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11", "webhook_secret": "custom_webhook_secret_12345678901234"}`
	db.Create(&model.KV{Key: TelegramBotConfigKey, Value: tgConfig})

	// 3. 生成绑定挑战指令
	msg, err := svc.RequestTelegramBind(ctx, user.ID, false)
	if err != nil {
		t.Fatalf("RequestTelegramBind failed: %v", err)
	}
	if !strings.Contains(msg, "/bind") {
		t.Fatalf("expected /bind instruction, got %s", msg)
	}

	// 提取 token
	parts := strings.Split(msg, "/bind ")
	if len(parts) != 2 {
		t.Fatalf("unexpected message format: %s", msg)
	}
	idToken := strings.TrimSpace(parts[1])
	subParts := strings.Split(idToken, ".")
	token := subParts[1]

	// 4. 消费绑定挑战
	if err := svc.ConsumeTelegramBinding(ctx, user.ID, token, 99887766); err != nil {
		t.Fatalf("ConsumeTelegramBinding failed: %v", err)
	}

	var updatedUser model.User
	db.First(&updatedUser, user.ID)
	if updatedUser.TelegramID != 99887766 {
		t.Fatalf("expected telegram_id 99887766, got %d", updatedUser.TelegramID)
	}

	// 5. 再次消费同一 token -> 失败（已核销）
	if err := svc.ConsumeTelegramBinding(ctx, user.ID, token, 99887766); err != ErrTelegramBindRejected {
		t.Fatalf("expected rejection for reused token, got %v", err)
	}

	// 6. 解绑
	unbindMsg, err := svc.RequestTelegramBind(ctx, user.ID, true)
	if err != nil || !strings.Contains(unbindMsg, "成功") {
		t.Fatalf("unbind failed: %v, msg=%s", err, unbindMsg)
	}
	db.First(&updatedUser, user.ID)
	if updatedUser.TelegramID != 0 {
		t.Fatalf("expected telegram_id 0 after unbind, got %d", updatedUser.TelegramID)
	}
}
