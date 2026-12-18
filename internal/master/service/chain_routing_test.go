package service

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
)

// Exercise the serialized rule payload and compare it with the receiving
// server's authorization, rather than testing a separate routing helper.
func TestChainRoutingTargetsAndAuthorization(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		hops  int
		proto string
		proxy bool
	}{
		{"single_tcp", 1, "tcp", false},
		{"single_udp", 1, "udp", false},
		{"single_udp_tcp_only_proxy", 1, "udp", true},
		{"two_tcp", 2, "tcp", false},
		{"two_udp", 2, "udp", false},
		{"three_tcp", 3, "tcp", false},
		{"three_udp", 3, "udp", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			db := trafficTestDB(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(db.AutoMigrate(&model.ChainOutbound{}))
			must(db.Model(&model.DeviceGroup{}).Where("id = ?", 900).Update("type", "in").Error)
			must(db.Model(&model.DeviceGroup{}).Where("id = ?", 901).Update("type", "out").Error)
			must(db.Create(&model.DeviceGroup{ID: 902, Type: "out", Token: "chain-second"}).Error)
			must(db.Create(&model.DeviceGroup{ID: 903, Type: "out", Token: "chain-third"}).Error)
			must(db.Create(&model.DeviceGroup{ID: 944, Type: "chain", Token: "chain"}).Error)
			targets := []string{"127.0.0.1:53533", "127.0.0.1:53535"}
			config, err := json.Marshal(model.ForwardRuleConfig{Targets: targets, DestPolicy: "round", Protocol: scenario.proto})
			must(err)
			must(db.Model(&model.ForwardRule{}).Where("id = ?", 900).Updates(map[string]interface{}{"device_group_out": 944, "config": string(config)}).Error)
			for hop := 1; hop <= scenario.hops; hop++ {
				next := 0
				if hop < scenario.hops {
					next = 901 + hop
				}
				must(db.Create(&model.ChainOutbound{GroupID: 944, Seq: hop, ThisHop: 900 + hop, NextHop: next}).Error)
			}
			if scenario.proxy {
				must(db.Model(&model.DeviceGroup{}).Where("id = ?", 901).Update("config", `{"outbound_type":"http","outbound_config":"http://127.0.0.1:53540"}`).Error)
			}
			manager := &NodeManager{startedAt: time.Now().Add(-time.Minute), nodes: make(map[string]*ConnectedNode)}
			for _, id := range []uint{900, 901, 902, 903} {
				var group model.DeviceGroup
				must(db.First(&group, id).Error)
				manager.nodes[group.Token] = &ConnectedNode{ID: id, Token: group.Token, Online: true, LastSeen: time.Now(),
					RemoteIP: "127.0.0.1:28888", BootID: "test-boot", PolicyVersion: 1, OutboundVersion: 1, SecurityVersion: 1,
					TunnelPublicKey: tunnel.NewIdentity().PublicKey(), SendChan: make(chan []byte, 8),
					Outbound: protocol.OutboundStatus{Generation: 1, Fingerprint: deviceOutboundPolicy(group).Fingerprint()}}
			}
			// Check every sender: the root, then each generated intermediate relay.
			for sender := 0; sender < scenario.hops; sender++ {
				id := uint(900 + sender)
				var group model.DeviceGroup
				must(db.First(&group, id).Error)
				manager.PushRulesForDeviceGroup(id)
				var message struct {
					Payload protocol.RuleSyncPayload `json:"payload"`
				}
				select {
				case data := <-manager.nodes[group.Token].SendChan:
					must(json.Unmarshal(data, &message))
				default:
					t.Fatal("rule sync not published")
				}
				if len(message.Payload.Rules) != 1 {
					t.Fatalf("unexpected rules: %+v", message.Payload.Rules)
				}
				item := message.Payload.Rules[0]
				if scenario.proxy {
					if item.RouteError != "egress proxy does not support rule network" {
						t.Fatalf("terminal proxy capability was bypassed: %+v", item)
					}
					continue
				}
				wantTargets := targets
				wantEpoch := "test-boot:1"
				if sender < scenario.hops-1 {
					wantTargets = []string{"127.0.0.1:29900"}
					wantEpoch = "test-boot:relay"
				}
				if item.RouteError != "" || !reflect.DeepEqual(item.Targets, wantTargets) || item.DestPolicy != "round" || item.TunnelEpoch != wantEpoch || item.Relay != (sender > 0) {
					t.Fatalf("sender %d: unexpected route: %+v; want targets %v epoch %s", sender, item, wantTargets, wantEpoch)
				}
				var receiver model.DeviceGroup
				must(db.First(&receiver, 901+sender).Error)
				policy, err := manager.serverTunnelPolicyForNode(receiver, receiver.Token, manager.routeSnapshot())
				must(err)
				if len(policy.Grants) != 1 || policy.Grants[0].Scope != item.ID || !reflect.DeepEqual(policy.Grants[0].Targets, item.Targets) || policy.Grants[0].Peer != manager.nodes[group.Token].TunnelPublicKey || item.TunnelPeerKey != manager.nodes[receiver.Token].TunnelPublicKey {
					t.Fatalf("sender %d routing and authorization differ: route=%+v policy=%+v", sender, item, policy)
				}
			}
		})
	}
}
