package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/config"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/forwarder"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupTelemetryTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "telemetry_service_test.db")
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
	DefaultConfigService.InvalidateCache()
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}
	model.DB = db
	return db
}

func TestTelemetryService_LookingGlassAndSystemInfo(t *testing.T) {
	setupTelemetryTestDB(t)
	ctx := context.Background()
	svc := DefaultTelemetryService

	// 1. 目标地址格式验证
	if !IsValidProbeTarget("127.0.0.1") {
		t.Fatalf("expected 127.0.0.1 valid")
	}
	if !IsValidProbeTarget("google.com") {
		t.Fatalf("expected google.com valid")
	}
	if IsValidProbeTarget("127.0.0.1; rm -rf /") {
		t.Fatalf("expected injection command invalid")
	}
	if IsValidProbeTarget("invalid space host") {
		t.Fatalf("expected space host invalid")
	}

	user := &model.User{ID: 1}
	if _, err := svc.ExecuteLookingGlass(ctx, user, "", "ping", "127.0.0.1"); !errors.Is(err, forwarder.ErrDestinationDenied) {
		t.Fatalf("expected loopback denial, got %v", err)
	}

	// 3. 非法目标拦截
	if _, err := svc.ExecuteLookingGlass(ctx, user, "", "ping", "bad;cmd"); err != ErrInvalidTarget {
		t.Fatalf("expected ErrInvalidTarget, got %v", err)
	}

	// 4. 系统信息
	info := svc.GetSystemInfo(ctx)
	if info["version"] != "20261022-open" || info["name"] != "HyperRelay" {
		t.Fatalf("unexpected system info: %+v", info)
	}
}

func TestTelemetryService_NodeOperations(t *testing.T) {
	db := setupTelemetryTestDB(t)
	ctx := context.Background()
	svc := DefaultTelemetryService

	// 1. 创建节点设备组
	dg := model.DeviceGroup{
		Name:  "Probe Node 1",
		Token: "probe-tok-12345",
		Type:  model.DGTypeInbound,
	}
	db.Create(&dg)

	// 2. ResolveNodeToken 测试
	token, err := svc.ResolveNodeToken(ctx, "probe-tok-12345")
	if err != nil || token != "probe-tok-12345" {
		t.Fatalf("expected direct token probe-tok-12345, got %s, err: %v", token, err)
	}

	// 3. SetNodeWeight 权重调整
	if err := svc.SetNodeWeight(ctx, "probe-tok-12345", 5); err != nil {
		t.Fatalf("SetNodeWeight failed: %v", err)
	}

	// 4. GetNodeRuleStatus 离线检测
	_, err = svc.GetNodeRuleStatus(ctx, dg.ID)
	if err == nil || err.Error() != "节点未连接" {
		t.Fatalf("expected '节点未连接', got %v", err)
	}

	// 5. KickNode 踢下线并标记 hide_status
	if err := svc.KickNode(ctx, "probe-tok-12345"); err != nil {
		t.Fatalf("KickNode failed: %v", err)
	}

	// 6. KickOfflineNodes 批量清理
	if err := svc.KickOfflineNodes(ctx); err != nil {
		t.Fatalf("KickOfflineNodes failed: %v", err)
	}

	var updatedDG model.DeviceGroup
	db.First(&updatedDG, dg.ID)
	if updatedDG.HideStatus != 1 {
		t.Fatalf("expected HideStatus 1 after kick offline, got %d", updatedDG.HideStatus)
	}
}

