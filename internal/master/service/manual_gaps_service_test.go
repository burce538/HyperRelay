package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hyperrelay/internal/master/config"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
)

func TestManualGaps_UserPasswordsSessionsAndProtection(t *testing.T) {
	setupTelemetryTestDB(t)
	ctx := context.Background()

	// Seed site_info for Register
	if err := DefaultConfigService.PutKV(ctx, "site_info", []byte(`{"allow_register":true,"register_policy":0,"register_captcha_policy":0}`)); err != nil {
		t.Fatal(err)
	}
	if err := model.DB.Exec("INSERT OR IGNORE INTO user_groups (id, name, show_order) VALUES (1, '默认用户组', 0)").Error; err != nil {
		t.Fatal(err)
	}

	// 1. AdminCreateUser default password is "123456"
	admin := &model.User{ID: 1, Username: "rootadmin", Password: "x", Admin: true, GroupID: 1}
	if err := model.DB.Create(admin).Error; err != nil {
		t.Fatal(err)
	}
	created, err := DefaultUserService.AdminCreateUser(ctx, "defpass_user")
	if err != nil {
		t.Fatalf("AdminCreateUser failed: %v", err)
	}
	if _, _, err := DefaultUserService.Login(ctx, "defpass_user", "123456"); err != nil {
		t.Fatalf("expected default password '123456' to login: %v", err)
	}

	// 2. Register enforces bcrypt 72-byte max password limit
	_, _, err73 := DefaultUserService.Register(ctx, &RegisterRequest{Username: "u73", Password: strings.Repeat("a", 73)})
	if !errors.Is(err73, ErrPasswordHashFailed) {
		t.Fatalf("expected 73-byte password rejection ErrPasswordHashFailed, got %v", err73)
	}
	u72, tok1, err72 := DefaultUserService.Register(ctx, &RegisterRequest{Username: "u72", Password: strings.Repeat("b", 72)})
	if err72 != nil || len(u72.InviteCode) != 10 {
		t.Fatalf("expected 72-byte registration success with 10-char invite code, got err=%v invite=%q", err72, u72.InviteCode)
	}

	// 3. Session TTL: ordinary user ~7 days vs admin ~12 hours
	_, tokAdmin, err := createUserSessionAndLookup(t, admin)
	if err != nil {
		t.Fatal(err)
	}
	var sUser, sAdmin model.UserSession
	_ = model.DB.Where("token = ?", tok1).First(&sUser).Error
	_ = model.DB.Where("token = ?", tokAdmin).First(&sAdmin).Error
	userTTL := time.Unix(sUser.TokenExpire, 0).Sub(time.Now())
	adminTTL := time.Unix(sAdmin.TokenExpire, 0).Sub(time.Now())
	if userTTL < 6*24*time.Hour || userTTL > 8*24*time.Hour {
		t.Fatalf("expected ~7d user TTL, got %v", userTTL)
	}
	if adminTTL < 11*time.Hour || adminTTL > 13*time.Hour {
		t.Fatalf("expected ~12h admin TTL, got %v", adminTTL)
	}

	// 4. ChangePassword: keeps currentToken alive while revoking 2nd session, empty new_password generates 12-char password
	_, tok2, err := DefaultUserService.Login(ctx, "u72", strings.Repeat("b", 72))
	if err != nil {
		t.Fatal(err)
	}
	rand12, err := DefaultUserService.ChangePassword(ctx, u72.ID, strings.Repeat("b", 72), "", tok1)
	if err != nil || len(rand12) != 12 {
		t.Fatalf("expected 12-char generated password, got %q err=%v", rand12, err)
	}
	var cntCurrent, cntOther int64
	_ = model.DB.Model(&model.UserSession{}).Where("token = ?", tok1).Count(&cntCurrent).Error
	_ = model.DB.Model(&model.UserSession{}).Where("token = ?", tok2).Count(&cntOther).Error
	if cntCurrent != 1 || cntOther != 0 {
		t.Fatalf("expected current session retained (%d) and other revoked (%d)", cntCurrent, cntOther)
	}

	// 5. AdminResetPassword with empty password generates 20-char password & revokes ALL sessions
	rand20, err := DefaultUserService.AdminResetPassword(ctx, admin, u72.ID, "")
	if err != nil || len(rand20) != 20 {
		t.Fatalf("expected 20-char admin reset password, got %q err=%v", rand20, err)
	}
	_ = model.DB.Model(&model.UserSession{}).Where("uid = ?", u72.ID).Count(&cntCurrent).Error
	if cntCurrent != 0 {
		t.Fatalf("expected all sessions revoked on admin password reset, got %d", cntCurrent)
	}

	// 6. AdminDeleteUsers protects ID <= 1
	if err := DefaultUserService.AdminDeleteUsers(ctx, []uint{1, created.ID}); err != nil {
		t.Fatal(err)
	}
	var adminRemain, createdRemain int64
	_ = model.DB.Model(&model.User{}).Where("id = ?", 1).Count(&adminRemain).Error
	_ = model.DB.Model(&model.User{}).Where("id = ?", created.ID).Count(&createdRemain).Error
	if adminRemain != 1 || createdRemain != 0 {
		t.Fatalf("expected ID<=1 protected (%d) and non-protected deleted (%d)", adminRemain, createdRemain)
	}
}

func createUserSessionAndLookup(t *testing.T, u *model.User) (*model.User, string, error) {
	t.Helper()
	tok, err := createUserSession(model.DB, u)
	return u, tok, err
}

