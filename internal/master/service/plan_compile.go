package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/protocol"
	"net"
	"strconv"
	"time"
)

var errPlanPeerPending = errors.New("plan peer identity pending")

// compiledRulePlan is private to one compilation. Nothing is installed or sent
// until compilation and compatibility encoding both succeed.
type compiledRulePlan struct {
	self     model.DeviceGroup
	rules    []protocol.RuleItem
	outbound *protocol.OutboundPolicy
	tunnel   *protocol.TunnelPolicy
}

func compileRulePlan(input *planSnapshot, dgID uint, nodes map[string]routeNode, startedAt, now time.Time) (*compiledRulePlan, error) {
	self, exists := input.groups[dgID]
	if !exists {
		return nil, errors.New("plan device group unavailable")
	}
	selfPolicy := serverOutboundPolicy(self)
	tunnelPolicy := compileTunnelPolicy(input, self, nodes, startedAt, now)
	rules, users := input.ingress[dgID], input.users
	udpSourceBind := self.IsInbound() && self.GetParsedConfig().UDPSmartBind && nodes[self.Token].UDPSourceBind
	var items []protocol.RuleItem
	for _, r := range rules {
		ruleCfg := r.GetParsedConfig()

		targetHost := ruleCfg.TargetHost
		targetPort := ruleCfg.TargetPort
		protocolType := ruleCfg.Protocol
		targets := ruleCfg.Targets
		destPolicy := ruleCfg.DestPolicy
		acceptProxy := ruleCfg.AcceptProxyProtocol
		sendProxy := ruleCfg.ProxyProtocol
		connLimit := ruleCfg.ConnectionLimit
		ipLimit := ruleCfg.IPLimit
		speedLimit := ruleCfg.SpeedLimit
		tunnelType := ruleCfg.TunnelType

		limits := protocol.PolicyLimits{}
		deviceError := input.ruleDeviceError(r)
		paused := r.Paused || deviceError != ""
		if r.UID > 0 {
			if u, exists := users[r.UID]; exists {
				limits = protocol.PolicyLimits{SpeedLimit: u.SpeedLimit, IPLimit: int(u.IPLimit), ConnectionLimit: u.ConnectionLimit}
				paused = paused || u.Banned || RenewalDue(u, now.Unix())
			} else {
				paused = true
			}
		}

		// 解析跨节点出口隧道 (QUIC 隧道 / Outbound 代理)
		var tunnelAddr string
		var tunnelEpoch string
		tunnelPeerKey := ""
		routeError := ""
		network := "tcp"
		if protocolType == "udp" || protocolType == "all" {
			network = "udp"
		}
		var outboundType string
		var outboundConfig string

		if !validDeviceConfig(self.Config) {
			routeError = "invalid ingress configuration"
		}
		if deviceError != "" {
			routeError = deviceError
		} else if r.DeviceGroupOut > 0 {
			var outDG model.DeviceGroup
			if value, exists := input.groups[uint(r.DeviceGroupOut)]; !exists {
				routeError = "egress group is unavailable"
			} else {
				outDG = value
				peer, known := nodes[outDG.Token]
				if !outDG.IsChain() && !known && now.Sub(startedAt) < controlTimeout(outDG.DownSec) {
					return nil, errPlanPeerPending
				}
				if !outDG.IsChain() && (peer.Disabled || !peer.Online || now.Sub(peer.LastSeen) >= controlTimeout(outDG.DownSec)) && outDG.FallbackGroup > 0 {
					var fallback model.DeviceGroup
					if value, exists := input.groups[uint(outDG.FallbackGroup)]; exists {
						if !input.fallbackAllowed(r, outDG, value) {
							routeError = "fallback egress group is unauthorized"
						} else {
							fallback = value
							outDG = fallback
							peer = nodes[outDG.Token]
						}
					} else {
						routeError = "fallback egress group is unavailable"
					}
				}
				relay := outDG.IsChain()
				if relay {
					var hop model.ChainOutbound
					if chain := input.chains[outDG.ID]; len(chain) == 0 || input.invalidChains[outDG.ID] {
						routeError = "chain topology unavailable"
					} else {
						hop = chain[0]
						var first model.DeviceGroup
						if value, exists := input.groups[uint(hop.ThisHop)]; !exists {
							routeError = "chain first hop is unavailable"
						} else {
							first = value
							outDG = first
							peer, known = nodes[outDG.Token]
							if !known && now.Sub(startedAt) < controlTimeout(outDG.DownSec) {
								return nil, errPlanPeerPending
							}
							// A one-hop chain is already at its final egress. Only
							// nonterminal hops have a generated loopback relay.
							relay = hop.NextHop > 0
							if relay && r.ID > 65535-29000 {
								return nil, errors.New("chain relay port exceeds supported range")
							}
							if relay {
								targetHost = "127.0.0.1"
								targetPort = 29000 + int(r.ID)
								targets = []string{net.JoinHostPort(targetHost, strconv.Itoa(targetPort))}
							}
						}
					}
				}
				config := outDG.GetParsedConfig()
				tunnelType = config.Protocol
				if tunnelType == "" {
					tunnelType = "tls_simple"
				}
				if address, err := tunnelAddress(outDG.ConnectHost, peer.RemoteIP); err != nil {
					routeError = err.Error()
				} else {
					tunnelAddr = address
				}
				if epoch, err := outboundRouteEpoch(outDG, peer, relay, network); err != nil {
					routeError = err.Error()
				} else {
					tunnelEpoch = epoch
				}
				var peerError string
				tunnelPeerKey, peerError = securityPeer(peer)
				if peerError != "" {
					routeError = peerError
				}
				if peer.Disabled {
					paused = true
					routeError = "egress disabled by weight"
				}
				// Proxy credentials go only to the node performing the proxy dial.
				outboundType = config.OutboundType
			}
		} else {
			config := self.GetParsedConfig()
			outboundType = config.OutboundType
			outboundConfig = config.OutboundConfig
		}

		// 检查单条规则是否显式指定专属隧道协议 (优先覆盖)
		if ruleCfg.TunnelType != "" {
			tunnelType = ruleCfg.TunnelType
		}

		items = append(items, protocol.RuleItem{
			ID:                  r.ID,
			RouteError:          routeError,
			UserID:              r.UID,
			UserLimits:          limits,
			Name:                r.Name,
			ListenPort:          r.ListenPort,
			TargetHost:          targetHost,
			TargetPort:          targetPort,
			Targets:             targets,
			DestPolicy:          destPolicy,
			AcceptProxyProtocol: acceptProxy,
			ProxyProtocol:       sendProxy,
			UDPSourceBind:       udpSourceBind && (protocolType == "udp" || protocolType == "all"),
			Protocol:            protocolType,
			Paused:              paused,
			SpeedLimit:          speedLimit,
			IPLimit:             ipLimit,
			ConnectionLimit:     connLimit,
			TunnelType:          tunnelType,
			TunnelAddr:          tunnelAddr,
			TunnelEpoch:         tunnelEpoch, TunnelPeerKey: tunnelPeerKey,
			OutboundType:   outboundType,
			OutboundConfig: outboundConfig,
		})
	}

	// 2. 检查当前 dgID 是否为链式出口 (ChainOutbound) 的中间跳板节点，若是则下发对应的中继中转规则
	chainHopsForThisNode := input.relays[dgID]
	for _, hop := range chainHopsForThisNode {
		if input.invalidChains[hop.GroupID] || nodes[self.Token].Disabled {
			continue
		}
		chainRules := input.egress[hop.GroupID]
		for _, cr := range chainRules {
			if !input.activeRule(cr, now.Unix()) {
				continue
			}
			var nextDG model.DeviceGroup
			if value, exists := input.groups[uint(hop.NextHop)]; exists {
				nextDG = value
				nextTunnelType := "quic"
				nextTunnelAddr := ""
				nextEpoch := ""

				nextCfg := nextDG.GetParsedConfig()
				peer := nodes[nextDG.Token]
				if peer.Disabled {
					continue
				}
				routeError := ""
				if address, err := tunnelAddress(nextDG.ConnectHost, peer.RemoteIP); err != nil {
					routeError = err.Error()
				} else {
					nextTunnelAddr = address
				}
				if nextCfg.Protocol != "" {
					nextTunnelType = nextCfg.Protocol
				}

				// 使用统一标准化模型解析规则的目标
				crCfg := cr.GetParsedConfig()
				crTargetHost := crCfg.TargetHost
				crTargetPort := crCfg.TargetPort

				// 检查下一跳是否是最后一跳 (next_hop 是否还有后续跳)
				hasNextHop := input.hasNext(hop.GroupID, hop.NextHop)

				relayTargetHost := crTargetHost
				relayTargetPort := crTargetPort
				relayTargets := crCfg.Targets
				if len(relayTargets) == 0 {
					relayTargets = []string{net.JoinHostPort(relayTargetHost, strconv.Itoa(relayTargetPort))}
				}
				if hasNextHop {
					relayTargetHost = "127.0.0.1"
					relayTargetPort = 29000 + int(cr.ID)
					relayTargets = []string{net.JoinHostPort(relayTargetHost, strconv.Itoa(relayTargetPort))}
				}
				network := "tcp"
				if crCfg.Protocol == "udp" || crCfg.Protocol == "all" {
					network = "udp"
				}
				if epoch, err := outboundRouteEpoch(nextDG, peer, hasNextHop, network); err != nil {
					routeError = err.Error()
				} else {
					nextEpoch = epoch
				}

				nextPeerKey, peerError := securityPeer(peer)
				if peerError != "" {
					routeError = peerError
				}
				items = append(items, protocol.RuleItem{
					ID:    uint(100000 + cr.ID*10 + uint(hop.Seq)),
					Relay: true, RouteError: routeError,
					Name:        fmt.Sprintf("[ChainRelay] %s (Hop %d->%d)", cr.Name, hop.ThisHop, hop.NextHop),
					ListenPort:  29000 + int(cr.ID),
					TargetHost:  relayTargetHost,
					TargetPort:  relayTargetPort,
					Targets:     relayTargets,
					DestPolicy:  crCfg.DestPolicy,
					Protocol:    crCfg.Protocol,
					TunnelType:  nextTunnelType,
					TunnelAddr:  nextTunnelAddr,
					TunnelEpoch: nextEpoch, TunnelPeerKey: nextPeerKey,
					Paused: false,
				})
			}
		}
	}

	return &compiledRulePlan{self: self, rules: items, outbound: selfPolicy, tunnel: tunnelPolicy}, nil
}

