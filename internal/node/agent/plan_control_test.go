package agent

import (
	"encoding/json"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"hyperrelay/pkg/protocol"
	"strings"
	"testing"
	"time"
)

const rf06Session = "0123456789abcdef0123456789abcdef"

func TestRF06PlanSessionReplayAndRollingCompatibility(t *testing.T) {
	modern, err := newPlanControlSession(protocol.AuthRespPayload{PlanVersion: 1, PlanSession: rf06Session, PlanCapabilities: protocol.PlanCapabilities()}, "boot")
	if err != nil {
		t.Fatal(err)
	}
	p := protocol.RuleSyncPayload{Version: 9, Rules: []protocol.RuleItem{{ID: 1, Paused: true}}}
	protocol.SealPlan(&p, rf06Session, "boot")
	if ok, err := modern.admit(p); !ok || err != nil {
		t.Fatal(err)
	}
	changed := p
	changed.Rules = []protocol.RuleItem{{ID: 1}}
	protocol.SealPlan(&changed, rf06Session, "boot")
	if _, err := modern.admit(changed); err == nil {
		t.Fatal("same version different content accepted")
	}
	p.Version = 8
	protocol.SealPlan(&p, rf06Session, "boot")
	if ok, err := modern.admit(p); ok || err != nil {
		t.Fatal("stale plan not ignored")
	}
	newSession, _ := newPlanControlSession(protocol.AuthRespPayload{PlanVersion: 1, PlanSession: rf06Session, PlanCapabilities: protocol.PlanCapabilities()}, "boot")
	p.Version = 1
	protocol.SealPlan(&p, rf06Session, "boot")
	if ok, err := newSession.admit(p); !ok || err != nil {
		t.Fatal("reconnected Master version restart rejected", err)
	}
	legacy, err := newPlanControlSession(protocol.AuthRespPayload{}, "boot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.admit(p); err == nil {
		t.Fatal("legacy session accepted unnegotiated new format")
	}
	p.Plan = nil
	if ok, err := legacy.admit(p); !ok || err != nil {
		t.Fatal("new Node cannot read RF05 Master", err)
	}
}

func TestRF06ModernVersionBurstAndDeleteReleasesCurrentIndexes(t *testing.T) {
	pm := NewPortManager()
	a, conn, acks := planControlFixture(t, pm, func() {}, true)
	port := policyFreePort(t)
	for version := uint64(1); version <= 32; version++ {
		p := protocol.RuleSyncPayload{Version: version, Rules: []protocol.RuleItem{{ID: uint(version), ListenPort: port, Paused: true}}}
		if err := protocol.SealPlan(&p, rf06Session, a.bootID); err != nil {
			t.Fatal(err)
		}
		if err := conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeRuleSync, Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
	p := protocol.RuleSyncPayload{Version: 33}
	protocol.SealPlan(&p, rf06Session, a.bootID)
	if err := conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeRuleSync, Payload: p}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ack := <-acks:
			if ack.Version == 33 && ack.Plan != nil && ack.Plan.Phase == "applied" {
				goto applied
			}
		case <-deadline:
			t.Fatal("latest deletion did not apply")
		}
	}
applied:
	a.ruleControl.mu.Lock()
	empty := len(a.ruleControl.received) == 0 && len(a.ruleControl.forced) == 0 && len(a.ruleControl.latest.rules) == 0
	a.ruleControl.mu.Unlock()
	pm.mu.RLock()
	rules := len(pm.rules)
	pm.mu.RUnlock()
	if !empty || rules != 0 {
		t.Fatal("burst retained historical rule indexes")
	}
}

