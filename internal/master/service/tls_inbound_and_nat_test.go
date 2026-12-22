package service

import (
	"context"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hyperrelay/internal/master/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupTLSAndNATDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "tls_nat_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	model.DB = db
	return db
}

func TestPortMappings_NATValidationAndTranslation(t *testing.T) {
	if err := ValidatePortRange("9000-9010,30001-30050->10001-10050,23456->20001"); err != nil {
		t.Fatalf("expected valid NAT port_range, got: %v", err)
	}
	// Mismatched range length
	if err := ValidatePortRange("30001-30050->10001-10010"); err == nil {
		t.Fatalf("expected mismatched range length error")
	}
	// Two distinct public ports mapped to the same local port
	if err := ValidatePortRange("30001->10001,30002->10001"); err == nil {
		t.Fatalf("expected duplicate local target port error")
	}
	// Identity range overlapping with mapped local port
	if err := ValidatePortRange("10000-10010,30001-30050->10001-10050"); err == nil {
		t.Fatalf("expected overlap between identity 10001 and mapped 30001->10001")
	}
	// Translation accuracy
	spec := "9000-9005,30001-30050->10001-10050,23456->20001"
	if got := ResolveLocalListenPort(30001, spec); got != 10001 {
		t.Fatalf("30001 -> got %d want 10001", got)
	}
	if got := ResolveLocalListenPort(30050, spec); got != 10050 {
		t.Fatalf("30050 -> got %d want 10050", got)
	}
	if got := ResolveLocalListenPort(23456, spec); got != 20001 {
		t.Fatalf("23456 -> got %d want 20001", got)
	}
	if got := ResolveLocalListenPort(9003, spec); got != 9003 {
		t.Fatalf("9003 -> got %d want 9003", got)
	}
	if !HasPortMapping(spec) || HasPortMapping("10000-20000") {
		t.Fatalf("HasPortMapping mismatch")
	}
}

func TestOutboundTunnelAddress_NATPublicAddr_MultiNode(t *testing.T) {
	outDG := model.DeviceGroup{ID: 2, Type: model.DGTypeOutboundBySite, ConnectHost: "ignored.example.com:28888"}
	peer1 := routeNode{ProbeIP: netip.MustParseAddr("198.51.100.1"), TunnelPort: 28888, PublicAddr: "nat1.example.com:41111"}
	peer2 := routeNode{ProbeIP: netip.MustParseAddr("198.51.100.2"), TunnelPort: 28888, PublicAddr: ":42222"}

	addr1, err := outboundTunnelAddress(outDG, peer1, 2)
	if err != nil || addr1 != "nat1.example.com:41111" {
		t.Fatalf("peer1 full public_addr failed: addr=%q err=%v", addr1, err)
	}
	addr2, err := outboundTunnelAddress(outDG, peer2, 2)
	if err != nil || addr2 != "198.51.100.2:42222" {
		t.Fatalf("peer2 :port public_addr failed: addr=%q err=%v", addr2, err)
	}
}

