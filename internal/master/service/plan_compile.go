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
	selfKey := ""
	if self, ok := input.groups[dgID]; ok {
		selfKey = self.Token
	}
	return compileRulePlanForNodes(input, dgID, selfKey, wrapSingleRouteNodes(nodes), startedAt, now)
}

func clampEndpointWeight(w int) int {
	if w < 1 {
		return 1
	}
	if w > 10 {
		return 10
	}
	return w
}

// resolveOutboundBackends 汇总指定出口设备组下全部健康在线物理节点实例，生成加权端点列表。
// 仅当该组内全部实例均离线、超时或权重为 0 时才无健康端点（进而触发 fallback_group 或暂停）。
func resolveOutboundBackends(outDG model.DeviceGroup, peers []routeNode, relay bool, network string, startedAt, now time.Time, allowPending bool) (endpoints []protocol.TunnelEndpoint, pending bool, routeError string, allDisabled bool) {
	timeout := controlTimeout(outDG.DownSec)
	if len(peers) == 0 {
		if allowPending && now.Sub(startedAt) < timeout {
			return nil, true, "", false
		}
		// Compute address/epoch diagnostics identically to single-node offline behavior.
		var empty routeNode
		if _, err := outboundTunnelAddress(outDG, empty, 0); err != nil {
			routeError = err.Error()
		}
		if _, err := outboundRouteEpoch(outDG, empty, relay, network); err != nil {
			routeError = err.Error()
		}
		if _, peerErr := securityPeer(empty); peerErr != "" {
			routeError = peerErr
		}
		return nil, false, routeError, false
	}

	onlineCount := 0
	disabledCount := 0
	var lastErr string
	for _, peer := range peers {
		if !peer.Online || (!peer.LastSeen.IsZero() && now.Sub(peer.LastSeen) >= timeout) {
			continue
		}
		onlineCount++
		if peer.Disabled {
			disabledCount++
			continue
		}
		address, addrErr := outboundTunnelAddress(outDG, peer, len(peers))
		if addrErr != nil {
			lastErr = addrErr.Error()
			continue
		}
		epoch, epochErr := outboundRouteEpoch(outDG, peer, relay, network)
		if epochErr != nil {
			lastErr = epochErr.Error()
			continue
		}
		peerKey, peerErr := securityPeer(peer)
		if peerErr != "" {
			lastErr = peerErr
			continue
		}
		endpoints = append(endpoints, protocol.TunnelEndpoint{
			Addr:    address,
			PeerKey: peerKey,
			Epoch:   epoch,
			Weight:  clampEndpointWeight(peer.Weight),
		})
	}
	if len(endpoints) > 0 {
		return endpoints, false, "", false
	}
	if onlineCount > 0 && disabledCount == onlineCount {
		return nil, false, "egress disabled by weight", true
	}
	if lastErr != "" {
		return nil, false, lastErr, false
	}
	// All peers present in snapshot are offline or timed out; surface accurate diagnostic.
	sample := peers[0]
	if _, err := outboundTunnelAddress(outDG, sample, len(peers)); err != nil {
		lastErr = err.Error()
	}
	if _, err := outboundRouteEpoch(outDG, sample, relay, network); err != nil {
		lastErr = err.Error()
	}
	if _, peerErr := securityPeer(sample); peerErr != "" {
		lastErr = peerErr
	}
	if lastErr == "" {
		lastErr = "egress node is offline"
	}
	return nil, false, lastErr, false
}

