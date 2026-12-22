package agent

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"time"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/protocol"

	"github.com/gorilla/websocket"
)

type ruleApplication struct {
	receivedAt      time.Time
	ctx             context.Context
	conn            *websocket.Conn
	version, serial uint64
	rules           []protocol.RuleItem
	receipt         *protocol.PlanReceipt
}

// One worker belongs to the Agent, across reconnects. The mailbox retains at
// most one pending snapshot; superseded revocations remain as restart barriers.
type ruleControl struct {
	agent                    *Agent
	mu                       sync.Mutex
	pending, current, latest *ruleApplication
	received                 map[uint]protocol.RuleItem
	forced                   map[uint]uint64
	serial                   uint64
	connection               *websocket.Conn
	highest                  uint64
	wake                     chan struct{}
	done                     chan struct{}
}

func newRuleControl(a *Agent) *ruleControl {
	c := &ruleControl{agent: a, forced: make(map[uint]uint64), wake: make(chan struct{}, 1), done: make(chan struct{})}
	go c.run()
	return c
}

func sameRuleOperation(a, b protocol.RuleItem) bool {
	a.Name, b.Name = "", ""
	return reflect.DeepEqual(normalizeRuleRoute(a), normalizeRuleRoute(b))
}

func (c *ruleControl) submit(ctx context.Context, conn *websocket.Conn, plan protocol.RuleSyncPayload) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil || c.agent.ctx.Err() != nil {
		return false
	}
	if c.connection != conn {
		c.connection, c.highest = conn, 0
	}
	if (plan.Version == 0 && c.highest > 0) || (plan.Version != 0 && plan.Version < c.highest) {
		return false
	}
	if plan.Version > c.highest {
		c.highest = plan.Version
	}
	c.serial++
	rules := append([]protocol.RuleItem(nil), plan.Rules...)
	next := make(map[uint]protocol.RuleItem, len(rules))
	for i := range rules {
		rules[i].Targets = append([]string(nil), rules[i].Targets...)
		rules[i].TunnelBackends = append([]protocol.TunnelEndpoint(nil), rules[i].TunnelBackends...)
		if len(rules[i].TLSInbound) > 0 {
			cp := make([]protocol.TLSInboundConfig, len(rules[i].TLSInbound))
			for j, t := range rules[i].TLSInbound {
				t.ALPN = append([]string(nil), t.ALPN...)
				cp[j] = t
			}
			rules[i].TLSInbound = cp
		}
		next[rules[i].ID] = rules[i]
	}
	active, live := c.agent.portMgr.ruleSyncSnapshot(c.received == nil)
	if c.received == nil {
		c.received = active
	}
	if c.current != nil {
		for _, r := range c.current.rules {
			live[r.ID] = true
		}
	}
	for id, old := range c.received {
		item, exists := next[id]
		if live[id] && (!exists || !sameRuleOperation(old, item)) {
			c.forced[id] = c.serial
		}
	}
	for id := range c.forced {
		if !live[id] {
			delete(c.forced, id)
		}
	}
	c.received = next
	request := &ruleApplication{ctx: ctx, conn: conn, version: plan.Version, serial: c.serial, rules: rules, receipt: protocol.Receipt(plan, "", "")}
	if diagnostics.Enabled.Load() {
		request.receivedAt = time.Now()
	}
	c.pending, c.latest = request, request
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return true
}

func (c *ruleControl) take() *rulePlan {
	c.mu.Lock()
	defer c.mu.Unlock()
	request := c.pending
	if request == nil || c.agent.ctx.Err() != nil {
		return nil
	}
	c.pending = nil
	if request.ctx.Err() != nil {
		return nil
	}
	c.current = request
	if !request.receivedAt.IsZero() {
		c.agent.portMgr.observed.queue.Observe(time.Since(request.receivedAt))
	}
	stamps := make(map[uint]uint64, len(c.forced))
	for id, serial := range c.forced {
		stamps[id] = serial
	}
	return &rulePlan{ctx: request.ctx, items: request.rules, restart: stamps, value: request}
}

