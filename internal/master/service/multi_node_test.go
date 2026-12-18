package service

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"hyperrelay/internal/master/config"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
)

func TestMultiNode_InboundAndOutboundWeightedCompilationAndGrants(t *testing.T) {
	now := time.Unix(1700000500, 0)
	startedAt := now.Add(-10 * time.Minute)

	inKey1 := tunnel.NewIdentity().PublicKey()
	inKey2 := tunnel.NewIdentity().PublicKey()
	outKey1 := tunnel.NewIdentity().PublicKey()
	outKey2 := tunnel.NewIdentity().PublicKey()
	fbKey := tunnel.NewIdentity().PublicKey()

	groups := []model.DeviceGroup{
		{ID: 10, Type: model.DGTypeInbound, Token: "tok-in", PortRange: "10000-20000", DownSec: 30},
		{ID: 20, Type: model.DGTypeOutboundBySite, Token: "tok-out", FallbackGroup: 30, Config: `{"protocol":"tls_simple"}`, DownSec: 30},
		{ID: 30, Type: model.DGTypeOutboundBySite, Token: "tok-fb", Config: `{"protocol":"tls_simple"}`, DownSec: 30},
	}
	users := []model.User{{ID: 1, Username: "alice", Expire: now.Add(24 * time.Hour).Unix()}}
	rules := []model.ForwardRule{{
		ID: 101, UID: 1, Name: "multi-out-rule", ListenPort: 12000,
		DeviceGroupIn: 10, DeviceGroupOut: 20,
		Config: `{"target_host":"203.0.113.10","target_port":443,"protocol":"all"}`,
	}}
	snap := indexPlanSnapshot(rules, groups, users, nil)
	fp := deviceOutboundPolicy(groups[1]).Fingerprint()

	nodes := map[string][]routeNode{
		"tok-in": {
			{InstanceID: "in1111111111", InstanceKey: "tok-in#in1111111111", Online: true, LastSeen: now, SecurityVersion: 1, TunnelPublicKey: inKey1, Weight: 1},
			{InstanceID: "in2222222222", InstanceKey: "tok-in#in2222222222", Online: true, LastSeen: now, SecurityVersion: 1, TunnelPublicKey: inKey2, Weight: 1},
		},
		"tok-out": {
			{
				InstanceID: "out111111111", InstanceKey: "tok-out#out111111111",
				Online: true, LastSeen: now, ProbeIP: netip.MustParseAddr("198.51.100.1"), TunnelPort: 28888,
				BootID: "boot-out-1", SecurityVersion: 1, TunnelPublicKey: outKey1,
				OutboundVersion: 1, Outbound: protocol.OutboundStatus{Generation: 1, Fingerprint: fp},
				Weight: 3,
			},
			{
				InstanceID: "out222222222", InstanceKey: "tok-out#out222222222",
				Online: true, LastSeen: now, ProbeIP: netip.MustParseAddr("198.51.100.2"), TunnelPort: 28889,
				BootID: "boot-out-2", SecurityVersion: 1, TunnelPublicKey: outKey2,
				OutboundVersion: 1, Outbound: protocol.OutboundStatus{Generation: 2, Fingerprint: fp},
				Weight: 1,
			},
		},
		"tok-fb": {
			{
				InstanceID: "fb1111111111", InstanceKey: "tok-fb#fb1111111111",
				Online: true, LastSeen: now, ProbeIP: netip.MustParseAddr("198.51.100.9"), TunnelPort: 28890,
				BootID: "boot-fb-1", SecurityVersion: 1, TunnelPublicKey: fbKey,
				OutboundVersion: 1, Outbound: protocol.OutboundStatus{Generation: 1, Fingerprint: fp},
				Weight: 1,
			},
		},
	}

	// 1. Both outbound instances healthy -> inbound receives 2 weighted TunnelBackends (3:1)
	plan, err := compileRulePlanForNodes(snap, 10, "tok-in#in1111111111", nodes, startedAt, now)
	if err != nil {
		t.Fatalf("compileRulePlanForNodes failed: %v", err)
	}
	if len(plan.rules) != 1 || plan.rules[0].RouteError != "" || plan.rules[0].Paused {
		t.Fatalf("unexpected compiled rule: %+v", plan.rules)
	}
	backends := plan.rules[0].TunnelBackends
	if len(backends) != 2 {
		t.Fatalf("expected 2 tunnel backends, got %d (%+v)", len(backends), backends)
	}
	if backends[0].Addr != "198.51.100.1:28888" || backends[0].Weight != 3 || backends[0].PeerKey != outKey1 {
		t.Fatalf("unexpected backend[0]: %+v", backends[0])
	}
	if backends[1].Addr != "198.51.100.2:28889" || backends[1].Weight != 1 || backends[1].PeerKey != outKey2 {
		t.Fatalf("unexpected backend[1]: %+v", backends[1])
	}
	if plan.rules[0].TunnelAddr != "198.51.100.1:28888" || plan.rules[0].TunnelPeerKey != outKey1 {
		t.Fatalf("legacy primary fields mismatch: %+v", plan.rules[0])
	}

	// 2. Both outbound instances receive TunnelPolicy grants for BOTH inbound physical nodes
	for _, outKey := range []string{"tok-out#out111111111", "tok-out#out222222222"} {
		policy := compileTunnelPolicyForNodes(snap, groups[1], outKey, nodes, startedAt, now)
		if len(policy.Grants) != 2 {
			t.Fatalf("expected 2 grants for %s (2 inbound instances), got %d: %+v", outKey, len(policy.Grants), policy.Grants)
		}
	}

	// 3. Draining ONLY out-1 (weight=0) keeps traffic on out-2 without triggering fallback_group
	nodes["tok-out"][0].Weight = 0
	nodes["tok-out"][0].Disabled = true
	planDrain1, err := compileRulePlanForNodes(snap, 10, "tok-in#in1111111111", nodes, startedAt, now)
	if err != nil {
		t.Fatalf("compileRulePlanForNodes drain1 failed: %v", err)
	}
	if len(planDrain1.rules[0].TunnelBackends) != 1 || planDrain1.rules[0].TunnelBackends[0].Addr != "198.51.100.2:28889" {
		t.Fatalf("expected single healthy backend out-2, got %+v", planDrain1.rules[0].TunnelBackends)
	}
	if g1 := compileTunnelPolicyForNodes(snap, groups[1], "tok-out#out111111111", nodes, startedAt, now).Grants; len(g1) != 0 {
		t.Fatalf("drained out-1 should have 0 grants, got %d", len(g1))
	}
	if g2 := compileTunnelPolicyForNodes(snap, groups[1], "tok-out#out222222222", nodes, startedAt, now).Grants; len(g2) != 2 {
		t.Fatalf("healthy out-2 should still have 2 grants, got %d", len(g2))
	}

	// 4. Draining BOTH out-1 and out-2 triggers fallback_group (fb-1)
	nodes["tok-out"][1].Weight = 0
	nodes["tok-out"][1].Disabled = true
	planFB, err := compileRulePlanForNodes(snap, 10, "tok-in#in1111111111", nodes, startedAt, now)
	if err != nil {
		t.Fatalf("compileRulePlanForNodes fallback failed: %v", err)
	}
	if len(planFB.rules[0].TunnelBackends) != 1 || planFB.rules[0].TunnelBackends[0].Addr != "198.51.100.9:28890" || planFB.rules[0].Paused {
		t.Fatalf("expected fallback backend fb-1, got %+v", planFB.rules[0])
	}

	// 5. Without fallback_group, draining all outbound instances pauses the rule
	groupsNoFB := append([]model.DeviceGroup(nil), groups...)
	groupsNoFB[1].FallbackGroup = 0
	snapNoFB := indexPlanSnapshot(rules, groupsNoFB, users, nil)
	planPaused, err := compileRulePlanForNodes(snapNoFB, 10, "tok-in#in1111111111", nodes, startedAt, now)
	if err != nil {
		t.Fatalf("compileRulePlanForNodes no-fb failed: %v", err)
	}
	if !planPaused.rules[0].Paused || planPaused.rules[0].RouteError != "egress disabled by weight" {
		t.Fatalf("expected paused rule when all outbounds weight=0, got %+v", planPaused.rules[0])
	}
}