func TestTLSInbound_Policy_SharedPortSNI_And_NATCompile(t *testing.T) {
	db := setupTLSAndNATDB(t)
	ctx := context.Background()

	admin := &model.User{Username: "admin", Admin: true, GroupID: 1}
	db.Create(admin)

	// 1. Default ingress (tls_inbound_policy=0) must reject TLS inbound rule
	inDisabled := model.DeviceGroup{
		Name: "NoTLS-In", Type: model.DGTypeInbound, Token: "tok-notls",
		PortRange: "10000-10010", Config: `{"direct_policy":1}`,
	}
	db.Create(&inDisabled)
	zero := int64(0)
	_, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "r-denied", DeviceGroupIn: int64(inDisabled.ID), DeviceGroupOut: &zero,
		ListenPort: 10001, Dest: []string{"1.1.1.1:443"},
		Config: `{"tls":[{"sni":"baidu.com","alpn":["http/1.1"]}]}`,
	})
	if err != ErrTLSInboundUnsupported {
		t.Fatalf("expected ErrTLSInboundUnsupported on policy=0, got %v", err)
	}

	// 2. NAT + TLS allowed ingress (tls_inbound_policy=1, 30443->10443, 30001-30010->10001-10010)
	inNAT := model.DeviceGroup{
		Name: "NAT-TLS-In", Type: model.DGTypeInbound, Token: "tok-nat-tls",
		ConnectHost: "nat-in.example.com",
		PortRange:   "30443->10443,30001-30010->10001-10010",
		Config:      `{"direct_policy":1,"tls_inbound_policy":1}`,
	}
	db.Create(&inNAT)

	// Rule 1 on shared port 30443 with SNI baidu.com + ALPN http/1.1
	r1, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "tls-baidu", DeviceGroupIn: int64(inNAT.ID), DeviceGroupOut: &zero,
		ListenPort: 30443, Protocol: "all", Dest: []string{"1.1.1.1:8080"},
		Config: `{"tls":[{"sni":"baidu.com","alpn":["http/1.1"]}]}`,
	})
	if err != nil {
		t.Fatalf("create TLS rule 1 failed: %v", err)
	}

	// Rule 2 on SAME port 30443 with DIFFERENT SNI cloudflare.com -> MUST SUCCEED!
	r2, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "tls-cf", DeviceGroupIn: int64(inNAT.ID), DeviceGroupOut: &zero,
		ListenPort: 30443, Protocol: "tcp", Dest: []string{"1.0.0.1:8080"},
		Config: `{"tls":[{"sni":"cloudflare.com","alpn":["h2"]}]}`,
	})
	if err != nil {
		t.Fatalf("create shared-port TLS rule 2 failed: %v", err)
	}

	// Rule 3 on SAME port 30443 with DUPLICATE SNI baidu.com -> MUST FAIL!
	if _, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "tls-dup", DeviceGroupIn: int64(inNAT.ID), DeviceGroupOut: &zero,
		ListenPort: 30443, Dest: []string{"8.8.8.8:8080"},
		Config: `{"tls":[{"sni":"BAIDU.COM"}]}`,
	}); err == nil {
		t.Fatalf("expected duplicate SNI error on shared port 30443")
	}

	// Plain rule on SAME port 30443 -> MUST FAIL!
	if _, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "plain-conflict", DeviceGroupIn: int64(inNAT.ID), DeviceGroupOut: &zero,
		ListenPort: 30443, Dest: []string{"8.8.8.8:8080"},
	}); err == nil {
		t.Fatalf("expected plain rule rejected on TLS shared port 30443")
	}

	// Verify ListRules returns LocalListenPort=10443 for public port 30443
	dtos, total, err := DefaultForwardRuleService.ListRules(ctx, admin, int64(admin.ID), "", "", nil, "", "", 1, 20)
	if err != nil || total != 2 {
		t.Fatalf("ListRules failed: total=%d err=%v", total, err)
	}
	for _, d := range dtos {
		if d.ListenPort != 30443 || d.LocalListenPort != 10443 {
			t.Fatalf("expected public=30443 local=10443, got public=%d local=%d", d.ListenPort, d.LocalListenPort)
		}
	}

	// Verify compileRulePlanForNodes translates ListenPort=10443, PublicPort=30443, Protocol="tcp", and preserves TLSInbound!
	snap := indexPlanSnapshot([]model.ForwardRule{*r1, *r2}, []model.DeviceGroup{inNAT}, []model.User{*admin}, nil)
	now := time.Now()
	plan, err := compileRulePlanForNodes(snap, inNAT.ID, inNAT.Token, map[string][]routeNode{
		inNAT.Token: {{Online: true, LastSeen: now, InstanceKey: inNAT.Token}},
	}, now, now)
	if err != nil || len(plan.rules) != 2 {
		t.Fatalf("compileRulePlanForNodes failed: len=%d err=%v", len(plan.rules), err)
	}
	for _, item := range plan.rules {
		if item.ListenPort != 10443 || item.PublicPort != 30443 || item.Protocol != "tcp" || len(item.TLSInbound) != 1 {
			t.Fatalf("unexpected compiled NAT+TLS item: %+v", item)
		}
	}

	// 3. Policy=2 (TLS required) must reject plain rule
	inReq := model.DeviceGroup{
		Name: "ReqTLS-In", Type: model.DGTypeInbound, Token: "tok-reqtls",
		PortRange: "443", Config: `{"direct_policy":1,"tls_inbound_policy":2}`,
	}
	db.Create(&inReq)
	if _, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "plain-denied", DeviceGroupIn: int64(inReq.ID), DeviceGroupOut: &zero,
		ListenPort: 443, Dest: []string{"1.1.1.1:80"},
	}); err != ErrTLSInboundRequired {
		t.Fatalf("expected ErrTLSInboundRequired on policy=2, got %v", err)
	}
}

