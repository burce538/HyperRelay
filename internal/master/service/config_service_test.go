package service

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupConfigTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "config_service_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	t.Cleanup(func() {
		DefaultConfigService.InvalidateCache()
		if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}
	model.DB = db
	return db
}

func TestConfigService_GetAndPutKV(t *testing.T) {
	setupConfigTestDB(t)
	ctx := context.Background()
	svc := DefaultConfigService

	// 1. 默认兜底配置
	siteInfoStr, err := svc.GetKV(ctx, "site_info")
	if err != nil || siteInfoStr == "" {
		t.Fatalf("expected default site_info, got: %s, %v", siteInfoStr, err)
	}

	siteInfo, err := svc.GetSiteInfo(ctx)
	if err != nil || siteInfo.Title != "HyperRelay" {
		t.Fatalf("unexpected parsed siteInfo: %+v, %v", siteInfo, err)
	}

	// 2. 空配置校验拦截
	if err := svc.PutKV(ctx, "site_info", []byte(`{"value": ""}`)); err != ErrConfigEmpty {
		t.Fatalf("expected ErrConfigEmpty, got %v", err)
	}

	// 3. 非法 JSON 校验拦截
	if err := svc.PutKV(ctx, "site_info", []byte(`{"value": "invalid-json"}`)); err == nil {
		t.Fatalf("expected error for invalid json, got nil")
	}

	// 4. 正常更新 site_info
	validJSON := `{"title": "Custom Title", "allow_register": true, "allow_single_tunnel": true, "allow_looking_glass": true}`
	if err := svc.PutKV(ctx, "site_info", []byte(`{"value": "`+validJSON+`"}`)); err != nil {
		// 或者直接传 JSON 结构
		if err2 := svc.PutKV(ctx, "site_info", []byte(validJSON)); err2 != nil {
			t.Fatalf("PutKV failed: %v / %v", err, err2)
		}
	}

	updated, err := svc.GetSiteInfo(ctx)
	if err != nil || updated.Title != "Custom Title" || !updated.AllowRegister {
		t.Fatalf("unexpected updated siteInfo: %+v", updated)
	}

	// 4.1 校验 site_info ui_style
	for _, style := range []string{"obsidian", "infra", "emerald", "swiss"} {
		payload := `{"title":"Custom Title","ui_style":` + strconv.Quote(style) + `}`
		if err := svc.PutKV(ctx, "site_info", []byte(`{"value":`+strconv.Quote(payload)+`}`)); err != nil {
			t.Fatalf("expected PutKV with ui_style=%s to succeed, got: %v", style, err)
		}
		got, err := svc.GetSiteInfo(ctx)
		if err != nil || got.UIStyle != style {
			t.Fatalf("expected GetSiteInfo UIStyle=%q, got %q (%v)", style, got.UIStyle, err)
		}
	}
	if err := svc.PutKV(ctx, "site_info", []byte(`{"value":"{\"title\":\"Custom Title\",\"ui_style\":\"neon\"}"}`)); err == nil {
		t.Fatalf("expected invalid ui_style to be rejected")
	}

	// 5. 校验其它核心配置的防御性拦截 (invite_config, payment_info, telegram-bot-config, device-offline-notify-config)
	coreKeys := []string{"invite_config", "payment_info", "telegram-bot-config", "device-offline-notify-config"}
	for _, key := range coreKeys {
		// 空内容拦截
		if err := svc.PutKV(ctx, key, []byte(`{"value": ""}`)); err != ErrConfigEmpty {
			t.Errorf("expected ErrConfigEmpty for %s, got: %v", key, err)
		}

		// 非法 JSON 拦截
		if err := svc.PutKV(ctx, key, []byte(`{"value": "not-valid-json"}`)); err == nil {
			t.Errorf("expected error for %s with invalid json, got nil", key)
		}

		// 合法 JSON 写入通过 (支持直接传 JSON 对象或传转义后的 value 字符串)
		validKV := `{"enable":true,"custom":"test"}`
		valObj := `{"value":` + strconv.Quote(validKV) + `}`
		if err := svc.PutKV(ctx, key, []byte(valObj)); err != nil {
			t.Errorf("expected PutKV to succeed for %s, got: %v", key, err)
		}
		val, err := svc.GetKV(ctx, key)
		if err != nil || val != validKV {
			t.Errorf("expected GetKV(%s) = %s, got: %s, %v", key, validKV, val, err)
		}
	}
}

func TestConfigService_ReadFailureDoesNotReturnOrCacheDefaults(t *testing.T) {
	db := setupConfigTestDB(t)
	const key = "invite_config"
	const configured = `{"enable":true,"commission_rate":"0.20"}`
	if err := db.Create(&model.KV{Key: key, Value: configured}).Error; err != nil {
		t.Fatal(err)
	}
	svc := &configService{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if value, err := svc.GetKV(ctx, key); value != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled read without a default value, got %q, %v", value, err)
	}
	if value, err := svc.GetKV(context.Background(), key); err != nil || value != configured {
		t.Fatalf("expected stored value after retry, got %q, %v", value, err)
	}
}