// wirePayload retains the existing authenticated control format and compatibility
// filters. The full desired IDs remain the ACK target; filtering an unsafe rule
// for an old peer must never falsely acknowledge the full desired configuration.
func (p *compiledRulePlan) wirePayload(version uint64, node *ConnectedNode) ([]byte, error) {
	data, _, err := p.encodeWirePayload(version, node)
	return data, err
}
func (p *compiledRulePlan) encodeWirePayload(version uint64, node *ConnectedNode) ([]byte, string, error) {
	items := rulesForPolicyVersion(p.rules, node.PolicyVersion)
	items = rulesForOutboundVersion(items, node.OutboundVersion)
	if node.SecurityVersion < 1 {
		safe := make([]protocol.RuleItem, 0, len(items))
		for _, item := range items {
			if item.TunnelAddr == "" {
				safe = append(safe, item)
			}
		}
		items = safe
	}
	payload := protocol.RuleSyncPayload{Version: version, Rules: items, OutboundPolicy: p.outbound, TunnelPolicy: p.tunnel}
	if err := protocol.ValidateRuleSyncShape(payload); err != nil {
		return nil, "", err
	}
	if node.PlanVersion == protocol.PlanSchema {
		if err := protocol.SealPlan(&payload, node.PlanSession, node.BootID); err != nil {
			return nil, "", err
		}
	}
	data, err := json.Marshal(protocol.Message{Type: protocol.MsgTypeRuleSync, Payload: payload})
	if err == nil && len(data) > protocol.MaxControlBytes {
		return nil, "", errors.New("plan_size_limit")
	}
	digest := ""
	if payload.Plan != nil {
		digest = payload.Plan.Digest
	}
	return data, digest, err
}