func TestTLSInbound_BatchValidation_ClearTLS_PolicyToggle_And_Diagnose(t *testing.T) {
	db := setupTLSAndNATDB(t)
	ctx := context.Background()

	admin := &model.User{Username: "admin", Admin: true, GroupID: 1}
	db.Create(admin)
	zero := int64(0)

	inNoTLS := model.DeviceGroup{
		Name: "NoTLS-Batch", Type: model.DGTypeInbound, Token: "tok-notls-batch",
		PortRange: "20001-20010", Config: `{"direct_policy":1}`,
	}
	db.Create(&inNoTLS)
	rPlain, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "plain-1", DeviceGroupIn: int64(inNoTLS.ID), DeviceGroupOut: &zero,
		ListenPort: 20001, Dest: []string{"1.1.1.1:80"},
	})
	if err != nil {
		t.Fatalf("create plain rule: %v", err)
	}

	// 1. BatchChangeRules must reject injecting TLS onto a tls_inbound_policy=0 group
	updated, rejected, err := DefaultForwardRuleService.BatchChangeRules(ctx, admin, int64(admin.ID), BatchChangeRequest{
		DeviceGroupIn: int64(inNoTLS.ID),
		Content:       `{"listen_port":20001,"dest":["1.0.0.1:80"],"tls":[{"sni":"hack.example.com"}]}`,
	})
	if err != nil || updated != 0 || rejected != 1 {
		t.Fatalf("expected BatchChangeRules to reject TLS on policy=0: updated=%d rejected=%d err=%v", updated, rejected, err)
	}
	var refreshedPlain model.ForwardRule
	db.First(&refreshedPlain, rPlain.ID)
	if len(refreshedPlain.GetParsedConfig().TLS) != 0 {
		t.Fatalf("plain rule must remain without TLS")
	}

	// 2. Shared-port TLS rules on NAT group
	inNAT := model.DeviceGroup{
		Name: "NAT-Batch-TLS", Type: model.DGTypeInbound, Token: "tok-nat-batch-tls",
		PortRange: "30443->10443,30444->10444", Config: `{"direct_policy":1,"tls_inbound_policy":1}`,
	}
	db.Create(&inNAT)
	r1, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "sni-1", DeviceGroupIn: int64(inNAT.ID), DeviceGroupOut: &zero,
		ListenPort: 30443, Dest: []string{"1.1.1.1:8080"},
		Config: `{"tls":[{"sni":"a.example.com"}]}`,
	})
	if err != nil {
		t.Fatalf("create r1: %v", err)
	}
	r2, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "sni-2", DeviceGroupIn: int64(inNAT.ID), DeviceGroupOut: &zero,
		ListenPort: 30443, Dest: []string{"1.0.0.1:8080"},
		Config: `{"tls":[{"sni":"b.example.com"}]}`,
	})
	if err != nil {
		t.Fatalf("create r2: %v", err)
	}

	// 3. BatchUpdateRules patching accept_proxy_protocol on ONLY ONE sibling of a shared port must fail & roll back
	if err := DefaultForwardRuleService.BatchUpdateRules(ctx, admin, int64(admin.ID), []BatchUpdateItem{{
		IDs:    []uint{r1.ID},
		Column: "config_patch",
		Value:  map[string]interface{}{"accept_proxy_protocol": float64(1)},
	}}); err == nil {
		t.Fatalf("expected accept_proxy_protocol mismatch error when patching only 1 of 2 shared-port TLS rules")
	}

	// 4. Patching BOTH siblings together on the shared port must succeed!
	if err := DefaultForwardRuleService.BatchUpdateRules(ctx, admin, int64(admin.ID), []BatchUpdateItem{{
		IDs:    []uint{r1.ID, r2.ID},
		Column: "config_patch",
		Value:  map[string]interface{}{"accept_proxy_protocol": float64(1)},
	}}); err != nil {
		t.Fatalf("expected patching both shared-port siblings together to succeed, got: %v", err)
	}

	// 5. DiagnoseRule reports both NAT port mapping and TLS inbound SNI
	diag, err := DefaultForwardRuleService.DiagnoseRule(ctx, admin, uint64(r1.ID))
	if err != nil {
		t.Fatalf("DiagnoseRule failed: %v", err)
	}
	logs, _ := diag["backend"].([]string)
	joined := strings.Join(logs, "\n")
	if !strings.Contains(joined, "NAT 端口映射: 公网 :30443 -> 节点本机 :10443") || !strings.Contains(joined, "TLS 入站卸载: a.example.com") {
		t.Fatalf("DiagnoseRule missing NAT or TLS summary:\n%s", joined)
	}

	// 6. Runtime policy toggle: admin disables tls_inbound_policy -> compileRulePlanForNodes pauses existing TLS rules
	inNATDisabled := inNAT
	inNATDisabled.Config = `{"direct_policy":1,"tls_inbound_policy":0}`
	now := time.Now()
	snap := indexPlanSnapshot([]model.ForwardRule{*r1, *r2}, []model.DeviceGroup{inNATDisabled}, []model.User{*admin}, nil)
	plan, err := compileRulePlanForNodes(snap, inNATDisabled.ID, inNATDisabled.Token, map[string][]routeNode{
		inNATDisabled.Token: {{Online: true, LastSeen: now, InstanceKey: inNATDisabled.Token}},
	}, now, now)
	if err != nil {
		t.Fatalf("compileRulePlanForNodes after policy toggle failed: %v", err)
	}
	if len(plan.rules) != 2 || !plan.rules[0].Paused || !plan.rules[1].Paused {
		t.Fatalf("expected both TLS rules to be paused when tls_inbound_policy becomes 0: %+v", plan.rules)
	}

	// 7. UpdateRule with TLS=false clears TLS cleanly (on non-shared port 30444)
	rSolo, err := DefaultForwardRuleService.CreateRule(ctx, admin, int64(admin.ID), 0, ForwardRuleSaveRequest{
		Name: "solo-tls", DeviceGroupIn: int64(inNAT.ID), DeviceGroupOut: &zero,
		ListenPort: 30444, Dest: []string{"1.1.1.1:8080"},
		Config: `{"tls":[{"sni":"solo.example.com"}]}`,
	})
	if err != nil {
		t.Fatalf("create solo-tls: %v", err)
	}
	cleared, err := DefaultForwardRuleService.UpdateRule(ctx, admin, int(rSolo.ID), ForwardRuleSaveRequest{
		Config: map[string]interface{}{"dest": []string{"1.1.1.1:8080"}, "protocol": "tcp"},
		TLS:    false,
	})
	if err != nil {
		t.Fatalf("clear TLS via UpdateRule failed: %v", err)
	}
	if len(cleared.GetParsedConfig().TLS) != 0 {
		t.Fatalf("expected TLS cleared, still got: %+v", cleared.GetParsedConfig().TLS)
	}
}