func TestMultiNode_PushSyncStatusProbeWeightsAndKick(t *testing.T) {
	db := setupBatchTestDB(t)
	ctx := context.Background()

	inDG := model.DeviceGroup{Name: "MultiIn", Type: model.DGTypeInbound, Token: "tok-multi-in", PortRange: "10000-20000"}
	outDG := model.DeviceGroup{Name: "MultiOut", Type: model.DGTypeOutboundBySite, Token: "tok-multi-out", Config: `{"protocol":"tls_simple"}`}
	if err := db.Create(&inDG).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&outDG).Error; err != nil {
		t.Fatal(err)
	}
	user := model.User{Username: "u1", Password: "x", Expire: time.Now().Add(24 * time.Hour).Unix()}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	rule := model.ForwardRule{
		Name: "multi-sync-rule", UID: int64(user.ID), ListenPort: 15000,
		DeviceGroupIn: int64(inDG.ID), DeviceGroupOut: int64(outDG.ID),
		Config: `{"target_host":"203.0.113.5","target_port":80,"protocol":"tcp"}`,
	}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}

	origMgr := GlobalNodeManager
	mgr := &NodeManager{nodes: make(map[string]*ConnectedNode), startedAt: time.Now().Add(-5 * time.Minute)}
	GlobalNodeManager = mgr
	t.Cleanup(func() { GlobalNodeManager = origMgr })

	now := time.Now()
	fp := deviceOutboundPolicy(outDG).Fingerprint()
	mkNode := func(dg model.DeviceGroup, instID, host, ip string, port int) *ConnectedNode {
		n := &ConnectedNode{
			ID: dg.ID, InstanceID: instID, Name: dg.Name, Hostname: host,
			Token: dg.Token, Type: dg.Type, RemoteIP: ip + ":45000", TunnelPort: port,
			probeIP: netip.MustParseAddr(ip), Online: true, ConnectedAt: now, LastSeen: now,
			SecurityVersion: 1, TunnelPublicKey: tunnel.NewIdentity().PublicKey(),
			PolicyVersion: 1, OutboundVersion: 1, BootID: "boot-" + instID,
			Outbound: protocol.OutboundStatus{Generation: 1, Fingerprint: fp},
			SendChan: make(chan []byte, 8), done: make(chan struct{}),
		}
		mgr.nodes[n.InstanceKey()] = n
		return n
	}

	in1 := mkNode(inDG, "aaaa11111111", "edge-hk-1", "198.51.100.11", 0)
	in2 := mkNode(inDG, "bbbb22222222", "edge-hk-2", "198.51.100.12", 0)
	in3 := mkNode(inDG, "cccc33333333", "edge-hk-3", "198.51.100.13", 0)
	out1 := mkNode(outDG, "dddd44444444", "exit-jp-1", "198.51.100.21", 28888)
	out2 := mkNode(outDG, "eeee55555555", "exit-jp-2", "198.51.100.22", 28889)

	// 1. Per-instance weight setting via handle node-<gid>-<instID>
	hOut1 := fmt.Sprintf("node-%d-%s", outDG.ID, out1.InstanceID)
	hOut2 := fmt.Sprintf("node-%d-%s", outDG.ID, out2.InstanceID)
	if err := DefaultTelemetryService.SetNodeWeight(ctx, hOut1, 7); err != nil {
		t.Fatalf("SetNodeWeight out1 failed: %v", err)
	}
	if err := DefaultTelemetryService.SetNodeWeight(ctx, hOut2, 2); err != nil {
		t.Fatalf("SetNodeWeight out2 failed: %v", err)
	}
	if w := mgr.GetNodeWeightForNode(out1); w != 7 {
		t.Fatalf("expected out1 weight 7, got %d", w)
	}
	if w := mgr.GetNodeWeightForNode(out2); w != 2 {
		t.Fatalf("expected out2 weight 2, got %d", w)
	}

	// 2. PushRulesForDeviceGroup pushes simultaneously to ALL 3 inbound instances with both weighted outbound backends
	mgr.PushRulesForDeviceGroup(inDG.ID)
	for i, n := range []*ConnectedNode{in1, in2, in3} {
		select {
		case raw := <-n.SendChan:
			var msg protocol.Message
			if err := json.Unmarshal(raw, &msg); err != nil {
				t.Fatalf("in%d bad json: %v", i+1, err)
			}
			b, _ := json.Marshal(msg.Payload)
			var syncPayload protocol.RuleSyncPayload
			if err := json.Unmarshal(b, &syncPayload); err != nil {
				t.Fatalf("in%d bad rule sync payload: %v", i+1, err)
			}
			if len(syncPayload.Rules) != 1 || len(syncPayload.Rules[0].TunnelBackends) != 2 {
				t.Fatalf("in%d expected 1 rule with 2 backends, got %+v", i+1, syncPayload.Rules)
			}
			if syncPayload.Rules[0].TunnelBackends[0].Weight != 7 || syncPayload.Rules[0].TunnelBackends[1].Weight != 2 {
				t.Fatalf("in%d unexpected backend weights: %+v", i+1, syncPayload.Rules[0].TunnelBackends)
			}
		default:
			t.Fatalf("in%d did not receive rule sync push", i+1)
		}
	}

	// 3. GetRuleSyncStatus reports all 3 instances
	rs, ok := mgr.GetRuleSyncStatus(inDG.ID)
	if !ok || len(rs.Instances) != 3 {
		t.Fatalf("expected 3 instances in rule sync status, got ok=%v len=%d", ok, len(rs.Instances))
	}

	// 4. DeviceGroupService.List reports DisplayNum = 3 for MultiIn and 2 for MultiOut
	items, err := DefaultDeviceGroupService.ListDeviceGroups(ctx, DeviceGroupListOption{
		CurrentUser: &model.User{Admin: true},
	})
	if err != nil {
		t.Fatalf("DeviceGroupService.List failed: %v", err)
	}
	counts := map[uint]int{}
	for _, item := range items {
		counts[item.ID] = item.DisplayNum
	}
	if counts[inDG.ID] != 3 || counts[outDG.ID] != 2 {
		t.Fatalf("expected DisplayNum in=3 out=2, got %+v", counts)
	}

	// 5. GetStatusList (admin & non-admin) exposes 3 servers for MultiIn with safe non-admin fields
	adminList := mgr.GetStatusList(&model.User{Admin: true})
	var inGroupMap map[string]interface{}
	for _, entry := range adminList {
		m := entry.(map[string]interface{})
		if m["id"] == inDG.ID {
			inGroupMap = m
		}
	}
	if inGroupMap == nil || inGroupMap["display_num"] != 3 {
		t.Fatalf("expected admin status display_num=3, got %+v", inGroupMap)
	}
	adminServers := inGroupMap["servers"].([]map[string]interface{})
	if len(adminServers) != 3 {
		t.Fatalf("expected 3 admin servers, got %d", len(adminServers))
	}
	nonAdminList := mgr.GetStatusList(&model.User{ID: user.ID, Admin: false})
	for _, entry := range nonAdminList {
		m := entry.(map[string]interface{})
		if m["id"] == inDG.ID {
			svs := m["servers"].([]map[string]interface{})
			if len(svs) != 3 {
				t.Fatalf("expected 3 non-admin servers, got %d", len(svs))
			}
			for _, sv := range svs {
				if len(sv) != 3 {
					t.Fatalf("non-admin server leaked extra fields: %+v", sv)
				}
			}
		}
	}

	// 6. Kicking ONE specific instance leaves the other 2 online and does NOT hide the DeviceGroup
	hIn1 := fmt.Sprintf("node-%d-%s", inDG.ID, in1.InstanceID)
	if err := DefaultTelemetryService.KickNode(ctx, hIn1); err != nil {
		t.Fatalf("KickNode in1 failed: %v", err)
	}
	if !mgr.IsNodeOnline(inDG.Token) {
		t.Fatal("expected MultiIn still online with 2 remaining nodes")
	}
	if rem := len(mgr.GetNodesByToken(inDG.Token)); rem != 2 {
		t.Fatalf("expected 2 remaining instances after kick, got %d", rem)
	}
	var refreshed model.DeviceGroup
	db.First(&refreshed, inDG.ID)
	if refreshed.HideStatus != 0 {
		t.Fatalf("kicking 1 of 3 instances must not hide DeviceGroup, got hide_status=%d", refreshed.HideStatus)
	}
}