func TestManualGaps_UserGroupZeroProtectionAndMigration(t *testing.T) {
	setupTelemetryTestDB(t)
	ctx := context.Background()

	_ = model.DB.Exec("INSERT OR IGNORE INTO user_groups (id, name, show_order) VALUES (1, '默认用户组', 0)").Error
	zeroID := int64(0)
	if g0, err := DefaultUserGroupService.CreateGroup(ctx, &zeroID, "未分组"); err != nil || g0.ID != 0 {
		t.Fatalf("expected explicit group 0 creation, got g=%+v err=%v", g0, err)
	}
	vipID := int64(2)
	vip, err := DefaultUserGroupService.CreateGroup(ctx, &vipID, "VIP组")
	if err != nil || vip.ID != 2 {
		t.Fatalf("CreateGroup #2 failed: %v", err)
	}

	u := &model.User{Username: "vipmember", Password: "x", GroupID: 2, TrafficEnable: 10 << 30, MaxRules: 10}
	_ = model.DB.Create(u).Error
	inDG := &model.DeviceGroup{Name: "VIP入口", Type: model.DGTypeInbound, Token: "tok-vip-in", PortRange: "10000-10100", EnableForGID: "[2]", Ratio: "1.0"}
	_ = model.CreateDeviceGroupWithPlan(model.DB, inDG)

	// Delete 0, 1 (must be protected) and 2 (must migrate user back to 1)
	if err := DefaultUserGroupService.DeleteGroups(ctx, []uint{0, 1, 2}); err != nil {
		t.Fatalf("DeleteGroups failed: %v", err)
	}
	var cnt0, cnt1, cnt2 int64
	_ = model.DB.Model(&model.UserGroup{}).Where("id = 0").Count(&cnt0).Error
	_ = model.DB.Model(&model.UserGroup{}).Where("id = 1").Count(&cnt1).Error
	_ = model.DB.Model(&model.UserGroup{}).Where("id = 2").Count(&cnt2).Error
	if cnt0 != 1 || cnt1 != 1 || cnt2 != 0 {
		t.Fatalf("expected #0 and #1 protected and #2 deleted, counts=(%d,%d,%d)", cnt0, cnt1, cnt2)
	}
	var refreshed model.User
	_ = model.DB.First(&refreshed, u.ID).Error
	if refreshed.GroupID != 1 {
		t.Fatalf("expected member migrated to GroupID=1, got %d", refreshed.GroupID)
	}
}