func TestDeviceGroupService_ClientDebugConfigAndOrder(t *testing.T) {
	db := setupTelemetryTestDB(t)
	ctx := context.Background()
	dgSvc := DefaultDeviceGroupService
	planSvc := DefaultPlanService
	ugSvc := DefaultUserGroupService

	// 1. 创建测试节点
	dg := model.DeviceGroup{
		Name:   "Client Debug Node",
		Token:  "client-dbg-tok",
		Type:   model.DGTypeInbound,
		Config: `{"tls":true}`,
	}
	db.Create(&dg)

	// 2. 获取客户端调试配置
	dbg, err := dgSvc.GetClientDebugConfig(ctx, "client-dbg-tok")
	if err != nil {
		t.Fatalf("GetClientDebugConfig failed: %v", err)
	}
	if dbg.DeviceGroup.ID != dg.ID {
		t.Fatalf("expected group ID %d, got %d", dg.ID, dbg.DeviceGroup.ID)
	}
	if dbg.ParsedConfig["tls"] != true {
		t.Fatalf("expected parsed config tls: true, got %v", dbg.ParsedConfig["tls"])
	}

	// 3. 顺序更新
	if err := dgSvc.UpdateGroupOrder(ctx, nil, 0, dg.ID, 99); err != nil {
		t.Fatalf("UpdateGroupOrder failed: %v", err)
	}
	var checkDG model.DeviceGroup
	db.First(&checkDG, dg.ID)
	if checkDG.ShowOrder != 99 {
		t.Fatalf("expected show_order 99, got %d", checkDG.ShowOrder)
	}

	// 4. Plan 与 UserGroup 顺序更新
	plan := model.Plan{Name: "Order Plan", Price: "10.00"}
	db.Create(&plan)
	if err := planSvc.UpdatePlanOrder(ctx, plan.ID, 42); err != nil {
		t.Fatalf("UpdatePlanOrder failed: %v", err)
	}
	var checkPlan model.Plan
	db.First(&checkPlan, plan.ID)
	if checkPlan.ShowOrder != 42 {
		t.Fatalf("expected plan show_order 42, got %d", checkPlan.ShowOrder)
	}

	ug := model.UserGroup{Name: "Order UG"}
	db.Create(&ug)
	if err := ugSvc.UpdateGroupOrder(ctx, ug.ID, 77); err != nil {
		t.Fatalf("UpdateGroupOrder failed: %v", err)
	}
	var checkUG model.UserGroup
	db.First(&checkUG, ug.ID)
	if checkUG.ShowOrder != 77 {
		t.Fatalf("expected ug show_order 77, got %d", checkUG.ShowOrder)
	}
}

func TestTelemetryService_TrustFingerprints(t *testing.T) {
	setupTelemetryTestDB(t)
	origCfg := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = origCfg })

	tmpPublic := t.TempDir()
	dlDir := filepath.Join(tmpPublic, "download")
	if err := os.MkdirAll(dlDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	pubData := []byte("-----BEGIN PUBLIC KEY-----\nTESTKEY\n-----END PUBLIC KEY-----\n")
	caData := []byte("-----BEGIN CERTIFICATE-----\nTESTCA\n-----END CERTIFICATE-----\n")
	if err := os.WriteFile(filepath.Join(dlDir, "release-signing.pub"), pubData, 0644); err != nil {
		t.Fatalf("write pub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "master-ca.crt"), caData, 0644); err != nil {
		t.Fatalf("write ca: %v", err)
	}
	wantPub := sha256.Sum256(pubData)
	wantCA := sha256.Sum256(caData)

	// 1. Direct TLS disabled -> signing_pub_sha256 exposed, self_signed_ca_sha256 omitted
	config.GlobalConfig.HTMLPath = tmpPublic
	config.GlobalConfig.TLSCert = ""
	info := DefaultTelemetryService.GetSystemInfo(context.Background())
	if got := info["signing_pub_sha256"]; got != hex.EncodeToString(wantPub[:]) {
		t.Fatalf("signing_pub_sha256=%v, want %s", got, hex.EncodeToString(wantPub[:]))
	}
	if _, exists := info["self_signed_ca_sha256"]; exists {
		t.Fatalf("expected self_signed_ca_sha256 omitted when TLSCert is empty")
	}
	if info["tls_enabled"] != false {
		t.Fatalf("expected tls_enabled=false, got %v", info["tls_enabled"])
	}

	// 2. Direct TLS enabled -> both fingerprints exposed
	config.GlobalConfig.TLSCert = "/etc/hyperrelay/tls.crt"
	info = DefaultTelemetryService.GetSystemInfo(context.Background())
	if got := info["self_signed_ca_sha256"]; got != hex.EncodeToString(wantCA[:]) {
		t.Fatalf("self_signed_ca_sha256=%v, want %s", got, hex.EncodeToString(wantCA[:]))
	}
	if info["tls_enabled"] != true {
		t.Fatalf("expected tls_enabled=true, got %v", info["tls_enabled"])
	}
}
