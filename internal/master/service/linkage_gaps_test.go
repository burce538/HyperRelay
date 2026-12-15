package service

import (
	"context"
	"testing"
	"time"

	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/tunnel"
)

func TestLinkage_BatchCreateExceedsMaxRules(t *testing.T) {
	db := setupP0P1TestDB(t)
	ctx := context.Background()

	user := model.User{ID: 101, Username: "batch-limit-u", GroupID: 1, MaxRules: 2}
	db.Create(&user)
	dgIn := model.DeviceGroup{ID: 10, Name: "in", Type: model.DGTypeInbound, Token: "tok-in-10", PortRange: "20000-20050", Config: `{"direct_policy":1}`}
	db.Create(&dgIn)

	// Create 1 existing rule (1/2)
	_, err := DefaultForwardRuleService.CreateRule(ctx, &user, int64(user.ID), 0, ForwardRuleSaveRequest{
		Name:          "r1",
		DeviceGroupIn: int64(dgIn.ID),
		ListenPort:    20001,
		Config:        `{"dest":["1.1.1.1:80"],"protocol":"tcp"}`,
	})
	if err != nil {
		t.Fatalf("first rule failed: %v", err)
	}

	// BatchCreate 2 more rules when at 1/2 -> creates 1 and rejects 1, never exceeding max_rules(2)!
	created, rejected, err := DefaultForwardRuleService.BatchCreateRules(ctx, &user, int64(user.ID), 0, BatchCreateRequest{
		DeviceGroupIn: int64(dgIn.ID),
		Content:       "r2,1.1.1.1:81\nr3,1.1.1.1:82",
	})
	if err != nil {
		t.Fatalf("unexpected error during partial quota batch create: %v", err)
	}
	if created != 1 || rejected != 1 {
		t.Fatalf("expected created=1 rejected=1 at max_rules=2 boundary, got created=%d rejected=%d", created, rejected)
	}

	var count int64
	db.Model(&model.ForwardRule{}).Where("uid = ?", user.ID).Count(&count)
	if count != 2 {
		t.Fatalf("expected strictly 2 rules at max_rules=2, got %d", count)
	}

	// BatchCreate again when already at 2/2 -> rejected upfront with quota error!
	created2, _, err := DefaultForwardRuleService.BatchCreateRules(ctx, &user, int64(user.ID), 0, BatchCreateRequest{
		DeviceGroupIn: int64(dgIn.ID),
		Content:       "r4,1.1.1.1:83",
	})
	if err == nil || created2 != 0 {
		t.Fatalf("expected full-quota BatchCreateRules to fail upfront, got created=%d err=%v", created2, err)
	}
}

func TestLinkage_PlanEditIsolationUntilPush(t *testing.T) {
	db := setupP0P1TestDB(t)
	ctx := context.Background()

	plan := model.Plan{
		ID: 50, Name: "P50", Type: "PlanType_Month", Price: "10.00", Multiple: 1,
		GroupID: 1, Traffic: 10 * 1024 * 1024 * 1024, MaxRules: 5,
		SpeedLimit: 1000000, IPLimit: 2, ConnectionLimit: 10,
	}
	db.Create(&plan)
	holder := model.User{
		ID: 51, Username: "holder", PlanID: int64(plan.ID), GroupID: 1,
		TrafficEnable: plan.Traffic, TrafficUsed: 500, MaxRules: 5,
		SpeedLimit: 1000000, IPLimit: 2, ConnectionLimit: 10,
	}
	db.Create(&holder)

	// Editing the plan MUST NOT mutate existing holder before PushPlanToHolders.
	newTraffic := int64(50 * 1024 * 1024 * 1024)
	newGroup := int64(2)
	newMaxRules := 20
	newSpeed := int64(5000000)
	newIP := 8
	newConn := 100
	if _, err := DefaultPlanService.UpdatePlan(ctx, int(plan.ID), PlanSaveRequest{
		Name: "P50", Type: "PlanType_Month", Price: "10.00",
		Traffic: &newTraffic, GroupID: &newGroup, MaxRules: &newMaxRules,
		SpeedLimit: &newSpeed, IPLimit: &newIP, ConnectionLimit: &newConn,
	}); err != nil {
		t.Fatalf("UpdatePlan failed: %v", err)
	}

	var check model.User
	db.First(&check, holder.ID)
	if check.TrafficEnable != plan.Traffic || check.GroupID != 1 || check.MaxRules != 5 ||
		check.SpeedLimit != 1000000 || check.IPLimit != 2 || check.ConnectionLimit != 10 {
		t.Fatalf("UpdatePlan mutated existing holder before push: %+v", check)
	}

	// Selective push: only limits & max_rules -> traffic & group stay unchanged, limits & max_rules update.
	if err := DefaultPlanService.PushPlanToHolders(ctx, int(plan.ID), false, false, true, true); err != nil {
		t.Fatalf("PushPlanToHolders failed: %v", err)
	}
	db.First(&check, holder.ID)
	if check.TrafficEnable != plan.Traffic || check.GroupID != 1 || check.TrafficUsed != 500 {
		t.Fatalf("selective push touched unselected fields: %+v", check)
	}
	if check.MaxRules != 20 || check.SpeedLimit != 5000000 || check.IPLimit != 8 || check.ConnectionLimit != 100 {
		t.Fatalf("selective push failed to update selected fields: %+v", check)
	}

	// Push traffic -> updates TrafficEnable WITHOUT zeroing TrafficUsed!
	if err := DefaultPlanService.PushPlanToHolders(ctx, int(plan.ID), true, false, false, false); err != nil {
		t.Fatalf("PushPlanToHolders(traffic) failed: %v", err)
	}
	db.First(&check, holder.ID)
	if check.TrafficEnable != newTraffic || check.TrafficUsed != 500 {
		t.Fatalf("traffic push wrong: enable=%d used=%d", check.TrafficEnable, check.TrafficUsed)
	}
}