func TestMultiNode_EdgeCasesQuotasDiagnoseWeightsAndDebug(t *testing.T) {
	db := setupBatchTestDB(t)
	ctx := context.Background()

	inDG := model.DeviceGroup{Name: "EdgeIn", Type: model.DGTypeInbound, Token: "tok-edge-in", ConnectHost: "edge.example.com", PortRange: "10000-20000"}
	outDG := model.DeviceGroup{Name: "EdgeOut", Type: model.DGTypeOutboundByUser, Token: "tok-edge-out"}
	if err := db.Create(&inDG).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&outDG).Error; err != nil {
		t.Fatal(err)
	}
	user := model.User{Username: "quota_u", Password: "x", Expire: time.Now().Add(-time.Hour).Unix()} // expired!
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	rule := model.ForwardRule{
		Name: "edge-rule", UID: int64(user.ID), ListenPort: 16000,
		DeviceGroupIn: int64(inDG.ID), DeviceGroupOut: int64(outDG.ID),
		Config: `{"target_host":"203.0.113.9","target_port":443,"protocol":"tcp"}`,
	}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}

	origMgr := GlobalNodeManager
	mgr := &NodeManager{nodes: make(map[string]*ConnectedNode), startedAt: time.Now().Add(-5 * time.Minute)}
	GlobalNodeManager = mgr
	t.Cleanup(func() { GlobalNodeManager = origMgr })

	now := time.Now()
	mk := func(dg model.DeviceGroup, inst, ip string) *ConnectedNode {
		n := &ConnectedNode{
			ID: dg.ID, InstanceID: inst, Name: dg.Name, Token: dg.Token, Type: dg.Type,
			RemoteIP: ip + ":40000", probeIP: netip.MustParseAddr(ip),
			Online: true, ConnectedAt: now, LastSeen: now,
			SecurityVersion: 1, TunnelPublicKey: tunnel.NewIdentity().PublicKey(),
			DesiredRuleVersion: 10, ReportedRuleVersion: 10, AppliedRuleVersion: 10, PlanPhase: "applied",
			SendChan: make(chan []byte, 8), done: make(chan struct{}),
		}
		mgr.nodes[n.InstanceKey()] = n
		return n
	}

	// 1. Single-node bare handle SetNodeWeight must NOT pollute newly joining 2nd instance's weight
	out1 := mk(outDG, "out111111111", "198.51.100.31")
	if err := DefaultTelemetryService.SetNodeWeight(ctx, fmt.Sprintf("node-%d", outDG.ID), 6); err != nil {
		t.Fatal(err)
	}
	out2 := mk(outDG, "out222222222", "198.51.100.32")
	if w1, w2 := mgr.GetNodeWeightForNode(out1), mgr.GetNodeWeightForNode(out2); w1 != 6 || w2 != 1 {
		t.Fatalf("expected out1=6 out2=1 (no weight leak to new node), got %d:%d", w1, w2)
	}

	// 2. Partial failure & pending aggregation in GetRuleSyncStatus & diagnoseForwardRuleState
	in1 := mk(inDG, "in1111111111", "198.51.100.41")
	in2 := mk(inDG, "in2222222222", "198.51.100.42")
	in1.RuleResults = []protocol.RuleApplyResult{{RuleID: rule.ID, State: "running"}}
	in2.RuleResults = []protocol.RuleApplyResult{{RuleID: rule.ID, State: "failed"}}
	in2.PlanPhase = "failed"
	in2.PlanError = "application_failed"

	rs, ok := mgr.GetRuleSyncStatus(inDG.ID)
	if !ok || rs.PlanPhase != "failed" || rs.PlanError != "application_failed" {
		t.Fatalf("expected aggregated PlanPhase=failed, got %+v", rs)
	}
	if state := diagnoseForwardRuleState(rule); state != "下发异常：部分入口节点未能应用该规则" {
		t.Fatalf("unexpected partial-failure diagnose state: %q", state)
	}

	// 3. enforceQuotas detects in2 still running even when in1 is already paused
	in1.RuleResults = []protocol.RuleApplyResult{{RuleID: rule.ID, State: "paused"}}
	in2.RuleResults = []protocol.RuleApplyResult{{RuleID: rule.ID, State: "running"}}
	in2.PlanPhase = "applied"
	in2.PlanError = ""
	NewTrafficAggregator(time.Second).enforceQuotas()
	select {
	case <-in2.SendChan:
	default:
		t.Fatal("expected enforceQuotas to push pause to lagging instance in2 when in1 was already paused")
	}

	// 4. GetClientDebugConfig reports OnlineCount=2 and ConnectedNodes len=2
	dbg, err := DefaultDeviceGroupService.GetClientDebugConfig(ctx, inDG.Token)
	if err != nil || !dbg.IsOnline || dbg.OnlineCount != 2 || len(dbg.ConnectedNodes) != 2 {
		t.Fatalf("unexpected GetClientDebugConfig: %+v err=%v", dbg, err)
	}

	// 5. formatAllowTargetEntries returns entries for BOTH online instances
	entries := formatAllowTargetEntries("edge.example.com:8443", allowTargetGroupMeta{
		ConnectHost: inDG.ConnectHost, Token: inDG.Token,
	}, false)
	if len(entries) != 2 || entries[0] != "198.51.100.41/32@8443" || entries[1] != "198.51.100.42/32@8443" {
		t.Fatalf("expected 2 allow-target entries for multi-node group, got %v", entries)
	}
}

