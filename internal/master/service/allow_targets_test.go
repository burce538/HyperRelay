package service

import (
	"context"
	"testing"

	"hyperrelay/internal/master/model"
)

func TestComputeDeviceGroupAllowTargets(t *testing.T) {
	db := setupDeviceGroupTestDB(t)
	ctx := context.Background()

	admin := &model.User{Username: "admin_at", Admin: true, GroupID: 1}
	userA := &model.User{Username: "usera_at", Admin: false, GroupID: 1}
	userB := &model.User{Username: "userb_at", Admin: false, GroupID: 1}
	db.Create(admin)
	db.Create(userA)
	db.Create(userB)

	inDG := &model.DeviceGroup{Name: "In", Type: model.DGTypeInbound, Token: "tok-in", ConnectHost: "23.27.48.198"}
	outFallback := &model.DeviceGroup{Name: "OutFallback", Type: model.DGTypeOutboundBySite, Token: "tok-fb", ConnectHost: "198.51.100.2"}
	db.Create(inDG)
	db.Create(outFallback)

	outSite := &model.DeviceGroup{Name: "OutSite", Type: model.DGTypeOutboundBySite, Token: "tok-out", ConnectHost: "61.15.36.73", FallbackGroup: int64(outFallback.ID)}
	outTunnel := &model.DeviceGroup{Name: "UserATunnel", Type: model.DGTypeOutboundByUser, UID: int64(userA.ID), Token: "tok-tun", ConnectHost: "203.0.113.10"}
	chainMid := &model.DeviceGroup{Name: "ChainMid", Type: model.DGTypeOutboundBySite, Token: "tok-mid", ConnectHost: "198.51.100.20"}
	chainEnd := &model.DeviceGroup{Name: "ChainEnd", Type: model.DGTypeOutboundBySite, Token: "tok-end", ConnectHost: "198.51.100.21"}
	chainDG := &model.DeviceGroup{Name: "Chain", Type: model.DGTypeChainOutbound, Token: "tok-chain"}
	agentDG := &model.DeviceGroup{Name: "Agent", Type: model.DGTypeAgentOnly, Token: "tok-agent"}
	db.Create(outSite)
	db.Create(outTunnel)
	db.Create(chainMid)
	db.Create(chainEnd)
	db.Create(chainDG)
	db.Create(agentDG)

	db.Create(&model.ChainOutbound{GroupID: chainDG.ID, Seq: 1, ThisHop: int(chainMid.ID), NextHop: int(chainEnd.ID)})
	db.Create(&model.ChainOutbound{GroupID: chainDG.ID, Seq: 2, ThisHop: int(chainEnd.ID), NextHop: 0})

	// 1. User rule via site outbound: public IPv4 + IPv6 allowed; loopback, link-local, and private IP excluded.
	db.Create(&model.ForwardRule{
		Name:           "user-site-rule",
		UID:            int64(userA.ID),
		ListenPort:     10000,
		DeviceGroupIn:  int64(inDG.ID),
		DeviceGroupOut: int64(outSite.ID),
		Config:         `{"dest":["61.15.36.73:1445","[2001:db8::1]:8443","127.0.0.1:1445","169.254.169.254:80","192.168.1.50:3306"]}`,
	})
	// 2. Admin rule via site outbound with duplicate + private backend IP.
	db.Create(&model.ForwardRule{
		Name:           "admin-site-rule",
		UID:            int64(admin.ID),
		ListenPort:     10001,
		DeviceGroupIn:  int64(inDG.ID),
		DeviceGroupOut: int64(outSite.ID),
		Config:         `{"dest":["61.15.36.73:1445","10.0.0.8:9000"]}`,
	})
	// 3. Direct rule on inbound node (DeviceGroupOut == 0).
	db.Create(&model.ForwardRule{
		Name:           "direct-in-rule",
		UID:            int64(userA.ID),
		ListenPort:     10002,
		DeviceGroupIn:  int64(inDG.ID),
		DeviceGroupOut: 0,
		Config:         `{"dest":["23.27.48.198:7777"]}`,
	})
	// 4. Owner rule via single-tunnel node (owner private IP allowed).
	db.Create(&model.ForwardRule{
		Name:           "tunnel-owner-rule",
		UID:            int64(userA.ID),
		ListenPort:     10003,
		DeviceGroupIn:  int64(inDG.ID),
		DeviceGroupOut: int64(outTunnel.ID),
		Config:         `{"dest":["203.0.113.10:1445","172.16.0.9:8080"]}`,
	})
	// 5. Chain rule: targets attach only to terminal hop (chainEnd), not chainMid or chainDG.
	db.Create(&model.ForwardRule{
		Name:           "chain-rule",
		UID:            int64(admin.ID),
		ListenPort:     10004,
		DeviceGroupIn:  int64(inDG.ID),
		DeviceGroupOut: int64(chainDG.ID),
		Config:         `{"dest":["198.51.100.21:443"]}`,
	})

	adminList, err := DefaultDeviceGroupService.ListDeviceGroups(ctx, DeviceGroupListOption{
		CurrentUser: admin,
		IsUserQuery: false,
	})
	if err != nil {
		t.Fatalf("ListDeviceGroups admin failed: %v", err)
	}
	byID := make(map[uint]DeviceGroupItem, len(adminList))
	for _, item := range adminList {
		byID[item.ID] = item
	}

	if got := byID[outSite.ID].AllowTargets; got != "10.0.0.8/32@9000,2001:db8::1/128@8443,61.15.36.73/32@1445" {
		t.Fatalf("unexpected outSite allow_targets: %q", got)
	}
	if got := byID[outFallback.ID].AllowTargets; got != "10.0.0.8/32@9000,2001:db8::1/128@8443,61.15.36.73/32@1445" {
		t.Fatalf("unexpected outFallback allow_targets: %q", got)
	}
	if got := byID[inDG.ID].AllowTargets; got != "23.27.48.198/32@7777" {
		t.Fatalf("unexpected inDG allow_targets: %q", got)
	}
	if got := byID[outTunnel.ID].AllowTargets; got != "172.16.0.9/32@8080,203.0.113.10/32@1445" {
		t.Fatalf("unexpected outTunnel allow_targets: %q", got)
	}
	if got := byID[chainMid.ID].AllowTargets; got != "" {
		t.Fatalf("expected empty allow_targets on intermediate chain hop, got %q", got)
	}
	if got := byID[chainEnd.ID].AllowTargets; got != "198.51.100.21/32@443" {
		t.Fatalf("unexpected chainEnd allow_targets: %q", got)
	}
	if got := byID[chainDG.ID].AllowTargets; got != "" {
		t.Fatalf("expected empty allow_targets on virtual chain group, got %q", got)
	}
	if got := byID[agentDG.ID].AllowTargets; got != "" {
		t.Fatalf("expected empty allow_targets on agent-only group, got %q", got)
	}

	// Non-admin user A sees allow_targets for their own single tunnel, never for shared site nodes.
	userAList, err := DefaultDeviceGroupService.ListDeviceGroups(ctx, DeviceGroupListOption{
		CurrentUser: userA,
		IsUserQuery: true,
	})
	if err != nil {
		t.Fatalf("ListDeviceGroups userA failed: %v", err)
	}
	userAByID := make(map[uint]DeviceGroupItem, len(userAList))
	for _, item := range userAList {
		userAByID[item.ID] = item
	}
	if userAByID[outSite.ID].AllowTargets != "" || userAByID[inDG.ID].AllowTargets != "" {
		t.Fatalf("expected shared groups to hide allow_targets from regular users, got out=%q in=%q",
			userAByID[outSite.ID].AllowTargets, userAByID[inDG.ID].AllowTargets)
	}
	if userAByID[outTunnel.ID].AllowTargets != "172.16.0.9/32@8080,203.0.113.10/32@1445" {
		t.Fatalf("expected owner to receive single-tunnel allow_targets, got %q", userAByID[outTunnel.ID].AllowTargets)
	}
	// User B cannot see User A's single tunnel at all.
	userBList, err := DefaultDeviceGroupService.ListDeviceGroups(ctx, DeviceGroupListOption{
		CurrentUser: userB,
		IsUserQuery: true,
	})
	if err != nil {
		t.Fatalf("ListDeviceGroups userB failed: %v", err)
	}
	for _, item := range userBList {
		if item.ID == outTunnel.ID || item.AllowTargets != "" {
			t.Fatalf("unexpected visibility or allow_targets for user B: %+v", item)
		}
	}
}