func TestLinkage_TrafficExhaustionAndBanRevokeIngressAndEgressGrant(t *testing.T) {
	now := time.Unix(1750000000, 0)
	inPub := tunnel.NewIdentity().PublicKey()
	outPub := tunnel.NewIdentity().PublicKey()
	nodes := map[string]routeNode{
		"in":  {Online: true, LastSeen: now, SecurityVersion: 1, TunnelPublicKey: inPub},
		"out": {Online: true, LastSeen: now, SecurityVersion: 1, TunnelPublicKey: outPub, BootID: "out-1"},
	}
	groups := []model.DeviceGroup{
		{ID: 10, Type: model.DGTypeInbound, Token: "in"},
		{ID: 20, Type: model.DGTypeOutboundBySite, Token: "out", ConnectHost: "198.51.100.20:28888"},
	}
	rules := []model.ForwardRule{
		{ID: 1, UID: 1, DeviceGroupIn: 10, DeviceGroupOut: 20, ListenPort: 25001, Config: `{"targets":["1.1.1.1:443"]}`},
	}

	// 1. Healthy user (non-expired, quota remaining) -> active ingress & authorized egress grant.
	healthyUser := []model.User{{ID: 1, GroupID: 1, TrafficEnable: 1000, TrafficUsed: 500, Expire: now.Add(24 * time.Hour).Unix()}}
	inHealthy := indexPlanSnapshot(rules, groups, healthyUser, nil)
	p, err := compileRulePlan(inHealthy, 10, nodes, now, now)
	if err != nil || len(p.rules) != 1 || p.rules[0].Paused {
		t.Fatalf("expected healthy rule active, err=%v rules=%+v", err, p.rules)
	}
	if grants := compileTunnelPolicy(inHealthy, inHealthy.groups[20], nodes, now, now).Grants; len(grants) != 1 {
		t.Fatalf("expected 1 egress grant for healthy user, got %d", len(grants))
	}

	// 2. Traffic exhausted (TrafficUsed >= TrafficEnable, even though NOT expired!) -> ingress paused AND egress grant revoked!
	exhaustedUser := []model.User{{ID: 1, GroupID: 1, TrafficEnable: 1000, TrafficUsed: 1000, Expire: now.Add(24 * time.Hour).Unix()}}
	inExh := indexPlanSnapshot(rules, groups, exhaustedUser, nil)
	pExh, err := compileRulePlan(inExh, 10, nodes, now, now)
	if err != nil || len(pExh.rules) != 1 || !pExh.rules[0].Paused {
		t.Fatalf("expected traffic-exhausted rule paused, err=%v rules=%+v", err, pExh.rules)
	}
	if grants := compileTunnelPolicy(inExh, inExh.groups[20], nodes, now, now).Grants; len(grants) != 0 {
		t.Fatalf("expected 0 egress grants on traffic exhaustion, got %d", len(grants))
	}

	// 3. Banned user (even with plenty of quota & expiry) -> ingress paused AND egress grant revoked!
	bannedUser := []model.User{{ID: 1, GroupID: 1, Banned: true, TrafficEnable: 10000, TrafficUsed: 0, Expire: now.Add(24 * time.Hour).Unix()}}
	inBan := indexPlanSnapshot(rules, groups, bannedUser, nil)
	pBan, err := compileRulePlan(inBan, 10, nodes, now, now)
	if err != nil || len(pBan.rules) != 1 || !pBan.rules[0].Paused {
		t.Fatalf("expected banned user rule paused, err=%v rules=%+v", err, pBan.rules)
	}
	if grants := compileTunnelPolicy(inBan, inBan.groups[20], nodes, now, now).Grants; len(grants) != 0 {
		t.Fatalf("expected 0 egress grants for banned user, got %d", len(grants))
	}
}