func compileRulePlanForNodes(input *planSnapshot, dgID uint, selfKey string, nodes map[string][]routeNode, startedAt, now time.Time) (*compiledRulePlan, error) {
	self, exists := input.groups[dgID]
	if !exists {
		return nil, errors.New("plan device group unavailable")
	}
	selfNode, _ := findSelfRouteNode(nodes, self.Token, selfKey)
	selfPolicy := serverOutboundPolicy(self)
	tunnelPolicy := compileTunnelPolicyForNodes(input, self, selfKey, nodes, startedAt, now)
	rules, users := input.ingress[dgID], input.users
	udpSourceBind := self.IsInbound() && self.GetParsedConfig().UDPSmartBind && selfNode.UDPSourceBind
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

		// 解析跨节点出口隧道 (QUIC 隧道 / Outbound 代理 / 1:N 多出口加权选路)
		var tunnelAddr string
		var tunnelEpoch string
		var tunnelBackends []protocol.TunnelEndpoint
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
				relay := outDG.IsChain()
				chainValid := true
				if relay {
					var hop model.ChainOutbound
					if chain := input.chains[outDG.ID]; len(chain) == 0 || input.invalidChains[outDG.ID] {
						routeError = "chain topology unavailable"
						chainValid = false
					} else {
						hop = chain[0]
						if first, exists := input.groups[uint(hop.ThisHop)]; !exists {
							routeError = "chain first hop is unavailable"
							chainValid = false
						} else {
							outDG = first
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
				if chainValid {
					peers := nodes[outDG.Token]
					endpoints, pending, resolveErr, allDisabled := resolveOutboundBackends(outDG, peers, relay, network, startedAt, now, true)
					if pending {
						return nil, errPlanPeerPending
					}
					// 非链式出口：仅当主出口组内全部节点均不可用（离线/超时/全为 0 权重）时，才切入备用出口组
					if !value.IsChain() && len(endpoints) == 0 && value.FallbackGroup > 0 {
						if fallback, exists := input.groups[uint(value.FallbackGroup)]; exists {
							if !input.fallbackAllowed(r, value, fallback) {
								routeError = "fallback egress group is unauthorized"
							} else {
								outDG = fallback
								fbEndpoints, _, fbErr, fbAllDisabled := resolveOutboundBackends(outDG, nodes[outDG.Token], false, network, startedAt, now, false)
								endpoints, resolveErr, allDisabled = fbEndpoints, fbErr, fbAllDisabled
							}
						} else {
							routeError = "fallback egress group is unavailable"
						}
					}
					config := outDG.GetParsedConfig()
					tunnelType = config.Protocol
					if tunnelType == "" {
						tunnelType = "tls_simple"
					}
					if len(endpoints) > 0 {
						tunnelBackends = endpoints
						tunnelAddr = endpoints[0].Addr
						tunnelEpoch = endpoints[0].Epoch
						tunnelPeerKey = endpoints[0].PeerKey
					} else if routeError == "" {
						// Retain primary address/epoch/key diagnostics when available for troubleshooting.
						if len(nodes[outDG.Token]) > 0 {
							sample := nodes[outDG.Token][0]
							if addr, err := outboundTunnelAddress(outDG, sample, len(nodes[outDG.Token])); err == nil {
								tunnelAddr = addr
							}
							if ep, err := outboundRouteEpoch(outDG, sample, relay, network); err == nil {
								tunnelEpoch = ep
							}
							if pk, pkErr := securityPeer(sample); pkErr == "" {
								tunnelPeerKey = pk
							}
						} else if addr, err := tunnelAddress(outDG.ConnectHost, ""); err == nil {
							tunnelAddr = addr
						}
						if resolveErr != "" {
							routeError = resolveErr
						}
						if allDisabled {
							paused = true
							routeError = "egress disabled by weight"
						}
					}
					// Proxy credentials go only to the node performing the proxy dial.
					outboundType = config.OutboundType
				}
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

		localListenPort := ResolveLocalListenPort(r.ListenPort, self.PortRange)
		publicPort := 0
		if localListenPort != r.ListenPort {
			publicPort = r.ListenPort
		}

		var tlsInbound []protocol.TLSInboundConfig
		if len(ruleCfg.TLS) > 0 {
			tlsInbound = make([]protocol.TLSInboundConfig, 0, len(ruleCfg.TLS))
			for _, t := range ruleCfg.TLS {
				tlsInbound = append(tlsInbound, protocol.TLSInboundConfig{
					SNI:  model.NormalizeTLSInboundSNI(t.SNI),
					ALPN: append([]string(nil), t.ALPN...),
					Cert: t.Cert,
					Key:  t.Key,
				})
			}
			// TLS 入站卸载运行在 TCP 监听复用器上（避免与共享端口 UDP 冲突）
			protocolType = "tcp"
		}

		items = append(items, protocol.RuleItem{
			ID:                  r.ID,
			RouteError:          routeError,
			UserID:              r.UID,
			UserLimits:          limits,
			Name:                r.Name,
			ListenPort:          localListenPort,
			PublicPort:          publicPort,
			TLSInbound:          tlsInbound,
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
			TunnelEpoch:         tunnelEpoch,
			TunnelPeerKey:       tunnelPeerKey,
			TunnelBackends:      tunnelBackends,
			OutboundType:        outboundType,
			OutboundConfig:      outboundConfig,
		})
	}

	// 2. 检查当前 dgID 是否为链式出口 (ChainOutbound) 的中间跳板节点，若是则下发对应的中继中转规则
	chainHopsForThisNode := input.relays[dgID]
	for _, hop := range chainHopsForThisNode {
		if input.invalidChains[hop.GroupID] || selfNode.Disabled {
			continue
		}
		chainRules := input.egress[hop.GroupID]
		for _, cr := range chainRules {
			if !input.activeRule(cr, now.Unix()) {
				continue
			}
			if nextDG, exists := input.groups[uint(hop.NextHop)]; exists {
				nextTunnelType := "quic"
				nextCfg := nextDG.GetParsedConfig()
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
				nextEndpoints, _, routeError, allDisabled := resolveOutboundBackends(nextDG, nodes[nextDG.Token], hasNextHop, network, startedAt, now, false)
				if allDisabled {
					continue
				}
				nextTunnelAddr := ""
				nextEpoch := ""
				nextPeerKey := ""
				if len(nextEndpoints) > 0 {
					nextTunnelAddr = nextEndpoints[0].Addr
					nextEpoch = nextEndpoints[0].Epoch
					nextPeerKey = nextEndpoints[0].PeerKey
				}
				items = append(items, protocol.RuleItem{
					ID:             uint(100000 + cr.ID*10 + uint(hop.Seq)),
					Relay:          true,
					RouteError:     routeError,
					Name:           fmt.Sprintf("[ChainRelay] %s (Hop %d->%d)", cr.Name, hop.ThisHop, hop.NextHop),
					ListenPort:     29000 + int(cr.ID),
					TargetHost:     relayTargetHost,
					TargetPort:     relayTargetPort,
					Targets:        relayTargets,
					DestPolicy:     crCfg.DestPolicy,
					Protocol:       crCfg.Protocol,
					TunnelType:     nextTunnelType,
					TunnelAddr:     nextTunnelAddr,
					TunnelEpoch:    nextEpoch,
					TunnelPeerKey:  nextPeerKey,
					TunnelBackends: nextEndpoints,
					Paused:         false,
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
