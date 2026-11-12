package service

import (
	"hyperrelay/pkg/protocol"
	"testing"
)

func TestLegacyNodeDoesNotLoseUserCapsDuringRollingUpgrade(t *testing.T) {
	items := []protocol.RuleItem{{ID: 1, SpeedLimit: 500000, UserID: 4, UserLimits: protocol.PolicyLimits{SpeedLimit: 125000, IPLimit: 1, ConnectionLimit: 2}}}
	legacy := rulesForPolicyVersion(items, 0)
	if legacy[0].SpeedLimit != 125000 || legacy[0].IPLimit != 1 || legacy[0].ConnectionLimit != 2 {
		t.Fatal("legacy rule did not receive safe per-rule caps")
	}
	if items[0].SpeedLimit != 500000 || items[0].ConnectionLimit != 0 {
		t.Fatal("compatibility path mutated the current-node configuration")
	}
	current := rulesForPolicyVersion(items, 1)
	if current[0].SpeedLimit != 500000 || current[0].UserLimits.SpeedLimit != 125000 {
		t.Fatal("current node lost rule/user hierarchy")
	}
}
