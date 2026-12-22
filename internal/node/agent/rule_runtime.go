package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/resource"
	"hyperrelay/pkg/tunnel"

	"github.com/sirupsen/logrus"
)

type ruleDialers struct {
	tcp forwarder.DialFunc
	udp forwarder.DialFunc
}

// buildStagedRule prepares a runtime and listener leases. Publication belongs
// to the rule coordinator.
func (pm *PortManager) buildStagedRule(item protocol.RuleItem, parent *forwarder.RulePolicy) (_ *RunningRule, err error) {
	item = normalizeRuleRoute(item)
	if err := validateRuleConfig(item, parent != nil); err != nil {
		return nil, err
	}
	if item.UserID == 0 {
		parent = nil
	}
	rule := newRunningRule(item)
	rule.parent = parent
	if item.Paused {
		return rule, nil
	}

	policy := forwarder.NewRulePolicy(item.ConnectionLimit, item.IPLimit, item.SpeedLimit, parent)
	if !item.Relay {
		policy.WithAdmissionGuard(pm.trafficAdmission)
		rule.traffic = pm.trafficDelta.Bind(item.ID)
	}
	defer func() {
		if err != nil {
			rule.close()
		}
	}()

	targetAddr := net.JoinHostPort(item.TargetHost, strconv.Itoa(item.TargetPort))
	targets := item.Targets
	if len(targets) == 0 {
		targets = []string{targetAddr}
	}
	for _, target := range targets {
		if err := validateRouteTarget(target); err != nil {
			return nil, err
		}
	}
	balancer := forwarder.NewLoadBalancer(item.DestPolicy, targets)
	dialers, err := pm.prepareRuleDialers(rule, targetAddr)
	if err != nil {
		return nil, err
	}
	if err := pm.prepareRuleListeners(rule, targetAddr, policy, balancer, dialers); err != nil {
		return nil, err
	}
	return rule, nil
}

func (pm *PortManager) prepareRuleDialers(rule *RunningRule, targetAddr string) (ruleDialers, error) {
	item := rule.item
	if item.TunnelType != "" {
		return pm.prepareRuleTunnel(rule, targetAddr)
	}
	if item.OutboundConfig == "" && item.OutboundType == "" {
		guarded := pm.directDial
		if guarded == nil {
			var dialer net.Dialer
			guarded = pm.guardDestination(dialer.DialContext)
		}
		return ruleDialers{tcp: guarded, udp: guarded}, nil
	}
	network := "tcp"
	if item.Protocol == "udp" || item.Protocol == "all" {
		network = "udp"
	}
	if !forwarder.OutboundSupportsNetwork(item.OutboundType, item.OutboundConfig, network) {
		return ruleDialers{}, invalidRoute("outbound configuration does not support rule network")
	}
	provider, err := forwarder.NewOutboundDialer(item.OutboundType, item.OutboundConfig)
	if err != nil {
		return ruleDialers{}, invalidRoute("invalid outbound configuration")
	}
	rule.outboundClose = provider.Close
	guarded := pm.guardDestination(provider.Dial)
	return ruleDialers{tcp: guarded, udp: guarded}, nil
}