func TestIsHTTPSControlRequest_DirectAndTrustedProxy(t *testing.T) {
	orig := config.GlobalConfig.TrustedProxies
	t.Cleanup(func() { config.GlobalConfig.TrustedProxies = orig })

	// 1. Direct TLS always accepted even with empty trusted-proxies
	config.GlobalConfig.TrustedProxies = nil
	directTLS := &http.Request{TLS: &tls.ConnectionState{}, RemoteAddr: "203.0.113.5:55555", Header: http.Header{}}
	if !isHTTPSControlRequest(directTLS) {
		t.Fatal("expected direct TLS request to be accepted")
	}

	// 2. Spoofed X-Forwarded-Proto rejected when trusted-proxies is empty
	spoofed := &http.Request{RemoteAddr: "127.0.0.1:45000", Header: http.Header{"X-Forwarded-Proto": []string{"https"}}}
	if isHTTPSControlRequest(spoofed) {
		t.Fatal("expected X-Forwarded-Proto rejected when trusted-proxies is empty")
	}

	// 3. Trusted proxy (IP and CIDR) with X-Forwarded-Proto: https accepted
	config.GlobalConfig.TrustedProxies = []string{"127.0.0.1", "10.0.0.0/8"}
	if !isHTTPSControlRequest(spoofed) {
		t.Fatal("expected trusted proxy 127.0.0.1 with X-Forwarded-Proto: https accepted")
	}
	cidrReq := &http.Request{RemoteAddr: "10.1.2.3:45000", Header: http.Header{"X-Forwarded-Proto": []string{"https, http"}}}
	if !isHTTPSControlRequest(cidrReq) {
		t.Fatal("expected trusted CIDR proxy with X-Forwarded-Proto: https accepted")
	}

	// 4. Untrusted remote IP spoofing X-Forwarded-Proto rejected
	untrusted := &http.Request{RemoteAddr: "198.51.100.99:45000", Header: http.Header{"X-Forwarded-Proto": []string{"https"}}}
	if isHTTPSControlRequest(untrusted) {
		t.Fatal("expected untrusted remote IP spoofing X-Forwarded-Proto rejected")
	}

	// 5. Trusted proxy with X-Forwarded-Proto: http rejected
	plain := &http.Request{RemoteAddr: "127.0.0.1:45000", Header: http.Header{"X-Forwarded-Proto": []string{"http"}}}
	if isHTTPSControlRequest(plain) {
		t.Fatal("expected trusted proxy with X-Forwarded-Proto: http rejected")
	}
}
