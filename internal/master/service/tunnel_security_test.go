package service

import (
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
	"strings"
	"testing"
	"time"
)

func TestSecurityHandshakeRegistersAdvertisedIdentity(t *testing.T) {
	node := &ConnectedNode{}
	identity := tunnel.NewIdentity()
	if !node.captureTunnelIdentity(protocol.AuthPayload{SecurityVersion: 1, TunnelPublicKey: identity.PublicKey()}, model.DeviceGroup{Type: "out"}) || node.SecurityVersion != 1 || node.TunnelPublicKey != identity.PublicKey() || !node.isTunnelServer {
		t.Fatal("authenticated node identity was not registered")
	}
	if node.captureTunnelIdentity(protocol.AuthPayload{SecurityVersion: 1, TunnelPublicKey: "invalid"}, model.DeviceGroup{Type: "out"}) {
		t.Fatal("invalid node key accepted")
	}
}

func TestSecurityMasterScopesFallbackChainAndRevocation(t *testing.T) {
	db := trafficTestDB(t)
	if e := db.AutoMigrate(&model.ChainOutbound{}); e != nil {
		t.Fatal(e)
	}
	db.Model(&model.DeviceGroup{}).Where("id = ?", 901).Updates(map[string]interface{}{"type": "out", "fallback_group": 902})
	db.Create(&model.DeviceGroup{ID: 902, Type: "out", Token: "backup"})
	db.Model(&model.ForwardRule{}).Where("id = ?", 900).Update("config", `{"target_host":"127.0.0.1","target_port":53533,"protocol":"tcp"}`)
	alice, bob := tunnel.NewIdentity(), tunnel.NewIdentity()
	nodes := map[string]routeNode{"traffic-in": {Online: true, SecurityVersion: 1, TunnelPublicKey: alice.PublicKey()}, "traffic-out": {Online: true, SecurityVersion: 1, TunnelPublicKey: bob.PublicKey()}}
	manager := &NodeManager{startedAt: time.Now()}
	var out model.DeviceGroup
	db.First(&out, 901)
	policy, e := manager.serverTunnelPolicy(out, nodes)
	if e != nil || len(policy.Grants) != 1 || policy.Grants[0].Peer != alice.PublicKey() || policy.Grants[0].Scope != 900 {
		t.Fatal(policy, e)
	}
	var fallback model.DeviceGroup
	db.First(&fallback, 902)
	policy, e = manager.serverTunnelPolicy(fallback, nodes)
	if e != nil || len(policy.Grants) != 1 {
		t.Fatal("fallback missing scoped authorization", policy, e)
	}
	db.Model(&model.User{}).Where("id = ?", 900).Update("banned", true)
	policy, e = manager.serverTunnelPolicy(out, nodes)
	if e != nil || len(policy.Grants) != 0 {
		t.Fatal("banned user remains authorized", policy, e)
	}
	db.Model(&model.User{}).Where("id = ?", 900).Update("banned", false)
	db.Create(&model.DeviceGroup{ID: 944, Type: "chain", Token: "chain"})
	db.Create(&model.ChainOutbound{GroupID: 944, Seq: 1, ThisHop: 901, NextHop: 902})
	db.Create(&model.ChainOutbound{GroupID: 944, Seq: 2, ThisHop: 902})
	db.Model(&model.ForwardRule{}).Where("id = ?", 900).Update("device_group_out", 944)
	policy, e = manager.serverTunnelPolicy(out, nodes)
	if e != nil || len(policy.Grants) != 1 || !strings.HasSuffix(policy.Grants[0].Targets[0], ":29900") {
		t.Fatal("first hop may bypass relay scope", policy, e)
	}
	policy, e = manager.serverTunnelPolicy(fallback, nodes)
	if e != nil || len(policy.Grants) != 1 || policy.Grants[0].Scope != 109001 || policy.Grants[0].Peer != bob.PublicKey() || policy.Grants[0].Targets[0] != "127.0.0.1:53533" {
		t.Fatal("final hop scope mismatch", policy, e)
	}
	delete(nodes, "traffic-in")
	policy, e = manager.serverTunnelPolicy(out, nodes)
	if e != nil || len(policy.PendingGrants) != 1 {
		t.Fatal("startup missing identity revoked existing grants prematurely", policy, e)
	}
}