func (pm *PortManager) prepareRuleTunnel(rule *RunningRule, targetAddr string) (ruleDialers, error) {
	item := rule.item
	if pm.identity == nil {
		return ruleDialers{}, invalidRoute("tunnel identity unavailable")
	}
	endpoints := item.TunnelBackends
	if len(endpoints) == 0 {
		endpoints = []protocol.TunnelEndpoint{{
			Addr:    item.TunnelAddr,
			PeerKey: item.TunnelPeerKey,
			Epoch:   item.TunnelEpoch,
			Weight:  1,
		}}
	}

	backends := make([]*weightedTunnelBackend, 0, len(endpoints))
	releases := make([]func(), 0, len(endpoints))
	releaseAll := func() {
		for _, rel := range releases {
			if rel != nil {
				rel()
			}
		}
	}

	var firstClient tunnel.Client
	for _, ep := range endpoints {
		security := &tunnel.ClientSecurity{Identity: pm.identity, Peer: ep.PeerKey, AllowPlaintext: pm.trustPrivateNetwork}
		client, release, err := tunnel.GlobalSharedManager.AcquireSecureClient(item.TunnelType, ep.Addr, pm.poolSize, security, ep.Epoch, pm.clientOptions)
		if err != nil {
			releaseAll()
			if errors.Is(err, resource.ErrOutboundSlots) || errors.Is(err, resource.ErrPeerOutboundSlots) {
				resource.ProcessOutbound().ReportRejection(err)
				return ruleDialers{}, fmt.Errorf("tunnel pool admission: %w", err)
			}
			return ruleDialers{}, invalidRoute("unsupported tunnel protocol")
		}
		transport, err := tunnel.AdaptLegacyClient(client)
		if err != nil {
			release()
			releaseAll()
			return ruleDialers{}, err
		}
		if firstClient == nil {
			firstClient = client
		}
		releases = append(releases, release)
		backends = append(backends, &weightedTunnelBackend{
			addr:      ep.Addr,
			weight:    ep.Weight,
			transport: transport,
		})
	}

	rule.tunnelClient = firstClient
	rule.tunnelReleases = releases

	if len(backends) == 1 {
		transport := backends[0].transport
		logrus.Infof("[Rule #%d] 挂载跨节点 %s 共享连接池隧道: %s -> 出口 %s", item.ID, strings.ToUpper(item.TunnelType), targetAddr, backends[0].addr)
		return ruleDialers{
			tcp: func(ctx context.Context, _, addr string) (net.Conn, error) {
				host, port := ruleDialTarget(addr, item.TargetHost, item.TargetPort)
				return transport.OpenStreamContext(tunnel.WithScope(ctx, item.ID), host, port)
			},
			udp: func(ctx context.Context, _, addr string) (net.Conn, error) {
				host, port := ruleDialTarget(addr, item.TargetHost, item.TargetPort)
				channel, err := transport.OpenPacketChannelContext(tunnel.WithScope(ctx, item.ID), host, port)
				if err != nil {
					return nil, err
				}
				return tunnel.PacketConn(channel), nil
			},
		}, nil
	}

	weighted := newWeightedTunnelTransport(backends)
	addrs := make([]string, 0, len(backends))
	for _, b := range backends {
		addrs = append(addrs, fmt.Sprintf("%s(w=%d)", b.addr, b.weight))
	}
	logrus.Infof("[Rule #%d] 挂载跨节点 %s 多出口加权隧道 (%d 台): %s -> %s", item.ID, strings.ToUpper(item.TunnelType), len(backends), targetAddr, strings.Join(addrs, ", "))
	return ruleDialers{
		tcp: func(ctx context.Context, _, addr string) (net.Conn, error) {
			host, port := ruleDialTarget(addr, item.TargetHost, item.TargetPort)
			return weighted.OpenStreamContext(tunnel.WithScope(ctx, item.ID), host, port)
		},
		udp: func(ctx context.Context, _, addr string) (net.Conn, error) {
			host, port := ruleDialTarget(addr, item.TargetHost, item.TargetPort)
			channel, err := weighted.OpenPacketChannelContext(tunnel.WithScope(ctx, item.ID), host, port)
			if err != nil {
				return nil, err
			}
			return tunnel.PacketConn(channel), nil
		},
	}, nil
}

func ruleDialTarget(addr, fallbackHost string, fallbackPort int) (string, int) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return fallbackHost, fallbackPort
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return host, fallbackPort
	}
	return host, port
}

