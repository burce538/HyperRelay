package service

import "hyperrelay/pkg/protocol"

func rulesForOutboundVersion(items []protocol.RuleItem, version int) []protocol.RuleItem {
	if version >= 1 {
		return items
	}
	legacy := make([]protocol.RuleItem, 0, len(items))
	for _, item := range items {
		// Omit unsafe rules so an older node removes its existing listener.
		// Its ACK cannot satisfy the full desired set until it is upgraded.
		if item.RouteError == "" {
			legacy = append(legacy, item)
		}
	}
	return legacy
}

func rulesForPolicyVersion(items []protocol.RuleItem, version int) []protocol.RuleItem {
	if version >= 1 {
		return items
	}
	legacy := append([]protocol.RuleItem(nil), items...)
	for i := range legacy {
		rule := &legacy[i]
		if u := rule.UserLimits.SpeedLimit; u > 0 && (rule.SpeedLimit <= 0 || u < rule.SpeedLimit) {
			rule.SpeedLimit = u
		}
		if u := rule.UserLimits.ConnectionLimit; u > 0 && (rule.ConnectionLimit <= 0 || u < rule.ConnectionLimit) {
			rule.ConnectionLimit = u
		}
		if u := rule.UserLimits.IPLimit; u > 0 && (rule.IPLimit <= 0 || u < rule.IPLimit) {
			rule.IPLimit = u
		}
	}
	return legacy
}
