package service

import (
	"hyperrelay/pkg/protocol"
	"testing"
)

func TestRuleAcknowledgementsMatchDesiredGeneration(t *testing.T) {
	node := &ConnectedNode{ID: 10, Token: "test-only", Online: true, DesiredRuleVersion: 2, expectedRuleIDs: map[uint]bool{1: true, 2: true}}
	m := &NodeManager{nodes: map[string]*ConnectedNode{node.Token: node}}
	ack := protocol.RuleSyncAckPayload{Version: 2, Results: []protocol.RuleApplyResult{{RuleID: 1, State: "running", ActivePort: 1234}, {RuleID: 2, State: "paused"}}}
	if !m.acceptRuleAck(node, ack) || node.AppliedRuleVersion != 2 {
		t.Fatal("valid acknowledgement was not applied")
	}
	node.DesiredRuleVersion = 3
	ack.Version = 2
	if m.acceptRuleAck(node, ack) {
		t.Fatal("stale acknowledgement accepted")
	}
	ack.Version = 3
	ack.Results[1] = protocol.RuleApplyResult{RuleID: 2, State: "failed", ActivePort: 4567, RolledBack: true}
	if !m.acceptRuleAck(node, ack) || node.AppliedRuleVersion != 2 || node.ReportedRuleVersion != 3 {
		t.Fatal("failed apply was reported as complete")
	}
	status, ok := m.GetRuleSyncStatus(10)
	if !ok || status.DesiredVersion != 3 || status.AppliedVersion != 2 || status.Results[1].State != "failed" {
		t.Fatal("runtime status does not preserve failure")
	}
	ack.Results = ack.Results[:1]
	if m.acceptRuleAck(node, ack) {
		t.Fatal("incomplete acknowledgement accepted")
	}
	ack.Results = append(ack.Results, ack.Results[0])
	if m.acceptRuleAck(node, ack) {
		t.Fatal("duplicate rule acknowledgement accepted")
	}
	other := &ConnectedNode{Token: node.Token, DesiredRuleVersion: 3}
	if m.acceptRuleAck(other, ack) {
		t.Fatal("old connection generation accepted")
	}
}
