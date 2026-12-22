package agent

import (
	"sync"
	"sync/atomic"
	"time"

	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/meter"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"

	"github.com/sirupsen/logrus"
)

type RunningRule struct {
	closeOnce     sync.Once
	closed        chan struct{}
	instance      uint64
	item          protocol.RuleItem
	tcp           *forwarder.TCPForwarder
	udp           *forwarder.UDPForwarder
	tunnelClient   tunnel.Client
	tunnelRelease  func()
	tunnelReleases []func()
	outboundClose func() error
	parent        *forwarder.RulePolicy
	barrier       uint64
	listeners     []*forwarder.ListenerLease
	tlsLeases     []*forwarder.TLSListenerLease
	stoppedAt     atomic.Pointer[time.Time]
	traffic       *meter.Producer // released only after actual worker/Close completion
}

type PortManager struct {
	observed            stageObservations
	poolSize            int
	clientOptions       tunnel.ClientOptions
	identity            *tunnel.Identity
	trustPrivateNetwork bool
	destinationPolicy   forwarder.DestinationPolicy
	masterHost          string
	protectedCache      protectedDestCache
	directDial          forwarder.DialFunc
	applyMu             sync.Mutex // Serializes complete snapshots; never used by diagnostics.
	mu                  sync.RWMutex
	rules               map[uint]*RunningRule
	retiring            map[uint64]*RunningRule
	preparing           map[uint]*ruleBuild
	listeners           *forwarder.ListenerManager
	userPolicies        map[int64]userPolicyEntry
	userUDPBufferBytes  int64
	relayTargets        sync.Map
	trafficDelta        *meter.Counters // shared across staged/current owners
	trafficAdmission    func() bool
}

var nextRuleInstance atomic.Uint64

func NewPortManager() *PortManager {
	return &PortManager{
		poolSize:           tunnel.DefaultPoolSize,
		rules:              make(map[uint]*RunningRule),
		retiring:           make(map[uint64]*RunningRule),
		preparing:          make(map[uint]*ruleBuild),
		listeners:          forwarder.NewListenerManager(),
		trafficDelta:       &meter.Counters{},
		userPolicies:       make(map[int64]userPolicyEntry),
		userUDPBufferBytes: forwarder.DefaultUserUDPBufferBytes,
	}
}

func newRunningRule(item protocol.RuleItem) *RunningRule {
	return &RunningRule{item: item, instance: nextRuleInstance.Add(1), closed: make(chan struct{})}
}

func (r *RunningRule) close() {
	r.closeOnce.Do(func() {
		defer close(r.closed)
		defer r.traffic.Release()
		r.stopAdmission()
		var workers sync.WaitGroup
		for _, tl := range r.tlsLeases {
			if tl == nil {
				continue
			}
			lease := tl
			workers.Add(1)
			go func() { defer workers.Done(); _ = lease.Close() }()
		}
		if r.tcp != nil {
			workers.Add(1)
			go func() { defer workers.Done(); _ = r.tcp.Close() }()
		}
		if r.udp != nil {
			workers.Add(1)
			go func() { defer workers.Done(); _ = r.udp.Close() }()
		}
		if r.outboundClose != nil {
			workers.Add(1)
			go func() { defer workers.Done(); _ = r.outboundClose() }()
		}
		if len(r.tunnelReleases) > 0 {
			for _, rel := range r.tunnelReleases {
				if rel == nil {
					continue
				}
				releaseFn := rel
				workers.Add(1)
				go func() { defer workers.Done(); releaseFn() }()
			}
		} else if r.tunnelRelease != nil {
			workers.Add(1)
			go func() { defer workers.Done(); r.tunnelRelease() }()
		} else if r.tunnelClient != nil {
			workers.Add(1)
			go func() { defer workers.Done(); _ = r.tunnelClient.Close() }()
		}
		workers.Wait()
	})
}

func (r *RunningRule) activate() {
	for _, l := range r.listeners {
		l.Activate()
	}
	for _, tl := range r.tlsLeases {
		tl.Activate()
	}
}
func (r *RunningRule) stopAdmission() {
	now := time.Now()
	r.stoppedAt.CompareAndSwap(nil, &now)
	for _, l := range r.listeners {
		l.Deactivate()
	}
	for _, tl := range r.tlsLeases {
		tl.Deactivate()
	}
	if r.tcp != nil {
		r.tcp.StopAdmission()
	}
	if r.udp != nil {
		r.udp.StopAdmission()
	}
}