func TestManualGaps_ForwardRulesListStatusDiagnoseAndDeviceLimits(t *testing.T) {
	setupTelemetryTestDB(t)
	ctx := context.Background()

	if err := DefaultConfigService.PutKV(ctx, "site_info", []byte(`{"allow_single_tunnel":true,"allow_looking_glass":true,"diagnose_hide_ip":1}`)); err != nil {
		t.Fatal(err)
	}
	owner := &model.User{ID: 50, Username: "ruleowner", Password: "x", MaxRules: 10, TrafficEnable: 1000, TrafficUsed: 500, SpeedLimit: 100}
	admin := &model.User{ID: 1, Username: "adminuser", Password: "x", Admin: true, MaxRules: 100, TrafficEnable: 10000}
	_ = model.DB.Create(owner).Error
	_ = model.DB.Create(admin).Error

	inDG := &model.DeviceGroup{
		Name:      "入口组",
		Type:      model.DGTypeInbound,
		Token:     "tok-in-gaps",
		PortRange: "20000-20099",
		DownSec:   10,
		Ratio:     "1.0",
		Config:    `{"direct_policy":1,"udp_smart_bind":true,"server_ips":["1.1.1.1"],"features":["legacy"]}`,
	}
	outDG := &model.DeviceGroup{
		Name:   "出口组",
		Type:   model.DGTypeOutboundBySite,
		Token:  "tok-out-gaps",
		Ratio:  "1.0",
		Config: `{"protocol":"quic"}`,
	}
	_ = model.CreateDeviceGroupWithPlan(model.DB, inDG)
	_ = model.CreateDeviceGroupWithPlan(model.DB, outDG)

	// 1. ServerIPs/Features roundtrip harmlessly; controlTimeout(<20) clamps to 30s
	if got := controlTimeout(inDG.DownSec); got != 30*time.Second {
		t.Fatalf("expected controlTimeout(10)=30s, got %v", got)
	}
	parsedIn := inDG.GetParsedConfig()
	if len(parsedIn.ServerIPs) != 1 || len(parsedIn.Features) != 1 || !parsedIn.UDPSmartBind {
		t.Fatalf("unexpected parsed device config: %+v", parsedIn)
	}

	// 2. CreateRule empty name -> fallback "规则-<port>", SSRF host denied, >160 chars denied
	outPtr := int64(outDG.ID)
	rule, err := DefaultForwardRuleService.CreateRule(ctx, owner, int64(owner.ID), 0, ForwardRuleSaveRequest{
		Name:           "   ",
		ListenPort:     20010,
		DeviceGroupIn:  int64(inDG.ID),
		DeviceGroupOut: &outPtr,
		Protocol:       "udp",
		TargetHost:     "203.0.113.50",
		TargetPort:     443,
		Config:         `{"tunnel_type":"ws","speed_limit":250,"dest_policy":"least_load"}`,
	})
	if err != nil {
		t.Fatalf("CreateRule valid failed: %v", err)
	}
	if rule.Name != "规则-20010" {
		t.Fatalf("expected empty name fallback '规则-20010', got %q", rule.Name)
	}
	for _, ssrfHost := range []string{"127.0.0.1", "localhost", "::1", "169.254.169.254"} {
		if _, err := DefaultForwardRuleService.CreateRule(ctx, owner, int64(owner.ID), 0, ForwardRuleSaveRequest{
			Name:          "ssrf-test",
			ListenPort:    20011,
			DeviceGroupIn: int64(inDG.ID),
			Protocol:      "tcp",
			TargetHost:    ssrfHost,
			TargetPort:    80,
		}); err == nil {
			t.Fatalf("expected SSRF target host %s rejected", ssrfHost)
		}
	}

	// 3. compileRulePlan: tunnel_type ("ws") overrides DeviceGroup protocol ("quic"),
	// UDPSourceBind enabled when node supports UDPSourceBind + udp, and SpeedLimit = min(user 100, rule 250) = 100
	origNodes := GlobalNodeManager.nodes
	GlobalNodeManager.nodes = make(map[string]*ConnectedNode)
	t.Cleanup(func() {
		GlobalNodeManager.mu.Lock()
		GlobalNodeManager.nodes = origNodes
		GlobalNodeManager.mu.Unlock()
	})
	inNode := &ConnectedNode{
		ID: inDG.ID, Token: inDG.Token, Name: inDG.Name, Online: true, LastSeen: time.Now(), RemoteIP: "203.0.113.10",
		BootID: "b-in", Conn: nil, SendChan: make(chan []byte, 8),
		UDPSourceBind:   true,
		SecurityVersion: 1,
		TunnelPublicKey: tunnel.NewIdentity().PublicKey(),
		Metrics:         protocol.SystemMetrics{CPUPercent: 12.5, MemPercent: 34.0},
		Version:         "nc20260412-open",
		done:            make(chan struct{}),
	}
	outNode := &ConnectedNode{
		ID: outDG.ID, Token: outDG.Token, Name: outDG.Name, Online: true, LastSeen: time.Now(), RemoteIP: "198.51.100.20:28888",
		BootID: "b-out", Conn: nil, SendChan: make(chan []byte, 8),
		SecurityVersion: 1,
		TunnelPublicKey: tunnel.NewIdentity().PublicKey(),
		Version:         "nc20260412-open",
		done:            make(chan struct{}),
	}
	GlobalNodeManager.nodes[inDG.Token] = inNode
	GlobalNodeManager.nodes[outDG.Token] = outNode

	snap, err := loadPlanSnapshot(model.DB)
	if err != nil {
		t.Fatal(err)
	}
	planNow := time.Now()
	nodesMap := map[string]routeNode{
		inDG.Token:  {Online: true, RemoteIP: "203.0.113.10", LastSeen: planNow, UDPSourceBind: true, SecurityVersion: 1, TunnelPublicKey: inNode.TunnelPublicKey, BootID: "b-in"},
		outDG.Token: {Online: true, RemoteIP: "198.51.100.20:28888", LastSeen: planNow, SecurityVersion: 1, TunnelPublicKey: outNode.TunnelPublicKey, BootID: "b-out"},
	}
	plan, err := compileRulePlan(snap, inDG.ID, nodesMap, planNow.Add(-time.Minute), planNow)
	if err != nil {
		t.Fatalf("compileRulePlan failed: %v", err)
	}
	if len(plan.rules) != 1 {
		t.Fatalf("expected 1 compiled rule, got %d", len(plan.rules))
	}
	item := plan.rules[0]
	if item.TunnelType != "ws" || !item.UDPSourceBind || item.DestPolicy != "least_load" || item.UserLimits.SpeedLimit != 100 || item.SpeedLimit != 250 || item.TunnelAddr != "198.51.100.20:28888" {
		t.Fatalf("unexpected compiled RuleItem: %+v", item)
	}

	// 4. DiagnoseRule respects site_info.diagnose_hide_ip == 1 (hides IP for owner, shows IP for admin)
	diagUser, err := DefaultForwardRuleService.DiagnoseRule(ctx, owner, uint64(rule.ID))
	if err != nil {
		t.Fatalf("DiagnoseRule user failed: %v", err)
	}
	userInRes := diagUser["inbound"].(map[string]interface{})["result"].([]map[string]interface{})[0]["name"].(string)
	if strings.Contains(userInRes, "203.0.113.10") || !strings.Contains(userInRes, "已隐藏") {
		t.Fatalf("expected inbound IP masked for user, got %q", userInRes)
	}
	diagAdmin, err := DefaultForwardRuleService.DiagnoseRule(ctx, admin, uint64(rule.ID))
	if err != nil {
		t.Fatalf("DiagnoseRule admin failed: %v", err)
	}
	adminInRes := diagAdmin["inbound"].(map[string]interface{})["result"].([]map[string]interface{})[0]["name"].(string)
	if !strings.Contains(adminInRes, "203.0.113.10") {
		t.Fatalf("expected inbound IP visible for admin, got %q", adminInRes)
	}
	// diagnose_hide_ip == 2 masks even admin views, and theme_policy + bg URLs round-trip via GetSiteInfo
	if err := DefaultConfigService.PutKV(ctx, "site_info", []byte(`{"allow_single_tunnel":true,"diagnose_hide_ip":2,"theme_policy":3,"transparent_theme_bg_desktop":"https://cdn.example/bg-d.jpg","transparent_theme_bg_mobile":"https://cdn.example/bg-m.jpg"}`)); err != nil {
		t.Fatal(err)
	}
	diagAdminHidden, err := DefaultForwardRuleService.DiagnoseRule(ctx, admin, uint64(rule.ID))
	if err != nil {
		t.Fatalf("DiagnoseRule admin (hide=2) failed: %v", err)
	}
	adminHiddenRes := diagAdminHidden["inbound"].(map[string]interface{})["result"].([]map[string]interface{})[0]["name"].(string)
	if strings.Contains(adminHiddenRes, "203.0.113.10") || !strings.Contains(adminHiddenRes, "已隐藏") {
		t.Fatalf("expected inbound IP masked even for admin when diagnose_hide_ip=2, got %q", adminHiddenRes)
	}
	siteInfo, err := DefaultConfigService.GetSiteInfo(ctx)
	if err != nil || siteInfo.ThemePolicy != 3 || siteInfo.TransparentThemeBgDesktop != "https://cdn.example/bg-d.jpg" || siteInfo.TransparentThemeBgMobile != "https://cdn.example/bg-m.jpg" {
		t.Fatalf("unexpected GetSiteInfo theme/bg fields: %+v err=%v", siteInfo, err)
	}

	// 5. ListRules: QuotaBlocked, status filters (ForwardRuleStatus_Failed via NodeManager ACK), & Failed status matching
	inNode.PlanPhase = "failed"
	inNode.DesiredRuleVersion = 1
	inNode.ReportedRuleVersion = 1
	inNode.RuleResults = []protocol.RuleApplyResult{{RuleID: rule.ID, State: "failed", Error: "port busy"}}
	model.DB.Model(&model.User{}).Where("id = ?", owner.ID).Update("traffic_used", 1000)
	dtos, total, err := DefaultForwardRuleService.ListRules(ctx, owner, int64(owner.ID), "", "", map[string][]string{"status": {"ForwardRuleStatus_Failed"}}, "", "", 1, 20)
	if err != nil || total != 1 || !dtos[0].QuotaBlocked || dtos[0].Status != "ForwardRuleStatus_Failed" {
		t.Fatalf("unexpected ListRules DTO/filter result: total=%d dtos=%+v err=%v", total, dtos, err)
	}

	// 6. TrafficAggregator.enforceQuotas pushes updated plan to online node for due user
	// Reset SendChan and verify enforceQuotas sends MsgTypeRuleSync
	for len(inNode.SendChan) > 0 {
		<-inNode.SendChan
	}
	agg := &TrafficAggregator{}
	agg.enforceQuotas()
	select {
	case msg := <-inNode.SendChan:
		if !strings.Contains(string(msg), string(protocol.MsgTypeRuleSync)) {
			t.Fatalf("expected rule sync push from enforceQuotas, got %s", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("expected enforceQuotas to push RuleSync to online inbound node")
	}

	// 7. Single-tunnel 50-group quota cap
	for i := 0; i < 50; i++ {
		if _, err := DefaultDeviceGroupService.CreateDeviceGroup(ctx, owner, &model.DeviceGroup{Name: fmt.Sprintf("ut-%d", i)}, 0, true); err != nil {
			t.Fatalf("tunnel %d creation failed: %v", i, err)
		}
	}
	if _, err := DefaultDeviceGroupService.CreateDeviceGroup(ctx, owner, &model.DeviceGroup{Name: "ut-51"}, 0, true); !errors.Is(err, ErrSingleTunnelQuota) {
		t.Fatalf("expected 51st tunnel rejected with ErrSingleTunnelQuota, got %v", err)
	}

	// 8. ChainOutbound 16-hop upper cap (17 hops rejected) & 2-hop chain ignoring fallback_group
	hops := make([]model.ChainHopConfig, 17)
	for i := range hops {
		g := &model.DeviceGroup{Name: fmt.Sprintf("hop-%d", i), Type: model.DGTypeOutboundBySite, Token: fmt.Sprintf("hop-tok-%d", i)}
		_ = model.DB.Create(g).Error
		hops[i] = model.ChainHopConfig{GID: int(g.ID)}
	}
	chainCfg, _ := json.Marshal(map[string]any{"chain": hops})
	if _, err := DefaultDeviceGroupService.CreateDeviceGroup(ctx, admin, &model.DeviceGroup{
		Name:   "chain-too-long",
		Type:   model.DGTypeChainOutbound,
		Config: string(chainCfg),
	}, 0, false); err == nil {
		t.Fatal("expected 17-hop chain rejected (> MaxChainHops 16)")
	}
	twoHopCfg, _ := json.Marshal(map[string]any{"chain": hops[:2]})
	chainDG, err := DefaultDeviceGroupService.CreateDeviceGroup(ctx, admin, &model.DeviceGroup{
		Name:          "chain-with-fallback",
		Type:          model.DGTypeChainOutbound,
		FallbackGroup: int64(outDG.ID),
		Config:        string(twoHopCfg),
	}, 0, false)
	if err != nil {
		t.Fatalf("2-hop chain create failed: %v", err)
	}
	chainOutID := int64(chainDG.ID)
	chainRule, err := DefaultForwardRuleService.CreateRule(ctx, owner, int64(owner.ID), 0, ForwardRuleSaveRequest{
		Name:           "chain-no-fallback",
		ListenPort:     20015,
		DeviceGroupIn:  int64(inDG.ID),
		DeviceGroupOut: &chainOutID,
		Protocol:       "tcp",
		TargetHost:     "203.0.113.50",
		TargetPort:     80,
	})
	if err != nil {
		t.Fatalf("CreateRule for chain failed: %v", err)
	}
	snap2, err := loadPlanSnapshot(model.DB)
	if err != nil {
		t.Fatal(err)
	}
	// Mark first hop offline and fallback online -> compileRulePlan must keep first hop and NOT fail over to outDG
	nodesChain := map[string]routeNode{
		inDG.Token:         {Online: true, RemoteIP: "203.0.113.10", LastSeen: planNow, SecurityVersion: 1, TunnelPublicKey: inNode.TunnelPublicKey, BootID: "b-in"},
		outDG.Token:        {Online: true, RemoteIP: "198.51.100.20:28888", LastSeen: planNow, SecurityVersion: 1, TunnelPublicKey: outNode.TunnelPublicKey, BootID: "b-out"},
		"hop-tok-0":        {Online: false, RemoteIP: "198.51.100.30:28888", LastSeen: planNow.Add(-2 * time.Minute)},
		"hop-tok-1":        {Online: true, RemoteIP: "198.51.100.31:28888", LastSeen: planNow},
	}
	planChain, err := compileRulePlan(snap2, inDG.ID, nodesChain, planNow.Add(-2*time.Minute), planNow)
	if err != nil {
		t.Fatalf("compileRulePlan chain failed: %v", err)
	}
	for _, pr := range planChain.rules {
		if pr.ID == chainRule.ID && pr.TunnelAddr == "198.51.100.20:28888" {
			t.Fatalf("chain rule must NOT trigger fallback_group outDG, got TunnelAddr=%s", pr.TunnelAddr)
		}
	}
}

func TestManualGaps_CommerceTrafficPackAffiliateTelegramAndOffline(t *testing.T) {
	setupTelemetryTestDB(t)
	ctx := context.Background()

	// 1. PlanType_TrafficPack & PlanType_TrafficPack_CanStacked (shop stack vs manual renew reset)
	pack := &model.Plan{Name: "不限时包", Type: "PlanType_TrafficPack", Price: "10.00", Traffic: 1000, MaxRules: 10, GroupID: 1}
	stacked := &model.Plan{Name: "可叠加包", Type: "PlanType_TrafficPack_CanStacked", Price: "5.00", Traffic: 500, MaxRules: 20, GroupID: 1}
	_ = model.DB.Create(pack).Error
	_ = model.DB.Create(stacked).Error

	inviter := &model.User{Username: "inviter", Password: "x", GroupID: 1, InviteCode: "INVITECYCLE"}
	_ = model.DB.Create(inviter).Error
	buyer := &model.User{Username: "stackbuyer", Password: "x", Balance: "100.00", GroupID: 1, Inviter: int64(inviter.ID)}
	_ = model.DB.Create(buyer).Error

	if err := DefaultConfigService.PutKV(ctx, "invite_config", []byte(`{"enable":true,"commission_rate":"0.50","cycle":true}`)); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	uAfterPack, err := DefaultSubscriptionService.ApplySubscription(model.DB, buyer.ID, int64(pack.ID), false, now)
	if err != nil || uAfterPack.Expire != 0 || uAfterPack.TrafficEnable != 1000 || uAfterPack.TrafficUsed != 0 {
		t.Fatalf("PlanType_TrafficPack unexpected: %+v err=%v", uAfterPack, err)
	}
	model.DB.Model(&model.User{}).Where("id = ?", buyer.ID).Update("traffic_used", 250)
	uStacked, err := DefaultSubscriptionService.ApplySubscription(model.DB, buyer.ID, int64(stacked.ID), false, now)
	if err != nil || uStacked.Expire != 0 || uStacked.TrafficEnable != 1500 || uStacked.TrafficUsed != 250 {
		t.Fatalf("CanStacked purchase must add quota & preserve TrafficUsed: %+v err=%v", uStacked, err)
	}
	uManualRenew, err := DefaultSubscriptionService.ApplySubscription(model.DB, buyer.ID, 0, false, now)
	if err != nil || uManualRenew.TrafficEnable != 500 || uManualRenew.TrafficUsed != 0 {
		t.Fatalf("CanStacked manual renew must reset quota to 500 & clear used=0: %+v err=%v", uManualRenew, err)
	}

	// 2. Affiliate cycle=true & <0.01 commission floor (PurchaseOrRenew grants commissions on repeated buys when cycle=true)
	_, err = DefaultSubscriptionService.PurchaseOrRenew(ctx, buyer.ID, int64(pack.ID))
	if err != nil {
		t.Fatal(err)
	}
	_, err = DefaultSubscriptionService.PurchaseOrRenew(ctx, buyer.ID, int64(stacked.ID))
	if err != nil {
		t.Fatal(err)
	}
	var affInv model.User
	_ = model.DB.First(&affInv, inviter.ID).Error
	if affInv.AffBalance != "17.50" {
		t.Fatalf("expected cyclic commission 17.50, got %s", affInv.AffBalance)
	}
	// Tiny rate < 0.005 rounds down to 0 (< 1 cent -> 0.00)
	tinyPlan := &model.Plan{Name: "低价体验", Type: "PlanType_Month", Price: "0.04", Traffic: 100, GroupID: 1}
	_ = model.DB.Create(tinyPlan).Error
	if err := DefaultConfigService.PutKV(ctx, "invite_config", []byte(`{"enable":true,"commission_rate":"0.10","cycle":true}`)); err != nil {
		t.Fatal(err)
	}
	_, err = DefaultSubscriptionService.PurchaseOrRenew(ctx, buyer.ID, int64(tinyPlan.ID))
	if err != nil {
		t.Fatal(err)
	}
	_ = model.DB.First(&affInv, inviter.ID).Error
	if affInv.AffBalance != "17.50" {
		t.Fatalf("expected <0.01 commission rounded down to 0, got %s", affInv.AffBalance)
	}

	// 3. Offline 4-tier precedence (groups > default > config.yml > fallbackGrace) & validation
	if err := validateOfflineSettings(`{"default":{"enable_offline_node_time":true,"offline_node_time":60,"enable_offline_node_retention_time":true,"offline_node_retention_time":30}}`); err == nil {
		t.Fatal("expected retention <= grace rejected")
	}
	origCfg := config.GlobalConfig
	t.Cleanup(func() { config.GlobalConfig = origCfg })
	config.GlobalConfig.OfflineNodeTime = 45
	config.GlobalConfig.OfflineRetention = 1800
	settings := offlineSettings{
		Default: offlinePolicy{GraceEnabled: true, GraceSeconds: 90, RetentionEnabled: false},
		Groups:  map[uint]offlinePolicy{7: {GraceEnabled: true, GraceSeconds: 20, RetentionEnabled: true, RetentionSeconds: 120}},
	}
	g7, r7 := settings.durations(7, 30*time.Second)
	g9, r9 := settings.durations(9, 30*time.Second)
	if g7 != 20*time.Second || r7 != 120*time.Second {
		t.Fatalf("tier 1 group override mismatch: (%v, %v)", g7, r7)
	}
	if g9 != 90*time.Second || r9 != 1800*time.Second {
		t.Fatalf("tier 2 default + tier 3 config.yml mismatch: (%v, %v)", g9, r9)
	}

	// 4. Telegram updown whitelist (Mode=1) vs blacklist (Mode=2) delivery
	var delivered int32
	tgMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&delivered, 1)
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer tgMock.Close()

	_ = DefaultConfigService.PutKV(ctx, "telegram-bot-config", []byte(fmt.Sprintf(`{"enable":true,"token":"123456:ABCdef_Token","api_base_url":%q}`, tgMock.URL)))
	adminWL := &model.User{Username: "adm_wl", Password: "x", Admin: true, TelegramID: 8001}
	adminBL := &model.User{Username: "adm_bl", Password: "x", Admin: true, TelegramID: 8002}
	_ = model.DB.Create(adminWL).Error
	_ = model.DB.Create(adminBL).Error
	_ = model.DB.Create(&model.UserNotificationSetting{UID: int64(adminWL.ID), Channel: 0, MsgType: "updown", Mode: 1, List: "77"}).Error
	_ = model.DB.Create(&model.UserNotificationSetting{UID: int64(adminBL.ID), Channel: 0, MsgType: "updown", Mode: 2, List: "77"}).Error

	// Event for group 77 -> hits adm_wl ONLY (adm_bl blacklisted 77)
	deliverTelegramEvent(ctx, telegramEvent{kind: "updown", group: 77, text: "node 77 down"})
	if got := atomic.SwapInt32(&delivered, 0); got != 1 {
		t.Fatalf("expected 1 TG delivery for group 77 (whitelist only), got %d", got)
	}
	// Event for group 88 -> hits adm_bl ONLY (adm_wl whitelisted only 77)
	deliverTelegramEvent(ctx, telegramEvent{kind: "updown", group: 88, text: "node 88 down"})
	if got := atomic.SwapInt32(&delivered, 0); got != 1 {
		t.Fatalf("expected 1 TG delivery for group 88 (blacklist allows), got %d", got)
	}
}

func TestManualGaps_LookingGlassHideStatusCooldownAndWebhookPolling(t *testing.T) {
	setupTelemetryTestDB(t)
	ctx := context.Background()

	if err := DefaultConfigService.PutKV(ctx, "site_info", []byte(`{"allow_looking_glass":true}`)); err != nil {
		t.Fatal(err)
	}
	normal := &model.User{ID: 71, Username: "lguser", Password: "x", GroupID: 1}
	admin := &model.User{ID: 1, Username: "lgadmin", Password: "x", Admin: true, GroupID: 1}
	_ = model.DB.Create(normal).Error
	_ = model.DB.Create(admin).Error

	hiddenProbeDG := &model.DeviceGroup{Name: "HideProbe", Type: model.DGTypeInbound, Token: "tok-hide-probe", HideStatus: 1}
	visibleDG := &model.DeviceGroup{Name: "VisProbe", Type: model.DGTypeInbound, Token: "tok-vis-probe", HideStatus: 0}
	_ = model.DB.Create(hiddenProbeDG).Error
	_ = model.DB.Create(visibleDG).Error

	// 1. hide_status=1 hidden from normal user probe list & LookingGlass, visible to admin
	listNormal := GlobalNodeManager.GetStatusList(normal)
	listAdmin := GlobalNodeManager.GetStatusList(admin)
	if len(listNormal) != 1 || len(listAdmin) != 2 {
		t.Fatalf("expected hide_status=1 hidden from normal (%d) and visible to admin (%d)", len(listNormal), len(listAdmin))
	}
	if _, err := DefaultTelemetryService.ExecuteLookingGlass(ctx, normal, fmt.Sprintf("node-%d", hiddenProbeDG.ID), "ping", "203.0.113.1"); !errors.Is(err, ErrProbeDeviceDenied) {
		t.Fatalf("expected ErrProbeDeviceDenied on hide_status=1 for normal user, got %v", err)
	}

	// 2. Concurrent in-flight lock & 3s cooldown enforcement
	lgInFlight.Store(normal.ID, struct{}{})
	_, errInFlight := DefaultTelemetryService.ExecuteLookingGlass(ctx, normal, fmt.Sprintf("node-%d", visibleDG.ID), "ping", "203.0.113.1")
	lgInFlight.Delete(normal.ID)
	if !errors.Is(errInFlight, ErrLookingGlassInFlight) {
		t.Fatalf("expected ErrLookingGlassInFlight, got %v", errInFlight)
	}
	lgCooldown.Store(normal.ID, time.Now())
	_, errCooldown := DefaultTelemetryService.ExecuteLookingGlass(ctx, normal, fmt.Sprintf("node-%d", visibleDG.ID), "ping", "203.0.113.1")
	lgCooldown.Delete(normal.ID)
	if !errors.Is(errCooldown, ErrLookingGlassCooldown) {
		t.Fatalf("expected ErrLookingGlassCooldown, got %v", errCooldown)
	}

	// 3. allow_looking_glass = false blocks all users
	if err := DefaultConfigService.PutKV(ctx, "site_info", []byte(`{"allow_looking_glass":false}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := DefaultTelemetryService.ExecuteLookingGlass(ctx, normal, fmt.Sprintf("node-%d", visibleDG.ID), "ping", "203.0.113.1"); !errors.Is(err, ErrLookingGlassDisabled) {
		t.Fatalf("expected ErrLookingGlassDisabled, got %v", err)
	}

	// 4. Online node LookingGlass ping roundtrip via GlobalNodeManager
	if err := DefaultConfigService.PutKV(ctx, "site_info", []byte(`{"allow_looking_glass":true}`)); err != nil {
		t.Fatal(err)
	}
	origNodes := GlobalNodeManager.nodes
	GlobalNodeManager.nodes = make(map[string]*ConnectedNode)
	t.Cleanup(func() {
		GlobalNodeManager.mu.Lock()
		GlobalNodeManager.nodes = origNodes
		GlobalNodeManager.mu.Unlock()
	})
	visNode := newFakeConnectedNode(visibleDG.ID, visibleDG.Token, protocol.NodeMaintenance{}, "boot-lg")
	GlobalNodeManager.nodes[visibleDG.Token] = visNode
	go func() {
		raw := <-visNode.SendChan
		var msg struct {
			Payload protocol.LookingGlassReqPayload `json:"payload"`
		}
		_ = json.Unmarshal(raw, &msg)
		if chVal, ok := GlobalNodeManager.pendingLG.Load(msg.Payload.ReqID); ok {
			chVal.(pendingProbe).response <- protocol.LookingGlassRespPayload{
				ReqID:  msg.Payload.ReqID,
				Output: "PING 203.0.113.1: 12ms",
			}
		}
	}()
	out, err := DefaultTelemetryService.ExecuteLookingGlass(ctx, admin, fmt.Sprintf("node-%d", visibleDG.ID), "ping", "203.0.113.1")
	if err != nil || !strings.Contains(out, "PING 203.0.113.1: 12ms") {
		t.Fatalf("expected live LookingGlass ping output, got out=%q err=%v", out, err)
	}

	// 5. Telegram webhook vs 3s polling mode (setWebhook vs deleteWebhook + getUpdates + ProcessTelegramUpdate)
	var calledMethods []string
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]
		calledMethods = append(calledMethods, method)
		w.Header().Set("Content-Type", "application/json")
		switch method {
		case "setWebhook", "deleteWebhook", "sendMessage":
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "getUpdates":
			_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
		}
	}))
	defer tgSrv.Close()

	whCfg := TelegramBotConfig{Enable: true, Token: "123456:ABCdef_Token", WebhookURL: "https://panel.example.com/hook", WebhookSecret: strings.Repeat("s", 32), APIBaseURL: tgSrv.URL}
	if err := telegramRequest(ctx, whCfg, "setWebhook", map[string]any{"url": whCfg.WebhookURL, "secret_token": whCfg.WebhookSecret}, nil); err != nil {
		t.Fatal(err)
	}
	pollCfg := TelegramBotConfig{Enable: true, Token: "123456:ABCdef_Token", WebhookURL: "", APIBaseURL: tgSrv.URL}
	if err := telegramRequest(ctx, pollCfg, "deleteWebhook", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	var updates []TelegramUpdate
	if err := telegramRequest(ctx, pollCfg, "getUpdates", map[string]any{"offset": 0}, &updates); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calledMethods, ",") != "setWebhook,deleteWebhook,getUpdates" {
		t.Fatalf("unexpected Telegram webhook/polling sequence: %v", calledMethods)
	}
}

func TestManualGaps_PushPlanSelectiveBatchLimitsAndTLSNormalization(t *testing.T) {
	setupTelemetryTestDB(t)
	ctx := context.Background()

	// 1. Default outbound config normalizes empty protocol to "tls_simple", while preserving explicit legacy "tls" for SharedManager
	defaultOut := &model.DeviceGroup{
		Name:   "DefaultOut",
		Type:   model.DGTypeOutboundBySite,
		Token:  "tok-default-out",
		Config: `{}`,
	}
	if defaultOut.GetParsedConfig().Protocol != "tls_simple" {
		t.Fatalf("expected empty outbound protocol normalized to 'tls_simple', got %q", defaultOut.GetParsedConfig().Protocol)
	}
	legacyOut := &model.DeviceGroup{
		Name:   "LegacyTLSOut",
		Type:   model.DGTypeOutboundBySite,
		Token:  "tok-legacy-out",
		Config: `{"protocol":"tls"}`,
	}
	if legacyOut.GetParsedConfig().Protocol != "tls" {
		t.Fatalf("expected explicit 'tls' preserved for tunnel alias handling, got %q", legacyOut.GetParsedConfig().Protocol)
	}

	// 2. PushPlanToHolders selective flags: update_group=true + update_traffic=true keeps TrafficUsed untouched;
	// update_group=false preserves admin-customized GroupID
	plan := &model.Plan{Name: "PushTest", Type: "PlanType_Month", Price: "10.00", Traffic: 8000, MaxRules: 25, GroupID: 3, SpeedLimit: 300}
	_ = model.DB.Create(plan).Error
	holderA := &model.User{Username: "holderA", Password: "x", PlanID: int64(plan.ID), GroupID: 1, TrafficEnable: 1000, TrafficUsed: 321, MaxRules: 5, SpeedLimit: 50}
	_ = model.DB.Create(holderA).Error

	// First push: updateTraffic=true, updateGroup=false, updateMaxRules=false, updateLimits=false
	if err := DefaultPlanService.PushPlanToHolders(ctx, int(plan.ID), true, false, false, false); err != nil {
		t.Fatal(err)
	}
	var gotA model.User
	_ = model.DB.First(&gotA, holderA.ID).Error
	if gotA.TrafficEnable != 8000 || gotA.TrafficUsed != 321 || gotA.GroupID != 1 || gotA.MaxRules != 5 || gotA.SpeedLimit != 50 {
		t.Fatalf("selective push (traffic only) mutated other fields: %+v", gotA)
	}
	// Second push: updateGroup=true only
	if err := DefaultPlanService.PushPlanToHolders(ctx, int(plan.ID), false, true, false, false); err != nil {
		t.Fatal(err)
	}
	_ = model.DB.First(&gotA, holderA.ID).Error
	if gotA.GroupID != 3 || gotA.TrafficUsed != 321 {
		t.Fatalf("selective push (group only) failed: %+v", gotA)
	}

	// 3. BatchImportRules 128-line limit rejection & target-only shorthand + ResetTraffic preserving user.TrafficUsed
	inDG := &model.DeviceGroup{Name: "BatchIn", Type: model.DGTypeInbound, Token: "tok-bin", PortRange: "21000-21200", Config: `{"direct_policy":1}`}
	_ = model.CreateDeviceGroupWithPlan(model.DB, inDG)
	var lines []string
	for i := 0; i < 129; i++ {
		lines = append(lines, fmt.Sprintf("r-%d 203.0.113.99:%d", i, 8000+i))
	}
	if _, _, err := DefaultForwardRuleService.BatchCreateRules(ctx, &model.User{ID: holderA.ID, MaxRules: 200}, int64(holderA.ID), 0, BatchCreateRequest{
		DeviceGroupIn: int64(inDG.ID),
		Content:       strings.Join(lines, "\n"),
	}); err == nil || !strings.Contains(err.Error(), "128") {
		t.Fatalf("expected >128 lines batch import rejection, got %v", err)
	}
	// Target-only shorthand batch create (2 lines), then ResetTraffic on rule keeps user.TrafficUsed untouched
	createdCnt, _, err := DefaultForwardRuleService.BatchCreateRules(ctx, &model.User{ID: holderA.ID, MaxRules: 200}, int64(holderA.ID), 0, BatchCreateRequest{
		DeviceGroupIn: int64(inDG.ID),
		Content:       "203.0.113.99:8001\n203.0.113.99:8002",
	})
	if err != nil || createdCnt != 2 {
		t.Fatalf("target-only batch import failed: cnt=%d err=%v", createdCnt, err)
	}
	var batchRules []model.ForwardRule
	_ = model.DB.Where("uid = ?", holderA.ID).Find(&batchRules).Error
	_ = model.DB.Model(&model.ForwardRule{}).Where("id = ?", batchRules[0].ID).Update("traffic_used", 9999).Error
	if err := DefaultForwardRuleService.ResetTraffic(ctx, &model.User{ID: holderA.ID}, int64(holderA.ID), []uint{batchRules[0].ID}); err != nil {
		t.Fatalf("ResetTraffic failed: %v", err)
	}
	var clearedRule model.ForwardRule
	_ = model.DB.First(&clearedRule, batchRules[0].ID).Error
	_ = model.DB.First(&gotA, holderA.ID).Error
	if clearedRule.TrafficUsed != 0 || gotA.TrafficUsed != 321 {
		t.Fatalf("ResetTraffic expected rule=0 user=321, got rule=%d user=%d", clearedRule.TrafficUsed, gotA.TrafficUsed)
	}
	// BatchChangeRules (按端口更新) space separator & colon separator
	chgOk, _, err := DefaultForwardRuleService.BatchChangeRules(ctx, &model.User{ID: holderA.ID}, int64(holderA.ID), BatchChangeRequest{
		DeviceGroupIn: int64(inDG.ID),
		Content:       fmt.Sprintf("%d 198.51.100.10:8080\n%d:198.51.100.11:9090", batchRules[0].ListenPort, batchRules[1].ListenPort),
	})
	if err != nil || chgOk != 2 {
		t.Fatalf("BatchChangeRules failed: ok=%d err=%v", chgOk, err)
	}
}
