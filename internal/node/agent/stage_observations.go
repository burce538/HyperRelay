package agent

import (
	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/resource"
	"hyperrelay/pkg/tunnel"
)

type stageObservations struct{ queue, build, close, reconcile, complete, outbound diagnostics.Timing }

func (a *Agent) resourceSnapshot(s *diagnostics.Snapshot) {
	s.Resources = resource.Diagnostics()
	s.Buffers = forwarder.UDPResourceDiagnostics()
	u, p, l, d := tunnel.QUICReceiveBudget()
	s.Buffers["quic_receive_bytes"] = resource.WorkStats{Available: true, Used: u, Peak: p, Limit: l, Denied: d}
	s.Lifecycle = &diagnostics.LifecycleStats{BuildWorkers: ruleApplyWorkers, CloseWorkers: ruleApplyWorkers, UnreclaimedLimit: maxUnreclaimedRuleInstances}
	pm := a.portMgr
	if pm.mu.TryRLock() {
		s.Lifecycle.Available = true
		s.Lifecycle.Active = len(pm.rules)
		s.Lifecycle.Preparing = len(pm.preparing)
		s.Lifecycle.Retiring = len(pm.retiring)
		pm.mu.RUnlock()
	}
	s.Lifecycle.ActivePools, s.Lifecycle.RetiringPools, s.Lifecycle.PoolCountsAvailable = tunnel.GlobalSharedManager.OwnerCounts()
	s.Control = &diagnostics.ControlStats{}
	if c := a.ruleControl; c != nil && c.mu.TryLock() {
		s.Control.Available = true
		s.Control.Received = c.highest
		if c.current != nil {
			s.Control.Current = c.current.version
		}
		if c.pending != nil {
			s.Control.Pending = c.pending.version
			s.Control.Queued = 1
		}
		c.mu.Unlock()
	}
	s.Timings = map[string]diagnostics.TimingStats{"control_queue": pm.observed.queue.Stats(), "rule_build": pm.observed.build.Stats(), "rule_close": pm.observed.close.Stats(), "reconcile": pm.observed.reconcile.Stats(), "plan_complete": pm.observed.complete.Stats(), "outbound_prepare": pm.observed.outbound.Stats(), "control_auth": a.authTiming.Stats()}
	if a.traffic != nil {
		s.Timings["checkpoint"] = a.traffic.observed.checkpointTime.Stats()
		s.Timings["ack_persist"] = a.traffic.observed.ackTime.Stats()
	}
}
