package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/protocol"
)

type rulePlan struct {
	ctx     context.Context
	items   []protocol.RuleItem
	restart map[uint]uint64
	value   any
}

// Bound extra work retained during a shutdown fault. This does not limit live
// rules; pause/delete still retire existing resources even at this watermark.
const maxUnreclaimedRuleInstances = 2 * ruleApplyWorkers

type ruleBuild struct {
	item              protocol.RuleItem
	parent            *forwarder.RulePolicy
	previous          *RunningRule
	rollback          bool
	barrier, revision uint64
	ctx               context.Context
	ports             []listenerKey
	obsolete          bool // coordinator-owned; builders never read it
	startedAt         time.Time
}
type ruleBuilt struct {
	job      *ruleBuild
	rule     *RunningRule
	err      error
	rollback bool
}
type ruleRetirementIndex struct {
	ids   map[uint]int
	ports map[listenerKey]int
	users map[int64]map[*forwarder.RulePolicy]int
}

func newRetirementIndex() ruleRetirementIndex {
	return ruleRetirementIndex{make(map[uint]int), make(map[listenerKey]int), make(map[int64]map[*forwarder.RulePolicy]int)}
}
func (x *ruleRetirementIndex) add(id uint, uid int64, parent *forwarder.RulePolicy, ports []listenerKey, n int) {
	x.ids[id] += n
	for _, p := range ports {
		x.ports[p] += n
	}
	if uid > 0 {
		m := x.users[uid]
		if m == nil {
			m = make(map[*forwarder.RulePolicy]int)
			x.users[uid] = m
		}
		m[parent] += n
		if m[parent] == 0 {
			delete(m, parent)
		}
		if len(m) == 0 {
			delete(x.users, uid)
		}
	}
	if x.ids[id] == 0 {
		delete(x.ids, id)
	}
	for _, p := range ports {
		if x.ports[p] == 0 {
			delete(x.ports, p)
		}
	}
}
func (x *ruleRetirementIndex) hasPortConflict(p listenerKey) bool {
	if x.ports[p] > 0 {
		return true
	}
	for existing, n := range x.ports {
		if n > 0 && listenerKeyConflicts(existing, p) {
			return true
		}
	}
	return false
}
func (x *ruleRetirementIndex) otherParent(uid int64, parent *forwarder.RulePolicy) bool {
	for p, n := range x.users[uid] {
		if p != parent && n > 0 {
			return true
		}
	}
	return false
}

// One coordinator owns indexes and completion decisions. Worker count is
// bounded across all versions in a burst; no worker waits on a dependency gate.
type ruleReconciler struct {
	pm                                  *PortManager
	lifetime                            context.Context
	build                               func(protocol.RuleItem, *forwarder.RulePolicy) (*RunningRule, error)
	wake                                <-chan struct{}
	next                                func() *rulePlan
	commit                              func(*ruleBuild, *RunningRule) bool
	complete                            func(*rulePlan, []protocol.RuleApplyResult)
	ready                               func() bool
	plan                                *rulePlan
	revision                            uint64
	wanted                              map[uint]protocol.RuleItem
	inputErr                            error
	outcomes                            map[uint]protocol.RuleApplyResult
	previous                            map[uint]*RunningRule
	pins                                map[uint][]func()
	retired                             map[*RunningRule]bool
	starting                            map[uint]*ruleBuild
	retirement, reservations            ruleRetirementIndex
	closeQueue                          chan *RunningRule
	buildQueue                          chan *ruleBuild
	closed                              chan *RunningRule
	built                               chan ruleBuilt
	workers                             sync.WaitGroup
	closeWorkers, buildWorkers, closing int
}