func TestLinkage_ConnectHostUpdateRecompilesTunnelAddr(t *testing.T) {
	now := time.Unix(1750000000, 0)
	inPub := tunnel.NewIdentity().PublicKey()
	outPub := tunnel.NewIdentity().PublicKey()
	nodes := map[string]routeNode{
		"in":  {Online: true, LastSeen: now, SecurityVersion: 1, TunnelPublicKey: inPub},
		"out": {Online: true, LastSeen: now, SecurityVersion: 1, TunnelPublicKey: outPub, BootID: "out-1"},
	}
	rules := []model.ForwardRule{
		{ID: 1, UID: 1, DeviceGroupIn: 10, DeviceGroupOut: 20, ListenPort: 25001, Config: `{"targets":["1.1.1.1:443"]}`},
	}
	users := []model.User{{ID: 1, GroupID: 1}}

	gBefore := []model.DeviceGroup{
		{ID: 10, Type: model.DGTypeInbound, Token: "in"},
		{ID: 20, Type: model.DGTypeOutboundBySite, Token: "out", ConnectHost: "198.51.100.20:28888"},
	}
	p1, err := compileRulePlan(indexPlanSnapshot(rules, gBefore, users, nil), 10, nodes, now, now)
	if err != nil || p1.rules[0].TunnelAddr != "198.51.100.20:28888" {
		t.Fatalf("unexpected initial TunnelAddr: %+v err=%v", p1.rules, err)
	}

	gAfter := []model.DeviceGroup{
		{ID: 10, Type: model.DGTypeInbound, Token: "in"},
		{ID: 20, Type: model.DGTypeOutboundBySite, Token: "out", ConnectHost: "203.0.113.99:29999"},
	}
	p2, err := compileRulePlan(indexPlanSnapshot(rules, gAfter, users, nil), 10, nodes, now, now)
	if err != nil || p2.rules[0].TunnelAddr != "203.0.113.99:29999" {
		t.Fatalf("expected TunnelAddr to update on connect_host change, got: %+v err=%v", p2.rules, err)
	}
}

func TestLinkage_UserGroupDeleteMigratesAndRevokesRestrictedRules(t *testing.T) {
	db := setupP0P1TestDB(t)
	ctx := context.Background()
	now := time.Unix(1750000000, 0)

	db.Create(&model.UserGroup{ID: 1, Name: "Default"})
	db.Create(&model.UserGroup{ID: 2, Name: "VIP"})
	db.Create(&model.User{ID: 77, Username: "vip-u", GroupID: 2})
	db.Create(&model.DeviceGroup{ID: 10, Name: "in", Type: model.DGTypeInbound, Token: "in"})
	db.Create(&model.DeviceGroup{ID: 20, Name: "vip-out", Type: model.DGTypeOutboundBySite, Token: "out", EnableForGID: "2", ConnectHost: "198.51.100.20:28888"})
	db.Create(&model.ForwardRule{ID: 1, UID: 77, DeviceGroupIn: 10, DeviceGroupOut: 20, ListenPort: 25001, Config: `{"targets":["1.1.1.1:443"]}`})

	nodes := map[string]routeNode{
		"in":  {Online: true, LastSeen: now, SecurityVersion: 1, TunnelPublicKey: tunnel.NewIdentity().PublicKey()},
		"out": {Online: true, LastSeen: now, SecurityVersion: 1, TunnelPublicKey: tunnel.NewIdentity().PublicKey(), BootID: "out-1"},
	}

	// Before deleting VIP group #2 -> rule is active & egress grant issued.
	snap1, err := loadPlanSnapshot(db)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := compileRulePlan(snap1, 10, nodes, now, now)
	if err != nil || p1.rules[0].Paused {
		t.Fatalf("expected VIP rule active before group delete, got %+v err=%v", p1.rules, err)
	}
	if grants := compileTunnelPolicy(snap1, snap1.groups[20], nodes, now, now).Grants; len(grants) != 1 {
		t.Fatalf("expected 1 VIP egress grant before group delete, got %d", len(grants))
	}

	// Delete VIP group #2 -> migrates user #77 to group #1 -> rule immediately paused & egress grant revoked!
	if err := DefaultUserGroupService.DeleteGroups(ctx, []uint{2}); err != nil {
		t.Fatalf("DeleteGroups failed: %v", err)
	}
	var migrated model.User
	db.First(&migrated, 77)
	if migrated.GroupID != 1 {
		t.Fatalf("expected user migrated to group 1, got %d", migrated.GroupID)
	}
	snap2, err := loadPlanSnapshot(db)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := compileRulePlan(snap2, 10, nodes, now, now)
	if err != nil || !p2.rules[0].Paused {
		t.Fatalf("expected restricted rule paused after group delete, got %+v err=%v", p2.rules, err)
	}
	if grants := compileTunnelPolicy(snap2, snap2.groups[20], nodes, now, now).Grants; len(grants) != 0 {
		t.Fatalf("expected 0 egress grants after group delete, got %d", len(grants))
	}
}
