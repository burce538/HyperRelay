package agent

import (
	"fmt"
	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/protocol"
)

type userPolicyEntry struct {
	limits protocol.PolicyLimits
	policy *forwarder.RulePolicy
}

func userPolicyConfigs(rules []protocol.RuleItem) (map[int64]protocol.PolicyLimits, error) {
	configs := make(map[int64]protocol.PolicyLimits)
	for _, rule := range rules {
		if rule.UserID <= 0 {
			continue
		}
		if previous, ok := configs[rule.UserID]; ok && previous != rule.UserLimits {
			return nil, fmt.Errorf("inconsistent shared user policy")
		}
		configs[rule.UserID] = rule.UserLimits
	}
	return configs, nil
}

// Caller holds pm.mu; retirement barriers are enforced by the rule scheduler.
func (pm *PortManager) prepareUserPolicies(configs map[int64]protocol.PolicyLimits) map[int64]bool {
	changed := make(map[int64]bool)
	for uid, entry := range pm.userPolicies {
		if limits, wanted := configs[uid]; !wanted || entry.limits != limits {
			changed[uid] = true
			delete(pm.userPolicies, uid)
		}
	}
	for uid, limits := range configs {
		if _, ok := pm.userPolicies[uid]; !ok {
			pm.userPolicies[uid] = userPolicyEntry{limits, forwarder.NewUserPolicy(limits.ConnectionLimit, limits.IPLimit, limits.SpeedLimit, pm.userUDPBufferBytes)}
		}
	}
	return changed
}
