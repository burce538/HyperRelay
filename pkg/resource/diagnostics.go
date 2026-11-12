package resource

import "sync"

type WorkStats struct {
	Available bool   `json:"available"`
	Used      int64  `json:"used"`
	Peak      int64  `json:"peak"`
	Limit     int64  `json:"limit"`
	Denied    uint64 `json:"denied"`
}
type PendingObservation struct {
	Available     bool   `json:"available"`
	Used          int64  `json:"used"`
	Peak          int64  `json:"peak"`
	ProcessLimit  int64  `json:"process_limit"`
	RuleLimit     int64  `json:"rule_limit"`
	PeerLimit     int64  `json:"peer_limit"`
	RuleEntries   int    `json:"rule_entries"`
	PeerEntries   int    `json:"peer_entries"`
	ProcessDenied uint64 `json:"process_denied"`
	RuleDenied    uint64 `json:"rule_denied"`
	PeerDenied    uint64 `json:"peer_denied"`
}
type InboundObservation struct {
	Available           bool   `json:"available"`
	Transports          int64  `json:"transports"`
	Authorizing         int64  `json:"authorizing"`
	PeakTransports      int64  `json:"peak_transports"`
	PeakAuthorizing     int64  `json:"peak_authorizing"`
	TransportLimit      int64  `json:"transport_limit"`
	AuthLimit           int64  `json:"auth_limit"`
	ConnectionAuthLimit int64  `json:"connection_auth_limit"`
	TransportDenied     uint64 `json:"transport_denied"`
	AuthDenied          uint64 `json:"auth_denied"`
	ConnectionDenied    uint64 `json:"connection_denied"`
}
type OutboundObservation struct {
	Available     bool   `json:"available"`
	Reserved      int64  `json:"reserved"`
	Peak          int64  `json:"peak"`
	Limit         int64  `json:"limit"`
	PeerLimit     int64  `json:"peer_limit"`
	PeerEntries   int    `json:"peer_entries"`
	ProcessDenied uint64 `json:"process_denied"`
	PeerDenied    uint64 `json:"peer_denied"`
}
type Snapshot struct {
	Work     map[string]WorkStats `json:"work"`
	Pending  PendingObservation   `json:"pending"`
	Inbound  InboundObservation   `json:"inbound"`
	Outbound OutboundObservation  `json:"outbound"`
}

func workStats(b *WorkBudget) WorkStats {
	return WorkStats{true, b.Used(), b.Peak(), b.Limit(), b.Denied()}
}
func readWork(mu *sync.Mutex, p **WorkBudget) WorkStats {
	if !mu.TryLock() {
		return WorkStats{}
	}
	b := *p
	mu.Unlock()
	return workStats(b)
}
func (b *PendingBudget) observation() PendingObservation {
	if !b.mu.TryLock() {
		return PendingObservation{}
	}
	defer b.mu.Unlock()
	return PendingObservation{true, b.used, b.peak, b.processLimit, b.ruleLimit, b.peerLimit, len(b.rules), len(b.peers), b.processDenied, b.ruleDenied, b.peerDenied}
}
func (b *InboundBudget) observation() InboundObservation {
	if !b.mu.TryLock() {
		return InboundObservation{}
	}
	defer b.mu.Unlock()
	return InboundObservation{true, b.transports, b.authorizing, b.peakTransports, b.peakAuthorizing, b.transportLimit, b.authLimit, b.connectionAuthLimit, b.transportDenied, b.authDenied, b.connectionDenied}
}
func (b *OutboundBudget) observation() OutboundObservation {
	if !b.mu.TryLock() {
		return OutboundObservation{}
	}
	defer b.mu.Unlock()
	return OutboundObservation{true, b.used, b.peak, b.limit, b.peerLimit, len(b.peers), b.processDenied, b.peerDenied}
}

// Peek sources without activating them: observation cannot freeze startup config.
func Diagnostics() *Snapshot {
	s := &Snapshot{Work: map[string]WorkStats{"tcp_work": readWork(&processTCP.mu, &processTCP.budget), "authorized_udp": readWork(&authorizedUDP.mu, &authorizedUDP.budget), "listeners": readWork(&defaultListeners.mu, &defaultListeners.budget), "provider_physical": workStats(providerPhysical)}}
	if defaultPending.mu.TryLock() {
		b := defaultPending.budget
		defaultPending.mu.Unlock()
		s.Pending = b.observation()
	}
	if defaultInbound.mu.TryLock() {
		b := defaultInbound.budget
		defaultInbound.mu.Unlock()
		s.Inbound = b.observation()
	}
	if defaultOutbound.mu.TryLock() {
		b := defaultOutbound.budget
		defaultOutbound.mu.Unlock()
		s.Outbound = b.observation()
	}
	return s
}
