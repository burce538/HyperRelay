package agent

import (
	"context"

	"hyperrelay/pkg/protocol"
)

const ruleApplyWorkers = 8

type listenerKey struct {
	port    int
	network string
}

func ruleListeners(item protocol.RuleItem) []listenerKey {
	if item.Paused {
		return nil
	}
	switch item.Protocol {
	case "", "tcp":
		return []listenerKey{{item.ListenPort, "tcp"}}
	case "udp":
		return []listenerKey{{item.ListenPort, "udp"}}
	case "all":
		return []listenerKey{{item.ListenPort, "tcp"}, {item.ListenPort, "udp"}}
	}
	return nil
}

// Synchronous compatibility entry; the same coordinator also accepts streamed
// desired-state updates from the Agent without waiting for prior retirements.
func (pm *PortManager) SyncRules(items []protocol.RuleItem) []protocol.RuleApplyResult {
	return pm.syncRulesContext(context.Background(), items, nil)
}
func (pm *PortManager) syncRulesContext(ctx context.Context, items []protocol.RuleItem, restart map[uint]bool) []protocol.RuleApplyResult {
	stamps := make(map[uint]uint64, len(restart))
	pm.mu.RLock()
	for id := range restart {
		stamp := uint64(1)
		if r := pm.rules[id]; r != nil {
			stamp = r.barrier + 1
		}
		stamps[id] = stamp
	}
	pm.mu.RUnlock()
	plan := &rulePlan{ctx: ctx, items: items, restart: stamps}
	return newRuleReconciler(pm, context.Background(), pm.buildStagedRule).run(plan)
}
