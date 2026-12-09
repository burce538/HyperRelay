package service

import (
	"errors"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
	"net"
	"sort"
	"strconv"
	"time"
)

func (node *ConnectedNode) captureTunnelIdentity(auth protocol.AuthPayload, group model.DeviceGroup) bool {
	if auth.SecurityVersion >= 1 {
		if _, e := tunnel.ParsePublicKey(auth.TunnelPublicKey); e != nil {
			return false
		}
	}
	node.SecurityVersion = auth.SecurityVersion
	node.TunnelPublicKey = auth.TunnelPublicKey
	node.isTunnelServer = group.IsOutbound() && !group.IsChain()
	return true
}

func (m *NodeManager) routeSnapshot() map[string]routeNode {
	m.mu.RLock()
	defer m.mu.RUnlock()
	nodes := make(map[string]routeNode, len(m.nodes))
	for token, n := range m.nodes {
		nodes[token] = routeNode{Disabled: m.GetNodeWeight(token) == 0, Online: n.Online, LastSeen: n.LastSeen, RemoteIP: n.RemoteIP, BootID: n.BootID, OutboundVersion: n.OutboundVersion, Outbound: n.Outbound, SecurityVersion: n.SecurityVersion, TunnelPublicKey: n.TunnelPublicKey, UDPSourceBind: n.UDPSourceBind}
	}
	return nodes
}
func (s *planSnapshot) activeRule(r model.ForwardRule, now int64) bool {
	if r.Paused || s.ruleDeviceError(r) != "" {
		return false
	}
	if r.UID <= 0 {
		return true
	}
	u := s.users[r.UID]
	return !u.Banned && !RenewalDue(u, now)
}
func (m *NodeManager) serverTunnelPolicy(self model.DeviceGroup, nodes map[string]routeNode) (*protocol.TunnelPolicy, error) {
	if !self.IsOutbound() || self.IsChain() {
		return nil, nil
	}
	input, err := loadPlanSnapshot(model.DB)
	if err != nil {
		return nil, err
	}
	// The caller's identity is checked against the same database snapshot.
	current, exists := input.groups[self.ID]
	if !exists || current.Token != self.Token {
		return nil, errors.New("plan device group changed")
	}
	return compileTunnelPolicy(input, current, nodes, m.startedAt, time.Now()), nil
}

func compileTunnelPolicy(input *planSnapshot, self model.DeviceGroup, nodes map[string]routeNode, startedAt, now time.Time) *protocol.TunnelPolicy {
	if !self.IsOutbound() || self.IsChain() {
		return nil
	}
	policy := &protocol.TunnelPolicy{LeaseUntil: now.Add(90 * time.Second).Unix(), Grants: []protocol.TunnelGrant{}}
	if nodes[self.Token].Disabled {
		return policy
	}
	byGroup, byUser := input.groups, input.users
	rules := input.rules

	add := func(scope uint, requestor uint, targets []string, proto string, expires int64, relay bool) {
		group, ok := byGroup[requestor]
		if !ok {
			return
		}
		peer, known := nodes[group.Token]
		if !known && now.Sub(startedAt) < controlTimeout(group.DownSec) {
			if proto == "" {
				proto = "tcp"
			}
			policy.PendingGrants = append(policy.PendingGrants, protocol.TunnelGrant{Scope: scope, Protocol: proto, Targets: targets, ExpiresAt: expires, Relay: relay})
			return
		}
		if peer.Disabled || !peer.Online || peer.SecurityVersion < 1 {
			return
		}
		if _, e := tunnel.ParsePublicKey(peer.TunnelPublicKey); e != nil {
			return
		}
		if proto == "" {
			proto = "tcp"
		}
		if proto != "tcp" && proto != "udp" && proto != "all" {
			return
		}
		for _, target := range targets {
			if _, e := tunnel.CanonicalTarget(target); e != nil {
				return
			}
		}
		policy.Grants = append(policy.Grants, protocol.TunnelGrant{Scope: scope, Peer: peer.TunnelPublicKey, Protocol: proto, Targets: targets, ExpiresAt: expires, Relay: relay})
	}
	for _, r := range rules {
		if !input.activeRule(r, now.Unix()) {
			continue
		}
		out, exists := byGroup[uint(r.DeviceGroupOut)]
		if !exists {
			continue
		}
		cfg := r.GetParsedConfig()
		targets := cfg.Targets
		if len(targets) == 0 {
			targets = []string{net.JoinHostPort(cfg.TargetHost, strconv.Itoa(cfg.TargetPort))}
		}
		expires := int64(0)
		if u, exists := byUser[r.UID]; exists && u.Expire > 0 {
			expires = u.Expire
		}
		if !out.IsChain() {
			if out.ID == self.ID || (out.FallbackGroup == int64(self.ID) && input.fallbackAllowed(r, out, self)) {
				add(r.ID, uint(r.DeviceGroupIn), targets, cfg.Protocol, expires, false)
			}
			continue
		}
		chain := input.chains[out.ID]
		if input.invalidChains[out.ID] {
			continue
		}
		if len(chain) == 0 {
			continue
		}
		first := chain[0]
		relayTargets := []string{net.JoinHostPort("127.0.0.1", strconv.Itoa(29000+int(r.ID)))}
		if uint(first.ThisHop) == self.ID {
			initial := targets
			if first.NextHop > 0 {
				initial = relayTargets
			}
			add(r.ID, uint(r.DeviceGroupIn), initial, cfg.Protocol, expires, first.NextHop > 0)
		}
		for _, h := range chain {
			if uint(h.NextHop) != self.ID || h.NextHop == 0 {
				continue
			}
			nextTargets := targets
			relay := false
			for _, next := range chain {
				if next.ThisHop == h.NextHop && next.NextHop > 0 {
					nextTargets = relayTargets
					relay = true
				}
			}
			add(uint(100000+r.ID*10+uint(h.Seq)), uint(h.ThisHop), nextTargets, cfg.Protocol, expires, relay)
		}
	}
	sort.Slice(policy.Grants, func(i, j int) bool {
		if policy.Grants[i].Peer != policy.Grants[j].Peer {
			return policy.Grants[i].Peer < policy.Grants[j].Peer
		}
		return policy.Grants[i].Scope < policy.Grants[j].Scope
	})
	return policy
}
func (m *NodeManager) refreshTunnelPolicies() { m.ScheduleAllRulePlans() }

func securityPeer(peer routeNode) (string, string) {
	if peer.SecurityVersion < 1 {
		return "", "egress requires tunnel security upgrade"
	}
	if _, e := tunnel.ParsePublicKey(peer.TunnelPublicKey); e != nil {
		return "", "egress identity unavailable"
	}
	return peer.TunnelPublicKey, ""
}

func (m *NodeManager) RefreshTunnelPolicies() { m.refreshTunnelPolicies() }
