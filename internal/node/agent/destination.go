package agent

import (
	"context"
	"net"
	"net/netip"
	"time"

	"hyperrelay/pkg/forwarder"
)

func (pm *PortManager) protectedDestinations(ctx context.Context) ([]netip.Addr, error) {
	var protected []netip.Addr
	if pm.masterHost != "" {
		if ip, err := netip.ParseAddr(pm.masterHost); err == nil {
			protected = []netip.Addr{ip}
		} else {
			protected, err = net.DefaultResolver.LookupNetIP(ctx, "ip", pm.masterHost)
			if err != nil {
				return nil, err
			}
		}
	}
	local, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	for _, address := range local {
		if prefix, err := netip.ParsePrefix(address.String()); err == nil {
			protected = append(protected, prefix.Addr())
		}
	}
	return protected, nil
}

func (pm *PortManager) guardDestination(dial forwarder.DialFunc) forwarder.DialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		protected, err := pm.protectedDestinations(ctx)
		if err != nil {
			return nil, err
		}
		return pm.destinationPolicy.Dial(ctx, network, address, protected, dial)
	}
}
