package service

import (
	"encoding/json"
	"hyperrelay/pkg/protocol"
	"strings"
	"testing"
)

func TestPlanAuthenticatedCapabilityNegotiation(t *testing.T) {
	auth := protocol.AuthPayload{PlanVersion: 1, PlanCapabilities: protocol.PlanCapabilities(), SecurityVersion: 1, PolicyVersion: 1, OutboundVersion: 1, BootID: strings.Repeat("a", 32)}
	n, other := &ConnectedNode{}, &ConnectedNode{}
	if !n.negotiatePlan(auth) || !other.negotiatePlan(auth) || n.PlanSession == other.PlanSession || len(n.PlanSession) != 32 {
		t.Fatal("connection binding not unique")
	}
	for _, bad := range []protocol.AuthPayload{{PlanVersion: 2}, {PlanVersion: 1}, {PlanCapabilities: protocol.PlanCapabilities()}} {
		if (&ConnectedNode{}).negotiatePlan(bad) {
			t.Fatal("unsupported profile silently downgraded")
		}
	}
	if !(&ConnectedNode{}).negotiatePlan(protocol.AuthPayload{}) {
		t.Fatal("RF05 compatibility missing")
	}
	p := &compiledRulePlan{rules: []protocol.RuleItem{{ID: 1, Paused: true}}}
	n.BootID = auth.BootID
	b, err := p.wirePayload(2, n)
	if err != nil {
		t.Fatal(err)
	}
	var message struct {
		Payload protocol.RuleSyncPayload `json:"payload"`
	}
	if err = json.Unmarshal(b, &message); err != nil {
		t.Fatal(err)
	}
	if err = protocol.ValidatePlan(message.Payload, n.PlanSession, n.BootID); err != nil {
		t.Fatal(err)
	}
}

func TestPlanReceiptsRequireCurrentSessionDigestAndFinalResults(t *testing.T) {
	n := &ConnectedNode{Token: "node", ID: 1, Online: true, PlanVersion: 1, PlanSession: "session", expectedPlanDigest: "digest", DesiredRuleVersion: 3, AppliedRuleVersion: 2, expectedRuleIDs: map[uint]bool{1: true, 2: true}}
	m := &NodeManager{nodes: map[string]*ConnectedNode{"node": n}}
	ack := protocol.RuleSyncAckPayload{Version: 3, Plan: &protocol.PlanReceipt{Session: "session", Digest: "digest", Phase: "prepared"}}
	if !m.acceptRuleAck(n, ack) || n.PreparedRuleVersion != 3 || n.AppliedRuleVersion != 2 || n.ReportedRuleVersion != 0 {
		t.Fatal("preparation was misreported as applied")
	}
	ack.Plan.Phase = "applied"
	ack.Results = []protocol.RuleApplyResult{{RuleID: 1, State: "running"}, {RuleID: 2, State: "failed"}}
	if !m.acceptRuleAck(n, ack) || n.AppliedRuleVersion != 2 || n.PlanPhase != "failed" {
		t.Fatal("partial failure marked applied")
	}
	ack.Results[1].State = "paused"
	for _, field := range []string{"session", "digest"} {
		bad := *ack.Plan
		if field == "session" {
			bad.Session = "old"
		} else {
			bad.Digest = "old"
		}
		candidate := ack
		candidate.Plan = &bad
		if m.acceptRuleAck(n, candidate) {
			t.Fatal("stale identity accepted")
		}
	}
	legacy := ack
	legacy.Plan = nil
	if m.acceptRuleAck(n, legacy) {
		t.Fatal("missing receipt accepted after negotiation")
	}
	if !m.acceptRuleAck(n, ack) || n.AppliedRuleVersion != 3 {
		t.Fatal("valid final receipt not accepted")
	}
	ack.Plan.Phase = "prepared"
	ack.Results = nil
	if !m.acceptRuleAck(n, ack) || n.PlanPhase != "applied" {
		t.Fatal("late preparation regressed final status")
	}
	n.DesiredRuleVersion = 4
	n.expectedPlanDigest = "next"
	ack.Version = 4
	ack.Plan.Digest = "next"
	ack.Plan.Phase = "rejected"
	ack.Plan.ErrorCode = "unsupported_required_capability"
	if !m.acceptRuleAck(n, ack) || n.AppliedRuleVersion != 3 || n.ReportedRuleVersion != 4 || n.PlanPhase != "rejected" {
		t.Fatal("mandatory rejection not reported separately")
	}
	encoded, _ := json.Marshal(func() RuleSyncStatus { s, _ := m.GetRuleSyncStatus(1); return s }())
	if strings.Contains(string(encoded), "next") || strings.Contains(string(encoded), "session") {
		t.Fatal("status exposed private plan binding/digest")
	}
}
