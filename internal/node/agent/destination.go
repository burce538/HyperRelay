package agent

import (
	"context"
	"net"
	"net/netip"
	"time"

	"hyperrelay/pkg/forwarder"
)

func (pm *PortManager) protectedDestinationSet(ctx context.Context) (forwarder.ProtectedDestinations, error) {
	var set forwarder.ProtectedDestinations
	if pm.masterHost != "" {
		if ip, err := netip.ParseAddr(pm.masterHost); err == nil {
			set.Master = []netip.Addr{ip}
		} else {
			set.Master, err = net.DefaultResolver.LookupNetIP(ctx, "ip", pm.masterHost)
			if err != nil {
				return forwarder.ProtectedDestinations{}, err
			}
		}
	}
	local, err := net.InterfaceAddrs()
	if err != nil {
		return forwarder.ProtectedDestinations{}, err
	}
	for _, address := range local {
		if prefix, err := netip.ParsePrefix(address.String()); err == nil {
			set.Local = append(set.Local, prefix.Addr())
		}
	}
	return set, nil
}

func (pm *PortManager) protectedDestinations(ctx context.Context) ([]netip.Addr, error) {
	set, err := pm.protectedDestinationSet(ctx)
	if err != nil {
		return nil, err
	}
	combined := make([]netip.Addr, 0, len(set.Master)+len(set.Local))
	combined = append(combined, set.Master...)
	combined = append(combined, set.Local...)
	return combined, nil
}

func (pm *PortManager) guardDestination(dial forwarder.DialFunc) forwarder.DialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		protected, err := pm.protectedDestinationSet(ctx)
		if err != nil {
			return nil, err
		}
		return pm.destinationPolicy.DialProtected(ctx, network, address, protected, dial)
	}
}
