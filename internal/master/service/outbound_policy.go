package service

import (
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"

	"hyperrelay/internal/master/model"
	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/protocol"
)

func validDeviceConfig(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return true
	}
	var object map[string]interface{}
	var typed model.DeviceGroupConfig
	return json.Unmarshal([]byte(raw), &object) == nil && object != nil && json.Unmarshal([]byte(raw), &typed) == nil
}
func deviceOutboundPolicy(group model.DeviceGroup) protocol.OutboundPolicy {
	if !validDeviceConfig(group.Config) {
		return protocol.OutboundPolicy{Type: "invalid"}
	}
	config := group.GetParsedConfig()
	return protocol.OutboundPolicy{Type: config.OutboundType, Link: config.OutboundConfig}
}
func serverOutboundPolicy(group model.DeviceGroup) *protocol.OutboundPolicy {
	if !group.IsOutbound() || group.IsChain() {
		return nil
	}
	policy := deviceOutboundPolicy(group)
	return &policy
}
func outboundRouteEpoch(group model.DeviceGroup, node routeNode, relay bool, network string) (string, error) {
	if !validDeviceConfig(group.Config) {
		return "", errors.New("invalid egress configuration")
	}
	if !node.Online {
		return "", errors.New("egress node is offline")
	}
	if relay {
		return node.BootID + ":relay", nil
	}
	policy := deviceOutboundPolicy(group)
	if _, err := forwarder.OutboundFamily(policy.Type, policy.Link); err != nil {
		return "", errors.New("invalid egress proxy configuration")
	}
	if !forwarder.OutboundSupportsNetwork(policy.Type, policy.Link, network) {
		return "", errors.New("egress proxy does not support rule network")
	}
	if node.OutboundVersion < 1 {
		family, _ := forwarder.OutboundFamily(policy.Type, policy.Link)
		if family != "direct" {
			return "", errors.New("egress node requires outbound policy upgrade")
		}
		return node.BootID, nil
	}
	if node.Outbound.Error != "" {
		return "", errors.New("egress rejected outbound configuration")
	}
	if node.Outbound.Generation == 0 || node.Outbound.Fingerprint != policy.Fingerprint() {
		return "", errors.New("egress configuration acknowledgement pending")
	}
	return node.BootID + ":" + strconv.FormatUint(node.Outbound.Generation, 10), nil
}
func sanitizeNodePublicAddr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 265 || strings.ContainsAny(raw, "/\\ @\t\r\n") {
		return ""
	}
	if strings.HasPrefix(raw, ":") {
		portStr := strings.TrimPrefix(raw, ":")
		n, err := strconv.Atoi(portStr)
		if err != nil || n < 1 || n > 65535 {
			return ""
		}
		return ":" + strconv.Itoa(n)
	}
	host, portStr, err := net.SplitHostPort(raw)
	if err != nil || host == "" {
		return ""
	}
	n, err := strconv.Atoi(portStr)
	if err != nil || n < 1 || n > 65535 {
		return ""
	}
	return net.JoinHostPort(host, strconv.Itoa(n))
}

func outboundTunnelAddress(group model.DeviceGroup, peer routeNode, peerCount int) (string, error) {
	configured := strings.TrimSpace(group.ConnectHost)
	peerHost := ""
	if peer.ProbeIP.IsValid() {
		peerHost = peer.ProbeIP.String()
	} else if host, _, err := net.SplitHostPort(strings.TrimSpace(peer.RemoteIP)); err == nil && host != "" {
		peerHost = host
	} else if ip := strings.Trim(strings.TrimSpace(peer.RemoteIP), "[]"); net.ParseIP(ip) != nil {
		peerHost = ip
	}
	// Per-instance NAT public address advertised by the node (--public-addr) takes highest priority
	// so both single-node and 1:N multi-node NAT egress groups route to the exact public NAT port.
	if pub := sanitizeNodePublicAddr(peer.PublicAddr); pub != "" {
		if strings.HasPrefix(pub, ":") {
			if peerHost != "" {
				return net.JoinHostPort(peerHost, strings.TrimPrefix(pub, ":")), nil
			}
		} else {
			return pub, nil
		}
	}
	configuredPort := ""
	if strings.HasPrefix(configured, ":") {
		configuredPort = strings.TrimPrefix(configured, ":")
	} else if _, port, err := net.SplitHostPort(configured); err == nil && port != "" {
		configuredPort = port
	}

	// Single-instance group with an explicit host in ConnectHost keeps exact legacy NAT/domain behavior.
	if peerCount <= 1 && configured != "" && !strings.HasPrefix(configured, ":") {
		return tunnelAddress(configured, peer.RemoteIP)
	}

	if peerHost != "" {
		port := "28888"
		if peer.TunnelPort > 0 && peer.TunnelPort <= 65535 {
			port = strconv.Itoa(peer.TunnelPort)
		} else if configuredPort != "" {
			if n, err := strconv.Atoi(configuredPort); err != nil || n < 1 || n > 65535 {
				return "", errors.New("invalid egress address")
			}
			port = configuredPort
		}
		return net.JoinHostPort(peerHost, port), nil
	}

	return tunnelAddress(configured, peer.RemoteIP)
}

func tunnelAddress(configured, remote string) (string, error) {
	value := strings.TrimSpace(configured)
	if value == "" {
		host, _, err := net.SplitHostPort(remote)
		if err != nil {
			return "", errors.New("missing egress address")
		}
		value = host
	}
	if host, port, err := net.SplitHostPort(value); err == nil {
		number, err := strconv.Atoi(port)
		if host == "" || strings.ContainsAny(host, "/\\ @\t\r\n") || err != nil || number < 1 || number > 65535 {
			return "", errors.New("invalid egress address")
		}
		return net.JoinHostPort(host, port), nil
	}
	host := strings.Trim(value, "[]")
	if net.ParseIP(host) != nil {
		return net.JoinHostPort(host, "28888"), nil
	}
	if host == "" || len(host) > 255 || strings.ContainsAny(host, ":/\\ @\t\r\n") {
		return "", errors.New("invalid egress address")
	}
	return net.JoinHostPort(host, "28888"), nil
}
