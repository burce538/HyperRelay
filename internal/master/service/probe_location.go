package service

import (
	"net/netip"
	"strings"

	"hyperrelay/internal/master/geoip"
)

var sharedIPv4 = netip.MustParsePrefix("100.64.0.0/10")

func parseProbeIP(value string) netip.Addr {
	value = strings.TrimSpace(value)
	if endpoint, err := netip.ParseAddrPort(value); err == nil {
		return endpoint.Addr().Unmap().WithZone("")
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		value = value[1 : len(value)-1]
	}
	ip, _ := netip.ParseAddr(value)
	return ip.Unmap().WithZone("")
}

func probeRegion(ip netip.Addr) (country, scope string) {
	switch {
	case ip.IsLoopback():
		return "", "loopback"
	case ip.IsLinkLocalUnicast():
		return "", "link_local"
	case ip.IsPrivate(), sharedIPv4.Contains(ip):
		return "", "private"
	case ip.IsGlobalUnicast():
		return geoip.Country(ip), "public"
	default:
		return "", ""
	}
}
