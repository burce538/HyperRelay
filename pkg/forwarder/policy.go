package forwarder

import (
	"context"
	"fmt"
	"net"
	"hyperrelay/pkg/diagnostics"
	"sync/atomic"

	"hyperrelay/pkg/limiter"
	"hyperrelay/pkg/pool"
	"hyperrelay/pkg/resource"
)

// RulePolicy may have a shared user parent, scoped to one ingress process.
// TCP connections and UDP sessions share admission and both-direction tokens.
type RulePolicy struct {
	guardDenied, parentDenied atomic.Uint64
	connections               *limiter.ConcurrencyLimiter
	ips                       *limiter.IPLimiter
	bandwidth                 *limiter.BandwidthLimiter
	parent                    *RulePolicy
	udpBuffers                *pool.ByteBudget // user owner only; immutable after construction
	admissionGuard            func() bool      // immutable after construction; no filesystem I/O
}

type admissionAddress struct{ network, address string }

func (a admissionAddress) Network() string { return a.network }
func (a admissionAddress) String() string  { return a.address }

// Capture both the policy instance and address used at acquisition. A later
// runtime/address change cannot return a reservation to a different owner.
func (p *RulePolicy) admission(addr net.Addr) resource.Reservation {
	var captured net.Addr
	if addr != nil {
		captured = admissionAddress{addr.Network(), addr.String()}
	}
	return resource.Reservation{Acquire: func() bool { return p.Acquire(captured) }, Release: func() { p.Release(captured) }}
}

func NewRulePolicy(connections int64, ips int, bytesPerSecond int64, parent *RulePolicy) *RulePolicy {
	return &RulePolicy{connections: limiter.NewConcurrencyLimiter(connections), ips: limiter.NewIPLimiter(ips), bandwidth: limiter.NewBandwidthLimiter(bytesPerSecond), parent: parent}
}

const DefaultUserUDPBufferBytes int64 = 64 * 1024 * 1024

// NewUserPolicy is shared by all rules of one user in the owning Node manager.
// It reserves no memory upfront; packets retain the original budget on transfer.
func NewUserPolicy(connections int64, ips int, bytesPerSecond, udpBufferBytes int64) *RulePolicy {
	if udpBufferBytes <= 0 {
		panic("user UDP buffer budget must be positive")
	}
	p := NewRulePolicy(connections, ips, bytesPerSecond, nil)
	p.udpBuffers = pool.NewByteBudget(udpBufferBytes)
	return p
}

// UDPBufferStats observes the shared user budget, not RSS or billed bytes.
type UDPBufferStats struct{ Limit, Used, Peak int64 }

func (p *RulePolicy) UDPBufferStats() UDPBufferStats {
	if p == nil || p.udpBuffers == nil {
		return UDPBufferStats{}
	}
	return UDPBufferStats{Limit: p.udpBuffers.Limit(), Used: p.udpBuffers.Used(), Peak: p.udpBuffers.Peak()}
}
func (p *RulePolicy) Acquire(addr net.Addr) bool {
	if p == nil {
		return true
	}
	if p.admissionGuard != nil && !p.admissionGuard() {
		p.guardDenied.Add(1)
		return false
	}
	if !p.connections.Acquire() {
		return false
	}
	if !p.ips.Acquire(addr) {
		p.connections.Release()
		return false
	}
	if !p.parent.Acquire(addr) {
		p.parentDenied.Add(1)
		p.ips.Release(addr)
		p.connections.Release()
		return false
	}
	return true
}
func (p *RulePolicy) observation() (connections *resource.WorkStats, ips *diagnostics.IPStats) {
	if p == nil {
		return nil, nil
	}
	c := p.connections
	connections = &resource.WorkStats{Available: true, Used: c.Current(), Peak: c.Peak(), Limit: c.Limit(), Denied: c.Denied()}
	used, limit, denied, available, tracked := p.ips.Snapshot()
	ips = &diagnostics.IPStats{Available: available, Tracked: tracked, Used: used, Limit: limit, Denied: denied}
	return
}
func (p *RulePolicy) observeInto(s *diagnostics.PolicyStats) {
	if p == nil {
		return
	}
	s.Connections, s.IPs = p.observation()
	s.UserConnections, s.UserIPs = p.parent.observation()
	s.GuardDenied = p.guardDenied.Load()
	s.ParentDenied = p.parentDenied.Load()
}
func (f *StreamEngine) PolicyDiagnostics(s *diagnostics.PolicyStats) { f.policy.observeInto(s) }
func (f *PacketEngine) PolicyDiagnostics(s *diagnostics.PolicyStats) { f.policy.observeInto(s) }

// WithAdmissionGuard must be called before exposing the policy to workers.
func (p *RulePolicy) WithAdmissionGuard(guard func() bool) *RulePolicy {
	p.admissionGuard = guard
	return p
}
func (p *RulePolicy) Release(addr net.Addr) {
	if p != nil {
		p.parent.Release(addr)
		p.ips.Release(addr)
		p.connections.Release()
	}
}
func (p *RulePolicy) WaitN(ctx context.Context, n int) error {
	if p == nil {
		return nil
	}
	if err := p.parent.WaitN(ctx, n); err != nil {
		return err
	}
	return p.bandwidth.WaitN(ctx, n)
}

// Policies are immutable within a running rule generation. Admission limits
// remain active even when its data path needs no bandwidth wrapper.
func (p *RulePolicy) hasBandwidthLimit() bool {
	return p != nil && (p.bandwidth != nil || p.parent.hasBandwidthLimit())
}
func (f *TCPForwarder) SetRulePolicy(policy *RulePolicy) error {
	f.StreamEngine.mu.Lock()
	defer f.StreamEngine.mu.Unlock()
	if f.listener != nil || f.started.Load() || f.closed.Load() {
		return fmt.Errorf("policy must be set before Start")
	}
	f.policy = policy
	return nil
}
func (f *UDPForwarder) SetRulePolicy(policy *RulePolicy, lb *LoadBalancer) error {
	f.PacketEngine.packetGate.Lock()
	defer f.PacketEngine.packetGate.Unlock()
	if f.listener != nil || f.started.Load() || f.closed.Load() {
		return fmt.Errorf("policy must be set before Start")
	}
	f.policy, f.lb = policy, lb
	f.captureUserBudget()
	return nil
}

func (p *RulePolicy) ActiveConnections() int64 {
	if p == nil {
		return 0
	}
	return p.connections.Current()
}