func TestRF06OversizedControlFrameStopsBeforeApplication(t *testing.T) {
	result := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var auth protocol.Message
		if err := conn.ReadJSON(&auth); err != nil {
			return
		}
		if err := conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeAuthResp, Payload: protocol.AuthRespPayload{Success: true, TrafficVersion: 1}}); err != nil {
			return
		}
		_ = conn.WriteMessage(websocket.TextMessage, []byte(strings.Repeat("x", protocol.MaxControlBytes+1)))
		_, _, err = conn.ReadMessage()
		result <- err
	}))
	defer server.Close()
	a := NewAgent(NodeConfig{StateDir: t.TempDir(), TrustPrivateNetwork: true, MasterURL: server.URL, Token: "fixture"})
	defer a.Stop()
	err := a.connectAndRun()
	if err == nil || !strings.Contains(err.Error(), "read limit") {
		t.Fatal("oversized frame was not bounded before decode", err)
	}
	select {
	case <-result:
	case <-time.After(time.Second):
		t.Fatal("oversized control connection did not close")
	}
	a.ruleControl.mu.Lock()
	untouched := a.ruleControl.latest == nil
	a.ruleControl.mu.Unlock()
	if !untouched {
		t.Fatal("oversized control frame reached application")
	}
}

func TestRF06AllFailedReceiptFitsControlFrame(t *testing.T) {
	results := make([]protocol.RuleApplyResult, protocol.MaxNodeRules)
	for i := range results {
		results[i] = protocol.RuleApplyResult{RuleID: uint(i + 1), State: "failed", Error: strings.Repeat("<>&\\\"\n", 200), RolledBack: true, ActivePort: 65535}
	}
	bounded := boundedPlanResults(results)
	data, err := json.Marshal(protocol.Message{Type: protocol.MsgTypeRuleSyncAck, Payload: protocol.RuleSyncAckPayload{Version: 1, Results: bounded}})
	if err != nil || len(data) > protocol.MaxControlBytes {
		t.Fatal("all-failed maximum receipt exceeds frame limit", err)
	}
	if len(results[0].Error) < 256 {
		t.Fatal("result bounding mutated caller-owned diagnostic")
	}
}

func TestRF06LiveControlPreparationRejectPartialFailureAndRecovery(t *testing.T) {
	pm := NewPortManager()
	a, conn, acks := planControlFixture(t, pm, func() {}, true)
	send := func(version uint64, items []protocol.RuleItem, mutate func(*protocol.RuleSyncPayload)) {
		p := protocol.RuleSyncPayload{Version: version, Rules: items}
		if err := protocol.SealPlan(&p, rf06Session, a.bootID); err != nil {
			t.Fatal(err)
		}
		if mutate != nil {
			mutate(&p)
		}
		if err := conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeRuleSync, Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(version uint64, phase string) protocol.RuleSyncAckPayload {
		end := time.After(2 * time.Second)
		for {
			select {
			case ack := <-acks:
				if ack.Version == version && ack.Plan != nil && ack.Plan.Phase == phase {
					return ack
				}
			case <-end:
				t.Fatalf("no %s receipt for %d", phase, version)
				return protocol.RuleSyncAckPayload{}
			}
		}
	}
	item := protocol.RuleItem{ID: 1, Paused: true, ListenPort: policyFreePort(t)}
	send(1, []protocol.RuleItem{item}, nil)
	wait(1, "prepared")
	wait(1, "applied")
	send(2, []protocol.RuleItem{item}, func(p *protocol.RuleSyncPayload) { p.Rules[0].Paused = false })
	if ack := wait(2, "rejected"); ack.Plan.ErrorCode != "plan_digest_mismatch" {
		t.Fatal("wrong rejection")
	}
	pm.mu.RLock()
	paused := pm.rules[1].item.Paused
	pm.mu.RUnlock()
	if !paused {
		t.Fatal("rejected plan changed listener")
	}
	bad := protocol.RuleItem{ID: 2, ListenPort: -1, Protocol: "tcp", TargetHost: "127.0.0.1", TargetPort: 1}
	send(3, []protocol.RuleItem{item, bad}, nil)
	wait(3, "prepared")
	failure := wait(3, "failed")
	if len(failure.Results) != 2 {
		t.Fatal("partial results lost")
	}
	send(4, []protocol.RuleItem{item}, nil)
	wait(4, "prepared")
	wait(4, "applied")
}
