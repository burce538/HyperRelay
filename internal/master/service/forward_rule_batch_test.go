package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupBatchTestDB(t *testing.T) *gorm.DB {
	dbPath := filepath.Join(t.TempDir(), "forward_rule_batch_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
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
	model.DB = db
	return db
}

func TestForwardRuleService_SingleAndBatchPortHandling(t *testing.T) {
	db := setupBatchTestDB(t)
	ctx := context.Background()
	svc := DefaultForwardRuleService
	user := model.User{Username: "port_tester"}
	in := model.DeviceGroup{Name: "Entry", Type: model.DGTypeInbound, PortRange: "20000-20002"}
	out := model.DeviceGroup{Name: "Exit", Type: model.DGTypeOutboundBySite}
	for _, row := range []interface{}{&user, &in, &out} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	uid := int64(user.ID)
	req := ForwardRuleSaveRequest{
		Name: "single", DeviceGroupIn: int64(in.ID), DeviceGroupOut: new(int64(out.ID)),
		ListenPort: 20000, TargetHost: "192.0.2.1", TargetPort: 8080,
	}
	if _, err := svc.CreateRule(ctx, &user, uid, 0, req); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateRule(ctx, &user, uid, 0, req); !errors.Is(err, ErrPortInUse) {
		t.Fatalf("single create on an occupied port: %v", err)
	}
	batch := BatchCreateRequest{
		DeviceGroupIn: req.DeviceGroupIn, DeviceGroupOut: *req.DeviceGroupOut,
		JsonSettings: `{"protocol":"tcp"}`,
		Content:      `{"name":"batch","listen_port":20000,"dest":["192.0.2.1:8081"]}` + "\ninvalid,192.0.2.1:0",
	}
	created, rejected, err := svc.BatchCreateRules(ctx, &user, uid, 0, batch)
	if err != nil || created != 1 || rejected != 1 {
		t.Fatalf("batch create: created=%d rejected=%d err=%v", created, rejected, err)
	}
	var imported model.ForwardRule
	if err := db.Where("uid = ? AND name = ?", uid, "batch").First(&imported).Error; err != nil {
		t.Fatal(err)
	}
	cfg := imported.GetParsedConfig()
	if imported.ListenPort != 20001 || cfg.Protocol != "tcp" || len(cfg.Targets) != 1 || cfg.Targets[0] != "192.0.2.1:8081" {
		t.Fatalf("batch rule: port=%d config=%s", imported.ListenPort, imported.Config)
	}
}

func TestForwardRuleService_BatchOperations(t *testing.T) {
	db := setupBatchTestDB(t)
	ctx := context.Background()
	svc := DefaultForwardRuleService

	user := &model.User{Username: "batch_tester", MaxRules: 10}
	db.Create(user)
	targetUID := int64(user.ID)

	inDG := &model.DeviceGroup{
		Name:      "Inbound Group",
		Type:      model.DGTypeInbound,
		PortRange: "10000-20000",
		Token:     "tok-in-batch",
	}
	outDG := &model.DeviceGroup{
		Name:  "Outbound Group",
		Type:  model.DGTypeOutboundBySite,
		Token: "tok-out-batch",
	}
	db.Create(inDG)
	db.Create(outDG)

	// 1. 测试 BatchCreateRules 批量导入规则
	createReq := BatchCreateRequest{
		DeviceGroupIn:  int64(inDG.ID),
		DeviceGroupOut: int64(outDG.ID),
		Content:        "test1,1.1.1.1:80\ntest2,8.8.8.8:53\n",
	}

	createdCount, rejectedCount, err := svc.BatchCreateRules(ctx, user, targetUID, 0, createReq)
	if err != nil {
		t.Fatalf("BatchCreateRules failed: %v", err)
	}
	if createdCount != 2 {
		t.Fatalf("expected 2 created, got %d (rejected: %d)", createdCount, rejectedCount)
	}

	// 2. 测试 ListRules 列表查询与分页
	rules, total, err := svc.ListRules(ctx, user, targetUID, "", "", nil, "id", "true", 1, 10)
	if err != nil {
		t.Fatalf("ListRules failed: %v", err)
	}
	if total != 2 || len(rules) != 2 {
		t.Fatalf("expected total 2 and len 2, got total %d, len %d", total, len(rules))
	}
	ruleIDs := []uint{rules[0].ID, rules[1].ID}

	// 3. 测试 BatchUpdateRules 批量更新规则 (如批量暂停)
	updateItems := []BatchUpdateItem{
		{
			IDs:    ruleIDs,
			Column: "paused",
			Value:  true,
		},
	}
	if err := svc.BatchUpdateRules(ctx, user, targetUID, updateItems); err != nil {
		t.Fatalf("BatchUpdateRules pause failed: %v", err)
	}

	// 验证已暂停
	var countPaused int64
	db.Model(&model.ForwardRule{}).Where("uid = ? AND paused = ?", targetUID, true).Count(&countPaused)
	if countPaused != 2 {
		t.Fatalf("expected 2 paused rules, got %d", countPaused)
	}

	// 4. 测试 BatchChangeRules 按监听端口修改后端目标
	firstRule := rules[0]
	changeContent := "9.9.9.9:443"
	if firstRule.ListenPort > 0 {
		// 格式: "<listen_port>,9.9.9.9:443"
		changeReq := BatchChangeRequest{
			DeviceGroupIn: int64(inDG.ID),
			Content:       fmt.Sprintf("%d,%s", firstRule.ListenPort, changeContent),
		}
		updatedCount, _, err := svc.BatchChangeRules(ctx, user, targetUID, changeReq)
		if err != nil {
			t.Fatalf("BatchChangeRules failed: %v", err)
		}
		if updatedCount != 1 {
			t.Fatalf("expected 1 updated rule, got %d", updatedCount)
		}
	}

	// 5. 测试 SearchRules 检索
	searchReq := SearchRuleRequest{
		Name: "test",
	}
	searchResults, err := svc.SearchRules(ctx, user, targetUID, searchReq)
	if err != nil {
		t.Fatalf("SearchRules failed: %v", err)
	}
	if len(searchResults) != 2 {
		t.Fatalf("expected 2 search results for 'test', got %d", len(searchResults))
	}
}

func TestForwardRuleService_BatchUpdateValidations(t *testing.T) {
	db := setupBatchTestDB(t)
	ctx := context.Background()
	svc := DefaultForwardRuleService

	user := &model.User{Username: "validator_user"}
	db.Create(user)

	// 1. 超限测试: items > 128
	tooManyItems := make([]BatchUpdateItem, 129)
	if err := svc.BatchUpdateRules(ctx, user, int64(user.ID), tooManyItems); err == nil || err.Error() != "批量修改最多128项" {
		t.Fatalf("expected '批量修改最多128项' error, got %v", err)
	}

	// 2. 不支持的列测试
	badColItems := []BatchUpdateItem{
		{
			IDs:    []uint{1},
			Column: "unknown_column",
			Value:  "foo",
		},
	}
	if err := svc.BatchUpdateRules(ctx, user, int64(user.ID), badColItems); err == nil || err.Error() != "批量修改未提交: unsupported batch column" {
		t.Fatalf("expected unsupported batch column error, got %v", err)
	}
}

func TestForwardRuleService_BatchRoutePolicyIsAtomic(t *testing.T) {
	db := setupBatchTestDB(t)
	ctx := context.Background()
	user := model.User{Username: "route-policy", GroupID: 2}
	in := model.DeviceGroup{Name: "entry", Type: model.DGTypeInbound}
	out := model.DeviceGroup{Name: "exit", Type: model.DGTypeOutboundBySite}
	for _, row := range []any{&user, &in, &out} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	rule := model.ForwardRule{UID: int64(user.ID), DeviceGroupIn: int64(in.ID), DeviceGroupOut: int64(out.ID), ListenPort: 19021}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	ids := []uint{rule.ID}
	items := []BatchUpdateItem{{IDs: ids, Column: "paused", Value: true}, {IDs: ids, Column: "device_group_out", Value: 0}}
	if err := DefaultForwardRuleService.BatchUpdateRules(ctx, &user, rule.UID, items); err == nil {
		t.Fatal("direct forwarding was accepted on an entry that requires an exit")
	}
	var saved model.ForwardRule
	if err := db.First(&saved, rule.ID).Error; err != nil || saved.Paused || saved.DeviceGroupOut != rule.DeviceGroupOut {
		t.Fatalf("failed batch modified the rule: paused=%v exit=%d err=%v", saved.Paused, saved.DeviceGroupOut, err)
	}
}
