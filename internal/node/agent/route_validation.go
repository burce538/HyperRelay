package agent

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"hyperrelay/pkg/protocol"
)

type routeConfigError struct{ message string }

func (e *routeConfigError) Error() string { return e.message }
func invalidRoute(message string) error   { return &routeConfigError{message} }

func normalizeRuleRoute(item protocol.RuleItem) protocol.RuleItem {
	if item.TunnelType == "direct" && item.TunnelAddr == "" {
		item.TunnelType = ""
	}
	return item
}

func validateRuleConfig(item protocol.RuleItem, hasUserPolicy bool) error {
	if item.RouteError != "" {
		return invalidRoute(item.RouteError)
	}
	if (item.TunnelType == "") != (item.TunnelAddr == "") {
		return invalidRoute("incomplete tunnel routing configuration")
	}
	if item.TunnelAddr != "" {
		if err := validateRouteTarget(item.TunnelAddr); err != nil {
			return err
		}
	}
	if strings.Contains(item.TargetHost, "://") {
		return invalidRoute("target must be a host; configure the outbound proxy separately")
	}
	limits := item.UserLimits
	if item.UserID < 0 || item.SpeedLimit < 0 || item.IPLimit < 0 || item.ConnectionLimit < 0 ||
		limits.SpeedLimit < 0 || limits.IPLimit < 0 || limits.ConnectionLimit < 0 {
		return fmt.Errorf("negative policy limit")
	}
	switch item.DestPolicy {
	case "", "random", "round", "least_load", "ip_hash", "failover":
	default:
		return fmt.Errorf("unsupported destination policy")
	}
	if item.UserID > 0 && !hasUserPolicy {
		return fmt.Errorf("missing user policy")
	}
	switch item.Protocol {
	case "", "tcp", "udp", "all":
	default:
		return fmt.Errorf("unsupported rule protocol: %s", item.Protocol)
	}
	if item.ListenPort < 1 || item.ListenPort > 65535 {
		return fmt.Errorf("invalid listen port: %d", item.ListenPort)
	}
	return nil
}

func validateRouteTarget(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || len(host) > 255 || strings.ContainsAny(host, "/\\ @\t\r\n") {
		return invalidRoute("invalid forwarding target address")
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return invalidRoute("invalid forwarding target port")
	}
	return nil
}
