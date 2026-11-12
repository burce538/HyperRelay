package agent

import (
	"testing"

	"hyperrelay/pkg/protocol"
)

func TestRF02ExistingRuleUpdateBypassesSlowPeer(t *testing.T) {
	pm, first, entered, unblock := rf02BlockedRule(t)
	second := first
	second.ID, second.ListenPort = 2, policyFreePort(t)
	for _, r := range pm.SyncRules([]protocol.RuleItem{first, second}) {
		if r.State != "running" {
			t.Fatal(r)
		}
	}
	first.Paused = true
	second.ListenPort = policyFreePort(t)
	done := make(chan []protocol.RuleApplyResult, 1)
	go func() { done <- pm.SyncRules([]protocol.RuleItem{first, second}) }()
	rf02WaitEntered(t, entered)
	rf02WaitListener(t, second.ListenPort)
	select {
	case <-done:
		t.Fatal("slow peer was incorrectly acknowledged complete")
	default:
	}
	unblock()
	results := <-done
	if results[0].State != "paused" || results[1].State != "running" {
		t.Fatal(results)
	}
}
