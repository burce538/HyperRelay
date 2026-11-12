package service

import (
	"encoding/json"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"strings"
	"testing"
)

func TestOutboundReadinessNetworkAndPrivateStatus(t *testing.T) {
	group := model.DeviceGroup{Config: `{"outbound_type":"http","outbound_config":"http://user:secret@127.0.0.1:8080"}`}
	policy := deviceOutboundPolicy(group)
	peer := routeNode{Online: true, BootID: "boot", OutboundVersion: 1}
	if _, e := outboundRouteEpoch(group, peer, false, "tcp"); e == nil {
		t.Fatal("unacknowledged policy routed")
	}
	peer.Outbound = protocol.OutboundStatus{Generation: 2, Fingerprint: policy.Fingerprint()}
	if epoch, e := outboundRouteEpoch(group, peer, false, "tcp"); e != nil || epoch != "boot:2" {
		t.Fatal(epoch, e)
	}
	if _, e := outboundRouteEpoch(group, peer, false, "udp"); e == nil {
		t.Fatal("HTTP UDP accepted")
	}
	if _, e := outboundRouteEpoch(group, peer, true, "udp"); e != nil {
		t.Fatal("managed relay should not apply intermediate final proxy", e)
	}
	peer.OutboundVersion = 0
	if _, e := outboundRouteEpoch(group, peer, false, "tcp"); e == nil {
		t.Fatal("legacy egress ignored required proxy")
	}
	node := &ConnectedNode{ID: 20, Online: true, Token: "test", OutboundVersion: 1, Outbound: peer.Outbound}
	manager := &NodeManager{nodes: map[string]*ConnectedNode{"test": node}}
	status, _ := manager.GetRuleSyncStatus(20)
	encoded, _ := json.Marshal(status)
	if strings.Contains(string(encoded), policy.Fingerprint()) || strings.Contains(string(encoded), "secret") {
		t.Fatal("public runtime status exposes private configuration")
	}
	for _, raw := range []string{`[]`, `null`, `{"outbound_type":12}`, `{"outbound_config":{}}`, `{broken`} {
		group.Config = raw
		if _, e := outboundRouteEpoch(group, peer, false, "tcp"); e == nil {
			t.Fatal("malformed configuration fell back to direct", raw)
		}
	}
}

func TestOutboundTunnelAddressIPv6AndInvalid(t *testing.T) {
	for input, want := range map[string]string{"192.0.2.1": "192.0.2.1:28888", "::1": "[::1]:28888", "[::1]": "[::1]:28888", "[::1]:123": "[::1]:123", "host.test:123": "host.test:123"} {
		got, e := tunnelAddress(input, "")
		if e != nil || got != want {
			t.Fatal(input, got, e)
		}
	}
	for _, input := range []string{"http://host:12", "host:0", "host:65536", "host:abc", "host bad", ""} {
		if _, e := tunnelAddress(input, ""); e == nil {
			t.Fatal("invalid tunnel accepted", input)
		}
	}
}

func TestOutboundLegacyUnsafeRuleRemoved(t *testing.T) {
	rules := []protocol.RuleItem{{ID: 1}, {ID: 2, RouteError: "egress invalid"}}
	legacy := rulesForOutboundVersion(rules, 0)
	if len(legacy) != 1 || legacy[0].ID != 1 || len(rules) != 2 {
		t.Fatal("legacy unsafe route survived")
	}
}

func TestOutboundACKRequiresMatchingConfiguration(t *testing.T) {
	node := &ConnectedNode{ID: 20, Token: "test", Online: true, OutboundVersion: 1, DesiredRuleVersion: 2, expectedOutboundFingerprint: "desired", expectedRuleIDs: map[uint]bool{}}
	manager := &NodeManager{nodes: map[string]*ConnectedNode{"test": node}}
	ack := protocol.RuleSyncAckPayload{Version: 2, OutboundStatus: &protocol.OutboundStatus{Generation: 1, Fingerprint: "stale"}}
	manager.acceptRuleAck(node, ack)
	if node.AppliedRuleVersion != 0 {
		t.Fatal("stale outbound config marked applied")
	}
	ack.OutboundStatus.Fingerprint = "desired"
	manager.acceptRuleAck(node, ack)
	if node.AppliedRuleVersion != 2 {
		t.Fatal("matching outbound config not applied")
	}
}