func newRuleReconciler(pm *PortManager, ctx context.Context, build func(protocol.RuleItem, *forwarder.RulePolicy) (*RunningRule, error)) *ruleReconciler {
	return &ruleReconciler{pm: pm, lifetime: ctx, build: build, previous: make(map[uint]*RunningRule), retired: make(map[*RunningRule]bool), starting: make(map[uint]*ruleBuild), retirement: newRetirementIndex(), reservations: newRetirementIndex(), closeQueue: make(chan *RunningRule, ruleApplyWorkers), buildQueue: make(chan *ruleBuild, ruleApplyWorkers), closed: make(chan *RunningRule, ruleApplyWorkers), built: make(chan ruleBuilt, ruleApplyWorkers)}
}
func (d *ruleReconciler) setPlan(plan *rulePlan) {
	d.plan = plan
	d.revision++
	d.wanted = make(map[uint]protocol.RuleItem)
	d.outcomes = make(map[uint]protocol.RuleApplyResult)
	d.inputErr = nil
	plan.items = append([]protocol.RuleItem(nil), plan.items...)
	for i := range plan.items {
		item := &plan.items[i]
		item.Targets = append([]string(nil), item.Targets...)
		item.TunnelBackends = append([]protocol.TunnelEndpoint(nil), item.TunnelBackends...)
		if len(item.TLSInbound) > 0 {
			cp := make([]protocol.TLSInboundConfig, len(item.TLSInbound))
			for j, t := range item.TLSInbound {
				t.ALPN = append([]string(nil), t.ALPN...)
				cp[j] = t
			}
			item.TLSInbound = cp
		}
		*item = normalizeRuleRoute(*item)
		if _, ok := d.wanted[item.ID]; ok {
			d.inputErr = fmt.Errorf("duplicate rule ID")
		}
		d.wanted[item.ID] = *item
	}
	configs, err := userPolicyConfigs(plan.items)
	if err != nil {
		d.inputErr = err
	}
	if d.inputErr == nil {
		d.pm.mu.Lock()
		d.pm.prepareUserPolicies(configs)
		d.pm.mu.Unlock()
	}
	for id := range d.previous {
		if _, ok := d.wanted[id]; !ok {
			delete(d.previous, id)
		}
	}
	for _, job := range d.starting {
		if !d.matches(job) {
			job.obsolete = true
		}
	}
}
func (d *ruleReconciler) parent(item protocol.RuleItem) *forwarder.RulePolicy {
	if item.UserID == 0 {
		return nil
	}
	d.pm.mu.RLock()
	parent := d.pm.userPolicies[item.UserID].policy
	d.pm.mu.RUnlock()
	return parent
}
func (d *ruleReconciler) matches(job *ruleBuild) bool {
	item, ok := d.wanted[job.item.ID]
	return d.inputErr == nil && ok && d.plan.ctx.Err() == nil && job.ctx.Err() == nil && sameRuleOperation(item, job.item) && d.plan.restart[item.ID] <= job.barrier && d.parent(item) == job.parent
}
func (d *ruleReconciler) retire(r *RunningRule) {
	if _, ok := d.retired[r]; ok {
		return
	}
	d.pm.retireRule(r)
	d.retired[r] = false
	d.retirement.add(r.item.ID, r.item.UserID, r.parent, ruleListeners(r.item), 1)
}
func (d *ruleReconciler) dispatchClose() {
	for r, sent := range d.retired {
		if d.closing == ruleApplyWorkers {
			return
		}
		if sent {
			continue
		}
		d.closing++
		d.retired[r] = true
		if d.closeWorkers < d.closing {
			d.closeWorkers++
			d.workers.Add(1)
			go func() {
				defer d.workers.Done()
				for r := range d.closeQueue {
					d.pm.finishRule(r)
					d.closed <- r
				}
			}()
		}
		d.closeQueue <- r
	}
}
func (d *ruleReconciler) fallbackAllowed(item protocol.RuleItem, old *RunningRule) bool {
	if old == nil || old.item.UserID != item.UserID || old.parent != d.parent(item) {
		return false
	}
	for _, other := range d.wanted {
		if other.ID != item.ID {
			for _, a := range ruleListeners(old.item) {
				for _, b := range ruleListeners(other) {
					if listenerKeyConflicts(a, b) {
						return false
					}
				}
			}
		}
	}
	return true
}
func (d *ruleReconciler) dispatchBuild(item protocol.RuleItem) {
	if len(d.retired)+len(d.starting) >= maxUnreclaimedRuleInstances || len(d.starting) == ruleApplyWorkers || d.starting[item.ID] != nil || d.retirement.ids[item.ID] > 0 {
		return
	}
	parent := d.parent(item)
	if d.retirement.otherParent(item.UserID, parent) || d.reservations.otherParent(item.UserID, parent) {
		return
	}
	ports := ruleListeners(item)
	for _, p := range ports {
		if d.retirement.hasPortConflict(p) || d.reservations.hasPortConflict(p) {
			return
		}
	}
	old := d.previous[item.ID]
	rollback := d.fallbackAllowed(item, old)
	if rollback {
		for _, p := range ruleListeners(old.item) {
			found := false
			for _, q := range ports {
				if p == q {
					found = true
				}
			}
			if !found {
				ports = append(ports, p)
			}
		}
	}
	for _, p := range ports {
		if d.retirement.hasPortConflict(p) || d.reservations.hasPortConflict(p) {
			return
		}
	}
	job := &ruleBuild{item: item, parent: parent, previous: old, rollback: rollback, barrier: d.plan.restart[item.ID], revision: d.revision, ctx: d.plan.ctx, ports: ports, startedAt: time.Now()}
	d.starting[item.ID] = job
	d.reservations.add(item.ID, item.UserID, parent, ports, 1)
	d.pm.trackRuleBuild(job)
	if d.buildWorkers < len(d.starting) {
		d.buildWorkers++
		d.workers.Add(1)
		go func() {
			defer d.workers.Done()
			for job := range d.buildQueue {
				span := d.pm.observed.build.Begin()
				r, err := d.build(job.item, job.parent)
				rolled := false
				var invalid *routeConfigError
				if err != nil && job.rollback && job.ctx.Err() == nil && d.lifetime.Err() == nil && !errors.As(err, &invalid) {
					original := err
					r, err = d.build(job.previous.item, job.previous.parent)
					if err == nil {
						rolled = true
						err = original
					} else {
						err = fmt.Errorf("%s; rollback failed: %s", original, err)
					}
				}
				span.End()
				d.built <- ruleBuilt{job, r, err, rolled}
			}
		}()
	}
	d.buildQueue <- job
}
func (d *ruleReconciler) scan(stopping bool) {
	d.pm.mu.RLock()
	active := make([]*RunningRule, 0, len(d.pm.rules))
	for _, r := range d.pm.rules {
		active = append(active, r)
	}
	d.pm.mu.RUnlock()
	for _, r := range active {
		if stopping {
			d.retire(r)
			continue
		}
		if d.plan.ctx.Err() != nil {
			continue
		}
		item, wanted := d.wanted[r.item.ID]
		if d.inputErr != nil {
			if d.plan.restart[r.item.ID] > r.barrier {
				d.retire(r)
			}
			continue
		}
		if result, ok := d.outcomes[r.item.ID]; ok && result.State == "failed" {
			continue
		}
		if !wanted || !sameRuleOperation(item, r.item) || d.plan.restart[r.item.ID] > r.barrier || r.parent != d.parent(item) {
			if wanted {
				d.previous[r.item.ID] = r
				if !item.Paused && !r.item.Paused && item.ListenPort == r.item.ListenPort && item.Relay == r.item.Relay {
					for _, old := range ruleListeners(r.item) {
						for _, next := range ruleListeners(item) {
							if old == next {
								d.pins[item.ID] = append(d.pins[item.ID], d.pm.listeners.Pin(old.network, old.port, item.Relay))
							}
						}
					}
				}
			}
			d.retire(r)
		} else {
			d.pm.mu.Lock()
			r.item.Name = item.Name
			d.pm.mu.Unlock()
			d.outcomes[r.item.ID] = resultForRuntime(r)
		}
	}
	d.dispatchClose()
	if stopping || d.plan.ctx.Err() != nil || d.inputErr != nil {
		return
	}
	for _, item := range d.plan.items {
		if _, ok := d.outcomes[item.ID]; !ok {
			d.dispatchBuild(item)
		}
	}
}
func resultForRuntime(r *RunningRule) protocol.RuleApplyResult {
	state, port := "running", r.item.ListenPort
	if r.item.Paused {
		state, port = "paused", 0
	}
	return protocol.RuleApplyResult{RuleID: r.item.ID, State: state, ActivePort: port}
}
func (d *ruleReconciler) handleBuilt(event ruleBuilt) {
	job := event.job
	for _, release := range d.pins[job.item.ID] {
		release()
	}
	delete(d.pins, job.item.ID)
	delete(d.starting, job.item.ID)
	d.reservations.add(job.item.ID, job.item.UserID, job.parent, job.ports, -1)
	d.pm.untrackRuleBuild(job.item.ID)
	valid := !job.obsolete && d.lifetime.Err() == nil && d.matches(job)
	if event.err != nil && job.revision != d.revision {
		valid = false
	}
	if event.rollback && !d.fallbackAllowed(job.item, job.previous) {
		valid = false
	}
	if !valid {
		if event.rule != nil {
			d.retire(event.rule)
		}
		return
	}
	if event.rule != nil {
		event.rule.barrier = job.barrier
		if d.commit != nil {
			if !d.commit(job, event.rule) {
				d.retire(event.rule)
				return
			}
		} else {
			d.pm.publishRule(event.rule)
		}
		delete(d.previous, job.item.ID)
	}
	if event.err != nil {
		result := protocol.RuleApplyResult{RuleID: job.item.ID, State: "failed", Error: event.err.Error(), RolledBack: event.rollback}
		if event.rule != nil && !event.rule.item.Paused {
			result.ActivePort = event.rule.item.ListenPort
		}
		d.outcomes[job.item.ID] = result
	} else {
		d.outcomes[job.item.ID] = resultForRuntime(event.rule)
	}
}
func (d *ruleReconciler) results() []protocol.RuleApplyResult {
	results := make([]protocol.RuleApplyResult, len(d.plan.items))
	for i, item := range d.plan.items {
		if d.inputErr != nil {
			r := protocol.RuleApplyResult{RuleID: item.ID, State: "failed", Error: d.inputErr.Error()}
			d.pm.mu.RLock()
			old := d.pm.rules[item.ID]
			if old != nil {
				r.RolledBack = true
				if !old.item.Paused {
					r.ActivePort = old.item.ListenPort
				}
			}
			d.pm.mu.RUnlock()
			results[i] = r
		} else {
			results[i] = d.outcomes[item.ID]
		}
	}
	return results
}
func (d *ruleReconciler) run(initial *rulePlan) []protocol.RuleApplyResult {
	span := d.pm.observed.reconcile.Begin()
	defer span.End()
	d.pm.applyMu.Lock()
	defer d.pm.applyMu.Unlock()
	if initial.ctx.Err() != nil {
		results := make([]protocol.RuleApplyResult, len(initial.items))
		for i, item := range initial.items {
			results[i] = protocol.RuleApplyResult{RuleID: item.ID, State: "failed", Error: "rule synchronization canceled"}
		}
		return results
	}
	defer func() { close(d.closeQueue); close(d.buildQueue); d.workers.Wait() }()
	d.pins = make(map[uint][]func())
	defer func() {
		for _, pins := range d.pins {
			for _, release := range pins {
				release()
			}
		}
	}()
	d.setPlan(initial)
	lifetimeDone := d.lifetime.Done()
	sessionDone := d.plan.ctx.Done()
	var poll <-chan time.Time
	if d.ready != nil {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		poll = ticker.C
	}
	for {
		if d.next != nil && d.lifetime.Err() == nil {
			if plan := d.next(); plan != nil {
				d.setPlan(plan)
				sessionDone = plan.ctx.Done()
			}
		}
		stopping := d.lifetime.Err() != nil
		d.scan(stopping)
		idle := len(d.retired) == 0 && len(d.starting) == 0
		if idle && (stopping || d.plan.ctx.Err() != nil) {
			return nil
		}
		settled := d.inputErr != nil || len(d.outcomes) == len(d.wanted)
		if idle && settled && (d.ready == nil || d.ready()) {
			results := d.results()
			if d.complete != nil {
				d.complete(d.plan, results)
			}
			return results
		}
		select {
		case <-poll:
		case <-d.wake:
		case <-lifetimeDone:
			lifetimeDone = nil
		case <-sessionDone:
			sessionDone = nil
		case r := <-d.closed:
			delete(d.retired, r)
			d.closing--
			d.retirement.add(r.item.ID, r.item.UserID, r.parent, ruleListeners(r.item), -1)
		case event := <-d.built:
			d.handleBuilt(event)
		}
	}
}