func (pm *PortManager) prepareRuleListeners(rule *RunningRule, targetAddr string, policy *forwarder.RulePolicy, balancer *forwarder.LoadBalancer, dialers ruleDialers) error {
	item := rule.item
	onTraffic := func(_ uint, delta uint64) {
		// Chain relays have no producer. The owning ingress bills each byte once.
		rule.traffic.Add(delta)
	}
	pendingPeer := forwarder.PendingPeerForRoute(item.TunnelAddr, item.OutboundType, item.OutboundConfig)
	if len(item.TLSInbound) > 0 {
		// Inbound PROXY Protocol (if enabled) is handled on the raw TCP socket BEFORE TLS handshake
		// inside tlsPortMux, so StreamEngine sets AcceptProxyProtocol=0 while keeping outbound ProxyProtocol.
		tcp := forwarder.NewTCPForwarderWithAllOptions(
			item.ID,
			item.ListenPort,
			targetAddr,
			dialers.tcp,
			item.ConnectionLimit,
			item.IPLimit,
			item.SpeedLimit,
			balancer,
			0,
			item.ProxyProtocol,
		)
		rule.tcp = tcp
		if err := tcp.SetPendingPeer(pendingPeer); err != nil {
			return err
		}
		if err := tcp.SetRulePolicy(policy); err != nil {
			return err
		}
		specs := make([]forwarder.TLSInboundRouteSpec, 0, len(item.TLSInbound))
		snis := make([]string, 0, len(item.TLSInbound))
		for _, t := range item.TLSInbound {
			specs = append(specs, forwarder.TLSInboundRouteSpec{
				SNI:  t.SNI,
				ALPN: append([]string(nil), t.ALPN...),
				Cert: t.Cert,
				Key:  t.Key,
			})
			label := t.SNI
			if label == "" {
				label = "*"
			}
			snis = append(snis, label)
		}
		lease, err := pm.listeners.PrepareTLS(item.ListenPort, item.Relay, item.AcceptProxyProtocol, specs, tcp.StreamEngine, onTraffic)
		if err != nil {
			return fmt.Errorf("TLS inbound listen :%d: %w", item.ListenPort, err)
		}
		rule.tlsLeases = append(rule.tlsLeases, lease)
		natNote := ""
		if item.PublicPort > 0 && item.PublicPort != item.ListenPort {
			natNote = fmt.Sprintf(" [NAT 公网:%d->本机:%d]", item.PublicPort, item.ListenPort)
		}
		logrus.Infof("[TLS Inbound] 规则 #%d 已挂载 SNI 卸载监听: 0.0.0.0:%d%s (SNI=%v) -> %s", item.ID, item.ListenPort, natNote, snis, targetAddr)
		return nil
	}
	if item.Protocol == "" || item.Protocol == "tcp" || item.Protocol == "all" {
		tcp := forwarder.NewTCPForwarderWithAllOptions(
			item.ID,
			item.ListenPort,
			targetAddr,
			dialers.tcp,
			item.ConnectionLimit,
			item.IPLimit,
			item.SpeedLimit,
			balancer,
			item.AcceptProxyProtocol,
			item.ProxyProtocol,
		)
		rule.tcp = tcp
		if err := tcp.SetPendingPeer(pendingPeer); err != nil {
			return err
		}
		if err := tcp.SetRulePolicy(policy); err != nil {
			return err
		}
		lease, err := tcp.PrepareListener(pm.listeners, onTraffic, item.Relay)
		if err != nil {
			return fmt.Errorf("TCP listen :%d: %w", item.ListenPort, err)
		}
		rule.listeners = append(rule.listeners, lease)
	}
	if item.Protocol == "udp" || item.Protocol == "all" {
		udp, err := forwarder.NewUDPForwarderWithDialer(item.ID, item.ListenPort, targetAddr, dialers.udp)
		if err != nil {
			return fmt.Errorf("UDP setup: %w", err)
		}
		rule.udp = udp
		if item.ProxyProtocol == 2 {
			udp.EnableProxyProtocolV2()
		}
		if item.UDPSourceBind {
			udp.EnableSourceAddress()
		}
		if err := udp.SetPendingPeer(pendingPeer); err != nil {
			return err
		}
		if err := udp.SetRulePolicy(policy, balancer); err != nil {
			return err
		}
		lease, err := udp.PrepareListener(pm.listeners, onTraffic, item.Relay)
		if err != nil {
			return fmt.Errorf("UDP listen :%d: %w", item.ListenPort, err)
		}
		rule.listeners = append(rule.listeners, lease)
	}
	return nil
}
