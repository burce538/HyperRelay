package agent

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"

	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/lifecycle"
	"hyperrelay/pkg/protocol"
)

type outboundRuntime struct {
	status    protocol.OutboundStatus
	dialer    *forwarder.OutboundDialer
	closeHook func() error // controlled slow-finalizer tests; nil in production
}

func (r *outboundRuntime) close() {
	if r.closeHook != nil {
		_ = r.closeHook()
	} else if r.dialer != nil {
		_ = r.dialer.Close()
	}
}

const outboundCleanupFull = "outbound cleanup budget exhausted"

// Caller holds outboundMu. The retained map owns every unfinished provider;
// the fixed pool owns at most sixteen finalizers, eight executing at a time.
func (a *Agent) drainOutboundLocked() {
	for old, queued := range a.outboundRetiring {
		if queued {
			continue
		}
		r := old
		if a.outboundCleanup.TrySubmit(func() { r.close(); a.outboundMu.Lock(); delete(a.outboundRetiring, r); a.outboundMu.Unlock() }) {
			a.outboundRetiring[r] = true
		}
	}
}
func (a *Agent) finishOutbound() {
	a.outboundMu.Lock()
	a.outboundStopped = true
	if r := a.outbound; r != nil {
		a.outboundRetiring[r] = false
		a.outbound = nil
	}
	a.drainOutboundLocked()
	q := a.outboundCleanup
	a.outboundMu.Unlock()
	// At most one active provider can have been retained beyond the queue
	// watermark. Drain it through the same worker pool before closing the pool.
	if q == nil {
		return
	}
	for {
		a.outboundMu.Lock()
		n := len(a.outboundRetiring)
		a.drainOutboundLocked()
		a.outboundMu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	q.Wait()
}

func (a *Agent) outboundSnapshot() *protocol.OutboundStatus {
	a.outboundMu.RLock()
	defer a.outboundMu.RUnlock()
	if a.outbound == nil {
		return nil
	}
	copy := a.outbound.status
	return &copy
}
func (a *Agent) applyOutboundPolicy(policy protocol.OutboundPolicy) {
	span := a.portMgr.observed.outbound.Begin()
	defer span.End()
	fingerprint := policy.Fingerprint()
	a.outboundMu.Lock()
	if a.outboundStopped {
		a.outboundMu.Unlock()
		return
	}
	if a.outboundCleanup == nil {
		a.outboundRetiring = make(map[*outboundRuntime]bool)
		a.outboundCleanup = lifecycle.NewCloseQueue(8, 16, func() { a.outboundMu.Lock(); a.drainOutboundLocked(); a.outboundMu.Unlock() })
	}
	old := a.outbound
	if old != nil && old.status.Fingerprint == fingerprint && old.status.Error != outboundCleanupFull {
		a.outboundMu.Unlock()
		return
	}
	status := protocol.OutboundStatus{Fingerprint: fingerprint, Generation: 1}
	if old != nil {
		status.Generation = old.status.Generation + 1
	}
	var dialer *forwarder.OutboundDialer
	if len(a.outboundRetiring) >= 16 {
		status.Error = outboundCleanupFull
	} else {
		var err error
		dialer, err = forwarder.NewOutboundDialer(policy.Type, policy.Link)
		if err != nil {
			status.Error = err.Error()
		}
	}
	a.outbound = &outboundRuntime{status: status, dialer: dialer}
	if old != nil && (old.dialer != nil || old.closeHook != nil) {
		a.outboundRetiring[old] = false
	}
	a.drainOutboundLocked()
	a.outboundMu.Unlock()
}
func (a *Agent) dialOutbound(network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
	defer cancel()
	a.outboundMu.RLock()
	current := a.outbound
	if current == nil || current.status.Error != "" || current.dialer == nil {
		a.outboundMu.RUnlock()
		return nil, errors.New("outbound configuration is not ready")
	}
	dial := current.dialer.Dial
	a.outboundMu.RUnlock()
	return a.portMgr.guardDestination(dial)(ctx, network, addr)
}

func (a *Agent) dialRelay(network, addr string) (net.Conn, error) {
	if !a.portMgr.isRelayTarget(network, addr) {
		return nil, forwarder.ErrDestinationDenied
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
	defer cancel()
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, addr)
}
func (pm *PortManager) isRelayTarget(network, addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		return false
	}
	policy, ok := pm.relayTargets.Load(number)
	if !ok {
		return false
	}
	configured := policy.(string)
	return configured == "all" || configured == network || (configured == "" && network == "tcp")
}