// The control mailbox needs a consistent view of live and in-progress rules
// when retaining a revocation across snapshots.
func (pm *PortManager) ruleSyncSnapshot(includeActive bool) (active map[uint]protocol.RuleItem, live map[uint]bool) {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	if includeActive {
		active = make(map[uint]protocol.RuleItem, len(pm.rules))
	}
	live = make(map[uint]bool, len(pm.rules)+len(pm.preparing))
	for id, rule := range pm.rules {
		live[id] = true
		if includeActive {
			active[id] = rule.item
		}
	}
	for id := range pm.preparing {
		live[id] = true
	}
	return active, live
}

func (pm *PortManager) publishRule(rule *RunningRule) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.rules[rule.item.ID] = rule
	if rule.item.Relay {
		pm.relayTargets.Store(rule.item.ListenPort, rule.item.Protocol)
	}
	rule.activate()
}

func (pm *PortManager) trackRuleBuild(job *ruleBuild) {
	pm.mu.Lock()
	pm.preparing[job.item.ID] = job
	pm.mu.Unlock()
}

func (pm *PortManager) untrackRuleBuild(id uint) {
	pm.mu.Lock()
	delete(pm.preparing, id)
	pm.mu.Unlock()
}

func (pm *PortManager) retireRule(rule *RunningRule) {
	rule.stopAdmission()
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if pm.rules[rule.item.ID] == rule {
		pm.detachRuleLocked(rule.item.ID)
		return
	}
	pm.retiring[rule.instance] = rule
}

// Caller holds only the short registry lock. The instance remains observable
// until its actual close completes, including any retained protocol resources.
func (pm *PortManager) detachRuleLocked(id uint) *RunningRule {
	r := pm.rules[id]
	if r == nil {
		return nil
	}
	delete(pm.rules, id)
	r.stopAdmission()
	pm.retiring[r.instance] = r
	if r.item.Relay {
		pm.relayTargets.Delete(r.item.ListenPort)
	}
	return r
}
func (pm *PortManager) finishRule(r *RunningRule) {
	span := pm.observed.close.Begin()
	defer span.End()
	r.close()
	pm.mu.Lock()
	delete(pm.retiring, r.instance)
	pm.mu.Unlock()
	logrus.Infof("已停止规则 #%d 监听端口: %d", r.item.ID, r.item.ListenPort)
}

// addTraffic restores extracted deltas on checkpoint failure. Steady runtime
// production uses its bound Producer; this transient path also serves tests.
func (pm *PortManager) addTraffic(ruleID uint, delta uint64) { pm.trafficDelta.Add(ruleID, delta) }
func (pm *PortManager) CollectTrafficReports() []protocol.TrafficStatItem {
	var out []protocol.TrafficStatItem
	for id, n := range pm.trafficDelta.Drain() {
		out = append(out, protocol.TrafficStatItem{RuleID: id, Bytes: n})
	}
	return out
}

// CloseAll 关闭所有正在监听的端口与共享隧道
func (pm *PortManager) CloseAll() {
	pm.applyMu.Lock()
	defer pm.applyMu.Unlock()
	pm.mu.Lock()
	retired := make([]*RunningRule, 0, len(pm.rules))
	for id := range pm.rules {
		retired = append(retired, pm.detachRuleLocked(id))
	}
	pm.mu.Unlock()
	pm.finishRules(retired)
}

func (pm *PortManager) finishRules(retired []*RunningRule) {
	queue := make(chan *RunningRule, len(retired))
	var workers sync.WaitGroup
	for n := 0; n < ruleApplyWorkers && n < len(retired); n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for r := range queue {
				pm.finishRule(r)
			}
		}()
	}
	for _, r := range retired {
		queue <- r
	}
	close(queue)
	workers.Wait()
	// Each runtime released its own pool lease. A process-wide CloseAll would
	// also destroy pools borrowed by a different manager/owner.
}