func (c *ruleControl) commit(job *ruleBuild, r *RunningRule) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	request := c.latest
	if request == nil || request.ctx.Err() != nil || job.ctx.Err() != nil || c.agent.ctx.Err() != nil || len(c.received) != len(request.rules) {
		return false
	}
	if _, err := userPolicyConfigs(request.rules); err != nil {
		return false
	}
	desired, ok := c.received[job.item.ID]
	if !ok || !sameRuleOperation(desired, job.item) || c.forced[job.item.ID] > job.barrier {
		return false
	}
	if !sameRuleOperation(r.item, job.item) {
		for _, other := range c.received {
			if other.ID != job.item.ID {
				for _, a := range ruleListeners(r.item) {
					for _, b := range ruleListeners(other) {
						if a == b {
							return false
						}
					}
				}
			}
		}
	} else {
		r.item.Name = desired.Name
	}
	// Keep the latest-plan check and publication under c.mu.
	c.agent.portMgr.publishRule(r)
	return true
}

func (c *ruleControl) complete(plan *rulePlan, results []protocol.RuleApplyResult) {
	request := plan.value.(*ruleApplication)
	c.mu.Lock()
	if request.ctx.Err() == nil {
		for id, serial := range plan.restart {
			if c.forced[id] <= serial {
				delete(c.forced, id)
			}
		}
	}
	ack := c.latest == request && request.ctx.Err() == nil && c.agent.ctx.Err() == nil
	c.mu.Unlock()
	if ack {
		if !request.receivedAt.IsZero() {
			c.agent.portMgr.observed.complete.Observe(time.Since(request.receivedAt))
		}
		results = boundedPlanResults(results)
		status := c.agent.security.Status()
		var receipt *protocol.PlanReceipt
		if request.receipt != nil {
			value := *request.receipt
			value.Phase = "applied"
			for _, r := range results {
				if r.State == "failed" {
					value.Phase = "failed"
					value.ErrorCode = "application_failed"
				}
			}
			receipt = &value
		}
		ack := protocol.RuleSyncAckPayload{
			Plan:           receipt,
			Version:        request.version,
			Results:        results,
			OutboundStatus: c.agent.outboundSnapshot(),
			TunnelStatus:   &status,
		}
		if err := c.agent.sendControl(request.conn, protocol.MsgTypeRuleSyncAck, ack); err != nil {
			_ = request.conn.Close()
		}
	}
}

// Keep even an all-failed maximum-size receipt within the control frame cap.
// Detailed errors remain in the node's existing local logs/diagnostics.
func boundedPlanResults(input []protocol.RuleApplyResult) []protocol.RuleApplyResult {
	results := append([]protocol.RuleApplyResult(nil), input...)
	for i, r := range results {
		var b strings.Builder
		for _, ch := range r.Error {
			if ch < ' ' || ch == 127 || ch == '<' || ch == '>' || ch == '&' {
				ch = ' '
			}
			if b.Len()+len(string(ch)) > 128 {
				break
			}
			b.WriteRune(ch)
		}
		results[i].Error = b.String()
	}
	return results
}

func (c *ruleControl) run() {
	defer close(c.done)
	for {
		select {
		case <-c.agent.ctx.Done():
			return
		case <-c.wake:
		}
		if plan := c.take(); plan != nil {
			d := newRuleReconciler(c.agent.portMgr, c.agent.ctx, c.agent.portMgr.buildStagedRule)
			d.wake, d.next, d.commit, d.complete = c.wake, c.take, c.commit, c.complete
			d.ready = func() bool {
				if c.agent.security.ReclaimPending() != 0 {
					return false
				}
				c.agent.outboundMu.RLock()
				defer c.agent.outboundMu.RUnlock()
				return len(c.agent.outboundRetiring) == 0
			}
			d.run(plan)
			c.mu.Lock()
			c.current = nil
			c.mu.Unlock()
		}
	}
}
