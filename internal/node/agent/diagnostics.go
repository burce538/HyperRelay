package agent

import (
	"context"
	"sort"
	"sync/atomic"
	"time"

	"hyperrelay/pkg/diagnostics"
	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/tunnel"
)

type trafficObservations struct {
	checkpointTime, ackTime                          diagnostics.Timing
	checkpointErrors, ackPersistErrors, sendAttempts atomic.Uint64
	ackCount                                         atomic.Uint64
	ackLastMS                                        atomic.Int64
}

func (pm *PortManager) diagnosticRules() ([]diagnostics.RuleStats, int) {
	r, total, _ := pm.diagnosticRulesRead(context.Background(), true)
	return r, total
}

func (pm *PortManager) diagnosticRulesContext(ctx context.Context) ([]diagnostics.RuleStats, int, bool) {
	return pm.diagnosticRulesRead(ctx, false)
}

func (pm *PortManager) diagnosticRulesRead(ctx context.Context, wait bool) ([]diagnostics.RuleStats, int, bool) {
	if wait {
		pm.mu.RLock()
	} else if !pm.mu.TryRLock() {
		return nil, 0, false
	}
	total := len(pm.rules) + len(pm.retiring) + len(pm.preparing)
	preparing := make([]diagnostics.RuleStats, 0, min(len(pm.preparing), 256))
	for id, job := range pm.preparing {
		if len(preparing) == 256 || ctx.Err() != nil {
			break
		}
		preparing = append(preparing, diagnostics.RuleStats{RuleID: id, State: "preparing", StateAgeMS: time.Since(job.startedAt).Milliseconds()})
	}
	rules := make([]*RunningRule, 0, min(len(pm.rules)+len(pm.retiring), 256))
	// Keep retiring owners visible before filling the bounded active sample.
	for _, r := range pm.retiring {
		if len(rules) == 256 || ctx.Err() != nil {
			break
		}
		rules = append(rules, r)
	}
	for _, r := range pm.rules {
		if len(rules) == 256 || ctx.Err() != nil {
			break
		}
		rules = append(rules, r)
	}
	pm.mu.RUnlock()
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].item.ID == rules[j].item.ID {
			return rules[i].instance < rules[j].instance
		}
		return rules[i].item.ID < rules[j].item.ID
	})
	complete := ctx.Err() == nil
	var result []diagnostics.RuleStats
	for _, rule := range rules {
		if ctx.Err() != nil {
			complete = false
			break
		}
		r := diagnostics.RuleStats{RuleID: rule.item.ID, Instance: rule.instance}
		r.Policy = &diagnostics.PolicyStats{ConnectionLimit: rule.item.ConnectionLimit, IPLimit: rule.item.IPLimit, SpeedLimit: rule.item.SpeedLimit, UserConnectionLimit: rule.item.UserLimits.ConnectionLimit, UserIPLimit: rule.item.UserLimits.IPLimit, UserSpeedLimit: rule.item.UserLimits.SpeedLimit}
		if rule.tcp != nil {
			rule.tcp.PolicyDiagnostics(r.Policy)
		} else if rule.udp != nil {
			rule.udp.PolicyDiagnostics(r.Policy)
		}
		r.State = "running"
		if rule.item.Paused {
			r.State = "paused"
		}
		if stopped := rule.stoppedAt.Load(); stopped != nil {
			r.State = "stopping"
			r.StateAgeMS = time.Since(*stopped).Milliseconds()
			if r.StateAgeMS >= 2000 {
				r.State = "reclaim_pending"
			}
		}
		if pool, ok := rule.tunnelClient.(interface{ DiagnosticPoolID() uint64 }); ok {
			r.PoolID = pool.DiagnosticPoolID()
		}
		if rule.udp != nil {
			s, ok := rule.udp.TryStats(ctx)
			if !ok {
				complete = false
			}
			r.UDP = &s
		}
		if rule.tcp != nil {
			r.TCPConnections = rule.tcp.ActiveConnections()
		}
		result = append(result, r)
	}
	for _, r := range preparing {
		if len(result) == 256 {
			break
		}
		result = append(result, r)
	}
	return result, total, complete
}

func (a *Agent) collectDiagnosticSnapshot(ctx context.Context) *diagnostics.Snapshot {
	s := diagnostics.NewSnapshot(a.bootID)
	s.Collection = &diagnostics.CollectionStats{}
	missing := func(name string) { s.Collection.Missing = append(s.Collection.Missing, name) }
	if !s.Enabled {
		return s
	}
	if ctx.Err() != nil {
		missing("details_budget")
		return s
	}
	s.Process = diagnostics.Process()
	if ctx.Err() != nil {
		missing("details_budget")
		return s
	}
	a.resourceSnapshot(s)
	var ok bool
	s.Rules, s.RulesTotal, ok = a.portMgr.diagnosticRulesContext(ctx)
	if !ok {
		missing("rules")
	}
	s.Collection.RulesTruncated = len(s.Rules) < s.RulesTotal
	if a.security != nil {
		s.SecurityReclaimPending, ok = a.security.TryReclaimPending()
		if !ok {
			missing("security_reclaim")
		}
	}
	if a.outboundMu.TryRLock() {
		s.OutboundReclaimPending = len(a.outboundRetiring)
		a.outboundMu.RUnlock()
	} else {
		missing("outbound_reclaim")
	}
	s.Pools, s.PoolsTotal, ok = tunnel.GlobalSharedManager.DiagnosticsContext(ctx)
	if !ok {
		missing("pools")
	}
	s.Collection.PoolsTruncated = len(s.Pools) < s.PoolsTotal
	s.QUIC = tunnel.QUICDiagnostics()
	s.NativeMemory = tunnel.NativeMemoryDiagnostics()
	s.NativeStorage = tunnel.NativeStorageDiagnostics()
	s.NativeStorageAvailable = tunnel.NativeStorageAvailable()
	s.UDPBufferBytes, s.UDPBufferPeakBytes, s.UDPSessions = forwarder.UDPGlobalResources()
	if a.traffic != nil {
		j := a.traffic
		storage := j.storageStats()
		s.Traffic.Storage = &storage
		if j.mu.TryLock() {
			if pending := j.state.Pending; pending != nil {
				s.Traffic.PendingSequence = pending.Sequence
				for _, r := range pending.Stats {
					s.Traffic.PendingBytes += r.Bytes
				}
				if !j.pendingSince.IsZero() {
					s.Traffic.PendingAgeMS = time.Since(j.pendingSince).Milliseconds()
				}
			}
			for _, n := range j.state.Backlog {
				s.Traffic.BacklogBytes += n
			}
			j.mu.Unlock()
		} else {
			missing("traffic")
		}
		s.Traffic.AckCount = j.observed.ackCount.Load()
		s.Traffic.AckLastMS = j.observed.ackLastMS.Load()
		s.Traffic.CheckpointErrors = j.observed.checkpointErrors.Load()
		s.Traffic.AckPersistErrors = j.observed.ackPersistErrors.Load()
		s.Traffic.SendAttempts = j.observed.sendAttempts.Load()
	}
	return s
}
