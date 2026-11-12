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
