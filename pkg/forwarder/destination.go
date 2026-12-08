package forwarder

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

var ErrDestinationDenied = errors.New("destination denied by node network policy")

var nonPublicIPv4 = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

var nonPublicIPv6 = []netip.Prefix{
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}

// DestinationPolicy belongs to the Node that opens the destination socket.
// Private exceptions are explicit CIDRs, optionally narrowed to a single port.
type DestinationPolicy struct {
	allowed []destinationException
	blocked []netip.Prefix
}

type destinationException struct {
	prefix netip.Prefix
	port   uint16
}

func NewDestinationPolicy(allow, block string) (DestinationPolicy, error) {
	var policy DestinationPolicy
	for _, raw := range strings.FieldsFunc(allow, func(r rune) bool { return r == ',' }) {
		cidr, portText, hasPort := strings.Cut(strings.TrimSpace(raw), "@")
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return policy, fmt.Errorf("invalid allowed destination CIDR %q", cidr)
		}
		var port uint64
		if hasPort {
			port, err = strconv.ParseUint(portText, 10, 16)
			if err != nil || port == 0 {
				return policy, errors.New("invalid allowed destination port")
			}
		}
		policy.allowed = append(policy.allowed, destinationException{prefix.Masked(), uint16(port)})
	}
	for _, raw := range strings.FieldsFunc(block, func(r rune) bool { return r == ',' }) {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return policy, fmt.Errorf("invalid blocked destination CIDR %q", raw)
		}
		policy.blocked = append(policy.blocked, prefix.Masked())
	}
	return policy, nil
}

// AlwaysDeniedDestination covers address classes that private exceptions cannot open.
func AlwaysDeniedDestination(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.Zone() != "" {
		return true
	}
	for _, prefix := range nonPublicIPv4 {
		if prefix.Contains(ip) {
			return true
		}
	}
	for _, prefix := range nonPublicIPv6 {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// ProtectedDestinations separates always-blocked control/master endpoints
// from local node interface addresses that require an explicit port exception.
type ProtectedDestinations struct {
	Master []netip.Addr
	Local  []netip.Addr
}

func (p DestinationPolicy) hasExplicitPortException(ip netip.Addr, port uint16) bool {
	if port == 0 {
		return false
	}
	for _, entry := range p.allowed {
		if entry.port == port && entry.prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (p DestinationPolicy) permits(ip netip.Addr, port uint16, protected ProtectedDestinations) bool {
	ip = ip.Unmap()
	if AlwaysDeniedDestination(ip) {
		return false
	}
	for _, prefix := range p.blocked {
		if prefix.Contains(ip) {
			return false
		}
	}
	for _, address := range protected.Master {
		if address.Unmap() == ip {
			return false
		}
	}
	for _, address := range protected.Local {
		if address.Unmap() == ip {
			return p.hasExplicitPortException(ip, port)
		}
	}
	if !ip.IsPrivate() {
		return true
	}
	for _, entry := range p.allowed {
		if entry.prefix.Contains(ip) && (entry.port == 0 || entry.port == port) {
			return true
		}
	}
	return false
}

// Resolve returns only approved numeric addresses. Providers and ping receive the
// checked address, so they cannot resolve the name again to a different network.
func (p DestinationPolicy) Resolve(ctx context.Context, host string, port uint16, protected []netip.Addr) ([]netip.Addr, error) {
	return p.ResolveProtected(ctx, host, port, ProtectedDestinations{Master: protected})
}

// ResolveProtected evaluates host resolution against separate master and local protected address sets.
func (p DestinationPolicy) ResolveProtected(ctx context.Context, host string, port uint16, protected ProtectedDestinations) ([]netip.Addr, error) {
	var addresses []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addresses = []netip.Addr{ip}
	} else {
		addresses, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
	}
	allowed := make([]netip.Addr, 0, len(addresses))
	for _, ip := range addresses {
		if p.permits(ip, port, protected) {
			allowed = append(allowed, ip.Unmap())
		}
	}
	if len(allowed) == 0 {
		return nil, ErrDestinationDenied
	}
	return allowed, nil
}

func (p DestinationPolicy) Dial(ctx context.Context, network, address string, protected []netip.Addr, dial DialFunc) (net.Conn, error) {
	return p.DialProtected(ctx, network, address, ProtectedDestinations{Master: protected}, dial)
}

// DialProtected validates address against separated master and local protected sets before dialing.
func (p DestinationPolicy) DialProtected(ctx context.Context, network, address string, protected ProtectedDestinations, dial DialFunc) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return nil, ErrDestinationDenied
	}
	addresses, err := p.ResolveProtected(ctx, host, uint16(port), protected)
	if err != nil {
		return nil, err
	}
	for _, ip := range addresses {
		var conn net.Conn
		conn, err = dial(ctx, network, net.JoinHostPort(ip.String(), portText))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, err
}
